package wer

import (
	"math"
	"reflect"
	"testing"
)

func TestNormalize(t *testing.T) {
	casos := []struct {
		texto  string
		quiero []string
	}{
		{"Hola, ¿se me oye bien?", []string{"hola", "se", "me", "oye", "bien"}},
		{"  MÚLTIPLES   espacios\ny saltos ", []string{"múltiples", "espacios", "y", "saltos"}},
		{"don't", []string{"dont"}},
		{"well-known", []string{"well", "known"}},
		{"«comillas» y —rayas—", []string{"comillas", "y", "rayas"}},
		{"7000 islas", []string{"7000", "islas"}},
		{"", nil},
		{"   ", nil},
		{"...", nil},
	}
	for _, c := range casos {
		if got := Normalize(c.texto); !reflect.DeepEqual(got, c.quiero) {
			t.Errorf("Normalize(%q) = %v, se esperaba %v", c.texto, got, c.quiero)
		}
	}
}

func TestDistance(t *testing.T) {
	casos := []struct {
		nombre string
		ref    []string
		hyp    []string
		quiero Counts
	}{
		{"iguales", []string{"a", "b", "c"}, []string{"a", "b", "c"}, Counts{Reference: 3}},
		{"una sustitución", []string{"a", "b", "c"}, []string{"a", "x", "c"}, Counts{Substitutions: 1, Reference: 3}},
		{"un borrado", []string{"a", "b", "c"}, []string{"a", "c"}, Counts{Deletions: 1, Reference: 3}},
		{"una inserción", []string{"a", "b", "c"}, []string{"a", "b", "x", "c"}, Counts{Insertions: 1, Reference: 3}},
		{"todo distinto", []string{"a", "b"}, []string{"x", "y"}, Counts{Substitutions: 2, Reference: 2}},
		{"referencia vacía", nil, []string{"a"}, Counts{Insertions: 1}},
		{"hipótesis vacía", []string{"a", "b"}, nil, Counts{Deletions: 2, Reference: 2}},
		{"dos vacías", nil, nil, Counts{}},
		{"sustitución y borrado", []string{"a", "b", "c", "d"}, []string{"a", "x", "d"}, Counts{Substitutions: 1, Deletions: 1, Reference: 4}},
	}
	for _, c := range casos {
		t.Run(c.nombre, func(t *testing.T) {
			if got := Distance(c.ref, c.hyp); got != c.quiero {
				t.Errorf("Distance(%v, %v) = %+v, se esperaba %+v", c.ref, c.hyp, got, c.quiero)
			}
		})
	}
}

func TestCountsRate(t *testing.T) {
	casos := []struct {
		c      Counts
		quiero float64
	}{
		{Counts{Reference: 4, Substitutions: 1}, 0.25},
		{Counts{Reference: 4, Deletions: 1, Insertions: 1}, 0.5},
		{Counts{Reference: 3}, 0},
		{Counts{}, 0},
		{Counts{Insertions: 2}, 1},
	}
	for _, c := range casos {
		if got := c.c.Rate(); math.Abs(got-c.quiero) > 1e-9 {
			t.Errorf("Counts%+v.Rate() = %v, se esperaba %v", c.c, got, c.quiero)
		}
	}
}

func TestRate(t *testing.T) {
	ref := "Los accidentes de avión son habituales en Irán."
	casos := []struct {
		hyp    string
		quiero float64
	}{
		{"los accidentes de avión son habituales en irán", 0},
		{"Los accidentes de avión son habituales en Irán.", 0},
		{"los accidentes de avión son habituales en iraq", 1.0 / 8},
		{"los accidentes de avión", 4.0 / 8},
		{"los accidentes de avión son muy habituales en irán", 1.0 / 8},
	}
	for _, c := range casos {
		if got := Rate(ref, c.hyp); math.Abs(got-c.quiero) > 1e-9 {
			t.Errorf("Rate(ref, %q) = %v, se esperaba %v", c.hyp, got, c.quiero)
		}
	}
}
