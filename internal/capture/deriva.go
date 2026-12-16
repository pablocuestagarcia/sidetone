package capture

// DerivaInfo son los datos de la deriva entre el reloj de muestras y el reloj de pared de
// una fuente de captura.
type DerivaInfo struct {
	// InsertadoMS es el silencio que se ha insertado para no retrasar el reloj.
	InsertadoMS int64
	// SobranteMS es el audio que sobraba y no se ha descartado.
	SobranteMS int64
}

// Deriva es la interfaz opcional que implementan las fuentes que pueden decir cuánto
// relleno han hecho para alinear su reloj de muestras con el de la llamada.
//
// Es opcional a propósito: no rompe capture.Source, que no tiene por qué saber nada de
// esto. El orquestador la consulta al cerrar la llamada.
type Deriva interface {
	// Deriva devuelve los datos de la deriva acumulada.
	Deriva() DerivaInfo
}

// Deriva devuelve los datos de la deriva acumulada de la fuente.
func (p *PWRecord) Deriva() DerivaInfo {
	p.mu.Lock()
	defer p.mu.Unlock()
	return DerivaInfo{
		InsertadoMS: durationFromSamples(p.driftInserted).Milliseconds(),
		SobranteMS:  durationFromSamples(p.driftSurplus).Milliseconds(),
	}
}
