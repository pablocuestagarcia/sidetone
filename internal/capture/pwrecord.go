package capture

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/pablocuestagarcia/sidetone/internal/audio"
)

const (
	// defaultLatency es la latencia que se pide a pw-record cuando no se indica otra. El
	// valor por defecto del programa son 100 ms, demasiado alto para bloques de 20 ms.
	defaultLatency = 20 * time.Millisecond
	// startupWait es lo que se espera a que pw-record entregue el primer bloque.
	startupWait = 2 * time.Second
	// driftEvery es el intervalo entre comparaciones del reloj de muestras y el de pared.
	driftEvery = 10 * time.Second
	// driftLimit es la diferencia a partir de la cual se corrige o se avisa.
	driftLimit = 100 * time.Millisecond
	// maxRestarts es el número máximo de veces que se relanza pw-record.
	maxRestarts = 5
	// defaultRestartBackoff es la espera antes del primer relanzamiento; se duplica en
	// cada intento hasta maxRestartBackoff.
	defaultRestartBackoff = 100 * time.Millisecond
	maxRestartBackoff     = 2 * time.Second
	// samplePeriod es la duración exacta de una muestra a 16 kHz (62,5 µs), usada para
	// convertir tensa sin desbordar al multiplicar muestras por segundos.
	samplePeriod = time.Second / audio.SampleRate
)

// PWConfig configura la fuente que lanza pw-record.
type PWConfig struct {
	// Target es el node.name del dispositivo. Vacío o "default" se resuelven al arrancar
	// con wpctl y se fija para toda la captura.
	Target string
	// Sink indica que se captura el monitor de una salida (canal «ellos») en vez de una
	// fuente de entrada.
	Sink bool
	// Latency es la latencia que se pide a pw-record. Si es cero se usan 20 ms.
	Latency time.Duration
	// Logger recibe la salida de error de pw-record y los avisos de deriva. Si es nil se
	// usa slog.Default.
	Logger *slog.Logger
	// Clock es el reloj para las marcas de tiempo y la vigilancia de deriva. Si es nil se
	// usa time.Now.
	Clock func() time.Time
}

// PWRecord es una Source que captura audio lanzando un proceso pw-record.
type PWRecord struct {
	cfg    PWConfig
	logger *slog.Logger
	now    func() time.Time

	startupWait    time.Duration
	driftEvery     time.Duration
	driftLimit     time.Duration
	restartBackoff time.Duration
	// cmdFunc permite sustituir la construcción del proceso en las pruebas. En producción
	// es nil y se usa exec.CommandContext con el binario pw-record.
	cmdFunc func(context.Context, string, ...string) *exec.Cmd

	mu        sync.Mutex
	started   bool
	running   bool
	closed    bool
	device    string
	parentCtx context.Context
	ctx       context.Context
	cancel    context.CancelFunc
	terminal  error

	readyCh   chan error
	readyOnce sync.Once
	doneCh    chan struct{}
	closedCh  chan struct{}
	closeOnce sync.Once

	// Cola de muestras pendientes de entregar a Read. Se guardan todas las muestras
	// recibidas y el silencio insertado para que el reloj de muestras no se rompa.
	queue     []int16
	head      int
	wake      chan struct{}
	produced  int64 // muestras encoladas (reales e insertadas)
	inserted  int64 // muestras de silencio insertadas
	restarts  int
	startedAt time.Time
	lastDrift time.Time
	// driftInserted son las muestras de silencio insertadas por deriva y
	// driftSurplus las que sobraron y no se descartaron.
	driftInserted int64
	driftSurplus  int64
}

// NewPWRecord crea una fuente pw-record. No arranca el proceso hasta llamar a Start.
func NewPWRecord(cfg PWConfig) *PWRecord {
	if cfg.Latency <= 0 {
		cfg.Latency = defaultLatency
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	if cfg.Clock == nil {
		cfg.Clock = time.Now
	}
	return &PWRecord{
		cfg:            cfg,
		logger:         cfg.Logger,
		now:            cfg.Clock,
		startupWait:    startupWait,
		driftEvery:     driftEvery,
		driftLimit:     driftLimit,
		restartBackoff: defaultRestartBackoff,
		readyCh:        make(chan error, 1),
		doneCh:         make(chan struct{}),
		closedCh:       make(chan struct{}),
		wake:           make(chan struct{}, 1),
	}
}

// PWRecordArgs construye las opciones con las que se lanza pw-record. Es una función
// pura para poder comparar la orden exacta en las pruebas.
func PWRecordArgs(target string, sink bool, latency time.Duration) []string {
	if latency <= 0 {
		latency = defaultLatency
	}
	args := []string{"--target", target}
	if sink {
		args = append(args, "-P", "{ stream.capture.sink = true }")
	}
	args = append(args,
		"--latency", latency.String(),
		"--rate", strconv.Itoa(audio.SampleRate),
		"--channels", strconv.Itoa(audio.Channels),
		"--format", "s16",
		"--raw",
		"-",
	)
	return args
}

// Start resuelve el dispositivo si hace falta, lanza pw-record y espera al primer bloque
// de audio. Si no llega en 2 s devuelve un error que indica las causas probables.
func (p *PWRecord) Start(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return ErrClosed
	}
	if p.started {
		p.mu.Unlock()
		return errors.New("capture: la captura ya está arrancada")
	}
	p.started = true
	p.mu.Unlock()

	target, err := resolveTarget(ctx, p.cfg.Target, p.cfg.Sink)
	if err != nil {
		p.finish(err)
		return err
	}
	if err := ctx.Err(); err != nil {
		p.finish(err)
		return err
	}
	if p.cmdFunc == nil {
		if _, err := exec.LookPath("pw-record"); err != nil {
			werr := fmt.Errorf("capture: no se encuentra pw-record (instala PipeWire): %w", err)
			p.finish(werr)
			return werr
		}
	}

	runCtx, cancel := context.WithCancel(ctx)
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		cancel()
		return ErrClosed
	}
	p.device = target
	p.parentCtx = ctx
	p.ctx = runCtx
	p.cancel = cancel
	p.running = true
	p.mu.Unlock()

	go p.run()
	if err := <-p.readyCh; err != nil {
		// El proceso de supervisión termina al fallar el arranque; se espera para no dejar
		// goroutines ni procesos vivos.
		<-p.doneCh
		return err
	}
	return nil
}

// Read llena buf con muestras de audio. Primero sirve lo que ya hay encolado y, si hace
// falta, espera a que llegue más. El final del proceso cuando ya no quedan relanzamientos
// se comunica con io.EOF.
func (p *PWRecord) Read(buf []int16) (int, error) {
	p.mu.Lock()
	started := p.started
	closed := p.closed
	parentCtx := p.parentCtx
	terminal := p.terminal
	p.mu.Unlock()

	if !started {
		return 0, errors.New("capture: la fuente no está arrancada")
	}
	if closed {
		return 0, ErrClosed
	}
	if parentCtx == nil {
		if terminal != nil {
			return 0, terminal
		}
		return 0, errors.New("capture: la fuente no está arrancada")
	}
	if err := parentCtx.Err(); err != nil {
		return 0, err
	}
	if len(buf) == 0 {
		return 0, nil
	}

	got := 0
	for got < len(buf) {
		p.mu.Lock()
		if p.closed {
			p.mu.Unlock()
			return got, ErrClosed
		}
		if n := p.takeLocked(buf[got:]); n > 0 {
			p.mu.Unlock()
			got += n
			continue
		}
		term := p.terminal
		p.mu.Unlock()
		if term != nil {
			return got, term
		}
		if err := parentCtx.Err(); err != nil {
			return got, err
		}
		select {
		case <-p.wake:
		case <-p.closedCh:
			return got, ErrClosed
		case <-parentCtx.Done():
			return got, parentCtx.Err()
		}
	}
	return got, nil
}

// StartedAt devuelve la hora en que se recibió el primer bloque de audio.
func (p *PWRecord) StartedAt() time.Time {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.startedAt
}

// Device devuelve el node.name que se está usando como objetivo.
func (p *PWRecord) Device() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.device
}

// InsertedSilence devuelve el silencio total insertado por deriva del reloj y por los
// huecos de los relanzamientos.
func (p *PWRecord) InsertedSilence() time.Duration {
	p.mu.Lock()
	defer p.mu.Unlock()
	return durationFromSamples(p.inserted)
}

// Restarts devuelve cuántas veces se ha relanzado pw-record.
func (p *PWRecord) Restarts() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.restarts
}

// Close detiene pw-record y espera a que termine la supervisión. Se puede llamar varias
// veces.
func (p *PWRecord) Close() error {
	p.closeOnce.Do(func() {
		p.mu.Lock()
		p.closed = true
		cancel := p.cancel
		running := p.running
		p.mu.Unlock()
		close(p.closedCh)
		if cancel != nil {
			cancel()
		}
		if running {
			<-p.doneCh
		}
	})
	return nil
}

func (p *PWRecord) run() {
	defer close(p.doneCh)
	defer p.signalReady(errors.New("capture: pw-record terminó durante el arranque"))

	ticker := time.NewTicker(p.driftEvery)
	defer ticker.Stop()

	target := p.Device()
	var (
		everStarted bool
		pendingGap  bool
		lastExit    time.Time
	)

outer:
	for {
		if err := p.ctx.Err(); err != nil {
			p.finish(err)
			p.signalReady(err)
			return
		}
		proc, err := p.launch(p.ctx, target)
		if err != nil {
			if ctxErr := p.ctx.Err(); ctxErr != nil {
				err = ctxErr
			}
			p.finish(err)
			p.signalReady(err)
			return
		}

		gotFirst := false
		firstTimer := time.NewTimer(p.startupWait)
		for {
			select {
			case <-p.ctx.Done():
				firstTimer.Stop()
				proc.cancel()
				drainProcess(proc)
				err := p.ctx.Err()
				p.finish(err)
				p.signalReady(err)
				return
			case <-firstTimer.C:
				proc.cancel()
				drainProcess(proc)
				if !everStarted {
					err := fmt.Errorf("capture: pw-record no entregó audio en %s (¿dispositivo %q inexistente o PipeWire parado?)", p.startupWait, target)
					p.finish(err)
					p.signalReady(err)
					return
				}
				if p.Restarts() >= maxRestarts {
					p.logger.Warn("pw-record agotó los relanzamientos", "relanzamientos", p.Restarts())
					p.finish(io.EOF)
					return
				}
				lastExit = p.now()
				restarts := p.addRestart()
				p.logger.Warn("pw-record no entregó audio tras relanzarse; se volverá a lanzar", "relanzamientos", restarts)
				if !p.waitBackoff(ticker, p.backoffFor(restarts)) {
					err := p.ctx.Err()
					p.finish(err)
					p.signalReady(err)
					return
				}
				pendingGap = true
				continue outer
			case <-ticker.C:
				p.checkDrift()
			case ev := <-proc.events:
				if len(ev.pcm) > 0 {
					if !gotFirst {
						gotFirst = true
						firstTimer.Stop()
						if !everStarted {
							everStarted = true
							now := p.now()
							p.mu.Lock()
							p.startedAt = now
							p.lastDrift = now
							p.mu.Unlock()
							p.signalReady(nil)
						}
						if pendingGap {
							gap := p.now().Sub(lastExit)
							if gap > 0 {
								p.appendSilence(gap)
								p.logger.Info("hueco de pw-record rellenado con silencio", "silencio_ms", gap.Milliseconds(), "relanzamientos", p.Restarts())
							}
							pendingGap = false
						}
					}
					p.appendReal(ev.pcm)
					p.checkDrift()
				}
				if ev.err != nil {
					firstTimer.Stop()
					if ctxErr := p.ctx.Err(); ctxErr != nil {
						p.finish(ctxErr)
						p.signalReady(ctxErr)
						return
					}
					if !everStarted {
						err := fmt.Errorf("capture: pw-record terminó antes de entregar audio: %w", ev.err)
						if line := proc.stderr.LastLine(); line != "" {
							err = fmt.Errorf("capture: pw-record terminó antes de entregar audio: %w (%s)", ev.err, line)
						}
						p.finish(err)
						p.signalReady(err)
						return
					}
					p.logger.Warn("pw-record terminó de forma inesperada", "error", ev.err, "ultima_linea", proc.stderr.LastLine())
					if p.Restarts() >= maxRestarts {
						p.logger.Warn("pw-record agotó los relanzamientos", "relanzamientos", p.Restarts())
						p.finish(io.EOF)
						return
					}
					lastExit = p.now()
					restarts := p.addRestart()
					if !p.waitBackoff(ticker, p.backoffFor(restarts)) {
						err := p.ctx.Err()
						p.finish(err)
						p.signalReady(err)
						return
					}
					pendingGap = true
					continue outer
				}
			}
		}
	}
}

func (p *PWRecord) addRestart() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.restarts++
	return p.restarts
}

func (p *PWRecord) backoffFor(restart int) time.Duration {
	d := p.restartBackoff
	for i := 1; i < restart && d < maxRestartBackoff; i++ {
		d *= 2
	}
	if d > maxRestartBackoff {
		d = maxRestartBackoff
	}
	return d
}

func (p *PWRecord) waitBackoff(ticker *time.Ticker, d time.Duration) bool {
	if d <= 0 {
		return p.ctx.Err() == nil
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	for {
		select {
		case <-p.ctx.Done():
			return false
		case <-ticker.C:
			p.checkDrift()
		case <-timer.C:
			return true
		}
	}
}

func (p *PWRecord) signalReady(err error) {
	p.readyOnce.Do(func() {
		p.readyCh <- err
	})
}

func (p *PWRecord) finish(err error) {
	p.mu.Lock()
	if p.terminal == nil {
		p.terminal = err
	}
	p.notifyLocked()
	p.mu.Unlock()
}

func (p *PWRecord) notifyLocked() {
	select {
	case p.wake <- struct{}{}:
	default:
	}
}

func (p *PWRecord) appendReal(pcm []int16) {
	p.mu.Lock()
	p.appendLocked(pcm)
	p.mu.Unlock()
}

func (p *PWRecord) appendSilence(d time.Duration) {
	n := samplesFromDuration(d)
	if n <= 0 {
		return
	}
	p.mu.Lock()
	p.appendSilenceLocked(n)
	p.mu.Unlock()
}

func (p *PWRecord) appendLocked(pcm []int16) {
	if len(pcm) == 0 {
		return
	}
	if p.head > 0 && p.head >= len(p.queue)/2 {
		p.queue = append(p.queue[:0], p.queue[p.head:]...)
		p.head = 0
	}
	p.queue = append(p.queue, pcm...)
	p.produced += int64(len(pcm))
	p.notifyLocked()
}

func (p *PWRecord) appendSilenceLocked(n int64) {
	if n <= 0 {
		return
	}
	zeros := make([]int16, int(n))
	p.appendLocked(zeros)
	p.inserted += n
}

func (p *PWRecord) takeLocked(dst []int16) int {
	if p.head >= len(p.queue) {
		return 0
	}
	n := copy(dst, p.queue[p.head:])
	p.head += n
	if p.head == len(p.queue) {
		p.queue = p.queue[:0]
		p.head = 0
	} else if p.head >= len(p.queue)/2 {
		p.queue = append(p.queue[:0], p.queue[p.head:]...)
		p.head = 0
	}
	return n
}

// checkDrift compara las muestras encoladas con el tiempo transcurrido desde StartedAt.
// Si faltan más de driftLimit inserta ese silencio para no retrasar el reloj de muestras;
// si sobran solo lo anota, porque descartar audio sería peor.
func (p *PWRecord) checkDrift() {
	now := p.now()
	p.mu.Lock()
	if p.startedAt.IsZero() || now.Sub(p.lastDrift) < p.driftEvery {
		p.mu.Unlock()
		return
	}
	p.lastDrift = now
	expected := samplesFromDuration(now.Sub(p.startedAt))
	missing := expected - p.produced
	limit := samplesFromDuration(p.driftLimit)
	var insertedOrSurplus int64
	inserted := false
	switch {
	case missing > limit:
		p.appendSilenceLocked(missing)
		insertedOrSurplus = missing
		inserted = true
		p.driftInserted += missing
	case missing < -limit:
		insertedOrSurplus = -missing
		p.driftSurplus += -missing
	}
	p.mu.Unlock()
	if inserted {
		p.logger.Warn("deriva de captura: faltan muestras, se inserta silencio", "faltan_ms", durationFromSamples(insertedOrSurplus).Milliseconds())
	} else if insertedOrSurplus > 0 {
		p.logger.Info("deriva de captura: sobran muestras; no se descarta audio", "sobran_ms", durationFromSamples(insertedOrSurplus).Milliseconds())
	}
}

// stderrWriter pasa línea a línea la salida de error de pw-record al registro y guarda la
// última línea para incluirla en el error de arranque.
type stderrWriter struct {
	logger *slog.Logger
	mu     sync.Mutex
	buf    []byte
	last   string
}

func (w *stderrWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	w.buf = append(w.buf, p...)
	var lines []string
	for {
		i := bytes.IndexByte(w.buf, '\n')
		if i < 0 {
			break
		}
		line := strings.TrimRight(string(w.buf[:i]), "\r")
		w.buf = w.buf[i+1:]
		if line != "" {
			w.last = line
			lines = append(lines, line)
		}
	}
	if len(w.buf) > 4096 {
		n := copy(w.buf, w.buf[len(w.buf)-4096:])
		w.buf = w.buf[:n]
	}
	w.mu.Unlock()
	for _, line := range lines {
		w.logger.Warn("salida de error de pw-record", "linea", line)
	}
	return len(p), nil
}

func (w *stderrWriter) Close() {
	w.mu.Lock()
	rest := strings.TrimSpace(string(w.buf))
	w.buf = nil
	if rest != "" {
		w.last = rest
	}
	w.mu.Unlock()
	if rest != "" {
		w.logger.Warn("salida de error de pw-record", "linea", rest)
	}
}

func (w *stderrWriter) LastLine() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.last
}

type procEvent struct {
	pcm []int16
	err error
}

type process struct {
	cancel context.CancelFunc
	events chan procEvent
	stderr *stderrWriter
}

// launch arranca una instancia de pw-record y deja una goroutine leyendo su salida. El
// proceso recibe SIGTERM al cancelar el contexto; WaitDelay lo mata si no termina.
func (p *PWRecord) launch(ctx context.Context, target string) (*process, error) {
	procCtx, cancel := context.WithCancel(ctx)
	args := PWRecordArgs(target, p.cfg.Sink, p.cfg.Latency)
	var cmd *exec.Cmd
	if p.cmdFunc != nil {
		cmd = p.cmdFunc(procCtx, "pw-record", args...)
	} else {
		cmd = exec.CommandContext(procCtx, "pw-record", args...)
	}
	if cmd == nil {
		cancel()
		return nil, errors.New("capture: no se pudo crear el proceso pw-record")
	}
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		if err := cmd.Process.Signal(syscall.SIGTERM); err != nil && !errors.Is(err, os.ErrProcessDone) {
			return err
		}
		return nil
	}
	cmd.WaitDelay = time.Second
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		cancel()
		return nil, fmt.Errorf("capture: tubería de salida de pw-record: %w", err)
	}
	stderr := &stderrWriter{logger: p.logger}
	cmd.Stderr = stderr
	if err := cmd.Start(); err != nil {
		cancel()
		return nil, fmt.Errorf("capture: arrancar pw-record: %w", err)
	}
	events := make(chan procEvent, 8)
	go func() {
		readErr := readRawPCM(stdout, events)
		// Wait solo se puede llamar cuando ya se ha leído toda la salida estándar.
		waitErr := cmd.Wait()
		stderr.Close()
		if waitErr == nil {
			waitErr = readErr
		}
		events <- procEvent{err: waitErr}
	}()
	return &process{cancel: cancel, events: events, stderr: stderr}, nil
}

// drainProcess consume los eventos de un proceso hasta que termina; se usa cuando se
// cancela el proceso para que la goroutine que lo lee no quede bloqueada.
func drainProcess(proc *process) {
	timer := time.NewTimer(2 * time.Second)
	defer timer.Stop()
	for {
		select {
		case ev := <-proc.events:
			if ev.err != nil {
				return
			}
		case <-timer.C:
			return
		}
	}
}

func readRawPCM(r io.Reader, events chan<- procEvent) error {
	buf := make([]byte, 4096)
	var carry [1]byte
	hasCarry := false
	for {
		n, err := r.Read(buf)
		if n > 0 {
			var data []byte
			if hasCarry {
				data = make([]byte, 0, n+1)
				data = append(data, carry[0])
				data = append(data, buf[:n]...)
			} else {
				data = buf[:n]
			}
			if len(data)%2 != 0 {
				carry[0] = data[len(data)-1]
				hasCarry = true
				data = data[:len(data)-1]
			} else {
				hasCarry = false
			}
			if len(data) > 0 {
				pcm, decErr := audio.DecodePCM(data)
				if decErr != nil {
					return decErr
				}
				events <- procEvent{pcm: pcm}
			}
		}
		if err != nil {
			return err
		}
	}
}

func samplesFromDuration(d time.Duration) int64 {
	return int64(d / samplePeriod)
}

func durationFromSamples(n int64) time.Duration {
	return time.Duration(n) * samplePeriod
}

func resolveTarget(ctx context.Context, target string, sink bool) (string, error) {
	t := strings.TrimSpace(target)
	if t != "" && t != "default" {
		return t, nil
	}
	if sink {
		return DefaultSink(ctx)
	}
	return DefaultSource(ctx)
}

var _ Source = (*PWRecord)(nil)
