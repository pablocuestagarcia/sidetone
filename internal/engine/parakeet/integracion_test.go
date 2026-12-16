//go:build integracion

package parakeet

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/pablocuestagarcia/sidetone/internal/audio"
	"github.com/pablocuestagarcia/sidetone/internal/engine"
	"github.com/pablocuestagarcia/sidetone/internal/wer"
)

const (
	// urlServidor es la dirección del servidor parakeet de las pruebas de integración.
	// Se puede cambiar con la variable de entorno PARAKEET_URL.
	urlServidor = "http://127.0.0.1:5092"
	// umbralWER es la tasa de error por palabras que se admite en las frases de prueba.
	// Medido contra el servidor real el 2026-12-16: 0,000 en las frases de español y
	// 0,133, 0,050 y 0,107 en las de inglés. El umbral queda por encima del peor caso.
	umbralWER = 0.20
	// umbralWERLargo es el máximo que se admite en los audios largos (la llamada
	// simulada y el de dos voces). El motor puede perder un tramo al segmentar, así
	// que se admite algo más que en las frases sueltas.
	umbralWERLargo = 0.45
)

// audiosPrueba son las frases con su texto de referencia: nombre del WAV y del TXT.
var audiosPrueba = []struct {
	wav    string
	idioma string
}{
	{"es-01", "es"},
	{"es-02", "es"},
	{"es-03", "es"},
	{"es-04", "es"},
	{"en-01", "en"},
	{"en-02", "en"},
	{"en-03", "en"},
}

// TestIntegracionWER transcribe las frases de prueba contra el servidor real y mide la
// tasa de error por palabras. Si el servidor no está en marcha, la prueba se salta.
func TestIntegracionWER(t *testing.T) {
	e := motorReal(t)

	for _, a := range audiosPrueba {
		t.Run(a.wav, func(t *testing.T) {
			referencia := leerReferencia(t, a.wav)
			pcm := leerAudio(t, a.wav)

			texto := transcribir(t, e, a.idioma, pcm)
			tasa := wer.Rate(referencia, texto)
			t.Logf("%s: WER %.3f (%s)", a.wav, tasa, texto)
			if tasa > umbralWER {
				t.Errorf("el WER de %s es %.3f y el máximo es %.3f", a.wav, tasa, umbralWER)
			}
		})
	}
}

// TestIntegracionWERLlamadaSimulada mide el WER de los audios largos: la llamada
// simulada y el audio de dos voces. Su referencia no está en un .txt sino en los
// ficheros .tsv, que tienen una fila por turno con su canal, su hora y su texto.
func TestIntegracionWERLlamadaSimulada(t *testing.T) {
	e := motorReal(t)

	casos := []struct {
		wav        string
		referencia string
	}{
		{"llamada-yo", referenciaGuion("llamada-guion.tsv", "yo")},
		{"llamada-ellos", referenciaGuion("llamada-guion.tsv", "ellos")},
		{"ellos-dos-voces", referenciaTurnos("ellos-dos-voces-turnos.tsv")},
	}
	for _, c := range casos {
		t.Run(c.wav, func(t *testing.T) {
			pcm := leerAudio(t, c.wav)
			texto := transcribir(t, e, "es", pcm)
			tasa := wer.Rate(c.referencia, texto)
			t.Logf("%s: WER %.3f (%d palabras de referencia)", c.wav, tasa, len(wer.Normalize(c.referencia)))
			// El umbral de las frases cortas es de 0,20. En un audio largo el motor
			// puede perder algún tramo, así que se admite algo más.
			if tasa > umbralWERLargo {
				t.Errorf("el WER de %s es %.3f y el máximo es %.3f", c.wav, tasa, umbralWERLargo)
			}
		})
	}
}

// referenciaGuion devuelve el texto de referencia de un canal del guion de la llamada
// simulada: las filas del .tsv de ese canal, con su texto unido por espacios.
func referenciaGuion(nombre, canal string) string {
	ruta := filepath.Join("..", "..", "..", "testdata", "audio", nombre)
	datos, err := os.ReadFile(ruta)
	if err != nil {
		return ""
	}
	var textos []string
	for _, linea := range strings.Split(string(datos), "\n") {
		cols := strings.Split(linea, "\t")
		if len(cols) < 4 || cols[0] != canal {
			continue
		}
		textos = append(textos, cols[3])
	}
	return strings.Join(textos, " ")
}

// referenciaTurnos devuelve el texto de referencia del audio de dos voces: el texto de
// todos los turnos, en orden.
func referenciaTurnos(nombre string) string {
	ruta := filepath.Join("..", "..", "..", "testdata", "audio", nombre)
	datos, err := os.ReadFile(ruta)
	if err != nil {
		return ""
	}
	var textos []string
	for _, linea := range strings.Split(string(datos), "\n") {
		cols := strings.Split(linea, "\t")
		if len(cols) < 4 {
			continue
		}
		textos = append(textos, cols[3])
	}
	return strings.Join(textos, " ")
}

// TestIntegracionDosSesiones comprueba que dos canales a la vez no se mezclan ni se
// pierden.
func TestIntegracionDosSesiones(t *testing.T) {
	e := motorReal(t)

	yo := leerAudio(t, "llamada-yo")
	ellos := leerAudio(t, "llamada-ellos")

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	sYo, err := e.Open(ctx, engine.SessionOptions{Channel: engine.Yo, Language: "es"})
	if err != nil {
		t.Fatalf("Open de yo: %v", err)
	}
	sEllos, err := e.Open(ctx, engine.SessionOptions{Channel: engine.Ellos, Language: "es"})
	if err != nil {
		t.Fatalf("Open de ellos: %v", err)
	}

	finYo := hacerTranscripcion(t, sYo, yo)
	finEllos := hacerTranscripcion(t, sEllos, ellos)

	if finYo == "" {
		t.Error("el canal de yo no ha transcrito nada")
	}
	if finEllos == "" {
		t.Error("el canal de ellos no ha transcrito nada")
	}
	if finYo == finEllos {
		t.Error("los dos canales han transcrito lo mismo: se han cruzado")
	}
	t.Logf("yo: %s", finYo)
	t.Logf("ellos: %s", finEllos)
}

// motorReal crea un motor contra el servidor de verdad. Si no responde, la prueba se
// salta: hace falta el contenedor en marcha (make parakeet).
func motorReal(t *testing.T) engine.Engine {
	t.Helper()
	url := os.Getenv("PARAKEET_URL")
	if url == "" {
		url = urlServidor
	}
	e, err := New(map[string]any{"url": url, "espera": "120s"})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	if err := e.Check(ctx); err != nil {
		t.Skipf("el servidor parakeet no está en marcha en %s (arráncalo con «make parakeet»): %v", url, err)
	}
	return e
}

// transcribir pasa el audio por una sesión y devuelve el texto final.
func transcribir(t *testing.T, e engine.Engine, idioma string, pcm []int16) string {
	t.Helper()
	s, err := e.Open(t.Context(), engine.SessionOptions{Channel: engine.Yo, Language: idioma})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	fin := hacerTranscripcion(t, s, pcm)
	if fin == "" {
		t.Error("la sesión no ha transcrito nada")
	}
	return fin
}

// hacerTranscripcion escribe el audio en la sesión, la cierra y devuelve el texto final.
// Los eventos se leen mientras la sesión está abierta: si nadie lee, el emisor los
// descarta al cerrar.
func hacerTranscripcion(t *testing.T, s engine.Session, pcm []int16) string {
	t.Helper()
	var (
		mu     sync.Mutex
		textos []string
	)
	listo := make(chan struct{})
	go func() {
		defer close(listo)
		for ev := range s.Events() {
			if ev.Kind == engine.Final {
				mu.Lock()
				textos = append(textos, ev.Text)
				mu.Unlock()
			}
		}
	}()

	if err := s.Write(pcm); err != nil {
		t.Fatalf("Write: %v", err)
	}
	if err := s.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	<-listo

	mu.Lock()
	defer mu.Unlock()
	return strings.Join(textos, " ")
}

// leerAudio lee un WAV de prueba.
func leerAudio(t *testing.T, nombre string) []int16 {
	t.Helper()
	ruta := filepath.Join("..", "..", "..", "testdata", "audio", nombre+".wav")
	pcm, err := audio.ReadWAV(ruta)
	if err != nil {
		t.Fatalf("leer %s: %v", ruta, err)
	}
	return pcm
}

// leerReferencia lee el texto de referencia de un audio de prueba.
func leerReferencia(t *testing.T, nombre string) string {
	t.Helper()
	ruta := filepath.Join("..", "..", "..", "testdata", "audio", nombre+".txt")
	datos, err := os.ReadFile(ruta)
	if err != nil {
		t.Fatalf("leer %s: %v", ruta, err)
	}
	return string(datos)
}
