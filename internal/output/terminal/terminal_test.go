package terminal

import (
	"bytes"
	"errors"
	"flag"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/pablocuestagarcia/sidetone/internal/engine"
	"github.com/pablocuestagarcia/sidetone/internal/timeline"
)

var update = flag.Bool("update", false, "actualiza los ficheros de referencia de testdata")

func inicio() time.Time {
	return time.Date(2026, 12, 15, 10, 32, 5, 0, time.FixedZone("CET", 3600))
}

func compararGolden(t *testing.T, nombre string, got []byte) {
	t.Helper()
	ruta := filepath.Join("testdata", nombre)
	if *update {
		if err := os.MkdirAll("testdata", 0o755); err != nil {
			t.Fatalf("no se puede crear testdata: %v", err)
		}
		if err := os.WriteFile(ruta, got, 0o644); err != nil {
			t.Fatalf("no se puede escribir %s: %v", ruta, err)
		}
		return
	}
	quiero, err := os.ReadFile(ruta)
	if err != nil {
		t.Fatalf("no se puede leer %s: %v (ejecuta go test -update)", ruta, err)
	}
	if !bytes.Equal(got, quiero) {
		t.Errorf("salida distinta de %s\n--- obtenido ---\n%q\n--- esperado ---\n%q", ruta, got, quiero)
	}
}

type relojFalso struct {
	t time.Time
}

func (r *relojFalso) ahora() time.Time       { return r.t }
func (r *relojFalso) avanza(d time.Duration) { r.t = r.t.Add(d) }

func TestSinTerminal(t *testing.T) {
	var buf bytes.Buffer
	s := New(&buf, Options{Inicio: inicio(), Motor: "parakeet", Color: false, Live: false})
	sucesos := []timeline.Utterance{
		{ID: "yo-1", Channel: engine.Yo, Start: 12 * time.Second, Text: "parcial que no sale", Final: false},
		{ID: "yo-1", Channel: engine.Yo, Start: 2 * time.Second, End: 4 * time.Second, Text: "Hola, ¿se me oye bien?", Final: true},
		{ID: "ellos-1", Channel: engine.Ellos, Start: 5 * time.Second, End: 8 * time.Second, Text: "Sí, perfectamente. Cuando quieras empezamos.", Final: true},
		{ID: "ellos-2", Channel: engine.Ellos, Start: 10 * time.Second, End: 22 * time.Second, Err: "parakeet: 503", Final: true},
		{ID: "yo-2", Channel: engine.Yo, Start: 30 * time.Second, End: 32 * time.Second, Text: "Pues vamos con el primer punto.", Final: true},
	}
	for _, u := range sucesos {
		if err := s.Update(u); err != nil {
			t.Fatalf("Update: %v", err)
		}
	}
	if err := s.Close(timeline.Summary{}); err != nil {
		t.Fatalf("Close: %v", err)
	}
	quiero := "" +
		" 10:32:07  yo     Hola, ¿se me oye bien?\n" +
		" 10:32:10  ellos  Sí, perfectamente. Cuando quieras empezamos.\n" +
		" 10:32:15  ellos  (sin transcribir, 12 s)\n" +
		" 10:32:35  yo     Pues vamos con el primer punto.\n"
	if got := buf.String(); got != quiero {
		t.Errorf("texto inesperado\n--- obtenido ---\n%q\n--- esperado ---\n%q", got, quiero)
	}
	if strings.Contains(buf.String(), "\x1b") {
		t.Error("sin color no debe haber secuencias ANSI")
	}
}

func TestSinTerminalOrdenDeLlegada(t *testing.T) {
	var buf bytes.Buffer
	s := New(&buf, Options{Inicio: inicio(), Color: false, Live: false})
	primero := timeline.Utterance{ID: "a", Channel: engine.Yo, Start: 30 * time.Second, Text: "llega antes", Final: true}
	segundo := timeline.Utterance{ID: "b", Channel: engine.Ellos, Start: 2 * time.Second, Text: "empieza antes", Final: true}
	if err := s.Update(primero); err != nil {
		t.Fatal(err)
	}
	if err := s.Update(segundo); err != nil {
		t.Fatal(err)
	}
	quiero := " 10:32:35  yo     llega antes\n 10:32:07  ellos  empieza antes\n"
	if got := buf.String(); got != quiero {
		t.Errorf("las líneas deben salir en orden de llegada:\n%q", got)
	}
}

func TestColorPorCanal(t *testing.T) {
	var buf bytes.Buffer
	s := New(&buf, Options{Inicio: inicio(), Color: true, Live: false})
	if err := s.Update(timeline.Utterance{ID: "a", Channel: engine.Yo, Start: 2 * time.Second, Text: "hola", Final: true}); err != nil {
		t.Fatal(err)
	}
	if err := s.Update(timeline.Utterance{ID: "b", Channel: engine.Ellos, Start: 5 * time.Second, Text: "adiós", Final: true}); err != nil {
		t.Fatal(err)
	}
	quiero := " 10:32:07  " + colorYo + "yo" + resetColor + "     hola\n" +
		" 10:32:10  " + colorEllos + "ellos" + resetColor + "  adiós\n"
	if got := buf.String(); got != quiero {
		t.Errorf("colores inesperados:\n%q", got)
	}
}

func TestZonaVivaGolden(t *testing.T) {
	base := inicio()
	rel := &relojFalso{t: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	var buf bytes.Buffer
	s := New(&buf, Options{
		Inicio: base,
		Motor:  "parakeet",
		Color:  true,
		Live:   true,
		Width:  func() int { return 80 },
		Now:    rel.ahora,
	})
	s.Status(timeline.Status{Ahora: 14 * time.Second, NivelYo: -30, NivelEllos: -50, Cola: 0})
	rel.avanza(100 * time.Millisecond)
	if err := s.Update(timeline.Utterance{ID: "yo-1", Channel: engine.Yo, Start: 21 * time.Second, Text: "Pues vamos con el primer punto, que es…", Final: false}); err != nil {
		t.Fatal(err)
	}
	rel.avanza(100 * time.Millisecond)
	s.Status(timeline.Status{Ahora: 15 * time.Second, NivelYo: -30, NivelEllos: -50, Cola: 2 * time.Second, Avisos: []string{"poco disco"}})
	rel.avanza(100 * time.Millisecond)
	if err := s.Update(timeline.Utterance{ID: "ellos-1", Channel: engine.Ellos, Start: 16 * time.Second, Text: "Sí, perfectamente…", Final: false}); err != nil {
		t.Fatal(err)
	}
	rel.avanza(100 * time.Millisecond)
	if err := s.Update(timeline.Utterance{ID: "yo-1", Channel: engine.Yo, Start: 21 * time.Second, End: 24 * time.Second, Text: "Pues vamos con el primer punto, que es el presupuesto.", Final: true}); err != nil {
		t.Fatal(err)
	}
	rel.avanza(100 * time.Millisecond)
	s.Status(timeline.Status{Ahora: 16 * time.Second, NivelYo: -70, NivelEllos: -20, Cola: 0})
	rel.avanza(100 * time.Millisecond)
	if err := s.Update(timeline.Utterance{ID: "ellos-1", Channel: engine.Ellos, Start: 16 * time.Second, End: 18 * time.Second, Text: "Sí, perfectamente.", Final: true}); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(timeline.Summary{}); err != nil {
		t.Fatal(err)
	}
	compararGolden(t, "zona-viva.golden", buf.Bytes())
}

func TestRepintadoLimitadoYPorCambios(t *testing.T) {
	rel := &relojFalso{t: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	var buf bytes.Buffer
	s := New(&buf, Options{Inicio: inicio(), Motor: "parakeet", Live: true, Width: func() int { return 80 }, Now: rel.ahora})
	s.Status(timeline.Status{Ahora: time.Second, NivelYo: -20, NivelEllos: -20})
	primero := buf.Len()
	if primero == 0 {
		t.Fatal("el primer estado debería pintar la zona viva")
	}

	// Mismo estado y reloj parado: no se repinta.
	s.Status(timeline.Status{Ahora: time.Second, NivelYo: -20, NivelEllos: -20})
	if buf.Len() != primero {
		t.Error("un estado idéntico no debe provocar repintado")
	}

	// Estado distinto pero antes de 100 ms: tampoco.
	rel.avanza(50 * time.Millisecond)
	s.Status(timeline.Status{Ahora: 2 * time.Second, NivelYo: -20, NivelEllos: -20})
	if buf.Len() != primero {
		t.Error("no debe repintarse más de una vez cada 100 ms")
	}

	// Pasados 100 ms desde el último repintado, sí, y recoge el último estado pendiente.
	rel.avanza(60 * time.Millisecond)
	s.Status(timeline.Status{Ahora: 2 * time.Second, NivelYo: -20, NivelEllos: -20})
	if buf.Len() == primero {
		t.Error("pasado el intervalo debería repintarse")
	}
	if !strings.Contains(buf.String(), "00:00:02") {
		t.Errorf("la barra debería mostrar el tiempo nuevo:\n%q", buf.String())
	}
}

func TestAnchoYUnicode(t *testing.T) {
	casos := []struct {
		r     rune
		ancho int
	}{
		{'a', 1}, {'ñ', 1}, {'é', 1}, {'中', 2}, {'😀', 2},
		{'\u0301', 0}, {'\u200d', 0}, {'\ufe0f', 0}, {'\x1b', 0},
	}
	for _, c := range casos {
		if got := anchoRune(c.r); got != c.ancho {
			t.Errorf("anchoRune(%q) = %d, se esperaba %d", c.r, got, c.ancho)
		}
	}

	t.Run("recorte por posiciones", func(t *testing.T) {
		ancho := 23
		var buf bytes.Buffer
		s := New(&buf, Options{Inicio: inicio(), Color: false, Live: false, Width: func() int { return ancho }})
		if err := s.Update(timeline.Utterance{ID: "a", Channel: engine.Yo, Start: 2 * time.Second, Text: "añ😀中文", Final: true}); err != nil {
			t.Fatal(err)
		}
		quiero := " 10:32:07  yo     añ😀\n"
		if got := buf.String(); got != quiero {
			t.Errorf("recorte a 23 posiciones: %q, se esperaba %q", got, quiero)
		}

		// El ancho se vuelve a consultar en cada línea: ahora caben más posiciones.
		ancho = 25
		buf.Reset()
		if err := s.Update(timeline.Utterance{ID: "b", Channel: engine.Yo, Start: 3 * time.Second, Text: "añ😀中文", Final: true}); err != nil {
			t.Fatal(err)
		}
		quiero = " 10:32:08  yo     añ😀中\n"
		if got := buf.String(); got != quiero {
			t.Errorf("recorte a 25 posiciones: %q, se esperaba %q", got, quiero)
		}

		// Una marca combinante no se separa de su letra ni cuenta como posición.
		ancho = 20
		buf.Reset()
		if err := s.Update(timeline.Utterance{ID: "c", Channel: engine.Yo, Start: 4 * time.Second, Text: "e\u0301😀", Final: true}); err != nil {
			t.Fatal(err)
		}
		quiero = " 10:32:09  yo     e\u0301\n"
		if got := buf.String(); got != quiero {
			t.Errorf("recorte con combinante: %q, se esperaba %q", got, quiero)
		}
	})

	t.Run("ancho por defecto", func(t *testing.T) {
		for _, ancho := range []int{0, -5} {
			var buf bytes.Buffer
			s := New(&buf, Options{Inicio: inicio(), Color: false, Live: false, Width: func() int { return ancho }})
			if err := s.Update(timeline.Utterance{ID: "a", Channel: engine.Yo, Start: 2 * time.Second, Text: strings.Repeat("a", 100), Final: true}); err != nil {
				t.Fatal(err)
			}
			quiero := " 10:32:07  yo     " + strings.Repeat("a", 62) + "\n"
			if got := buf.String(); got != quiero {
				t.Errorf("ancho %d: %q, se esperaba recorte a 80 posiciones", ancho, got)
			}
		}
	})

	t.Run("nuevas líneas en el texto", func(t *testing.T) {
		var buf bytes.Buffer
		s := New(&buf, Options{Inicio: inicio(), Color: false, Live: false})
		if err := s.Update(timeline.Utterance{ID: "a", Channel: engine.Yo, Start: 2 * time.Second, Text: "una\ndos\r\ntres", Final: true}); err != nil {
			t.Fatal(err)
		}
		quiero := " 10:32:07  yo     una dos tres\n"
		if got := buf.String(); got != quiero {
			t.Errorf("texto con saltos de línea: %q", got)
		}
	})
}

func TestAnchoSeConsultaEnCadaRepintado(t *testing.T) {
	rel := &relojFalso{t: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	var buf bytes.Buffer
	ancho := 80
	llamadas := 0
	s := New(&buf, Options{
		Inicio: inicio(),
		Motor:  "parakeet",
		Live:   true,
		Width:  func() int { llamadas++; return ancho },
		Now:    rel.ahora,
	})
	s.Status(timeline.Status{Ahora: time.Second, NivelYo: -20, NivelEllos: -20})
	if llamadas != 1 {
		t.Fatalf("el primer repintado debe consultar el ancho una vez, se consultó %d", llamadas)
	}
	rel.avanza(100 * time.Millisecond)
	ancho = 20
	buf.Reset()
	s.Status(timeline.Status{Ahora: 2 * time.Second, NivelYo: -20, NivelEllos: -20})
	if llamadas != 2 {
		t.Errorf("cada repintado debe volver a consultar el ancho, se consultó %d veces", llamadas)
	}
	if !strings.Contains(buf.String(), "parakee\n") || strings.Contains(buf.String(), "Ctrl+C") {
		t.Errorf("el repintado debe recortarse al ancho nuevo:\n%q", buf.String())
	}
}

func TestCanalMudo(t *testing.T) {
	rel := &relojFalso{t: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	var buf bytes.Buffer
	s := New(&buf, Options{
		Inicio: inicio(),
		Motor:  "parakeet",
		Live:   true,
		Width:  func() int { return 160 },
		Now:    rel.ahora,
	})
	s.Status(timeline.Status{Ahora: 0, NivelYo: -70, NivelEllos: -20})
	rel.avanza(100 * time.Millisecond)
	s.Status(timeline.Status{Ahora: 29 * time.Second, NivelYo: -70, NivelEllos: -20})
	if strings.Contains(buf.String(), "canal yo mudo") {
		t.Error("antes de 30 s no debe avisar de canal mudo")
	}

	buf.Reset()
	rel.avanza(100 * time.Millisecond)
	s.Status(timeline.Status{Ahora: 30 * time.Second, NivelYo: -70, NivelEllos: -20})
	if !strings.Contains(buf.String(), "canal yo mudo") {
		t.Errorf("a los 30 s seguidos por debajo de -60 dBFS debe avisar:\n%q", buf.String())
	}
	if strings.Contains(buf.String(), "canal ellos mudo") {
		t.Error("el canal ellos no está mudo")
	}

	buf.Reset()
	rel.avanza(100 * time.Millisecond)
	s.Status(timeline.Status{Ahora: 31 * time.Second, NivelYo: -40, NivelEllos: -20})
	if strings.Contains(buf.String(), "canal yo mudo") {
		t.Errorf("al subir el nivel debe desaparecer el aviso:\n%q", buf.String())
	}

	// El canal de ellos se avisa por separado; -60 exactos cuentan como silencio.
	buf.Reset()
	rel.avanza(100 * time.Millisecond)
	s.Status(timeline.Status{Ahora: 32 * time.Second, NivelYo: -20, NivelEllos: -60})
	rel.avanza(100 * time.Millisecond)
	s.Status(timeline.Status{Ahora: 62 * time.Second, NivelYo: -20, NivelEllos: -60})
	if !strings.Contains(buf.String(), "canal ellos mudo") {
		t.Errorf("el canal ellos debe avisar tras 30 s a -60 dBFS:\n%q", buf.String())
	}
}

func TestAvisosEnLaBarra(t *testing.T) {
	var buf bytes.Buffer
	s := New(&buf, Options{Inicio: inicio(), Motor: "parakeet", Live: true, Width: func() int { return 160 }})
	s.Status(timeline.Status{Ahora: 3 * time.Second, NivelYo: -20, NivelEllos: -20, Avisos: []string{"motor caído", "poco disco"}})
	got := buf.String()
	for _, quiero := range []string{"motor caído", "poco disco", "Ctrl+C para colgar"} {
		if !strings.Contains(got, quiero) {
			t.Errorf("falta %q en la barra: %q", quiero, got)
		}
	}
}

func TestCloseSinZonaViva(t *testing.T) {
	var buf bytes.Buffer
	s := New(&buf, Options{Inicio: inicio(), Color: false, Live: false})
	if err := s.Update(timeline.Utterance{ID: "a", Channel: engine.Yo, Start: 2 * time.Second, Text: "hola", Final: true}); err != nil {
		t.Fatal(err)
	}
	antes := buf.String()
	if err := s.Close(timeline.Summary{}); err != nil {
		t.Fatal(err)
	}
	if got := buf.String(); got != antes {
		t.Errorf("Close sin zona viva no debe escribir nada: %q", got)
	}
	if err := s.Close(timeline.Summary{}); err != nil {
		t.Errorf("Close dos veces no debe fallar: %v", err)
	}
}

func TestCloseSinPintados(t *testing.T) {
	var buf bytes.Buffer
	s := New(&buf, Options{Inicio: inicio(), Live: true})
	if err := s.Close(timeline.Summary{}); err != nil {
		t.Fatal(err)
	}
	if buf.Len() != 0 {
		t.Errorf("si la zona viva nunca se pintó, Close no debe escribir nada: %q", buf.String())
	}
}

func TestRestore(t *testing.T) {
	var buf bytes.Buffer
	Restore(&buf)
	quiero := resetColor + showCursor
	if got := buf.String(); got != quiero {
		t.Errorf("Restore = %q, se esperaba %q", got, quiero)
	}
}

func TestIsTerminal(t *testing.T) {
	if IsTerminal(nil) {
		t.Error("nil no es un terminal")
	}
	f, err := os.CreateTemp(t.TempDir(), "salida")
	if err != nil {
		t.Fatal(err)
	}
	if IsTerminal(f) {
		t.Error("un fichero normal no es un terminal")
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	if IsTerminal(r) || IsTerminal(w) {
		t.Error("una tubería no es un terminal")
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	devnull, err := os.OpenFile(os.DevNull, os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if IsTerminal(devnull) {
		t.Error("os.DevNull no es un terminal")
	}
	if err := devnull.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestNewConRelojYAnchoPorDefecto(t *testing.T) {
	var buf bytes.Buffer
	s := New(&buf, Options{Inicio: inicio(), Motor: "parakeet", Live: true})
	s.Status(timeline.Status{Ahora: time.Second, NivelYo: -20, NivelEllos: -20})
	if buf.Len() == 0 {
		t.Error("con Now nil y Width nil la zona viva debe pintarse igualmente")
	}
	if err := s.Close(timeline.Summary{}); err != nil {
		t.Fatal(err)
	}
}

type escritorFalla struct{}

func (escritorFalla) Write([]byte) (int, error) { return 0, errors.New("fallo de escritura") }

type escritorCorto struct{}

func (escritorCorto) Write(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	return len(p) - 1, nil
}

func TestErroresDeEscritura(t *testing.T) {
	s := New(escritorFalla{}, Options{Inicio: inicio(), Color: false, Live: false})
	if err := s.Update(timeline.Utterance{ID: "a", Channel: engine.Yo, Start: 2 * time.Second, Text: "hola", Final: true}); err == nil {
		t.Error("Update debe devolver el error del escritor")
	}
	if err := s.Close(timeline.Summary{}); err == nil {
		t.Error("Close debe devolver el error guardado del escritor")
	}

	sl := New(escritorFalla{}, Options{Inicio: inicio(), Motor: "parakeet", Live: true})
	sl.Status(timeline.Status{Ahora: time.Second, NivelYo: -20, NivelEllos: -20})
	if err := sl.Close(timeline.Summary{}); err == nil {
		t.Error("Close debe devolver el error de escritura de Status")
	}

	sc := New(escritorCorto{}, Options{Inicio: inicio(), Color: false, Live: false})
	if err := sc.Update(timeline.Utterance{ID: "a", Channel: engine.Yo, Start: 2 * time.Second, Text: "hola", Final: true}); err == nil {
		t.Error("una escritura corta debe devolver error")
	}
}

func TestBarrasYCola(t *testing.T) {
	casos := []struct {
		nivel  float64
		quiero string
	}{
		{math.Inf(-1), "▯▯▯▯▯"},
		{math.NaN(), "▯▯▯▯▯"},
		{-60, "▯▯▯▯▯"},
		{-59.9, "▮▯▯▯▯"},
		{-40, "▮▮▯▯▯"},
		{-24, "▮▮▮▯▯"},
		{-12, "▮▮▮▮▯"},
		{0, "▮▮▮▮▮"},
		{10, "▮▮▮▮▮"},
	}
	for _, c := range casos {
		if got := barras(c.nivel); got != c.quiero {
			t.Errorf("barras(%v) = %q, se esperaba %q", c.nivel, got, c.quiero)
		}
	}
	if got := formatoCola(0); got != "0" {
		t.Errorf("formatoCola(0) = %q", got)
	}
	if got := formatoCola(-time.Second); got != "0" {
		t.Errorf("formatoCola negativa = %q", got)
	}
	if got := formatoCola(1500 * time.Millisecond); got != "1.5 s" {
		t.Errorf("formatoCola(1,5 s) = %q", got)
	}
	if got := formatoCola(2 * time.Second); got != "2 s" {
		t.Errorf("formatoCola(2 s) = %q", got)
	}
	if got := formatoReloj(-time.Second); got != "00:00:00" {
		t.Errorf("formatoReloj negativa = %q", got)
	}
	if got := segundos(-time.Second); got != 0 {
		t.Errorf("segundos negativa = %d", got)
	}
}
