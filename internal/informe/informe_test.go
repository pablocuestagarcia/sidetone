package informe_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/pablocuestagarcia/sidetone/internal/audio"
	"github.com/pablocuestagarcia/sidetone/internal/informe"
)

// llamadaDePrueba crea una carpeta de llamada con los dos WAV, la ficha y el diario.
func llamadaDePrueba(t *testing.T, dur time.Duration) string {
	t.Helper()
	dir := t.TempDir()
	pcm := audio.Tone(audio.DurationToSamples(dur), 440, 0.2)
	for _, ch := range []string{"yo", "ellos"} {
		if err := audio.WriteWAV(filepath.Join(dir, ch+".wav"), pcm); err != nil {
			t.Fatalf("escribir %s.wav: %v", ch, err)
		}
	}
	inicio := time.Now().Add(-dur)
	meta := map[string]any{
		"inicio":  inicio,
		"fin":     inicio.Add(dur),
		"titulo":  "llamada de prueba",
		"motor":   "parakeet",
		"idioma":  "es",
		"canales": map[string]any{},
	}
	datos, err := json.Marshal(meta)
	if err != nil {
		t.Fatalf("preparar la ficha: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "llamada.json"), datos, 0o600); err != nil {
		t.Fatalf("escribir la ficha: %v", err)
	}
	return dir
}

// diarioDePrueba escribe el diario de eventos.
func diarioDePrueba(t *testing.T, dir string, lineas ...string) {
	t.Helper()
	contenido := ""
	for _, l := range lineas {
		contenido += l + "\n"
	}
	if err := os.WriteFile(filepath.Join(dir, "eventos.jsonl"), []byte(contenido), 0o600); err != nil {
		t.Fatalf("escribir el diario: %v", err)
	}
}

// resumenDePrueba escribe un resumen sano.
func resumenDePrueba(t *testing.T, dir string, dur time.Duration) informe.Resumen {
	t.Helper()
	r := informe.Resumen{
		DuracionS:      dur.Seconds(),
		Intervenciones: 2,
		ColaMaxS:       0.5,
		Niveles: map[string]informe.Nivel{
			"yo":    {Min: -40, Medio: -22, Max: -6},
			"ellos": {Min: -38, Medio: -20, Max: -8},
		},
		MemoriaInicialMB: 10,
		MemoriaFinalMB:   11,
		MemoriaMaxMB:     12,
		GoroutinesMax:    20,
		Motor:            "parakeet",
		Estado:           informe.EstadoOK,
	}
	if err := informe.EscribirResumen(dir, r); err != nil {
		t.Fatalf("escribir el resumen: %v", err)
	}
	return r
}

// buscar devuelve la comprobación con ese nombre.
func buscar(t *testing.T, inf informe.Informe, nombre string) informe.Comprobacion {
	t.Helper()
	for _, c := range inf.Comprobaciones {
		if c.Nombre == nombre {
			return c
		}
	}
	t.Fatalf("no hay la comprobación %q en %+v", nombre, inf.Comprobaciones)
	return informe.Comprobacion{}
}

// TestLlamadaSana sale bien.
func TestLlamadaSana(t *testing.T) {
	dir := llamadaDePrueba(t, 10*time.Second)
	diarioDePrueba(t, dir,
		`{"t":"final","id":"yo-0001","canal":"yo","inicio_ms":0,"fin_ms":2000,"texto":"hola"}`,
		`{"t":"final","id":"ellos-0001","canal":"ellos","inicio_ms":3000,"fin_ms":5000,"texto":"buenas"}`)
	resumenDePrueba(t, dir, 10*time.Second)

	inf, err := informe.Analizar(dir)
	if err != nil {
		t.Fatalf("analizar: %v", err)
	}
	if inf.Estado != informe.EstadoOK {
		t.Errorf("el veredicto es %q, se esperaba %q: %+v", inf.Estado, informe.EstadoOK, inf.Comprobaciones)
	}
	if inf.Titulo != "llamada de prueba" {
		t.Errorf("el título es %q", inf.Titulo)
	}
	if inf.DuracionS != 10 {
		t.Errorf("la duración es %.1f s, se esperaban 10", inf.DuracionS)
	}
	if len(inf.Notas) == 0 {
		t.Error("faltan las notas sobre lo que no se puede comprobar")
	}
}

// TestTramoSinTranscribir es un fallo.
func TestTramoSinTranscribir(t *testing.T) {
	dir := llamadaDePrueba(t, 10*time.Second)
	diarioDePrueba(t, dir,
		`{"t":"final","id":"yo-0001","canal":"yo","inicio_ms":0,"fin_ms":2000,"texto":"hola"}`,
		`{"t":"fallo","id":"ellos-0002","canal":"ellos","inicio_ms":3000,"fin_ms":5000,"error":"parakeet: 503"}`)
	r := resumenDePrueba(t, dir, 10*time.Second)
	r.Fallos = 1
	r.FallosS = 2
	if err := informe.EscribirResumen(dir, r); err != nil {
		t.Fatalf("escribir el resumen: %v", err)
	}

	inf, err := informe.Analizar(dir)
	if err != nil {
		t.Fatalf("analizar: %v", err)
	}
	if inf.Estado != informe.EstadoFallo {
		t.Errorf("el veredicto es %q, se esperaba %q", inf.Estado, informe.EstadoFallo)
	}
	c := buscar(t, inf, "No hay tramos sin transcribir")
	if c.Estado != informe.EstadoFallo {
		t.Errorf("la comprobación de tramos está en %q", c.Estado)
	}
}

// TestCanalMudo es un fallo: un canal no puede estar callado.
func TestCanalMudo(t *testing.T) {
	dir := llamadaDePrueba(t, 10*time.Second)
	diarioDePrueba(t, dir)
	r := resumenDePrueba(t, dir, 10*time.Second)
	r.Niveles["ellos"] = informe.Nivel{Min: -120, Medio: -120, Max: -120, BloquesMudos: 500}
	if err := informe.EscribirResumen(dir, r); err != nil {
		t.Fatalf("escribir el resumen: %v", err)
	}

	inf, err := informe.Analizar(dir)
	if err != nil {
		t.Fatalf("analizar: %v", err)
	}
	c := buscar(t, inf, "Los dos canales tienen voz")
	if c.Estado != informe.EstadoFallo {
		t.Errorf("la comprobación de canales está en %q: %s", c.Estado, c.Detalle)
	}
}

// TestCruceEntreCanales es un fallo.
func TestCruceEntreCanales(t *testing.T) {
	dir := llamadaDePrueba(t, 10*time.Second)
	diarioDePrueba(t, dir,
		`{"t":"final","id":"yo-0001","canal":"yo","inicio_ms":0,"fin_ms":4000,"texto":"hola"}`,
		`{"t":"final","id":"ellos-0001","canal":"ellos","inicio_ms":2000,"fin_ms":6000,"texto":"buenas"}`)
	resumenDePrueba(t, dir, 10*time.Second)

	inf, err := informe.Analizar(dir)
	if err != nil {
		t.Fatalf("analizar: %v", err)
	}
	c := buscar(t, inf, "No hay cruces entre los dos canales")
	if c.Estado != informe.EstadoFallo {
		t.Errorf("la comprobación de cruces está en %q: %s", c.Estado, c.Detalle)
	}
}

// TestDerivaDemasiada es un fallo.
func TestDerivaDemasiada(t *testing.T) {
	dir := llamadaDePrueba(t, 10*time.Second)
	diarioDePrueba(t, dir)
	r := resumenDePrueba(t, dir, 10*time.Second)
	r.DerivaInsertadoMS = 2500
	if err := informe.EscribirResumen(dir, r); err != nil {
		t.Fatalf("escribir el resumen: %v", err)
	}

	inf, err := informe.Analizar(dir)
	if err != nil {
		t.Fatalf("analizar: %v", err)
	}
	c := buscar(t, inf, "El relleno por deriva es pequeño")
	if c.Estado != informe.EstadoFallo {
		t.Errorf("la comprobación de deriva está en %q: %s", c.Estado, c.Detalle)
	}
}

// TestMotorAtrasado es un fallo: se ha descartado audio para el motor.
func TestMotorAtrasado(t *testing.T) {
	dir := llamadaDePrueba(t, 10*time.Second)
	diarioDePrueba(t, dir)
	r := resumenDePrueba(t, dir, 10*time.Second)
	r.ColaDescartadaS = 4
	r.ColaMaxS = 40
	if err := informe.EscribirResumen(dir, r); err != nil {
		t.Fatalf("escribir el resumen: %v", err)
	}

	inf, err := informe.Analizar(dir)
	if err != nil {
		t.Fatalf("analizar: %v", err)
	}
	c := buscar(t, inf, "El motor no se ha atrasado")
	if c.Estado != informe.EstadoFallo {
		t.Errorf("la comprobación del motor está en %q: %s", c.Estado, c.Detalle)
	}
}

// TestMemoriaQueCrece es un fallo.
func TestMemoriaQueCrece(t *testing.T) {
	dir := llamadaDePrueba(t, 10*time.Second)
	diarioDePrueba(t, dir)
	r := resumenDePrueba(t, dir, 10*time.Second)
	r.MemoriaFinalMB = 60
	if err := informe.EscribirResumen(dir, r); err != nil {
		t.Fatalf("escribir el resumen: %v", err)
	}

	inf, err := informe.Analizar(dir)
	if err != nil {
		t.Fatalf("analizar: %v", err)
	}
	c := buscar(t, inf, "La memoria no crece")
	if c.Estado != informe.EstadoFallo {
		t.Errorf("la comprobación de memoria está en %q: %s", c.Estado, c.Detalle)
	}
}

// TestLlamadaSinResumen: lo que no se puede comprobar, se dice.
func TestLlamadaSinResumen(t *testing.T) {
	dir := llamadaDePrueba(t, 10*time.Second)
	diarioDePrueba(t, dir,
		`{"t":"final","id":"yo-0001","canal":"yo","inicio_ms":0,"fin_ms":2000,"texto":"hola"}`)

	inf, err := informe.Analizar(dir)
	if err != nil {
		t.Fatalf("analizar: %v", err)
	}
	for _, nombre := range []string{
		"El relleno por deriva es pequeño",
		"Los dos canales tienen voz",
		"El motor no se ha atrasado",
		"La memoria no crece",
	} {
		c := buscar(t, inf, nombre)
		if c.Estado != informe.EstadoNoComprobable {
			t.Errorf("la comprobación %q está en %q, se esperaba %q", nombre, c.Estado, informe.EstadoNoComprobable)
		}
	}
	// Lo que sí se puede comprobar, se comprueba: los tramos fallidos del diario.
	c := buscar(t, inf, "No hay tramos sin transcribir")
	if c.Estado != informe.EstadoOK {
		t.Errorf("la comprobación de tramos está en %q", c.Estado)
	}
}

// TestWAVQueNoDuranLoEsperado es un fallo.
func TestWAVQueNoDuranLoEsperado(t *testing.T) {
	dir := llamadaDePrueba(t, 10*time.Second)
	diarioDePrueba(t, dir)
	// La ficha dice que la llamada duró 30 s, pero los WAV solo duran 10.
	inicio := time.Now().Add(-30 * time.Second)
	meta := map[string]any{
		"inicio": inicio, "fin": inicio.Add(30 * time.Second),
		"motor": "parakeet", "idioma": "es", "canales": map[string]any{},
	}
	datos, err := json.Marshal(meta)
	if err != nil {
		t.Fatalf("preparar la ficha: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "llamada.json"), datos, 0o600); err != nil {
		t.Fatalf("escribir la ficha: %v", err)
	}
	r := resumenDePrueba(t, dir, 30*time.Second)
	r.DuracionS = 30
	if err := informe.EscribirResumen(dir, r); err != nil {
		t.Fatalf("escribir el resumen: %v", err)
	}

	inf, err := informe.Analizar(dir)
	if err != nil {
		t.Fatalf("analizar: %v", err)
	}
	c := buscar(t, inf, "Los dos WAV están y duran lo esperado")
	if c.Estado != informe.EstadoFallo {
		t.Errorf("la comprobación de los WAV está en %q: %s", c.Estado, c.Detalle)
	}
}

// TestEscribirInforme deja informe.md e informe.json.
func TestEscribirInforme(t *testing.T) {
	dir := llamadaDePrueba(t, 10*time.Second)
	diarioDePrueba(t, dir,
		`{"t":"final","id":"yo-0001","canal":"yo","inicio_ms":0,"fin_ms":2000,"texto":"hola"}`)
	resumenDePrueba(t, dir, 10*time.Second)

	inf, err := informe.Analizar(dir)
	if err != nil {
		t.Fatalf("analizar: %v", err)
	}
	if err := informe.Escribir(dir, inf); err != nil {
		t.Fatalf("escribir el informe: %v", err)
	}
	md, err := os.ReadFile(filepath.Join(dir, "informe.md"))
	if err != nil {
		t.Fatalf("leer el Markdown: %v", err)
	}
	if !strings.Contains(string(md), "# Informe de la llamada") {
		t.Errorf("el Markdown no parece un informe:\n%s", md)
	}
	js, err := os.ReadFile(filepath.Join(dir, "informe.json"))
	if err != nil {
		t.Fatalf("leer el JSON: %v", err)
	}
	var leido informe.Informe
	if err := json.Unmarshal(js, &leido); err != nil {
		t.Fatalf("el JSON del informe no se puede leer: %v", err)
	}
	if len(leido.Comprobaciones) != len(inf.Comprobaciones) {
		t.Errorf("el JSON tiene %d comprobaciones y el informe %d",
			len(leido.Comprobaciones), len(inf.Comprobaciones))
	}
	// El texto transcrito no puede aparecer en el informe.
	if strings.Contains(string(md), "hola") || strings.Contains(string(js), "hola") {
		t.Error("el informe contiene el texto transcrito")
	}
}

// TestCarpetaQueNoExiste es un error.
func TestCarpetaQueNoExiste(t *testing.T) {
	if _, err := informe.Analizar(filepath.Join(t.TempDir(), "no-existe")); err == nil {
		t.Fatal("se esperaba un error")
	}
}

// TestResumenIdaYVuelta: el resumen se escribe y se lee igual.
func TestResumenIdaYVuelta(t *testing.T) {
	dir := t.TempDir()
	r := informe.Resumen{
		DuracionS:         12.5,
		Intervenciones:    3,
		Fallos:            1,
		FallosS:           2.5,
		ColaMaxS:          1.5,
		ColaDescartadaS:   0,
		DerivaInsertadoMS: 120,
		DerivaSobranteMS:  30,
		Niveles:           map[string]informe.Nivel{"yo": {Min: -50, Medio: -30, Max: -5, BloquesMudos: 2}},
		Motor:             "parakeet",
		Estado:            informe.EstadoFallo,
	}
	if err := informe.EscribirResumen(dir, r); err != nil {
		t.Fatalf("escribir el resumen: %v", err)
	}
	leido, err := informe.LeerResumen(dir)
	if err != nil {
		t.Fatalf("leer el resumen: %v", err)
	}
	if leido.DuracionS != r.DuracionS || leido.Fallos != r.Fallos || leido.DerivaInsertadoMS != r.DerivaInsertadoMS {
		t.Errorf("el resumen no ha ida y vuelta: %+v", leido)
	}
	if leido.Niveles["yo"].Medio != -30 {
		t.Errorf("los niveles no han ida y vuelta: %+v", leido.Niveles)
	}
}

// TestAcumuladorDeNiveles: mínimo, medio y máximo, y los bloques mudos.
func TestAcumuladorDeNiveles(t *testing.T) {
	ac := informe.NuevoAcumulador()
	ac.Poner("yo", -20)
	ac.Poner("yo", -40)
	ac.Poner("yo", -10)
	ac.Poner("yo", -120)
	res := ac.Resumen()["yo"]
	if res.Min != -120 || res.Max != -10 {
		t.Errorf("mínimo y máximo: %+v", res)
	}
	if res.Medio != (-20.0-40.0-10.0-120.0)/4 {
		t.Errorf("la media es %.2f: %+v", res.Medio, res)
	}
	if res.BloquesMudos != 1 {
		t.Errorf("hay %d bloques mudos, se esperaba 1", res.BloquesMudos)
	}
	if ac.Ultimo("yo") != -120 {
		t.Errorf("el último nivel es %.1f", ac.Ultimo("yo"))
	}
}

// TestTextoDelInforme: el texto plano dice el veredicto y cuenta los fallos y avisos.
func TestTextoDelInforme(t *testing.T) {
	dir := llamadaDePrueba(t, 10*time.Second)
	diarioDePrueba(t, dir,
		`{"t":"final","id":"yo-0001","canal":"yo","inicio_ms":0,"fin_ms":2000,"texto":"hola"}`,
		`{"t":"fallo","id":"ellos-0002","canal":"ellos","inicio_ms":3000,"fin_ms":5000,"error":"parakeet: 503"}`)
	r := resumenDePrueba(t, dir, 10*time.Second)
	r.Fallos = 1
	if err := informe.EscribirResumen(dir, r); err != nil {
		t.Fatalf("escribir el resumen: %v", err)
	}

	inf, err := informe.Analizar(dir)
	if err != nil {
		t.Fatalf("analizar: %v", err)
	}
	texto := inf.Texto()
	if !strings.Contains(texto, "Veredicto: fallo") {
		t.Errorf("el texto no dice el veredicto:\n%s", texto)
	}
	if !strings.Contains(texto, "FALLA") {
		t.Errorf("el texto no dice qué falla:\n%s", texto)
	}
	if !strings.Contains(texto, "nota:") {
		t.Errorf("el texto no trae las notas:\n%s", texto)
	}
	if inf.Fallos() == 0 {
		t.Error("no se cuentan los fallos")
	}
	if inf.Avisos() != 0 {
		t.Errorf("hay %d avisos, se esperaban 0", inf.Avisos())
	}
	// El texto transcrito no puede aparecer.
	if strings.Contains(texto, "hola") {
		t.Error("el informe contiene el texto transcrito")
	}
}
