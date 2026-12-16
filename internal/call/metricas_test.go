package call

import (
	"testing"
	"time"

	"github.com/pablocuestagarcia/sidetone/internal/engine"
)

// TestAgregados: la cola máxima se guarda y la memoria se apunta.
func TestAgregados(t *testing.T) {
	a := &agregados{}
	a.verCola(2 * time.Second)
	a.verCola(5 * time.Second)
	a.verCola(1 * time.Second)
	res := a.resumen()
	if res.ColaMaxS != 5 {
		t.Errorf("la cola máxima es %.1f s, se esperaban 5", res.ColaMaxS)
	}

	heap, goroutines := a.verMemoria()
	if heap <= 0 {
		t.Error("la memoria inicial no se ha medido")
	}
	if goroutines <= 0 {
		t.Error("no se han contado las goroutines")
	}
	res = a.resumen()
	if res.MemoriaInicialMB <= 0 {
		t.Error("el resumen no tiene la memoria inicial")
	}
	if res.MemoriaMaxMB < res.MemoriaInicialMB {
		t.Error("la memoria máxima es menor que la inicial")
	}
}

// TestNiveles: el acumulador guarda el último nivel y el resumen.
func TestNiveles(t *testing.T) {
	n := newNiveles()
	n.poner(engine.Yo, -20)
	n.poner(engine.Ellos, -30)
	yo, ellos := n.leer()
	if yo != -20 || ellos != -30 {
		t.Errorf("los niveles son %.1f y %.1f", yo, ellos)
	}
	res := n.resumen()
	if res["yo"].Medio != -20 || res["ellos"].Medio != -30 {
		t.Errorf("el resumen de niveles no cuadra: %+v", res)
	}
}

// TestColaDescartaAudioParaElMotor: cuando el motor va muy retrasado, la cola
// descarta lo más antiguo y lo anota.
func TestColaDescartaAudioParaElMotor(t *testing.T) {
	a := &agregados{}
	cola := nuevaColaAudio(nil, a)
	// Más de maxPendienteMotor (120 s) de audio: hay que descartar.
	bloque := make([]int16, 320)
	for range 8000 {
		cola.push(bloque)
	}
	if a.resumen().ColaDescartadaS <= 0 {
		t.Error("no se ha anotado el audio descartado")
	}
	if cola.pendiente() > maxPendienteMotor {
		t.Errorf("la cola tiene %s, más que el máximo", cola.pendiente())
	}
}
