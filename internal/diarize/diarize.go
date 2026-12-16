// Package diarize reparte el canal de «ellos» entre hablantes al colgar la llamada.
//
// Es una interfaz aparte del motor a propósito: se puede transcribir en vivo con un motor
// y diarizar la grabación con otro. Lo que se decide aquí es qué turno corresponde a cada
// hablante; el nombre de los hablantes en la salida lo pone la línea de tiempo.
package diarize

import (
	"context"
	"time"
)

// Turn es un turno de un hablante dentro de un audio.
type Turn struct {
	// Speaker es el índice del hablante. Los índices son por orden de aparición y
	// empiezan en 1.
	Speaker int
	// Start es el inicio del turno dentro del audio.
	Start time.Duration
	// End es el final del turno dentro del audio.
	End time.Duration
	// Text es el texto dicho en el turno; puede estar vacío si el diarizador solo da
	// tiempos.
	Text string
}

// Diarizer reparte un audio entre hablantes.
type Diarizer interface {
	// Diarize devuelve los turnos del audio en orden de inicio. El idioma es "es", "en"
	// o "" si el diarizador lo detecta.
	Diarize(ctx context.Context, wavPath, language string) ([]Turn, error)
}
