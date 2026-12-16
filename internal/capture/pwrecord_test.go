package capture

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pablocuestagarcia/sidetone/internal/audio"
)

func helperSample(i int) int16 {
	return int16((i % 30000) + 1)
}

func emitHelperBlocks(n int) {
	block := make([]int16, audio.BlockSamples)
	for b := 0; b < n; b++ {
		for j := range block {
			block[j] = helperSample(b*audio.BlockSamples + j)
		}
		if _, err := os.Stdout.Write(audio.EncodePCM(block)); err != nil {
			os.Exit(2)
		}
	}
}

// TestHelperProcess hace de pw-record falso cuando lo lanza una prueba.
func TestHelperProcess(t *testing.T) {
	if os.Getenv("GO_CAPTURE_HELPER") != "1" {
		return
	}
	mode := os.Getenv("GO_CAPTURE_HELPER_MODE")
	switch mode {
	case "fixed":
		n, err := strconv.Atoi(os.Getenv("GO_CAPTURE_HELPER_BLOCKS"))
		if err != nil || n <= 0 {
			os.Exit(3)
		}
		emitHelperBlocks(n)
		time.Sleep(10 * time.Minute)
		os.Exit(0)
	case "silent":
		time.Sleep(10 * time.Minute)
		os.Exit(0)
	case "die-once":
		if os.Getenv("GO_CAPTURE_HELPER_LAUNCH") == "1" {
			if _, err := fmt.Fprintln(os.Stderr, "error falso de pw-record"); err != nil {
				os.Exit(2)
			}
			emitHelperBlocks(3)
			os.Exit(1)
		}
		emitHelperBlocks(10)
		time.Sleep(10 * time.Minute)
		os.Exit(0)
	case "stderr-exit":
		if _, err := fmt.Fprintln(os.Stderr, "dispositivo falso inexistente"); err != nil {
			os.Exit(2)
		}
		os.Exit(1)
	default:
		os.Exit(3)
	}
}

type fakeCommand struct {
	mu       sync.Mutex
	mode     string
	env      []string
	launches int
	names    []string
	args     [][]string
}

func (f *fakeCommand) command(ctx context.Context, name string, args ...string) *exec.Cmd {
	f.mu.Lock()
	f.launches++
	launch := f.launches
	f.names = append(f.names, name)
	f.args = append(f.args, append([]string(nil), args...))
	f.mu.Unlock()

	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=TestHelperProcess")
	env := append(os.Environ(),
		"GO_CAPTURE_HELPER=1",
		"GO_CAPTURE_HELPER_MODE="+f.mode,
		"GO_CAPTURE_HELPER_LAUNCH="+strconv.Itoa(launch),
	)
	env = append(env, f.env...)
	cmd.Env = env
	return cmd
}

func (f *fakeCommand) LaunchCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.launches
}

func (f *fakeCommand) Call(i int) (string, []string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if i >= len(f.names) {
		return "", nil
	}
	return f.names[i], append([]string(nil), f.args[i]...)
}

type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.String()
}

func testLogger() (*slog.Logger, *syncBuffer) {
	buf := &syncBuffer{}
	h := slog.NewTextHandler(buf, &slog.HandlerOptions{
		ReplaceAttr: func(_ []string, a slog.Attr) slog.Attr {
			if a.Key == slog.TimeKey {
				return slog.Attr{}
			}
			return a
		},
	})
	return slog.New(h), buf
}

func TestPWRecordArgs(t *testing.T) {
	mic := PWRecordArgs("mic", false, 0)
	wantMic := []string{
		"--target", "mic",
		"--latency", "20ms",
		"--rate", "16000",
		"--channels", "1",
		"--format", "s16",
		"--raw",
		"-",
	}
	if !slices.Equal(mic, wantMic) {
		t.Fatalf("opciones del micrófono:\n got=%v\nwant=%v", mic, wantMic)
	}
	monitor := PWRecordArgs("speakers", true, 30*time.Millisecond)
	wantMonitor := []string{
		"--target", "speakers",
		"-P", "{ stream.capture.sink = true }",
		"--latency", "30ms",
		"--rate", "16000",
		"--channels", "1",
		"--format", "s16",
		"--raw",
		"-",
	}
	if !slices.Equal(monitor, wantMonitor) {
		t.Fatalf("opciones del monitor:\n got=%v\nwant=%v", monitor, wantMonitor)
	}
}

func TestPWRecordRead(t *testing.T) {
	logger, _ := testLogger()
	fixed := time.Unix(1700000000, 0)
	fake := &fakeCommand{mode: "fixed", env: []string{"GO_CAPTURE_HELPER_BLOCKS=5"}}
	p := NewPWRecord(PWConfig{
		Target: "mic",
		Logger: logger,
		Clock:  func() time.Time { return fixed },
	})
	p.cmdFunc = fake.command
	ctx := context.Background()
	if err := p.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if p.Device() != "mic" {
		t.Fatalf("Device = %q", p.Device())
	}
	if !p.StartedAt().Equal(fixed) {
		t.Fatalf("StartedAt = %v, se esperaba %v", p.StartedAt(), fixed)
	}
	name, args := fake.Call(0)
	if name != "pw-record" {
		t.Fatalf("programa lanzado = %q", name)
	}
	if want := PWRecordArgs("mic", false, 20*time.Millisecond); !slices.Equal(args, want) {
		t.Fatalf("opciones lanzadas = %v, se esperaban %v", args, want)
	}

	total := 5 * audio.BlockSamples
	got := make([]int16, 0, total)
	sizes := []int{100, 220}
	for i := 0; len(got) < total; i++ {
		size := sizes[i%len(sizes)]
		buf := make([]int16, size)
		n, err := p.Read(buf)
		if err != nil {
			t.Fatalf("Read tras %d muestras: %v", len(got), err)
		}
		if n != len(buf) {
			t.Fatalf("Read devolvió %d muestras, se esperaban %d", n, len(buf))
		}
		got = append(got, buf[:n]...)
	}
	for i, s := range got {
		if s != helperSample(i) {
			t.Fatalf("muestra %d = %d, se esperaba %d", i, s, helperSample(i))
		}
	}
	if p.Restarts() != 0 {
		t.Fatalf("Restarts = %d", p.Restarts())
	}
	if p.InsertedSilence() != 0 {
		t.Fatalf("InsertedSilence = %v", p.InsertedSilence())
	}
	if err := p.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if _, err := p.Read(make([]int16, 10)); !errors.Is(err, ErrClosed) {
		t.Fatalf("Read tras Close = %v, se esperaba ErrClosed", err)
	}
	if err := p.Close(); err != nil {
		t.Fatalf("segundo Close: %v", err)
	}
}

func TestPWRecordRestart(t *testing.T) {
	logger, logs := testLogger()
	fake := &fakeCommand{mode: "die-once"}
	p := NewPWRecord(PWConfig{Target: "mic", Logger: logger})
	p.cmdFunc = fake.command
	p.restartBackoff = 25 * time.Millisecond
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := p.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}
	buf := make([]int16, audio.BlockSamples)
	initial := 0
	for initial < 3*audio.BlockSamples {
		n, err := p.Read(buf)
		if err != nil {
			t.Fatalf("lectura inicial: %v", err)
		}
		initial += n
	}
	zeros := 0
	second := 0
	for second < 3*audio.BlockSamples {
		n, err := p.Read(buf)
		if err != nil {
			t.Fatalf("lectura tras relanzar: %v (restarts=%d lanzamientos=%d)\n%s", err, p.Restarts(), fake.LaunchCount(), logs.String())
		}
		for _, s := range buf[:n] {
			if second == 0 && s == 0 {
				zeros++
				continue
			}
			if s == 0 {
				t.Fatalf("cero inesperado entre los datos del segundo proceso")
			}
			second++
		}
		if zeros+second > 10000 {
			t.Fatal("demasiadas muestras sin encontrar los datos del segundo proceso")
		}
	}
	if zeros == 0 {
		t.Fatal("no se ha insertado silencio en el hueco del relanzamiento")
	}
	if p.Restarts() != 1 {
		t.Fatalf("Restarts = %d, se esperaba 1", p.Restarts())
	}
	if inserted := p.InsertedSilence(); inserted < durationFromSamples(int64(zeros)) {
		t.Fatalf("InsertedSilence = %v, se esperaba al menos %v", inserted, durationFromSamples(int64(zeros)))
	}
	if fake.LaunchCount() != 2 {
		t.Fatalf("se han lanzado %d procesos, se esperaban 2", fake.LaunchCount())
	}
	if !strings.Contains(logs.String(), "error falso de pw-record") {
		t.Fatalf("la salida de error de pw-record no está en el registro:\n%s", logs.String())
	}
	if err := p.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
}

func TestPWRecordDrift(t *testing.T) {
	logger, logs := testLogger()
	base := time.Unix(1700000000, 0)
	var clk atomic.Int64
	clk.Store(base.UnixNano())
	clock := func() time.Time { return time.Unix(0, clk.Load()) }

	fake := &fakeCommand{mode: "fixed", env: []string{"GO_CAPTURE_HELPER_BLOCKS=3"}}
	p := NewPWRecord(PWConfig{
		Target: "mic",
		Logger: logger,
		Clock:  clock,
	})
	p.cmdFunc = fake.command
	p.driftEvery = 20 * time.Millisecond
	if err := p.Start(context.Background()); err != nil {
		t.Fatalf("Start: %v", err)
	}
	buf := make([]int16, audio.BlockSamples)
	for i := 0; i < 3; i++ {
		if n, err := p.Read(buf); err != nil || n != len(buf) {
			t.Fatalf("lectura inicial: n=%d err=%v", n, err)
		}
	}
	if p.InsertedSilence() != 0 {
		t.Fatalf("InsertedSilence al empezar = %v", p.InsertedSilence())
	}
	clk.Store(base.Add(10 * time.Second).UnixNano())
	deadline := time.Now().Add(2 * time.Second)
	for (p.InsertedSilence() < 9*time.Second || !strings.Contains(logs.String(), "deriva de captura")) && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if inserted := p.InsertedSilence(); inserted < 9*time.Second {
		t.Fatalf("InsertedSilence = %v tras avanzar 10 s el reloj", inserted)
	}
	if _, err := p.Read(buf); err != nil {
		t.Fatalf("lectura del silencio insertado: %v", err)
	}
	for i, s := range buf {
		if s != 0 {
			t.Fatalf("muestra %d del silencio insertado = %d, se esperaba 0", i, s)
		}
	}
	if !strings.Contains(logs.String(), "deriva de captura") {
		t.Fatalf("no se ha anotado la deriva en el registro:\n%s", logs.String())
	}
	if err := p.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
}

func TestPWRecordNoData(t *testing.T) {
	logger, _ := testLogger()
	fake := &fakeCommand{mode: "silent"}
	p := NewPWRecord(PWConfig{Target: "mic", Logger: logger})
	p.cmdFunc = fake.command
	start := time.Now()
	err := p.Start(context.Background())
	if err == nil {
		t.Fatal("Start debía fallar si pw-record no entrega audio")
	}
	if !strings.Contains(err.Error(), "no entregó audio") || !strings.Contains(err.Error(), "2s") {
		t.Fatalf("error poco claro: %v", err)
	}
	if elapsed := time.Since(start); elapsed < 1500*time.Millisecond || elapsed > 5*time.Second {
		t.Fatalf("Start tardó %v en fallar", elapsed)
	}
	if p.Restarts() != 0 {
		t.Fatalf("Restarts = %d", p.Restarts())
	}
	if err := p.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
}

func TestPWRecordStderrExit(t *testing.T) {
	logger, logs := testLogger()
	fake := &fakeCommand{mode: "stderr-exit"}
	p := NewPWRecord(PWConfig{Target: "mic", Logger: logger})
	p.cmdFunc = fake.command
	err := p.Start(context.Background())
	if err == nil {
		t.Fatal("Start debía fallar si pw-record termina sin datos")
	}
	if !strings.Contains(err.Error(), "terminó antes de entregar audio") || !strings.Contains(err.Error(), "dispositivo falso inexistente") {
		t.Fatalf("error poco claro: %v", err)
	}
	if !strings.Contains(logs.String(), "dispositivo falso inexistente") {
		t.Fatalf("la salida de error no está en el registro:\n%s", logs.String())
	}
	if fake.LaunchCount() != 1 {
		t.Fatalf("se han lanzado %d procesos, se esperaba 1", fake.LaunchCount())
	}
	if err := p.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
}

func TestPWRecordMissingBinary(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	p := NewPWRecord(PWConfig{Target: "mic"})
	err := p.Start(context.Background())
	if err == nil {
		t.Fatal("Start debía fallar sin pw-record instalado")
	}
	if !strings.Contains(err.Error(), "pw-record") {
		t.Fatalf("error poco claro: %v", err)
	}
	if err := p.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
}

func TestPWRecordCancelAndClose(t *testing.T) {
	logger, _ := testLogger()

	ctx, cancel := context.WithCancel(context.Background())
	fake := &fakeCommand{mode: "fixed", env: []string{"GO_CAPTURE_HELPER_BLOCKS=1"}}
	p := NewPWRecord(PWConfig{Target: "mic", Logger: logger})
	p.cmdFunc = fake.command
	if err := p.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}
	buf := make([]int16, audio.BlockSamples)
	if _, err := p.Read(buf); err != nil {
		t.Fatalf("lectura inicial: %v", err)
	}
	cancel()
	start := time.Now()
	if _, err := p.Read(buf); !errors.Is(err, context.Canceled) {
		t.Fatalf("Read tras cancelar = %v, se esperaba context.Canceled", err)
	}
	if elapsed := time.Since(start); elapsed > 200*time.Millisecond {
		t.Fatalf("Read tardó %v tras cancelar", elapsed)
	}
	if err := p.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	fake2 := &fakeCommand{mode: "fixed", env: []string{"GO_CAPTURE_HELPER_BLOCKS=1"}}
	p2 := NewPWRecord(PWConfig{Target: "mic", Logger: logger})
	p2.cmdFunc = fake2.command
	if err := p2.Start(context.Background()); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if _, err := p2.Read(buf); err != nil {
		t.Fatalf("lectura inicial: %v", err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := p2.Read(buf)
		done <- err
	}()
	time.Sleep(20 * time.Millisecond)
	start = time.Now()
	if err := p2.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	select {
	case err := <-done:
		if !errors.Is(err, ErrClosed) {
			t.Fatalf("Read al cerrar = %v, se esperaba ErrClosed", err)
		}
	case <-time.After(time.Second):
		t.Fatal("Read no volvió al cerrar")
	}
	if elapsed := time.Since(start); elapsed > 800*time.Millisecond {
		t.Fatalf("Close tardó %v", elapsed)
	}
	if _, err := p2.Read(buf); !errors.Is(err, ErrClosed) {
		t.Fatalf("Read tras Close = %v, se esperaba ErrClosed", err)
	}
}
