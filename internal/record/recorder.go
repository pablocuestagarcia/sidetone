package record

import (
	"fmt"
	"sync"
	"sync/atomic"
)

// queueCap es el número de bloques que caben en la cola de un grabador. Con bloques de
// 20 ms son algo más de 5 s de audio: suficiente para absorber una pausa del disco sin
// acumular demasiada memoria; si se llena, Write espera en vez de descartar muestras.
const queueCap = 256

// wavWriter es lo que Recorder necesita de audio.Writer. Se define como interfaz para
// poder probar la cola y los errores sin depender de un disco lleno.
type wavWriter interface {
	Write(pcm []int16) error
	Close() error
}

// Recorder graba un canal. Write copia las muestras en una cola propia que vacía una
// goroutine de escritura, de modo que un disco lento no frene al motor. Si la cola se
// llena, Write se bloquea: no se descarta audio nunca. Devuelve error si la escritura
// falló (el error es pegajoso: se devuelve en cada Write posterior) o si el grabador
// está cerrado.
type Recorder struct {
	path  string
	w     wavWriter
	queue chan []int16
	done  chan struct{}

	// mu protege el estado de la grabadora: que esté cerrada y que no se cierre el
	// canal de la cola mientras hay una escritura a punto de enviarse. La goroutine de
	// escritura no lo usa: si lo usara, se quedaría esperando el mutex mientras el
	// llamante lo tiene tomado esperando hueco en la cola, y no podría vaciarla.
	mu     sync.Mutex
	closed bool

	// errMu protege los errores de escritura, que son pegajosos.
	errMu    sync.Mutex
	err      error // primer error de escritura; se devuelve en cada Write siguiente
	closeErr error

	samples atomic.Int64
}

// newRecorder arranca la goroutine de escritura. initial son las muestras que ya están
// en el WAV (el silencio inicial del Offset).
func newRecorder(path string, w wavWriter, initial int64) *Recorder {
	r := &Recorder{
		path:  path,
		w:     w,
		queue: make(chan []int16, queueCap),
		done:  make(chan struct{}),
	}
	r.samples.Store(initial)
	go r.run()
	return r
}

// run vacía la cola hasta que Close la cierra. Si una escritura falla, sigue vaciando y
// descartando para que ningún Write se quede bloqueado, y deja el error guardado.
func (r *Recorder) run() {
	for chunk := range r.queue {
		if r.errValue() != nil {
			continue
		}
		if err := r.w.Write(chunk); err != nil {
			r.setErr(fmt.Errorf("record: escribir %s: %w", r.path, err))
			continue
		}
		r.samples.Add(int64(len(chunk)))
	}
	cerr := r.w.Close()
	if cerr != nil {
		cerr = fmt.Errorf("record: cerrar %s: %w", r.path, cerr)
	}
	r.errMu.Lock()
	r.closeErr = cerr
	r.errMu.Unlock()
	close(r.done)
}

// setErr guarda el primer error de escritura.
func (r *Recorder) setErr(err error) {
	r.errMu.Lock()
	defer r.errMu.Unlock()
	if r.err == nil {
		r.err = err
	}
}

// errValue devuelve el primer error de escritura, si lo hubo.
func (r *Recorder) errValue() error {
	r.errMu.Lock()
	defer r.errMu.Unlock()
	return r.err
}

// Write copia las muestras a la cola de escritura. Se bloquea si la cola está llena
// para no perder audio. Devuelve el primer error de escritura, si lo hubo, o un error
// si el grabador ya está cerrado.
func (r *Recorder) Write(pcm []int16) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := r.errValue(); err != nil {
		return err
	}
	if r.closed {
		return fmt.Errorf("record: el grabador de %s está cerrado", r.path)
	}
	if len(pcm) == 0 {
		return nil
	}
	// El llamante puede reutilizar su búfer en cuanto Write vuelve, así que la cola
	// guarda una copia.
	cp := make([]int16, len(pcm))
	copy(cp, pcm)
	// Se mantiene el mutex durante el envío: así Close no puede cerrar el canal mientras
	// hay un Write a punto de enviar, y la goroutine siempre vacía la cola para que el
	// envío acabe.
	r.queue <- cp
	return nil
}

// Close vacía la cola, corrige la cabecera y para la goroutine. Llamarlo dos veces no
// falla. Devuelve el error de escritura o de cierre si lo hubo.
func (r *Recorder) Close() error {
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return nil
	}
	r.closed = true
	close(r.queue)
	r.mu.Unlock()

	<-r.done

	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closeErr != nil {
		return r.closeErr
	}
	return r.err
}

// Samples devuelve las muestras ya escritas en el WAV, incluido el silencio inicial.
func (r *Recorder) Samples() int64 {
	return r.samples.Load()
}
