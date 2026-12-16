package engine

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

// contadorNombres da un nombre distinto a cada motor de prueba. El registro es global y
// sobrevive entre vueltas de la prueba: con -count, registrar siempre el mismo nombre
// entraría en pánico.
var contadorNombres atomic.Int64

// nombreUnico devuelve un nombre de motor que no se haya registrado antes.
func nombreUnico(prefijo string) string {
	return fmt.Sprintf("%s-%d", prefijo, contadorNombres.Add(1))
}

// motorNulo cumple Engine sin hacer nada; solo sirve para el registro.
type motorNulo struct{ nombre string }

func (m motorNulo) Name() string                    { return m.nombre }
func (m motorNulo) Capabilities() Capabilities      { return Capabilities{} }
func (m motorNulo) Check(ctx context.Context) error { return nil }
func (m motorNulo) Open(ctx context.Context, o SessionOptions) (Session, error) {
	return nil, errors.New("no implementado")
}

func TestRegistroAltaYNuevo(t *testing.T) {
	nombre := nombreUnico("prueba-alta")
	Register(nombre, func(cfg map[string]any) (Engine, error) {
		if cfg["fallar"] == true {
			return nil, errors.New("configuración mala")
		}
		return motorNulo{nombre: cfg["nombre"].(string)}, nil
	})

	e, err := New(nombre, map[string]any{"nombre": "uno"})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if e.Name() != "uno" {
		t.Errorf("Name() = %q, se esperaba %q", e.Name(), "uno")
	}

	_, err = New(nombre, map[string]any{"fallar": true})
	if err == nil || !strings.Contains(err.Error(), nombre) || !strings.Contains(err.Error(), "configuración mala") {
		t.Errorf("el error de la fábrica debería mencionar el motor y la causa: %v", err)
	}
}

func TestRegistroNombreDesconocido(t *testing.T) {
	_, err := New("no-existe", nil)
	if err == nil {
		t.Fatal("New con un nombre desconocido no devuelve error")
	}
	if !strings.Contains(err.Error(), "no-existe") || !strings.Contains(err.Error(), "disponibles") {
		t.Errorf("el error debería decir qué motor falta y cuáles hay: %v", err)
	}
}

func TestRegistroDuplicado(t *testing.T) {
	f := func(map[string]any) (Engine, error) { return motorNulo{}, nil }
	duplicado := nombreUnico("prueba-duplicado")
	Register(duplicado, f)
	casos := []struct {
		nombre string
		f      Factory
	}{
		{duplicado, f},
		{"", f},
		{nombreUnico("prueba-nil"), nil},
	}
	for _, c := range casos {
		func() {
			defer func() {
				r := recover()
				if r == nil {
					t.Fatalf("Register(%q) no ha entrado en pánico", c.nombre)
				}
				if !strings.Contains(strings.ToLower(r.(string)), "engine") {
					t.Errorf("el pánico de Register(%q) no dice de qué paquete es: %v", c.nombre, r)
				}
			}()
			Register(c.nombre, c.f)
		}()
	}
}

func TestNamesOrdenados(t *testing.T) {
	zeta := nombreUnico("prueba-zeta")
	alfa := nombreUnico("prueba-alfa")
	Register(zeta, func(map[string]any) (Engine, error) { return motorNulo{}, nil })
	Register(alfa, func(map[string]any) (Engine, error) { return motorNulo{}, nil })
	nombres := Names()
	for i := 1; i < len(nombres); i++ {
		if nombres[i-1] >= nombres[i] {
			t.Fatalf("Names() no está ordenado: %v", nombres)
		}
	}
	for _, n := range []string{zeta, alfa} {
		if !slices.Contains(nombres, n) {
			t.Errorf("Names() no incluye %q: %v", n, nombres)
		}
	}
}

func TestRegistroConcurrente(t *testing.T) {
	var wg sync.WaitGroup
	for i := range 20 {
		nombre := nombreUnico("prueba-concurrente-" + string(rune('a'+i)))
		wg.Add(2)
		go func() {
			defer wg.Done()
			Register(nombre, func(map[string]any) (Engine, error) { return motorNulo{}, nil })
		}()
		go func() {
			defer wg.Done()
			_, _ = New(nombre, nil)
			_ = Names()
		}()
	}
	wg.Wait()
}
