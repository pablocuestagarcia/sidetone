package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/pablocuestagarcia/sidetone/internal/audio"
	"github.com/pablocuestagarcia/sidetone/internal/config"
	"github.com/pablocuestagarcia/sidetone/internal/engine/fake"
)

// TestMain da de alta el motor falso: lo usan las pruebas de la CLI para no
// depender de un servidor de transcripción.
func TestMain(m *testing.M) {
	fake.Register()
	os.Exit(m.Run())
}

func TestVersion(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := run([]string{"version"}, &stdout, &stderr); code != 0 {
		t.Fatalf("código de salida %d, se esperaba 0", code)
	}
	if !strings.HasPrefix(stdout.String(), "sidetone ") {
		t.Errorf("salida inesperada: %q", stdout.String())
	}
	if stderr.Len() != 0 {
		t.Errorf("no se esperaba nada en la salida de error, hay: %q", stderr.String())
	}
}

func TestOrdenDesconocida(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := run([]string{"inventada"}, &stdout, &stderr); code != 1 {
		t.Fatalf("código de salida %d, se esperaba 1", code)
	}
	if !strings.Contains(stderr.String(), "orden desconocida") {
		t.Errorf("la salida de error no explica el fallo: %q", stderr.String())
	}
	if stdout.Len() != 0 {
		t.Errorf("no se esperaba nada en la salida estándar, hay: %q", stdout.String())
	}
}

func TestSinArgumentos(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := run(nil, &stdout, &stderr); code != 1 {
		t.Fatalf("código de salida %d, se esperaba 1", code)
	}
	if !strings.Contains(stderr.String(), "Uso: sidetone") {
		t.Errorf("la salida de error no trae el uso: %q", stderr.String())
	}
}

func TestAyuda(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := run([]string{"--help"}, &stdout, &stderr); code != 0 {
		t.Fatalf("código de salida %d, se esperaba 0", code)
	}
	if !strings.Contains(stdout.String(), "Uso: sidetone") {
		t.Errorf("la ayuda no trae el uso: %q", stdout.String())
	}
	for _, orden := range []string{"llamada", "dispositivos", "comprobar", "reproducir", "retranscribir", "reparar", "config", "version"} {
		if !strings.Contains(stdout.String(), orden) {
			t.Errorf("la ayuda no menciona la orden %q", orden)
		}
	}
}

// TestMotorDesconocido comprueba que una orden con un motor que no existe avisa y
// devuelve el código de uso.
func TestMotorDesconocido(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := run([]string{"llamada", "--motor", "inventado"}, &stdout, &stderr)
	if code != 1 {
		t.Fatalf("código de salida %d, se esperaba 1", code)
	}
	if !strings.Contains(stderr.String(), "motor desconocido") {
		t.Errorf("la salida de error no explica el fallo: %q", stderr.String())
	}
}

// TestConfigInvalida comprueba que una configuración que no se puede leer avisa y
// devuelve el código de uso.
func TestConfigInvalida(t *testing.T) {
	home := t.TempDir()
	camino := filepath.Join(home, ".config", "sidetone")
	if err := os.MkdirAll(camino, 0o700); err != nil {
		t.Fatalf("crear la carpeta: %v", err)
	}
	if err := os.WriteFile(filepath.Join(camino, "config.yaml"), []byte("idioma: frances\n"), 0o600); err != nil {
		t.Fatalf("escribir la configuración: %v", err)
	}
	t.Setenv("HOME", home)

	var stdout, stderr bytes.Buffer
	code := run([]string{"llamada"}, &stdout, &stderr)
	if code != 1 {
		t.Fatalf("código de salida %d, se esperaba 1", code)
	}
	if !strings.Contains(stderr.String(), "idioma") {
		t.Errorf("la salida de error no dice qué clave falla: %q", stderr.String())
	}
}

// TestReproducirRapido comprueba que la orden reproducir pasa dos WAV por el
// programa y deja el Markdown con lo transcrito.
func TestReproducirRapido(t *testing.T) {
	dir := t.TempDir()
	yo := escribirWAV(t, dir, "yo.wav", 2*time.Second)
	ellos := escribirWAV(t, dir, "ellos.wav", 2*time.Second)
	salida := filepath.Join(dir, "llamadas")

	// La configuración da el guion del motor falso.
	home := t.TempDir()
	camino := filepath.Join(home, ".config", "sidetone")
	if err := os.MkdirAll(camino, 0o700); err != nil {
		t.Fatalf("crear la carpeta: %v", err)
	}
	config := "motores:\n  fake:\n    texto_yo: hola desde yo\n    texto_ellos: hola desde ellos\n"
	if err := os.WriteFile(filepath.Join(camino, "config.yaml"), []byte(config), 0o600); err != nil {
		t.Fatalf("escribir la configuración: %v", err)
	}
	t.Setenv("HOME", home)

	var stdout, stderr bytes.Buffer
	code := run([]string{"reproducir", "--yo", yo, "--ellos", ellos, "--rapido",
		"--motor", "fake", "--salida", salida}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("código de salida %d, se esperaba 0 (error: %s)", code, stderr.String())
	}

	carpetas, err := os.ReadDir(salida)
	if err != nil {
		t.Fatalf("leer la carpeta de salida: %v", err)
	}
	if len(carpetas) != 1 {
		t.Fatalf("hay %d carpetas en la salida, se esperaba 1", len(carpetas))
	}
	md, err := os.ReadFile(filepath.Join(salida, carpetas[0].Name(), "transcripcion.md"))
	if err != nil {
		t.Fatalf("leer el Markdown: %v", err)
	}
	if !strings.Contains(string(md), "hola desde yo") || !strings.Contains(string(md), "hola desde ellos") {
		t.Errorf("el Markdown no tiene lo transcrito:\n%s", md)
	}
}

// TestRetranscribir comprueba que la orden retranscribir vuelve a pasar el audio de
// una llamada por el motor y rehace el Markdown. No debe pedir la carpeta de salida:
// la llamada ya está grabada y solo se reescribe.
func TestRetranscribir(t *testing.T) {
	dir := t.TempDir()
	carpeta := filepath.Join(dir, "2026-12-16_1032_prueba")
	if err := os.MkdirAll(carpeta, 0o700); err != nil {
		t.Fatalf("crear la carpeta: %v", err)
	}
	escribirWAV(t, carpeta, "yo.wav", 2*time.Second)
	escribirWAV(t, carpeta, "ellos.wav", 2*time.Second)

	// La configuración da el guion del motor falso.
	home := t.TempDir()
	camino := filepath.Join(home, ".config", "sidetone")
	if err := os.MkdirAll(camino, 0o700); err != nil {
		t.Fatalf("crear la carpeta: %v", err)
	}
	config := "motores:\n  fake:\n    texto_yo: hola de nuevo\n    texto_ellos: hola otra vez\n"
	if err := os.WriteFile(filepath.Join(camino, "config.yaml"), []byte(config), 0o600); err != nil {
		t.Fatalf("escribir la configuración: %v", err)
	}
	t.Setenv("HOME", home)

	var stdout, stderr bytes.Buffer
	code := run([]string{"retranscribir", carpeta, "--motor", "fake"}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("código de salida %d, se esperaba 0 (error: %s)", code, stderr.String())
	}
	md, err := os.ReadFile(filepath.Join(carpeta, "transcripcion.md"))
	if err != nil {
		t.Fatalf("leer el Markdown: %v", err)
	}
	if !strings.Contains(string(md), "hola de nuevo") {
		t.Errorf("el Markdown no tiene lo retranscrito:\n%s", md)
	}
}

// TestAvisoDeDiarizacionNoImplementada comprueba que, si la configuración activa la
// diarización, el programa avisa de que todavía no hace nada en vez de callarlo.
func TestAvisoDeDiarizacionNoImplementada(t *testing.T) {
	var stderr bytes.Buffer
	avisaDiarizacion(config.Config{}, &stderr)
	if stderr.Len() != 0 {
		t.Errorf("sin la diarización activada no debe haber aviso: %q", stderr.String())
	}

	stderr.Reset()
	avisaDiarizacion(config.Config{Diarizacion: config.Diarizacion{Activa: true}}, &stderr)
	if !strings.Contains(stderr.String(), "diarización") {
		t.Errorf("con la diarización activada debe avisar de que no está implementada: %q", stderr.String())
	}
	if !strings.Contains(stderr.String(), "no está implementada") {
		t.Errorf("el aviso debe decir que no está implementada: %q", stderr.String())
	}
}

// TestReparar comprueba que la orden repara rehace el Markdown a partir del diario.
func TestReparar(t *testing.T) {
	dir := t.TempDir()
	carpeta := filepath.Join(dir, "2026-12-15_1032_prueba")
	if err := os.MkdirAll(carpeta, 0o700); err != nil {
		t.Fatalf("crear la carpeta: %v", err)
	}
	linea1 := `{"t":"final","id":"yo-0001","canal":"yo","inicio_ms":1000,"fin_ms":2000,"texto":"hola"}`
	linea2 := `{"t":"final","id":"ellos-0001","canal":"ellos","inicio_ms":3000,"fin_ms":4000,"texto":"buenas"}`
	if err := os.WriteFile(filepath.Join(carpeta, "eventos.jsonl"), []byte(linea1+"\n"+linea2+"\n"), 0o600); err != nil {
		t.Fatalf("escribir el diario: %v", err)
	}
	meta := `{"inicio":"2026-12-15T10:32:05+01:00","fin":"2026-12-15T10:42:05+01:00","titulo":"prueba","motor":"fake","idioma":"es","canales":{}}`
	if err := os.WriteFile(filepath.Join(carpeta, "llamada.json"), []byte(meta), 0o600); err != nil {
		t.Fatalf("escribir la ficha: %v", err)
	}

	var stdout, stderr bytes.Buffer
	if code := run([]string{"reparar", carpeta}, &stdout, &stderr); code != 0 {
		t.Fatalf("código de salida %d, se esperaba 0 (error: %s)", code, stderr.String())
	}

	md, err := os.ReadFile(filepath.Join(carpeta, "transcripcion.md"))
	if err != nil {
		t.Fatalf("leer el Markdown: %v", err)
	}
	if !strings.Contains(string(md), "hola") || !strings.Contains(string(md), "buenas") {
		t.Errorf("el Markdown no se ha reconstruido:\n%s", md)
	}
}

// TestConfigEscribeElEjemplo comprueba que la orden config escribe un fichero de
// ejemplo que se puede cargar.
func TestConfigEscribeElEjemplo(t *testing.T) {
	dir := t.TempDir()
	ruta := filepath.Join(dir, "config.yaml")

	var stdout, stderr bytes.Buffer
	if code := run([]string{"config", "--salida", ruta}, &stdout, &stderr); code != 0 {
		t.Fatalf("código de salida %d, se esperaba 0 (error: %s)", code, stderr.String())
	}
	datos, err := os.ReadFile(ruta)
	if err != nil {
		t.Fatalf("leer el ejemplo: %v", err)
	}
	if !strings.Contains(string(datos), "salida:") {
		t.Errorf("el ejemplo no parece una configuración:\n%s", datos)
	}
}

// escribirWAV escribe un WAV de silencio de la duración dada y devuelve su ruta.
func escribirWAV(t *testing.T, dir, nombre string, dur time.Duration) string {
	t.Helper()
	ruta := filepath.Join(dir, nombre)
	if err := audio.WriteWAV(ruta, audio.Silence(audio.DurationToSamples(dur))); err != nil {
		t.Fatalf("escribir %s: %v", ruta, err)
	}
	return ruta
}
