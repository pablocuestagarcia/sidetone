package timeline

import (
	"reflect"
	"testing"
	"time"

	"github.com/pablocuestagarcia/sidetone/internal/engine"
)

func seg(d time.Duration) time.Duration { return d * time.Second }

func TestMerge(t *testing.T) {
	casos := []struct {
		nombre  string
		entrada []Utterance
		quiero  []Utterance
	}{
		{
			nombre:  "vacía",
			entrada: nil,
			quiero:  []Utterance{},
		},
		{
			nombre: "dos seguidas del mismo hablante a menos de 2 s se unen",
			entrada: []Utterance{
				u("1", engine.Yo, -1, seg(0), seg(1), "Hola."),
				u("2", engine.Yo, -1, seg(2), seg(3), "¿Se me oye?"),
			},
			quiero: []Utterance{u("1", engine.Yo, -1, seg(0), seg(3), "Hola. ¿Se me oye?")},
		},
		{
			nombre: "a 2 s justos no se unen",
			entrada: []Utterance{
				u("1", engine.Yo, -1, seg(0), seg(1), "Hola."),
				u("2", engine.Yo, -1, seg(3), seg(4), "Otra vez."),
			},
			quiero: []Utterance{
				u("1", engine.Yo, -1, seg(0), seg(1), "Hola."),
				u("2", engine.Yo, -1, seg(3), seg(4), "Otra vez."),
			},
		},
		{
			nombre: "con otro hablante entre medias no se unen",
			entrada: []Utterance{
				u("1", engine.Yo, -1, seg(0), seg(1), "Hola."),
				u("2", engine.Ellos, -1, seg(1)+100*time.Millisecond, seg(2), "Sí."),
				u("3", engine.Yo, -1, seg(2)+100*time.Millisecond, seg(3), "Empezamos."),
			},
			quiero: []Utterance{
				u("1", engine.Yo, -1, seg(0), seg(1), "Hola."),
				u("2", engine.Ellos, -1, seg(1)+100*time.Millisecond, seg(2), "Sí."),
				u("3", engine.Yo, -1, seg(2)+100*time.Millisecond, seg(3), "Empezamos."),
			},
		},
		{
			nombre: "hablantes distintos del mismo canal no se unen",
			entrada: []Utterance{
				u("1", engine.Ellos, 1, seg(0), seg(1), "Hola."),
				u("2", engine.Ellos, 2, seg(1)+100*time.Millisecond, seg(2), "Buenas."),
			},
			quiero: []Utterance{
				u("1", engine.Ellos, 1, seg(0), seg(1), "Hola."),
				u("2", engine.Ellos, 2, seg(1)+100*time.Millisecond, seg(2), "Buenas."),
			},
		},
		{
			nombre: "un tramo sin transcribir no se une y parte la secuencia",
			entrada: []Utterance{
				u("1", engine.Yo, -1, seg(0), seg(1), "Hola."),
				{ID: "2", Channel: engine.Yo, Speaker: -1, Start: seg(1) + 100*time.Millisecond, End: seg(2), Final: true, Err: "parakeet: 503"},
				u("3", engine.Yo, -1, seg(2)+100*time.Millisecond, seg(3), "Sigo."),
			},
			quiero: []Utterance{
				u("1", engine.Yo, -1, seg(0), seg(1), "Hola."),
				{ID: "2", Channel: engine.Yo, Speaker: -1, Start: seg(1) + 100*time.Millisecond, End: seg(2), Final: true, Err: "parakeet: 503"},
				u("3", engine.Yo, -1, seg(2)+100*time.Millisecond, seg(3), "Sigo."),
			},
		},
		{
			nombre: "los parciales se descartan",
			entrada: []Utterance{
				{ID: "1", Channel: engine.Yo, Speaker: -1, Start: 0, End: seg(1), Text: "Hol", Final: false},
				u("1", engine.Yo, -1, 0, seg(1), "Hola."),
			},
			quiero: []Utterance{u("1", engine.Yo, -1, 0, seg(1), "Hola.")},
		},
		{
			nombre: "se ordena por hora de inicio",
			entrada: []Utterance{
				u("2", engine.Ellos, -1, seg(5), seg(6), "Segunda."),
				u("1", engine.Yo, -1, seg(1), seg(2), "Primera."),
			},
			quiero: []Utterance{
				u("1", engine.Yo, -1, seg(1), seg(2), "Primera."),
				u("2", engine.Ellos, -1, seg(5), seg(6), "Segunda."),
			},
		},
		{
			nombre: "tres seguidas se unen en una",
			entrada: []Utterance{
				u("1", engine.Yo, -1, seg(0), seg(1), "Uno."),
				u("2", engine.Yo, -1, seg(1)+500*time.Millisecond, seg(2), "Dos."),
				u("3", engine.Yo, -1, seg(2)+500*time.Millisecond, seg(3), "Tres."),
			},
			quiero: []Utterance{u("1", engine.Yo, -1, seg(0), seg(3), "Uno. Dos. Tres.")},
		},
		{
			nombre: "solapadas: el final es el de la última",
			entrada: []Utterance{
				u("1", engine.Yo, -1, seg(0), seg(2), "Uno."),
				u("2", engine.Yo, -1, seg(1), seg(3), "Dos."),
			},
			quiero: []Utterance{u("1", engine.Yo, -1, seg(0), seg(3), "Uno. Dos.")},
		},
		{
			nombre: "mismo inicio: orden estable por canal e ID",
			entrada: []Utterance{
				u("b", engine.Ellos, -1, 0, seg(1), "Ellos."),
				u("a", engine.Yo, -1, 0, seg(1), "Yo."),
			},
			quiero: []Utterance{
				u("a", engine.Yo, -1, 0, seg(1), "Yo."),
				u("b", engine.Ellos, -1, 0, seg(1), "Ellos."),
			},
		},
	}
	for _, c := range casos {
		t.Run(c.nombre, func(t *testing.T) {
			entrada := append([]Utterance(nil), c.entrada...)
			got := Merge(c.entrada)
			if !reflect.DeepEqual(got, c.quiero) {
				t.Errorf("Merge =\n%#v\nse esperaba\n%#v", got, c.quiero)
			}
			if !reflect.DeepEqual(c.entrada, entrada) {
				t.Error("Merge ha modificado la entrada")
			}
		})
	}
}
