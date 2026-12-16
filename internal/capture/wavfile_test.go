package capture

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/pablocuestagarcia/sidetone/internal/audio"
)

func writeTestWAV(t *testing.T, pcm []int16) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "prueba.wav")
	if err := audio.WriteWAV(path, pcm); err != nil {
		t.Fatalf("escribir WAV de prueba: %v", err)
	}
	return path
}

func TestWAVFileFast(t *testing.T) {
	dur := 500 * time.Millisecond
	pcm := audio.Tone(audio.DurationToSamples(dur), 440, 0.5)
	path := writeTestWAV(t, pcm)
	w, err := NewWAVFile(path, false)
	if err != nil {
		t.Fatalf("NewWAVFile: %v", err)
	}
	defer func() { _ = w.Close() }()
	if w.Duration() != dur {
		t.Fatalf("Duration = %v, want %v", w.Duration(), dur)
	}
	ctx := context.Background()
	if err := w.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if w.StartedAt().IsZero() {
		t.Fatal("StartedAt no se ha fijado")
	}
	buf := make([]int16, audio.BlockSamples)
	var got []int16
	start := time.Now()
	for {
		n, err := w.Read(buf)
		if n != len(buf) && err == nil {
			t.Fatalf("Read devolvió %d muestras sin error", n)
		}
		got = append(got, buf[:n]...)
		if err != nil {
			if !errors.Is(err, io.EOF) {
				t.Fatalf("Read: %v", err)
			}
			break
		}
	}
	elapsed := time.Since(start)
	if elapsed > 300*time.Millisecond {
		t.Fatalf("en modo rápido se ha tardado %v", elapsed)
	}
	if len(got) != len(pcm) {
		t.Fatalf("se han leído %d muestras, se esperaban %d", len(got), len(pcm))
	}
	for i := range pcm {
		if got[i] != pcm[i] {
			t.Fatalf("muestra %d: %d != %d", i, got[i], pcm[i])
		}
	}
	if n, err := w.Read(buf); n != 0 || !errors.Is(err, io.EOF) {
		t.Fatalf("lectura tras EOF: n=%d err=%v", n, err)
	}
	if err := w.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if _, err := w.Read(buf); !errors.Is(err, ErrClosed) {
		t.Fatalf("Read tras Close = %v, se esperaba ErrClosed", err)
	}
	if err := w.Close(); err != nil {
		t.Fatalf("segundo Close: %v", err)
	}
}

func TestWAVFileRealtime(t *testing.T) {
	dur := 200 * time.Millisecond
	pcm := audio.Tone(audio.DurationToSamples(dur), 300, 0.5)
	path := writeTestWAV(t, pcm)
	w, err := NewWAVFile(path, true)
	if err != nil {
		t.Fatalf("NewWAVFile: %v", err)
	}
	defer func() { _ = w.Close() }()
	if err := w.Start(context.Background()); err != nil {
		t.Fatalf("Start: %v", err)
	}
	buf := make([]int16, audio.BlockSamples)
	var got []int16
	start := time.Now()
	for {
		n, err := w.Read(buf)
		got = append(got, buf[:n]...)
		if err != nil {
			if !errors.Is(err, io.EOF) {
				t.Fatalf("Read: %v", err)
			}
			break
		}
	}
	elapsed := time.Since(start)
	if elapsed < 150*time.Millisecond || elapsed > time.Second {
		t.Fatalf("en tiempo real se ha tardado %v, se esperaban unos %v", elapsed, dur)
	}
	if len(got) != len(pcm) {
		t.Fatalf("se han leído %d muestras, se esperaban %d", len(got), len(pcm))
	}
	for i := range pcm {
		if got[i] != pcm[i] {
			t.Fatalf("muestra %d: %d != %d", i, got[i], pcm[i])
		}
	}
}

func TestWAVFileReadFillsBuffer(t *testing.T) {
	pcm := make([]int16, 100)
	for i := range pcm {
		pcm[i] = int16(i + 1)
	}
	path := writeTestWAV(t, pcm)
	w, err := NewWAVFile(path, false)
	if err != nil {
		t.Fatalf("NewWAVFile: %v", err)
	}
	defer func() { _ = w.Close() }()
	if err := w.Start(context.Background()); err != nil {
		t.Fatalf("Start: %v", err)
	}
	buf := make([]int16, 40)
	var got []int16
	for {
		n, err := w.Read(buf)
		if n > 0 {
			got = append(got, buf[:n]...)
		}
		if err != nil {
			if !errors.Is(err, io.EOF) {
				t.Fatalf("Read: %v", err)
			}
			if n != 20 {
				t.Fatalf("última lectura: n=%d, se esperaban 20", n)
			}
			break
		}
		if n != len(buf) {
			t.Fatalf("lectura intermedia: n=%d, se esperaba %d", n, len(buf))
		}
	}
	if len(got) != len(pcm) {
		t.Fatalf("se han leído %d muestras, se esperaban %d", len(got), len(pcm))
	}
	for i := range pcm {
		if got[i] != pcm[i] {
			t.Fatalf("muestra %d: %d != %d", i, got[i], pcm[i])
		}
	}
}

func TestWAVFileValidation(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "malo.wav")
	h := make([]byte, 44)
	copy(h[0:], "RIFF")
	binary.LittleEndian.PutUint32(h[4:], 36)
	copy(h[8:], "WAVE")
	copy(h[12:], "fmt ")
	binary.LittleEndian.PutUint32(h[16:], 16)
	binary.LittleEndian.PutUint16(h[20:], 1)
	binary.LittleEndian.PutUint16(h[22:], 2) // estéreo
	binary.LittleEndian.PutUint32(h[24:], audio.SampleRate)
	binary.LittleEndian.PutUint32(h[28:], audio.SampleRate*4)
	binary.LittleEndian.PutUint16(h[32:], 4)
	binary.LittleEndian.PutUint16(h[34:], 16)
	copy(h[36:], "data")
	if err := os.WriteFile(path, h, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := NewWAVFile(path, false); err == nil {
		t.Fatal("se esperaba error con un WAV estéreo")
	}
	if _, err := NewWAVFile(filepath.Join(dir, "no-existe.wav"), false); err == nil {
		t.Fatal("se esperaba error con un fichero inexistente")
	}
}

func TestWAVFileCancel(t *testing.T) {
	pcm := audio.Tone(audio.DurationToSamples(time.Second), 440, 0.5)
	path := writeTestWAV(t, pcm)
	w, err := NewWAVFile(path, true)
	if err != nil {
		t.Fatalf("NewWAVFile: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := w.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}
	buf := make([]int16, audio.BlockSamples)
	if _, err := w.Read(buf); err != nil {
		t.Fatalf("primera lectura: %v", err)
	}
	type result struct {
		n   int
		err error
	}
	done := make(chan result, 1)
	go func() {
		n, err := w.Read(buf)
		done <- result{n, err}
	}()
	time.Sleep(10 * time.Millisecond)
	cancel()
	start := time.Now()
	select {
	case res := <-done:
		if !errors.Is(res.err, context.Canceled) {
			t.Fatalf("Read tras cancelar = %v, se esperaba context.Canceled", res.err)
		}
		if res.n != 0 {
			t.Fatalf("Read tras cancelar devolvió %d muestras", res.n)
		}
	case <-time.After(time.Second):
		t.Fatal("Read no volvió al cancelar el contexto")
	}
	if elapsed := time.Since(start); elapsed > 200*time.Millisecond {
		t.Fatalf("Read tardó %v en volver tras cancelar", elapsed)
	}
	if _, err := w.Read(buf); !errors.Is(err, context.Canceled) {
		t.Fatalf("Read con contexto cancelado = %v", err)
	}
	if err := w.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
}

func TestWAVFileCloseUnblocksRead(t *testing.T) {
	pcm := audio.Tone(audio.DurationToSamples(time.Second), 440, 0.5)
	path := writeTestWAV(t, pcm)
	w, err := NewWAVFile(path, true)
	if err != nil {
		t.Fatalf("NewWAVFile: %v", err)
	}
	if err := w.Start(context.Background()); err != nil {
		t.Fatalf("Start: %v", err)
	}
	buf := make([]int16, audio.BlockSamples)
	if _, err := w.Read(buf); err != nil {
		t.Fatalf("primera lectura: %v", err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := w.Read(buf)
		done <- err
	}()
	time.Sleep(10 * time.Millisecond)
	start := time.Now()
	if err := w.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	select {
	case err := <-done:
		if !errors.Is(err, ErrClosed) {
			t.Fatalf("Read tras Close = %v, se esperaba ErrClosed", err)
		}
	case <-time.After(time.Second):
		t.Fatal("Read no volvió al cerrar")
	}
	if elapsed := time.Since(start); elapsed > 300*time.Millisecond {
		t.Fatalf("Close/Read tardaron %v", elapsed)
	}
}
