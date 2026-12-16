package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/pablocuestagarcia/sidetone/internal/vad"
)

// TestValoresPorDefecto comprueba que, sin fichero ni entorno, se usan los valores por
// defecto.
func TestValoresPorDefecto(t *testing.T) {
	sinConfig(t)
	cfg, err := Cargar(Opciones{})
	if err != nil {
		t.Fatalf("Cargar: %v", err)
	}
	if cfg.Salida != SalidaPorDefecto {
		t.Errorf("la carpeta de salida es %q, se esperaba %q", cfg.Salida, SalidaPorDefecto)
	}
	if cfg.Motor != MotorPorDefecto {
		t.Errorf("el motor es %q, se esperaba %q", cfg.Motor, MotorPorDefecto)
	}
	if cfg.Idioma != IdiomaPorDefecto {
		t.Errorf("el idioma es %q, se esperaba %q", cfg.Idioma, IdiomaPorDefecto)
	}
	if cfg.Audio.Frecuencia != FrecuenciaPorDefecto {
		t.Errorf("la frecuencia es %d, se esperaba %d", cfg.Audio.Frecuencia, FrecuenciaPorDefecto)
	}
	if cfg.Segmentador.PausaMS != int(vad.DefaultPausa.Milliseconds()) {
		t.Errorf("la pausa es %d ms, se esperaban %d", cfg.Segmentador.PausaMS, vad.DefaultPausa.Milliseconds())
	}
}

// TestPrecedencia comprueba que mandan las opciones sobre el entorno y el entorno sobre el
// fichero.
func TestPrecedencia(t *testing.T) {
	dir := t.TempDir()
	ruta := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(ruta, []byte("idioma: en\nmotor: parakeet\nsalida: /del/fichero\n"), 0o600); err != nil {
		t.Fatalf("escribir: %v", err)
	}

	// El fichero manda sobre los valores por defecto.
	cfg, err := Cargar(Opciones{Fichero: ruta})
	if err != nil {
		t.Fatalf("Cargar: %v", err)
	}
	if cfg.Idioma != "en" || cfg.Salida != "/del/fichero" {
		t.Errorf("el fichero no se ha aplicado: %+v", cfg)
	}

	// El entorno manda sobre el fichero.
	t.Setenv(envIdioma, "es")
	t.Setenv(envSalida, "/del/entorno")
	cfg, err = Cargar(Opciones{Fichero: ruta})
	if err != nil {
		t.Fatalf("Cargar: %v", err)
	}
	if cfg.Idioma != "es" || cfg.Salida != "/del/entorno" {
		t.Errorf("el entorno no manda sobre el fichero: %+v", cfg)
	}

	// La línea de órdenes manda sobre todo.
	cfg, err = Cargar(Opciones{Fichero: ruta, Idioma: "en", Salida: "/de/la/orden"})
	if err != nil {
		t.Fatalf("Cargar: %v", err)
	}
	if cfg.Idioma != "en" || cfg.Salida != "/de/la/orden" {
		t.Errorf("la línea de órdenes no manda: %+v", cfg)
	}
}

// TestSegmentadorPorEntornoYPorOpciones comprueba cómo se cambian los parámetros del
// segmentador.
func TestSegmentadorPorEntornoYPorOpciones(t *testing.T) {
	sinConfig(t)
	t.Setenv(envPausaMS, "900")
	cfg, err := Cargar(Opciones{})
	if err != nil {
		t.Fatalf("Cargar: %v", err)
	}
	if cfg.Segmentador.PausaMS != 900 {
		t.Errorf("la pausa es %d ms, se esperaban 900", cfg.Segmentador.PausaMS)
	}

	cfg, err = Cargar(Opciones{Segmentador: &Segmentador{PausaMS: 1200, PrevioMS: 100, MinimoMS: 300, MaximoS: 15}})
	if err != nil {
		t.Fatalf("Cargar: %v", err)
	}
	if cfg.Segmentador.PausaMS != 1200 || cfg.Segmentador.MaximoS != 15 {
		t.Errorf("las opciones del segmentador no se han aplicado: %+v", cfg.Segmentador)
	}
}

// TestEntornoNoNumerico comprueba que una variable de entorno que no es un número da un
// error claro.
func TestEntornoNoNumerico(t *testing.T) {
	sinConfig(t)
	t.Setenv(envPausaMS, "mucho")
	_, err := Cargar(Opciones{})
	if err == nil {
		t.Fatal("Cargar no ha fallado con una variable que no es un número")
	}
	if !strings.Contains(err.Error(), envPausaMS) {
		t.Errorf("el error no menciona la variable: %v", err)
	}
}

// TestFicheroIlegible comprueba que un fichero que no se puede leer da un error que dice
// qué fichero es.
func TestFicheroIlegible(t *testing.T) {
	ruta := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(ruta, []byte("esto: [no, es, un, mapa\n"), 0o600); err != nil {
		t.Fatalf("escribir: %v", err)
	}
	_, err := Cargar(Opciones{Fichero: ruta})
	if err == nil {
		t.Fatal("Cargar no ha fallado con un fichero ilegible")
	}
	if !strings.Contains(err.Error(), ruta) {
		t.Errorf("el error no menciona el fichero: %v", err)
	}
}

// TestFicheroQueNoExistePedido comprueba que, si se pide un fichero que no está, es un
// error.
func TestFicheroQueNoExistePedido(t *testing.T) {
	_, err := Cargar(Opciones{Fichero: filepath.Join(t.TempDir(), "no-existe.yaml")})
	if err == nil {
		t.Fatal("Cargar no ha fallado con un fichero que no existe")
	}
}

// TestValoresInvalidos comprueba que cada clave inválida da un error que dice qué clave
// falla.
func TestValoresInvalidos(t *testing.T) {
	casos := []struct {
		nombre string
		yaml   string
		clave  string
	}{
		{"idioma", "idioma: fr\n", "idioma"},
		{"frecuencia", "audio:\n  frecuencia: 44100\n", "audio.frecuencia"},
		{"pausa", "segmentador:\n  pausa_ms: 0\n", "segmentador.pausa_ms"},
		{"color", "terminal:\n  color: siempre\n", "terminal.color"},
	}
	for _, c := range casos {
		t.Run(c.nombre, func(t *testing.T) {
			ruta := filepath.Join(t.TempDir(), "config.yaml")
			if err := os.WriteFile(ruta, []byte(c.yaml), 0o600); err != nil {
				t.Fatalf("escribir: %v", err)
			}
			_, err := Cargar(Opciones{Fichero: ruta})
			if err == nil {
				t.Fatal("Cargar no ha fallado")
			}
			if !strings.Contains(err.Error(), c.clave) {
				t.Errorf("el error no menciona la clave %q: %v", c.clave, err)
			}
		})
	}
}

// TestEjemploEsValido comprueba que el fichero de ejemplo que escribe «sidetone config»
// se puede cargar sin errores.
func TestEjemploEsValido(t *testing.T) {
	ruta := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(ruta, Ejemplo(), 0o600); err != nil {
		t.Fatalf("escribir: %v", err)
	}
	cfg, err := Cargar(Opciones{Fichero: ruta})
	if err != nil {
		t.Fatalf("el ejemplo no se puede cargar: %v", err)
	}
	if cfg.Motor != "parakeet" {
		t.Errorf("el motor del ejemplo es %q", cfg.Motor)
	}
}

// TestMotorCfgPoneElSegmentador comprueba que la configuración del motor lleva los
// parámetros del segmentador.
func TestMotorCfgPoneElSegmentador(t *testing.T) {
	sinConfig(t)
	cfg, err := Cargar(Opciones{})
	if err != nil {
		t.Fatalf("Cargar: %v", err)
	}
	bloque := cfg.MotorCfg("parakeet")
	if bloque["url"] != "http://127.0.0.1:5092" {
		t.Errorf("la url del motor es %v", bloque["url"])
	}
	seg, ok := bloque["segmentador"].(map[string]any)
	if !ok {
		t.Fatalf("el bloque del segmentador es %T", bloque["segmentador"])
	}
	if seg["pausa_ms"] != cfg.Segmentador.PausaMS {
		t.Errorf("la pausa del segmentador es %v, se esperaba %d", seg["pausa_ms"], cfg.Segmentador.PausaMS)
	}
}

// TestRutaSalidaDespliegaLaTilde comprueba que la «~» se cambia por la carpeta del
// usuario.
func TestRutaSalidaDespliegaLaTilde(t *testing.T) {
	sinConfig(t)
	cfg, err := Cargar(Opciones{})
	if err != nil {
		t.Fatalf("Cargar: %v", err)
	}
	ruta, err := cfg.RutaSalida()
	if err != nil {
		t.Fatalf("RutaSalida: %v", err)
	}
	if strings.HasPrefix(ruta, "~") {
		t.Errorf("la ruta sigue con la tilde: %q", ruta)
	}
	if !strings.HasSuffix(ruta, "Llamadas") {
		t.Errorf("la ruta no termina en Llamadas: %q", ruta)
	}
}

// sinConfig apunta la carpeta del usuario a un directorio vacío, para que las pruebas no
// dependan de la configuración real del usuario.
func sinConfig(t *testing.T) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
}

// TestVAD: la configuración de la segmentación se traduce a la del segmentador.
func TestVAD(t *testing.T) {
	cfg := porDefecto()
	cfg.Segmentador.PausaMS = 700
	cfg.Segmentador.PrevioMS = 250
	cfg.Segmentador.MinimoMS = 300
	cfg.Segmentador.MaximoS = 25
	v := cfg.VAD()
	if v.Pausa != 700*time.Millisecond {
		t.Errorf("la pausa es %s", v.Pausa)
	}
	if v.Previo != 250*time.Millisecond {
		t.Errorf("el previo es %s", v.Previo)
	}
	if v.Minimo != 300*time.Millisecond {
		t.Errorf("el mínimo es %s", v.Minimo)
	}
	if v.Maximo != 25*time.Second {
		t.Errorf("el máximo es %s", v.Maximo)
	}
}
