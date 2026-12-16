package fake

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/pablocuestagarcia/sidetone/internal/audio"
	"github.com/pablocuestagarcia/sidetone/internal/engine"
	"github.com/pablocuestagarcia/sidetone/internal/engine/enginetest"
)

// habla es la duración del audio que devuelve Say.
const habla = 1200 * time.Millisecond

// Event es una intervención del guion de un canal. Start y End son tiempos de la sesión,
// sin el Offset del canal: el motor se lo suma al emitir el evento.
type Event struct {
	Kind  engine.EventKind
	ID    string
	Start time.Duration
	End   time.Duration
	Text  string
	Err   error
}

// Options configura el motor falso.
type Options struct {
	// Yo y Ellos son los eventos del guion de cada canal, en orden de inicio. Un evento
	// se emite cuando la sesión ha recibido audio hasta su End.
	Yo, Ellos []Event
	// Delay es lo que tarda el backend en responder por cada intervención.
	Delay time.Duration
	// Fallo, si no es nil, hace que todas las intervenciones del guion se emitan como
	// Failed con ese error.
	Fallo error
	// CheckErr y OpenErr son los errores que devuelven Check y Open.
	CheckErr, OpenErr error
}

// Engine es un motor falso: no transcribe nada, sino que emite el guion de eventos que se
// le da, con el retraso y los fallos que se le pidan. Registra el audio que recibe.
//
// Un mismo motor sirve para varias sesiones (una por canal). Todo su estado está
// protegido por un mutex, que también protege el de las sesiones.
type Engine struct {
	mu   sync.Mutex
	cond *sync.Cond

	guion    map[engine.Channel][]Event
	delay    time.Duration
	fallo    error
	checkErr error
	openErr  error

	sesiones map[engine.Channel]*session
	reloj    int // orden de apertura y de uso de las sesiones
}

var _ engine.Engine = (*Engine)(nil)

// New crea un motor falso con el guion y las opciones dados.
func New(o Options) *Engine {
	e := &Engine{
		guion:    map[engine.Channel][]Event{engine.Yo: o.Yo, engine.Ellos: o.Ellos},
		delay:    o.Delay,
		fallo:    o.Fallo,
		checkErr: o.CheckErr,
		openErr:  o.OpenErr,
		sesiones: map[engine.Channel]*session{},
	}
	e.cond = sync.NewCond(&e.mu)
	return e
}

// Name devuelve el nombre del motor.
func (e *Engine) Name() string { return "fake" }

// Capabilities: el motor falso ni da parciales ni diariza.
func (e *Engine) Capabilities() engine.Capabilities { return engine.Capabilities{} }

// Check devuelve el error configurado en Options.CheckErr.
func (e *Engine) Check(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.checkErr
}

// Open abre una sesión para un canal con el guion de ese canal.
func (e *Engine) Open(ctx context.Context, o engine.SessionOptions) (engine.Session, error) {
	if !o.Channel.Valid() {
		return nil, fmt.Errorf("fake: canal desconocido %q", o.Channel)
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.openErr != nil {
		return nil, e.openErr
	}
	e.reloj++
	s := &session{
		eng:   e,
		ctx:   ctx,
		opts:  o,
		em:    engine.NewEmitter(ctx, 0),
		done:  make(chan struct{}),
		guion: append([]Event(nil), e.guion[o.Channel]...),
		uso:   e.reloj,
	}
	e.sesiones[o.Channel] = s
	go s.run()
	return s, nil
}

// Received devuelve una copia del audio que ha recibido la última sesión abierta del
// canal dado.
func (e *Engine) Received(ch engine.Channel) []int16 {
	e.mu.Lock()
	defer e.mu.Unlock()
	s := e.sesiones[ch]
	if s == nil {
		return nil
	}
	return append([]int16(nil), s.recibido...)
}

// SetDelay cambia lo que tarda el backend en responder a las intervenciones que se
// emitan a partir de ese momento.
func (e *Engine) SetDelay(d time.Duration) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.delay = d
}

// SetFallo hace fallar al backend a partir de ese momento; con nil vuelve a estar sano.
func (e *Engine) SetFallo(err error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.fallo = err
}

// NewHarness crea un motor falso sin guion y las funciones de control que usa la batería
// de contrato.
//
// Say añade una intervención al guion de la sesión abierta menos usada (la primera va a
// «yo» si están las dos abiertas) y devuelve el audio que la produce. El guion se programa
// en el tiempo de la sesión: la intervención empieza donde acabó la anterior más el hueco
// de enginetest.Gap, de modo que el audio que devuelve Say, escrito a continuación del de
// la intervención anterior, la produce.
func NewHarness() enginetest.Harness {
	e := New(Options{})
	return enginetest.Harness{
		Engine:   e,
		Say:      e.say,
		Fail:     e.SetFallo,
		Delay:    e.SetDelay,
		Received: e.Received,
	}
}

// say añade una intervención final con el texto dado al guion de la sesión abierta menos
// usada y devuelve el audio que la produce.
func (e *Engine) say(text string) []int16 {
	pcm := enginetest.Speech(habla)
	e.mu.Lock()
	defer e.mu.Unlock()
	s := e.sesionMenosUsada()
	if s == nil {
		return pcm
	}
	inicio := s.cursor
	fin := inicio + audio.SamplesToDuration(len(pcm))
	s.guion = append(s.guion, Event{
		Kind:  engine.Final,
		ID:    fmt.Sprintf("%s-%04d", s.opts.Channel, len(s.guion)+1),
		Start: inicio,
		End:   fin,
		Text:  text,
	})
	s.cursor = fin + enginetest.Gap
	e.reloj++
	s.uso = e.reloj
	e.cond.Broadcast()
	return pcm
}

// sesionMenosUsada devuelve la sesión abierta que lleva más tiempo sin que se le añada
// una intervención, o nil si no hay ninguna abierta. Se llama con el mutex tomado.
func (e *Engine) sesionMenosUsada() *session {
	var elegida *session
	for _, s := range e.sesiones {
		if s.cerrado {
			continue
		}
		if elegida == nil || s.uso < elegida.uso {
			elegida = s
		}
	}
	return elegida
}

// session es la sesión de un canal del motor falso.
type session struct {
	eng  *Engine
	ctx  context.Context
	opts engine.SessionOptions
	em   *engine.Emitter
	done chan struct{}

	guion    []Event
	idx      int // siguiente evento del guion por alcanzar
	emitidos int // eventos del guion ya entregados
	cursor   time.Duration
	uso      int

	muestras int64
	recibido []int16
	cerrado  bool
	once     sync.Once
}

var _ engine.Session = (*session)(nil)

// Write añade audio a la sesión. No bloquea: el audio se guarda y la goroutine de la
// sesión lo tiene en cuenta para emitir los eventos del guion.
func (s *session) Write(pcm []int16) error {
	s.eng.mu.Lock()
	defer s.eng.mu.Unlock()
	if s.cerrado {
		return errors.New("fake: la sesión está cerrada")
	}
	if err := s.ctx.Err(); err != nil {
		return fmt.Errorf("fake: la sesión está cancelada: %w", err)
	}
	s.recibido = append(s.recibido, pcm...)
	s.muestras += int64(len(pcm))
	s.eng.cond.Broadcast()
	return nil
}

// Events devuelve el canal de eventos de la sesión.
func (s *session) Events() <-chan engine.Event { return s.em.Events() }

// Pending devuelve el audio recibido que todavía no se ha resuelto: el que espera en la
// cola y el que se está enviando al backend. La intervención en vuelo cuenta como
// pendiente hasta que el backend la entrega, igual que en el motor de verdad.
func (s *session) Pending() time.Duration {
	s.eng.mu.Lock()
	defer s.eng.mu.Unlock()
	var total time.Duration
	for _, ev := range s.guion[s.emitidos:] {
		if s.muestras < int64(audio.DurationToSamples(ev.End)) {
			break
		}
		total += ev.End - ev.Start
	}
	return total
}

// Close emite las intervenciones que el audio recibido ya ha alcanzado, espera a que
// salgan y cierra el canal de eventos. Es idempotente y, si nadie lee, no se queda
// bloqueado.
func (s *session) Close() error {
	s.once.Do(func() {
		s.eng.mu.Lock()
		s.cerrado = true
		s.eng.cond.Broadcast()
		s.eng.mu.Unlock()
		<-s.done
		s.em.Close(engine.DefaultCloseGrace)
	})
	return nil
}

// run emite en orden los eventos del guion que el audio recibido va alcanzando, con el
// retraso del backend. Termina al cerrar la sesión, al cancelar el contexto o cuando ya
// no quedan eventos por alcanzar.
func (s *session) run() {
	defer close(s.done)
	// Cancelar el contexto despierta a la goroutine si está esperando audio.
	stop := context.AfterFunc(s.ctx, func() {
		s.eng.mu.Lock()
		s.eng.cond.Broadcast()
		s.eng.mu.Unlock()
	})
	defer stop()

	for {
		var (
			ev    Event
			delay time.Duration
			fallo error
		)
		s.eng.mu.Lock()
		for {
			if s.ctx.Err() != nil {
				s.eng.mu.Unlock()
				return
			}
			if s.idx < len(s.guion) && s.muestras >= int64(audio.DurationToSamples(s.guion[s.idx].End)) {
				ev = s.guion[s.idx]
				s.idx++
				delay, fallo = s.eng.delay, s.eng.fallo
				break
			}
			if s.cerrado {
				s.eng.mu.Unlock()
				return
			}
			s.eng.cond.Wait()
		}
		s.eng.mu.Unlock()

		if delay > 0 {
			t := time.NewTimer(delay)
			select {
			case <-t.C:
			case <-s.ctx.Done():
				t.Stop()
				return
			}
		}
		if !s.em.Send(s.evento(ev, fallo)) {
			return
		}
		// La intervención ya está entregada: deja de contar como pendiente.
		s.eng.mu.Lock()
		s.emitidos++
		s.eng.mu.Unlock()
	}
}

// evento convierte un evento del guion en un evento de la sesión: le suma el Offset del
// canal y, si el backend está fallando, lo convierte en un fallo.
func (s *session) evento(ev Event, fallo error) engine.Event {
	e := engine.Event{
		Kind:    ev.Kind,
		ID:      ev.ID,
		Channel: s.opts.Channel,
		Start:   s.opts.Offset + ev.Start,
		End:     s.opts.Offset + ev.End,
		Text:    ev.Text,
		Err:     ev.Err,
	}
	if fallo != nil {
		e.Kind = engine.Failed
		e.Text = ""
		e.Err = fallo
	}
	return e
}

var registerOnce sync.Once

// Register da de alta el motor falso con el nombre "fake". Lo usan las pruebas que
// necesitan un motor que no dependa de ningún servidor.
//
// La fábrica lee del bloque de configuración dos claves opcionales, "texto_yo" y
// "texto_ellos": cada una es el texto que dice el canal, como una sola intervención.
// Sirve para probar la CLI sin un servidor de transcripción.
func Register() {
	registerOnce.Do(func() {
		engine.Register("fake", func(cfg map[string]any) (engine.Engine, error) {
			o := Options{}
			for _, ch := range []engine.Channel{engine.Yo, engine.Ellos} {
				clave := "texto_" + string(ch)
				v, ok := cfg[clave]
				if !ok {
					continue
				}
				texto, ok := v.(string)
				if !ok {
					return nil, fmt.Errorf("fake: la clave %s debe ser un texto, no %T", clave, v)
				}
				ev := Event{
					Kind:  engine.Final,
					ID:    fmt.Sprintf("%s-0001", ch),
					Start: 0,
					End:   habla,
					Text:  texto,
				}
				if ch == engine.Ellos {
					o.Ellos = append(o.Ellos, ev)
					continue
				}
				o.Yo = append(o.Yo, ev)
			}
			return New(o), nil
		})
	})
}
