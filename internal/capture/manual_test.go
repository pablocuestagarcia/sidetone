package capture

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/pablocuestagarcia/sidetone/internal/audio"
)

// TestManualPipeWireCapture graba 10 s del micrófono y del monitor de la salida a la vez,
// con PipeWire real, y comprueba formato y nivel. No se ejecuta en las pruebas normales:
// hay que activarlo con SIDETONE_MANUAL_CAPTURE=1.
func TestManualPipeWireCapture(t *testing.T) {
	if os.Getenv("SIDETONE_MANUAL_CAPTURE") != "1" {
		t.Skip("comprobación manual con PipeWire real; activar con SIDETONE_MANUAL_CAPTURE=1")
	}
	const segundos = 10
	const total = segundos * audio.SampleRate

	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	logger := slog.New(slog.NewTextHandler(os.Stderr, nil))

	// Para que el monitor no esté mudo, se reproduce un tono suave por la salida durante
	// la captura si pw-play está disponible.
	playCtx, playCancel := context.WithCancel(ctx)
	defer playCancel()
	if player, err := exec.LookPath("pw-play"); err == nil {
		tonePath := filepath.Join(t.TempDir(), "tono.wav")
		if err := audio.WriteWAV(tonePath, audio.Tone(15*audio.SampleRate, 440, 0.1)); err != nil {
			t.Fatalf("crear el tono: %v", err)
		}
		play := exec.CommandContext(playCtx, player, tonePath)
		if err := play.Start(); err != nil {
			t.Logf("no se pudo reproducir el tono de comprobación: %v", err)
		} else {
			defer func() {
				playCancel()
				_ = play.Wait()
			}()
			time.Sleep(100 * time.Millisecond)
		}
	} else {
		t.Logf("pw-play no está disponible; el monitor solo captará lo que suene: %v", err)
	}

	yo := NewPWRecord(PWConfig{Sink: false, Logger: logger})
	ellos := NewPWRecord(PWConfig{Sink: true, Logger: logger})
	if err := yo.Start(ctx); err != nil {
		t.Fatalf("arrancar micrófono: %v", err)
	}
	defer func() { _ = yo.Close() }()
	if err := ellos.Start(ctx); err != nil {
		t.Fatalf("arrancar monitor: %v", err)
	}
	defer func() { _ = ellos.Close() }()
	t.Logf("micrófono: %s; monitor: %s", yo.Device(), ellos.Device())

	type captureResult struct {
		name string
		path string
		pcm  []int16
		err  error
	}
	type captureSpec struct {
		name string
		src  Source
		path string
	}
	specs := []captureSpec{
		{name: "yo", src: yo, path: "/tmp/sidetone-captura-yo.wav"},
		{name: "ellos", src: ellos, path: "/tmp/sidetone-captura-ellos.wav"},
	}
	results := make(chan captureResult, len(specs))
	var wg sync.WaitGroup
	for _, spec := range specs {
		wg.Add(1)
		go func(name string, src Source, path string) {
			defer wg.Done()
			pcm := make([]int16, 0, total)
			buf := make([]int16, audio.BlockSamples)
			for len(pcm) < total {
				n, err := src.Read(buf)
				pcm = append(pcm, buf[:n]...)
				if err != nil {
					if errors.Is(err, io.EOF) {
						err = io.ErrUnexpectedEOF
					}
					results <- captureResult{name: name, err: err}
					return
				}
			}
			if err := audio.WriteWAV(path, pcm); err != nil {
				results <- captureResult{name: name, err: err}
				return
			}
			results <- captureResult{name: name, path: path, pcm: pcm}
		}(spec.name, spec.src, spec.path)
	}
	wg.Wait()
	close(results)
	for res := range results {
		if res.err != nil {
			t.Errorf("%s: %v", res.name, res.err)
			continue
		}
		level := audio.RMSdBFS(res.pcm)
		t.Logf("%s: %s, %d muestras, RMS %.2f dBFS", res.name, res.path, len(res.pcm), level)
		if level <= -90 {
			t.Errorf("%s: nivel demasiado bajo (%.2f dBFS), parece silencio", res.name, level)
		}
		r, err := audio.Open(res.path)
		if err != nil {
			t.Errorf("%s: el WAV escrito no es PCM de 16 bits, mono, a 16 kHz: %v", res.name, err)
			continue
		}
		if err := r.Close(); err != nil {
			t.Errorf("%s: cerrar WAV: %v", res.name, err)
		}
	}
}
