package vad

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/pablocuestagarcia/sidetone/internal/audio"
)

// audiosReales son los audios de prueba del repositorio.
var audiosReales = []string{
	"es-01", "es-02", "es-03", "es-04",
	"en-01", "en-02", "en-03",
	"llamada-yo", "llamada-ellos",
}

// TestAudiosRealesSegmentan comprueba que los audios de prueba se parten en frases.
// Los audios de FLEURS son de voz muy estable: el segmentador tiene que distinguirlos
// del ruido de fondo constante.
func TestAudiosRealesSegmentan(t *testing.T) {
	for _, nombre := range audiosReales {
		t.Run(nombre, func(t *testing.T) {
			pcm := leerAudioReal(t, nombre)
			s := New(DefaultConfig())
			for i := 0; i < len(pcm); i += audio.BlockSamples {
				s.Write(pcm[i:min(i+audio.BlockSamples, len(pcm))])
			}
			s.Close()

			var frases []Segmento
			for seg := range s.Segments() {
				frases = append(frases, seg)
			}
			for i, f := range frases {
				t.Logf("%s: frase %d: %s-%s", nombre, i+1,
					audio.SamplesToDuration(f.Inicio), audio.SamplesToDuration(f.Fin))
			}
			if len(frases) == 0 {
				t.Errorf("%s no ha producido ninguna frase", nombre)
			}
		})
	}
}

// TestAudioRealNiveles muestra los niveles por bloque de un audio real, para ajustar los
// valores del segmentador.
func TestAudioRealNiveles(t *testing.T) {
	for _, nombre := range []string{"es-01", "llamada-yo"} {
		pcm := leerAudioReal(t, nombre)
		var minimo, maximo float64 = 999, -999
		var voz bool
		for i := 0; i < len(pcm); i += audio.BlockSamples {
			nivel := audio.RMSdBFS(pcm[i:min(i+audio.BlockSamples, len(pcm))])
			minimo, maximo = min(minimo, nivel), max(maximo, nivel)
			if nivel > -50 {
				voz = true
			}
		}
		t.Logf("%s: niveles de %.1f a %.1f dBFS, hay voz: %v", nombre, minimo, maximo, voz)
	}
}

// TestAudioRealSilencio comprueba que el silencio de la llamada simulada no se confunde
// con voz.
func TestAudioRealSilencio(t *testing.T) {
	pcm := leerAudioReal(t, "llamada-yo")
	// Entre turnos hay 900 ms de silencio.
	ini := audio.DurationToSamples(12 * time.Second)
	fin := ini + audio.DurationToSamples(800*time.Millisecond)
	silencio := pcm[ini:fin]
	nivel := audio.RMSdBFS(silencio)
	t.Logf("nivel del silencio entre turnos: %.1f dBFS", nivel)
	if nivel > -60 {
		t.Errorf("el silencio entre turnos tiene nivel %.1f dBFS, se esperaba menos de -60", nivel)
	}
}

// leerAudioReal lee un audio del directorio de pruebas.
func leerAudioReal(t *testing.T, nombre string) []int16 {
	t.Helper()
	ruta := filepath.Join("..", "..", "testdata", "audio", nombre+".wav")
	pcm, err := audio.ReadWAV(ruta)
	if err != nil {
		t.Fatalf("leer %s: %v", ruta, err)
	}
	return pcm
}
