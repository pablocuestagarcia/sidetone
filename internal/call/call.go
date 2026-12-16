// Package call es el orquestador: arranca, conecta y para fuentes, grabadores, sesiones
// y salidas de una llamada.
package call

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"github.com/pablocuestagarcia/sidetone/internal/audio"
	"github.com/pablocuestagarcia/sidetone/internal/capture"
	"github.com/pablocuestagarcia/sidetone/internal/engine"
	"github.com/pablocuestagarcia/sidetone/internal/informe"
	"github.com/pablocuestagarcia/sidetone/internal/output/markdown"
	"github.com/pablocuestagarcia/sidetone/internal/output/terminal"
	"github.com/pablocuestagarcia/sidetone/internal/record"
	"github.com/pablocuestagarcia/sidetone/internal/timeline"
)

// ErrSinTranscribir indica que la llamada terminó con tramos que no se pudieron
// transcribir. La CLI lo traduce al código de salida 3.
var ErrSinTranscribir = errors.New("call: hay tramos sin transcribir")

// intervaloEstado es cada cuánto se reparte el estado de la llamada a las salidas.
const intervaloEstado = 100 * time.Millisecond

// intervaloEspacio es cada cuánto se comprueba el espacio libre en disco.
const intervaloEspacio = time.Minute

// Options configura una llamada.
type Options struct {
	// Titulo es el título de la carpeta de la llamada.
	Titulo string
	// Motor es el nombre del motor con el que se transcribe.
	Motor string
	// Idioma es el idioma del audio: "es", "en" o "" si lo detecta el motor.
	Idioma string
	// Yo y Ellos son los dispositivos de captura. "default" o vacío usa el del sistema.
	Yo, Ellos string
	// Raiz es la carpeta donde se guardan las llamadas.
	Raiz string
	// SinMotor graba la llamada sin transcribir.
	SinMotor bool
	// Estereo genera la mezcla estéreo al cerrar.
	Estereo bool
	// MotorCfg es la configuración del motor.
	MotorCfg map[string]any
	// MotorInstancia sustituye al motor del registro. Es lo que usan las pruebas, que
	// necesitan un motor con guion. Si es nil, se construye con engine.New.
	MotorInstancia engine.Engine
	// Fuentes sustituyen a la captura real. Es lo que usan las pruebas y la orden
	// «reproducir»: sin ellas se capturan con pw-record.
	Fuentes map[engine.Channel]capture.Source
	// Salidas sustituyen a las salidas por defecto (terminal y Markdown).
	Salidas []timeline.Sink
	// SinTerminal no crea la salida de terminal.
	SinTerminal bool
	// Terminal es donde se escribe la salida de terminal. Si es nil, la salida estándar.
	Terminal io.Writer
	// Color y ZonaViva configuran la salida de terminal.
	Color, ZonaViva bool
	// Ancho devuelve el ancho de la ventana del terminal.
	Ancho func() int
	// Logger es el registro del programa. Si es nil, no se registra nada.
	Logger *slog.Logger
	// ConRegistro escribe el registro del programa en la carpeta de la llamada.
	ConRegistro bool
	// NivelRegistro es el nivel del registro.
	NivelRegistro slog.Level
	// Carpeta es la carpeta de una llamada ya existente. Si está vacía, se crea una
	// nueva; si no, se usa para reescribir el Markdown de una llamada grabada.
	Carpeta string
	// SinGrabar no abre los grabadores: la llamada no se graba, solo se transcribe.
	SinGrabar bool
}

// dispositivo devuelve el dispositivo de captura de un canal.
func (o Options) dispositivo(ch engine.Channel) string {
	if ch == engine.Ellos {
		return o.Ellos
	}
	return o.Yo
}

// Call es una llamada en marcha: fuentes, grabadores, sesiones, línea de tiempo y
// salidas.
type Call struct {
	o Options

	// mu protege dir, t0 y grabadores, que se leen desde fuera mientras la llamada corre.
	mu         sync.Mutex
	t0         time.Time
	dir        string
	grabadores map[engine.Channel]*record.Recorder

	log *slog.Logger

	// ultima es el final de la última intervención, en nanosegundos. Sirve para que la
	// hora de fin de la llamada no sea anterior a la última intervención.
	ultima atomic.Int64

	// resumen son los agregados de la llamada. Se rellenan al terminar.
	resumen informe.Resumen
}

// New crea la llamada con la configuración dada. No arranca nada todavía.
func New(o Options) (*Call, error) {
	if o.Raiz == "" && o.Carpeta == "" {
		return nil, errors.New("call: falta la carpeta donde guardar las llamadas")
	}
	if !o.SinMotor && o.Motor == "" {
		return nil, errors.New("call: falta el nombre del motor")
	}
	log := o.Logger
	if log == nil {
		log = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	return &Call{o: o, log: log}, nil
}

// CerrarWAV cierra los dos WAV de la llamada de inmediato, sin transcribir nada más.
// Es lo que hace la CLI cuando llega la segunda señal: el audio se conserva y el
// Markdown se puede rehacer después con «sidetone retranscribir».
func (c *Call) CerrarWAV() {
	c.mu.Lock()
	grabadores := make([]*record.Recorder, 0, len(c.grabadores))
	for _, r := range c.grabadores {
		grabadores = append(grabadores, r)
	}
	c.mu.Unlock()
	for _, r := range grabadores {
		if err := r.Close(); err != nil {
			c.log.Warn("no se ha podido cerrar un WAV", "error", err)
		}
	}
}

// Resumen devuelve los agregados de la llamada. Está vacío hasta que termina.
func (c *Call) Resumen() informe.Resumen {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.resumen
}

// Dir devuelve la carpeta de la llamada. Está vacía hasta que arranca.
func (c *Call) Dir() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.dir
}

// Inicio devuelve la hora de inicio de la llamada.
func (c *Call) Inicio() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t0
}

// Run arranca la llamada y espera a que se cancele el contexto. Al terminar, para todo de
// forma ordenada: fuentes, sesiones, línea de tiempo, salidas y grabación.
func (c *Call) Run(ctx context.Context) error {
	o := c.o
	t0 := time.Now()
	c.mu.Lock()
	c.t0 = t0
	c.mu.Unlock()

	// La carpeta de las llamadas se crea antes de mirar el espacio: si no existe,
	// no se puede consultar. Al reescribir una llamada ya grabada, la carpeta es la
	// que hay y no hay dónde crear nada.
	if o.Carpeta == "" {
		if err := os.MkdirAll(o.Raiz, 0o700); err != nil {
			return fmt.Errorf("call: crear la carpeta %s: %w", o.Raiz, err)
		}
	}
	raiz := o.Raiz
	if raiz == "" {
		raiz = o.Carpeta
	}
	if err := record.CheckSpace(raiz); err != nil {
		return err
	}
	var (
		llamada *record.Call
		err     error
	)
	if o.Carpeta != "" {
		// Se reescribe una llamada que ya existe: no se toca su grabación.
		llamada, err = record.AbrirCall(o.Carpeta)
	} else {
		llamada, err = record.NewCall(o.Raiz, o.Titulo, t0)
	}
	if err != nil {
		return err
	}
	c.mu.Lock()
	c.dir = llamada.Dir()
	c.mu.Unlock()

	// El registro del programa va a la carpeta de la llamada.
	if o.ConRegistro {
		reg, err := nuevoRegistro(filepath.Join(c.dir, "sidetone.log"), o.NivelRegistro)
		if err != nil {
			return fmt.Errorf("call: abrir el registro: %w", err)
		}
		defer func() { _ = reg.Close() }()
		c.log = reg.log
		o.Logger = reg.log
	}
	c.log.Info("empieza la llamada", "carpeta", c.dir)

	// Fuentes de audio: la captura real o las que da el llamante.
	fuentes := make(map[engine.Channel]capture.Source, 2)
	for _, ch := range []engine.Channel{engine.Yo, engine.Ellos} {
		src := o.Fuentes[ch]
		if src == nil {
			src = capture.NewPWRecord(capture.PWConfig{
				Target: o.dispositivo(ch),
				Sink:   ch == engine.Ellos,
				Logger: o.Logger,
			})
		}
		if err := src.Start(ctx); err != nil {
			_ = cerrarFuentes(fuentes)
			return fmt.Errorf("call: arrancar la captura de %s: %w", ch, err)
		}
		fuentes[ch] = src
	}

	// Cada canal tiene su desplazamiento: la hora de su primera muestra menos el inicio
	// de la llamada. Los dos pw-record no arrancan en el mismo instante.
	//
	// Si se reescribe una llamada ya grabada se usan sus horas y sus desplazamientos: el
	// Markdown tiene que seguir hablando de la llamada original.
	meta, err := llamada.Meta()
	if err != nil {
		return err
	}
	if o.Carpeta != "" && !meta.Inicio.IsZero() {
		t0 = meta.Inicio
	}
	offsets := make(map[engine.Channel]time.Duration, len(fuentes))
	for ch, src := range fuentes {
		d := src.StartedAt().Sub(t0)
		if d < 0 {
			d = 0
		}
		if o.Carpeta != "" {
			if cm, ok := meta.Canales[ch]; ok {
				d = time.Duration(cm.OffsetMS) * time.Millisecond
			}
		}
		offsets[ch] = d
	}

	// Motor y sesiones.
	//
	// Las sesiones usan un contexto aparte del de la llamada: la primera señal (Ctrl+C)
	// cancela el de la llamada para parar de capturar, pero el motor tiene que poder
	// terminar lo que ya tiene en cola. Si compartieran contexto, la petición en vuelo
	// se abortaría y las frases encoladas se tirarían: la última intervención de la
	// llamada se perdería.
	ctxMotor, cancelMotor := context.WithCancel(context.WithoutCancel(ctx))
	defer cancelMotor()

	sesiones := map[engine.Channel]engine.Session{}
	if !o.SinMotor {
		motor := o.MotorInstancia
		if motor == nil {
			var err error
			motor, err = engine.New(o.Motor, o.MotorCfg)
			if err != nil {
				_ = cerrarFuentes(fuentes)
				return err
			}
		}
		if err := motor.Check(ctx); err != nil {
			_ = cerrarFuentes(fuentes)
			return fmt.Errorf("call: el motor %s no está listo: %w", o.Motor, err)
		}
		for _, ch := range []engine.Channel{engine.Yo, engine.Ellos} {
			s, err := motor.Open(ctxMotor, engine.SessionOptions{Channel: ch, Language: o.Idioma, Offset: offsets[ch]})
			if err != nil {
				_ = cerrarFuentes(fuentes)
				return err
			}
			sesiones[ch] = s
		}
	}

	// La ficha de la llamada se escribe al empezar y se completa al colgar.
	if err := llamada.WriteMeta(record.Meta{
		Inicio: t0,
		Titulo: o.Titulo,
		Motor:  o.Motor,
		Idioma: o.Idioma,
	}); err != nil {
		_ = cerrarFuentes(fuentes)
		return err
	}

	// Grabadores: uno por canal, con el silencio inicial de su desplazamiento para que
	// los dos WAV empiecen en el mismo instante.
	grabadores := map[engine.Channel]*record.Recorder{}
	c.mu.Lock()
	c.grabadores = grabadores
	c.mu.Unlock()
	for _, ch := range []engine.Channel{engine.Yo, engine.Ellos} {
		if o.SinGrabar {
			break
		}
		rec, err := llamada.Open(ch, offsets[ch])
		if err != nil {
			_ = cerrarFuentes(fuentes)
			return err
		}
		grabadores[ch] = rec
		if err := llamada.SetChannelMeta(ch, record.ChannelMeta{
			Dispositivo: o.dispositivo(ch),
			OffsetMS:    offsets[ch].Milliseconds(),
		}); err != nil {
			_ = cerrarFuentes(fuentes)
			return err
		}
	}

	// Salidas.
	sinks := append([]timeline.Sink(nil), o.Salidas...)
	var estados []timeline.StatusSink
	if len(sinks) == 0 {
		if !o.SinTerminal {
			w := o.Terminal
			if w == nil {
				w = os.Stdout
			}
			sink := terminal.New(w, terminal.Options{
				Inicio: t0,
				Motor:  o.Motor,
				Color:  o.Color,
				Live:   o.ZonaViva,
				Width:  o.Ancho,
			})
			sinks = append(sinks, sink)
			estados = append(estados, sink)
		}
		md, err := markdown.NewSink(filepath.Join(c.dir, "transcripcion.md"), timeline.Summary{
			Inicio: t0,
			Titulo: o.Titulo,
			Motor:  o.Motor,
			Idioma: o.Idioma,
		})
		if err != nil {
			_ = cerrarFuentes(fuentes)
			return err
		}
		sinks = append(sinks, md)
	}

	// El diario de eventos es una salida más de la línea de tiempo.
	diario, err := timeline.NewJournal(filepath.Join(c.dir, "eventos.jsonl"))
	if err != nil {
		_ = cerrarFuentes(fuentes)
		return err
	}

	tl := timeline.New(timeline.Options{
		Sinks:   sinks,
		Estados: estados,
		Journal: diario,
		Logger:  o.Logger,
	})

	// Goroutines: una por canal para leer el audio, una por canal para escribir en el
	// motor y otra por canal para los eventos del motor. La línea de tiempo tiene la
	// suya, que es la única dueña del estado.
	//
	// El grabador y el motor van en goroutines distintas: si el motor se retrasa, el
	// grabador no puede dejar de recibir audio. Entre los dos hay una cola que absorbe
	// el retraso del motor.
	var lectores, escritores, eventos sync.WaitGroup
	niveles := newNiveles()
	agreg := &agregados{}
	agreg.verMemoria()
	colas := map[engine.Channel]*colaAudio{}
	for _, ch := range []engine.Channel{engine.Yo, engine.Ellos} {
		var cola *colaAudio
		if sesiones[ch] != nil {
			cola = nuevaColaAudio(c.log, agreg)
			colas[ch] = cola
		}
		lectores.Add(1)
		go func(ch engine.Channel, cola *colaAudio) {
			defer lectores.Done()
			c.leeCanal(ctx, ch, fuentes[ch], grabadores[ch], niveles, cola)
		}(ch, cola)
		if cola != nil {
			escritores.Add(1)
			go func(ch engine.Channel, cola *colaAudio) {
				defer escritores.Done()
				c.escribeAlMotor(ctx, ch, sesiones[ch], cola)
			}(ch, cola)
		}
		eventos.Add(1)
		go func(ch engine.Channel) {
			defer eventos.Done()
			s := sesiones[ch]
			if s == nil {
				return
			}
			for ev := range s.Events() {
				c.ultima.Store(max(c.ultima.Load(), int64(ev.End)))
				tl.Add(ev)
			}
		}(ch)
	}

	// Estado de la llamada: cada 100 ms, con los niveles y lo que se ha quedado atrás el
	// motor.
	go func() {
		t := time.NewTicker(intervaloEstado)
		defer t.Stop()
		// El espacio en disco se mira cada minuto: si baja del umbral, el terminal
		// avisa mientras la llamada sigue.
		espacio := time.NewTicker(intervaloEspacio)
		defer espacio.Stop()
		var avisos []string
		for {
			select {
			case <-ctx.Done():
				return
			case <-espacio.C:
				if a := record.AvisoEspacio(o.Raiz); a != "" {
					avisos = append(avisos, a)
					c.log.Warn("aviso", "aviso", a)
				}
				// Una vez por minuto se mira cómo van la memoria y las goroutines: si
				// crecen sin parar, la llamada acabará comiéndose la máquina.
				heap, goroutines := agreg.verMemoria()
				c.log.Info("memoria", "heap_mb", heap, "goroutines", goroutines)
				for canal, n := range niveles.resumen() {
					c.log.Info("nivel", "canal", canal, "medio_dbfs", n.Medio,
						"min_dbfs", n.Min, "max_dbfs", n.Max, "bloques_mudos", n.BloquesMudos)
				}
			case <-t.C:
				var cola time.Duration
				for _, s := range sesiones {
					if p, ok := s.(engine.Pending); ok {
						cola += p.Pending()
					}
				}
				agreg.verCola(cola)
				if cola >= time.Second {
					c.log.Info("cola", "pendiente_s", cola.Seconds())
				} else {
					c.log.Debug("cola", "pendiente_s", cola.Seconds())
				}
				yo, ellos := niveles.leer()
				tl.Status(timeline.Status{
					Ahora:      time.Since(t0),
					NivelYo:    yo,
					NivelEllos: ellos,
					Cola:       cola,
					Avisos:     avisos,
				})
			}
		}
	}()

	// La llamada acaba cuando se cancela el contexto o cuando las fuentes se han
	// terminado: una reproducción de ficheros no tiene a nadie que pulse Ctrl+C.
	finLectura := make(chan struct{})
	go func() {
		lectores.Wait()
		close(finLectura)
	}()
	select {
	case <-ctx.Done():
	case <-finLectura:
	}

	// Parada ordenada: primero las fuentes, luego las colas del motor (que se vacían
	// escribiendo lo que quede), después las sesiones (que vacían lo pendiente), la línea
	// de tiempo y por último la grabación.
	_ = cerrarFuentes(fuentes)
	lectores.Wait()
	for _, cola := range colas {
		cola.cerrar()
	}
	escritores.Wait()
	// Las sesiones se cierran con su propio contexto, vivo: así vacían lo que tienen en
	// cola y el servidor responde antes de que se cancele.
	c.cierraSesiones(sesiones)
	cancelMotor()
	eventos.Wait()

	fin := time.Now()
	if o.Carpeta != "" && !meta.Fin.IsZero() {
		// La llamada original: el Markdown conserva su hora de fin.
		fin = meta.Fin
	}
	// Al reproducir un fichero a toda velocidad, el audio puede acabar después de que la
	// llamada termine: la hora de fin no puede ser anterior a la última intervención.
	if ultima := c.ultima.Load(); ultima > 0 {
		if t := t0.Add(time.Duration(ultima)); t.After(fin) {
			fin = t
		}
	}
	resumen := timeline.Summary{
		Inicio: t0,
		Fin:    fin,
		Titulo: o.Titulo,
		Motor:  o.Motor,
		Idioma: o.Idioma,
	}
	var errs []error
	if err := tl.Close(resumen); err != nil {
		errs = append(errs, err)
	}
	if !o.SinGrabar {
		if err := llamada.Close(fin, o.Estereo); err != nil {
			errs = append(errs, err)
		}
	}
	c.log.Info("termina la llamada", "carpeta", c.dir, "duracion", fin.Sub(t0))

	// El resumen de la llamada: los agregados que usa «sidetone informe» para
	// dictaminar si ha ido bien. Solo se escribe si la llamada se ha grabado: al
	// reescribir una llamada ya grabada no se toca su resumen.
	agreg.verMemoria()
	res := agreg.resumen()
	res.DuracionS = fin.Sub(t0).Seconds()
	res.Niveles = niveles.resumen()
	res.Motor = o.Motor
	res.Inicio = t0
	res.Fin = fin
	if o.SinMotor {
		res.Motor = "ninguno"
	}
	// La deriva de la captura: cada fuente que sepa contarla, cuenta.
	for _, src := range fuentes {
		if d, ok := src.(capture.Deriva); ok {
			info := d.Deriva()
			res.DerivaInsertadoMS += info.InsertadoMS
			res.DerivaSobranteMS += info.SobranteMS
		}
	}
	c.log.Info("deriva", "insertado_ms", res.DerivaInsertadoMS, "sobrante_ms", res.DerivaSobranteMS)

	// Las intervenciones y los tramos que no se pudieron transcribir.
	var fallosS float64
	for _, u := range tl.Intervenciones() {
		if !u.Final {
			continue
		}
		res.Intervenciones++
		if u.Err != "" {
			res.Fallos++
			fallosS += (u.End - u.Start).Seconds()
		}
	}
	res.FallosS = fallosS
	res.Estado = estadoLlamada(res)
	c.mu.Lock()
	c.resumen = res
	c.mu.Unlock()
	if !o.SinGrabar {
		if err := informe.EscribirResumen(c.dir, res); err != nil {
			c.log.Warn("no se ha podido escribir el resumen de la llamada", "error", err)
			errs = append(errs, err)
		}
	}
	c.log.Info("resumen",
		"intervenciones", res.Intervenciones,
		"fallos", res.Fallos,
		"cola_max_s", res.ColaMaxS,
		"cola_descartada_s", res.ColaDescartadaS,
		"deriva_insertado_ms", res.DerivaInsertadoMS,
		"estado", res.Estado)

	// Si algún tramo no se pudo transcribir, se avisa con un error propio: la CLI lo
	// traduce al código de salida 3.
	for _, u := range tl.Intervenciones() {
		if u.Err != "" {
			errs = append(errs, ErrSinTranscribir)
			break
		}
	}
	return errors.Join(errs...)
}

// estadoLlamada decide el veredicto de la llamada a partir de sus agregados.
func estadoLlamada(res informe.Resumen) string {
	if res.Fallos > 0 || res.ColaDescartadaS > 0 {
		return informe.EstadoFallo
	}
	if res.ColaMaxS > 30 {
		return informe.EstadoAviso
	}
	return informe.EstadoOK
}

// leeCanal lee el audio de una fuente y lo graba. El motor no se escribe aquí: el
// audio se deja en la cola para que el motor no pueda retrasar la grabación.
//
// Si la cola es nil es que el canal no tiene motor (--sin-motor): el audio solo se
// graba.
func (c *Call) leeCanal(ctx context.Context, ch engine.Channel, src capture.Source, rec *record.Recorder, niv *niveles, cola *colaAudio) {
	buf := make([]int16, audio.BlockSamples)
	defer func() {
		if cola != nil {
			cola.cerrar()
		}
	}()
	for {
		n, err := src.Read(buf)
		if n > 0 {
			pcm := buf[:n]
			niv.poner(ch, audio.RMSdBFS(pcm))
			if rec != nil {
				if werr := rec.Write(pcm); werr != nil {
					c.log.Error("no se ha podido grabar el canal", "canal", ch, "error", werr)
				}
			}
			if cola != nil {
				cola.push(pcm)
			}
		}
		if err != nil {
			if !errors.Is(err, io.EOF) && ctx.Err() == nil {
				c.log.Warn("la fuente del canal se ha cerrado", "canal", ch, "error", err)
			}
			return
		}
	}
}

// tiempoParada es el tiempo máximo que se espera a que las sesiones del motor
// terminen de vaciar lo pendiente. Si el motor no responde, la llamada se para igual: es
// mejor un WAV sin transcribir que un programa que no se cierra.
const tiempoParada = 10 * time.Second

// cierraSesiones cierra las sesiones del motor y espera a que terminen, con un tiempo
// máximo. Las que no llegan a tiempo se dejan: el motor ya está cancelado.
func (c *Call) cierraSesiones(sesiones map[engine.Channel]engine.Session) {
	var wg sync.WaitGroup
	for _, s := range sesiones {
		wg.Add(1)
		go func(s engine.Session) {
			defer wg.Done()
			if err := s.Close(); err != nil {
				c.log.Warn("no se ha podido cerrar la sesión del motor", "error", err)
			}
		}(s)
	}
	hecho := make(chan struct{})
	go func() {
		wg.Wait()
		close(hecho)
	}()
	select {
	case <-hecho:
	case <-time.After(tiempoParada):
		c.log.Warn("el motor no ha terminado a tiempo; se para la llamada igualmente",
			"espera_s", tiempoParada.Seconds())
	}
}

// escribeAlMotor pasa al motor el audio que va saliendo de la cola. Si el motor se
// retrasa, se le espera: el audio se graba igual, pero el motor recibe los bloques a un
// ritmo que puede sostener. Sin esto, al reproducir un fichero a toda velocidad se le
// acumula más de un minuto de audio y descarta frases.
func (c *Call) escribeAlMotor(ctx context.Context, ch engine.Channel, ses engine.Session, cola *colaAudio) {
	for {
		pcm, ok := cola.pop()
		if !ok {
			return
		}
		c.esperaAlMotor(ctx, ses)
		if werr := ses.Write(pcm); werr != nil {
			// Al parar la llamada el motor ya está cerrado: no es un fallo.
			if ctx.Err() == nil {
				c.log.Error("el motor no acepta audio del canal", "canal", ch, "error", werr)
			}
			return
		}
	}
}

// nuevoRegistro abre el registro del programa en un fichero de la carpeta de la
// llamada. El texto transcrito no se escribe en el registro: son datos confidenciales.
func nuevoRegistro(ruta string, nivel slog.Level) (*registro, error) {
	f, err := os.OpenFile(ruta, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return nil, fmt.Errorf("call: abrir el registro %s: %w", ruta, err)
	}
	return &registro{
		log: slog.New(slog.NewTextHandler(f, &slog.HandlerOptions{Level: nivel})),
		f:   f,
	}, nil
}

// registro es el registro del programa: un slog y el fichero que lo sostiene.
type registro struct {
	log *slog.Logger
	f   *os.File
}

// Close cierra el fichero de registro.
func (r *registro) Close() error { return r.f.Close() }

// limitePendiente es el audio que puede quedarse atrás en el motor antes de que el
// orquestador espere. Está muy por debajo del límite del motor (60 s), para que las
// frases no se descarten.
const limitePendiente = 10 * time.Second

// esperaAlMotor espera a que el motor se ponga al día si se ha quedado con demasiado
// audio sin transcribir.
func (c *Call) esperaAlMotor(ctx context.Context, ses engine.Session) {
	p, ok := ses.(engine.Pending)
	if !ok {
		return
	}
	for p.Pending() > limitePendiente {
		select {
		case <-ctx.Done():
			return
		case <-time.After(10 * time.Millisecond):
		}
	}
}

// cerrarFuentes cierra todas las fuentes, aunque alguna falle.
func cerrarFuentes(fuentes map[engine.Channel]capture.Source) error {
	var errs []error
	for _, src := range fuentes {
		if err := src.Close(); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}
