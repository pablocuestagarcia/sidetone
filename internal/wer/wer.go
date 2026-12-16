// Package wer calcula la tasa de error por palabras (WER) entre un texto de referencia y
// una transcripción. La usan las pruebas de los motores y la comparativa.
package wer

import (
	"strings"
	"unicode"
)

// Normalize devuelve las palabras de un texto en la forma en la que se comparan: en
// minúsculas, sin puntuación y con los espacios colapsados. Los guiones separan palabras;
// los demás signos se quitan sin dejar espacio («¿Qué?» da «qué»). Devuelve nil si el texto
// no tiene ninguna palabra.
func Normalize(s string) []string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		switch {
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			b.WriteRune(r)
		case r == '-' || r == '‐' || r == '–' || r == '—':
			b.WriteRune(' ')
		case unicode.IsSpace(r):
			b.WriteRune(' ')
		}
	}
	palabras := strings.Fields(b.String())
	if len(palabras) == 0 {
		return nil
	}
	return palabras
}

// Counts son los recuentos de la distancia de edición entre la referencia y la hipótesis.
type Counts struct {
	// Substitutions son las palabras sustituidas.
	Substitutions int
	// Deletions son las palabras de la referencia que faltan en la hipótesis.
	Deletions int
	// Insertions son las palabras de la hipótesis que sobran.
	Insertions int
	// Reference es el número de palabras de la referencia.
	Reference int
}

// Errors devuelve el total de errores.
func (c Counts) Errors() int {
	return c.Substitutions + c.Deletions + c.Insertions
}

// Rate devuelve la tasa de error por palabras: errores entre palabras de referencia, en
// tanto por uno. Con la referencia vacía devuelve 0 si la hipótesis también lo está y 1 si
// no.
func (c Counts) Rate() float64 {
	if c.Reference == 0 {
		if c.Insertions == 0 {
			return 0
		}
		return 1
	}
	return float64(c.Errors()) / float64(c.Reference)
}

const (
	igual       uint8 = iota // la palabra coincide
	sustitucion              // una palabra de la referencia se cambia por otra
	borrado                  // una palabra de la referencia no está en la hipótesis
	insercion                // una palabra de la hipótesis no está en la referencia
)

// Distance calcula las sustituciones, borrados e inserciones que hacen falta para pasar de
// la referencia a la hipótesis, con la distancia de Levenshtein entre palabras.
func Distance(ref, hyp []string) Counts {
	n, m := len(ref), len(hyp)
	// ops guarda, para cada celda, la operación con la que se llegó a ella; los costes
	// solo necesitan las dos filas anteriores.
	ops := make([]uint8, (n+1)*(m+1))
	prev := make([]int, m+1)
	curr := make([]int, m+1)
	for j := 0; j <= m; j++ {
		prev[j] = j
		ops[j] = insercion
	}
	for i := 1; i <= n; i++ {
		curr[0] = i
		ops[i*(m+1)] = borrado
		for j := 1; j <= m; j++ {
			cost := 1
			op := sustitucion
			if ref[i-1] == hyp[j-1] {
				cost, op = 0, igual
			}
			// En caso de empate se prefiere la operación de la diagonal, luego el borrado
			// y por último la inserción, para que los recuentos sean deterministas.
			mejor := prev[j-1] + cost
			if d := prev[j] + 1; d < mejor {
				mejor, op = d, borrado
			}
			if d := curr[j-1] + 1; d < mejor {
				mejor, op = d, insercion
			}
			curr[j] = mejor
			ops[i*(m+1)+j] = op
		}
		prev, curr = curr, prev
	}

	c := Counts{Reference: n}
	for i, j := n, m; i > 0 || j > 0; {
		switch ops[i*(m+1)+j] {
		case igual:
			i--
			j--
		case sustitucion:
			c.Substitutions++
			i--
			j--
		case borrado:
			c.Deletions++
			i--
		default:
			c.Insertions++
			j--
		}
	}
	return c
}

// Rate devuelve la tasa de error por palabras entre dos textos, en tanto por uno.
func Rate(ref, hyp string) float64 {
	return Distance(Normalize(ref), Normalize(hyp)).Rate()
}
