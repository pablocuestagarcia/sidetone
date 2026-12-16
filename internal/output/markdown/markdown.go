package markdown

import (
	"fmt"
	"math"
	"strings"
	"time"
	"unicode"

	"github.com/pablocuestagarcia/sidetone/internal/timeline"
)

// Render devuelve el Markdown completo de una llamada: cabecera con propiedades, título y
// un párrafo por intervención. Es una función pura y determinista: ordena y une las
// intervenciones con timeline.Merge y no modifica us.
func Render(us []timeline.Utterance, s timeline.Summary) []byte {
	var b strings.Builder

	b.WriteString("---\n")
	b.WriteString("type: llamada\n")
	fmt.Fprintf(&b, "inicio: %s\n", s.Inicio.Format(time.RFC3339))
	if !s.Fin.IsZero() {
		fmt.Fprintf(&b, "fin: %s\n", s.Fin.Format(time.RFC3339))
		fmt.Fprintf(&b, "duracion: %q\n", formatoDuracion(s.Duracion()))
	}
	fmt.Fprintf(&b, "titulo: %s\n", yamlScalar(s.Titulo))
	fmt.Fprintf(&b, "motor: %s\n", yamlScalar(s.Motor))
	fmt.Fprintf(&b, "idioma: %s\n", yamlScalar(s.Idioma))
	if !s.Fin.IsZero() {
		fmt.Fprintf(&b, "hablantes: %d\n", s.Hablantes)
	}
	b.WriteString("---\n\n")

	titulo := "Llamada " + s.Inicio.Format("2006-01-02 15:04")
	if t := strings.TrimSpace(s.Titulo); t != "" {
		titulo += " — " + t
	}
	b.WriteString("# ")
	b.WriteString(titulo)
	b.WriteString("\n")

	for _, u := range timeline.Merge(us) {
		b.WriteString("\n")
		b.WriteString("**[")
		b.WriteString(reloj(s.Inicio, u.Start))
		b.WriteString("] ")
		b.WriteString(timeline.Label(u, s.Hablantes))
		b.WriteString(":** ")
		if u.Err != "" {
			fmt.Fprintf(&b, "_(sin transcribir, %d s; se puede recuperar con «sidetone retranscribir»)_", segundos(u.End-u.Start))
		} else {
			b.WriteString(strings.TrimSpace(u.Text))
		}
		b.WriteString("\n")
	}

	return []byte(b.String())
}

// reloj devuelve la hora de reloj de un instante de la llamada, en la zona de inicio.
func reloj(inicio time.Time, d time.Duration) string {
	return inicio.Add(d).Format("15:04:05")
}

// segundos redondea una duración a segundos, sin bajar de cero.
func segundos(d time.Duration) int {
	if d <= 0 {
		return 0
	}
	return int(math.Round(d.Seconds()))
}

// formatoDuracion convierte una duración en «HH:MM:SS». Si pasa de 99 horas, las horas
// ocupan tantas cifras como hagan falta.
func formatoDuracion(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	horas := d / time.Hour
	minutos := (d % time.Hour) / time.Minute
	segs := (d % time.Minute) / time.Second
	return fmt.Sprintf("%02d:%02d:%02d", horas, minutos, segs)
}

// yamlScalar devuelve un escalar YAML válido para el texto dado. Deja los textos sencillos
// sin entrecomillar —como en el ejemplo del plan— y entrecomilla lo que podría confundir
// al analizador YAML: cadenas vacías, palabras reservadas, números, signos de puntuación
// con significado en YAML o espacios al principio o al final.
func yamlScalar(s string) string {
	if plainSeguro(s) {
		return s
	}
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch r {
		case '\\':
			b.WriteString("\\\\")
		case '"':
			b.WriteString(`\"`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		default:
			if r < 0x20 || r == 0x7f {
				fmt.Fprintf(&b, `\u%04X`, r)
			} else {
				b.WriteRune(r)
			}
		}
	}
	b.WriteByte('"')
	return b.String()
}

// plainSeguro indica si un texto se puede escribir sin comillas en YAML sin cambiar su
// valor ni romper la estructura. Es deliberadamente conservador: ante la duda, se
// entrecomilla.
func plainSeguro(s string) bool {
	if s == "" {
		return false
	}
	runas := []rune(s)
	// La primera letra obligatoria evita confundir números, fechas o indicadores YAML; el
	// último carácter no puede ser un espacio porque YAML lo recorta.
	if !unicode.IsLetter(runas[0]) || runas[len(runas)-1] == ' ' {
		return false
	}
	for _, r := range runas[1:] {
		permitido := unicode.IsLetter(r) || unicode.IsDigit(r) || r == ' ' || r == '-' || r == '_' || r == '.'
		if !permitido {
			return false
		}
	}
	switch strings.ToLower(s) {
	case "true", "false", "yes", "no", "on", "off", "null", "~":
		return false
	}
	return true
}
