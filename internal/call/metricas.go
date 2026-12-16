package call

import (
	"runtime"
	"sync"
	"time"

	"github.com/pablocuestagarcia/sidetone/internal/engine"
	"github.com/pablocuestagarcia/sidetone/internal/informe"
)

// niveles acumula los niveles de cada canal durante la llamada. Sirve para la barra de
// estado del terminal y para el resumen.
type niveles struct {
	ac *informe.Acumulador
}

// newNiveles crea un acumulador de niveles vacío.
func newNiveles() *niveles {
	return &niveles{ac: informe.NuevoAcumulador()}
}

// poner guarda el nivel de un bloque del canal indicado.
func (n *niveles) poner(ch engine.Channel, nivel float64) {
	n.ac.Poner(string(ch), nivel)
}

// leer devuelve el último nivel de cada canal, para la barra de estado.
func (n *niveles) leer() (float64, float64) {
	return n.ac.Ultimo(string(engine.Yo)), n.ac.Ultimo(string(engine.Ellos))
}

// resumen devuelve los niveles agregados de todos los canales.
func (n *niveles) resumen() map[string]informe.Nivel {
	return n.ac.Resumen()
}

// agregados son los datos que se acumulan durante la llamada y que acaban en el
// resumen. El mutex es el del agregador, no el de la llamada: cada dato se anota una
// vez desde su propia goroutine.
type agregados struct {
	mu sync.Mutex

	// colaMax es el máximo de audio pendiente en el motor.
	colaMax time.Duration
	// descartado es el audio que se ha descartado para el motor.
	descartado time.Duration
	// memoria son los valores del heap en uso, en MB.
	memoriaInicial float64
	memoriaFinal   float64
	memoriaMax     float64
	// goroutinesMax es el máximo de goroutines vivas.
	goroutinesMax int
}

// verCola anota el audio pendiente en el motor y guarda el máximo.
func (a *agregados) verCola(d time.Duration) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if d > a.colaMax {
		a.colaMax = d
	}
}

// verDescartado anota el audio que se ha descartado para el motor.
func (a *agregados) verDescartado(d time.Duration) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.descartado += d
}

// verMemoria toma una muestra de la memoria y de las goroutines.
func (a *agregados) verMemoria() (heapMB float64, goroutines int) {
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	heapMB = float64(m.HeapAlloc) / (1 << 20)
	goroutines = runtime.NumGoroutine()

	a.mu.Lock()
	defer a.mu.Unlock()
	if a.memoriaInicial == 0 {
		a.memoriaInicial = heapMB
	}
	a.memoriaFinal = heapMB
	if heapMB > a.memoriaMax {
		a.memoriaMax = heapMB
	}
	if goroutines > a.goroutinesMax {
		a.goroutinesMax = goroutines
	}
	return heapMB, goroutines
}

// resumen construye el resumen de la llamada con lo acumulado hasta ahora.
func (a *agregados) resumen() informe.Resumen {
	a.mu.Lock()
	defer a.mu.Unlock()
	return informe.Resumen{
		ColaMaxS:         a.colaMax.Seconds(),
		ColaDescartadaS:  a.descartado.Seconds(),
		MemoriaInicialMB: a.memoriaInicial,
		MemoriaFinalMB:   a.memoriaFinal,
		MemoriaMaxMB:     a.memoriaMax,
		GoroutinesMax:    a.goroutinesMax,
	}
}
