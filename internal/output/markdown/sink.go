package markdown

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"

	"github.com/pablocuestagarcia/sidetone/internal/timeline"
)

// Write escribe el Markdown de forma atómica: crea un fichero temporal en el mismo
// directorio, lo sincroniza, le da permisos 0600 y lo renombra sobre path. Así quien lea
// path ve siempre la versión anterior o la nueva, nunca una a medias.
func Write(path string, us []timeline.Utterance, s timeline.Summary) error {
	return escribirAtomico(path, Render(us, s))
}

func escribirAtomico(path string, data []byte) error {
	dir := filepath.Dir(path)
	base := filepath.Base(path)
	f, err := os.CreateTemp(dir, "."+base+".*.tmp")
	if err != nil {
		return fmt.Errorf("no se puede crear el temporal del Markdown: %w", err)
	}
	tmp := f.Name()
	limpio := false
	defer func() {
		if !limpio {
			_ = os.Remove(tmp)
		}
	}()

	if err := f.Chmod(0o600); err != nil {
		_ = f.Close()
		return fmt.Errorf("no se pueden fijar los permisos del Markdown: %w", err)
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return fmt.Errorf("no se puede escribir el Markdown: %w", err)
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return fmt.Errorf("no se puede sincronizar el Markdown: %w", err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("no se puede cerrar el Markdown: %w", err)
	}
	if err := os.Rename(tmp, path); err != nil {
		return fmt.Errorf("no se puede renombrar el Markdown: %w", err)
	}
	limpio = true
	return nil
}

// Sink mantiene la lista de intervenciones finales de la llamada y reescribe el fichero
// Markdown en cada una. Los parciales no se guardan.
type Sink struct {
	mu      sync.Mutex
	path    string
	summary timeline.Summary // Inicio, Titulo, Motor e Idioma son fijos
	utters  map[string]timeline.Utterance
}

// NewSink crea el fichero con la cabecera de una llamada en curso. De s solo se conservan
// Inicio, Titulo, Motor e Idioma: Fin y Hablantes se conocen al cerrar y llegan en Close.
func NewSink(path string, s timeline.Summary) (*Sink, error) {
	base := timeline.Summary{
		Inicio: s.Inicio,
		Titulo: s.Titulo,
		Motor:  s.Motor,
		Idioma: s.Idioma,
	}
	if err := escribirAtomico(path, Render(nil, base)); err != nil {
		return nil, err
	}
	return &Sink{
		path:    path,
		summary: base,
		utters:  make(map[string]timeline.Utterance),
	}, nil
}

// Update guarda la última versión de la intervención y, si es final, reescribe el fichero
// entero. Los parciales y las actualizaciones no finales no tocan el disco.
func (s *Sink) Update(u timeline.Utterance) error {
	if !u.Final {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.utters[u.ID] = u
	if err := s.reescribir(); err != nil {
		return err
	}
	return nil
}

// Close fija la hora de fin y el número de hablantes en la cabecera y escribe la versión
// definitiva. Si la llamada sigue en curso (summary.Fin cero), la cabecera sigue sin esos
// campos.
func (s *Sink) Close(summary timeline.Summary) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.summary.Fin = summary.Fin
	s.summary.Hablantes = summary.Hablantes
	return s.reescribir()
}

// reescribir escribe una versión atómica del fichero con el estado actual. Se llama con el
// mutex tomado.
func (s *Sink) reescribir() error {
	us := make([]timeline.Utterance, 0, len(s.utters))
	for _, u := range s.utters {
		us = append(us, u)
	}
	return escribirAtomico(s.path, Render(us, s.summary))
}
