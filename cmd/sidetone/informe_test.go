package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/pablocuestagarcia/sidetone/internal/informe"
)

// llamadaSana crea una carpeta de llamada con los dos WAV, la ficha, el diario y el
// resumen, como si la llamada hubiera ido bien.
func llamadaSana(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	escribirWAV(t, dir, "yo.wav", 10*time.Second)
	escribirWAV(t, dir, "ellos.wav", 10*time.Second)

	inicio := time.Now().Add(-10 * time.Second)
	meta := map[string]any{
		"inicio": inicio, "fin": inicio.Add(10 * time.Second),
		"titulo": "llamada de prueba", "motor": "parakeet", "idioma": "es",
		"canales": map[string]any{},
	}
	datos, err := json.Marshal(meta)
	if err != nil {
		t.Fatalf("preparar la ficha: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "llamada.json"), datos, 0o600); err != nil {
		t.Fatalf("escribir la ficha: %v", err)
	}

	diario := `{"t":"final","id":"yo-0001","canal":"yo","inicio_ms":0,"fin_ms":2000,"texto":"hola"}` + "\n"
	if err := os.WriteFile(filepath.Join(dir, "eventos.jsonl"), []byte(diario), 0o600); err != nil {
		t.Fatalf("escribir el diario: %v", err)
	}

	resumen := informe.Resumen{
		DuracionS:      10,
		Intervenciones: 1,
		Niveles: map[string]informe.Nivel{
			"yo":    {Min: -40, Medio: -22, Max: -6},
			"ellos": {Min: -38, Medio: -20, Max: -8},
		},
		Motor:  "parakeet",
		Estado: informe.EstadoOK,
	}
	if err := informe.EscribirResumen(dir, resumen); err != nil {
		t.Fatalf("escribir el resumen: %v", err)
	}
	return dir
}

// TestInformeDeUnaLlamadaSana comprueba que la orden informa y deja el informe.
func TestInformeDeUnaLlamadaSana(t *testing.T) {
	dir := llamadaSana(t)
	var stdout, stderr bytes.Buffer
	code := run([]string{"informe", dir}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("código de salida %d, se esperaba 0 (error: %s)", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "Veredicto") {
		t.Errorf("la salida no trae el veredicto: %q", stdout.String())
	}
	for _, nombre := range []string{"informe.md", "informe.json"} {
		if _, err := os.Stat(filepath.Join(dir, nombre)); err != nil {
			t.Errorf("no se ha escrito %s: %v", nombre, err)
		}
	}
}

// TestInformeSinCarpeta es un error de uso.
func TestInformeSinCarpeta(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := run([]string{"informe"}, &stdout, &stderr); code != 1 {
		t.Fatalf("código de salida %d, se esperaba 1", code)
	}
	if !strings.Contains(stderr.String(), "carpeta") {
		t.Errorf("la salida de error no explica el fallo: %q", stderr.String())
	}
}

// TestInformeDeCarpetaInexistente es un error del entorno.
func TestInformeDeCarpetaInexistente(t *testing.T) {
	var stdout, stderr bytes.Buffer
	carpeta := filepath.Join(t.TempDir(), "no-existe")
	if code := run([]string{"informe", carpeta}, &stdout, &stderr); code != 2 {
		t.Fatalf("código de salida %d, se esperaba 2", code)
	}
	if stderr.Len() == 0 {
		t.Error("no se explica el fallo")
	}
}

// TestInformeConFalloDevuelveElCodigoDeFallo: si algo falla, el código es 2.
func TestInformeConFalloDevuelveElCodigoDeFallo(t *testing.T) {
	dir := llamadaSana(t)
	resumen := informe.Resumen{
		DuracionS:      10,
		Intervenciones: 1,
		Fallos:         1,
		Niveles: map[string]informe.Nivel{
			"yo":    {Min: -40, Medio: -22, Max: -6},
			"ellos": {Min: -120, Medio: -120, Max: -120, BloquesMudos: 100},
		},
		Motor:  "parakeet",
		Estado: informe.EstadoFallo,
	}
	if err := informe.EscribirResumen(dir, resumen); err != nil {
		t.Fatalf("escribir el resumen: %v", err)
	}
	var stdout, stderr bytes.Buffer
	if code := run([]string{"informe", dir}, &stdout, &stderr); code != 2 {
		t.Fatalf("código de salida %d, se esperaba 2 (salida: %s)", code, stdout.String())
	}
	if !strings.Contains(stdout.String(), "FALLA") {
		t.Errorf("la salida no dice qué falla: %q", stdout.String())
	}
}
