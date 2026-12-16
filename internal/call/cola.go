package call

import (
	"log/slog"
	"sync"
	"time"

	"github.com/pablocuestagarcia/sidetone/internal/audio"
)

// maxPendienteMotor es el audio que se puede acumular para el motor antes de empezar a
// descartar el más antiguo. Es holgado: el motor real (Parakeet) tiene su propia cola de
// 60 s y descarta lo que no cabe, así que aquí se le deja margen para que el descarte
// quede registrado y sea recuperable con «sidetone retranscribir».
const maxPendienteMotor = 120 * time.Second

// colaAudio es una cola de bloques de audio para el motor, sin límite fijo de bloques
// pero con un límite de duración.
//
// La necesita el orquestador porque el grabador y el motor no pueden ir en el mismo
// bucle: si el motor se retrasa, el bucle se pararía a esperarlo y el grabador dejaría de
// recibir audio, que es justo lo que no debe pasar (la grabación no puede perder ni un
// solo tramo por culpa del motor).
type colaAudio struct {
	mu       sync.Mutex
	cond     *sync.Cond
	bloques  [][]int16
	duracion time.Duration
	cerrada  bool
	logger   *slog.Logger
	// agregados, si no es nil, reciben el audio que se descarta.
	agregados *agregados
}

// nuevaColaAudio crea una cola vacía. agregados puede ser nil: en las pruebas no hace
// falta llevar la cuenta de lo descartado.
func nuevaColaAudio(logger *slog.Logger, agregados *agregados) *colaAudio {
	c := &colaAudio{logger: logger, agregados: agregados}
	c.cond = sync.NewCond(&c.mu)
	return c
}

// push añade un bloque a la cola. Si la cola pasa de maxPendienteMotor, se descarta el
// bloque más antiguo: es audio que el motor habría descartado igualmente, y así la
// memoria no crece sin límite.
func (c *colaAudio) push(pcm []int16) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.cerrada {
		return
	}
	bloque := make([]int16, len(pcm))
	copy(bloque, pcm)
	c.bloques = append(c.bloques, bloque)
	c.duracion += audio.SamplesToDuration(len(bloque))
	for c.duracion > maxPendienteMotor && len(c.bloques) > 1 {
		viejo := c.bloques[0]
		c.bloques[0] = nil
		c.bloques = c.bloques[1:]
		c.duracion -= audio.SamplesToDuration(len(viejo))
		descartado := audio.SamplesToDuration(len(viejo))
		if c.agregados != nil {
			c.agregados.verDescartado(descartado)
		}
		if c.logger != nil {
			c.logger.Warn("el motor va tan retrasado que se descarta audio para él",
				"descartado_ms", descartado.Milliseconds())
		}
	}
	c.cond.Broadcast()
}

// pendiente devuelve el audio que hay en la cola.
func (c *colaAudio) pendiente() time.Duration {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.duracion
}

// pop devuelve el bloque más antiguo y espera hasta que haya uno. Devuelve false si la
// cola está cerrada y vacía.
func (c *colaAudio) pop() ([]int16, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for len(c.bloques) == 0 && !c.cerrada {
		c.cond.Wait()
	}
	if len(c.bloques) == 0 {
		return nil, false
	}
	bloque := c.bloques[0]
	c.bloques[0] = nil
	c.bloques = c.bloques[1:]
	c.duracion -= audio.SamplesToDuration(len(bloque))
	return bloque, true
}

// cerrar marca la cola como cerrada: pop devuelve lo que queda y luego false.
func (c *colaAudio) cerrar() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.cerrada = true
	c.cond.Broadcast()
}
