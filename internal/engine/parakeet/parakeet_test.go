package parakeet

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/pablocuestagarcia/sidetone/internal/audio"
	"github.com/pablocuestagarcia/sidetone/internal/engine"
	"github.com/pablocuestagarcia/sidetone/internal/engine/enginetest"
)

// fraseVoz devuelve el audio de una frase de voz, como la que dice una persona.
func fraseVoz(dur time.Duration) []int16 {
	return enginetest.Speech(dur)
}

// conSilencio devuelve el audio seguido del silencio que cierra la frase.
func conSilencio(pcm []int16) []int16 {
	out := make([]int16, 0, len(pcm)+audio.DurationToSamples(enginetest.Gap))
	out = append(out, pcm...)
	return append(out, audio.Silence(audio.DurationToSamples(enginetest.Gap))...)
}

// motorDePruebas crea un motor que apunta al servidor de pruebas.
func motorDePruebas(t *testing.T, srv *servidorFalso, extra map[string]any) engine.Engine {
	t.Helper()
	cfg := map[string]any{"url": srv.URL()}
	for k, v := range extra {
		cfg[k] = v
	}
	e, err := New(cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return e
}

// TestCheck comprueba la salud del servidor y los errores que se pueden dar.
func TestCheck(t *testing.T) {
	t.Run("sano", func(t *testing.T) {
		srv := newServidor(t)
		e := motorDePruebas(t, srv, nil)
		if err := e.Check(t.Context()); err != nil {
			t.Errorf("Check: %v", err)
		}
	})

	t.Run("el servidor contesta con un error", func(t *testing.T) {
		srv := newServidor(t)
		srv.estado = http.StatusInternalServerError
		e := motorDePruebas(t, srv, nil)
		err := e.Check(t.Context())
		if err == nil {
			t.Fatal("Check no ha fallado con un servidor que devuelve 500")
		}
		if !strings.Contains(err.Error(), "/health") {
			t.Errorf("el error no dice qué ruta falló: %v", err)
		}
	})

	t.Run("el servidor no está listo", func(t *testing.T) {
		srv := newServidor(t)
		srv.salud = `{"status":"starting"}`
		e := motorDePruebas(t, srv, nil)
		err := e.Check(t.Context())
		if err == nil {
			t.Fatal("Check no ha fallado con un servidor que no está listo")
		}
		if !strings.Contains(err.Error(), "no está listo") {
			t.Errorf("el error no explica que el servidor no está listo: %v", err)
		}
	})

	t.Run("el servidor no responde", func(t *testing.T) {
		srv := newServidor(t)
		srv.Close()
		e := motorDePruebas(t, srv, nil)
		if err := e.Check(t.Context()); err == nil {
			t.Fatal("Check no ha fallado con un servidor que no responde")
		}
	})
}

// TestConfigInvalida comprueba que la configuración se rechaza con un mensaje claro.
func TestConfigInvalida(t *testing.T) {
	casos := []struct {
		nombre  string
		cfg     map[string]any
		explica string
	}{
		{"sin url", map[string]any{}, "url"},
		{"url que no es texto", map[string]any{"url": 42}, "url"},
		{"url sin esquema", map[string]any{"url": "127.0.0.1:5092"}, "url"},
		{"url con esquema raro", map[string]any{"url": "ftp://127.0.0.1"}, "url"},
		{"espera que no es duración", map[string]any{"url": "http://x", "espera": "mucho"}, "espera"},
	}
	for _, c := range casos {
		t.Run(c.nombre, func(t *testing.T) {
			_, err := New(c.cfg)
			if err == nil {
				t.Fatal("New no ha fallado")
			}
			if !strings.Contains(err.Error(), c.explica) {
				t.Errorf("el error no menciona la clave %q: %v", c.explica, err)
			}
		})
	}
}

// TestNombreYCapacidades comprueba lo que el motor dice de sí mismo.
func TestNombreYCapacidades(t *testing.T) {
	srv := newServidor(t)
	e := motorDePruebas(t, srv, nil)
	if e.Name() != "parakeet" {
		t.Errorf("el motor se llama %q, se esperaba %q", e.Name(), "parakeet")
	}
	caps := e.Capabilities()
	if caps.Streaming {
		t.Error("el motor por frases no da parciales")
	}
}

// TestFormularioRecibido comprueba lo que llega al servidor: el WAV válido y los campos
// que necesita.
func TestFormularioRecibido(t *testing.T) {
	srv := newServidor(t)
	srv.programar(respuestaFalsa{texto: "hola qué tal"})
	e := motorDePruebas(t, srv, nil)

	s, err := e.Open(t.Context(), engine.SessionOptions{Channel: engine.Yo, Language: "es"})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	pcm := fraseVoz(1200 * time.Millisecond)
	if err := s.Write(conSilencio(pcm)); err != nil {
		t.Fatalf("Write: %v", err)
	}
	if err := s.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	recibidas := srv.recibidas()
	if len(recibidas) != 1 {
		t.Fatalf("el servidor ha recibido %d transcripciones, se esperaba 1", len(recibidas))
	}
	p := recibidas[0]
	if p.nombre != "yo-0001.wav" {
		t.Errorf("el fichero se llama %q, se esperaba %q", p.nombre, "yo-0001.wav")
	}
	if p.idioma != "es" {
		t.Errorf("el idioma enviado es %q, se esperaba %q", p.idioma, "es")
	}
	if p.formato != "verbose_json" {
		t.Errorf("el formato enviado es %q, se esperaba %q", p.formato, "verbose_json")
	}
	if p.canal != "yo" {
		t.Errorf("la transcripción es del canal %q, se esperaba %q", p.canal, "yo")
	}
	// El WAV tiene que ser el de la frase: 1,2 s de voz, con el margen de un bloque.
	esperado := audio.DurationToSamples(1200 * time.Millisecond)
	if dif := p.muestras - esperado; dif > audio.BlockSamples || dif < -audio.BlockSamples {
		t.Errorf("el servidor ha recibido %d muestras, se esperaban unas %d", p.muestras, esperado)
	}
}

// TestCabeceraDeAutorizacion comprueba que la clave de API se manda solo si está en la
// variable de entorno, nunca desde el fichero de configuración.
func TestCabeceraDeAutorizacion(t *testing.T) {
	t.Run("sin clave", func(t *testing.T) {
		t.Setenv(apiKeyVar, "")
		srv := newServidor(t)
		srv.programar(respuestaFalsa{texto: "hola"})
		e := motorDePruebas(t, srv, nil)
		s := abrirSesion(t, e, engine.Yo)
		if err := s.Write(conSilencio(fraseVoz(1200 * time.Millisecond))); err != nil {
			t.Fatalf("Write: %v", err)
		}
		if err := s.Close(); err != nil {
			t.Fatalf("Close: %v", err)
		}
		if got := srv.recibidas()[0].authorization; got != "" {
			t.Errorf("se ha enviado la cabecera de autorización %q sin clave", got)
		}
	})

	t.Run("con clave", func(t *testing.T) {
		t.Setenv(apiKeyVar, "clave-secreta")
		srv := newServidor(t)
		srv.programar(respuestaFalsa{texto: "hola"})
		e := motorDePruebas(t, srv, nil)
		s := abrirSesion(t, e, engine.Yo)
		if err := s.Write(conSilencio(fraseVoz(1200 * time.Millisecond))); err != nil {
			t.Fatalf("Write: %v", err)
		}
		if err := s.Close(); err != nil {
			t.Fatalf("Close: %v", err)
		}
		if got := srv.recibidas()[0].authorization; got != "Bearer clave-secreta" {
			t.Errorf("la cabecera de autorización es %q, se esperaba %q", got, "Bearer clave-secreta")
		}
	})
}

// TestOpenSinIdioma comprueba que la sesión no se abre sin idioma: el servidor
// transcribiría en inglés.
func TestOpenSinIdioma(t *testing.T) {
	srv := newServidor(t)
	e := motorDePruebas(t, srv, nil)
	_, err := e.Open(t.Context(), engine.SessionOptions{Channel: engine.Yo})
	if err == nil {
		t.Fatal("Open sin idioma no ha fallado")
	}
	if !strings.Contains(err.Error(), "idioma") {
		t.Errorf("el error no menciona el idioma: %v", err)
	}
}

// TestCanalDesconocido comprueba que no se abre una sesión de un canal que no existe.
func TestCanalDesconocido(t *testing.T) {
	srv := newServidor(t)
	e := motorDePruebas(t, srv, nil)
	if _, err := e.Open(t.Context(), engine.SessionOptions{Channel: "otro", Language: "es"}); err == nil {
		t.Fatal("Open con un canal desconocido no ha fallado")
	}
}

// abrirSesion abre una sesión de prueba para un canal.
func abrirSesion(t *testing.T, e engine.Engine, ch engine.Channel) engine.Session {
	t.Helper()
	s, err := e.Open(context.Background(), engine.SessionOptions{Channel: ch, Language: "es"})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	return s
}
