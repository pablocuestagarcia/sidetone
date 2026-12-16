package fake

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/pablocuestagarcia/sidetone/internal/audio"
	"github.com/pablocuestagarcia/sidetone/internal/engine"
	"github.com/pablocuestagarcia/sidetone/internal/engine/enginetest"
)

// TestContrato pasa al motor falso la batería de contrato que debe pasar todo motor.
func TestContrato(t *testing.T) {
	enginetest.Run(t, func(enginetest.TB) enginetest.Harness { return NewHarness() })
}

func TestGuionConRetrasoYDesfase(t *testing.T) {
	const offset = 5 * time.Second
	e := New(Options{
		Yo: []Event{
			{Kind: engine.Final, ID: "yo-0001", Start: 0, End: time.Second, Text: "uno"},
			{Kind: engine.Final, ID: "yo-0002", Start: 2 * time.Second, End: 3 * time.Second, Text: "dos"},
		},
		Delay: 20 * time.Millisecond,
	})
	s, err := e.Open(t.Context(), engine.SessionOptions{Channel: engine.Yo, Language: "es", Offset: offset})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	evs := recoger(s)
	escribir(t, s, audio.Silence(audio.DurationToSamples(4*time.Second)))
	if err := s.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	recibidos := <-evs
	if len(recibidos) != 2 {
		t.Fatalf("se han emitido %d eventos, se esperaban 2: %v", len(recibidos), recibidos)
	}
	quiero := []engine.Event{
		{Kind: engine.Final, ID: "yo-0001", Channel: engine.Yo, Start: offset, End: offset + time.Second, Text: "uno"},
		{Kind: engine.Final, ID: "yo-0002", Channel: engine.Yo, Start: offset + 2*time.Second, End: offset + 3*time.Second, Text: "dos"},
	}
	for i, ev := range recibidos {
		if ev.Kind != quiero[i].Kind || ev.ID != quiero[i].ID || ev.Channel != quiero[i].Channel ||
			ev.Start != quiero[i].Start || ev.End != quiero[i].End || ev.Text != quiero[i].Text {
			t.Errorf("evento %d: se ha emitido %+v, se esperaba %+v", i, ev, quiero[i])
		}
	}
}

func TestNoEmiteLoQueElAudioNoAlcanza(t *testing.T) {
	e := New(Options{
		Yo: []Event{
			{Kind: engine.Final, ID: "yo-0001", Start: 0, End: time.Second, Text: "uno"},
			{Kind: engine.Final, ID: "yo-0002", Start: 2 * time.Second, End: 3 * time.Second, Text: "dos"},
		},
	})
	s, err := e.Open(t.Context(), engine.SessionOptions{Channel: engine.Yo})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	evs := recoger(s)
	escribir(t, s, audio.Silence(audio.DurationToSamples(1500*time.Millisecond)))
	if err := s.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	recibidos := <-evs
	if len(recibidos) != 1 || recibidos[0].ID != "yo-0001" {
		t.Errorf("se han emitido %v, se esperaba solo yo-0001", recibidos)
	}
}

func TestFalloConvierteLasIntervenciones(t *testing.T) {
	fallo := errors.New("backend caído")
	e := New(Options{
		Yo:    []Event{{Kind: engine.Final, ID: "yo-0001", Start: 0, End: time.Second, Text: "uno"}},
		Fallo: fallo,
	})
	s, err := e.Open(t.Context(), engine.SessionOptions{Channel: engine.Yo})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	evs := recoger(s)
	escribir(t, s, audio.Silence(audio.DurationToSamples(2*time.Second)))
	if err := s.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	recibidos := <-evs
	if len(recibidos) != 1 {
		t.Fatalf("se han emitido %d eventos, se esperaba 1", len(recibidos))
	}
	ev := recibidos[0]
	if ev.Kind != engine.Failed || !errors.Is(ev.Err, fallo) || ev.Text != "" {
		t.Errorf("el evento es %+v, se esperaba un fallo con %v y sin texto", ev, fallo)
	}
	if ev.ID != "yo-0001" || ev.Start != 0 || ev.End != time.Second {
		t.Errorf("el fallo no conserva el tramo de la intervención: %+v", ev)
	}
}

func TestPendingYReceived(t *testing.T) {
	// El retraso del backend mantiene las intervenciones pendientes mientras se comprueba.
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	e := New(Options{
		Yo: []Event{
			{Kind: engine.Final, ID: "yo-0001", Start: 0, End: time.Second, Text: "uno"},
			{Kind: engine.Final, ID: "yo-0002", Start: 2 * time.Second, End: 4 * time.Second, Text: "dos"},
		},
		Delay: time.Second,
	})
	s, err := e.Open(ctx, engine.SessionOptions{Channel: engine.Yo})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	p, ok := s.(interface{ Pending() time.Duration })
	if !ok {
		t.Fatal("la sesión no informa de lo que tiene pendiente")
	}
	// La primera intervención está en vuelo: el backend tarda 1 s en responder, así que
	// sigue contando como pendiente.
	escribir(t, s, audio.Silence(audio.DurationToSamples(1500*time.Millisecond)))
	esperar(t, func() bool { return p.Pending() == time.Second })

	// Cuando el backend entrega la primera, deja de estar pendiente.
	select {
	case ev := <-s.Events():
		if ev.ID != "yo-0001" {
			t.Fatalf("evento inesperado: %+v", ev)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no ha llegado el evento de la primera intervención")
	}
	esperar(t, func() bool { return p.Pending() == 0 })

	// La segunda se alcanza con el resto del audio y también está pendiente mientras
	// espera al backend.
	escribir(t, s, audio.Silence(audio.DurationToSamples(3*time.Second)))
	esperar(t, func() bool { return p.Pending() == 2*time.Second })

	pcm := audio.Silence(audio.DurationToSamples(4500 * time.Millisecond))
	if recibido := e.Received(engine.Yo); len(recibido) != len(pcm) {
		t.Errorf("Received devuelve %d muestras, se esperaban %d", len(recibido), len(pcm))
	}
	if recibido := e.Received(engine.Ellos); recibido != nil {
		t.Errorf("Received de un canal sin sesión devuelve %d muestras", len(recibido))
	}
	// Se cancela el contexto para no esperar al retraso del backend al cerrar.
	cancel()
	if err := s.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
}

// TestPendingCuentaLaIntervencionEnVuelo comprueba que la intervención que espera al
// backend sigue contando como pendiente. Es lo que usa la barra de estado para saber
// cuánto audio se ha quedado atrás el motor.
func TestPendingCuentaLaIntervencionEnVuelo(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	e := New(Options{
		Yo: []Event{
			{Kind: engine.Final, ID: "yo-0001", Start: 0, End: time.Second, Text: "uno"},
		},
		Delay: 2 * time.Second,
	})
	s, err := e.Open(ctx, engine.SessionOptions{Channel: engine.Yo})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	p, ok := s.(interface{ Pending() time.Duration })
	if !ok {
		t.Fatal("la sesión no informa de lo que tiene pendiente")
	}
	escribir(t, s, audio.Silence(audio.DurationToSamples(1500*time.Millisecond)))
	esperar(t, func() bool { return p.Pending() == time.Second })
	// Mientras el backend no responde, la intervención sigue pendiente.
	time.Sleep(100 * time.Millisecond)
	if d := p.Pending(); d != time.Second {
		t.Errorf("Pending es %s, se esperaba 1 s", d)
	}
}

func TestErroresDeCheckYOpen(t *testing.T) {
	fallo := errors.New("no está")
	e := New(Options{CheckErr: fallo, OpenErr: fallo})
	if err := e.Check(t.Context()); !errors.Is(err, fallo) {
		t.Errorf("Check devuelve %v, se esperaba %v", err, fallo)
	}
	if _, err := e.Open(t.Context(), engine.SessionOptions{Channel: engine.Yo}); !errors.Is(err, fallo) {
		t.Errorf("Open devuelve %v, se esperaba %v", err, fallo)
	}
	if _, err := e.Open(t.Context(), engine.SessionOptions{Channel: "otro"}); err == nil {
		t.Error("Open acepta un canal desconocido")
	}
}

func TestRegister(t *testing.T) {
	Register()
	Register() // es idempotente: registrar dos veces no entra en pánico
	e, err := engine.New("fake", nil)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if e.Name() != "fake" {
		t.Errorf("el motor se llama %q, se esperaba %q", e.Name(), "fake")
	}
}

// recoger lee los eventos de una sesión hasta que se cierra el canal.
func recoger(s engine.Session) <-chan []engine.Event {
	evs := make(chan []engine.Event, 1)
	go func() {
		var leidos []engine.Event
		for ev := range s.Events() {
			leidos = append(leidos, ev)
		}
		evs <- leidos
	}()
	return evs
}

// escribir escribe pcm en la sesión en bloques de 20 ms.
func escribir(t *testing.T, s engine.Session, pcm []int16) {
	t.Helper()
	for len(pcm) > 0 {
		n := min(audio.BlockSamples, len(pcm))
		if err := s.Write(pcm[:n]); err != nil {
			t.Fatalf("Write: %v", err)
		}
		pcm = pcm[n:]
	}
}

// esperar da tiempo a que se cumpla una condición.
func esperar(t *testing.T, cond func() bool) {
	t.Helper()
	limite := time.Now().Add(2 * time.Second)
	for !cond() {
		if time.Now().After(limite) {
			t.Fatal("la condición no se cumple en 2 s")
		}
		time.Sleep(5 * time.Millisecond)
	}
}
