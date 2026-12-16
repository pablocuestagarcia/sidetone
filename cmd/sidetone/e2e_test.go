//go:build e2e

package main

import (
	"bufio"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/pablocuestagarcia/sidetone/internal/audio"
	"github.com/pablocuestagarcia/sidetone/internal/wer"
)

// Esta es la prueba de extremo a extremo: captura de verdad, con PipeWire y el
// servidor de transcripción de verdad, y comprueba que la llamada sale bien atribuida.
//
// Para que no dependa de una persona delante del micrófono, la prueba se monta su
// propio audio virtual:
//
//   - «yo»    : una salida virtual (support.null-audio-sink) con el audio del canal «yo»
//     de la llamada simulada, capturada como fuente.
//   - «ellos» : otra salida virtual con el audio del canal «ellos», capturada como
//     monitor de la salida.
//
// Las dos salidas se crean con pw-cli y se destruyen al terminar la prueba: no se
// tocan los dispositivos por defecto del usuario.
//
// La prueba se salta si falta PipeWire, si no está el servidor de transcripción o si
// falta alguna de las herramientas.

const (
	// nombreYo es el nodo del que se captura el canal «yo»: el propio hilo que
	// reproduce el audio, como si fuera el micrófono.
	nombreYo = "sidetone-test-yo-fuente"
	// nombreEllos es la salida virtual de la que se captura el canal «ellos»: el
	// monitor de la salida, como en una llamada de verdad.
	nombreEllos = "sidetone-test-ellos"
	// salidaYo es la salida virtual donde suena el canal «yo». No se captura su
	// monitor: el canal «yo» se captura del nodo que reproduce, para que los dos
	// canales no se mezclen.
	salidaYo = "sidetone-test-yo-salida"
	// duracionPrueba es lo que se reproduce de la llamada simulada: los dos primeros
	// turnos de cada canal.
	duracionPrueba = 25 * time.Second
	// margenTiempo es la diferencia que se admite entre la hora de una intervención y
	// la del guion, una vez descontado el retraso de arranque del canal.
	margenTiempo = 500 * time.Millisecond
	// margenDesfase es el margen del desfase entre los dos canales. Cada canal se
	// reproduce con un proceso aparte, así que el arranque de cada uno se lleva unos
	// cientos de milisegundos.
	margenDesfase = 900 * time.Millisecond
	// umbralWER es la tasa de error por palabras que se admite en cada turno.
	umbralWER = 0.45
)

// turno es una intervención del guion de la llamada simulada.
type turno struct {
	canal  string
	inicio time.Duration
	fin    time.Duration
	texto  string
}

// TestE2ELlamadaSimulada comprueba la llamada de punta a punta con audio virtual.
func TestE2ELlamadaSimulada(t *testing.T) {
	if testing.Short() {
		t.Skip("la prueba de extremo a extremo tarda unos 40 segundos")
	}
	for _, herramienta := range []string{"pw-cli", "pw-play", "pw-record", "pw-dump"} {
		if _, err := exec.LookPath(herramienta); err != nil {
			t.Skipf("falta %s: %v", herramienta, err)
		}
	}
	if _, err := exec.LookPath("pw-dump"); err != nil {
		t.Skip("no hay PipeWire en marcha")
	}
	if salida, err := exec.Command("pw-dump").CombinedOutput(); err != nil || len(salida) == 0 {
		t.Skip("no hay PipeWire en marcha")
	}

	// El servidor de transcripción es imprescindible: sin él no hay texto.
	url := os.Getenv("SIDETONE_PARAKEET_URL")
	if url == "" {
		url = "http://127.0.0.1:5092"
	}
	if !respondeServidor(url) {
		t.Skipf("el servidor de transcripción no responde en %s (arráncalo con «make parakeet»)", url)
	}

	binario := binarioDePrueba(t)
	dir := t.TempDir()
	audioYo := recortarAudio(t, filepath.Join("..", "..", "testdata", "audio", "llamada-yo.wav"), dir, "yo.wav", duracionPrueba)
	audioEllos := recortarAudio(t, filepath.Join("..", "..", "testdata", "audio", "llamada-ellos.wav"), dir, "ellos.wav", duracionPrueba)

	// Las dos salidas virtuales.
	crearSalidaVirtual(t, salidaYo)
	crearSalidaVirtual(t, nombreEllos)

	// El audio de los dos canales empieza a reproducirse a la vez y un poco antes de
	// que arranque la captura: así el primer turno no se pierde y el desfase entre los
	// dos canales es el del guion.
	reproducir(t, []reproduccion{
		{salida: salidaYo, wav: audioYo, nombre: nombreYo},
		{salida: nombreEllos, wav: audioEllos},
	})

	// La llamada de verdad, como la haría una persona.
	salidaLlamadas := filepath.Join(dir, "llamadas")
	cmd := exec.Command(binario, "llamada",
		"--yo", nombreYo,
		"--ellos", nombreEllos,
		"--motor", "parakeet",
		"--idioma", "es",
		"--salida", salidaLlamadas,
		"--titulo", "llamada de prueba",
	)
	cmd.Env = append(os.Environ(), "SIDETONE_PARAKEET_URL="+url)
	var registro strings.Builder
	cmd.Stdout = &registro
	cmd.Stderr = &registro
	if err := cmd.Start(); err != nil {
		t.Fatalf("arrancar la llamada: %v", err)
	}
	// Cuando la llamada termine, el proceso no debe quedar colgado.
	terminado := make(chan error, 1)
	go func() { terminado <- cmd.Wait() }()
	defer func() {
		if cmd.Process != nil {
			_ = cmd.Process.Signal(syscall.SIGINT)
		}
	}()

	// Se espera a que la llamada haya capturado todo el audio y un poco más.
	time.Sleep(duracionPrueba + 8*time.Second)
	if err := cmd.Process.Signal(syscall.SIGINT); err != nil {
		t.Fatalf("parar la llamada: %v", err)
	}
	selecciona(t, terminado, 30*time.Second)
	codigo := cmd.ProcessState.ExitCode()
	if codigo != 0 {
		t.Fatalf("la llamada ha terminado con el código %d:\n%s", codigo, registro.String())
	}

	carpeta := carpetaDeLlamada(t, salidaLlamadas)
	intervenciones := leerDiario(t, filepath.Join(carpeta, "eventos.jsonl"))
	guion := leerGuion(t, filepath.Join("..", "..", "testdata", "audio", "llamada-guion.tsv"), duracionPrueba)

	comprobarTurnos(t, guion, intervenciones)
	comprobarDesfase(t, guion, intervenciones)
	comprobarDiafonia(t, guion, intervenciones)
}

// binarioDePrueba compila el programa y devuelve la ruta del binario.
func binarioDePrueba(t *testing.T) string {
	t.Helper()
	ruta := filepath.Join(t.TempDir(), "sidetone")
	cmd := exec.Command("go", "build", "-o", ruta, ".")
	if salida, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("compilar el programa: %v\n%s", err, salida)
	}
	return ruta
}

// crearSalidaVirtual crea una salida de audio virtual y se encarga de destruirla al
// terminar la prueba.
//
// La salida se crea con pw-cli, que se queda vivo mientras la prueba dura: el nodo
// pertenece al cliente y desaparece cuando el cliente se va.
func crearSalidaVirtual(t *testing.T, nombre string) {
	t.Helper()
	cmd := exec.Command("pw-cli")
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatalf("abrir la entrada de pw-cli: %v", err)
	}
	cmd.Stdout = io.Discard
	cmd.Stderr = io.Discard
	if err := cmd.Start(); err != nil {
		t.Fatalf("arrancar pw-cli: %v", err)
	}
	t.Cleanup(func() {
		_ = stdin.Close()
		_ = cmd.Process.Kill()
		_, _ = cmd.Process.Wait()
	})
	_, err = fmt.Fprintf(stdin, "create-node adapter factory.name=support.null-audio-sink library.name=support node.name=%s\n", nombre)
	if err != nil {
		t.Fatalf("pedir la salida virtual %s: %v", nombre, err)
	}

	// Se espera a que el nodo aparezca en el grafo.
	limite := time.Now().Add(10 * time.Second)
	for time.Now().Before(limite) {
		if existeNodo(nombre) {
			return
		}
		time.Sleep(200 * time.Millisecond)
	}
	t.Fatalf("la salida virtual %s no ha aparecido en PipeWire", nombre)
}

// existeNodo dice si hay un nodo con ese nombre en el grafo de PipeWire.
func existeNodo(nombre string) bool {
	salida, err := exec.Command("pw-dump").Output()
	if err != nil {
		return false
	}
	return strings.Contains(string(salida), `"node.name": "`+nombre+`"`)
}

// reproduccion es una de las reproducciones de la prueba.
type reproduccion struct {
	// salida es la salida virtual donde suena.
	salida string
	// wav es el fichero que se reproduce.
	wav string
	// nombre, si no está vacío, es el nombre del nodo que reproduce: es el
	// «micrófono» de la prueba.
	nombre string
}

// reproducir empieza a reproducir los WAV por las salidas virtuales y los para al
// terminar la prueba.
//
// Todas las reproducciones se lanzan con una sola orden de shell para que empiecen a
// la vez: si cada una fuera por su cuenta, el desfase entre los canales sería el del
// arranque de los procesos y no el del guion.
func reproducir(t *testing.T, reproducciones []reproduccion) {
	t.Helper()
	var script strings.Builder
	for _, r := range reproducciones {
		script.WriteString("pw-play --target ")
		script.WriteString(r.salida)
		if r.nombre != "" {
			script.WriteString(" -P '{ node.name = ")
			script.WriteString(r.nombre)
			script.WriteString(" }'")
		}
		script.WriteString(" ")
		script.WriteString(r.wav)
		script.WriteString(" & ")
	}
	script.WriteString("wait")

	cmd := exec.Command("sh", "-c", script.String())
	cmd.Stdout = io.Discard
	cmd.Stderr = io.Discard
	// El grupo de procesos propio permite matar las reproducciones de una vez.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		t.Fatalf("reproducir: %v", err)
	}
	t.Cleanup(func() {
		if cmd.Process != nil {
			_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		}
		_, _ = cmd.Process.Wait()
	})
}

// recortarAudio copia los primeros dur segundos de un WAV a un fichero nuevo.
func recortarAudio(t *testing.T, origen, dir, nombre string, dur time.Duration) string {
	t.Helper()
	pcm, err := audio.ReadWAV(origen)
	if err != nil {
		t.Fatalf("leer %s: %v", origen, err)
	}
	n := audio.DurationToSamples(dur)
	if n > len(pcm) {
		n = len(pcm)
	}
	ruta := filepath.Join(dir, nombre)
	if err := audio.WriteWAV(ruta, pcm[:n]); err != nil {
		t.Fatalf("escribir %s: %v", ruta, err)
	}
	return ruta
}

// responderServidor dice si el servidor de transcripción responde.
func respondeServidor(url string) bool {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "curl", "-fsS", url+"/health")
	return cmd.Run() == nil
}

// selecciona espera a que llegue un resultado o a que se agote el tiempo.
func selecciona(t *testing.T, ch chan error, limite time.Duration) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(limite):
		t.Fatalf("la llamada no ha terminado en %s", limite)
	}
}

// carpetaDeLlamada devuelve la única carpeta de la salida de llamadas.
func carpetaDeLlamada(t *testing.T, raiz string) string {
	t.Helper()
	entradas, err := os.ReadDir(raiz)
	if err != nil {
		t.Fatalf("leer la carpeta de llamadas: %v", err)
	}
	for _, e := range entradas {
		if e.IsDir() {
			return filepath.Join(raiz, e.Name())
		}
	}
	t.Fatalf("no hay ninguna carpeta de llamada en %s", raiz)
	return ""
}

// leerDiario lee las intervenciones del diario de eventos.
func leerDiario(t *testing.T, ruta string) []map[string]any {
	t.Helper()
	f, err := os.Open(ruta)
	if err != nil {
		t.Fatalf("abrir el diario: %v", err)
	}
	defer func() { _ = f.Close() }()
	var out []map[string]any
	escan := bufio.NewScanner(f)
	for escan.Scan() {
		var m map[string]any
		if err := json.Unmarshal(escan.Bytes(), &m); err != nil {
			t.Fatalf("leer el diario: %v", err)
		}
		out = append(out, m)
	}
	if err := escan.Err(); err != nil {
		t.Fatalf("leer el diario: %v", err)
	}
	return out
}

// leerGuion lee los turnos del guion que caben en la duración de la prueba.
func leerGuion(t *testing.T, ruta string, dur time.Duration) []turno {
	t.Helper()
	datos, err := os.ReadFile(ruta)
	if err != nil {
		t.Fatalf("leer el guion: %v", err)
	}
	var turnos []turno
	for _, linea := range strings.Split(string(datos), "\n") {
		cols := strings.Split(linea, "\t")
		if len(cols) < 4 {
			continue
		}
		inicio := milisegundos(cols[1])
		if inicio >= dur {
			continue
		}
		turnos = append(turnos, turno{
			canal:  cols[0],
			inicio: inicio,
			fin:    milisegundos(cols[2]),
			texto:  cols[3],
		})
	}
	if len(turnos) == 0 {
		t.Fatal("el guion no tiene turnos")
	}
	return turnos
}

// milisegundos convierte los milisegundos del guion en una duración.
func milisegundos(s string) time.Duration {
	var n int64
	if _, err := fmt.Sscanf(s, "%d", &n); err != nil {
		return 0
	}
	return time.Duration(n) * time.Millisecond
}

// comprobarTurnos: cada turno del guion tiene que estar en su canal y a su hora.
func comprobarTurnos(t *testing.T, guion []turno, intervenciones []map[string]any) {
	t.Helper()
	// Cada canal lleva su propio retraso: la captura de cada uno empieza un poco
	// después de que empiece su audio, y eso depende de cuándo se puso en marcha cada
	// reproducción. El retraso se mide con el primer turno de cada canal y se aplica
	// al resto.
	retrasos := map[string]time.Duration{}
	for _, tr := range guion {
		mejor := mejorTurno(tr, intervenciones)
		if mejor == nil {
			continue
		}
		if _, ok := retrasos[tr.canal]; ok {
			continue
		}
		inicio := time.Duration(mejor["inicio_ms"].(float64)) * time.Millisecond
		retrasos[tr.canal] = inicio - tr.inicio
	}

	for _, tr := range guion {
		mejor := mejorTurno(tr, intervenciones)
		if mejor == nil {
			t.Errorf("el turno de %s (%s) no aparece en la transcripción", tr.canal, tr.texto)
			continue
		}
		inicio := time.Duration(mejor["inicio_ms"].(float64)) * time.Millisecond
		dif := inicio - tr.inicio - retrasos[tr.canal]
		if dif < 0 {
			dif = -dif
		}
		if dif > margenTiempo {
			t.Errorf("el turno de %s ha empezado %s antes o después de lo que toca (se esperaba un margen de %s)",
				tr.canal, dif, margenTiempo)
		}
		texto := mejor["texto"].(string)
		tasa := wer.Rate(tr.texto, texto)
		t.Logf("%s: WER %.3f (%s)", tr.canal, tasa, texto)
		if tasa > umbralWER {
			t.Errorf("el WER del turno de %s es %.3f y el máximo es %.3f (%s)", tr.canal, tasa, umbralWER, texto)
		}
	}
}

// comprobarDesfase: el desfase entre los dos canales es el del guion. Cada canal se
// reproduce con un proceso aparte, así que el margen es más ancho que dentro de un
// canal: lo que se mide es que el desfase relativo se respete.
func comprobarDesfase(t *testing.T, guion []turno, intervenciones []map[string]any) {
	t.Helper()
	inicios := map[string]time.Duration{}
	for _, tr := range guion {
		mejor := mejorTurno(tr, intervenciones)
		if mejor == nil {
			continue
		}
		if _, ok := inicios[tr.canal]; ok {
			continue
		}
		inicios[tr.canal] = time.Duration(mejor["inicio_ms"].(float64)) * time.Millisecond
	}
	yo, okYo := inicios["yo"]
	ellos, okEllos := inicios["ellos"]
	if !okYo || !okEllos {
		t.Skip("no hay los dos canales transcritos: no se puede comprobar el desfase")
	}
	// El desfase esperado es el del guion: el primer turno de «ellos» empieza
	// segundos después del primero de «yo».
	var guionYo, guionEllos time.Duration
	hayYo, hayEllos := false, false
	for _, tr := range guion {
		if tr.canal == "yo" && !hayYo {
			guionYo, hayYo = tr.inicio, true
		}
		if tr.canal == "ellos" && !hayEllos {
			guionEllos, hayEllos = tr.inicio, true
		}
	}
	if !hayYo || !hayEllos {
		t.Skip("el guion no tiene los dos canales")
	}
	expected := guionEllos - guionYo
	dif := (ellos - yo) - expected
	if dif < 0 {
		dif = -dif
	}
	t.Logf("desfase medido: %s (el guion dice %s)", dif, expected)
	if dif > margenDesfase {
		t.Errorf("el desfase entre los canales es de %s y el del guion es de %s (margen %s)",
			dif, expected, margenDesfase)
	}
}

// mejorTurno devuelve la intervención que mejor encaja con un turno del guion: la del
// mismo canal con menor tasa de error por palabras.
func mejorTurno(tr turno, intervenciones []map[string]any) map[string]any {
	var mejor map[string]any
	mejorTasa := 1.0
	for _, iv := range intervenciones {
		if iv["canal"] != tr.canal {
			continue
		}
		texto, ok := iv["texto"].(string)
		if !ok || texto == "" {
			continue
		}
		tasa := wer.Rate(tr.texto, texto)
		if tasa < mejorTasa {
			mejorTasa = tasa
			mejor = iv
		}
	}
	return mejor
}

// comprobarDiafonia: lo que dice un canal no puede aparecer en el otro.
func comprobarDiafonia(t *testing.T, guion []turno, intervenciones []map[string]any) {
	t.Helper()
	for _, iv := range intervenciones {
		canal, _ := iv["canal"].(string)
		texto, _ := iv["texto"].(string)
		if texto == "" {
			continue
		}
		for _, tr := range guion {
			if tr.canal == canal {
				continue
			}
			if wer.Rate(tr.texto, texto) < umbralWER {
				t.Errorf("en el canal %s aparece lo que dice el otro canal: %q", canal, texto)
			}
		}
	}
}

// TestE2ERepararTrasCierreBrusco comprueba que, si el programa muere de golpe, la
// orden «reparar» deja los WAV y el Markdown en condiciones: es lo que salva la
// llamada cuando el proceso se mata.
func TestE2ERepararTrasCierreBrusco(t *testing.T) {
	if testing.Short() {
		t.Skip("la prueba de extremo a extremo tarda unos 40 segundos")
	}
	for _, herramienta := range []string{"pw-cli", "pw-play", "pw-record", "pw-dump"} {
		if _, err := exec.LookPath(herramienta); err != nil {
			t.Skipf("falta %s: %v", herramienta, err)
		}
	}
	binario := binarioDePrueba(t)
	dir := t.TempDir()
	audioYo := recortarAudio(t, filepath.Join("..", "..", "testdata", "audio", "llamada-yo.wav"), dir, "yo.wav", 6*time.Second)
	audioEllos := recortarAudio(t, filepath.Join("..", "..", "testdata", "audio", "llamada-ellos.wav"), dir, "ellos.wav", 6*time.Second)

	crearSalidaVirtual(t, salidaYo)
	crearSalidaVirtual(t, nombreEllos)
	reproducir(t, []reproduccion{
		{salida: salidaYo, wav: audioYo, nombre: nombreYo},
		{salida: nombreEllos, wav: audioEllos},
	})

	// La llamada, sin motor: aquí lo que importa es la grabación.
	salidaLlamadas := filepath.Join(dir, "llamadas")
	cmd := exec.Command(binario, "llamada",
		"--yo", nombreYo,
		"--ellos", nombreEllos,
		"--sin-motor",
		"--salida", salidaLlamadas,
	)
	cmd.Stdout = io.Discard
	cmd.Stderr = io.Discard
	if err := cmd.Start(); err != nil {
		t.Fatalf("arrancar la llamada: %v", err)
	}
	time.Sleep(8 * time.Second)
	// Cierre brusco: el proceso se mata sin poder cerrar nada.
	if err := cmd.Process.Kill(); err != nil {
		t.Fatalf("matar la llamada: %v", err)
	}
	_, _ = cmd.Process.Wait()

	carpeta := carpetaDeLlamada(t, salidaLlamadas)
	// La llamada ha muerto a medias: la cabecera de los WAV dice otra cosa.
	descuadra := cabeceraDescuadrada(t, filepath.Join(carpeta, "yo.wav"))

	// La reparación deja los WAV con la cabecera correcta y rehace el Markdown.
	salida, err := exec.Command(binario, "reparar", carpeta).CombinedOutput()
	if err != nil {
		t.Fatalf("reparar: %v\n%s", err, salida)
	}
	if cabeceraDescuadrada(t, filepath.Join(carpeta, "yo.wav")) {
		t.Error("la cabecera del WAV sigue sin cuadrar después de reparar")
	}
	t.Logf("la cabecera estaba descuadrada antes de reparar: %t", descuadra)
	md, err := os.ReadFile(filepath.Join(carpeta, "transcripcion.md"))
	if err != nil {
		t.Fatalf("leer el Markdown: %v", err)
	}
	if !strings.Contains(string(md), "Llamada") {
		t.Errorf("el Markdown reparado no parece una llamada:\n%s", md)
	}
	for _, nombre := range []string{"yo.wav", "ellos.wav"} {
		ruta := filepath.Join(carpeta, nombre)
		pcm, err := audio.ReadWAV(ruta)
		if err != nil {
			t.Errorf("leer %s después de reparar: %v", nombre, err)
			continue
		}
		if len(pcm) == 0 {
			t.Errorf("%s está vacío después de reparar", nombre)
		}
	}
}

// cabeceraDescuadrada dice si la cabecera de un WAV no cuadra con el tamaño real del
// fichero: es lo que pasa cuando el programa muere sin cerrar el WAV.
func cabeceraDescuadrada(t *testing.T, ruta string) bool {
	t.Helper()
	datos, err := os.ReadFile(ruta)
	if err != nil {
		t.Fatalf("leer %s: %v", ruta, err)
	}
	if len(datos) < 44 {
		return true
	}
	declarado := int(binary.LittleEndian.Uint32(datos[40:44]))
	return declarado != len(datos)-44
}
