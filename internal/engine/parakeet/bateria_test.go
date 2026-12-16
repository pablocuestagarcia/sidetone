package parakeet

import (
	"net/http"
	"testing"
	"time"

	"github.com/pablocuestagarcia/sidetone/internal/engine"
	"github.com/pablocuestagarcia/sidetone/internal/engine/enginetest"
)

// TestBateriaDeContrato pasa el motor de verdad por la batería de contrato que debe
// cumplir todo motor. El servidor de pruebas hace de parakeet: responde con el texto
// que le han programado.
func TestBateriaDeContrato(t *testing.T) {
	enginetest.Run(t, func(tb enginetest.TB) enginetest.Harness {
		return nuevoHarness(tb)
	})
}

// nuevoHarness monta un motor parakeet contra el servidor de pruebas y devuelve lo que
// la batería necesita para hacerlo hablar y fallar.
func nuevoHarness(tb enginetest.TB) enginetest.Harness {
	tb.Helper()
	srv := newServidor(tb)
	e, err := New(map[string]any{"url": srv.URL()})
	if err != nil {
		tb.Fatalf("New: %v", err)
	}

	return enginetest.Harness{
		Engine: e,
		// Say programa una intervención y devuelve el audio que la produce: el motor lo
		// corta en frases y el servidor responde con el texto programado.
		Say: func(text string) []int16 {
			srv.programar(respuestaFalsa{texto: text})
			return enginetest.Speech(1200 * time.Millisecond)
		},
		// Fail hace que el servidor responda con un error.
		Fail: func(err error) {
			if err != nil {
				srv.fallarSiempre(http.StatusServiceUnavailable)
				return
			}
			srv.fallarSiempre(0)
		},
		// Delay fija cuánto tarda el servidor en responder.
		Delay: func(d time.Duration) { srv.tardar(d) },
		// Received devuelve el audio que el motor ha tomado de la sesión: el de las
		// frases que ha enviado al servidor.
		Received: func(ch engine.Channel) []int16 {
			var out []int16
			for _, p := range srv.recibidas() {
				if p.canal == string(ch) {
					out = append(out, p.pcm...)
				}
			}
			return out
		},
	}
}
