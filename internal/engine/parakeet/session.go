package parakeet

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"sync"
	"time"

	"github.com/pablocuestagarcia/sidetone/internal/audio"
	"github.com/pablocuestagarcia/sidetone/internal/engine"
	"github.com/pablocuestagarcia/sidetone/internal/vad"
)

// errColaLlena es el motivo de los fallos por descarte: el motor va tan retrasado que la
// sesión no puede guardar más audio sin resolver.
var errColaLlena = errors.New("parakeet: cola llena: más de 60 s sin transcribir")

// maxDescartadas es el número de frases descartadas que se guardan a la espera de emitir
// su fallo. Acota la memoria si nadie lee los eventos: cuando se llena, el drenaje se
// detiene y, con él, la escritura de audio.
const maxDescartadas = 256

// frase es una frase cerrada por el segmentador, con su hora en tiempo de la llamada.
type frase struct {
	id         string
	inicio     time.Duration
	fin        time.Duration
	pcm        []int16
	descartada bool
}

// duracion devuelve el audio que ocupa la frase.
func (f frase) duracion() time.Duration { return f.fin - f.inicio }

// session es la sesión de un canal: recibe audio continuo, lo corta en frases y envía
// cada una al servidor en orden, una petición cada vez.
//
// Tiene tres goroutines: la de drenaje, que saca las frases del segmentador y las pone en
// cola; la de trabajo, que las envía y emite los eventos; y la del emisor, que los
// entrega. Write solo toca el segmentador, así que no espera a nada.
type session struct {
	eng        *Engine
	ctx        context.Context
	opts       engine.SessionOptions
	maxPending time.Duration

	seg *vad.Segmenter
	em  *engine.Emitter

	segMu   sync.Mutex // protege el segmentador y el estado de cierre
	cerrado bool

	mu          sync.Mutex // protege la cola
	cond        *sync.Cond
	cola        []frase
	descartadas []frase
	pendiente   time.Duration // audio en cola más en envío
	colaCerrada bool
	contador    int

	once    sync.Once
	done    chan struct{}
	stopCtx func() bool
}

var (
	_ engine.Session = (*session)(nil)
	_ engine.Pending = (*session)(nil)
)

// newSession crea una sesión y arranca sus goroutines. maxPending es el audio que puede
// acumular sin resolver antes de descartar las frases más antiguas.
func newSession(eng *Engine, ctx context.Context, o engine.SessionOptions, maxPending time.Duration) *session {
	s := &session{
		eng:        eng,
		ctx:        ctx,
		opts:       o,
		maxPending: maxPending,
		seg:        vad.New(eng.segCfg),
		em:         engine.NewEmitter(ctx, 0),
		done:       make(chan struct{}),
	}
	s.cond = sync.NewCond(&s.mu)
	// Cancelar el contexto despierta a quien espere en la cola.
	s.stopCtx = context.AfterFunc(ctx, func() {
		s.mu.Lock()
		s.cond.Broadcast()
		s.mu.Unlock()
	})
	go s.drenar()
	go s.trabajar()
	return s
}

// Write añade audio a la sesión. No espera al servidor: lo que se acumula es la cola de
// frases, y si supera el límite se descartan las más antiguas.
func (s *session) Write(pcm []int16) error {
	s.segMu.Lock()
	defer s.segMu.Unlock()
	if s.cerrado {
		return errors.New("parakeet: la sesión está cerrada")
	}
	if err := s.ctx.Err(); err != nil {
		return fmt.Errorf("parakeet: la sesión está cancelada: %w", err)
	}
	s.seg.Write(pcm)
	return nil
}

// Events devuelve el canal de eventos de la sesión.
func (s *session) Events() <-chan engine.Event { return s.em.Events() }

// Pending devuelve el audio recibido y todavía sin resolver: el que espera en la cola y
// el que se está enviando al servidor.
func (s *session) Pending() time.Duration {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.pendiente
}

// Close cierra la frase que esté abierta, espera a que se transcriba lo que queda en cola
// y cierra el canal de eventos. Es idempotente y, si nadie lee, descarta lo pendiente.
func (s *session) Close() error {
	s.once.Do(func() {
		s.segMu.Lock()
		s.cerrado = true
		s.seg.Close()
		s.segMu.Unlock()

		<-s.done
		s.stopCtx()
		s.em.Close(engine.DefaultCloseGrace)
	})
	return nil
}

// drenar saca las frases del segmentador y las pone en cola. Cuando el segmentador se
// cierra, avisa a la goroutine de trabajo de que no llegan más frases.
func (s *session) drenar() {
	for seg := range s.seg.Segments() {
		s.encolar(seg)
	}
	s.mu.Lock()
	s.colaCerrada = true
	s.cond.Broadcast()
	s.mu.Unlock()
}

// encolar añade una frase a la cola con su ID y su hora. Si no cabe porque el motor va
// muy retrasado, descarta las frases en cola más antiguas (la que se está enviando no se
// toca) y las deja pendientes de emitir su fallo.
func (s *session) encolar(seg vad.Segmento) {
	s.mu.Lock()
	defer s.mu.Unlock()

	// Con demasiados fallos por emitir, se espera a que la goroutine de trabajo los saque
	// en vez de crecer sin límite.
	for len(s.descartadas) >= maxDescartadas && s.ctx.Err() == nil {
		s.cond.Wait()
	}
	if s.ctx.Err() != nil {
		return
	}

	s.contador++
	f := frase{
		id:     fmt.Sprintf("%s-%04d", s.opts.Channel, s.contador),
		inicio: s.opts.Offset + audio.SamplesToDuration(seg.Inicio),
		fin:    s.opts.Offset + audio.SamplesToDuration(seg.Fin),
		pcm:    seg.PCM,
	}
	for s.pendiente+f.duracion() > s.maxPending && len(s.cola) > 0 {
		vieja := s.cola[0]
		s.cola[0] = frase{}
		s.cola = s.cola[1:]
		s.pendiente -= vieja.duracion()
		vieja.descartada = true
		s.descartadas = append(s.descartadas, vieja)
	}
	if s.pendiente+f.duracion() > s.maxPending {
		// Ni con la cola vacía cabe: se descarta la frase que llega.
		f.descartada = true
		s.descartadas = append(s.descartadas, f)
		return
	}
	s.cola = append(s.cola, f)
	s.pendiente += f.duracion()
	s.cond.Broadcast()
}

// siguiente devuelve la próxima tarea de la goroutine de trabajo: primero los fallos de
// las frases descartadas, después las frases en cola. Devuelve false cuando ya no queda
// nada por hacer o se ha cancelado el contexto.
func (s *session) siguiente() (frase, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for {
		if s.ctx.Err() != nil {
			return frase{}, false
		}
		if len(s.descartadas) > 0 {
			f := s.descartadas[0]
			s.descartadas[0] = frase{}
			s.descartadas = s.descartadas[1:]
			s.cond.Broadcast()
			return f, true
		}
		if len(s.cola) > 0 {
			f := s.cola[0]
			s.cola[0] = frase{}
			s.cola = s.cola[1:]
			return f, true
		}
		if s.colaCerrada {
			return frase{}, false
		}
		s.cond.Wait()
	}
}

// trabajar envía las frases al servidor en orden y emite sus eventos.
func (s *session) trabajar() {
	defer close(s.done)
	for {
		f, ok := s.siguiente()
		if !ok {
			return
		}
		if f.descartada {
			if !s.em.Send(engine.Event{
				Kind:    engine.Failed,
				ID:      f.id,
				Channel: s.opts.Channel,
				Start:   f.inicio,
				End:     f.fin,
				Err:     errColaLlena,
			}) {
				return
			}
			continue
		}
		if !s.transcribir(f) {
			return
		}
	}
}

// transcribir envía una frase al servidor, con un reintento si el fallo lo merece, y
// emite un Final por cada segmento de la respuesta o un Failed con el tramo de la frase.
// Devuelve false si la sesión ha terminado y no se pueden emitir más eventos.
func (s *session) transcribir(f frase) bool {
	var (
		resp respuesta
		err  error
	)
	for intento := 0; intento < 2; intento++ {
		resp, err = s.eng.peticion(s.ctx, f, s.opts.Language)
		if err == nil || s.ctx.Err() != nil || !reintentable(err) {
			break
		}
		t := time.NewTimer(esperaReintento)
		select {
		case <-t.C:
		case <-s.ctx.Done():
			t.Stop()
		}
		if s.ctx.Err() != nil {
			break
		}
	}

	s.mu.Lock()
	s.pendiente -= f.duracion()
	s.mu.Unlock()

	if s.ctx.Err() != nil {
		return false
	}
	if err != nil {
		return s.em.Send(engine.Event{
			Kind:    engine.Failed,
			ID:      f.id,
			Channel: s.opts.Channel,
			Start:   f.inicio,
			End:     f.fin,
			Err:     err,
		})
	}
	for _, ev := range eventos(f, resp, s.opts.Channel, s.nuevoID) {
		if !s.em.Send(ev) {
			return false
		}
	}
	return true
}

// nuevoID devuelve el siguiente ID de intervención del canal.
func (s *session) nuevoID() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.contador++
	return fmt.Sprintf("%s-%04d", s.opts.Channel, s.contador)
}

// eventos convierte la respuesta del servidor en los eventos finales de una frase: uno
// por cada segmento con texto, con sus horas dentro de la frase. Si la respuesta no trae
// segmentos con texto pero sí un texto global, es un solo final que ocupa toda la frase.
// Si no hay texto, no hay eventos.
func eventos(f frase, r respuesta, ch engine.Channel, nuevoID func() string) []engine.Event {
	dur := f.duracion()
	var evs []engine.Event
	id := f.id
	for _, seg := range r.Segments {
		texto := strings.TrimSpace(seg.Text)
		if texto == "" {
			continue
		}
		if len(evs) > 0 {
			id = nuevoID()
		}
		inicio := f.inicio + ajusta(segundos(seg.Start), dur)
		fin := f.inicio + ajusta(segundos(seg.End), dur)
		if fin <= inicio {
			// El servidor ha dado unas horas que no valen: se usa el tramo de la frase.
			inicio, fin = f.inicio, f.fin
		}
		evs = append(evs, engine.Event{
			Kind:    engine.Final,
			ID:      id,
			Channel: ch,
			Start:   inicio,
			End:     fin,
			Text:    texto,
		})
	}
	if len(evs) == 0 {
		if texto := strings.TrimSpace(r.Text); texto != "" {
			evs = append(evs, engine.Event{
				Kind:    engine.Final,
				ID:      id,
				Channel: ch,
				Start:   f.inicio,
				End:     f.fin,
				Text:    texto,
			})
		}
	}
	return evs
}

// segundos convierte en duración los segundos de un segmento de la respuesta.
func segundos(s float64) time.Duration {
	if math.IsNaN(s) || math.IsInf(s, 0) || s < 0 {
		return 0
	}
	return time.Duration(s * float64(time.Second))
}

// ajusta deja una duración dentro del tramo [0, dur].
func ajusta(d, dur time.Duration) time.Duration {
	if d < 0 {
		return 0
	}
	if d > dur {
		return dur
	}
	return d
}
