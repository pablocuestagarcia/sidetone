package engine

import (
	"context"
	"testing"
	"time"
)

func ev(id string) Event {
	return Event{Kind: Final, ID: id, Channel: Yo, Start: time.Second, End: 2 * time.Second, Text: id}
}

// recoge lee el canal de eventos hasta que se cierra y devuelve lo leído.
func recoge(t *testing.T, ch <-chan Event) []Event {
	t.Helper()
	var evs []Event
	for ev := range ch {
		evs = append(evs, ev)
	}
	return evs
}

func TestEmitterEntregaEnOrden(t *testing.T) {
	ctx := t.Context()
	e := NewEmitter(ctx, 4)
	hecho := make(chan []Event, 1)
	go func() { hecho <- recoge(t, e.Events()) }()

	for i := range 10 {
		if !e.Send(ev(string(rune('a' + i)))) {
			t.Fatalf("Send %d devuelve false", i)
		}
	}
	e.Close(time.Second)

	evs := <-hecho
	if len(evs) != 10 {
		t.Fatalf("se han entregado %d eventos, se esperaban 10", len(evs))
	}
	for i, v := range evs {
		if v.ID != string(rune('a'+i)) {
			t.Errorf("evento %d: ID = %q", i, v.ID)
		}
	}
}

func TestEmitterEsperaALectorLento(t *testing.T) {
	e := NewEmitter(t.Context(), 4)
	hecho := make(chan []Event, 1)
	go func() { hecho <- recoge(t, e.Events()) }()

	e.Send(ev("uno"))
	inicio := time.Now()
	e.Close(2 * time.Second)
	if d := time.Since(inicio); d > time.Second {
		t.Errorf("Close ha tardado %s con un lector leyendo", d)
	}
	if evs := <-hecho; len(evs) != 1 {
		t.Errorf("se han entregado %d eventos, se esperaba 1", len(evs))
	}
}

func TestEmitterCloseSinLector(t *testing.T) {
	e := NewEmitter(t.Context(), 2)
	// Sin lector caben tres eventos: uno que el emisor está entregando y dos en cola. El
	// cuarto Send se quedaría bloqueado para siempre, porque Send aplica presión hacia atrás
	// cuando la cola está llena (lo comprueba TestEmitterSendBloqueaConColaLlena).
	for i := range 3 {
		if !e.Send(ev(string(rune('a' + i)))) {
			t.Fatalf("Send %d devuelve false", i)
		}
	}
	inicio := time.Now()
	e.Close(200 * time.Millisecond)
	if d := time.Since(inicio); d < 200*time.Millisecond || d > 2*time.Second {
		t.Errorf("Close sin lector ha tardado %s, se esperaba algo más de 200 ms", d)
	}
	if evs := recoge(t, e.Events()); len(evs) > 2 {
		t.Errorf("sin lector se han entregado %d eventos, como mucho 2", len(evs))
	}
}

func TestEmitterSendTrasClose(t *testing.T) {
	e := NewEmitter(t.Context(), 4)
	e.Close(time.Second)
	if e.Send(ev("tarde")) {
		t.Error("Send devuelve true después de Close")
	}
	// Close y Abort repetidos no fallan ni bloquean.
	e.Close(time.Second)
	e.Abort()
	e.Abort()
}

func TestEmitterAbortDescarta(t *testing.T) {
	e := NewEmitter(t.Context(), 4)
	for i := range 4 {
		e.Send(ev(string(rune('a' + i))))
	}
	e.Abort()
	if e.Send(ev("tarde")) {
		t.Error("Send devuelve true después de Abort")
	}
	if evs := recoge(t, e.Events()); len(evs) != 0 {
		t.Errorf("tras Abort se han entregado %d eventos", len(evs))
	}
}

func TestEmitterContextoCancelado(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	e := NewEmitter(ctx, 4)
	for i := range 4 {
		e.Send(ev(string(rune('a' + i))))
	}
	cancel()
	// El canal se cierra solo, sin llamar a Close.
	hecho := make(chan struct{})
	go func() {
		recoge(t, e.Events())
		close(hecho)
	}()
	select {
	case <-hecho:
	case <-time.After(2 * time.Second):
		t.Fatal("el canal de eventos no se ha cerrado tras cancelar el contexto")
	}
	if e.Send(ev("tarde")) {
		t.Error("Send devuelve true con el contexto cancelado")
	}
	e.Close(time.Second)
}

func TestEmitterSendBloqueaConColaLlena(t *testing.T) {
	e := NewEmitter(t.Context(), 2)
	// Sin lector, el emisor saca el primer evento de la cola para entregarlo y los dos
	// siguientes la llenan: caben tres y el cuarto espera.
	for i := range 3 {
		e.Send(ev(string(rune('a' + i))))
	}
	enviado := make(chan bool, 1)
	go func() { enviado <- e.Send(ev("d")) }()
	select {
	case <-enviado:
		t.Fatal("Send no se bloquea con la cola llena y sin lector")
	case <-time.After(100 * time.Millisecond):
	}
	hecho := make(chan []Event, 1)
	go func() { hecho <- recoge(t, e.Events()) }()
	select {
	case ok := <-enviado:
		if !ok {
			t.Error("Send devuelve false con la sesión abierta")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Send sigue bloqueado aunque haya lector")
	}
	e.Close(time.Second)
	if evs := <-hecho; len(evs) != 4 {
		t.Errorf("se han entregado %d eventos, se esperaban 4", len(evs))
	}
}
