package record

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/pablocuestagarcia/sidetone/internal/audio"
	"github.com/pablocuestagarcia/sidetone/internal/engine"
)

const (
	// MinFreeBytes es el espacio mínimo libre para empezar una llamada (1 GB).
	MinFreeBytes uint64 = 1 << 30
	// WarnFreeBytes es el umbral por debajo del cual se avisa (200 MB).
	WarnFreeBytes uint64 = 200 << 20
)

const (
	metaFile = "llamada.json"
	mixFile  = "llamada.wav"
	callPerm = 0o700
	filePerm = 0o600
)

// Call es la carpeta de una llamada. Guarda los grabadores abiertos para poder cerrarlos
// desde Close y la última ficha escrita, que SetChannelMeta actualiza.
type Call struct {
	dir string

	mu   sync.Mutex
	meta Meta
	recs map[engine.Channel]*Recorder
}

// NewCall crea bajo root la carpeta AAAA-MM-DD_HHMM_<titulo> con la hora local de start
// y permisos 0700. El título se normaliza: pasa a minúsculas, conserva letras y cifras
// (incluidas tildes y eñe) y cambia cualquier otro signo o espacio por un guion, sin
// repetir guiones ni dejar guiones al principio o al final. Si no queda título, la
// carpeta es solo AAAA-MM-DD_HHMM. Si el nombre ya existe se añade _2, _3, etc.
//
// No comprueba el espacio libre: de eso se encarga el orquestador con CheckSpace.
func NewCall(root, title string, start time.Time) (*Call, error) {
	if err := os.MkdirAll(root, callPerm); err != nil {
		return nil, fmt.Errorf("record: crear la raíz %s: %w", root, err)
	}
	base := start.In(time.Local).Format("2006-01-02_1504")
	if t := normalizeTitle(title); t != "" {
		base += "_" + t
	}
	var dir string
	for n := 1; ; n++ {
		name := base
		if n > 1 {
			name = fmt.Sprintf("%s_%d", base, n)
		}
		candidate := filepath.Join(root, name)
		err := os.Mkdir(candidate, callPerm)
		if err == nil {
			dir = candidate
			break
		}
		if !errors.Is(err, os.ErrExist) {
			return nil, fmt.Errorf("record: crear la carpeta %s: %w", candidate, err)
		}
	}
	// Mkdir ya crea con 0700, pero umask podría quitar algún bit de propietario.
	if err := os.Chmod(dir, callPerm); err != nil {
		_ = os.Remove(dir)
		return nil, fmt.Errorf("record: fijar los permisos de %s: %w", dir, err)
	}
	return &Call{
		dir:  dir,
		meta: Meta{Canales: map[engine.Channel]ChannelMeta{}},
		recs: map[engine.Channel]*Recorder{},
	}, nil
}

// Dir devuelve la carpeta de la llamada.
func (c *Call) Dir() string {
	return c.dir
}

// Meta devuelve una copia de la ficha de la llamada.
func (c *Call) Meta() (Meta, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return cloneMeta(c.meta), nil
}

// AbrirCall abre una carpeta de llamada que ya existe. Se usa para reescribir el
// Markdown de una llamada grabada sin tocar su audio. Si no hay ficha, se empieza con una
// vacía.
func AbrirCall(dir string) (*Call, error) {
	info, err := os.Stat(dir)
	if err != nil {
		return nil, fmt.Errorf("record: abrir la carpeta %s: %w", dir, err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("record: %s no es una carpeta", dir)
	}
	c := &Call{
		dir:  dir,
		meta: Meta{Canales: map[engine.Channel]ChannelMeta{}},
		recs: map[engine.Channel]*Recorder{},
	}
	if meta, err := LeerMeta(filepath.Join(dir, metaFile)); err == nil {
		c.meta = meta
	}
	return c, nil
}

// normalizeTitle deja el título en minúsculas y con letras y cifras separadas por un
// único guion. Las tildes y la eñe se conservan porque son letras válidas en Linux y en
// el nombre se leen bien; cambiarlas a ASCII exigiría una tabla y perdería información.
func normalizeTitle(s string) string {
	var b strings.Builder
	pendingHyphen := false
	written := false
	for _, r := range strings.ToLower(strings.TrimSpace(s)) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			if pendingHyphen && written {
				b.WriteByte('-')
			}
			b.WriteRune(r)
			written = true
			pendingHyphen = false
			continue
		}
		pendingHyphen = true
	}
	return b.String()
}

// channelFile devuelve el nombre del WAV de un canal.
func channelFile(ch engine.Channel) string {
	return string(ch) + ".wav"
}

// Open crea el WAV del canal (yo.wav o ellos.wav, permisos 0600). Si offset > 0, escribe
// primero ese silencio para que el primer segundo del WAV sea el de la llamada.
func (c *Call) Open(ch engine.Channel, offset time.Duration) (*Recorder, error) {
	if !ch.Valid() {
		return nil, fmt.Errorf("record: canal desconocido %q", ch)
	}
	c.mu.Lock()
	if _, ok := c.recs[ch]; ok {
		c.mu.Unlock()
		return nil, fmt.Errorf("record: el canal %s ya tiene grabador en %s", ch, c.dir)
	}
	c.mu.Unlock()

	path := filepath.Join(c.dir, channelFile(ch))
	w, err := audio.NewWriter(path)
	if err != nil {
		return nil, err
	}
	var initial int64
	if n := audio.DurationToSamples(offset); n > 0 {
		if err := w.WriteSilence(n); err != nil {
			if cerr := w.Close(); cerr != nil {
				err = errors.Join(err, cerr)
			}
			return nil, fmt.Errorf("record: escribir el silencio inicial en %s: %w", path, err)
		}
		initial = int64(n)
	}
	r := newRecorder(path, w, initial)
	c.mu.Lock()
	c.recs[ch] = r
	c.mu.Unlock()
	return r, nil
}

// Close completa la ficha con la hora de fin, después de cerrar los grabadores que sigan
// abiertos, y, si stereo, genera llamada.wav (yo a la izquierda, ellos a la derecha) a
// partir de los dos WAV. El canal más corto se rellena con silencio hasta la duración
// del más largo.
func (c *Call) Close(end time.Time, stereo bool) error {
	c.mu.Lock()
	recs := make([]*Recorder, 0, len(c.recs))
	for _, r := range c.recs {
		recs = append(recs, r)
	}
	c.mu.Unlock()

	var errs []error
	for _, r := range recs {
		if err := r.Close(); err != nil {
			errs = append(errs, err)
		}
	}

	c.mu.Lock()
	if c.meta.Canales == nil {
		c.meta.Canales = map[engine.Channel]ChannelMeta{}
	}
	c.meta.Fin = end
	if err := c.writeMetaLocked(c.meta); err != nil {
		errs = append(errs, err)
	}
	c.mu.Unlock()

	if stereo {
		if err := c.mixStereo(); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// mixStereo lee los dos WAV de canales, iguala su longitud con silencio y escribe
// llamada.wav en estéreo.
func (c *Call) mixStereo() error {
	yo, err := audio.ReadWAV(filepath.Join(c.dir, channelFile(engine.Yo)))
	if err != nil {
		return err
	}
	ellos, err := audio.ReadWAV(filepath.Join(c.dir, channelFile(engine.Ellos)))
	if err != nil {
		return err
	}
	n := max(len(yo), len(ellos))
	if len(yo) < n {
		yo = append(yo, make([]int16, n-len(yo))...)
	}
	if len(ellos) < n {
		ellos = append(ellos, make([]int16, n-len(ellos))...)
	}
	return audio.WriteWAV(filepath.Join(c.dir, mixFile), yo, ellos)
}
