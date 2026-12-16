package audio

import (
	"math"
	"reflect"
	"testing"
	"time"
)

func TestSamplesToDuration(t *testing.T) {
	casos := []struct {
		nombre string
		n      int
		espero time.Duration
	}{
		{"cero", 0, 0},
		{"un segundo", SampleRate, time.Second},
		{"un bloque", BlockSamples, 20 * time.Millisecond},
		{"medio segundo", SampleRate / 2, 500 * time.Millisecond},
	}
	for _, c := range casos {
		t.Run(c.nombre, func(t *testing.T) {
			if got := SamplesToDuration(c.n); got != c.espero {
				t.Errorf("SamplesToDuration(%d) = %v, se esperaba %v", c.n, got, c.espero)
			}
		})
	}
}

func TestDurationToSamples(t *testing.T) {
	casos := []struct {
		nombre string
		d      time.Duration
		espero int
	}{
		{"cero", 0, 0},
		{"un segundo", time.Second, SampleRate},
		{"un bloque", 20 * time.Millisecond, BlockSamples},
		{"menos de una muestra", time.Nanosecond, 0},
		{"redondea hacia abajo", 1500*time.Millisecond + 10*time.Microsecond, 24000},
	}
	for _, c := range casos {
		t.Run(c.nombre, func(t *testing.T) {
			if got := DurationToSamples(c.d); got != c.espero {
				t.Errorf("DurationToSamples(%v) = %d, se esperaba %d", c.d, got, c.espero)
			}
		})
	}
}

func TestPCMLittleEndian(t *testing.T) {
	pcm := []int16{0, 1, -1, math.MaxInt16, math.MinInt16, 1234, -4321}
	b := EncodePCM(pcm)
	if len(b) != len(pcm)*BytesPerSample {
		t.Fatalf("EncodePCM devolvió %d bytes, se esperaban %d", len(b), len(pcm)*BytesPerSample)
	}
	if b[2] != 0x01 || b[3] != 0x00 {
		t.Errorf("1 no se codifica como 01 00: % x", b[2:4])
	}
	if b[4] != 0xff || b[5] != 0xff {
		t.Errorf("-1 no se codifica como ff ff: % x", b[4:6])
	}
	got, err := DecodePCM(b)
	if err != nil {
		t.Fatalf("DecodePCM: %v", err)
	}
	if !reflect.DeepEqual(got, pcm) {
		t.Errorf("ida y vuelta distinta: %v", got)
	}
}

func TestDecodePCMImpar(t *testing.T) {
	if _, err := DecodePCM([]byte{0x01, 0x00, 0x02}); err == nil {
		t.Error("se esperaba error con un número impar de bytes")
	}
}

func TestRMSdBFS(t *testing.T) {
	if got := RMSdBFS(Silence(BlockSamples)); got != SilenceDBFS {
		t.Errorf("silencio: %.2f dBFS, se esperaba %.2f", got, SilenceDBFS)
	}
	if got := RMSdBFS(nil); got != SilenceDBFS {
		t.Errorf("bloque vacío: %.2f dBFS, se esperaba %.2f", got, SilenceDBFS)
	}
	// Un seno a escala completa tiene RMS 1/√2: -3,01 dBFS.
	if got := RMSdBFS(Tone(SampleRate, 440, 1)); math.Abs(got-(-3.0103)) > 0.02 {
		t.Errorf("seno a escala completa: %.4f dBFS, se esperaba -3,01", got)
	}
	// Un seno cuyo RMS es -20 dBFS tiene amplitud de pico 0,1·√2.
	if got := RMSdBFS(Tone(SampleRate, 440, 0.1*math.Sqrt2)); math.Abs(got-(-20)) > 0.02 {
		t.Errorf("seno a -20 dBFS: %.4f dBFS, se esperaba -20", got)
	}
	// El nivel no depende del tamaño del bloque.
	largo := RMSdBFS(Tone(4*SampleRate, 440, 0.5))
	corto := RMSdBFS(Tone(SampleRate, 440, 0.5))
	if math.Abs(largo-corto) > 0.02 {
		t.Errorf("el nivel cambia con el tamaño del bloque: %.4f frente a %.4f", largo, corto)
	}
}

func TestGeneradores(t *testing.T) {
	if got := Silence(3); !reflect.DeepEqual(got, []int16{0, 0, 0}) {
		t.Errorf("Silence(3) = %v", got)
	}
	// 4 kHz a 16 kHz: 0, 1, 0, -1…
	tono := Tone(4, SampleRate/4, 1)
	espero := []int16{0, math.MaxInt16, 0, math.MinInt16 + 1}
	if !reflect.DeepEqual(tono, espero) {
		t.Errorf("Tone = %v, se esperaba %v", tono, espero)
	}
	a := Noise(1000, 0.5, 7)
	b := Noise(1000, 0.5, 7)
	c := Noise(1000, 0.5, 8)
	if !reflect.DeepEqual(a, b) {
		t.Error("Noise no es determinista con la misma semilla")
	}
	if reflect.DeepEqual(a, c) {
		t.Error("Noise da las mismas muestras con semillas distintas")
	}
	for _, s := range a {
		if s > 16384 || s < -16384 {
			t.Fatalf("muestra %d fuera del rango de la amplitud 0,5", s)
		}
	}
}
