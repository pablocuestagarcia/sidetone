package engine

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
)

// Factory construye un motor a partir de su bloque de configuración.
type Factory func(cfg map[string]any) (Engine, error)

var (
	mu       sync.RWMutex
	fabricas = map[string]Factory{}
)

// Register da de alta un motor con el nombre dado. Se llama desde el init de cada motor,
// antes de que empiece el programa.
//
// Como en database/sql y net/http, entra en pánico si el nombre está vacío, si la fábrica
// es nula o si el nombre ya está registrado: un alta repetida es un error de programación
// que se detecta al arrancar, no una situación que el programa tenga que manejar.
func Register(name string, f Factory) {
	if name == "" {
		panic("engine: el nombre del motor está vacío")
	}
	if f == nil {
		panic(fmt.Sprintf("engine: el motor %q no tiene fábrica", name))
	}
	mu.Lock()
	defer mu.Unlock()
	if _, repetido := fabricas[name]; repetido {
		panic(fmt.Sprintf("engine: el motor %q ya está registrado", name))
	}
	fabricas[name] = f
}

// New construye el motor registrado con ese nombre a partir de su configuración. Devuelve
// un error claro si el nombre no corresponde a ningún motor registrado.
func New(name string, cfg map[string]any) (Engine, error) {
	mu.RLock()
	f, ok := fabricas[name]
	mu.RUnlock()
	if !ok {
		return nil, fmt.Errorf("engine: motor desconocido %q; los disponibles son: %s", name, strings.Join(Names(), ", "))
	}
	e, err := f(cfg)
	if err != nil {
		return nil, fmt.Errorf("engine: motor %s: %w", name, err)
	}
	return e, nil
}

// Names devuelve los nombres de los motores registrados, ordenados alfabéticamente.
func Names() []string {
	mu.RLock()
	defer mu.RUnlock()
	return slices.Sorted(maps.Keys(fabricas))
}
