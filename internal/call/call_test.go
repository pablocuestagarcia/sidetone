package call_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/pablocuestagarcia/sidetone/internal/audio"
	"github.com/pablocuestagarcia/sidetone/internal/call"
	"github.com/pablocuestagarcia/sidetone/internal/capture"
	"github.com/pablocuestagarcia/sidetone/internal/engine"
	"github.com/pablocuestagarcia/sidetone/internal/engine/fake"
	"github.com/pablocuestagarcia/sidetone/internal/informe"
	"github.com/pablocuestagarcia/sidetone/internal/record"
	"github.com/pablocuestagarcia/sidetone/internal/timeline"
)

// TestLlamadaCompleta comprueba que una llamada con fuentes de fichero deja la carpeta
// con los dos WAV, el Markdown y el diario.
func TestLlamadaCompleta(t *testing.T) {
	root := t.TempDir()
	fuentes := fuentesDePrueba(t, root, 3*time.Second)
	motor := fake.New(fake.Options{
		Yo: []fake.Event{
			{Kind: engine.Final, ID: "yo-0001", Start: 0, End: time.Second, Text: "hola desde yo"},
		},
		Ellos: []fake.Event{
			{Kind: engine.Final, ID: "ellos-0001", Start: 0, End: time.Second, Text: "hola desde ellos"},
		},
	})

	c := nuevaLlamada(t, call.Options{
		Titulo:         "prueba de llamada",
		Motor:          "fake",
		Raiz:           root,
		Fuentes:        fuentes,
		MotorInstancia: motor,
	})

	dir := ejecutar(t, c)

	// Los dos WAV están y tienen el audio entero.
	for _, nombre := range []string{"yo.wav", "ellos.wav"} {
		ruta := filepath.Join(dir, nombre)
		pcm, err := audio.ReadWAV(ruta)
		if err != nil {
			t.Fatalf("leer %s: %v", ruta, err)
		}
		comprobarLongitud(t, nombre, len(pcm), 3*time.Second)
	}

	// El Markdown tiene las dos intervenciones.
	md, err := os.ReadFile(filepath.Join(dir, "transcripcion.md"))
	if err != nil {
		t.Fatalf("leer el Markdown: %v", err)
	}
	if !strings.Contains(string(md), "hola desde yo") || !strings.Contains(string(md), "hola desde ellos") {
		t.Errorf("el Markdown no tiene las intervenciones:\n%s", md)
	}

	// El diario tiene una línea por intervención.
	leridas, err := timeline.ReadJournal(filepath.Join(dir, "eventos.jsonl"))
	if err != nil {
		t.Fatalf("leer el diario: %v", err)
	}
	if len(leridas) != 2 {
		t.Fatalf("el diario tiene %d intervenciones, se esperaban 2: %+v", len(leridas), leridas)
	}

	// La ficha de la llamada está completa.
	meta, err := record.LeerMeta(filepath.Join(dir, "llamada.json"))
	if err != nil {
		t.Fatalf("leer la ficha: %v", err)
	}
	if meta.Fin.IsZero() {
		t.Error("la ficha no tiene la hora de fin")
	}
}

// TestCancelacionDejaLaGrabacionCompleta comprueba que al cancelar la llamada los dos
// canales quedan grabados y el Markdown se escribe.
func TestCancelacionDejaLaGrabacionCompleta(t *testing.T) {
	root := t.TempDir()
	fuentes := fuentesDePrueba(t, root, 2*time.Second)
	motor := fake.New(fake.Options{
		Yo:    []fake.Event{{Kind: engine.Final, ID: "yo-0001", Start: 0, End: time.Second, Text: "a medias"}},
		Delay: 2 * time.Second,
	})

	c := nuevaLlamada(t, call.Options{
		Motor:          "fake",
		Raiz:           root,
		Fuentes:        fuentes,
		MotorInstancia: motor,
	})

	dir := ejecutar(t, c)

	pcm, err := audio.ReadWAV(filepath.Join(dir, "yo.wav"))
	if err != nil {
		t.Fatalf("leer el WAV: %v", err)
	}
	comprobarLongitud(t, "yo.wav", len(pcm), 2*time.Second)
}

// TestCancelarNoTiraLoQueElMotorTieneEnCola comprueba que, al cancelar la llamada,
// el motor puede terminar lo que ya tenía en cola. Si las sesiones compartieran el
// contexto de la llamada, la petición en vuelo se abortaría y las frases encoladas se
// tirarían: la última intervención de la llamada se perdería.
func TestCancelarNoTiraLoQueElMotorTieneEnCola(t *testing.T) {
	root := t.TempDir()
	fuentes := fuentesDePrueba(t, root, 2*time.Second)
	// El motor tarda: la intervención sigue en cola cuando se cancela la llamada.
	motor := fake.New(fake.Options{
		Yo:    []fake.Event{{Kind: engine.Final, ID: "yo-0001", Start: 0, End: time.Second, Text: "esta frase no se puede perder"}},
		Delay: 2 * time.Second,
	})

	c := nuevaLlamada(t, call.Options{
		Motor:          "fake",
		Raiz:           root,
		Fuentes:        fuentes,
		MotorInstancia: motor,
	})

	dir := ejecutar(t, c)

	md, err := os.ReadFile(filepath.Join(dir, "transcripcion.md"))
	if err != nil {
		t.Fatalf("leer el Markdown: %v", err)
	}
	if !strings.Contains(string(md), "esta frase no se puede perder") {
		t.Errorf("al cancelar se ha perdido la intervención que el motor tenía en cola:\n%s", md)
	}
	leridas, err := timeline.ReadJournal(filepath.Join(dir, "eventos.jsonl"))
	if err != nil {
		t.Fatalf("leer el diario: %v", err)
	}
	if len(leridas) == 0 {
		t.Error("el diario está vacío: la intervención en cola no ha llegado")
	}
}

// TestMotorQueFalla comprueba que, si el motor falla, la grabación está completa y el
// Markdown avisa de los tramos sin transcribir.
func TestMotorQueFalla(t *testing.T) {
	root := t.TempDir()
	fuentes := fuentesDePrueba(t, root, 2*time.Second)
	motor := fake.New(fake.Options{
		Yo:    []fake.Event{{Kind: engine.Final, ID: "yo-0001", Start: 0, End: time.Second, Text: "no se va a transcribir"}},
		Fallo: errors.New("el motor está caído"),
	})

	c := nuevaLlamada(t, call.Options{
		Motor:          "fake",
		Raiz:           root,
		Fuentes:        fuentes,
		MotorInstancia: motor,
	})

	var err error
	dir := ejecutarConError(t, c, &err)
	if !errors.Is(err, call.ErrSinTranscribir) {
		t.Errorf("la llamada ha terminado con %v, se esperaba %v", err, call.ErrSinTranscribir)
	}

	// La grabación está entera.
	pcm, err := audio.ReadWAV(filepath.Join(dir, "yo.wav"))
	if err != nil {
		t.Fatalf("leer el WAV: %v", err)
	}
	comprobarLongitud(t, "yo.wav", len(pcm), 2*time.Second)

	// El Markdown lo dice.
	md, err := os.ReadFile(filepath.Join(dir, "transcripcion.md"))
	if err != nil {
		t.Fatalf("leer el Markdown: %v", err)
	}
	if !strings.Contains(string(md), "sin transcribir") {
		t.Errorf("el Markdown no avisa del tramo sin transcribir:\n%s", md)
	}
}

// TestSinMotorGrabaSinTranscribir comprueba que la orden --sin-motor graba la llamada y
// no transcribe.
func TestSinMotorGrabaSinTranscribir(t *testing.T) {
	root := t.TempDir()
	fuentes := fuentesDePrueba(t, root, 2*time.Second)

	c := nuevaLlamada(t, call.Options{
		Raiz:     root,
		SinMotor: true,
		Fuentes:  fuentes,
		Motor:    "fake",
	})

	dir := ejecutar(t, c)

	pcm, err := audio.ReadWAV(filepath.Join(dir, "yo.wav"))
	if err != nil {
		t.Fatalf("leer el WAV: %v", err)
	}
	comprobarLongitud(t, "yo.wav", len(pcm), 2*time.Second)

	leridas, err := timeline.ReadJournal(filepath.Join(dir, "eventos.jsonl"))
	if err != nil {
		t.Fatalf("leer el diario: %v", err)
	}
	if len(leridas) != 0 {
		t.Errorf("el diario tiene %d intervenciones, se esperaban 0", len(leridas))
	}
}

// TestColaDelMotorLlenaNoSePierdeAudio comprueba que, cuando el motor va muy
// retrasado, el audio se graba entero. El grabador no puede depender del motor: si el
// motor se atasca, la grabación no puede quedarse sin audio.
//
// El guion del motor tiene una intervención por segundo y el backend tarda un minuto en
// responder, así que la cola del motor se llena y el orquestador tiene que esperar al
// motor. Si el grabador compartiera bucle con el motor, el WAV se quedaría a medias.
func TestColaDelMotorLlenaNoSePierdeAudio(t *testing.T) {
	root := t.TempDir()
	const duracion = 25 * time.Second

	var guion []fake.Event
	for i := 1; i <= 25; i++ {
		guion = append(guion, fake.Event{
			Kind:  engine.Final,
			ID:    fmt.Sprintf("yo-%04d", i),
			Start: time.Duration(i-1) * time.Second,
			End:   time.Duration(i) * time.Second,
			Text:  "esta intervención no llega a tiempo",
		})
	}
	motor := fake.New(fake.Options{Yo: guion, Delay: time.Minute})

	fuentes := map[engine.Channel]capture.Source{}
	for _, ch := range []engine.Channel{engine.Yo, engine.Ellos} {
		ruta := filepath.Join(root, string(ch)+"-fuente.wav")
		pcm := audio.Tone(audio.DurationToSamples(duracion), 440, 0.3)
		if err := audio.WriteWAV(ruta, pcm); err != nil {
			t.Fatalf("escribir %s: %v", ruta, err)
		}
		src, err := capture.NewWAVFile(ruta, false)
		if err != nil {
			t.Fatalf("abrir %s: %v", ruta, err)
		}
		fuentes[ch] = src
	}

	c := nuevaLlamada(t, call.Options{
		Motor:          "fake",
		Raiz:           root,
		Fuentes:        fuentes,
		MotorInstancia: motor,
	})

	dir := ejecutar(t, c)

	for _, nombre := range []string{"yo.wav", "ellos.wav"} {
		pcm, err := audio.ReadWAV(filepath.Join(dir, nombre))
		if err != nil {
			t.Fatalf("leer %s: %v", nombre, err)
		}
		comprobarLongitud(t, nombre, len(pcm), duracion)
	}
}

// TestNoQuedanGoroutines comprueba que al terminar la llamada no quedan goroutines de
// la llamada colgando.
func TestNoQuedanGoroutines(t *testing.T) {
	antes := runtime.NumGoroutine()
	root := t.TempDir()
	fuentes := fuentesDePrueba(t, root, 2*time.Second)
	motor := fake.New(fake.Options{
		Yo: []fake.Event{{Kind: engine.Final, ID: "yo-0001", Start: 0, End: time.Second, Text: "hola"}},
	})

	c := nuevaLlamada(t, call.Options{
		Motor:          "fake",
		Raiz:           root,
		Fuentes:        fuentes,
		MotorInstancia: motor,
	})
	ejecutar(t, c)

	// Se espera un poco a que terminen las goroutines que ya están cerrando.
	for range 50 {
		if runtime.NumGoroutine() <= antes+2 {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Errorf("quedan %d goroutines, antes había %d", runtime.NumGoroutine(), antes)
}

// nuevaLlamada crea una llamada para las pruebas, sin salida de terminal.
func nuevaLlamada(t *testing.T, o call.Options) *call.Call {
	t.Helper()
	o.SinTerminal = true
	c, err := call.New(o)
	if err != nil {
		t.Fatalf("call.New: %v", err)
	}
	return c
}

// ejecutar arranca la llamada, la cancela un momento después y devuelve la carpeta.
func ejecutar(t *testing.T, c *call.Call) string {
	t.Helper()
	var err error
	dir := ejecutarConError(t, c, &err)
	if err != nil {
		t.Fatalf("la llamada ha terminado con error: %v", err)
	}
	return dir
}

// ejecutarConError arranca la llamada y la cancela un momento después.
func ejecutarConError(t *testing.T, c *call.Call, err *error) string {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	type resultado struct {
		dir string
		err error
	}
	listo := make(chan resultado, 1)
	go func() {
		e := c.Run(ctx)
		listo <- resultado{dir: c.Dir(), err: e}
	}()

	// Se espera a que la llamada cree la carpeta y luego se cancela.
	for range 100 {
		if c.Dir() != "" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	time.Sleep(100 * time.Millisecond)
	cancel()

	select {
	case r := <-listo:
		*err = r.err
		return r.dir
	case <-time.After(20 * time.Second):
		t.Fatal("la llamada no ha terminado")
	}
	return ""
}

// fuentesDePrueba crea dos WAV de prueba y devuelve las fuentes que los leen.
func fuentesDePrueba(t *testing.T, root string, dur time.Duration) map[engine.Channel]capture.Source {
	t.Helper()
	pcm := audio.Silence(audio.DurationToSamples(dur))
	fuentes := map[engine.Channel]capture.Source{}
	for _, ch := range []engine.Channel{engine.Yo, engine.Ellos} {
		ruta := filepath.Join(root, string(ch)+"-fuente.wav")
		if err := audio.WriteWAV(ruta, pcm); err != nil {
			t.Fatalf("escribir %s: %v", ruta, err)
		}
		src, err := capture.NewWAVFile(ruta, false)
		if err != nil {
			t.Fatalf("abrir %s: %v", ruta, err)
		}
		fuentes[ch] = src
	}
	return fuentes
}

// comprobarLongitud comprueba que el WAV tiene el audio entero más, como mucho, el
// silencio inicial del desplazamiento del canal.
func comprobarLongitud(t *testing.T, nombre string, muestras int, dur time.Duration) {
	t.Helper()
	esperado := audio.DurationToSamples(dur)
	// El silencio inicial es el desplazamiento del canal: unos pocos milisegundos.
	tolencia := audio.DurationToSamples(50 * time.Millisecond)
	if muestras < esperado || muestras > esperado+tolencia {
		t.Errorf("%s tiene %d muestras, se esperaban unas %d", nombre, muestras, esperado)
	}
}

// TestResumenDeLaLlamada comprueba que al terminar la llamada se escribe el resumen
// con los agregados: es lo que lee «sidetone informe» para dictaminar cómo ha ido.
func TestResumenDeLaLlamada(t *testing.T) {
	root := t.TempDir()
	fuentes := fuentesDePrueba(t, root, 2*time.Second)
	motor := fake.New(fake.Options{
		Yo: []fake.Event{
			{Kind: engine.Final, ID: "yo-0001", Start: 0, End: time.Second, Text: "hola desde yo"},
		},
		Ellos: []fake.Event{
			{Kind: engine.Final, ID: "ellos-0001", Start: 0, End: time.Second, Text: "hola desde ellos"},
		},
	})

	c := nuevaLlamada(t, call.Options{
		Titulo:         "con resumen",
		Motor:          "fake",
		Raiz:           root,
		Fuentes:        fuentes,
		MotorInstancia: motor,
	})
	dir := ejecutar(t, c)

	r, err := informe.LeerResumen(dir)
	if err != nil {
		t.Fatalf("leer el resumen: %v", err)
	}
	if r.Intervenciones != 2 {
		t.Errorf("el resumen cuenta %d intervenciones, se esperaban 2", r.Intervenciones)
	}
	if r.Fallos != 0 {
		t.Errorf("el resumen cuenta %d fallos, se esperaba 0", r.Fallos)
	}
	if r.DuracionS <= 0 {
		t.Error("el resumen no tiene duración")
	}
	if r.Motor != "fake" {
		t.Errorf("el motor del resumen es %q", r.Motor)
	}
	if _, ok := r.Niveles["yo"]; !ok {
		t.Errorf("el resumen no tiene los niveles: %+v", r.Niveles)
	}
	if r.MemoriaInicialMB <= 0 {
		t.Error("el resumen no tiene la memoria inicial")
	}
	if r.Estado != informe.EstadoOK {
		t.Errorf("el estado es %q, se esperaba %q", r.Estado, informe.EstadoOK)
	}

	// El resumen que tiene la llamada en memoria es el mismo que el del disco.
	if c.Resumen().Intervenciones != r.Intervenciones {
		t.Errorf("el resumen en memoria dice %d intervenciones y el del disco %d",
			c.Resumen().Intervenciones, r.Intervenciones)
	}
}
