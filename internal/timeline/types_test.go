package timeline

import (
	"testing"
	"time"

	"github.com/pablocuestagarcia/sidetone/internal/engine"
)

func u(id string, ch engine.Channel, speaker int, start, end time.Duration, text string) Utterance {
	return Utterance{ID: id, Channel: ch, Speaker: speaker, Start: start, End: end, Text: text, Final: true}
}

func TestLabel(t *testing.T) {
	casos := []struct {
		nombre string
		u      Utterance
		total  int
		quiero string
	}{
		{"yo sin diarizar", u("1", engine.Yo, -1, 0, time.Second, ""), 0, "Yo"},
		{"yo con diarización", u("1", engine.Yo, -1, 0, time.Second, ""), 3, "Yo"},
		{"ellos sin diarizar", u("1", engine.Ellos, -1, 0, time.Second, ""), 0, "Ellos"},
		{"ellos con un solo hablante", u("1", engine.Ellos, 1, 0, time.Second, ""), 1, "Ellos"},
		{"ellos 1", u("1", engine.Ellos, 1, 0, time.Second, ""), 2, "Ellos 1"},
		{"ellos 2", u("2", engine.Ellos, 2, 0, time.Second, ""), 2, "Ellos 2"},
		{"hablante 0", u("2", engine.Ellos, 0, 0, time.Second, ""), 2, "Ellos"},
	}
	for _, c := range casos {
		if got := Label(c.u, c.total); got != c.quiero {
			t.Errorf("%s: Label = %q, se esperaba %q", c.nombre, got, c.quiero)
		}
	}
}

func TestSummaryDuracion(t *testing.T) {
	inicio := time.Date(2026, 12, 15, 10, 32, 5, 0, time.FixedZone("CET", 3600))
	casos := []struct {
		nombre string
		s      Summary
		quiero time.Duration
	}{
		{"en curso", Summary{Inicio: inicio}, 0},
		{"fin anterior al inicio", Summary{Inicio: inicio, Fin: inicio.Add(-time.Minute)}, 0},
		{"terminada", Summary{Inicio: inicio, Fin: inicio.Add(42*time.Minute + 10*time.Second)}, 42*time.Minute + 10*time.Second},
	}
	for _, c := range casos {
		if got := c.s.Duracion(); got != c.quiero {
			t.Errorf("%s: Duracion = %v, se esperaba %v", c.nombre, got, c.quiero)
		}
	}
}
