package engine

import "testing"

// TestCanalValidoYSuNombre: los canales del motor se validan y se nombran.
func TestCanalValidoYSuNombre(t *testing.T) {
	if !Yo.Valid() {
		t.Error("«yo» debería ser un canal válido")
	}
	if !Ellos.Valid() {
		t.Error("«ellos» debería ser un canal válido")
	}
	if Channel("inventado").Valid() {
		t.Error("un canal inventado no debería ser válido")
	}
	if string(Yo) != "yo" || string(Ellos) != "ellos" {
		t.Errorf("los nombres de los canales son %q y %q", Yo, Ellos)
	}
	if Partial.String() != "partial" || Final.String() != "final" || Failed.String() != "failed" {
		t.Errorf("los tipos de evento son %q, %q y %q", Partial.String(), Final.String(), Failed.String())
	}
}
