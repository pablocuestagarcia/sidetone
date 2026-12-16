package timeline

import (
	"errors"
	"log/slog"
	"sync"

	"github.com/pablocuestagarcia/sidetone/internal/engine"
)

// DefaultCapacidad es el número de eventos que caben en la cola de la línea de tiempo.
const DefaultCapacidad = 256

// Options configura la línea de tiempo.
type Options struct {
	// Sinks son las salidas que reciben cada cambio de la línea de tiempo.
	Sinks []Sink
	// Estados son las salidas que reciben el estado instantáneo de la llamada.
	Estados []StatusSink
	// Journal es el diario de eventos. Si no es nil, se añade a las salidas: es una
	// salida más.
	Journal *Journal
	// Capacidad es el número de eventos que caben en la cola. Con cero o menos, la de
	// por defecto.
	Capacidad int
	// Logger recibe los avisos de las salidas que fallan. Si es nil, no se avisa.
	Logger *slog.Logger
}

// Timeline mantiene las intervenciones de la llamada y las reparte a las salidas.
//
// Hay una goroutine que es la única dueña del estado: los eventos entran por un canal y
// se procesan en orden, así que no hace falta ningún mutex para las intervenciones. Las
// salidas llevan su propio mutex, porque las llama esa misma goroutine.
//
// Un parcial y su final comparten ID: cuando llega el final, sustituye al parcial. Un
// fallo se guarda como intervención definitiva sin texto, con el motivo en Err.
type Timeline struct {
	eventos chan engine.Event
	sinks   []Sink
	estados []StatusSink

	mu     sync.Mutex
	utters map[string]Utterance
	logger *slog.Logger

	cierre    sync.Once
	terminado chan struct{}
}

// New crea la línea de tiempo y arranca su goroutine.
func New(o Options) *Timeline {
	capacidad := o.Capacidad
	if capacidad < 1 {
		capacidad = DefaultCapacidad
	}
	t := &Timeline{
		eventos:   make(chan engine.Event, capacidad),
		sinks:     append([]Sink(nil), o.Sinks...),
		estados:   append([]StatusSink(nil), o.Estados...),
		utters:    make(map[string]Utterance),
		logger:    o.Logger,
		terminado: make(chan struct{}),
	}
	if o.Journal != nil {
		t.sinks = append(t.sinks, o.Journal)
	}
	go t.run()
	return t
}

// Add entrega un evento a la línea de tiempo. Espera si la cola está llena: es la
// presión hacia atrás que avisa al motor de que va retrasado.
func (t *Timeline) Add(ev engine.Event) {
	t.eventos <- ev
}

// Status reparte el estado de la llamada a las salidas que lo quieren.
func (t *Timeline) Status(s Status) {
	for _, sink := range t.estados {
		sink.Status(s)
	}
}

// Intervenciones devuelve una copia de las intervenciones que hay ahora mismo.
func (t *Timeline) Intervenciones() []Utterance {
	t.mu.Lock()
	defer t.mu.Unlock()
	out := make([]Utterance, 0, len(t.utters))
	for _, u := range t.utters {
		out = append(out, u)
	}
	return out
}

// Close cierra la línea de tiempo: vacía lo pendiente, avisa a las salidas del resumen de
// la llamada y las cierra. Es idempotente.
func (t *Timeline) Close(summary Summary) error {
	t.cierre.Do(func() {
		close(t.eventos)
		<-t.terminado
	})
	var errs []error
	for _, sink := range t.sinks {
		if err := sink.Close(summary); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// run procesa los eventos en orden. Es la única goroutine que toca el estado.
func (t *Timeline) run() {
	defer close(t.terminado)
	for ev := range t.eventos {
		u, ok := t.aplicar(ev)
		if !ok {
			continue
		}
		if u.Final {
			t.registra(u)
		}
		for _, sink := range t.sinks {
			if err := sink.Update(u); err != nil && t.logger != nil {
				t.logger.Warn("una salida de la llamada ha fallado", "error", err)
			}
		}
	}
}

// registra deja en el registro del programa lo que ha pasado con cada intervención
// definitiva: qué se transcribió y qué no. El texto no se escribe nunca: es
// confidencial.
func (t *Timeline) registra(u Utterance) {
	if t.logger == nil {
		return
	}
	attrs := []any{
		"id", u.ID,
		"canal", string(u.Channel),
		"inicio_ms", u.Start.Milliseconds(),
		"fin_ms", u.End.Milliseconds(),
	}
	if u.Err != "" {
		attrs = append(attrs, "error", u.Err)
		t.logger.Warn("intervencion", attrs...)
		t.logger.Warn("aviso", "aviso", "el motor ha fallado en un tramo")
		return
	}
	t.logger.Info("intervencion", attrs...)
}

// aplicar guarda el evento en el estado y devuelve la intervención actualizada.
func (t *Timeline) aplicar(ev engine.Event) (Utterance, bool) {
	if ev.ID == "" || !ev.Channel.Valid() {
		return Utterance{}, false
	}
	u := Utterance{
		ID:      ev.ID,
		Channel: ev.Channel,
		Speaker: -1,
		Start:   ev.Start,
		End:     ev.End,
		Text:    ev.Text,
		Final:   ev.Kind == engine.Final,
	}
	if ev.Kind == engine.Failed {
		u.Final = true
		u.Text = ""
		if ev.Err != nil {
			u.Err = ev.Err.Error()
		}
	}

	t.mu.Lock()
	if previa, ok := t.utters[ev.ID]; ok && previa.Speaker > 0 {
		// El hablante lo pone la diarización: si ya se sabe, no se pierde.
		u.Speaker = previa.Speaker
	}
	t.utters[ev.ID] = u
	t.mu.Unlock()

	return u, true
}
