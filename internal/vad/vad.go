// Package vad detecta voz por energía y corta el audio continuo en frases por las pausas.
//
// El segmentador recibe audio PCM de 16 kHz mono en bloques de cualquier tamaño, lo trocea
// internamente en bloques de 20 ms y entrega cada frase cerrada por un canal, con su
// posición en muestras. Lo usa el motor Parakeet, que trabaja por frases, y el de Voxtral,
// para rotar la sesión en las pausas.
//
// Cómo decide qué es voz:
//
//  1. Los primeros AjusteInicial (200 ms por defecto) sirven para medir el suelo de ruido:
//     se toma el bloque más silencioso, sin superar el suelo inicial supuesto, y no se
//     clasifica nada. Así, si la llamada empieza con voz, no se pierde la primera frase.
//  2. El umbral se coloca MargenDB (10 dB) por encima del suelo de ruido y nunca por debajo
//     de UmbralMinimoDB (-70 dBFS). Una frase empieza cuando un bloque supera el umbral más
//     HisteresisDB (3 dB) y sigue mientras no baje del umbral.
//  3. El suelo se adapta: baja de golpe y sube despacio mientras no hay frase abierta
//     (10 dB/s) y más despacio en las pausas dentro de una frase (2 dB/s).
//  4. Si los últimos Estabilidad (2 s) de bloques están todos dentro de EstabilidadDB
//     (2 dB), la señal es ruido constante: el suelo sube hasta dejar el umbral por encima.
//     Una frase que se cierre después de esa subida y cuyos bloques estén todos dentro de
//     la banda se descarta, porque es el ruido que la provocó.
//
// El segmentador no decide qué hacer con las frases: quien lo usa vacía el canal de salida.
// Write se bloquea si ese canal está lleno.
package vad

import (
	"slices"
	"sync/atomic"
	"time"

	"github.com/pablocuestagarcia/sidetone/internal/audio"
)

// Valores por defecto de Config.
const (
	DefaultPausa          = 600 * time.Millisecond
	DefaultPrevio         = 200 * time.Millisecond
	DefaultMinimo         = 250 * time.Millisecond
	DefaultMaximo         = 20 * time.Second
	DefaultVentanaCorte   = 2 * time.Second
	DefaultAjusteInicial  = 200 * time.Millisecond
	DefaultEstabilidad    = 2 * time.Second
	DefaultMargenDB       = 10.0
	DefaultHisteresisDB   = 3.0
	DefaultSueloInicialDB = -60.0
	DefaultUmbralMinimoDB = -70.0
	DefaultEstabilidadDB  = 2.0
	DefaultCapacidad      = 16
)

const (
	// subidaSilencioDB es lo que puede subir el suelo de ruido por bloque (20 ms) cuando no
	// hay frase abierta: 10 dB/s.
	subidaSilencioDB = 0.2
	// subidaPausaDB es lo que puede subir en las pausas dentro de una frase: 2 dB/s.
	subidaPausaDB = 0.04
)

// Config son los parámetros del segmentador. Los valores a cero o negativos se sustituyen
// por los de DefaultConfig.
type Config struct {
	// Pausa es el silencio que cierra una frase.
	Pausa time.Duration
	// Previo es el audio anterior al inicio de la voz que se conserva en la frase.
	Previo time.Duration
	// Minimo es la duración de voz más corta que se entrega; lo más breve se descarta.
	Minimo time.Duration
	// Maximo es la duración a la que se corta una frase que no termina.
	Maximo time.Duration
	// VentanaCorte es la ventana final en la que se busca el punto más silencioso del
	// corte forzado.
	VentanaCorte time.Duration
	// AjusteInicial es el tiempo inicial que se dedica a medir el suelo de ruido.
	AjusteInicial time.Duration
	// Estabilidad es la ventana con la que se detecta una señal constante.
	Estabilidad time.Duration
	// MargenDB son los decibelios que el umbral se coloca por encima del suelo de ruido.
	MargenDB float64
	// HisteresisDB son los decibelios que un bloque debe superar sobre el umbral para
	// empezar una frase.
	HisteresisDB float64
	// SueloInicialDB es el suelo de ruido que se supone antes de medirlo.
	SueloInicialDB float64
	// UmbralMinimoDB es el umbral más bajo que se admite.
	UmbralMinimoDB float64
	// EstabilidadDB es la banda dentro de la cual una señal se considera constante.
	EstabilidadDB float64
	// Capacidad es el tamaño del búfer del canal de salida.
	Capacidad int

	pausa, previo, minimo, maximo, ventana int
	ajuste, estabilidad                    int
}

// DefaultConfig devuelve la configuración por defecto.
func DefaultConfig() Config {
	return Config{
		Pausa:          DefaultPausa,
		Previo:         DefaultPrevio,
		Minimo:         DefaultMinimo,
		Maximo:         DefaultMaximo,
		VentanaCorte:   DefaultVentanaCorte,
		AjusteInicial:  DefaultAjusteInicial,
		Estabilidad:    DefaultEstabilidad,
		MargenDB:       DefaultMargenDB,
		HisteresisDB:   DefaultHisteresisDB,
		SueloInicialDB: DefaultSueloInicialDB,
		UmbralMinimoDB: DefaultUmbralMinimoDB,
		EstabilidadDB:  DefaultEstabilidadDB,
		Capacidad:      DefaultCapacidad,
	}
}

func (c Config) normalizado() Config {
	def := DefaultConfig()
	if c.Pausa < audio.BlockDuration {
		c.Pausa = def.Pausa
	}
	if c.Previo <= 0 {
		c.Previo = def.Previo
	}
	if c.Minimo <= 0 {
		c.Minimo = def.Minimo
	}
	if c.Maximo < c.Pausa {
		c.Maximo = def.Maximo
	}
	if c.VentanaCorte < audio.BlockDuration {
		c.VentanaCorte = def.VentanaCorte
	}
	if c.VentanaCorte > c.Maximo {
		c.VentanaCorte = c.Maximo
	}
	if c.AjusteInicial <= 0 {
		c.AjusteInicial = def.AjusteInicial
	}
	if c.Estabilidad < audio.BlockDuration {
		c.Estabilidad = def.Estabilidad
	}
	if c.MargenDB <= 0 {
		c.MargenDB = def.MargenDB
	}
	if c.HisteresisDB <= 0 {
		c.HisteresisDB = def.HisteresisDB
	}
	if c.SueloInicialDB >= 0 {
		c.SueloInicialDB = def.SueloInicialDB
	}
	if c.UmbralMinimoDB >= 0 {
		c.UmbralMinimoDB = def.UmbralMinimoDB
	}
	if c.EstabilidadDB <= 0 {
		c.EstabilidadDB = def.EstabilidadDB
	}
	if c.Capacidad < 1 {
		c.Capacidad = def.Capacidad
	}
	c.pausa = audio.DurationToSamples(c.Pausa)
	c.previo = audio.DurationToSamples(c.Previo)
	c.minimo = audio.DurationToSamples(c.Minimo)
	c.maximo = audio.DurationToSamples(c.Maximo)
	c.ventana = audio.DurationToSamples(c.VentanaCorte)
	c.ajuste = audio.DurationToSamples(c.AjusteInicial) / audio.BlockSamples
	c.estabilidad = audio.DurationToSamples(c.Estabilidad) / audio.BlockSamples
	return c
}

// Segmento es una frase cerrada.
type Segmento struct {
	// Inicio es la muestra de la primera del segmento, relativa a la primera muestra
	// escrita en el segmentador.
	Inicio int
	// Fin es la muestra siguiente a la última del segmento.
	Fin int
	// PCM son las muestras del segmento: las de la señal entre Inicio y Fin.
	PCM []int16
}

// Duracion devuelve la duración del segmento.
func (s Segmento) Duracion() time.Duration {
	return audio.SamplesToDuration(len(s.PCM))
}

type estado int

const (
	silencio estado = iota
	voz
	pausa
)

// Segmenter corta el audio continuo en frases. No es seguro para uso concurrente, salvo
// Speaking, que se puede consultar desde otra goroutine.
type Segmenter struct {
	cfg Config
	out chan Segmento

	pendiente []int16 // muestras a la espera de completar un bloque
	pos       int     // posición de la primera muestra de pendiente
	previo    []int16 // últimas muestras anteriores a la frase en curso

	estado estado
	suelo  float64
	ajuste []float64 // niveles medidos durante el ajuste inicial

	recientes []float64 // niveles de los últimos bloques, para detectar señal constante

	fraseInicio  int
	desfase      int // muestras de previo que hay en frase antes de su primer bloque
	vozInicio    int
	vozFin       int
	pausaInicio  int
	frase        []int16
	niveles      []float64 // nivel de cada bloque de la frase
	fraseMin     float64
	fraseMax     float64
	ruidoEnFrase bool

	hablando atomic.Bool
	cerrado  bool
}

// New crea un segmentador con la configuración dada.
func New(cfg Config) *Segmenter {
	c := cfg.normalizado()
	return &Segmenter{
		cfg:       c,
		out:       make(chan Segmento, c.Capacidad),
		suelo:     c.SueloInicialDB,
		ajuste:    make([]float64, 0, c.ajuste),
		recientes: make([]float64, 0, c.estabilidad),
		previo:    make([]int16, 0, c.previo+audio.BlockSamples),
	}
}

// Write añade audio. Los bloques pueden ser de cualquier tamaño: lo que no llega a un
// bloque de 20 ms se guarda hasta tener uno completo.
func (s *Segmenter) Write(pcm []int16) {
	if s.cerrado {
		return
	}
	if len(s.pendiente) > 0 {
		n := min(audio.BlockSamples-len(s.pendiente), len(pcm))
		s.pendiente = append(s.pendiente, pcm[:n]...)
		pcm = pcm[n:]
		if len(s.pendiente) < audio.BlockSamples {
			return
		}
		s.procesaBloque(s.pendiente)
		s.pendiente = s.pendiente[:0]
	}
	for len(pcm) >= audio.BlockSamples {
		s.procesaBloque(pcm[:audio.BlockSamples])
		pcm = pcm[audio.BlockSamples:]
	}
	if len(pcm) > 0 {
		s.pendiente = append(s.pendiente[:0], pcm...)
	}
}

// Segments devuelve el canal por el que salen las frases cerradas. Se cierra con Close.
func (s *Segmenter) Segments() <-chan Segmento {
	return s.out
}

// Speaking indica si hay una frase abierta (voz o pausa).
func (s *Segmenter) Speaking() bool {
	return s.hablando.Load()
}

// Flush procesa lo que quede por debajo de un bloque y cierra la frase que esté abierta.
func (s *Segmenter) Flush() {
	if s.cerrado {
		return
	}
	if len(s.pendiente) > 0 {
		bloque := s.pendiente
		s.pendiente = nil
		s.procesaBloque(bloque)
	}
	if s.estado != silencio {
		s.cierraFrase(s.pos)
	}
	s.hablando.Store(false)
}

// Close cierra la frase que esté abierta y el canal de salida. Llamarlo dos veces no falla.
func (s *Segmenter) Close() {
	if s.cerrado {
		return
	}
	s.Flush()
	s.cerrado = true
	close(s.out)
}

func (s *Segmenter) procesaBloque(bloque []int16) {
	inicio := s.pos
	s.pos = inicio + len(bloque)
	nivel := audio.RMSdBFS(bloque)

	if len(s.ajuste) < s.cfg.ajuste {
		s.ajuste = append(s.ajuste, nivel)
		s.guardarPrevio(bloque)
		if len(s.ajuste) == s.cfg.ajuste {
			s.suelo = min(slices.Min(s.ajuste), s.cfg.SueloInicialDB)
		}
		return
	}

	s.registraNivel(nivel)
	umbral := s.umbral()
	esVoz := nivel >= umbral

	switch s.estado {
	case silencio:
		if esVoz && nivel >= umbral+s.cfg.HisteresisDB {
			s.empiezaFrase(inicio, bloque, nivel)
			return
		}
		if nivel < s.suelo+subidaSilencioDB {
			s.suelo = nivel
		} else {
			s.suelo += subidaSilencioDB
		}
		s.guardarPrevio(bloque)
	case voz:
		s.anhadeBloque(bloque, nivel)
		if esVoz {
			s.vozFin = s.pos
		} else {
			s.estado = pausa
			s.pausaInicio = inicio
			s.subeSuelo(nivel, subidaPausaDB)
		}
		s.cortaSiLlegaAlMaximo()
	case pausa:
		s.anhadeBloque(bloque, nivel)
		if esVoz {
			s.estado = voz
			s.vozFin = s.pos
		} else {
			s.subeSuelo(nivel, subidaPausaDB)
			if s.pos-s.pausaInicio >= s.cfg.pausa {
				s.cierraFrase(s.vozFin)
			}
		}
		if s.estado != silencio {
			s.cortaSiLlegaAlMaximo()
		}
	}
	s.hablando.Store(s.estado != silencio)
}

func (s *Segmenter) umbral() float64 {
	return max(s.suelo+s.cfg.MargenDB, s.cfg.UmbralMinimoDB)
}

func (s *Segmenter) subeSuelo(nivel, subida float64) {
	if nivel < s.suelo+subida {
		s.suelo = nivel
	} else {
		s.suelo += subida
	}
}

// registraNivel guarda el nivel del bloque y, si los últimos bloques están todos dentro de
// la banda de estabilidad, sube el suelo para dejar el umbral por encima de la señal.
func (s *Segmenter) registraNivel(nivel float64) {
	s.recientes = append(s.recientes, nivel)
	if len(s.recientes) > s.cfg.estabilidad {
		s.recientes = append(s.recientes[:0], s.recientes[1:]...)
	}
	if len(s.recientes) < s.cfg.estabilidad {
		return
	}
	lo, hi := s.recientes[0], s.recientes[0]
	for _, v := range s.recientes[1:] {
		lo, hi = min(lo, v), max(hi, v)
	}
	if hi-lo <= s.cfg.EstabilidadDB {
		if nuevo := hi - s.cfg.MargenDB/2; nuevo > s.suelo {
			s.suelo = nuevo
			s.ruidoEnFrase = true
		}
	}
}

func (s *Segmenter) guardarPrevio(bloque []int16) {
	s.previo = append(s.previo, bloque...)
	if n := s.cfg.previo; len(s.previo) > n {
		s.previo = append(s.previo[:0], s.previo[len(s.previo)-n:]...)
	}
}

func (s *Segmenter) empiezaFrase(inicio int, bloque []int16, nivel float64) {
	s.fraseInicio = inicio - len(s.previo)
	s.desfase = len(s.previo)
	s.frase = append(s.frase[:0], s.previo...)
	s.frase = append(s.frase, bloque...)
	s.niveles = append(s.niveles[:0], nivel)
	s.fraseMin, s.fraseMax = nivel, nivel
	s.ruidoEnFrase = false
	s.vozInicio = inicio
	s.vozFin = inicio + len(bloque)
	s.estado = voz
	s.hablando.Store(true)
}

func (s *Segmenter) anhadeBloque(bloque []int16, nivel float64) {
	s.frase = append(s.frase, bloque...)
	s.niveles = append(s.niveles, nivel)
	s.fraseMin = min(s.fraseMin, nivel)
	s.fraseMax = max(s.fraseMax, nivel)
}

// cierraFrase entrega la frase en curso, que termina en la muestra fin, y vuelve al estado
// de silencio.
func (s *Segmenter) cierraFrase(fin int) {
	n := fin - s.fraseInicio
	esRuido := s.ruidoEnFrase && s.fraseMax-s.fraseMin <= s.cfg.EstabilidadDB
	if n > 0 && s.vozFin-s.vozInicio >= s.cfg.minimo && !esRuido {
		pcm := make([]int16, n)
		copy(pcm, s.frase[:n])
		s.out <- Segmento{Inicio: s.fraseInicio, Fin: fin, PCM: pcm}
	}
	// Las muestras que vienen detrás de la frase (la pausa) pasan al búfer previo.
	resto := s.frase
	if len(resto) > s.cfg.previo {
		resto = resto[len(resto)-s.cfg.previo:]
	}
	s.previo = append(s.previo[:0], resto...)
	s.frase = s.frase[:0]
	s.niveles = s.niveles[:0]
	s.estado = silencio
}

// cortaSiLlegaAlMaximo parte la frase en curso por el bloque más silencioso de los últimos
// VentanaCorte. Lo que queda detrás del corte abre la frase siguiente.
func (s *Segmenter) cortaSiLlegaAlMaximo() {
	if s.pos-s.fraseInicio < s.cfg.maximo {
		return
	}
	v := min(s.cfg.ventana/audio.BlockSamples, len(s.niveles))
	j := len(s.niveles) - v
	for i := j + 1; i < len(s.niveles); i++ {
		if s.niveles[i] < s.niveles[j] {
			j = i
		}
	}
	corte := min(s.fraseInicio+s.desfase+(j+1)*audio.BlockSamples, s.pos)
	n := corte - s.fraseInicio
	pcm := make([]int16, n)
	copy(pcm, s.frase[:n])
	s.out <- Segmento{Inicio: s.fraseInicio, Fin: corte, PCM: pcm}

	s.frase = append(s.frase[:0], s.frase[n:]...)
	s.niveles = append(s.niveles[:0], s.niveles[j+1:]...)
	s.fraseInicio = corte
	s.desfase = 0
	s.vozInicio = corte
	s.vozFin = max(s.vozFin, corte)
	s.estado = voz
	if len(s.niveles) > 0 {
		s.fraseMin, s.fraseMax = slices.Min(s.niveles), slices.Max(s.niveles)
	} else {
		s.fraseMin, s.fraseMax = 0, 0
	}
}
