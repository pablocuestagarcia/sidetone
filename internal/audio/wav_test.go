package audio

import (
	"encoding/binary"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// declaredDataBytes lee el tamaño de datos que declara la cabecera del fichero.
func declaredDataBytes(t *testing.T, path string) uint32 {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("leer %s: %v", path, err)
	}
	if len(b) < wavHeaderSize {
		t.Fatalf("%s tiene %d bytes, menos que una cabecera", path, len(b))
	}
	return binary.LittleEndian.Uint32(b[40:44])
}

func TestWAVIdaYVuelta(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ida.wav")
	espero := Noise(3*SampleRate+17, 0.8, 1)
	w, err := NewWriter(path)
	if err != nil {
		t.Fatal(err)
	}
	// En trozos de tamaños raros, para comprobar que no importa cómo se trocee.
	for i := 0; i < len(espero); {
		n := 1 + (i*7)%1000
		if i+n > len(espero) {
			n = len(espero) - i
		}
		if err := w.Write(espero[i : i+n]); err != nil {
			t.Fatal(err)
		}
		i += n
	}
	if w.Samples() != int64(len(espero)) {
		t.Errorf("Samples() = %d, se esperaban %d", w.Samples(), len(espero))
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Errorf("cerrar dos veces debería ser inocuo: %v", err)
	}
	got, err := ReadWAV(path)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, espero) {
		t.Errorf("las muestras leídas no coinciden con las escritas (%d frente a %d)", len(got), len(espero))
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Size() != int64(wavHeaderSize+len(espero)*BytesPerSample) {
		t.Errorf("tamaño del fichero %d, se esperaba %d", info.Size(), wavHeaderSize+len(espero)*BytesPerSample)
	}
	if info.Mode().Perm() != 0o600 {
		t.Errorf("permisos %v, se esperaban 0600", info.Mode().Perm())
	}
}

func TestRepararFicheroSinCerrar(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sin-cerrar.wav")
	espero := Tone(2*SampleRate, 440, 0.5)
	w, err := NewWriter(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := w.Write(espero); err != nil {
		t.Fatal(err)
	}
	// El proceso muere aquí: no se llama a Close.
	if got := declaredDataBytes(t, path); got != 0 {
		t.Fatalf("la cabecera provisional debería declarar 0 bytes, declara %d", got)
	}
	// El lector tolerante lo lee entero aunque la cabecera esté desfasada.
	got, err := ReadWAV(path)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, espero) {
		t.Fatalf("sin reparar se han leído %d muestras, se esperaban %d", len(got), len(espero))
	}
	if err := Repair(path); err != nil {
		t.Fatal(err)
	}
	if got := declaredDataBytes(t, path); got != uint32(len(espero)*BytesPerSample) {
		t.Errorf("tras reparar la cabecera declara %d bytes, se esperaban %d", got, len(espero)*BytesPerSample)
	}
	got, err = ReadWAV(path)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, espero) {
		t.Errorf("tras reparar, las muestras no coinciden")
	}
}

func TestRepararFicheroImpar(t *testing.T) {
	path := filepath.Join(t.TempDir(), "impar.wav")
	b := append(EncodeWAV([]int16{1, 2, 3}), 0x7f) // un byte suelto al final
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Repair(path); err != nil {
		t.Fatal(err)
	}
	if got := declaredDataBytes(t, path); got != 6 {
		t.Errorf("la cabecera declara %d bytes, se esperaban 6", got)
	}
	got, err := ReadWAV(path)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, []int16{1, 2, 3}) {
		t.Errorf("muestras %v, se esperaban [1 2 3]", got)
	}
}

func TestWriterCorrigeCabeceraCada30s(t *testing.T) {
	path := filepath.Join(t.TempDir(), "periodica.wav")
	w, err := NewWriter(path)
	if err != nil {
		t.Fatal(err)
	}
	ahora := time.Unix(1000, 0)
	w.now = func() time.Time { return ahora }
	w.lastFix = ahora
	if err := w.Write(Silence(100)); err != nil {
		t.Fatal(err)
	}
	if got := declaredDataBytes(t, path); got != 0 {
		t.Errorf("antes de 30 s la cabecera declara %d bytes, se esperaban 0", got)
	}
	ahora = ahora.Add(31 * time.Second)
	if err := w.Write(Silence(100)); err != nil {
		t.Fatal(err)
	}
	if got := declaredDataBytes(t, path); got != 400 {
		t.Errorf("tras 31 s la cabecera declara %d bytes, se esperaban 400", got)
	}
	ahora = ahora.Add(10 * time.Second)
	if err := w.Write(Silence(100)); err != nil {
		t.Fatal(err)
	}
	if got := declaredDataBytes(t, path); got != 400 {
		t.Errorf("antes de otros 30 s la cabecera no debería cambiar, declara %d", got)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if got := declaredDataBytes(t, path); got != 600 {
		t.Errorf("al cerrar la cabecera declara %d bytes, se esperaban 600", got)
	}
}

func TestWriterSilencioYErrores(t *testing.T) {
	path := filepath.Join(t.TempDir(), "silencio.wav")
	w, err := NewWriter(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := w.WriteSilence(3*SampleRate + 5); err != nil {
		t.Fatal(err)
	}
	if err := w.Write(nil); err != nil {
		t.Errorf("escribir un bloque vacío no debería fallar: %v", err)
	}
	if w.Samples() != int64(3*SampleRate+5) {
		t.Errorf("Samples() = %d, se esperaban %d", w.Samples(), 3*SampleRate+5)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	got, err := ReadWAV(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3*SampleRate+5 {
		t.Fatalf("se han leído %d muestras", len(got))
	}
	for i, s := range got {
		if s != 0 {
			t.Fatalf("la muestra %d no es silencio: %d", i, s)
		}
	}
	if err := w.Write(Silence(1)); err == nil {
		t.Error("escribir tras cerrar debería fallar")
	}
	if _, err := NewWriter(filepath.Join(t.TempDir(), "no-existe", "x.wav")); err == nil {
		t.Error("crear un fichero en un directorio que no existe debería fallar")
	}
}

func TestEncodeWAV(t *testing.T) {
	espero := []int16{1, -2, 3}
	b := EncodeWAV(espero)
	if len(b) != wavHeaderSize+6 {
		t.Fatalf("EncodeWAV devolvió %d bytes, se esperaban %d", len(b), wavHeaderSize+6)
	}
	path := filepath.Join(t.TempDir(), "memoria.wav")
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := ReadWAV(path)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, espero) {
		t.Errorf("muestras %v, se esperaban %v", got, espero)
	}
}

func TestWriteWAVEstereo(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "estereo.wav")
	izq := []int16{1, 3, 5}
	der := []int16{2, 4, 6}
	if err := WriteWAV(path, izq, der); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(b) != wavHeaderSize+12 {
		t.Fatalf("el fichero tiene %d bytes, se esperaban %d", len(b), wavHeaderSize+12)
	}
	if got := binary.LittleEndian.Uint16(b[22:24]); got != 2 {
		t.Errorf("la cabecera declara %d canales, se esperaban 2", got)
	}
	if got := binary.LittleEndian.Uint32(b[28:32]); got != SampleRate*2*BytesPerSample {
		t.Errorf("bytes por segundo %d, se esperaban %d", got, SampleRate*2*BytesPerSample)
	}
	got := make([]int16, 6)
	for i := range got {
		got[i] = int16(binary.LittleEndian.Uint16(b[wavHeaderSize+2*i:]))
	}
	if !reflect.DeepEqual(got, []int16{1, 2, 3, 4, 5, 6}) {
		t.Errorf("muestras intercaladas %v, se esperaban [1 2 3 4 5 6]", got)
	}
	entradas, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entradas) != 1 {
		t.Errorf("han quedado %d ficheros en el directorio, se esperaba solo el WAV", len(entradas))
	}
	if err := WriteWAV(path, []int16{1}, []int16{1, 2}); err == nil {
		t.Error("canales de distinta longitud deberían fallar")
	}
	if err := WriteWAV(path); err == nil {
		t.Error("sin canales debería fallar")
	}
	if err := WriteWAV(path, izq, der, izq); err == nil {
		t.Error("tres canales deberían fallar")
	}
	mono := filepath.Join(dir, "mono.wav")
	if err := WriteWAV(mono, izq); err != nil {
		t.Fatal(err)
	}
	leidas, err := ReadWAV(mono)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(leidas, izq) {
		t.Errorf("mono: muestras %v, se esperaban %v", leidas, izq)
	}
}

func TestWAVFormatosInvalidos(t *testing.T) {
	casos := []struct {
		nombre   string
		modifica func([]byte) []byte
		espero   string
	}{
		{"otra frecuencia", func(b []byte) []byte { binary.LittleEndian.PutUint32(b[24:], 48000); return b }, "frecuencia"},
		{"estéreo", func(b []byte) []byte { binary.LittleEndian.PutUint16(b[22:], 2); return b }, "canales"},
		{"8 bits", func(b []byte) []byte { binary.LittleEndian.PutUint16(b[34:], 8); return b }, "bits"},
		{"comprimido", func(b []byte) []byte { binary.LittleEndian.PutUint16(b[20:], 3); return b }, "PCM"},
		{"sin RIFF", func(b []byte) []byte { copy(b[0:], "RIFX"); return b }, "WAV"},
		{"sin datos", func(b []byte) []byte { return b[:36] }, "trozo de datos"},
		{"cabecera truncada", func(b []byte) []byte { return b[:20] }, "trozo fmt"},
		{"vacío", func(b []byte) []byte { return nil }, "cabecera"},
	}
	for _, c := range casos {
		t.Run(c.nombre, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "x.wav")
			if err := os.WriteFile(path, c.modifica(EncodeWAV([]int16{1, 2, 3})), 0o600); err != nil {
				t.Fatal(err)
			}
			_, err := ReadWAV(path)
			if err == nil {
				t.Fatal("se esperaba error")
			}
			if !strings.Contains(err.Error(), c.espero) {
				t.Errorf("error %q, se esperaba que mencionara %q", err, c.espero)
			}
			// Repair tampoco debe dar por bueno el fichero ni entrar en pánico.
			if err := Repair(path); err == nil {
				t.Error("Repair debería fallar con un formato no admitido")
			}
		})
	}
	if _, err := Open(filepath.Join(t.TempDir(), "no-existe.wav")); err == nil {
		t.Error("abrir un fichero que no existe debería fallar")
	}
}

func TestWAVConTrozosExtra(t *testing.T) {
	// Un trozo LIST de tamaño impar (se rellena a par) entre fmt y data.
	pcm := []int16{7, 8, 9}
	base := EncodeWAV(pcm)
	var b []byte
	b = append(b, base[:36]...)
	b = append(b, 'L', 'I', 'S', 'T', 5, 0, 0, 0, 'x', 'y', 'z', 'w', 'q', 0)
	b = append(b, 'd', 'a', 't', 'a', 6, 0, 0, 0)
	b = append(b, base[44:]...)
	path := filepath.Join(t.TempDir(), "extra.wav")
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := ReadWAV(path)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, pcm) {
		t.Errorf("muestras %v, se esperaban %v", got, pcm)
	}
}

func TestReaderTrozosYEOF(t *testing.T) {
	path := filepath.Join(t.TempDir(), "lectura.wav")
	espero := Noise(2*SampleRate+3, 0.5, 3)
	if err := WriteWAV(path, espero); err != nil {
		t.Fatal(err)
	}
	r, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close() }()
	buf := make([]int16, 1000)
	var got []int16
	for {
		n, err := r.Read(buf)
		got = append(got, buf[:n]...)
		if err != nil {
			if !errors.Is(err, io.EOF) {
				t.Fatalf("error inesperado: %v", err)
			}
			break
		}
	}
	if !reflect.DeepEqual(got, espero) {
		t.Errorf("se han leído %d muestras, se esperaban %d", len(got), len(espero))
	}
	if n, err := r.Read(buf); n != 0 || !errors.Is(err, io.EOF) {
		t.Errorf("tras el final: n=%d err=%v, se esperaba 0 y io.EOF", n, err)
	}
}

func TestReaderFicheroTruncado(t *testing.T) {
	// Cabecera válida pero datos cortados a la mitad de una muestra.
	path := filepath.Join(t.TempDir(), "truncado.wav")
	b := EncodeWAV([]int16{1, 2, 3, 4})
	if err := os.WriteFile(path, b[:wavHeaderSize+7], 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := ReadWAV(path)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, []int16{1, 2, 3}) {
		t.Errorf("muestras %v, se esperaban [1 2 3]", got)
	}
}

// TestDuracionDelWAV: la duración se mide con el tamaño real de los datos, no con lo que
// diga la cabecera.
func TestDuracionDelWAV(t *testing.T) {
	ruta := filepath.Join(t.TempDir(), "prueba.wav")
	pcm := Tone(DurationToSamples(3*time.Second), 440, 0.5)
	if err := WriteWAV(ruta, pcm); err != nil {
		t.Fatalf("escribir el WAV: %v", err)
	}
	r, err := Open(ruta)
	if err != nil {
		t.Fatalf("abrir el WAV: %v", err)
	}
	defer func() { _ = r.Close() }()
	if d := r.Duracion(); d != 3*time.Second {
		t.Errorf("la duración es %s, se esperaban 3 s", d)
	}
}
