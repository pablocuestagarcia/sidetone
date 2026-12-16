package capture

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"github.com/pablocuestagarcia/sidetone/internal/audio"
)

// WAVFile es una Source que lee un fichero WAV PCM de 16 bits, mono, a 16 kHz. En modo
// realtime entrega las muestras al ritmo del reloj; en modo rápido las entrega todas
// seguidas. Sirve para reproducir una llamada sin tarjeta de sonido y para las pruebas.
type WAVFile struct {
	path     string
	realtime bool
	r        *audio.Reader
	duration time.Duration

	fileMu sync.Mutex // serializa las lecturas del fichero con Close
	readMu sync.Mutex // serializa las llamadas a Read

	stateMu   sync.Mutex
	started   bool
	startedAt time.Time
	startWall time.Time
	ctx       context.Context
	delivered int64 // muestras ya leídas, para el ritmo real

	closed    atomic.Bool
	closedCh  chan struct{}
	closeOnce sync.Once
	closeErr  error
}

// NewWAVFile abre el fichero y comprueba que sea PCM de 16 bits, mono y a 16 kHz. Con
// realtime a true, Read entrega las muestras al ritmo del reloj; con false, lo más rápido
// posible.
func NewWAVFile(path string, realtime bool) (*WAVFile, error) {
	r, err := audio.Open(path)
	if err != nil {
		return nil, err
	}
	f, err := os.Open(path)
	if err != nil {
		_ = r.Close()
		return nil, fmt.Errorf("capture: abrir %s: %w", path, err)
	}
	info, err := f.Stat()
	if err != nil {
		_ = f.Close()
		_ = r.Close()
		return nil, fmt.Errorf("capture: leer el tamaño de %s: %w", path, err)
	}
	dataBytes, err := wavDataBytes(f, info.Size())
	cerr := f.Close()
	if err != nil {
		_ = r.Close()
		return nil, fmt.Errorf("capture: %s: %w", path, err)
	}
	if cerr != nil {
		_ = r.Close()
		return nil, fmt.Errorf("capture: cerrar %s: %w", path, cerr)
	}
	if dataBytes < 0 {
		dataBytes = 0
	}
	samples := dataBytes / audio.BytesPerSample
	return &WAVFile{
		path:     path,
		realtime: realtime,
		r:        r,
		duration: durationFromSamples(samples),
		closedCh: make(chan struct{}),
	}, nil
}

// wavDataBytes localiza el trozo de datos y devuelve los bytes que quedan hasta el final
// del fichero. audio.Reader también lee hasta el final aunque la cabecera declare menos,
// para recuperar grabaciones sin cerrar.
func wavDataBytes(f *os.File, size int64) (int64, error) {
	var head [12]byte
	if _, err := f.ReadAt(head[:], 0); err != nil {
		return 0, fmt.Errorf("no se puede leer la cabecera: %w", err)
	}
	if string(head[0:4]) != "RIFF" || string(head[8:12]) != "WAVE" {
		return 0, errors.New("no es un fichero WAV")
	}
	pos := int64(12)
	var hdr [8]byte
	for pos+8 <= size {
		if _, err := f.ReadAt(hdr[:], pos); err != nil {
			return 0, fmt.Errorf("no se puede leer el trozo en la posición %d: %w", pos, err)
		}
		id := string(hdr[0:4])
		chunkSize := int64(binary.LittleEndian.Uint32(hdr[4:8]))
		body := pos + 8
		if id == "data" {
			if body > size {
				return 0, nil
			}
			return size - body, nil
		}
		pos = body + chunkSize
		if chunkSize%2 != 0 {
			pos++
		}
	}
	return 0, errors.New("el fichero no tiene trozo de datos")
}

// Start toma la hora de inicio y el contexto que controlará las lecturas a velocidad real.
func (w *WAVFile) Start(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if w.closed.Load() {
		return ErrClosed
	}
	w.stateMu.Lock()
	defer w.stateMu.Unlock()
	if w.started {
		return errors.New("capture: la captura ya está arrancada")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	now := time.Now()
	w.ctx = ctx
	w.startedAt = now
	w.startWall = now
	w.started = true
	return nil
}

// StartedAt devuelve la hora en que se arrancó la lectura del fichero.
func (w *WAVFile) StartedAt() time.Time {
	w.stateMu.Lock()
	defer w.stateMu.Unlock()
	return w.startedAt
}

// Duration devuelve la duración del audio del fichero.
func (w *WAVFile) Duration() time.Duration {
	return w.duration
}

// Read llena buf. En modo realtime espera hasta que las muestras entregadas alcancen su
// hora según el reloj de pared, de modo que un bloque de 20 ms tarda 20 ms.
func (w *WAVFile) Read(buf []int16) (int, error) {
	if w.closed.Load() {
		return 0, ErrClosed
	}
	w.stateMu.Lock()
	started := w.started
	ctx := w.ctx
	startWall := w.startWall
	w.stateMu.Unlock()
	if !started {
		return 0, errors.New("capture: la fuente no está arrancada")
	}
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	if len(buf) == 0 {
		return 0, nil
	}

	w.readMu.Lock()
	defer w.readMu.Unlock()
	if w.closed.Load() {
		return 0, ErrClosed
	}
	if err := ctx.Err(); err != nil {
		return 0, err
	}

	got := 0
	var readErr error
	for got < len(buf) {
		if w.closed.Load() {
			return got, ErrClosed
		}
		if err := ctx.Err(); err != nil {
			return got, err
		}
		w.fileMu.Lock()
		if w.closed.Load() {
			w.fileMu.Unlock()
			return got, ErrClosed
		}
		n, err := w.r.Read(buf[got:])
		w.fileMu.Unlock()
		got += n
		if err != nil {
			readErr = err
			break
		}
		if n == 0 {
			readErr = io.ErrUnexpectedEOF
			break
		}
	}

	if got > 0 && w.realtime {
		w.delivered += int64(got)
		target := startWall.Add(durationFromSamples(w.delivered))
		if err := w.waitUntil(ctx, target); err != nil {
			return 0, err
		}
	}
	if readErr != nil {
		return got, readErr
	}
	if got < len(buf) {
		return got, io.ErrUnexpectedEOF
	}
	return got, nil
}

func (w *WAVFile) waitUntil(ctx context.Context, target time.Time) error {
	d := time.Until(target)
	if d <= 0 {
		return nil
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-timer.C:
		return nil
	case <-w.closedCh:
		return ErrClosed
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Close cierra el fichero. Despierta una lectura que esté esperando y se puede llamar más
// de una vez.
func (w *WAVFile) Close() error {
	w.closeOnce.Do(func() {
		w.closed.Store(true)
		close(w.closedCh)
		w.fileMu.Lock()
		w.closeErr = w.r.Close()
		w.fileMu.Unlock()
	})
	return w.closeErr
}

var _ Source = (*WAVFile)(nil)
