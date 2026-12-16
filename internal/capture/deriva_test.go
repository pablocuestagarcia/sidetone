package capture_test

import (
	"testing"

	"github.com/pablocuestagarcia/sidetone/internal/capture"
)

// TestDerivaDeUnaFuenteNueva: una fuente que no ha derivado todavía lo dice.
func TestDerivaDeUnaFuenteNueva(t *testing.T) {
	src := capture.NewPWRecord(capture.PWConfig{Target: "default", Sink: true})
	info := src.Deriva()
	if info.InsertadoMS != 0 || info.SobranteMS != 0 {
		t.Errorf("una fuente nueva ya tiene deriva: %+v", info)
	}
}

// TestDerivaEsUnaInterfazOpcional: la fuente implementa la interfaz, pero el
// orquestrador no la da por hecha.
func TestDerivaEsUnaInterfazOpcional(t *testing.T) {
	src := capture.NewPWRecord(capture.PWConfig{Target: "default"})
	var d capture.Deriva = src
	if d.Deriva().InsertadoMS != 0 {
		t.Error("la deriva no es cero")
	}
}
