package capture

import (
	"context"
	"errors"
	"time"
)

// ErrClosed es el error que devuelve Read cuando la fuente se ha cerrado con Close.
var ErrClosed = errors.New("capture: fuente cerrada")

// Source entrega audio PCM de 16 bits, mono, a 16 kHz.
type Source interface {
	// Start arranca la captura. La hora de la primera muestra queda en StartedAt.
	Start(ctx context.Context) error
	// Read bloquea hasta llenar buf por completo o hasta que la fuente termine. Solo
	// devuelve menos muestras de las pedidas junto con un error. Al agotarse la fuente
	// devuelve io.EOF; si se cancela el contexto o se llama a Close, devuelve el error del
	// contexto o ErrClosed sin quedarse bloqueado.
	Read(buf []int16) (int, error)
	// StartedAt es la hora de la primera muestra entregada.
	StartedAt() time.Time
	// Close detiene la fuente y libera sus recursos. Se puede llamar más de una vez.
	Close() error
}
