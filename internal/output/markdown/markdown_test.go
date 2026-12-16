package markdown

import (
	"bytes"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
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
		t.Errorf("Markdown distinto de %s\n--- obtenido ---\n%s\n--- esperado ---\n%s", ruta, got, quiero)
	}
}

func TestRenderGolden(t *testing.T) {
	base := inicio()
	fin := base.Add(42*time.Minute + 10*time.Second)

	t.Run("normal", func(t *testing.T) {
		s := timeline.Summary{
			Inicio:    base,
			Fin:       fin,
			Titulo:    "Revisión semanal",
			Motor:     "parakeet",
			Idioma:    "es",
			Hablantes: 3,
		}
		us := []timeline.Utterance{
			// Desordenadas a propósito: Render debe ordenarlas por hora de inicio.
			{ID: "yo-2", Channel: engine.Yo, Speaker: -1, Start: 13 * time.Second, End: 15 * time.Second, Text: "Pues vamos con el primer punto", Final: true},
			{ID: "ellos-2", Channel: engine.Ellos, Speaker: 2, Start: 10 * time.Second, End: 12 * time.Second, Text: "Yo también estoy.", Final: true},
			{ID: "yo-1", Channel: engine.Yo, Speaker: -1, Start: 2 * time.Second, End: 4*time.Second + 500*time.Millisecond, Text: "Hola, ¿se me oye bien?", Final: true},
			{ID: "yo-3", Channel: engine.Yo, Speaker: -1, Start: 16 * time.Second, End: 17*time.Second + 500*time.Millisecond, Text: "Y el segundo.", Final: true},
			{ID: "ellos-1", Channel: engine.Ellos, Speaker: 1, Start: 5 * time.Second, End: 8 * time.Second, Text: "Sí, perfectamente. Cuando quieras empezamos.", Final: true},
			{ID: "ellos-3", Channel: engine.Ellos, Speaker: 1, Start: 20 * time.Second, Text: "parcial que no debe salir", Final: false},
		}
		compararGolden(t, "normal.md", Render(us, s))
	})

	t.Run("fallo", func(t *testing.T) {
		s := timeline.Summary{
			Inicio: base,
			Fin:    base.Add(40 * time.Second),
			Titulo: "Corte de red",
			Motor:  "parakeet",
			Idioma: "es",
		}
		us := []timeline.Utterance{
			{ID: "yo-1", Channel: engine.Yo, Speaker: -1, Start: time.Second, End: 3 * time.Second, Text: "Antes del corte.", Final: true},
			{ID: "ellos-1", Channel: engine.Ellos, Speaker: -1, Start: 10 * time.Second, End: 22*time.Second + 400*time.Millisecond, Err: "parakeet: 503", Final: true},
			{ID: "yo-2", Channel: engine.Yo, Speaker: -1, Start: 30 * time.Second, End: 32 * time.Second, Text: "¿Seguimos?", Final: true},
		}
		compararGolden(t, "fallo.md", Render(us, s))
	})

	t.Run("diarizacion", func(t *testing.T) {
		s := timeline.Summary{
			Inicio:    base,
			Fin:       base.Add(2 * time.Minute),
			Titulo:    "Revisión con tres personas",
			Motor:     "voxtral",
			Idioma:    "es",
			Hablantes: 3,
		}
		us := []timeline.Utterance{
			{ID: "e1", Channel: engine.Ellos, Speaker: 1, Start: 2 * time.Second, End: 4 * time.Second, Text: "Empiezo yo.", Final: true},
			{ID: "e2", Channel: engine.Ellos, Speaker: 2, Start: 5 * time.Second, End: 7 * time.Second, Text: "Y yo después.", Final: true},
			{ID: "e3", Channel: engine.Ellos, Speaker: 3, Start: 8 * time.Second, End: 10 * time.Second, Text: "Yo soy la tercera.", Final: true},
			{ID: "y1", Channel: engine.Yo, Speaker: -1, Start: 11 * time.Second, End: 13 * time.Second, Text: "De acuerdo.", Final: true},
			{ID: "e4", Channel: engine.Ellos, Speaker: 1, Start: 14 * time.Second, End: 15 * time.Second, Text: "Una cosa más", Final: true},
			{ID: "e5", Channel: engine.Ellos, Speaker: 1, Start: 16 * time.Second, End: 17 * time.Second, Text: "y terminamos.", Final: true},
		}
		compararGolden(t, "diarizacion.md", Render(us, s))
	})

	t.Run("vacia", func(t *testing.T) {
		s := timeline.Summary{
			Inicio: base,
			Fin:    base.Add(5 * time.Minute),
			Motor:  "parakeet",
			Idioma: "es",
		}
		compararGolden(t, "vacia.md", Render(nil, s))
	})
}

func TestRenderEnCurso(t *testing.T) {
	s := timeline.Summary{
		Inicio:    inicio(),
		Titulo:    "En curso",
		Motor:     "parakeet",
		Idioma:    "es",
		Hablantes: 4, // no debe salir mientras la llamada sigue en curso
	}
	got := string(Render([]timeline.Utterance{
		{ID: "a", Channel: engine.Ellos, Speaker: -1, Start: 2 * time.Second, End: 4 * time.Second, Text: "Hola.", Final: true},
	}, s))
	for _, prohibido := range []string{"\nfin:", "\nduracion:", "\nhablantes:"} {
		if strings.Contains(got, prohibido) {
			t.Errorf("la cabecera en curso no debe contener %q:\n%s", prohibido, got)
		}
	}
	for _, necesario := range []string{"type: llamada", "inicio: 2026-12-15T10:32:05+01:00", "titulo: En curso", "motor: parakeet", "idioma: es", "# Llamada 2026-12-15 10:32 — En curso", "**[10:32:07] Ellos:** Hola."} {
		if !strings.Contains(got, necesario) {
			t.Errorf("falta %q en:\n%s", necesario, got)
		}
	}
}

func TestTituloYAML(t *testing.T) {
	casos := []struct {
		titulo string
		quiero string
	}{
		{"Revisión semanal", "Revisión semanal"},
		{"Reunión: equipo", `"Reunión: equipo"`},
		{`Con "comillas"`, `"Con \"comillas\""`},
		{"Dos\nlíneas", `"Dos\nlíneas"`},
		{"123", `"123"`},
		{"true", `"true"`},
		{"  espacios  ", `"  espacios  "`},
		{"", `""`},
	}
	for _, c := range casos {
		if got := yamlScalar(c.titulo); got != c.quiero {
			t.Errorf("yamlScalar(%q) = %s, se esperaba %s", c.titulo, got, c.quiero)
		}
	}

	s := timeline.Summary{Inicio: inicio(), Titulo: "", Motor: "parakeet", Idioma: "es"}
	got := string(Render(nil, s))
	if !strings.Contains(got, "# Llamada 2026-12-15 10:32\n") {
		t.Errorf("sin título, el encabezado debe ser solo la fecha:\n%s", got)
	}
	if !strings.Contains(got, "titulo: \"\"\n") {
		t.Errorf("un título vacío debe ser un escalar válido:\n%s", got)
	}
}

func TestRenderNoModificaEntrada(t *testing.T) {
	us := []timeline.Utterance{
		{ID: "b", Channel: engine.Yo, Start: 4 * time.Second, End: 5 * time.Second, Text: "dos", Final: true},
		{ID: "a", Channel: engine.Yo, Start: time.Second, End: 2 * time.Second, Text: "uno", Final: true},
	}
	copia := append([]timeline.Utterance(nil), us...)
	_ = Render(us, timeline.Summary{Inicio: inicio()})
	for i := range us {
		if us[i] != copia[i] {
			t.Fatalf("Render ha modificado la entrada en %d", i)
		}
	}
}

func TestSink(t *testing.T) {
	base := inicio()
	path := filepath.Join(t.TempDir(), "transcripcion.md")
	s := timeline.Summary{
		Inicio: base,
		Fin:    base.Add(time.Hour), // debe ignorarse al crear: la llamada está en curso
		Titulo: "Revisión semanal",
		Motor:  "parakeet",
		Idioma: "es",
	}
	sink, err := NewSink(path, s)
	if err != nil {
		t.Fatalf("NewSink: %v", err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("Stat: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Errorf("permisos del Markdown = %o, se esperaban 0600", perm)
	}
	inicial, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	esperadoInicial := Render(nil, timeline.Summary{Inicio: base, Titulo: s.Titulo, Motor: s.Motor, Idioma: s.Idioma})
	if !bytes.Equal(inicial, esperadoInicial) {
		t.Errorf("el fichero inicial no es la cabecera en curso:\n%s", inicial)
	}

	// Un parcial no toca el fichero.
	parcial := timeline.Utterance{ID: "y1", Channel: engine.Yo, Speaker: -1, Start: 2 * time.Second, End: 4 * time.Second, Text: "Hola", Final: false}
	if err := sink.Update(parcial); err != nil {
		t.Fatalf("Update parcial: %v", err)
	}
	trasParcial, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	if !bytes.Equal(trasParcial, inicial) {
		t.Error("un parcial no debe reescribir el Markdown")
	}

	// Un final escribe el párrafo; una actualización del mismo ID sustituye el texto.
	final := parcial
	final.Final = true
	if err := sink.Update(final); err != nil {
		t.Fatalf("Update final: %v", err)
	}
	final.Text = "Hola, corregido"
	final.Err = ""
	if err := sink.Update(final); err != nil {
		t.Fatalf("Update corregido: %v", err)
	}
	trasFinal, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	if !strings.Contains(string(trasFinal), "**[10:32:07] Yo:** Hola, corregido") {
		t.Errorf("falta el párrafo corregido:\n%s", trasFinal)
	}
	if strings.Contains(string(trasFinal), "Hola\n") {
		t.Errorf("el texto viejo no debe quedar:\n%s", trasFinal)
	}
	if strings.Contains(string(trasFinal), "\nfin:") || strings.Contains(string(trasFinal), "\nhablantes:") {
		t.Error("la cabecera sigue en curso hasta Close")
	}

	// Close fija fin y hablantes.
	if err := sink.Close(timeline.Summary{Fin: base.Add(10 * time.Minute), Hablantes: 2}); err != nil {
		t.Fatalf("Close: %v", err)
	}
	cerrado, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	for _, necesario := range []string{"fin: 2026-12-15T10:42:05+01:00", "duracion: \"00:10:00\"", "hablantes: 2"} {
		if !strings.Contains(string(cerrado), necesario) {
			t.Errorf("falta %q tras Close:\n%s", necesario, cerrado)
		}
	}
}

func TestNewSinkError(t *testing.T) {
	path := filepath.Join(t.TempDir(), "no-existe", "transcripcion.md")
	if _, err := NewSink(path, timeline.Summary{Inicio: inicio()}); err == nil {
		t.Error("NewSink debe fallar si el directorio no existe")
	}
	if err := Write(path, nil, timeline.Summary{Inicio: inicio()}); err == nil {
		t.Error("Write debe fallar si el directorio no existe")
	}
}

func TestWriteAtomicoConcurrente(t *testing.T) {
	base := inicio()
	path := filepath.Join(t.TempDir(), "transcripcion.md")
	const n = 120

	validos := make(map[string]bool, n+1)
	baseSummary := timeline.Summary{Inicio: base, Titulo: "Concurrente", Motor: "parakeet", Idioma: "es"}
	validos[string(Render(nil, baseSummary))] = true
	for i := 1; i <= n; i++ {
		u := timeline.Utterance{
			ID:      "y1",
			Channel: engine.Yo,
			Speaker: -1,
			Start:   2 * time.Second,
			End:     4 * time.Second,
			Text:    fmt.Sprintf("texto %d", i),
			Final:   true,
		}
		validos[string(Render([]timeline.Utterance{u}, baseSummary))] = true
	}

	sink, err := NewSink(path, baseSummary)
	if err != nil {
		t.Fatalf("NewSink: %v", err)
	}

	fin := make(chan struct{})
	var leidos atomic.Int64
	var wg sync.WaitGroup
	wg.Add(1)
	errReader := make(chan string, 1)
	go func() {
		defer wg.Done()
		for {
			select {
			case <-fin:
				return
			default:
			}
			data, err := os.ReadFile(path)
			if err != nil {
				select {
				case errReader <- fmt.Sprintf("ReadFile: %v", err):
				default:
				}
				return
			}
			if !validos[string(data)] {
				select {
				case errReader <- fmt.Sprintf("lectura a medias o inesperada:\n%s", data):
				default:
				}
				return
			}
			leidos.Add(1)
		}
	}()

	for i := 1; i <= n; i++ {
		u := timeline.Utterance{
			ID:      "y1",
			Channel: engine.Yo,
			Speaker: -1,
			Start:   2 * time.Second,
			End:     4 * time.Second,
			Text:    fmt.Sprintf("texto %d", i),
			Final:   true,
		}
		if err := sink.Update(u); err != nil {
			close(fin)
			wg.Wait()
			t.Fatalf("Update %d: %v", i, err)
		}
	}
	close(fin)
	wg.Wait()
	select {
	case msg := <-errReader:
		t.Fatal(msg)
	default:
	}
	if leidos.Load() == 0 {
		t.Error("el lector concurrente no ha llegado a leer el fichero")
	}
	entradas, err := os.ReadDir(filepath.Dir(path))
	if err != nil {
		t.Fatalf("ReadDir: %v", err)
	}
	if len(entradas) != 1 || entradas[0].Name() != "transcripcion.md" {
		t.Errorf("quedan temporales tras las escrituras: %v", entradas)
	}
}

func TestSegundosYDuracion(t *testing.T) {
	if got := segundos(-time.Second); got != 0 {
		t.Errorf("segundos negativa = %d, se esperaba 0", got)
	}
	if got := segundos(12*time.Second + 500*time.Millisecond); got != 13 {
		t.Errorf("segundos redondea 12,5 s a %d, se esperaba 13", got)
	}
	if got := formatoDuracion(-time.Second); got != "00:00:00" {
		t.Errorf("formatoDuracion negativa = %q", got)
	}
	if got := formatoDuracion(100*time.Hour + 2*time.Minute + 3*time.Second); got != "100:02:03" {
		t.Errorf("formatoDuracion larga = %q", got)
	}
}
