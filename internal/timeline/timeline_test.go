package timeline

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/pablocuestagarcia/sidetone/internal/engine"
)

// errDePrueba es un error de ejemplo.
var errDePrueba = errors.New("fallo de prueba")

// sinkFalso guarda las intervenciones que recibe.
type sinkFalso struct {
	mu      sync.Mutex
	uts     []Utterance
	summary Summary
	cerrado bool
}

func (s *sinkFalso) Update(u Utterance) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.uts = append(s.uts, u)
	return nil
}

func (s *sinkFalso) Close(summary Summary) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.summary = summary
	s.cerrado = true
	return nil
}

func (s *sinkFalso) recibidas() []Utterance {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Utterance(nil), s.uts...)
}

// TestParcialYFinal comprueba que el parcial y su final llevan el mismo ID y que el
// final lo sustituye.
func TestParcialYFinal(t *testing.T) {
	sink := &sinkFalso{}
	tl := New(Options{Sinks: []Sink{sink}})

	tl.Add(engine.Event{Kind: engine.Partial, ID: "yo-0001", Channel: engine.Yo, Start: 0, End: time.Second, Text: "hol"})
	tl.Add(engine.Event{Kind: engine.Final, ID: "yo-0001", Channel: engine.Yo, Start: 0, End: time.Second, Text: "hola"})
	if err := tl.Close(Summary{}); err != nil {
		t.Fatalf("Close: %v", err)
	}

	recibidas := sink.recibidas()
	if len(recibidas) != 2 {
		t.Fatalf("han llegado %d intervenciones, se esperaban 2", len(recibidas))
	}
	if recibidas[0].Final {
		t.Error("el parcial se ha marcado como definitivo")
	}
	if !recibidas[1].Final {
		t.Error("el final no se ha marcado como definitivo")
	}

	inter := tl.Intervenciones()
	if len(inter) != 1 {
		t.Fatalf("quedan %d intervenciones, se esperaba 1", len(inter))
	}
	if inter[0].Text != "hola" {
		t.Errorf("el texto final es %q, se esperaba %q", inter[0].Text, "hola")
	}
}

// TestFallo comprueba que un fallo se guarda como intervención definitiva sin texto y con
// el motivo.
func TestFallo(t *testing.T) {
	sink := &sinkFalso{}
	tl := New(Options{Sinks: []Sink{sink}})

	tl.Add(engine.Event{
		Kind:    engine.Failed,
		ID:      "ellos-0002",
		Channel: engine.Ellos,
		Start:   time.Second,
		End:     3 * time.Second,
		Err:     errDePrueba,
	})
	if err := tl.Close(Summary{}); err != nil {
		t.Fatalf("Close: %v", err)
	}

	recibidas := sink.recibidas()
	if len(recibidas) != 1 {
		t.Fatalf("han llegado %d intervenciones, se esperaba 1", len(recibidas))
	}
	u := recibidas[0]
	if !u.Final {
		t.Error("el fallo no se ha marcado como definitivo")
	}
	if u.Text != "" {
		t.Errorf("el fallo trae texto: %q", u.Text)
	}
	if u.Err != errDePrueba.Error() {
		t.Errorf("el motivo es %q, se esperaba %q", u.Err, errDePrueba.Error())
	}
}

// TestEventosSinIDSeIgnoran comprueba que un evento sin identificador no rompe nada.
func TestEventosSinIDSeIgnoran(t *testing.T) {
	sink := &sinkFalso{}
	tl := New(Options{Sinks: []Sink{sink}})
	tl.Add(engine.Event{Kind: engine.Final, Channel: engine.Yo, Text: "sin id"})
	if err := tl.Close(Summary{}); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if len(sink.recibidas()) != 0 {
		t.Errorf("han llegado %d intervenciones, se esperaban 0", len(sink.recibidas()))
	}
}

// TestCierreAvisaALasSalidas comprueba que al cerrar se avisa a las salidas con el
// resumen de la llamada.
func TestCierreAvisaALasSalidas(t *testing.T) {
	sink := &sinkFalso{}
	tl := New(Options{Sinks: []Sink{sink}})

	resumen := Summary{Titulo: "prueba", Motor: "parakeet", Idioma: "es"}
	if err := tl.Close(resumen); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if !sink.cerrado {
		t.Error("la salida no se ha cerrado")
	}
	if sink.summary.Titulo != "prueba" {
		t.Errorf("el resumen no es el esperado: %+v", sink.summary)
	}
}

// TestDiarioEscribeFinalesYFallos comprueba que el diario guarda una línea por
// intervención definitiva y ninguna por los parciales.
func TestDiarioEscribeFinalesYFallos(t *testing.T) {
	ruta := filepath.Join(t.TempDir(), "eventos.jsonl")
	j, err := NewJournal(ruta)
	if err != nil {
		t.Fatalf("NewJournal: %v", err)
	}
	tl := New(Options{Journal: j})

	tl.Add(engine.Event{Kind: engine.Partial, ID: "yo-0001", Channel: engine.Yo, Text: "par"})
	tl.Add(engine.Event{Kind: engine.Final, ID: "yo-0001", Channel: engine.Yo, Start: 500 * time.Millisecond, End: 2 * time.Second, Text: "hola"})
	tl.Add(engine.Event{Kind: engine.Failed, ID: "ellos-0003", Channel: engine.Ellos, Start: 3 * time.Second, End: 5 * time.Second, Err: errDePrueba})
	if err := tl.Close(Summary{}); err != nil {
		t.Fatalf("Close: %v", err)
	}

	datos, err := os.ReadFile(ruta)
	if err != nil {
		t.Fatalf("leer el diario: %v", err)
	}
	lineas := strings.Split(strings.TrimSpace(string(datos)), "\n")
	if len(lineas) != 2 {
		t.Fatalf("el diario tiene %d líneas, se esperaban 2:\n%s", len(lineas), datos)
	}
	if !strings.Contains(lineas[0], `"t":"final"`) || !strings.Contains(lineas[0], `"texto":"hola"`) {
		t.Errorf("la primera línea no es el final esperado: %s", lineas[0])
	}
	if !strings.Contains(lineas[0], `"inicio_ms":500`) || !strings.Contains(lineas[0], `"fin_ms":2000`) {
		t.Errorf("la primera línea no tiene las horas esperadas: %s", lineas[0])
	}
	if !strings.Contains(lineas[1], `"t":"fallo"`) || !strings.Contains(lineas[1], `"error":"`+errDePrueba.Error()+`"`) {
		t.Errorf("la segunda línea no es el fallo esperado: %s", lineas[1])
	}
}

// TestDiarioSeReconstruye comprueba que lo que se lee del diario es lo mismo que lo que
// se escribió.
func TestDiarioSeReconstruye(t *testing.T) {
	ruta := filepath.Join(t.TempDir(), "eventos.jsonl")
	j, err := NewJournal(ruta)
	if err != nil {
		t.Fatalf("NewJournal: %v", err)
	}
	tl := New(Options{Journal: j})

	tl.Add(engine.Event{Kind: engine.Final, ID: "yo-0001", Channel: engine.Yo, Start: time.Second, End: 2 * time.Second, Text: "uno"})
	tl.Add(engine.Event{Kind: engine.Final, ID: "ellos-0002", Channel: engine.Ellos, Start: 3 * time.Second, End: 4 * time.Second, Text: "dos"})
	tl.Add(engine.Event{Kind: engine.Failed, ID: "ellos-0003", Channel: engine.Ellos, Start: 5 * time.Second, End: 6 * time.Second, Err: errDePrueba})
	if err := tl.Close(Summary{}); err != nil {
		t.Fatalf("Close: %v", err)
	}

	leridas, err := ReadJournal(ruta)
	if err != nil {
		t.Fatalf("ReadJournal: %v", err)
	}
	if len(leridas) != 3 {
		t.Fatalf("se han leído %d intervenciones, se esperaban 3", len(leridas))
	}
	if leridas[0].ID != "yo-0001" || leridas[0].Text != "uno" || leridas[0].Channel != engine.Yo {
		t.Errorf("la primera intervención no es la esperada: %+v", leridas[0])
	}
	if leridas[0].Start != time.Second || leridas[0].End != 2*time.Second {
		t.Errorf("las horas no son las esperadas: %+v", leridas[0])
	}
	if leridas[2].Err != errDePrueba.Error() {
		t.Errorf("el motivo del fallo no es el esperado: %q", leridas[2].Err)
	}
}

// TestDiarioIlegible comprueba que un diario con una línea rota da un error claro.
func TestDiarioIlegible(t *testing.T) {
	ruta := filepath.Join(t.TempDir(), "eventos.jsonl")
	if err := os.WriteFile(ruta, []byte("esto no es json\n"), 0o600); err != nil {
		t.Fatalf("escribir: %v", err)
	}
	if _, err := ReadJournal(ruta); err == nil {
		t.Fatal("ReadJournal no ha fallado con una línea ilegible")
	}
}

// TestDiarioVacio comprueba que un diario que no existe no es un error.
func TestDiarioVacio(t *testing.T) {
	leridas, err := ReadJournal(filepath.Join(t.TempDir(), "no-existe.jsonl"))
	if err != nil {
		t.Fatalf("ReadJournal: %v", err)
	}
	if len(leridas) != 0 {
		t.Errorf("se han leído %d intervenciones, se esperaban 0", len(leridas))
	}
}
