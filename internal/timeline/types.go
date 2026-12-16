package timeline

import (
	"strconv"
	"time"

	"github.com/pablocuestagarcia/sidetone/internal/engine"
)

// Utterance es una intervención de la llamada.
type Utterance struct {
	// ID identifica la intervención; es el mismo en todos sus parciales y en su final.
	ID string
	// Channel es el canal del que procede.
	Channel engine.Channel
	// Speaker es el hablante dentro del canal de «ellos» tras la diarización (1, 2, …);
	// -1 mientras no se ha diarizado.
	Speaker int
	// Start es el inicio de la intervención, en tiempo de la llamada.
	Start time.Duration
	// End es el final de la intervención, en tiempo de la llamada.
	End time.Duration
	// Text es el texto de la intervención.
	Text string
	// Final indica que el texto es definitivo. Los parciales tienen Final falso.
	Final bool
	// Err es el motivo por el que un tramo no se pudo transcribir; vacío si se transcribió.
	Err string
}

// Label devuelve el nombre del hablante de una intervención: «Yo», «Ellos» o «Ellos N».
// total es el número de hablantes de «ellos» que hay en la llamada (0 si no se ha
// diarizado); con uno solo, el canal de «ellos» se queda en «Ellos».
func Label(u Utterance, total int) string {
	if u.Channel == engine.Yo {
		return "Yo"
	}
	if u.Speaker < 1 || total == 1 {
		return "Ellos"
	}
	return "Ellos " + strconv.Itoa(u.Speaker)
}

// Summary es el resumen de la llamada.
type Summary struct {
	// Inicio es la hora de inicio de la llamada.
	Inicio time.Time
	// Fin es la hora de fin; cero mientras la llamada sigue en curso.
	Fin time.Time
	// Titulo es el título de la llamada; puede estar vacío.
	Titulo string
	// Motor es el nombre del motor con el que se transcribe.
	Motor string
	// Idioma es el idioma de la transcripción.
	Idioma string
	// Hablantes es el número de hablantes de «ellos» que ha encontrado la diarización;
	// 0 si no se ha diarizado.
	Hablantes int
}

// Duracion devuelve la duración de la llamada; 0 si sigue en curso.
func (s Summary) Duracion() time.Duration {
	if s.Fin.IsZero() || s.Fin.Before(s.Inicio) {
		return 0
	}
	return s.Fin.Sub(s.Inicio)
}

// Sink recibe los cambios de la línea de tiempo.
type Sink interface {
	// Update avisa de una intervención nueva o del cambio de una existente (un parcial
	// que pasa a final, por ejemplo). Se llama en orden de llegada.
	Update(u Utterance) error
	// Close avisa de que la llamada ha terminado y entrega su resumen.
	Close(summary Summary) error
}

// Status es el estado instantáneo de la llamada.
type Status struct {
	// Ahora es el tiempo transcurrido desde el inicio de la llamada.
	Ahora time.Duration
	// NivelYo y NivelEllos son los niveles RMS de cada canal, en dBFS.
	NivelYo, NivelEllos float64
	// Cola es el audio pendiente de enviar al motor.
	Cola time.Duration
	// Avisos son los mensajes que hay que mostrar: motor caído, poco disco, canal mudo…
	Avisos []string
}

// StatusSink recibe el estado de la llamada mientras ocurre.
type StatusSink interface {
	Status(s Status)
}
