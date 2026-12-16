package record

import (
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/pablocuestagarcia/sidetone/internal/audio"
)

// maxDataBytes es el mayor tamaño de datos que cabe en un WAV clásico, el mismo límite
// que aplica internal/audio.
const maxDataBytes = int64(0xFFFFFFFF) - 36

// Repair recalcula las cabeceras de yo.wav, ellos.wav y, si existe, llamada.wav, a
// partir del tamaño real de los ficheros. Los canales en mono los repara audio.Repair;
// la mezcla estéreo se repara aquí porque audio.Repair solo admite WAV mono.
func Repair(dir string) error {
	var errs []error
	for _, ch := range []string{channelFile("yo"), channelFile("ellos")} {
		path := filepath.Join(dir, ch)
		if err := audio.Repair(path); err != nil {
			errs = append(errs, err)
		}
	}
	mix := filepath.Join(dir, mixFile)
	if _, err := os.Stat(mix); err == nil {
		if err := repairStereo(mix); err != nil {
			errs = append(errs, err)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		errs = append(errs, fmt.Errorf("record: comprobar %s: %w", mix, err))
	}
	return errors.Join(errs...)
}

// repairStereo recalcula el tamaño de los trozos RIFF y data de un WAV estéreo de
// 16 bits a 16 kHz a partir del tamaño real del fichero, sin tocar las muestras.
func repairStereo(path string) error {
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return fmt.Errorf("record: abrir %s: %w", path, err)
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		return fmt.Errorf("record: leer el tamaño de %s: %w", path, err)
	}
	size := info.Size()
	if size < 12 {
		return fmt.Errorf("record: %s es demasiado corto para ser un WAV", path)
	}
	var head [12]byte
	if _, err := f.ReadAt(head[:], 0); err != nil {
		return fmt.Errorf("record: leer la cabecera de %s: %w", path, err)
	}
	if string(head[0:4]) != "RIFF" || string(head[8:12]) != "WAVE" {
		return fmt.Errorf("record: %s no es un fichero WAV (falta RIFF o WAVE)", path)
	}
	var (
		pos     int64 = 12
		fmtSeen bool
		dataPos int64 = -1
		hdr     [8]byte
	)
	for pos+8 <= size {
		if _, err := f.ReadAt(hdr[:], pos); err != nil {
			return fmt.Errorf("record: leer el trozo de %s en %d: %w", path, pos, err)
		}
		id := string(hdr[0:4])
		chunkSize := int64(binary.LittleEndian.Uint32(hdr[4:8]))
		body := pos + 8
		switch id {
		case "fmt ":
			if chunkSize < 16 || body+16 > size {
				return fmt.Errorf("record: %s: el trozo fmt es inválido", path)
			}
			var b [16]byte
			if _, err := f.ReadAt(b[:], body); err != nil {
				return fmt.Errorf("record: leer el trozo fmt de %s: %w", path, err)
			}
			tag := binary.LittleEndian.Uint16(b[0:2])
			channels := binary.LittleEndian.Uint16(b[2:4])
			rate := binary.LittleEndian.Uint32(b[4:8])
			blockAlign := binary.LittleEndian.Uint16(b[12:14])
			bits := binary.LittleEndian.Uint16(b[14:16])
			if tag != 1 || channels != 2 || rate != audio.SampleRate || bits != audio.BitsPerSample || blockAlign != 2*audio.BytesPerSample {
				return fmt.Errorf("record: %s no es un WAV estéreo PCM de 16 bits a %d Hz", path, audio.SampleRate)
			}
			fmtSeen = true
		case "data":
			if !fmtSeen {
				return fmt.Errorf("record: %s: el trozo de datos va antes que el de formato", path)
			}
			dataPos = body
		}
		if dataPos >= 0 {
			break
		}
		pos = body + chunkSize
		if chunkSize%2 != 0 {
			pos++
		}
	}
	if dataPos < 0 || dataPos > size {
		return fmt.Errorf("record: %s no tiene trozo de datos", path)
	}
	actual := size - dataPos
	actual -= actual % (2 * audio.BytesPerSample)
	if actual > maxDataBytes {
		return fmt.Errorf("record: %s tiene más de 4 GB de datos, que no caben en un WAV", path)
	}
	// El tamaño RIFF es el del fichero hasta el final de los datos menos los 8 bytes de
	// la cabecera RIFF.
	riff := uint32(dataPos + actual - 8)
	var sizes [4]byte
	binary.LittleEndian.PutUint32(sizes[:], riff)
	if _, err := f.WriteAt(sizes[:], 4); err != nil {
		return fmt.Errorf("record: corregir la cabecera de %s: %w", path, err)
	}
	binary.LittleEndian.PutUint32(sizes[:], uint32(actual))
	if _, err := f.WriteAt(sizes[:], dataPos-4); err != nil {
		return fmt.Errorf("record: corregir la cabecera de %s: %w", path, err)
	}
	if err := f.Sync(); err != nil {
		return fmt.Errorf("record: sincronizar %s: %w", path, err)
	}
	return nil
}
