package terminal

import (
	"fmt"
	"io"
	"math"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/pablocuestagarcia/sidetone/internal/engine"
	"github.com/pablocuestagarcia/sidetone/internal/timeline"
)

// Secuencias ANSI con las que se pinta la zona viva y se dan colores a los canales.
const (
	resetColor   = "\x1b[0m"
	colorYo      = "\x1b[36m"
	colorEllos   = "\x1b[35m"
	colorDim     = "\x1b[2m"
	hideCursor   = "\x1b[?25l"
	showCursor   = "\x1b[?25h"
	borrarLinea  = "\r\x1b[2K"
	intervaloMax = 100 * time.Millisecond // 10 Hz como mucho
	nivelMudoDB  = -60.0
	tiempoMudo   = 30 * time.Second
	anchoDefecto = 80
)

// Options configura la salida del terminal.
type Options struct {
	// Inicio es la hora de inicio de la llamada (t0); las líneas muestran Inicio + Start.
	Inicio time.Time
	// Motor es el nombre del motor, para la barra de estado.
	Motor string
	// Color activa los colores por canal; con Color falso no se emite ninguna secuencia
	// de color.
	Color bool
	// Live activa la zona viva del pie; con Live falso solo se imprimen las líneas finales.
	Live bool
	// Width devuelve el ancho de la ventana; nil usa 80.
	Width func() int
	// Now es el reloj con el que se limita la frecuencia de repintado; nil usa time.Now.
	Now func() time.Time
}

// Sink imprime las intervenciones de la llamada en el terminal.
type Sink struct {
	mu  sync.Mutex
	w   io.Writer
	o   Options
	now func() time.Time

	parciales map[engine.Channel]timeline.Utterance
	estado    timeline.Status
	avisos    [2]muteState // 0: yo, 1: ellos

	// Estado del repintado de la zona viva.
	dibujadas     int // líneas de la zona viva que hay ahora mismo en pantalla
	cursorOculto  bool
	pintado       bool
	ultimoPintado time.Time
	sucio         bool
	claveEstado   statusKey
	tieneClave    bool
	err           error
}

type statusKey struct {
	ahora     time.Duration
	yo, ellos float64
	cola      time.Duration
	avisos    string
	mudoYo    bool
	mudoEllos bool
}

type muteState struct {
	sonando   bool
	bajoDesde time.Duration
	activo    bool
}

// paso actualiza la detección de canal mudo con un nivel y un instante de la llamada. Un
// canal queda mudo cuando lleva 30 s seguidos sin pasar de -60 dBFS; vuelve a la normalidad
// en cuanto el nivel sube.
func (m *muteState) paso(nivel float64, ahora time.Duration) {
	if nivel > nivelMudoDB {
		*m = muteState{}
		return
	}
	if !m.sonando {
		m.sonando = true
		m.bajoDesde = ahora
	}
	if !m.activo && ahora-m.bajoDesde >= tiempoMudo {
		m.activo = true
	}
}

// New crea un Sink que escribe en w. Los valores cero de Width y Now usan 80 posiciones
// de pantalla y time.Now.
func New(w io.Writer, o Options) *Sink {
	if o.Width == nil {
		o.Width = func() int { return anchoDefecto }
	}
	now := o.Now
	if now == nil {
		now = time.Now
	}
	return &Sink{
		w:         w,
		o:         o,
		now:       now,
		parciales: make(map[engine.Channel]timeline.Utterance),
		estado: timeline.Status{
			NivelYo:    math.Inf(-1),
			NivelEllos: math.Inf(-1),
		},
	}
}

// Update imprime las intervenciones finales en el orden en que llegan y alimenta la zona
// viva con los parciales. Los parciales no se imprimen en el historial.
func (s *Sink) Update(u timeline.Utterance) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if !u.Final {
		if !s.o.Live {
			return nil
		}
		prev, habia := s.parciales[u.Channel]
		if !habia || prev.ID != u.ID || prev.Start != u.Start || prev.Text != u.Text || prev.Err != u.Err {
			s.parciales[u.Channel] = u
			s.sucio = true
		}
		if err := s.pintarLocked(false); err != nil {
			return err
		}
		return nil
	}

	// El final sustituye al parcial de su misma intervención.
	for canal, p := range s.parciales {
		if p.ID == u.ID {
			delete(s.parciales, canal)
		}
	}
	linea := s.lineaIntervencion(u, s.ancho(), false)
	if !s.o.Live {
		return s.escribirLocked(linea + "\n")
	}

	// Con la zona viva activa hay que borrarla antes de escribir la línea final, que queda
	// en el historial, y volver a pintarla debajo.
	var b strings.Builder
	s.anadirBorrado(&b)
	b.WriteString(linea)
	b.WriteString("\n")
	s.anadirZona(&b, s.lineasVivas())
	s.sucio = false
	if err := s.escribirLocked(b.String()); err != nil {
		return err
	}
	s.ultimoPintado = s.now()
	s.pintado = true
	return nil
}

// Status actualiza la barra de estado. El orquestador lo llama a 10 Hz; el repintado se
// limita a esa frecuencia y se omite si nada ha cambiado.
func (s *Sink) Status(st timeline.Status) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.o.Live {
		return
	}

	cp := st
	cp.Avisos = append([]string(nil), st.Avisos...)
	if math.IsNaN(cp.NivelYo) {
		cp.NivelYo = math.Inf(-1)
	}
	if math.IsNaN(cp.NivelEllos) {
		cp.NivelEllos = math.Inf(-1)
	}
	s.avisos[0].paso(cp.NivelYo, cp.Ahora)
	s.avisos[1].paso(cp.NivelEllos, cp.Ahora)
	s.estado = cp

	clave := statusKey{
		ahora:     cp.Ahora,
		yo:        cp.NivelYo,
		ellos:     cp.NivelEllos,
		cola:      cp.Cola,
		avisos:    strings.Join(cp.Avisos, "\x00"),
		mudoYo:    s.avisos[0].activo,
		mudoEllos: s.avisos[1].activo,
	}
	if !s.tieneClave || clave != s.claveEstado {
		s.claveEstado = clave
		s.tieneClave = true
		s.sucio = true
	}
	if err := s.pintarLocked(false); err != nil {
		return
	}
}

// Close borra la zona viva y vuelve a mostrar el cursor.
func (s *Sink) Close(summary timeline.Summary) error {
	_ = summary
	s.mu.Lock()
	defer s.mu.Unlock()
	var b strings.Builder
	if s.o.Live {
		s.anadirBorrado(&b)
		if s.cursorOculto {
			b.WriteString(showCursor)
			s.cursorOculto = false
		}
	}
	if b.Len() > 0 {
		if err := s.escribirLocked(b.String()); err != nil {
			return err
		}
	}
	return s.err
}

// Restore deja el terminal limpio: quita colores y vuelve a mostrar el cursor. Conviene
// llamarlo con defer, también cuando el programa termina por un pánico.
func Restore(w io.Writer) {
	_, _ = io.WriteString(w, resetColor+showCursor)
}

// pintarLocked repinta la zona viva si está sucia y ha pasado el intervalo mínimo. Se
// llama con el mutex tomado.
func (s *Sink) pintarLocked(forzar bool) error {
	if !s.o.Live {
		return nil
	}
	if !s.sucio && !forzar {
		return nil
	}
	ahora := s.now()
	if !forzar && s.pintado && ahora.Sub(s.ultimoPintado) < intervaloMax {
		return nil
	}
	var b strings.Builder
	s.anadirBorrado(&b)
	s.anadirZona(&b, s.lineasVivas())
	s.sucio = false
	if err := s.escribirLocked(b.String()); err != nil {
		return err
	}
	s.ultimoPintado = ahora
	s.pintado = true
	return nil
}

// anadirBorrado mueve el cursor al principio de la zona viva, borra sus líneas y lo deja
// en la primera de ellas.
func (s *Sink) anadirBorrado(b *strings.Builder) {
	if s.dibujadas == 0 {
		return
	}
	fmt.Fprintf(b, "\x1b[%dA", s.dibujadas)
	for i := 0; i < s.dibujadas; i++ {
		b.WriteString(borrarLinea)
		if i < s.dibujadas-1 {
			b.WriteString("\x1b[1B")
		}
	}
	if s.dibujadas > 1 {
		fmt.Fprintf(b, "\x1b[%dA", s.dibujadas-1)
	}
	s.dibujadas = 0
}

// anadirZona escribe las líneas de la zona viva desde la posición actual del cursor.
func (s *Sink) anadirZona(b *strings.Builder, lineas []string) {
	if len(lineas) == 0 {
		return
	}
	if !s.cursorOculto {
		b.WriteString(hideCursor)
		s.cursorOculto = true
	}
	for _, l := range lineas {
		b.WriteString(borrarLinea)
		b.WriteString(l)
		b.WriteByte('\n')
	}
	s.dibujadas = len(lineas)
}

// lineasVivas devuelve las líneas de la zona viva: los parciales en curso y la barra de
// estado.
func (s *Sink) lineasVivas() []string {
	ancho := s.ancho()
	lineas := make([]string, 0, 3)
	for _, canal := range []engine.Channel{engine.Yo, engine.Ellos} {
		if u, ok := s.parciales[canal]; ok && textoLinea(u.Text) != "" {
			lineas = append(lineas, s.lineaIntervencion(u, ancho, true))
		}
	}
	lineas = append(lineas, s.lineaEstado(ancho))
	return lineas
}

// lineaEstado compone la barra de estado con el tiempo, el motor, los niveles, la cola,
// los avisos y la ayuda para colgar.
func (s *Sink) lineaEstado(ancho int) string {
	st := s.estado
	var b strings.Builder
	b.WriteString(" ● ")
	b.WriteString(formatoReloj(st.Ahora))
	b.WriteString("  ")
	b.WriteString(textoLinea(s.o.Motor))
	b.WriteString("  yo ")
	b.WriteString(barras(st.NivelYo))
	b.WriteString("  ellos ")
	b.WriteString(barras(st.NivelEllos))
	b.WriteString("  cola ")
	b.WriteString(formatoCola(st.Cola))
	for _, aviso := range st.Avisos {
		if aviso = textoLinea(aviso); aviso != "" {
			b.WriteString("  ")
			b.WriteString(aviso)
		}
	}
	if s.avisos[0].activo && !slices.Contains(st.Avisos, "canal yo mudo") {
		b.WriteString("  canal yo mudo")
	}
	if s.avisos[1].activo && !slices.Contains(st.Avisos, "canal ellos mudo") {
		b.WriteString("  canal ellos mudo")
	}
	b.WriteString("  Ctrl+C para colgar")
	return recortar(b.String(), ancho)
}

type part struct {
	text  string
	style string
}

// lineaIntervencion compone una línea de intervención, final o parcial, recortada al ancho
// indicado. Los parciales van en gris; las finales llevan el color de su canal.
func (s *Sink) lineaIntervencion(u timeline.Utterance, ancho int, parcial bool) string {
	texto := textoLinea(u.Text)
	if u.Err != "" {
		texto = fmt.Sprintf("(sin transcribir, %d s)", segundos(u.End-u.Start))
	}
	canal := string(u.Channel)
	relleno := 7 - utf8.RuneCountInString(canal)
	if relleno < 0 {
		relleno = 0
	}
	prefijo := " " + reloj(s.o.Inicio, u.Start) + "  "
	pad := strings.Repeat(" ", relleno)
	if parcial {
		return pintar([]part{{text: prefijo + canal + pad + texto, style: colorDim}}, ancho, s.o.Color)
	}
	estilo := ""
	switch u.Channel {
	case engine.Yo:
		estilo = colorYo
	case engine.Ellos:
		estilo = colorEllos
	}
	partes := []part{
		{text: prefijo},
		{text: canal, style: estilo},
		{text: pad + texto},
	}
	return pintar(partes, ancho, s.o.Color)
}

// pintar compone las partes de una línea recortando por posiciones de pantalla y aplicando
// los estilos solo si está activo el color.
func pintar(partes []part, ancho int, color bool) string {
	var b strings.Builder
	usadas := 0
	for _, p := range partes {
		if usadas >= ancho {
			// Aun así puede quedar alguna marca de ancho cero al principio de la parte.
			if anchoRune(firstRune(p.text)) != 0 || p.text == "" {
				break
			}
		}
		var vis strings.Builder
		for _, r := range p.text {
			w := anchoRune(r)
			if w > 0 && usadas+w > ancho {
				break
			}
			vis.WriteRune(r)
			usadas += w
		}
		if vis.Len() == 0 {
			continue
		}
		if color && p.style != "" {
			b.WriteString(p.style)
		}
		b.WriteString(vis.String())
		if color && p.style != "" {
			b.WriteString(resetColor)
		}
	}
	return b.String()
}

func firstRune(s string) rune {
	for _, r := range s {
		return r
	}
	return 0
}

// ancho consulta el ancho actual de la ventana.
func (s *Sink) ancho() int {
	ancho := anchoDefecto
	if s.o.Width != nil {
		ancho = s.o.Width()
	}
	if ancho <= 0 {
		ancho = anchoDefecto
	}
	return ancho
}

func textoLinea(s string) string {
	s = strings.ReplaceAll(s, "\r\n", " ")
	s = strings.ReplaceAll(s, "\n", " ")
	s = strings.ReplaceAll(s, "\r", " ")
	return strings.TrimSpace(s)
}

func reloj(inicio time.Time, d time.Duration) string {
	return inicio.Add(d).Format("15:04:05")
}

func segundos(d time.Duration) int {
	if d <= 0 {
		return 0
	}
	return int(math.Round(d.Seconds()))
}

func formatoReloj(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	horas := d / time.Hour
	minutos := (d % time.Hour) / time.Minute
	segs := (d % time.Minute) / time.Second
	return fmt.Sprintf("%02d:%02d:%02d", horas, minutos, segs)
}

func formatoCola(d time.Duration) string {
	if d <= 0 {
		return "0"
	}
	// Décimas de segundo, sin ceros innecesarios, para que la barra sea compacta.
	decimas := math.Round(d.Seconds() * 10)
	return strconv.FormatFloat(decimas/10, 'f', -1, 64) + " s"
}

// barras convierte un nivel en dBFS en cinco barras: por debajo de -60 dBFS no se pinta
// ninguna y a partir de 0 dBFS están todas.
func barras(nivel float64) string {
	n := 0
	if !math.IsNaN(nivel) {
		switch {
		case nivel >= 0:
			n = 5
		case nivel > nivelMudoDB:
			n = int(math.Ceil((nivel - nivelMudoDB) / 12))
		}
	}
	n = max(0, min(5, n))
	return strings.Repeat("▮", n) + strings.Repeat("▯", 5-n)
}

func (s *Sink) escribirLocked(str string) error {
	if str == "" {
		return nil
	}
	n, err := io.WriteString(s.w, str)
	if err == nil && n != len(str) {
		err = io.ErrShortWrite
	}
	if err != nil && s.err == nil {
		s.err = err
	}
	return err
}
