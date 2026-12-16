package record

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/pablocuestagarcia/sidetone/internal/engine"
)

// Meta es la ficha de la llamada (llamada.json).
type Meta struct {
	Inicio  time.Time                      `json:"inicio"`
	Fin     time.Time                      `json:"fin,omitempty"`
	Titulo  string                         `json:"titulo,omitempty"`
	Motor   string                         `json:"motor"`
	Idioma  string                         `json:"idioma"`
	Canales map[engine.Channel]ChannelMeta `json:"canales"`
	Version string                         `json:"version"`
}

// ChannelMeta son los datos de un canal en la ficha.
type ChannelMeta struct {
	Dispositivo         string `json:"dispositivo"`
	OffsetMS            int64  `json:"offset_ms"`
	SilencioInsertadoMS int64  `json:"silencio_insertado_ms"`
}

// MarshalJSON omite el campo fin mientras la llamada sigue en curso. No basta con
// omitempty: encoding/json no considera vacío un time.Time cero y escribiría una fecha
// del año 1.
func (m Meta) MarshalJSON() ([]byte, error) {
	type metaJSON struct {
		Inicio  time.Time                      `json:"inicio"`
		Fin     *time.Time                     `json:"fin,omitempty"`
		Titulo  string                         `json:"titulo,omitempty"`
		Motor   string                         `json:"motor"`
		Idioma  string                         `json:"idioma"`
		Canales map[engine.Channel]ChannelMeta `json:"canales"`
		Version string                         `json:"version"`
	}
	channels := m.Canales
	if channels == nil {
		channels = map[engine.Channel]ChannelMeta{}
	}
	f := metaJSON{
		Inicio:  m.Inicio,
		Titulo:  m.Titulo,
		Motor:   m.Motor,
		Idioma:  m.Idioma,
		Canales: channels,
		Version: m.Version,
	}
	if !m.Fin.IsZero() {
		fin := m.Fin
		f.Fin = &fin
	}
	return json.Marshal(f)
}

// cloneMeta copia la ficha para que quien la llama no pueda cambiar lo que se escribe.
func cloneMeta(m Meta) Meta {
	channels := make(map[engine.Channel]ChannelMeta, len(m.Canales))
	for ch, cm := range m.Canales {
		channels[ch] = cm
	}
	m.Canales = channels
	return m
}

// WriteMeta escribe la ficha de forma atómica (temporal y renombrado), permisos 0600.
func (c *Call) WriteMeta(m Meta) error {
	m = cloneMeta(m)
	if m.Canales == nil {
		m.Canales = map[engine.Channel]ChannelMeta{}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.meta = m
	return c.writeMetaLocked(c.meta)
}

// SetChannelMeta actualiza los datos de un canal en la ficha y la reescribe.
func (c *Call) SetChannelMeta(ch engine.Channel, m ChannelMeta) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.meta.Canales == nil {
		c.meta.Canales = map[engine.Channel]ChannelMeta{}
	}
	c.meta.Canales[ch] = m
	return c.writeMetaLocked(c.meta)
}

// writeMetaLocked escribe la ficha en un fichero temporal y lo renombra sobre el
// definitivo, para que nunca se vea a medias. Se llama con el mutex tomado.
func (c *Call) writeMetaLocked(m Meta) error {
	m = cloneMeta(m)
	if m.Canales == nil {
		m.Canales = map[engine.Channel]ChannelMeta{}
	}
	datos, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return fmt.Errorf("record: preparar la ficha: %w", err)
	}
	datos = append(datos, '\n')
	ruta := filepath.Join(c.dir, metaFile)
	tmp := ruta + ".tmp"
	if err := os.WriteFile(tmp, datos, filePerm); err != nil {
		return fmt.Errorf("record: escribir la ficha temporal: %w", err)
	}
	if err := os.Rename(tmp, ruta); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("record: renombrar la ficha: %w", err)
	}
	return nil
}

// LeerMeta lee la ficha de una llamada guardada. La usa la CLI para saber qué motor y
// qué dispositivos se usaron en una llamada ya terminada.
func LeerMeta(path string) (Meta, error) {
	datos, err := os.ReadFile(path)
	if err != nil {
		return Meta{}, fmt.Errorf("record: leer la ficha %s: %w", path, err)
	}
	var m Meta
	if err := json.Unmarshal(datos, &m); err != nil {
		return Meta{}, fmt.Errorf("record: la ficha %s no se puede leer: %w", path, err)
	}
	return m, nil
}
