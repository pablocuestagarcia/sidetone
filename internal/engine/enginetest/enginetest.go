package enginetest

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/pablocuestagarcia/sidetone/internal/audio"
	"github.com/pablocuestagarcia/sidetone/internal/engine"
)

// TB es lo mínimo que la batería necesita de *testing.T, que lo cumple. La batería se
// escribe contra esta interfaz para poder comprobar, en las pruebas del propio paquete,
// que un motor defectuoso la hace fallar.
type TB interface {
	Helper()
	Error(args ...any)
	Errorf(format string, args ...any)
	Fatalf(format string, args ...any)
	Cleanup(func())
	Context() context.Context
}

// Harness es un motor y lo que la batería necesita para hacerlo hablar y fallar.
type Harness struct {
	// Engine es el motor que se prueba.
	Engine engine.Engine
	// Say programa una intervención con el texto dado y devuelve el audio que la produce.
	// Cada llamada añade una intervención nueva al motor.
	Say func(text string) []int16
	// Fail hace que el backend falle a partir de ese momento; con nil vuelve a estar sano.
	Fail func(err error)
	// Delay fija cuánto tarda el backend en responder desde que recibe el audio de una
	// intervención.
	Delay func(d time.Duration)
	// Received devuelve el audio que el motor ha tomado de la sesión del canal dado.
	Received func(ch engine.Channel) []int16
}

// Factory crea un motor nuevo para cada caso de la batería. Recibe el TB del caso, que
// normalmente es un *testing.T, para que el motor pueda usar t.Context o t.Cleanup.
type Factory func(t TB) Harness

// Gap es el silencio que la batería escribe entre dos intervenciones para que el
// segmentador de un motor por frases las cierre por separado. Un Harness que programe las
// intervenciones con Say debe dejar el mismo hueco entre una y otra.
const Gap = time.Second

var (
	// esperaEventos es lo que se espera como mucho a que lleguen o se cierren los eventos
	// de una sesión. Es holgado porque depende del backend que haya detrás del motor.
	esperaEventos = 15 * time.Second
	// margen es la tolerancia de las comprobaciones de tiempo: el segmentador conserva
	// algo de audio anterior al inicio de la voz.
	margen = 500 * time.Millisecond
	// limiteWrite es lo que puede tardar un Write con el backend ocupado.
	limiteWrite = 500 * time.Millisecond
	// limiteCorte es lo que tarda en cerrarse una sesión que se cancela o que se cierra
	// sin nadie leyendo sus eventos.
	limiteCorte = 2 * time.Second
)

// check es un caso de la batería.
type check struct {
	nombre  string
	funcion func(t TB, f Factory)
}

// checks son los casos de la batería, en el orden del contrato de internal/engine.
var checks = []check{
	{"dos sesiones", dosSesiones},
	{"write no espera ni retiene", writeNoEsperaNiRetiene},
	{"una intervención, un final", unaIntervencionUnFinal},
	{"tiempos", tiempos},
	{"silencio", silencio},
	{"close", cerrar},
	{"cancelar", cancelar},
	{"fallo del backend", falloDelBackend},
}

// Run pasa la batería de contrato a los motores que crea f: un subtest por cada punto del
// contrato de internal/engine. Cada caso recibe un motor nuevo.
func Run(t *testing.T, f Factory) {
	t.Helper()
	for _, c := range checks {
		t.Run(c.nombre, func(t *testing.T) {
			t.Helper()
			c.funcion(t, f)
		})
	}
}

// Speech devuelve d de audio que parece voz: ruido cuyo nivel cambia cada 100 ms. Un tono
// o un ruido de nivel constante no sirven: el segmentador descarta como ruido las señales
// que llevan 2 s dentro de una banda de 2 dB.
func Speech(d time.Duration) []int16 {
	n := audio.DurationToSamples(d)
	pcm := make([]int16, n)
	bloque := audio.DurationToSamples(100 * time.Millisecond)
	for i := 0; i < n; i += bloque {
		fin := min(i+bloque, n)
		amplitud := 0.25 + 0.2*float64((i/bloque)%3)
		copy(pcm[i:fin], audio.Noise(fin-i, amplitud, int64(i)))
	}
	return pcm
}

// dosSesiones: Open devuelve una sesión por canal y dos sesiones a la vez no se estorban;
// los IDs no se repiten entre sesiones.
func dosSesiones(t TB, f Factory) {
	t.Helper()
	h := f(t)
	ctx := t.Context()
	sYo := sesion(t, ctx, h.Engine, engine.Yo, 0)
	sEllos := sesion(t, ctx, h.Engine, engine.Ellos, 3*time.Second)

	evsYo := completa(t, sYo, h.Say("hola soy yo"))
	evsEllos := completa(t, sEllos, h.Say("hola soy ellos"))

	comprobarFinal(t, evsYo, engine.Yo, "hola soy yo")
	comprobarFinal(t, evsEllos, engine.Ellos, "hola soy ellos")
	for _, ev := range evsYo {
		if ev.Channel != engine.Yo {
			t.Errorf("la sesión de yo emite un evento del canal %q", ev.Channel)
		}
	}
	for _, ev := range evsEllos {
		if ev.Channel != engine.Ellos {
			t.Errorf("la sesión de ellos emite un evento del canal %q", ev.Channel)
		}
	}
	ids := map[string]bool{}
	for _, ev := range append(evsYo, evsEllos...) {
		if ids[ev.ID] {
			t.Errorf("el ID %q se repite entre sesiones", ev.ID)
		}
		ids[ev.ID] = true
	}
}

// writeNoEsperaNiRetiene: Write acepta bloques de cualquier tamaño, no espera al backend
// y no retiene el búfer que recibe.
func writeNoEsperaNiRetiene(t TB, f Factory) {
	t.Helper()
	h := f(t)
	h.Delay(2 * time.Second)
	s := sesion(t, t.Context(), h.Engine, engine.Yo, 0)
	pcm := h.Say("una frase")

	// Bloques de tamaños dispares: el motor no puede suponer que recibe bloques de 20 ms.
	tamanos := []int{1, 7, audio.BlockSamples, 1000}
	buf := make([]int16, 1000)
	enviado := 0
	for i := 0; enviado < len(pcm); i++ {
		n := min(tamanos[i%len(tamanos)], len(pcm)-enviado)
		copy(buf, pcm[enviado:enviado+n])
		inicio := time.Now()
		if err := s.Write(buf[:n]); err != nil {
			t.Fatalf("Write de %d muestras: %v", n, err)
		}
		if d := time.Since(inicio); d > limiteWrite {
			t.Errorf("Write de %d muestras ha tardado %s con el backend ocupado", n, d)
		}
		// El llamante puede reutilizar el búfer en cuanto Write vuelve: se machaca entero.
		for j := range buf {
			buf[j] = 0x7fff
		}
		enviado += n
	}

	l := leer(s)
	cerrarSesion(t, s)
	l.cerrados(t)

	recibido := h.Received(engine.Yo)
	if !subsecuencia(pcm, recibido) {
		t.Errorf("el motor no ha recibido el audio escrito tal cual: ha recibido %d muestras de las %d escritas", len(recibido), len(pcm))
	}
}

// unaIntervencionUnFinal: cada intervención termina en exactamente un evento Final o
// Failed; los Partial de una intervención llevan el mismo ID que su Final.
func unaIntervencionUnFinal(t TB, f Factory) {
	t.Helper()
	h := f(t)
	s := sesion(t, t.Context(), h.Engine, engine.Yo, 0)
	primera := h.Say("primera")
	segunda := h.Say("segunda")
	evs := completa(t, s, append(conSilencio(primera), conSilencio(segunda)...))

	terms := terminales(evs)
	if len(terms) != 2 {
		t.Fatalf("se esperaban 2 intervenciones finales y hay %d: %s", len(terms), resumen(evs))
	}
	ids := map[string]bool{}
	for _, ev := range terms {
		if ev.Kind != engine.Final {
			t.Errorf("la intervención %s es %s: %v", ev.ID, ev.Kind, ev.Err)
		}
		if ids[ev.ID] {
			t.Errorf("el ID %q se repite en el canal", ev.ID)
		}
		ids[ev.ID] = true
	}
	if !h.Engine.Capabilities().Streaming {
		return
	}
	vistoFinal := map[string]bool{}
	for _, ev := range evs {
		switch ev.Kind {
		case engine.Partial:
			if !ids[ev.ID] {
				t.Errorf("el parcial %s no termina en ningún final", ev.ID)
			}
			if vistoFinal[ev.ID] {
				t.Errorf("el parcial %s llega después de su final", ev.ID)
			}
		default:
			vistoFinal[ev.ID] = true
		}
	}
}

// tiempos: Start y End están en tiempo de la llamada (incluyen el Offset del canal),
// Start es menor que End y los finales de un canal salen en orden.
func tiempos(t TB, f Factory) {
	t.Helper()
	h := f(t)
	const offset = 3 * time.Second
	s := sesion(t, t.Context(), h.Engine, engine.Yo, offset)
	primera := h.Say("primera")
	segunda := h.Say("segunda")
	pcm := append(conSilencio(primera), conSilencio(segunda)...)

	l := leer(s)
	escribir(t, s, pcm, audio.BlockSamples)
	cerrarSesion(t, s)
	evs := l.cerrados(t)

	terms := terminales(evs)
	if len(terms) != 2 {
		t.Fatalf("se esperaban 2 intervenciones finales y hay %d: %s", len(terms), resumen(evs))
	}
	durPrimera := audio.SamplesToDuration(len(primera))
	durSegunda := audio.SamplesToDuration(len(segunda))
	comprobarTramo(t, terms[0], offset, 0, durPrimera)
	comprobarTramo(t, terms[1], offset, durPrimera+Gap, durPrimera+Gap+durSegunda)
	if terms[0].Start > terms[1].Start {
		t.Errorf("los finales salen desordenados: %s antes que %s", terms[0].Start, terms[1].Start)
	}
	if terms[0].Text != "primera" || terms[1].Text != "segunda" {
		t.Errorf("los finales salen en otro orden: %q y %q", terms[0].Text, terms[1].Text)
	}
	total := offset + audio.SamplesToDuration(len(pcm))
	for _, ev := range terms {
		if ev.End > total {
			t.Errorf("End (%s) pasa del final del audio escrito (%s)", ev.End, total)
		}
	}
}

// silencio: el silencio no produce eventos.
func silencio(t TB, f Factory) {
	t.Helper()
	h := f(t)
	s := sesion(t, t.Context(), h.Engine, engine.Yo, 0)
	l := leer(s)
	escribir(t, s, audio.Silence(audio.DurationToSamples(5*time.Second)), audio.BlockSamples)
	cerrarSesion(t, s)
	if evs := l.cerrados(t); len(evs) != 0 {
		t.Errorf("el silencio ha producido %d eventos: %s", len(evs), resumen(evs))
	}
}

// cerrar: Close vacía lo pendiente, emite los finales que falten y cierra Events; llamarlo
// dos veces no falla y, sin nadie leyendo, no se queda bloqueado.
func cerrar(t TB, f Factory) {
	t.Helper()
	h := f(t)
	s := sesion(t, t.Context(), h.Engine, engine.Yo, 0)
	pcm := h.Say("pendiente")
	l := leer(s)
	// Sin silencio final la frase queda abierta: tiene que salir al cerrar.
	escribir(t, s, pcm, audio.BlockSamples)
	cerrarSesion(t, s)
	cerrarSesion(t, s)
	comprobarFinal(t, l.cerrados(t), engine.Yo, "pendiente")

	s2 := sesion(t, t.Context(), h.Engine, engine.Ellos, 0)
	escribir(t, s2, h.Say("sin lector"), audio.BlockSamples)
	inicio := time.Now()
	cerrarSesion(t, s2)
	if d := time.Since(inicio); d > limiteCorte {
		t.Errorf("Close sin nadie leyendo ha tardado %s", d)
	}
}

// cancelar: cancelar el contexto corta la sesión en menos de 2 s.
func cancelar(t TB, f Factory) {
	t.Helper()
	h := f(t)
	h.Delay(30 * time.Second)
	ctx, cancel := context.WithCancel(t.Context())
	s := sesion(t, ctx, h.Engine, engine.Yo, 0)
	l := leer(s)
	escribir(t, s, conSilencio(h.Say("a medias")), audio.BlockSamples)

	inicio := time.Now()
	cancel()
	select {
	case <-l.done:
	case <-time.After(limiteCorte):
		t.Fatalf("Events no se ha cerrado %s después de cancelar el contexto", limiteCorte)
	}
	if err := s.Write(make([]int16, audio.BlockSamples)); err == nil {
		t.Error("Write acepta audio con la sesión cancelada")
	}
	cerrarSesion(t, s)
	if d := time.Since(inicio); d > limiteCorte {
		t.Errorf("cerrar la sesión cancelada ha tardado %s", d)
	}
}

// falloDelBackend: un error del backend produce Failed con el tramo de tiempo afectado;
// la sesión sigue aceptando audio.
func falloDelBackend(t TB, f Factory) {
	t.Helper()
	h := f(t)
	s := sesion(t, t.Context(), h.Engine, engine.Yo, 0)
	l := leer(s)

	fallo := errors.New("backend caído")
	h.Fail(fallo)
	primera := h.Say("primera")
	escribir(t, s, conSilencio(primera), audio.BlockSamples)
	evs := l.espera(t, 1)
	terms := terminales(evs)
	if len(terms) != 1 {
		t.Fatalf("se esperaba 1 intervención fallida y hay %d: %s", len(terms), resumen(evs))
	}
	ev := terms[0]
	if ev.Kind != engine.Failed {
		t.Fatalf("la intervención es %s, se esperaba un fallo: %s", ev.Kind, resumen(evs))
	}
	if ev.Err == nil {
		t.Error("el fallo no trae error")
	}
	if ev.Text != "" {
		t.Errorf("el fallo trae texto: %q", ev.Text)
	}
	comprobarTramo(t, ev, 0, 0, audio.SamplesToDuration(len(primera)))

	// Con el backend sano otra vez, la misma sesión transcribe la intervención siguiente.
	h.Fail(nil)
	segunda := h.Say("segunda")
	escribir(t, s, conSilencio(segunda), audio.BlockSamples)
	evs = l.espera(t, 2)
	terms = terminales(evs)
	if len(terms) != 2 {
		t.Fatalf("se esperaban 2 intervenciones y hay %d: %s", len(terms), resumen(evs))
	}
	ev2 := terms[1]
	if ev2.Kind != engine.Final || ev2.Text != "segunda" {
		t.Errorf("la segunda intervención es %s con texto %q, se esperaba final con %q", ev2.Kind, ev2.Text, "segunda")
	}
	if ev2.ID == ev.ID {
		t.Errorf("la segunda intervención repite el ID %q", ev.ID)
	}
	cerrarSesion(t, s)
	l.cerrados(t)
}

// sesion abre una sesión del motor para un canal con el desplazamiento dado.
func sesion(t TB, ctx context.Context, e engine.Engine, ch engine.Channel, offset time.Duration) engine.Session {
	t.Helper()
	s, err := e.Open(ctx, engine.SessionOptions{Channel: ch, Language: "es", Offset: offset})
	if err != nil {
		t.Fatalf("abrir la sesión de %s: %v", ch, err)
	}
	if s == nil {
		t.Fatalf("abrir la sesión de %s: el motor devuelve nil sin error", ch)
	}
	return s
}

// escribir escribe pcm en la sesión en bloques del tamaño dado.
func escribir(t TB, s engine.Session, pcm []int16, bloque int) {
	t.Helper()
	for len(pcm) > 0 {
		n := min(bloque, len(pcm))
		if err := s.Write(pcm[:n]); err != nil {
			t.Fatalf("Write de %d muestras: %v", n, err)
		}
		pcm = pcm[n:]
	}
}

// conSilencio devuelve una copia de pcm seguida de Gap de silencio digital, que es lo que
// hace que el segmentador cierre la frase sin esperar a Close.
func conSilencio(pcm []int16) []int16 {
	out := make([]int16, 0, len(pcm)+audio.DurationToSamples(Gap))
	out = append(out, pcm...)
	return append(out, audio.Silence(audio.DurationToSamples(Gap))...)
}

// completa escribe pcm (con su silencio final) en la sesión, la cierra y devuelve todos
// sus eventos.
func completa(t TB, s engine.Session, pcm []int16) []engine.Event {
	t.Helper()
	l := leer(s)
	escribir(t, s, conSilencio(pcm), audio.BlockSamples)
	cerrarSesion(t, s)
	return l.cerrados(t)
}

// cerrarSesion cierra la sesión y comprueba que no devuelve error.
func cerrarSesion(t TB, s engine.Session) {
	t.Helper()
	if err := s.Close(); err != nil {
		t.Errorf("Close: %v", err)
	}
}

// lector lee en segundo plano los eventos de una sesión.
type lector struct {
	mu   sync.Mutex
	evs  []engine.Event
	done chan struct{}
}

// leer empieza a leer los eventos de la sesión.
func leer(s engine.Session) *lector {
	l := &lector{done: make(chan struct{})}
	go func() {
		defer close(l.done)
		for ev := range s.Events() {
			l.mu.Lock()
			l.evs = append(l.evs, ev)
			l.mu.Unlock()
		}
	}()
	return l
}

// eventos devuelve los leídos hasta ahora.
func (l *lector) eventos() []engine.Event {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]engine.Event(nil), l.evs...)
}

// cerrados espera a que el canal de eventos se cierre y devuelve todo lo leído.
func (l *lector) cerrados(t TB) []engine.Event {
	t.Helper()
	select {
	case <-l.done:
	case <-time.After(esperaEventos):
		t.Fatalf("el canal de eventos no se ha cerrado en %s", esperaEventos)
	}
	return l.eventos()
}

// espera espera a que haya al menos n eventos y devuelve los leídos hasta entonces.
func (l *lector) espera(t TB, n int) []engine.Event {
	t.Helper()
	limite := time.Now().Add(esperaEventos)
	for {
		evs := l.eventos()
		if len(evs) >= n {
			return evs
		}
		if time.Now().After(limite) {
			t.Fatalf("han llegado %d eventos en %s, se esperaban %d", len(evs), esperaEventos, n)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// terminales devuelve los eventos Final y Failed en orden de llegada.
func terminales(evs []engine.Event) []engine.Event {
	var terms []engine.Event
	for _, ev := range evs {
		if ev.Kind == engine.Final || ev.Kind == engine.Failed {
			terms = append(terms, ev)
		}
	}
	return terms
}

// resumen describe una lista de eventos en una línea, para los mensajes de error.
func resumen(evs []engine.Event) string {
	partes := make([]string, 0, len(evs))
	for _, ev := range evs {
		texto := ev.Text
		if ev.Err != nil {
			texto = ev.Err.Error()
		}
		partes = append(partes, fmt.Sprintf("%s %s %s-%s %q", ev.Kind, ev.ID, ev.Start, ev.End, texto))
	}
	return "[" + strings.Join(partes, "; ") + "]"
}

// comprobarFinal comprueba que evs contiene exactamente una intervención final del canal
// dado con el texto dado.
func comprobarFinal(t TB, evs []engine.Event, ch engine.Channel, texto string) {
	t.Helper()
	terms := terminales(evs)
	if len(terms) != 1 {
		t.Fatalf("se esperaba 1 intervención final de %s y hay %d: %s", ch, len(terms), resumen(evs))
	}
	ev := terms[0]
	if ev.Channel != ch {
		t.Errorf("la intervención es del canal %q, se esperaba %q", ev.Channel, ch)
	}
	if ev.Kind != engine.Final {
		t.Errorf("la intervención es %s, se esperaba final: %v", ev.Kind, ev.Err)
	}
	if ev.Text != texto {
		t.Errorf("el texto es %q, se esperaba %q", ev.Text, texto)
	}
	if ev.ID == "" {
		t.Error("la intervención no tiene ID")
	}
}

// comprobarTramo comprueba que el evento cae dentro del audio que lo produce: inicio y
// fin en tiempo de la llamada, con el margen que permite el audio previo del segmentador.
func comprobarTramo(t TB, ev engine.Event, offset, ini, fin time.Duration) {
	t.Helper()
	if ev.Start < offset {
		t.Errorf("Start (%s) es anterior al desplazamiento del canal (%s)", ev.Start, offset)
	}
	if ev.Start >= ev.End {
		t.Errorf("Start (%s) no es anterior a End (%s)", ev.Start, ev.End)
	}
	if ev.Start < offset+ini-margen || ev.Start > offset+fin {
		t.Errorf("Start (%s) queda fuera del tramo [%s, %s]", ev.Start, offset+ini-margen, offset+fin)
	}
	if ev.End < offset+ini || ev.End > offset+fin+margen {
		t.Errorf("End (%s) queda fuera del tramo [%s, %s]", ev.End, offset+ini, offset+fin+margen)
	}
}

// subsecuencia indica si b aparece dentro de a en el mismo orden. El audio que recibe un
// motor por frases son las frases, no todo lo escrito, así que se compara como
// subsecuencia y no como igualdad.
func subsecuencia(a, b []int16) bool {
	i := 0
	for _, v := range a {
		if i < len(b) && b[i] == v {
			i++
		}
	}
	return i == len(b)
}
