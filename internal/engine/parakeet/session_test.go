package parakeet

import (
	"errors"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/pablocuestagarcia/sidetone/internal/audio"
	"github.com/pablocuestagarcia/sidetone/internal/engine"
)

// lectorEvents lee los eventos de una sesión en segundo plano. Los eventos se leen
// mientras la sesión está abierta: si nadie lee, el emisor los descarta al cerrar.
type lectorEvents struct {
	mu   sync.Mutex
	evs  []engine.Event
	done chan struct{}
}

// leerEventos empieza a leer los eventos de la sesión.
func leerEventos(s engine.Session) *lectorEvents {
	l := &lectorEvents{done: make(chan struct{})}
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

// terminales devuelve los eventos finales y fallidos leídos hasta ahora.
func (l *lectorEvents) terminales() []engine.Event {
	l.mu.Lock()
	defer l.mu.Unlock()
	var out []engine.Event
	for _, ev := range l.evs {
		if ev.Kind == engine.Final || ev.Kind == engine.Failed {
			out = append(out, ev)
		}
	}
	return out
}

// esperaTerminales espera a que lleguen n eventos terminales.
func (l *lectorEvents) esperaTerminales(t *testing.T, n int, limite time.Duration) []engine.Event {
	t.Helper()
	plazo := time.Now().Add(limite)
	for {
		terms := l.terminales()
		if len(terms) >= n {
			return terms
		}
		if time.Now().After(plazo) {
			t.Fatalf("han llegado %d eventos en %s, se esperaban %d", len(terms), limite, n)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// cerrados espera a que se cierre el canal de eventos y devuelve los terminales.
func (l *lectorEvents) cerrados(t *testing.T, limite time.Duration) []engine.Event {
	t.Helper()
	select {
	case <-l.done:
	case <-time.After(limite):
		t.Fatalf("el canal de eventos no se ha cerrado en %s", limite)
	}
	return l.terminales()
}

// abrirSesionDePrueba abre una sesión y empieza a leer sus eventos.
func abrirSesionDePrueba(t *testing.T, e engine.Engine, ch engine.Channel, offset time.Duration) (engine.Session, *lectorEvents) {
	t.Helper()
	s, err := e.Open(t.Context(), engine.SessionOptions{Channel: ch, Language: "es", Offset: offset})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	return s, leerEventos(s)
}

// TestDosFrasesEnOrden comprueba que dos frases salen como dos finales, en orden y con
// las horas en tiempo de la llamada.
func TestDosFrasesEnOrden(t *testing.T) {
	srv := newServidor(t)
	srv.programar(respuestaFalsa{texto: "primera"})
	srv.programar(respuestaFalsa{texto: "segunda"})
	e := motorDePruebas(t, srv, nil)

	const offset = 3 * time.Second
	s, l := abrirSesionDePrueba(t, e, engine.Yo, offset)
	for range 2 {
		if err := s.Write(conSilencio(fraseVoz(1200 * time.Millisecond))); err != nil {
			t.Fatalf("Write: %v", err)
		}
	}
	if err := s.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	evs := l.cerrados(t, 10*time.Second)
	if len(evs) != 2 {
		t.Fatalf("han llegado %d finales, se esperaban 2: %+v", len(evs), evs)
	}
	if evs[0].Text != "primera" || evs[1].Text != "segunda" {
		t.Errorf("los finales no están en orden: %q y %q", evs[0].Text, evs[1].Text)
	}
	for i, ev := range evs {
		if ev.Kind != engine.Final {
			t.Errorf("el evento %d es %s: %v", i, ev.Kind, ev.Err)
		}
		if ev.Channel != engine.Yo {
			t.Errorf("el evento %d es del canal %q", i, ev.Channel)
		}
		if ev.Start < offset {
			t.Errorf("el evento %d empieza antes del desplazamiento del canal: %s", i, ev.Start)
		}
		if ev.Start >= ev.End {
			t.Errorf("el evento %d no tiene un tramo válido: %s-%s", i, ev.Start, ev.End)
		}
	}
	if evs[1].Start <= evs[0].End {
		t.Errorf("la segunda intervención empieza antes de que acabe la primera: %s y %s", evs[0].End, evs[1].Start)
	}
}

// TestVariosSegmentos comprueba que una respuesta con varios segmentos da un final por
// segmento, con IDs distintos y sus horas.
func TestVariosSegmentos(t *testing.T) {
	srv := newServidor(t)
	srv.programar(respuestaFalsa{segmentos: []segmento{
		{Start: 0, End: 0.6, Text: "uno"},
		{Start: 0.6, End: 1.2, Text: "dos"},
	}})
	e := motorDePruebas(t, srv, nil)

	s, l := abrirSesionDePrueba(t, e, engine.Ellos, 0)
	if err := s.Write(conSilencio(fraseVoz(1200 * time.Millisecond))); err != nil {
		t.Fatalf("Write: %v", err)
	}
	if err := s.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	evs := l.cerrados(t, 10*time.Second)
	if len(evs) != 2 {
		t.Fatalf("han llegado %d finales, se esperaban 2: %+v", len(evs), evs)
	}
	if evs[0].ID != "ellos-0001" || evs[1].ID != "ellos-0002" {
		t.Errorf("los IDs son %q y %q, se esperaban ellos-0001 y ellos-0002", evs[0].ID, evs[1].ID)
	}
	if evs[0].Text != "uno" || evs[1].Text != "dos" {
		t.Errorf("los textos son %q y %q", evs[0].Text, evs[1].Text)
	}
	if evs[0].End > evs[1].Start {
		t.Errorf("los tramos se solapan: %s y %s", evs[0].End, evs[1].Start)
	}
}

// TestSoloTexto comprueba que una respuesta sin segmentos da un solo final que ocupa la
// frase entera.
func TestSoloTexto(t *testing.T) {
	srv := newServidor(t)
	srv.programar(respuestaFalsa{texto: "una sola intervención"})
	e := motorDePruebas(t, srv, nil)

	s, l := abrirSesionDePrueba(t, e, engine.Yo, 0)
	if err := s.Write(conSilencio(fraseVoz(1200 * time.Millisecond))); err != nil {
		t.Fatalf("Write: %v", err)
	}
	if err := s.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	evs := l.cerrados(t, 10*time.Second)
	if len(evs) != 1 {
		t.Fatalf("han llegado %d finales, se esperaba 1: %+v", len(evs), evs)
	}
	if evs[0].Text != "una sola intervención" {
		t.Errorf("el texto es %q", evs[0].Text)
	}
	if d := evs[0].End - evs[0].Start; d > 1500*time.Millisecond {
		t.Errorf("el final dura %s, más que la frase", d)
	}
}

// TestServidorLento comprueba que, si el servidor no responde a tiempo, el tramo se marca
// como fallido en vez de quedarse colgado.
func TestServidorLento(t *testing.T) {
	srv := newServidor(t)
	srv.tardar(2 * time.Second)
	e := motorDePruebas(t, srv, map[string]any{"espera": "200ms"})

	s, l := abrirSesionDePrueba(t, e, engine.Yo, 0)
	if err := s.Write(conSilencio(fraseVoz(1200 * time.Millisecond))); err != nil {
		t.Fatalf("Write: %v", err)
	}

	evs := l.esperaTerminales(t, 1, 10*time.Second)
	if evs[0].Kind != engine.Failed {
		t.Fatalf("el evento es %s, se esperaba un fallo: %+v", evs[0].Kind, evs[0])
	}
	if evs[0].Err == nil {
		t.Error("el fallo no trae error")
	}
	if evs[0].Text != "" {
		t.Errorf("el fallo trae texto: %q", evs[0].Text)
	}
	if evs[0].End <= evs[0].Start {
		t.Errorf("el fallo no conserva el tramo: %s-%s", evs[0].Start, evs[0].End)
	}
}

// TestReintento comprueba que un fallo que se puede reintentar no se tira: el servidor
// devuelve un error la primera vez y responde la segunda.
func TestReintento(t *testing.T) {
	srv := newServidor(t)
	srv.fallar(http.StatusInternalServerError)
	srv.programar(respuestaFalsa{texto: "a la segunda"})
	e := motorDePruebas(t, srv, nil)

	s, l := abrirSesionDePrueba(t, e, engine.Yo, 0)
	if err := s.Write(conSilencio(fraseVoz(1200 * time.Millisecond))); err != nil {
		t.Fatalf("Write: %v", err)
	}

	evs := l.esperaTerminales(t, 1, 10*time.Second)
	if evs[0].Kind != engine.Final {
		t.Fatalf("el evento es %s, se esperaba un final: %+v", evs[0].Kind, evs[0])
	}
	if evs[0].Text != "a la segunda" {
		t.Errorf("el texto es %q", evs[0].Text)
	}
}

// TestDosFallos comprueba que, si el reintento también falla, el tramo se marca como
// fallido con su error.
func TestDosFallos(t *testing.T) {
	srv := newServidor(t)
	srv.fallarSiempre(http.StatusServiceUnavailable)
	e := motorDePruebas(t, srv, nil)

	s, l := abrirSesionDePrueba(t, e, engine.Yo, 0)
	if err := s.Write(conSilencio(fraseVoz(1200 * time.Millisecond))); err != nil {
		t.Fatalf("Write: %v", err)
	}

	evs := l.esperaTerminales(t, 1, 10*time.Second)
	if evs[0].Kind != engine.Failed {
		t.Fatalf("el evento es %s, se esperaba un fallo: %+v", evs[0].Kind, evs[0])
	}
	if evs[0].Err == nil {
		t.Fatal("el fallo no trae error")
	}
}

// TestColaLlena comprueba que, si el motor va tan retrasado que no puede guardar más
// audio, lo dice con un fallo en vez de perder el audio en silencio.
func TestColaLlena(t *testing.T) {
	srv := newServidor(t)
	srv.bloquear()
	e := motorDePruebas(t, srv, nil)

	s, l := abrirSesionDePrueba(t, e, engine.Yo, 0)
	// Más de 60 s de voz: el motor no puede tenerlo todo sin resolver.
	if err := s.Write(fraseVoz(90 * time.Second)); err != nil {
		t.Fatalf("Write: %v", err)
	}

	// Al soltar el servidor, el motor termina con lo que tiene y avisa de lo que ha
	// descartado.
	srv.liberar()
	evs := l.esperaTerminales(t, 1, 30*time.Second)
	if evs[0].Kind != engine.Failed {
		t.Fatalf("el evento es %s, se esperaba un fallo: %+v", evs[0].Kind, evs[0])
	}
	if !errors.Is(evs[0].Err, errColaLlena) {
		t.Errorf("el fallo es %v, se esperaba %v", evs[0].Err, errColaLlena)
	}
}

// TestPending comprueba que la sesión informa del audio que se ha quedado sin resolver.
func TestPending(t *testing.T) {
	srv := newServidor(t)
	srv.bloquear()
	e := motorDePruebas(t, srv, nil)

	s, l := abrirSesionDePrueba(t, e, engine.Yo, 0)
	p, ok := s.(engine.Pending)
	if !ok {
		t.Fatal("la sesión no informa de lo que tiene pendiente")
	}
	if err := s.Write(conSilencio(fraseVoz(1200 * time.Millisecond))); err != nil {
		t.Fatalf("Write: %v", err)
	}

	// Con el servidor parado, la frase está pendiente.
	limite := time.Now().Add(5 * time.Second)
	for p.Pending() == 0 {
		if time.Now().After(limite) {
			t.Fatal("la sesión no informa de la frase pendiente")
		}
		time.Sleep(5 * time.Millisecond)
	}
	if d := p.Pending(); d <= 0 || d > 2*time.Second {
		t.Errorf("Pending es %s, se esperaba el orden de un segundo", d)
	}

	srv.liberar()
	if err := s.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	_ = l
}

// TestCierraElSegmentador comprueba que, al cerrar la sesión, la frase que estaba abierta
// se transcribe igualmente.
func TestCierraElSegmentador(t *testing.T) {
	srv := newServidor(t)
	srv.programar(respuestaFalsa{texto: "frase sin cerrar"})
	e := motorDePruebas(t, srv, nil)

	s, l := abrirSesionDePrueba(t, e, engine.Yo, 0)
	// Sin el silencio final, la frase queda abierta.
	if err := s.Write(fraseVoz(1200 * time.Millisecond)); err != nil {
		t.Fatalf("Write: %v", err)
	}
	if err := s.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	evs := l.cerrados(t, 10*time.Second)
	if len(evs) != 1 {
		t.Fatalf("han llegado %d finales, se esperaba 1: %+v", len(evs), evs)
	}
	if evs[0].Text != "frase sin cerrar" {
		t.Errorf("el texto es %q", evs[0].Text)
	}
}

// TestWriteNoRetieneElBúfer comprueba que la sesión no guarda el búfer que recibe: el
// llamante puede reutilizarlo en cuanto Write vuelve.
func TestWriteNoRetieneElBúfer(t *testing.T) {
	srv := newServidor(t)
	e := motorDePruebas(t, srv, nil)

	s, l := abrirSesionDePrueba(t, e, engine.Yo, 0)
	pcm := fraseVoz(600 * time.Millisecond)
	buf := make([]int16, len(pcm))
	copy(buf, pcm)
	if err := s.Write(buf); err != nil {
		t.Fatalf("Write: %v", err)
	}
	for i := range buf {
		buf[i] = 0x7fff
	}
	if err := s.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	l.cerrados(t, 10*time.Second)

	recibidas := srv.recibidas()
	if len(recibidas) == 0 {
		t.Fatal("el servidor no ha recibido ninguna transcripción")
	}
	if recibidas[0].muestras != len(pcm) {
		t.Errorf("el servidor ha recibido %d muestras, se esperaban %d", recibidas[0].muestras, len(pcm))
	}
}

// TestSamplesToDurationDelSegmento comprueba que la conversión del audio a muestras es la
// misma que usa el resto del programa.
func TestSamplesToDurationDelSegmento(t *testing.T) {
	if audio.SamplesToDuration(audio.DurationToSamples(1200*time.Millisecond)) != 1200*time.Millisecond {
		t.Error("la conversión de muestras a duración no es exacta")
	}
}
