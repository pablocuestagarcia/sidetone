// Package audio contiene los tipos básicos de audio (PCM de 16 bits, mono, 16 kHz),
// la lectura y escritura de WAV y el cálculo de nivel.
//
// Todo el programa trabaja con un único formato: PCM de 16 bits con signo, mono, a 16 kHz
// y en orden de bytes little-endian (el que entrega pw-record en x86-64). Un bloque son
// 20 ms: 320 muestras, 640 bytes.
package audio

import (
	"encoding/binary"
	"fmt"
	"math"
	"math/rand"
	"time"
)

const (
	// SampleRate es la frecuencia de muestreo con la que trabaja todo el programa, en hercios.
	SampleRate = 16000
	// Channels es el número de canales de cada flujo (mono).
	Channels = 1
	// BitsPerSample son los bits de cada muestra.
	BitsPerSample = 16
	// BytesPerSample son los bytes de cada muestra.
	BytesPerSample = BitsPerSample / 8
	// BlockDuration es la duración de un bloque de audio.
	BlockDuration = 20 * time.Millisecond
	// BlockSamples es el número de muestras de un bloque (320).
	BlockSamples = int(SampleRate * BlockDuration / time.Second)
	// SilenceDBFS es el nivel que devuelve RMSdBFS para el silencio digital o un bloque vacío.
	SilenceDBFS = -120.0
)

// SamplesToDuration convierte un número de muestras en duración.
func SamplesToDuration(n int) time.Duration {
	return time.Duration(n) * time.Second / SampleRate
}

// DurationToSamples convierte una duración en número de muestras, redondeando hacia abajo.
func DurationToSamples(d time.Duration) int {
	return int(d * SampleRate / time.Second)
}

// DecodePCM convierte bytes little-endian en muestras. Devuelve error si el número de bytes
// es impar.
func DecodePCM(b []byte) ([]int16, error) {
	if len(b)%BytesPerSample != 0 {
		return nil, fmt.Errorf("audio: %d bytes no son un número entero de muestras de 16 bits", len(b))
	}
	pcm := make([]int16, len(b)/BytesPerSample)
	for i := range pcm {
		pcm[i] = int16(binary.LittleEndian.Uint16(b[2*i:]))
	}
	return pcm, nil
}

// EncodePCM convierte muestras en bytes little-endian.
func EncodePCM(pcm []int16) []byte {
	b := make([]byte, len(pcm)*BytesPerSample)
	for i, s := range pcm {
		binary.LittleEndian.PutUint16(b[2*i:], uint16(s))
	}
	return b
}

// RMSdBFS devuelve el nivel RMS de un bloque en dBFS. La referencia es la escala completa
// de una muestra: una onda cuadrada a escala completa da 0 dBFS y un seno a escala completa
// da -3,01 dBFS. El silencio digital y los bloques vacíos devuelven SilenceDBFS.
func RMSdBFS(pcm []int16) float64 {
	if len(pcm) == 0 {
		return SilenceDBFS
	}
	var sum float64
	for _, s := range pcm {
		v := float64(s)
		sum += v * v
	}
	rms := math.Sqrt(sum/float64(len(pcm))) / math.MaxInt16
	if rms == 0 {
		return SilenceDBFS
	}
	return 20 * math.Log10(rms)
}

// Silence devuelve n muestras de silencio digital.
func Silence(n int) []int16 {
	return make([]int16, n)
}

// Tone devuelve n muestras de un seno de freqHz con la amplitud dada (1 = escala completa).
func Tone(n int, freqHz, amplitude float64) []int16 {
	pcm := make([]int16, n)
	for i := range pcm {
		pcm[i] = int16(math.Round(amplitude * math.MaxInt16 * math.Sin(2*math.Pi*freqHz*float64(i)/SampleRate)))
	}
	return pcm
}

// Noise devuelve n muestras de ruido uniforme en [-amplitude, amplitude] (1 = escala
// completa). Es determinista: la misma semilla da siempre las mismas muestras.
func Noise(n int, amplitude float64, seed int64) []int16 {
	r := rand.New(rand.NewSource(seed))
	pcm := make([]int16, n)
	for i := range pcm {
		pcm[i] = int16(math.Round(amplitude * math.MaxInt16 * (2*r.Float64() - 1)))
	}
	return pcm
}
