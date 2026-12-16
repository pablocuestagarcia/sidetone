package timeline

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"sync"
	"time"

	"github.com/pablocuestagarcia/sidetone/internal/engine"
)

// linea es una línea del diario.
type linea struct {
	// Tipo es "final" o "fallo".
	Tipo string `json:"t"`
	// ID es el identificador de la intervención.
	ID string `json:"id"`
	// Canal es el canal del que procede.
	Canal string `json:"canal"`
	// InicioMS y FinMS son las horas de la intervención en milisegundos desde el
	// principio de la llamada.
	InicioMS int64 `json:"inicio_ms"`
	FinMS    int64 `json:"fin_ms"`
	// Texto es lo que se transcribió. Solo en los finales.
	Texto string `json:"texto,omitempty"`
	// Error es el motivo del fallo. Solo en los fallos.
	Error string `json:"error,omitempty"`
}

// Journal es el diario de eventos de la llamada: una línea JSON por intervención
// definitiva, sincronizada a disco en cuanto se escribe. Es una salida más de la línea
// de tiempo: recibe cada cambio y guarda solo los finales y los fallos.
//
// El diario es lo que permite reconstruir el Markdown después de un cierre brusco.
type Journal struct {
	mu   sync.Mutex
	f    *os.File
	enc  *json.Encoder
	path string
}

var _ Sink = (*Journal)(nil)

// NewJournal abre el diario en el fichero indicado. Lo crea si no existe y lo abre en
// modo añadido, para no pisar un diario anterior.
func NewJournal(path string) (*Journal, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return nil, fmt.Errorf("timeline: abrir el diario %s: %w", path, err)
	}
	return &Journal{
		f:    f,
		enc:  json.NewEncoder(f),
		path: path,
	}, nil
}

// Path devuelve la ruta del diario.
func (j *Journal) Path() string { return j.path }

// Update escribe la intervención en el diario si es definitiva. Los parciales no se
// guardan.
func (j *Journal) Update(u Utterance) error {
	if !u.Final {
		return nil
	}
	l := linea{
		Tipo:     "final",
		ID:       u.ID,
		Canal:    string(u.Channel),
		InicioMS: u.Start.Milliseconds(),
		FinMS:    u.End.Milliseconds(),
		Texto:    u.Text,
	}
	if u.Err != "" {
		l.Tipo = "fallo"
		l.Texto = ""
		l.Error = u.Err
	}

	j.mu.Lock()
	defer j.mu.Unlock()
	if err := j.enc.Encode(l); err != nil {
		return fmt.Errorf("timeline: escribir en el diario %s: %w", j.path, err)
	}
	// Se sincroniza en cuanto se escribe: si el programa muere de golpe, el diario
	// sirve para reconstruir el Markdown.
	if err := j.f.Sync(); err != nil {
		return fmt.Errorf("timeline: sincronizar el diario %s: %w", j.path, err)
	}
	return nil
}

// Close cierra el diario. Es idempotente.
func (j *Journal) Close(Summary) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.f == nil {
		return nil
	}
	err := j.f.Close()
	j.f = nil
	if err != nil {
		return fmt.Errorf("timeline: cerrar el diario %s: %w", j.path, err)
	}
	return nil
}

// ReadJournal lee un diario y devuelve las intervenciones que contiene, en el orden en
// que se escribieron.
func ReadJournal(path string) ([]Utterance, error) {
	f, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("timeline: abrir el diario %s: %w", path, err)
	}
	defer func() { _ = f.Close() }()

	var out []Utterance
	escan := bufio.NewScanner(f)
	escan.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	numero := 0
	for escan.Scan() {
		numero++
		texto := escan.Bytes()
		if len(texto) == 0 {
			continue
		}
		var l linea
		if err := json.Unmarshal(texto, &l); err != nil {
			return nil, fmt.Errorf("timeline: el diario %s tiene una línea ilegible en la %d: %w", path, numero, err)
		}
		u := Utterance{
			ID:      l.ID,
			Channel: engine.Channel(l.Canal),
			Speaker: -1,
			Start:   time.Duration(l.InicioMS) * time.Millisecond,
			End:     time.Duration(l.FinMS) * time.Millisecond,
			Text:    l.Texto,
			Final:   true,
			Err:     l.Error,
		}
		out = append(out, u)
	}
	if err := escan.Err(); err != nil {
		return nil, fmt.Errorf("timeline: leer el diario %s: %w", path, err)
	}
	return out, nil
}
