package record

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/pablocuestagarcia/sidetone/internal/audio"
	"github.com/pablocuestagarcia/sidetone/internal/engine"
)

func callStart() time.Time {
	return time.Date(2026, 12, 15, 10, 32, 5, 0, time.Local)
}

// wavFile es lo que interesa de la cabecera canónica de 44 bytes de un WAV.
type wavFile struct {
	riffSize uint32
	channels uint16
	rate     uint32
	bits     uint16
	dataSize uint32
	data     []byte
}

func readWAVFile(t *testing.T, path string) wavFile {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("leer %s: %v", path, err)
	}
	if len(b) < 44 {
		t.Fatalf("%s tiene %d bytes: no llega a la cabecera WAV", path, len(b))
	}
	if string(b[0:4]) != "RIFF" || string(b[8:12]) != "WAVE" {
		t.Fatalf("%s no es un fichero WAV", path)
	}
	return wavFile{
		riffSize: binary.LittleEndian.Uint32(b[4:8]),
		channels: binary.LittleEndian.Uint16(b[22:24]),
		rate:     binary.LittleEndian.Uint32(b[24:28]),
		bits:     binary.LittleEndian.Uint16(b[34:36]),
		dataSize: binary.LittleEndian.Uint32(b[40:44]),
		data:     b[44:],
	}
}

// corruptHeader deja la cabecera como la de un WAV sin cerrar: tamaño RIFF de
// provisional y cero bytes de datos declarados.
func corruptHeader(t *testing.T, path string) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		t.Fatalf("abrir %s: %v", path, err)
	}
	var head [4]byte
	binary.LittleEndian.PutUint32(head[:], 36)
	if _, err := f.WriteAt(head[:], 4); err != nil {
		t.Fatalf("desfasar RIFF de %s: %v", path, err)
	}
	var zero [4]byte
	if _, err := f.WriteAt(zero[:], 40); err != nil {
		t.Fatalf("desfasar datos de %s: %v", path, err)
	}
	if err := f.Close(); err != nil {
		t.Fatalf("cerrar %s: %v", path, err)
	}
}

func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("condición no alcanzada a tiempo")
}

func TestCallDirectoryName(t *testing.T) {
	cases := []struct {
		name  string
		title string
		want  string
	}{
		{"sin título", "", "2026-12-15_1032"},
		{"con título y tilde", "Revisión Semanal", "2026-12-15_1032_revisión-semanal"},
		{"con espacios y signos", "  Reunión  de   equipo!! ", "2026-12-15_1032_reunión-de-equipo"},
		{"con eñe y subrayado", "Ñandú / Año_2026", "2026-12-15_1032_ñandú-año-2026"},
		{"solo signos", "!!!", "2026-12-15_1032"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			root := t.TempDir()
			call, err := NewCall(root, c.title, callStart())
			if err != nil {
				t.Fatalf("NewCall: %v", err)
			}
			if got := filepath.Base(call.Dir()); got != c.want {
				t.Errorf("carpeta = %q, se esperaba %q", got, c.want)
			}
			if got := filepath.Dir(call.Dir()); got != root {
				t.Errorf("carpeta padre = %q, se esperaba %q", got, root)
			}
			info, err := os.Stat(call.Dir())
			if err != nil {
				t.Fatalf("stat %s: %v", call.Dir(), err)
			}
			if got := info.Mode().Perm(); got != 0o700 {
				t.Errorf("permisos de la carpeta = %o, se esperaban 0700", got)
			}
		})
	}
}

func TestCallDirectoryRepeated(t *testing.T) {
	root := t.TempDir()
	first, err := NewCall(root, "Revisión Semanal", callStart())
	if err != nil {
		t.Fatalf("NewCall 1: %v", err)
	}
	second, err := NewCall(root, "Revisión Semanal", callStart())
	if err != nil {
		t.Fatalf("NewCall 2: %v", err)
	}
	third, err := NewCall(root, "Revisión Semanal", callStart())
	if err != nil {
		t.Fatalf("NewCall 3: %v", err)
	}
	want := []string{
		"2026-12-15_1032_revisión-semanal",
		"2026-12-15_1032_revisión-semanal_2",
		"2026-12-15_1032_revisión-semanal_3",
	}
	for i, call := range []*Call{first, second, third} {
		if got := filepath.Base(call.Dir()); got != want[i] {
			t.Errorf("carpeta %d = %q, se esperaba %q", i+1, got, want[i])
		}
		if info, err := os.Stat(call.Dir()); err != nil || !info.IsDir() {
			t.Errorf("la carpeta %d no existe o no es un directorio: %v", i+1, err)
		}
	}
}

func TestPermissions(t *testing.T) {
	root := t.TempDir()
	call, err := NewCall(root, "Permisos", callStart())
	if err != nil {
		t.Fatalf("NewCall: %v", err)
	}
	for _, ch := range []engine.Channel{engine.Yo, engine.Ellos} {
		rec, err := call.Open(ch, 0)
		if err != nil {
			t.Fatalf("Open(%s): %v", ch, err)
		}
		if err := rec.Write([]int16{1, 2, 3}); err != nil {
			t.Fatalf("Write(%s): %v", ch, err)
		}
		if err := rec.Close(); err != nil {
			t.Fatalf("Close(%s): %v", ch, err)
		}
	}
	if err := call.WriteMeta(Meta{Inicio: callStart(), Motor: "fake", Idioma: "es"}); err != nil {
		t.Fatalf("WriteMeta: %v", err)
	}
	if err := call.Close(callStart().Add(time.Minute), true); err != nil {
		t.Fatalf("Close: %v", err)
	}
	for _, name := range []string{"yo.wav", "ellos.wav", "llamada.json", "llamada.wav"} {
		info, err := os.Stat(filepath.Join(call.Dir(), name))
		if err != nil {
			t.Fatalf("stat %s: %v", name, err)
		}
		if got := info.Mode().Perm(); got != 0o600 {
			t.Errorf("permisos de %s = %o, se esperaban 0600", name, got)
		}
	}
}

func TestMetaLifecycle(t *testing.T) {
	root := t.TempDir()
	start := callStart()
	end := start.Add(42 * time.Minute)
	call, err := NewCall(root, "Revisión Semanal", start)
	if err != nil {
		t.Fatalf("NewCall: %v", err)
	}
	meta := Meta{
		Inicio: start,
		Titulo: "revisión-semanal",
		Motor:  "parakeet",
		Idioma: "es",
		Canales: map[engine.Channel]ChannelMeta{
			engine.Yo:    {Dispositivo: "micro", OffsetMS: 0},
			engine.Ellos: {Dispositivo: "salida", OffsetMS: 42},
		},
		Version: "0.1.0",
	}
	if err := call.WriteMeta(meta); err != nil {
		t.Fatalf("WriteMeta: %v", err)
	}
	path := filepath.Join(call.Dir(), "llamada.json")
	readRaw := func() map[string]any {
		t.Helper()
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("leer %s: %v", path, err)
		}
		var raw map[string]any
		if err := json.Unmarshal(b, &raw); err != nil {
			t.Fatalf("JSON inválido en %s: %v", path, err)
		}
		return raw
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat %s: %v", path, err)
	}
	if got := info.Mode().Perm(); got != 0o600 {
		t.Errorf("permisos de llamada.json = %o, se esperaban 0600", got)
	}
	raw := readRaw()
	if _, ok := raw["fin"]; ok {
		t.Error("la ficha inicial no debe tener fin")
	}
	if raw["inicio"] != start.Format(time.RFC3339) {
		t.Errorf("inicio = %v, se esperaba %s", raw["inicio"], start.Format(time.RFC3339))
	}
	channels, ok := raw["canales"].(map[string]any)
	if !ok {
		t.Fatalf("canales no es un objeto: %#v", raw["canales"])
	}
	if _, ok := channels["yo"]; !ok {
		t.Error("falta el canal yo en la ficha")
	}
	ellos, ok := channels["ellos"].(map[string]any)
	if !ok {
		t.Fatalf("el canal ellos no es un objeto: %#v", channels["ellos"])
	}
	if ellos["dispositivo"] != "salida" || ellos["offset_ms"] != float64(42) {
		t.Errorf("datos de ellos inesperados: %#v", ellos)
	}

	if err := call.SetChannelMeta(engine.Ellos, ChannelMeta{
		Dispositivo:         "salida",
		OffsetMS:            42,
		SilencioInsertadoMS: 120,
	}); err != nil {
		t.Fatalf("SetChannelMeta: %v", err)
	}
	raw = readRaw()
	channels = raw["canales"].(map[string]any)
	ellos = channels["ellos"].(map[string]any)
	if ellos["silencio_insertado_ms"] != float64(120) {
		t.Errorf("silencio_insertado_ms = %v, se esperaba 120", ellos["silencio_insertado_ms"])
	}
	if raw["motor"] != "parakeet" || raw["titulo"] != "revisión-semanal" {
		t.Errorf("SetChannelMeta ha perdido datos de la ficha: %#v", raw)
	}

	if err := call.Close(end, false); err != nil {
		t.Fatalf("Close: %v", err)
	}
	raw = readRaw()
	finText, ok := raw["fin"].(string)
	if !ok {
		t.Fatalf("la ficha cerrada debe tener fin: %#v", raw)
	}
	fin, err := time.Parse(time.RFC3339Nano, finText)
	if err != nil {
		t.Fatalf("fin no es RFC 3339: %q: %v", finText, err)
	}
	if !fin.Equal(end) {
		t.Errorf("fin = %v, se esperaba %v", fin, end)
	}
	if _, err := os.Stat(filepath.Join(call.Dir(), "llamada.wav")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("sin stereo no debe existir llamada.wav: %v", err)
	}
}

func TestOffsetsAlignChannels(t *testing.T) {
	root := t.TempDir()
	call, err := NewCall(root, "Alineación", callStart())
	if err != nil {
		t.Fatalf("NewCall: %v", err)
	}
	total := 2 * audio.SampleRate
	signal := make([]int16, total)
	// Un marcador en el segundo 1 de la llamada, con el resto en silencio.
	signal[audio.SampleRate] = 12345
	signal[audio.SampleRate+1] = -12345
	signal[audio.SampleRate+2] = 30000

	offsets := map[engine.Channel]time.Duration{
		engine.Yo:    200 * time.Millisecond,
		engine.Ellos: 500 * time.Millisecond,
	}
	for ch, offset := range offsets {
		rec, err := call.Open(ch, offset)
		if err != nil {
			t.Fatalf("Open(%s): %v", ch, err)
		}
		startSample := audio.DurationToSamples(offset)
		if err := rec.Write(signal[startSample:]); err != nil {
			t.Fatalf("Write(%s): %v", ch, err)
		}
		if err := rec.Close(); err != nil {
			t.Fatalf("Close(%s): %v", ch, err)
		}
		if got := rec.Samples(); got != int64(total) {
			t.Errorf("Samples(%s) = %d, se esperaban %d", ch, got, total)
		}
	}

	for ch := range offsets {
		path := filepath.Join(call.Dir(), string(ch)+".wav")
		got, err := audio.ReadWAV(path)
		if err != nil {
			t.Fatalf("ReadWAV(%s): %v", path, err)
		}
		if !slices.Equal(got, signal) {
			t.Errorf("el WAV de %s no coincide con la señal alineada por la llamada", ch)
		}
		info := readWAVFile(t, path)
		if info.dataSize != uint32(total*audio.BytesPerSample) {
			t.Errorf("%s declara %d bytes de datos, se esperaban %d", ch, info.dataSize, total*audio.BytesPerSample)
		}
		if info.riffSize != 36+uint32(total*audio.BytesPerSample) {
			t.Errorf("%s declara RIFF de %d bytes", ch, info.riffSize)
		}
		marker := -1
		for i, s := range got {
			if s == 12345 {
				marker = i
				break
			}
		}
		if marker != audio.SampleRate {
			t.Errorf("el marcador de %s cae en la muestra %d, se esperaba %d", ch, marker, audio.SampleRate)
		}
	}
}

func TestStereoMixDifferentLengths(t *testing.T) {
	root := t.TempDir()
	start := callStart()
	call, err := NewCall(root, "Mezcla", start)
	if err != nil {
		t.Fatalf("NewCall: %v", err)
	}
	yoPCM := audio.Tone(audio.SampleRate, 440, 0.4)
	ellosPCM := audio.Tone(audio.SampleRate+audio.SampleRate/2, 660, 0.3)
	yoRec, err := call.Open(engine.Yo, 0)
	if err != nil {
		t.Fatalf("Open(yo): %v", err)
	}
	if err := yoRec.Write(yoPCM); err != nil {
		t.Fatalf("Write(yo): %v", err)
	}
	ellosRec, err := call.Open(engine.Ellos, 0)
	if err != nil {
		t.Fatalf("Open(ellos): %v", err)
	}
	if err := ellosRec.Write(ellosPCM); err != nil {
		t.Fatalf("Write(ellos): %v", err)
	}
	if err := call.WriteMeta(Meta{Inicio: start, Motor: "fake", Idioma: "es"}); err != nil {
		t.Fatalf("WriteMeta: %v", err)
	}
	// Close debe cerrar los grabadores que siguen abiertos antes de mezclar.
	if err := call.Close(start.Add(1500*time.Millisecond), true); err != nil {
		t.Fatalf("Close: %v", err)
	}

	gotYo, err := audio.ReadWAV(filepath.Join(call.Dir(), "yo.wav"))
	if err != nil {
		t.Fatalf("ReadWAV(yo): %v", err)
	}
	if !slices.Equal(gotYo, yoPCM) {
		t.Error("yo.wav no contiene las muestras escritas")
	}
	gotEllos, err := audio.ReadWAV(filepath.Join(call.Dir(), "ellos.wav"))
	if err != nil {
		t.Fatalf("ReadWAV(ellos): %v", err)
	}
	if !slices.Equal(gotEllos, ellosPCM) {
		t.Error("ellos.wav no contiene las muestras escritas")
	}

	mix := readWAVFile(t, filepath.Join(call.Dir(), "llamada.wav"))
	if mix.channels != 2 || mix.rate != audio.SampleRate || mix.bits != audio.BitsPerSample {
		t.Errorf("formato de llamada.wav inesperado: canales %d, %d Hz, %d bits", mix.channels, mix.rate, mix.bits)
	}
	wantData := len(ellosPCM) * 2 * audio.BytesPerSample
	if int(mix.dataSize) != wantData || len(mix.data) != wantData {
		t.Fatalf("llamada.wav declara %d bytes de datos y tiene %d, se esperaban %d", mix.dataSize, len(mix.data), wantData)
	}
	for i := 0; i < len(ellosPCM); i++ {
		left := int16(binary.LittleEndian.Uint16(mix.data[4*i:]))
		right := int16(binary.LittleEndian.Uint16(mix.data[4*i+2:]))
		var wantLeft int16
		if i < len(yoPCM) {
			wantLeft = yoPCM[i]
		}
		if left != wantLeft {
			t.Fatalf("canal izquierdo en la muestra %d = %d, se esperaba %d", i, left, wantLeft)
		}
		if right != ellosPCM[i] {
			t.Fatalf("canal derecho en la muestra %d = %d, se esperaba %d", i, right, ellosPCM[i])
		}
	}
}

func TestRepairAfterCrash(t *testing.T) {
	root := t.TempDir()
	start := callStart()
	call, err := NewCall(root, "Reparación", start)
	if err != nil {
		t.Fatalf("NewCall: %v", err)
	}
	yoPCM := audio.Tone(audio.SampleRate/2, 440, 0.5)
	ellosPCM := audio.Tone(3*audio.SampleRate/4, 660, 0.5)
	for ch, pcm := range map[engine.Channel][]int16{engine.Yo: yoPCM, engine.Ellos: ellosPCM} {
		rec, err := call.Open(ch, 0)
		if err != nil {
			t.Fatalf("Open(%s): %v", ch, err)
		}
		if err := rec.Write(pcm); err != nil {
			t.Fatalf("Write(%s): %v", ch, err)
		}
		if err := rec.Close(); err != nil {
			t.Fatalf("Close(%s): %v", ch, err)
		}
	}
	if err := call.Close(start.Add(time.Second), true); err != nil {
		t.Fatalf("Close: %v", err)
	}
	for _, name := range []string{"yo.wav", "ellos.wav", "llamada.wav"} {
		path := filepath.Join(call.Dir(), name)
		corruptHeader(t, path)
		if info := readWAVFile(t, path); info.dataSize != 0 {
			t.Fatalf("%s: la cabecera desfasada debería declarar 0 bytes, declara %d", name, info.dataSize)
		}
	}
	if err := Repair(call.Dir()); err != nil {
		t.Fatalf("Repair: %v", err)
	}
	for name, wantPCM := range map[string][]int16{"yo.wav": yoPCM, "ellos.wav": ellosPCM} {
		path := filepath.Join(call.Dir(), name)
		info := readWAVFile(t, path)
		wantSize := uint32(len(wantPCM) * audio.BytesPerSample)
		if info.dataSize != wantSize {
			t.Errorf("%s declara %d bytes, se esperaban %d", name, info.dataSize, wantSize)
		}
		if info.riffSize != 36+wantSize {
			t.Errorf("%s declara RIFF de %d bytes, se esperaban %d", name, info.riffSize, 36+wantSize)
		}
		got, err := audio.ReadWAV(path)
		if err != nil {
			t.Fatalf("ReadWAV(%s): %v", path, err)
		}
		if !slices.Equal(got, wantPCM) {
			t.Errorf("%s no conserva las muestras tras reparar", name)
		}
	}
	mixPath := filepath.Join(call.Dir(), "llamada.wav")
	mix := readWAVFile(t, mixPath)
	wantMix := uint32(len(ellosPCM) * 2 * audio.BytesPerSample)
	if mix.channels != 2 || mix.dataSize != wantMix || mix.riffSize != 36+wantMix {
		t.Errorf("llamada.wav reparada: canales %d, datos %d, RIFF %d; se esperaban 2, %d, %d",
			mix.channels, mix.dataSize, mix.riffSize, wantMix, 36+wantMix)
	}
	if len(mix.data) != int(wantMix) {
		t.Errorf("llamada.wav tiene %d bytes de datos, se esperaban %d", len(mix.data), wantMix)
	}
	// Si no hay mezcla, Repair también debe funcionar.
	if err := os.Remove(mixPath); err != nil {
		t.Fatalf("borrar llamada.wav: %v", err)
	}
	if err := Repair(call.Dir()); err != nil {
		t.Fatalf("Repair sin llamada.wav: %v", err)
	}
}

// fakeWAV sustituye a audio.Writer en las pruebas de la cola y de los errores.
type fakeWAV struct {
	mu       sync.Mutex
	written  []int16
	gate     chan struct{}
	entered  chan struct{}
	fail     bool
	closed   bool
	closeErr error
}

func (f *fakeWAV) Write(pcm []int16) error {
	if f.entered != nil {
		select {
		case f.entered <- struct{}{}:
		default:
		}
	}
	if f.gate != nil {
		<-f.gate
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.fail {
		return errors.New("fallo simulado de disco")
	}
	f.written = append(f.written, pcm...)
	return nil
}

func (f *fakeWAV) Close() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.closed = true
	return f.closeErr
}

func (f *fakeWAV) samples() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.written)
}

func (f *fakeWAV) setFail(v bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.fail = v
}

func TestRecorderQueueBlocksAndDoesNotDrop(t *testing.T) {
	fake := &fakeWAV{gate: make(chan struct{}), entered: make(chan struct{}, 1)}
	r := newRecorder("yo.wav", fake, 0)
	var once sync.Once
	release := func() { once.Do(func() { close(fake.gate) }) }
	t.Cleanup(func() {
		release()
		_ = r.Close()
	})

	if err := r.Write([]int16{1}); err != nil {
		t.Fatalf("Write inicial: %v", err)
	}
	<-fake.entered // la goroutine está bloqueada escribiendo el primer bloque

	chunk := []int16{2, 2}
	for i := 0; i < queueCap; i++ {
		if err := r.Write(chunk); err != nil {
			t.Fatalf("Write %d con la cola llenándose: %v", i, err)
		}
	}
	blocked := make(chan error, 1)
	go func() { blocked <- r.Write([]int16{3}) }()
	select {
	case err := <-blocked:
		t.Fatalf("Write volvió con la cola llena: %v", err)
	case <-time.After(20 * time.Millisecond):
	}
	release()
	select {
	case err := <-blocked:
		if err != nil {
			t.Fatalf("Write tras vaciar la cola: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Write siguió bloqueado después de vaciar la cola")
	}
	if err := r.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	want := 1 + queueCap*len(chunk) + 1
	if got := r.Samples(); got != int64(want) {
		t.Errorf("Samples() = %d, se esperaban %d", got, want)
	}
	if got := fake.samples(); got != want {
		t.Errorf("el WAV recibió %d muestras, se esperaban %d: se ha perdido audio", got, want)
	}
}

func TestRecorderStickyError(t *testing.T) {
	fake := &fakeWAV{}
	r := newRecorder("yo.wav", fake, 0)
	t.Cleanup(func() { _ = r.Close() })
	if err := r.Write([]int16{1}); err != nil {
		t.Fatalf("Write inicial: %v", err)
	}
	waitFor(t, func() bool { return fake.samples() == 1 })
	fake.setFail(true)
	if err := r.Write([]int16{2}); err != nil {
		t.Fatalf("Write con la cola vacía: %v", err)
	}
	waitFor(t, func() bool { return r.errValue() != nil })
	first := r.Write([]int16{3})
	if first == nil {
		t.Fatal("Write tras un fallo de disco debe devolver error")
	}
	if !strings.Contains(first.Error(), "yo.wav") {
		t.Errorf("el error no nombra el fichero: %v", first)
	}
	if !strings.Contains(first.Error(), "fallo simulado") {
		t.Errorf("el error no conserva la causa: %v", first)
	}
	second := r.Write([]int16{4})
	if second == nil || second.Error() != first.Error() {
		t.Errorf("el error no es pegajoso: primero %v, después %v", first, second)
	}
	if err := r.Close(); err == nil || !strings.Contains(err.Error(), "yo.wav") {
		t.Errorf("Close tras un fallo debe devolver el error con el fichero: %v", err)
	}
}

func TestRecorderCloseIdempotent(t *testing.T) {
	root := t.TempDir()
	call, err := NewCall(root, "Cierre", callStart())
	if err != nil {
		t.Fatalf("NewCall: %v", err)
	}
	rec, err := call.Open(engine.Yo, 0)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	pcm := audio.Tone(audio.BlockSamples, 440, 0.5)
	if err := rec.Write(pcm); err != nil {
		t.Fatalf("Write: %v", err)
	}
	if err := rec.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if err := rec.Close(); err != nil {
		t.Fatalf("el segundo Close no debe fallar: %v", err)
	}
	if err := rec.Write(pcm); err == nil {
		t.Fatal("Write después de Close debe devolver error")
	}
	if got := rec.Samples(); got != int64(len(pcm)) {
		t.Errorf("Samples() = %d, se esperaban %d", got, len(pcm))
	}
	path := filepath.Join(call.Dir(), "yo.wav")
	info := readWAVFile(t, path)
	if info.dataSize != uint32(len(pcm)*audio.BytesPerSample) {
		t.Errorf("yo.wav declara %d bytes de datos, se esperaban %d", info.dataSize, len(pcm)*audio.BytesPerSample)
	}
	got, err := audio.ReadWAV(path)
	if err != nil {
		t.Fatalf("ReadWAV: %v", err)
	}
	if !slices.Equal(got, pcm) {
		t.Error("yo.wav no contiene las muestras escritas")
	}
}

func TestSpace(t *testing.T) {
	dir := t.TempDir()
	free, err := FreeBytes(dir)
	if err != nil {
		t.Fatalf("FreeBytes: %v", err)
	}
	if free == 0 {
		t.Error("FreeBytes devolvió 0 bytes libres en el directorio temporal")
	}
	if _, err := FreeBytes(filepath.Join(dir, "no-existe")); err == nil {
		t.Error("FreeBytes debe fallar con una ruta inexistente")
	}
	if err := CheckSpace(dir); err != nil {
		t.Fatalf("CheckSpace con espacio de sobra: %v", err)
	}
	original := freeBytes
	t.Cleanup(func() { freeBytes = original })

	freeBytes = func(string) (uint64, error) { return MinFreeBytes - 1, nil }
	err = CheckSpace(dir)
	if err == nil {
		t.Fatal("CheckSpace debe fallar por debajo de MinFreeBytes")
	}
	for _, want := range []string{"insuficiente", dir, "1.0 GB"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("el error de espacio no contiene %q: %v", want, err)
		}
	}
	// NewCall no consulta el espacio: lo hace el orquestador.
	if call, err := NewCall(dir, "Sin espacio", callStart()); err != nil || call == nil {
		t.Errorf("NewCall no debe comprobar el espacio: %v", err)
	}
	freeBytes = func(string) (uint64, error) { return MinFreeBytes, nil }
	if err := CheckSpace(dir); err != nil {
		t.Errorf("CheckSpace con el mínimo exacto no debe fallar: %v", err)
	}
	boom := errors.New("statfs roto")
	freeBytes = func(string) (uint64, error) { return 0, boom }
	if err := CheckSpace(dir); !errors.Is(err, boom) {
		t.Errorf("CheckSpace debe devolver el error de la consulta: %v", err)
	}
}

// TestAvisoEspacio comprueba el aviso que se muestra mientras la llamada corre cuando
// el espacio baja del umbral de 200 MB.
func TestAvisoEspacio(t *testing.T) {
	dir := t.TempDir()
	original := freeBytes
	t.Cleanup(func() { freeBytes = original })

	freeBytes = func(string) (uint64, error) { return WarnFreeBytes + 1, nil }
	if a := AvisoEspacio(dir); a != "" {
		t.Errorf("con espacio de sobra no debe haber aviso, pero hay %q", a)
	}
	freeBytes = func(string) (uint64, error) { return WarnFreeBytes - 1, nil }
	a := AvisoEspacio(dir)
	if !strings.Contains(a, "poco disco") {
		t.Errorf("por debajo del umbral debe avisar de poco disco, pero avisa %q", a)
	}
	// Una carpeta que todavía no existe se resuelve hacia arriba.
	if a := AvisoEspacio(filepath.Join(dir, "no-existe", "tampoco")); !strings.Contains(a, "poco disco") {
		t.Errorf("una carpeta inexistente debe resolverse hacia arriba, pero avisa %q", a)
	}
	// Si la consulta falla, no se avisa: es mejor callar que inventar un aviso.
	freeBytes = func(string) (uint64, error) { return 0, errors.New("statfs roto") }
	if a := AvisoEspacio(dir); a != "" {
		t.Errorf("si la consulta falla no debe haber aviso, pero hay %q", a)
	}
}

// TestRecorderLaColaLlenaNoSeBloquea comprueba que escribir con la cola llena no se
// queda bloqueado para siempre. La goroutine de escritura tiene que poder vaciarla
// aunque el llamante la tenga llena: si comparte el mutex con el llamante, los dos
// se esperan y la grabación se atasca.
func TestRecorderLaColaLlenaNoSeBloquea(t *testing.T) {
	gate := make(chan struct{})
	fake := &fakeWAV{gate: gate}
	r := newRecorder("yo.wav", fake, 0)
	t.Cleanup(func() { _ = r.Close() })

	const bloques = queueCap + 10
	listo := make(chan struct{})
	go func() {
		defer close(listo)
		for i := range bloques {
			if err := r.Write([]int16{1, 2, 3}); err != nil {
				t.Errorf("Write %d: %v", i, err)
				return
			}
		}
	}()

	// Se espera a que la cola se llene y se abre la puerta del disco.
	time.Sleep(100 * time.Millisecond)
	close(gate)

	select {
	case <-listo:
	case <-time.After(10 * time.Second):
		t.Fatal("escribir con la cola llena se ha quedado bloqueado")
	}
	if err := r.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if got, want := fake.samples(), bloques*3; got != want {
		t.Errorf("el WAV recibió %d muestras, se esperaban %d: se ha perdido audio", got, want)
	}
}
