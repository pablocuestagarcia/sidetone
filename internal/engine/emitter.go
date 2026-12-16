package engine

import (
	"context"
	"sync"
	"time"
)

// DefaultEmitterCapacity es el número de eventos que caben en la cola de un Emitter.
const DefaultEmitterCapacity = 256

// DefaultCloseGrace es el tiempo que Close de un Emitter espera a que se entreguen los
// eventos pendientes antes de dar por hecho que nadie lee y descartar el resto.
const DefaultCloseGrace = time.Second

// Emitter entrega los eventos de una sesión por un canal y lo cierra cuando la sesión
// termina. Evita que cada motor tenga que resolver el mismo problema de concurrencia:
// que Write no se bloquee porque nadie lee los eventos, que Close no se quede colgado y
// que el canal se cierre una sola vez.
//
// Uso: la sesión crea un Emitter con su contexto, llama a Send desde su goroutine de
// trabajo y, cuando ha terminado de producir eventos, llama a Close. Send se bloquea solo
// si la cola interna se llena (es presión hacia atrás: el motor irá más lento y su cola de
// audio crecerá) y devuelve false si la sesión ya terminó.
type Emitter struct {
	out   chan Event
	abort chan struct{}
	done  chan struct{}

	mu     sync.Mutex
	cond   *sync.Cond
	queue  []Event
	cap    int
	closed bool

	abortOnce sync.Once
	stopCtx   func() bool
}

// NewEmitter crea un emisor con la capacidad de cola dada (0 o negativa: la de por
// defecto). Cuando se cancela ctx, el emisor termina: descarta lo pendiente y cierra el
// canal de eventos.
func NewEmitter(ctx context.Context, capacity int) *Emitter {
	if capacity < 1 {
		capacity = DefaultEmitterCapacity
	}
	e := &Emitter{
		out:   make(chan Event),
		abort: make(chan struct{}),
		done:  make(chan struct{}),
		cap:   capacity,
	}
	e.cond = sync.NewCond(&e.mu)
	go e.run()
	e.stopCtx = context.AfterFunc(ctx, e.Abort)
	return e
}

// Events devuelve el canal de eventos. Es siempre el mismo y se cierra cuando la sesión
// termina.
func (e *Emitter) Events() <-chan Event {
	return e.out
}

// Send encola un evento. Se bloquea si la cola está llena y devuelve false si la sesión
// ya terminó (Close, Abort o contexto cancelado), en cuyo caso el evento se descarta.
func (e *Emitter) Send(ev Event) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	for len(e.queue) >= e.cap && !e.closed {
		e.cond.Wait()
	}
	if e.closed {
		return false
	}
	e.queue = append(e.queue, ev)
	e.cond.Signal()
	return true
}

// Close indica que no van a llegar más eventos y espera a que se entreguen los que
// quedan. Si nadie lee el canal, tras grace descarta el resto. Es idempotente.
func (e *Emitter) Close(grace time.Duration) {
	e.mu.Lock()
	e.closed = true
	e.cond.Broadcast()
	e.mu.Unlock()
	e.stopCtx()

	if grace <= 0 {
		e.Abort()
	} else {
		t := time.NewTimer(grace)
		select {
		case <-e.done:
		case <-t.C:
			e.Abort()
		}
		t.Stop()
	}
	<-e.done
}

// Abort termina la sesión de golpe: descarta los eventos pendientes y los que no se
// puedan entregar sin bloquear. Es idempotente.
func (e *Emitter) Abort() {
	e.mu.Lock()
	e.closed = true
	e.cond.Broadcast()
	e.mu.Unlock()
	e.abortOnce.Do(func() { close(e.abort) })
}

// run saca los eventos de la cola y los entrega por el canal, en orden.
func (e *Emitter) run() {
	defer close(e.done)
	defer close(e.out)
	for {
		e.mu.Lock()
		for len(e.queue) == 0 && !e.closed {
			e.cond.Wait()
		}
		if len(e.queue) == 0 {
			// Cerrado y sin nada pendiente: el canal se cierra al salir.
			e.mu.Unlock()
			return
		}
		ev := e.queue[0]
		copy(e.queue, e.queue[1:])
		e.queue = e.queue[:len(e.queue)-1]
		e.cond.Signal()
		e.mu.Unlock()

		// Si ya se ha abortado, no se entrega nada más, aunque haya alguien leyendo.
		select {
		case <-e.abort:
			return
		default:
		}
		select {
		case e.out <- ev:
		case <-e.abort:
			return
		}
	}
}
