package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/pablocuestagarcia/sidetone/internal/capture"
	"github.com/pablocuestagarcia/sidetone/internal/engine"
)

// entornoDePrueba sustituye todos los puntos de inyección por unos que funcionan y
// devuelve la función que los deja como estaban.
func entornoDePrueba(t *testing.T) {
	t.Helper()
	t.Cleanup(restaurarPuntos)
	buscarPrograma = func(string) (string, error) { return "/usr/bin/pw-record", nil }
	comprobarPipeWire = func(context.Context) error { return nil }
	fuentePorDefectoDevuelve = func(context.Context) (string, error) { return "micrófono", nil }
	salidaPorDefectoDevuelve = func(context.Context) (string, error) { return "altavoces", nil }
	comprobarEspacio = func(string) error { return nil }
}

// TestDispositivos comprueba que se listan las fuentes y las salidas, marcando la que
// está por defecto.
func TestDispositivos(t *testing.T) {
	entornoDePrueba(t)
	dispositivosDevuelve = func(context.Context) ([]capture.Device, error) {
		return []capture.Device{
			{ID: 1, Class: "Audio/Source", Name: "micrófono", Description: "Micrófono interno", Default: true},
			{ID: 2, Class: "Audio/Sink", Name: "altavoces", Description: "Altavoces"},
		}, nil
	}

	var stdout, stderr bytes.Buffer
	if code := run([]string{"dispositivos"}, &stdout, &stderr); code != 0 {
		t.Fatalf("código de salida %d, se esperaba 0 (error: %s)", code, stderr.String())
	}
	salida := stdout.String()
	if !strings.Contains(salida, "micrófono") || !strings.Contains(salida, "altavoces") {
		t.Errorf("no se listan los dispositivos:\n%s", salida)
	}
	if !strings.Contains(salida, "* Audio/Source") {
		t.Errorf("no se marca el dispositivo por defecto:\n%s", salida)
	}
	if !strings.Contains(salida, "(Micrófono interno)") {
		t.Errorf("no se muestra la descripción:\n%s", salida)
	}
}

// TestDispositivosSinDispositivos: si no hay dispositivos, es un problema del entorno.
func TestDispositivosSinDispositivos(t *testing.T) {
	entornoDePrueba(t)
	dispositivosDevuelve = func(context.Context) ([]capture.Device, error) {
		return nil, nil
	}

	var stdout, stderr bytes.Buffer
	if code := run([]string{"dispositivos"}, &stdout, &stderr); code != 2 {
		t.Fatalf("código de salida %d, se esperaba 2", code)
	}
	if !strings.Contains(stderr.String(), "no hay dispositivos") {
		t.Errorf("la salida de error no explica el fallo: %q", stderr.String())
	}
}

// TestDispositivosConError: si no se puede leer PipeWire, es un problema del entorno.
func TestDispositivosConError(t *testing.T) {
	entornoDePrueba(t)
	dispositivosDevuelve = func(context.Context) ([]capture.Device, error) {
		return nil, errors.New("no hay PipeWire")
	}

	var stdout, stderr bytes.Buffer
	if code := run([]string{"dispositivos"}, &stdout, &stderr); code != 2 {
		t.Fatalf("código de salida %d, se esperaba 2", code)
	}
	if !strings.Contains(stderr.String(), "no hay PipeWire") {
		t.Errorf("la salida de error no explica el fallo: %q", stderr.String())
	}
}

// TestComprobarTodoBien: si todo está en su sitio, avisa de que todo está listo.
func TestComprobarTodoBien(t *testing.T) {
	entornoDePrueba(t)
	t.Setenv("HOME", t.TempDir())
	crearMotor = func(string, map[string]any) (engine.Engine, error) {
		return motorFalsoDePrueba{}, nil
	}

	var stdout, stderr bytes.Buffer
	if code := run([]string{"comprobar"}, &stdout, &stderr); code != 0 {
		t.Fatalf("código de salida %d, se esperaba 0 (error: %s)", code, stderr.String())
	}
	salida := stdout.String()
	if !strings.Contains(salida, "todo listo") {
		t.Errorf("no dice que todo está listo:\n%s", salida)
	}
	for _, ok := range []string{"pw-record", "PipeWire", "fuente", "salida", "motor", "espacio"} {
		if !strings.Contains(salida, "ok    ") || !strings.Contains(salida, ok) {
			t.Errorf("no comprueba %q:\n%s", ok, salida)
		}
	}
}

// TestComprobarConFallos: cada comprobación que falla dice cómo arreglarlo.
func TestComprobarConFallos(t *testing.T) {
	entornoDePrueba(t)
	t.Setenv("HOME", t.TempDir())
	buscarPrograma = func(string) (string, error) { return "", errors.New("no está") }
	comprobarPipeWire = func(context.Context) error { return errors.New("PipeWire no responde") }
	fuentePorDefectoDevuelve = func(context.Context) (string, error) { return "", errors.New("no hay fuente") }
	salidaPorDefectoDevuelve = func(context.Context) (string, error) { return "", errors.New("no hay salida") }
	comprobarEspacio = func(string) error { return errors.New("no hay espacio") }
	crearMotor = func(string, map[string]any) (engine.Engine, error) {
		return motorFalsoDePrueba{}, nil
	}

	var stdout, stderr bytes.Buffer
	if code := run([]string{"comprobar"}, &stdout, &stderr); code != 2 {
		t.Fatalf("código de salida %d, se esperaba 2", code)
	}
	salida := stdout.String()
	if !strings.Contains(salida, "FALLA") {
		t.Errorf("no dice qué falla:\n%s", salida)
	}
	if !strings.Contains(salida, "cómo arreglarlo") {
		t.Errorf("no dice cómo arreglarlo:\n%s", salida)
	}
	if !strings.Contains(stderr.String(), "comprobación(es) sin superar") {
		t.Errorf("la salida de error no resume los fallos: %q", stderr.String())
	}
}

// TestComprobarConMotorDesconocido: un motor que no existe se dice con los que sí.
func TestComprobarConMotorDesconocido(t *testing.T) {
	entornoDePrueba(t)
	t.Setenv("HOME", t.TempDir())
	var stdout, stderr bytes.Buffer
	code := run([]string{"comprobar", "--motor", "inventado"}, &stdout, &stderr)
	if code != 2 {
		t.Fatalf("código de salida %d, se esperaba 2", code)
	}
	if !strings.Contains(stdout.String(), "está registrado") {
		t.Errorf("no avisa del motor desconocido:\n%s", stdout.String())
	}
}

// TestComprobarConMotorQueNoResponde: si el motor no está listo, se dice cómo
// arrancarlo.
func TestComprobarConMotorQueNoResponde(t *testing.T) {
	entornoDePrueba(t)
	t.Setenv("HOME", t.TempDir())
	crearMotor = func(string, map[string]any) (engine.Engine, error) {
		return motorFalsoDePrueba{falla: true}, nil
	}

	var stdout, stderr bytes.Buffer
	if code := run([]string{"comprobar"}, &stdout, &stderr); code != 2 {
		t.Fatalf("código de salida %d, se esperaba 2", code)
	}
	if !strings.Contains(stdout.String(), "make parakeet") {
		t.Errorf("no dice cómo arrancar el motor:\n%s", stdout.String())
	}
}

// TestComprobarConConfiguracionInvalida es un error de uso.
func TestComprobarConConfiguracionInvalida(t *testing.T) {
	entornoDePrueba(t)
	home := t.TempDir()
	carpeta := home + "/.config/sidetone"
	if err := os.MkdirAll(carpeta, 0o700); err != nil {
		t.Fatalf("crear la carpeta: %v", err)
	}
	if err := os.WriteFile(carpeta+"/config.yaml", []byte("idioma: italiano\n"), 0o600); err != nil {
		t.Fatalf("escribir la configuración: %v", err)
	}
	t.Setenv("HOME", home)

	var stdout, stderr bytes.Buffer
	if code := run([]string{"comprobar"}, &stdout, &stderr); code != 1 {
		t.Fatalf("código de salida %d, se esperaba 1", code)
	}
	if !strings.Contains(stderr.String(), "idioma") {
		t.Errorf("la salida de error no dice qué falla: %q", stderr.String())
	}
}

// motorFalsoDePrueba es un motor que responde bien o mal, según se le pida.
type motorFalsoDePrueba struct {
	falla bool
}

func (m motorFalsoDePrueba) Name() string { return "falso" }

func (m motorFalsoDePrueba) Capabilities() engine.Capabilities { return engine.Capabilities{} }

func (m motorFalsoDePrueba) Check(context.Context) error {
	if m.falla {
		return errors.New("el motor no responde")
	}
	return nil
}

func (m motorFalsoDePrueba) Open(context.Context, engine.SessionOptions) (engine.Session, error) {
	return nil, errors.New("no se usa")
}
