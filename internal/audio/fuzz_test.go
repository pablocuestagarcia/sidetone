package audio

import (
	"os"
	"path/filepath"
	"testing"
)

// FuzzReadWAV comprueba que el lector no entra en pánico con ficheros arbitrarios y que,
// cuando acepta un fichero, nunca devuelve más muestras de las que caben en él.
func FuzzReadWAV(f *testing.F) {
	f.Add(EncodeWAV([]int16{1, 2, 3}))
	f.Add(EncodeWAV(nil))
	f.Add([]byte("RIFF\x24\x00\x00\x00WAVEfmt "))
	f.Add([]byte{})
	f.Fuzz(func(t *testing.T, b []byte) {
		path := filepath.Join(t.TempDir(), "fuzz.wav")
		if err := os.WriteFile(path, b, 0o600); err != nil {
			t.Fatal(err)
		}
		pcm, err := ReadWAV(path)
		if err != nil {
			return
		}
		if len(pcm)*BytesPerSample > len(b) {
			t.Fatalf("se han leído %d muestras de un fichero de %d bytes", len(pcm), len(b))
		}
		_ = Repair(path)
	})
}
