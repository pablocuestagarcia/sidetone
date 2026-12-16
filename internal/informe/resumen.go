// Package informe resume una llamada ya grabada y dictamina si ha ido bien.
//
// Sirve para juzgar una llamada real sin tener que mirar los ficheros a mano: el
// orquestador deja un «resumen.json» con los agregados de la llamada y este paquete lo
// convierte en un veredicto con comprobaciones concretas.
//
// El texto transcrito no se escribe en el resumen ni en el informe: son datos
// confidenciales.
package informe

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// NombreResumen es el nombre del fichero con los agregados de la llamada.
const NombreResumen = "resumen.json"

// UmbralMudo es el nivel (en dBFS) por debajo del cual un canal se considera mudo.
const UmbralMudo = -60

// Resumen son los agregados de una llamada. Se escribe al terminar, en la carpeta de la
// llamada.
type Resumen struct {
	// DuracionS es la duración de la llamada en segundos.
	DuracionS float64 `json:"duracion_s"`
	// Intervenciones es el número de tramos transcritos.
	Intervenciones int `json:"intervenciones"`
	// Fallos es el número de tramos que no se pudieron transcribir.
	Fallos int `json:"fallos"`
	// FallosS es el total de audio sin transcribir, en segundos.
	FallosS float64 `json:"fallos_s"`
	// ColaMaxS es el máximo de audio pendiente en el motor, en segundos.
	ColaMaxS float64 `json:"cola_max_s"`
	// ColaDescartadaS es el audio que se descartó para el motor, en segundos.
	ColaDescartadaS float64 `json:"cola_descartada_s"`
	// DerivaInsertadoMS es el silencio que se insertó por deriva de la captura.
	DerivaInsertadoMS int64 `json:"deriva_insertado_ms"`
	// DerivaSobranteMS es el audio que sobró en la captura y no se descartó.
	DerivaSobranteMS int64 `json:"deriva_sobrante_ms"`
	// Niveles son los niveles de cada canal.
	Niveles map[string]Nivel `json:"niveles"`
	// MemoriaInicialMB y MemoriaFinalMB son el heap en uso al empezar y al terminar.
	MemoriaInicialMB float64 `json:"memoria_inicial_mb"`
	MemoriaFinalMB   float64 `json:"memoria_final_mb"`
	// MemoriaMaxMB es el máximo de heap en uso durante la llamada.
	MemoriaMaxMB float64 `json:"memoria_max_mb"`
	// GoroutinesMax es el máximo de goroutines vivas durante la llamada.
	GoroutinesMax int `json:"goroutines_max"`
	// Motor es el nombre del motor con el que se transcribió.
	Motor string `json:"motor"`
	// Estado es «ok», «aviso» o «fallo».
	Estado string `json:"estado"`
	// Inicio y Fin son las horas de la llamada.
	Inicio time.Time `json:"inicio"`
	Fin    time.Time `json:"fin"`
}

// Nivel son los niveles de un canal durante la llamada.
type Nivel struct {
	// Min, Medio y Max son los niveles RMS en dBFS.
	Min   float64 `json:"min"`
	Medio float64 `json:"medio"`
	Max   float64 `json:"max"`
	// BloquesMudos es el número de bloques por debajo del umbral de silencio.
	BloquesMudos int `json:"bloques_mudos"`
}

// EscribirResumen escribe el resumen en la carpeta de la llamada, de forma atómica
// (fichero temporal y renombrado) y con permisos 0600.
func EscribirResumen(dir string, r Resumen) error {
	if r.Niveles == nil {
		r.Niveles = map[string]Nivel{}
	}
	datos, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return fmt.Errorf("informe: preparar el resumen: %w", err)
	}
	datos = append(datos, '\n')
	ruta := filepath.Join(dir, NombreResumen)
	tmp := ruta + ".tmp"
	if err := os.WriteFile(tmp, datos, 0o600); err != nil {
		return fmt.Errorf("informe: escribir el resumen %s: %w", ruta, err)
	}
	if err := os.Rename(tmp, ruta); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("informe: guardar el resumen %s: %w", ruta, err)
	}
	return nil
}

// LeerResumen lee el resumen de una carpeta de llamada. Si no existe, devuelve un error
// con un mensaje que lo dice: se puede deber a que la llamada es anterior a la
// observabilidad.
func LeerResumen(dir string) (Resumen, error) {
	var r Resumen
	datos, err := os.ReadFile(filepath.Join(dir, NombreResumen))
	if err != nil {
		if os.IsNotExist(err) {
			return r, fmt.Errorf("informe: en %s no hay %s: la llamada es anterior a la observabilidad", dir, NombreResumen)
		}
		return r, fmt.Errorf("informe: leer el resumen de %s: %w", dir, err)
	}
	if err := json.Unmarshal(datos, &r); err != nil {
		return r, fmt.Errorf("informe: el resumen de %s no se puede leer: %w", dir, err)
	}
	return r, nil
}

// Acumulador guarda los niveles de cada canal mientras dura la llamada. Lo usan el
// orquestador para la barra de estado y para el resumen.
type Acumulador struct {
	mu      sync.Mutex
	canales map[string]*acumuladorCanal
}

// acumuladorCanal son los datos de un canal en el acumulador.
type acumuladorCanal struct {
	min, max float64
	ultimo   float64
	suma     float64
	bloques  int
	mudos    int
}

// NuevoAcumulador crea un acumulador de niveles vacío.
func NuevoAcumulador() *Acumulador {
	return &Acumulador{canales: map[string]*acumuladorCanal{}}
}

// Poner añade el nivel de un bloque al canal indicado.
func (a *Acumulador) Poner(canal string, dBFS float64) {
	a.mu.Lock()
	defer a.mu.Unlock()
	c, ok := a.canales[canal]
	if !ok {
		c = &acumuladorCanal{min: dBFS, max: dBFS}
		a.canales[canal] = c
	}
	c.ultimo = dBFS
	c.suma += dBFS
	c.bloques++
	if dBFS < c.min {
		c.min = dBFS
	}
	if dBFS > c.max {
		c.max = dBFS
	}
	if dBFS < UmbralMudo {
		c.mudos++
	}
}

// Ultimo devuelve el último nivel del canal. Si no hay ninguno, devuelve el nivel de
// silencio.
func (a *Acumulador) Ultimo(canal string) float64 {
	a.mu.Lock()
	defer a.mu.Unlock()
	c, ok := a.canales[canal]
	if !ok {
		return -120
	}
	return c.ultimo
}

// Resumen devuelve los niveles de todos los canales.
func (a *Acumulador) Resumen() map[string]Nivel {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := make(map[string]Nivel, len(a.canales))
	for canal, c := range a.canales {
		medio := c.ultimo
		if c.bloques > 0 {
			medio = c.suma / float64(c.bloques)
		}
		out[canal] = Nivel{
			Min:          c.min,
			Medio:        medio,
			Max:          c.max,
			BloquesMudos: c.mudos,
		}
	}
	return out
}
