package audio

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"time"
)

const (
	wavHeaderSize  = 44
	formatPCM      = 1
	headerFixEvery = 30 * time.Second
	// maxDataBytes es el mayor tamaño de datos que cabe en un WAV clásico: el tamaño total
	// del RIFF tampoco puede pasar de 4 GB.
	maxDataBytes = int64(math.MaxUint32) - 36
)

// wavHeader construye la cabecera de un WAV PCM de 16 bits a 16 kHz con el número de canales
// y el tamaño de los datos dados.
func wavHeader(dataBytes uint32, channels int) []byte {
	h := make([]byte, wavHeaderSize)
	copy(h[0:], "RIFF")
	binary.LittleEndian.PutUint32(h[4:], 36+dataBytes)
	copy(h[8:], "WAVE")
	copy(h[12:], "fmt ")
	binary.LittleEndian.PutUint32(h[16:], 16)
	binary.LittleEndian.PutUint16(h[20:], formatPCM)
	binary.LittleEndian.PutUint16(h[22:], uint16(channels))
	binary.LittleEndian.PutUint32(h[24:], SampleRate)
	binary.LittleEndian.PutUint32(h[28:], SampleRate*uint32(channels)*BytesPerSample)
	binary.LittleEndian.PutUint16(h[32:], uint16(channels*BytesPerSample))
	binary.LittleEndian.PutUint16(h[34:], BitsPerSample)
	copy(h[36:], "data")
	binary.LittleEndian.PutUint32(h[40:], dataBytes)
	return h
}

// parseWAV examina los trozos del fichero y devuelve dónde empiezan los datos y qué tamaño
// declara la cabecera. No lee las muestras. Valida que el formato sea PCM de 16 bits, mono
// y a 16 kHz.
func parseWAV(f *os.File, size int64) (dataStart int64, dataBytes uint32, err error) {
	var head [12]byte
	if _, err := f.ReadAt(head[:], 0); err != nil {
		return 0, 0, fmt.Errorf("no se puede leer la cabecera: %w", err)
	}
	if string(head[0:4]) != "RIFF" || string(head[8:12]) != "WAVE" {
		return 0, 0, errors.New("no es un fichero WAV (falta RIFF o WAVE)")
	}
	var (
		pos     int64 = 12
		fmtSeen bool
		hdr     [8]byte
	)
	for pos+8 <= size {
		if _, err := f.ReadAt(hdr[:], pos); err != nil {
			return 0, 0, fmt.Errorf("no se puede leer el trozo en la posición %d: %w", pos, err)
		}
		id := string(hdr[0:4])
		chunkSize := int64(binary.LittleEndian.Uint32(hdr[4:8]))
		body := pos + 8
		switch id {
		case "fmt ":
			if chunkSize < 16 {
				return 0, 0, errors.New("el trozo fmt es demasiado corto")
			}
			var b [16]byte
			if _, err := f.ReadAt(b[:], body); err != nil {
				return 0, 0, fmt.Errorf("no se puede leer el trozo fmt: %w", err)
			}
			tag := binary.LittleEndian.Uint16(b[0:2])
			channels := binary.LittleEndian.Uint16(b[2:4])
			rate := binary.LittleEndian.Uint32(b[4:8])
			blockAlign := binary.LittleEndian.Uint16(b[12:14])
			bits := binary.LittleEndian.Uint16(b[14:16])
			if tag != formatPCM {
				return 0, 0, fmt.Errorf("formato %d, solo se admite PCM sin comprimir (%d)", tag, formatPCM)
			}
			if channels != Channels {
				return 0, 0, fmt.Errorf("tiene %d canales, se espera %d (mono)", channels, Channels)
			}
			if rate != SampleRate {
				return 0, 0, fmt.Errorf("frecuencia %d Hz, se espera %d Hz", rate, SampleRate)
			}
			if bits != BitsPerSample {
				return 0, 0, fmt.Errorf("%d bits por muestra, se esperan %d", bits, BitsPerSample)
			}
			if blockAlign != Channels*BytesPerSample {
				return 0, 0, fmt.Errorf("alineación de bloque %d, se espera %d", blockAlign, Channels*BytesPerSample)
			}
			fmtSeen = true
		case "data":
			if !fmtSeen {
				return 0, 0, errors.New("el trozo de datos va antes que el de formato")
			}
			return body, uint32(chunkSize), nil
		}
		pos = body + chunkSize
		if chunkSize%2 != 0 {
			pos++
		}
	}
	return 0, 0, errors.New("el fichero no tiene trozo de datos")
}

// Writer escribe muestras en un fichero WAV mono. La cabecera se escribe con tamaño
// provisional y se corrige al cerrar y, mientras tanto, cada 30 s. Un cierre brusco deja
// como mucho los últimos 30 s sin declarar, y se recuperan con Repair.
type Writer struct {
	f       *os.File
	samples int64
	lastFix time.Time
	now     func() time.Time
	closed  bool
}

// NewWriter crea el fichero y escribe su cabecera provisional.
func NewWriter(path string) (*Writer, error) {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return nil, fmt.Errorf("audio: crear %s: %w", path, err)
	}
	if _, err := f.Write(wavHeader(0, Channels)); err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("audio: escribir la cabecera de %s: %w", path, err)
	}
	w := &Writer{f: f, now: time.Now}
	w.lastFix = w.now()
	return w, nil
}

// Write añade muestras al fichero.
func (w *Writer) Write(pcm []int16) error {
	if w.closed {
		return errors.New("audio: el escritor está cerrado")
	}
	if len(pcm) == 0 {
		return nil
	}
	if (w.samples+int64(len(pcm)))*BytesPerSample > maxDataBytes {
		return errors.New("audio: el fichero superaría los 4 GB que admite el WAV")
	}
	if _, err := w.f.Write(EncodePCM(pcm)); err != nil {
		return fmt.Errorf("audio: escribir muestras: %w", err)
	}
	w.samples += int64(len(pcm))
	if w.now().Sub(w.lastFix) >= headerFixEvery {
		return w.Sync()
	}
	return nil
}

// WriteSilence añade n muestras de silencio.
func (w *Writer) WriteSilence(n int) error {
	const trozo = SampleRate
	for n > 0 {
		c := n
		if c > trozo {
			c = trozo
		}
		if err := w.Write(make([]int16, c)); err != nil {
			return err
		}
		n -= c
	}
	return nil
}

// Samples devuelve el número de muestras escritas hasta ahora.
func (w *Writer) Samples() int64 {
	return w.samples
}

// Sync corrige la cabecera con las muestras escritas hasta ahora y las lleva a disco.
func (w *Writer) Sync() error {
	if w.closed {
		return errors.New("audio: el escritor está cerrado")
	}
	if _, err := w.f.WriteAt(wavHeader(uint32(w.samples*BytesPerSample), Channels), 0); err != nil {
		return fmt.Errorf("audio: corregir la cabecera: %w", err)
	}
	if err := w.f.Sync(); err != nil {
		return fmt.Errorf("audio: sincronizar el fichero: %w", err)
	}
	w.lastFix = w.now()
	return nil
}

// Close corrige la cabecera, sincroniza y cierra el fichero. Llamarlo dos veces no falla.
func (w *Writer) Close() error {
	if w.closed {
		return nil
	}
	err := w.Sync()
	w.closed = true
	if cerr := w.f.Close(); err == nil && cerr != nil {
		err = fmt.Errorf("audio: cerrar el fichero: %w", cerr)
	}
	return err
}

// Reader lee muestras de un fichero WAV de PCM de 16 bits, mono, a 16 kHz.
//
// El lector valida el formato pero ignora el tamaño de datos que declara la cabecera y lee
// hasta el final del fichero: así un fichero sin cerrar se lee entero aunque la cabecera
// esté desfasada.
type Reader struct {
	f         *os.File
	remaining int64
	buf       []byte
}

// Open abre el fichero y comprueba que su formato sea el que usa el programa.
func Open(path string) (*Reader, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("audio: abrir %s: %w", path, err)
	}
	info, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("audio: leer el tamaño de %s: %w", path, err)
	}
	start, _, err := parseWAV(f, info.Size())
	if err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("audio: %s: %w", path, err)
	}
	if _, err := f.Seek(start, io.SeekStart); err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("audio: situarse en los datos de %s: %w", path, err)
	}
	return &Reader{f: f, remaining: (info.Size() - start) / BytesPerSample}, nil
}

// Read llena pcm con muestras del fichero. Devuelve io.EOF cuando no quedan más.
func (r *Reader) Read(pcm []int16) (int, error) {
	if r.remaining <= 0 {
		return 0, io.EOF
	}
	want := len(pcm)
	if int64(want) > r.remaining {
		want = int(r.remaining)
	}
	need := want * BytesPerSample
	if cap(r.buf) < need {
		r.buf = make([]byte, need)
	}
	b := r.buf[:need]
	n, err := io.ReadFull(r.f, b)
	samples := n / BytesPerSample
	for i := 0; i < samples; i++ {
		pcm[i] = int16(binary.LittleEndian.Uint16(b[2*i:]))
	}
	r.remaining -= int64(samples)
	switch {
	case err == nil:
		return samples, nil
	case errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF):
		// El fichero es más corto de lo que parecía: se devuelve lo que hay y la próxima
		// lectura termina.
		r.remaining = 0
		if samples > 0 {
			return samples, nil
		}
		return 0, io.EOF
	default:
		return samples, fmt.Errorf("audio: leer muestras: %w", err)
	}
}

// Close cierra el fichero.
func (r *Reader) Close() error {
	return r.f.Close()
}

// Duracion devuelve la duración del audio que queda en el fichero, calculada con el
// tamaño real de los datos y no con lo que diga la cabecera: un WAV sin cerrar se mide
// igual.
func (r *Reader) Duracion() time.Duration {
	return time.Duration(r.remaining) * time.Second / SampleRate
}

// ReadWAV lee todas las muestras de un fichero WAV.
func ReadWAV(path string) ([]int16, error) {
	r, err := Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = r.Close() }()
	var pcm []int16
	buf := make([]int16, SampleRate)
	for {
		n, err := r.Read(buf)
		pcm = append(pcm, buf[:n]...)
		if err != nil {
			if errors.Is(err, io.EOF) {
				return pcm, nil
			}
			return nil, err
		}
	}
}

// EncodeWAV envuelve unas muestras en un WAV mono completo, en memoria. Lo usa el motor
// Parakeet para enviar cada frase al servidor.
func EncodeWAV(pcm []int16) []byte {
	data := EncodePCM(pcm)
	b := make([]byte, 0, wavHeaderSize+len(data))
	b = append(b, wavHeader(uint32(len(data)), Channels)...)
	return append(b, data...)
}

// WriteWAV escribe un WAV completo con uno o dos canales de la misma longitud (en estéreo,
// el primer canal va a la izquierda y el segundo a la derecha). Lo escribe en un fichero
// temporal y lo renombra, de modo que nunca queda a medias.
func WriteWAV(path string, channels ...[]int16) error {
	if len(channels) == 0 || len(channels) > 2 {
		return errors.New("audio: WriteWAV admite uno o dos canales")
	}
	n := len(channels[0])
	for _, c := range channels[1:] {
		if len(c) != n {
			return errors.New("audio: los canales tienen longitudes distintas")
		}
	}
	if int64(n)*int64(len(channels))*BytesPerSample > maxDataBytes {
		return errors.New("audio: el fichero superaría los 4 GB que admite el WAV")
	}
	data := make([]byte, 0, n*len(channels)*BytesPerSample)
	for i := 0; i < n; i++ {
		for _, c := range channels {
			data = binary.LittleEndian.AppendUint16(data, uint16(c[i]))
		}
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".wav-*")
	if err != nil {
		return fmt.Errorf("audio: crear el temporal en %s: %w", filepath.Dir(path), err)
	}
	name := tmp.Name()
	_, err = tmp.Write(wavHeader(uint32(len(data)), len(channels)))
	if err == nil {
		_, err = tmp.Write(data)
	}
	if err == nil {
		err = tmp.Sync()
	}
	if cerr := tmp.Close(); err == nil && cerr != nil {
		err = cerr
	}
	if err != nil {
		_ = os.Remove(name)
		return fmt.Errorf("audio: escribir %s: %w", path, err)
	}
	if err := os.Rename(name, path); err != nil {
		_ = os.Remove(name)
		return fmt.Errorf("audio: renombrar a %s: %w", path, err)
	}
	return nil
}

// Repair recalcula los tamaños de la cabecera de un WAV a partir del tamaño real del
// fichero. Sirve para recuperar un fichero que quedó sin cerrar, por ejemplo tras un kill -9.
func Repair(path string) error {
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return fmt.Errorf("audio: abrir %s: %w", path, err)
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		return fmt.Errorf("audio: leer el tamaño de %s: %w", path, err)
	}
	start, _, err := parseWAV(f, info.Size())
	if err != nil {
		return fmt.Errorf("audio: %s: %w", path, err)
	}
	actual := info.Size() - start
	actual -= actual % BytesPerSample
	if actual > maxDataBytes {
		return fmt.Errorf("audio: %s tiene más de 4 GB de datos, que no caben en un WAV", path)
	}
	if _, err := f.WriteAt(wavHeader(uint32(actual), Channels), 0); err != nil {
		return fmt.Errorf("audio: corregir la cabecera de %s: %w", path, err)
	}
	if err := f.Sync(); err != nil {
		return fmt.Errorf("audio: sincronizar %s: %w", path, err)
	}
	return nil
}
