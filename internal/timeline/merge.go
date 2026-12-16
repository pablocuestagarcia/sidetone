package timeline

import (
	"cmp"
	"slices"
	"strings"
	"time"

	"github.com/pablocuestagarcia/sidetone/internal/engine"
)

// MergeGap es la separación máxima entre dos intervenciones seguidas del mismo hablante
// para unirse en un solo párrafo.
const MergeGap = 2 * time.Second

// Merge agrupa las intervenciones en párrafos. Une cada par de intervenciones seguidas
// (sin ninguna otra entre medias) del mismo canal y del mismo hablante que estén a menos
// de MergeGap: el párrafo conserva la hora de inicio de la primera y la de fin de la
// última. Descarta los parciales y no une los tramos sin transcribir. No modifica la
// entrada y devuelve las intervenciones ordenadas por hora de inicio; a igual inicio, «yo»
// va antes que «ellos», y a igual canal, por ID.
func Merge(us []Utterance) []Utterance {
	finales := make([]Utterance, 0, len(us))
	for _, u := range us {
		if u.Final {
			finales = append(finales, u)
		}
	}
	slices.SortStableFunc(finales, func(a, b Utterance) int {
		if a.Start != b.Start {
			if a.Start < b.Start {
				return -1
			}
			return 1
		}
		if c := cmp.Compare(ordenCanal(a.Channel), ordenCanal(b.Channel)); c != 0 {
			return c
		}
		return strings.Compare(a.ID, b.ID)
	})

	out := make([]Utterance, 0, len(finales))
	for _, u := range finales {
		if n := len(out); n > 0 {
			last := &out[n-1]
			if une(last, u) {
				last.End = max(last.End, u.End)
				last.Text = strings.TrimSpace(last.Text + " " + u.Text)
				continue
			}
		}
		out = append(out, u)
	}
	return out
}

// ordenCanal da el orden de los canales a igual hora de inicio: «yo» antes que «ellos».
func ordenCanal(c engine.Channel) int {
	if c == engine.Yo {
		return 0
	}
	return 1
}

// une indica si b continúa el párrafo de a.
func une(a *Utterance, b Utterance) bool {
	if a.Channel != b.Channel || a.Speaker != b.Speaker {
		return false
	}
	if a.Err != "" || b.Err != "" {
		return false
	}
	return b.Start-a.End < MergeGap
}
