package engine

import (
	"context"
	"fmt"
	"time"
)

// Channel identifica el canal de audio del que procede una intervención.
type Channel string

const (
	// Yo es el canal del micrófono: lo que dice la persona que usa el programa.
	Yo Channel = "yo"
	// Ellos es el canal del monitor de la salida: lo que suena por los auriculares.
	Ellos Channel = "ellos"
)

// Valid indica si c es uno de los dos canales de una llamada.
func (c Channel) Valid() bool {
	return c == Yo || c == Ellos
}

// Capabilities describe lo que ofrece un motor.
type Capabilities struct {
	// Streaming indica que el motor emite parciales mientras se habla.
	Streaming bool
	// Diarization indica que el motor también sabe repartir un audio entre hablantes
	// (cumple diarize.Diarizer).
	Diarization bool
}

// Engine es un backend de transcripción. Una instancia sirve a toda la llamada, y de ella
// se abre una sesión por canal.
type Engine interface {
	// Name devuelve el nombre con el que está registrado el motor.
	Name() string
	// Capabilities describe lo que ofrece el motor.
	Capabilities() Capabilities
	// Check comprueba que el backend responde y está listo para abrir sesiones.
	Check(ctx context.Context) error
	// Open abre una sesión para un canal. El contexto se usa para las peticiones al
	// backend mientras la sesión está abierta: cancelarlo la corta.
	Open(ctx context.Context, o SessionOptions) (Session, error)
}

// SessionOptions son las opciones de una sesión.
type SessionOptions struct {
	// Channel es el canal que transcribe la sesión.
	Channel Channel
	// Language es el idioma del audio: "es", "en" o "" si el motor lo detecta.
	Language string
	// Offset es el retraso de la primera muestra del canal respecto al inicio de la
	// llamada. Las horas de los eventos de la sesión incluyen este retraso.
	Offset time.Duration
}

// Session recibe el audio continuo de un canal y devuelve sus intervenciones.
type Session interface {
	// Write añade audio PCM de 16 bits, mono, a 16 kHz y sin huecos. No espera al backend
	// (como mucho tarda lo que dura el bloque) y no retiene el búfer: el llamante puede
	// reutilizarlo cuando vuelve. Devuelve error solo si la sesión ya no puede recibir
	// audio; un fallo del backend se comunica con un evento Failed.
	Write(pcm []int16) error
	// Events entrega parciales, finales y fallos. Devuelve siempre el mismo canal, que se
	// cierra cuando Close termina.
	Events() <-chan Event
	// Close procesa lo pendiente, espera al backend y cierra Events. Llamarlo dos veces no
	// falla. Si nadie lee Events, no se queda bloqueado: descarta lo que no se pueda
	// entregar.
	Close() error
}

// Pending es una interfaz opcional que puede cumplir una Session para informar del audio
// que ya ha recibido y todavía no ha resuelto: el que espera en su cola y el que se está
// enviando al backend. El orquestador la usa para la barra de estado y para no saturar al
// motor cuando reproduce un fichero a toda velocidad. No forma parte de Session: una
// sesión que no la cumpla se trata como si no tuviera nada pendiente.
type Pending interface {
	Pending() time.Duration
}

// EventKind es el tipo de un evento de una sesión.
type EventKind int

const (
	// Partial es el texto provisional de una intervención abierta.
	Partial EventKind = iota
	// Final es el texto definitivo de una intervención.
	Final
	// Failed indica que un tramo no se pudo transcribir.
	Failed
)

// String devuelve el nombre del tipo de evento.
func (k EventKind) String() string {
	switch k {
	case Partial:
		return "partial"
	case Final:
		return "final"
	case Failed:
		return "failed"
	}
	return fmt.Sprintf("EventKind(%d)", int(k))
}

// Event es una intervención o un fallo de una sesión.
type Event struct {
	// Kind es el tipo de evento.
	Kind EventKind
	// ID identifica la intervención: es el mismo en todos sus parciales y en su final, y
	// no se repite en un canal durante toda la llamada.
	ID string
	// Channel es el canal de la sesión.
	Channel Channel
	// Start es el inicio de la intervención en tiempo de la llamada (incluye el Offset).
	Start time.Duration
	// End es el final de la intervención en tiempo de la llamada.
	End time.Duration
	// Text es el texto de la intervención; vacío en Failed.
	Text string
	// Err es el motivo del fallo; solo en Failed.
	Err error
}
