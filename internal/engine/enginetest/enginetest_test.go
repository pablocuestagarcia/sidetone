package enginetest

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"sync"
	"testing"
	"time"

	"github.com/pablocuestagarcia/sidetone/internal/audio"
	"github.com/pablocuestagarcia/sidetone/internal/engine"
	"github.com/pablocuestagarcia/sidetone/internal/vad"
)

func TestSpeechEsVoz(t *testing.T) {
	silencio := audio.Silence(audio.DurationToSamples(Gap))
	casos := []struct {
		nombre string
		pcm    []int16
		frases int
	}{
		{"voz", append(Speech(1200*time.Millisecond), silencio...), 1},
		{"voz larga", append(Speech(6*time.Second), silencio...), 1},
		{"silencio", audio.Silence(audio.DurationToSamples(3 * time.Second)), 0},
		{"tono constante", append(audio.Tone(audio.DurationToSamples(3*time.Second), 440, 0.3), silencio...), 0},
	}
	for _, c := range casos {
		t.Run(c.nombre, func(t *testing.T) {
			s := vad.New(vad.DefaultConfig())
			for i := 0; i < len(c.pcm); i += audio.BlockSamples {
				s.Write(c.pcm[i:min(i+audio.BlockSamples, len(c.pcm))])
			}
			s.Close()
			var frases int
			for range s.Segments() {
				frases++
			}
			if frases != c.frases {
				t.Errorf("el segmentador ha encontrado %d frases, se esperaban %d", frases, c.frases)
			}
		})
	}
}

// defecto es el fallo a propósito que se le pone al motor de pruebas.
type defecto int

const (
	sinCerrar       defecto = iota // Close no cierra el canal de eventos
	invierteTiempos                // los eventos salen con Start y End cambiados
	hablaEnSilencio                // emite una intervención aunque el audio sea silencio
)

// TestMotorRotoFallaLaBateria comprueba que la batería detecta a un motor defectuoso: si
// un motor mal hecho la pasara, la batería no valdría para nada.
func TestMotorRotoFallaLaBateria(t *testing.T) {
	casos := []struct {
		nombre  string
		defecto defecto
		falla   string
	}{
		{"no cierra Events", sinCerrar, "close"},
		{"invierte los tiempos", invierteTiempos, "tiempos"},
		{"habla en el silencio", hablaEnSilencio, "silencio"},
	}
	for _, c := range casos {
		t.Run(c.nombre, func(t *testing.T) {
			// Con un motor que no cierra los eventos, los casos que esperan al cierre
			// agotarían la espera normal uno tras otro.
			anterior := esperaEventos
			esperaEventos = 300 * time.Millisecond
			defer func() { esperaEventos = anterior }()

			fallos := ejecutar(func(TB) Harness { return nuevoMotorRoto(c.defecto) })
			if len(fallos) == 0 {
				t.Fatal("la batería no ha encontrado ningún fallo en un motor defectuoso")
			}
			if _, ok := fallos[c.falla]; !ok {
				t.Errorf("el caso %q no ha fallado; han fallado: %v", c.falla, nombres(fallos))
			}
		})
	}
}

// TestElSilencioSeDetectaSiempre comprueba que la batería ve siempre el defecto de hablar
// en el silencio. Con el evento en una goroutine dependía de la planificación y el
// defecto se escapaba a veces.
func TestElSilencioSeDetectaSiempre(t *testing.T) {
	anterior := esperaEventos
	esperaEventos = 300 * time.Millisecond
	defer func() { esperaEventos = anterior }()

	for vuelta := range 10 {
		fallos := ejecutar(func(TB) Harness { return nuevoMotorRoto(hablaEnSilencio) })
		if _, ok := fallos["silencio"]; !ok {
			t.Fatalf("en la vuelta %d el defecto no se ha detectado; han fallado: %v",
				vuelta, nombres(fallos))
		}
	}
}

// errFatal es el valor con el que termina un caso cuando el TB de registro recibe un Fatalf.
var errFatal = errors.New("errFatal en la batería")

// registro es un TB que apunta los fallos en vez de darlos por buenos.
type registro struct {
	mu     sync.Mutex
	fallos []string
}

func (r *registro) Helper()                  {}
func (r *registro) Cleanup(func())           {}
func (r *registro) Context() context.Context { return context.Background() }

func (r *registro) Error(args ...any) { r.add(fmt.Sprint(args...)) }

func (r *registro) Errorf(format string, args ...any) { r.add(fmt.Sprintf(format, args...)) }

func (r *registro) Fatalf(format string, args ...any) {
	r.add(fmt.Sprintf(format, args...))
	panic(errFatal)
}

func (r *registro) add(msg string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.fallos = append(r.fallos, msg)
}

// ejecutar pasa todos los casos de la batería a los motores que crea f y devuelve los
// mensajes de error de cada caso que ha fallado.
func ejecutar(f Factory) map[string][]string {
	fallos := map[string][]string{}
	for _, c := range checks {
		r := &registro{}
		func() {
			defer func() {
				if p := recover(); p != nil && p != errFatal {
					panic(p)
				}
			}()
			c.funcion(r, f)
		}()
		if len(r.fallos) > 0 {
			fallos[c.nombre] = r.fallos
		}
	}
	return fallos
}

// nombres devuelve los nombres de los casos que han fallado, ordenados.
func nombres(fallos map[string][]string) []string {
	var ns []string
	for n := range fallos {
		ns = append(ns, n)
	}
	sort.Strings(ns)
	return ns
}

// eventoGuion es una intervención del guion de una sesión del motor roto.
type eventoGuion struct {
	id          string
	inicio, fin time.Duration
	texto       string
}

// motorRoto es un motor de pruebas con un defecto a propósito. Por lo demás se comporta
// como un motor por frases: cada sesión tiene su guion y emite cada intervención cuando
// ha recibido audio hasta su final.
type motorRoto struct {
	defecto defecto

	mu       sync.Mutex
	cond     *sync.Cond
	delay    time.Duration
	fallo    error
	sesiones []*sesionRota
	reloj    int
}

func nuevoMotorRoto(d defecto) Harness {
	m := &motorRoto{defecto: d}
	m.cond = sync.NewCond(&m.mu)
	return Harness{
		Engine:   m,
		Say:      m.say,
		Fail:     m.setFallo,
		Delay:    m.setDelay,
		Received: m.received,
	}
}

func (m *motorRoto) Name() string                      { return "roto" }
func (m *motorRoto) Capabilities() engine.Capabilities { return engine.Capabilities{} }
func (m *motorRoto) Check(context.Context) error       { return nil }

func (m *motorRoto) Open(ctx context.Context, o engine.SessionOptions) (engine.Session, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.reloj++
	s := &sesionRota{
		m:    m,
		ctx:  ctx,
		opts: o,
		em:   engine.NewEmitter(ctx, 0),
		done: make(chan struct{}),
		uso:  m.reloj,
	}
	m.sesiones = append(m.sesiones, s)
	go s.run()
	return s, nil
}

func (m *motorRoto) setDelay(d time.Duration) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.delay = d
}

func (m *motorRoto) setFallo(err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.fallo = err
}

func (m *motorRoto) received(ch engine.Channel) []int16 {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, s := range m.sesiones {
		if s.opts.Channel == ch {
			return append([]int16(nil), s.recibido...)
		}
	}
	return nil
}

// say añade una intervención al guion de la sesión abierta menos usada y devuelve el audio
// que la produce.
func (m *motorRoto) say(text string) []int16 {
	pcm := Speech(1200 * time.Millisecond)
	m.mu.Lock()
	defer m.mu.Unlock()
	var s *sesionRota
	for _, c := range m.sesiones {
		if c.cerrado {
			continue
		}
		if s == nil || c.uso < s.uso {
			s = c
		}
	}
	if s == nil {
		return pcm
	}
	inicio := s.cursor
	fin := inicio + audio.SamplesToDuration(len(pcm))
	s.guion = append(s.guion, eventoGuion{
		id:     fmt.Sprintf("%s-%04d", s.opts.Channel, len(s.guion)+1),
		inicio: inicio,
		fin:    fin,
		texto:  text,
	})
	s.cursor = fin + Gap
	m.reloj++
	s.uso = m.reloj
	m.cond.Broadcast()
	return pcm
}

// sesionRota es la sesión de un canal del motor roto.
type sesionRota struct {
	m    *motorRoto
	ctx  context.Context
	opts engine.SessionOptions
	em   *engine.Emitter
	done chan struct{}

	guion    []eventoGuion
	idx      int
	cursor   time.Duration
	uso      int
	total    int64
	recibido []int16
	hablado  bool
	cerrado  bool
	once     sync.Once
}

func (s *sesionRota) Write(pcm []int16) error {
	s.m.mu.Lock()
	defer s.m.mu.Unlock()
	if s.cerrado {
		return errors.New("roto: la sesión está cerrada")
	}
	if err := s.ctx.Err(); err != nil {
		return err
	}
	s.recibido = append(s.recibido, pcm...)
	s.total += int64(len(pcm))
	if s.m.defecto == hablaEnSilencio && !s.hablado {
		s.hablado = true
		// El evento se emite de forma síncrona: en una goroutine, el cierre de la sesión
		// puede llegar antes y el emisor descartaría el evento, con lo que la batería no
		// detectaría el defecto. La cola del emisor va de 256 y no se llena, así que
		// escribir no se bloquea.
		s.em.Send(engine.Event{
			Kind:    engine.Final,
			ID:      "inventado",
			Channel: s.opts.Channel,
			Start:   s.opts.Offset,
			End:     s.opts.Offset + time.Second,
			Text:    "inventado",
		})
	}
	s.m.cond.Broadcast()
	return nil
}

func (s *sesionRota) Events() <-chan engine.Event { return s.em.Events() }

func (s *sesionRota) Close() error {
	s.once.Do(func() {
		s.m.mu.Lock()
		s.cerrado = true
		s.m.cond.Broadcast()
		s.m.mu.Unlock()
		<-s.done
		if s.m.defecto != sinCerrar {
			s.em.Close(engine.DefaultCloseGrace)
		}
	})
	return nil
}

func (s *sesionRota) run() {
	defer close(s.done)
	stop := context.AfterFunc(s.ctx, func() {
		s.m.mu.Lock()
		s.m.cond.Broadcast()
		s.m.mu.Unlock()
	})
	defer stop()

	for {
		var (
			ev    eventoGuion
			delay time.Duration
			fallo error
		)
		s.m.mu.Lock()
		for {
			if s.ctx.Err() != nil {
				s.m.mu.Unlock()
				return
			}
			if s.idx < len(s.guion) && s.total >= int64(audio.DurationToSamples(s.guion[s.idx].fin)) {
				ev = s.guion[s.idx]
				s.idx++
				delay, fallo = s.m.delay, s.m.fallo
				break
			}
			if s.cerrado {
				s.m.mu.Unlock()
				return
			}
			s.m.cond.Wait()
		}
		s.m.mu.Unlock()

		if delay > 0 {
			t := time.NewTimer(delay)
			select {
			case <-t.C:
			case <-s.ctx.Done():
				t.Stop()
				return
			}
		}
		e := engine.Event{
			Kind:    engine.Final,
			ID:      ev.id,
			Channel: s.opts.Channel,
			Start:   s.opts.Offset + ev.inicio,
			End:     s.opts.Offset + ev.fin,
			Text:    ev.texto,
		}
		if s.m.defecto == invierteTiempos {
			e.Start, e.End = e.End, e.Start
		}
		if fallo != nil {
			e.Kind = engine.Failed
			e.Text = ""
			e.Err = fallo
		}
		if !s.em.Send(e) {
			return
		}
	}
}
