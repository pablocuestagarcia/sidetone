package vad

import (
	"math"
	"reflect"
	"testing"
	"time"

	"github.com/pablocuestagarcia/sidetone/internal/audio"
)

// senalVoz devuelve un tono de 300 Hz con envoltura silábica: la amplitud alterna cada 80 ms
// entre 0,1 y 0,05, como una voz que no es un tono constante.
func senalVoz(d time.Duration) []int16 {
	n := audio.DurationToSamples(d)
	pcm := make([]int16, n)
	periodo := audio.DurationToSamples(80 * time.Millisecond)
	for i := range pcm {
		amp := 0.1
		if (i/periodo)%2 == 1 {
			amp = 0.05
		}
		pcm[i] = int16(math.Round(amp * math.MaxInt16 * math.Sin(2*math.Pi*300*float64(i)/audio.SampleRate)))
	}
	return pcm
}

func senalSilencio(d time.Duration) []int16 {
	return audio.Silence(audio.DurationToSamples(d))
}

func ruido(d time.Duration, amp float64, seed int64) []int16 {
	return audio.Noise(audio.DurationToSamples(d), amp, seed)
}

func une(tramos ...[]int16) []int16 {
	var total int
	for _, t := range tramos {
		total += len(t)
	}
	out := make([]int16, 0, total)
	for _, t := range tramos {
		out = append(out, t...)
	}
	return out
}

// recoge escribe la señal en el segmentador, en trozos del tamaño dado, y devuelve los
// segmentos que produce.
func recoge(t *testing.T, s *Segmenter, pcm []int16, trozo int) []Segmento {
	t.Helper()
	hecho := make(chan []Segmento, 1)
	go func() {
		var segs []Segmento
		for seg := range s.Segments() {
			segs = append(segs, seg)
		}
		hecho <- segs
	}()
	for i := 0; i < len(pcm); i += trozo {
		s.Write(pcm[i:min(i+trozo, len(pcm))])
	}
	s.Close()
	return <-hecho
}

func TestUnaFrase(t *testing.T) {
	pcm := une(senalSilencio(time.Second), senalVoz(2*time.Second), senalSilencio(time.Second))
	segs := recoge(t, New(DefaultConfig()), pcm, audio.BlockSamples)
	if len(segs) != 1 {
		t.Fatalf("se esperaba 1 segmento, hay %d", len(segs))
	}
	g := segs[0]
	if quiero := audio.DurationToSamples(800 * time.Millisecond); g.Inicio != quiero {
		t.Errorf("Inicio = %d muestras, se esperaban %d (la voz empieza en 1 s menos 200 ms de previo)", g.Inicio, quiero)
	}
	if quiero := audio.DurationToSamples(3 * time.Second); g.Fin != quiero {
		t.Errorf("Fin = %d muestras, se esperaban %d", g.Fin, quiero)
	}
	if len(g.PCM) != g.Fin-g.Inicio {
		t.Errorf("el PCM tiene %d muestras y el tramo %d", len(g.PCM), g.Fin-g.Inicio)
	}
	if !reflect.DeepEqual(g.PCM, pcm[g.Inicio:g.Fin]) {
		t.Error("el PCM del segmento no es el tramo de la señal: el audio previo no se conserva")
	}
	if g.Duracion() != 2200*time.Millisecond {
		t.Errorf("Duracion() = %v, se esperaban 2,2 s", g.Duracion())
	}
}

func TestDosFrases(t *testing.T) {
	casos := []struct {
		nombre string
		pausa  time.Duration
		tramos []time.Duration // inicio y fin esperados de cada segmento
	}{
		{"pausa corta: una sola frase", 300 * time.Millisecond, []time.Duration{800 * time.Millisecond, 3300 * time.Millisecond}},
		{"pausa larga: dos frases", time.Second, []time.Duration{800 * time.Millisecond, 2 * time.Second, 2800 * time.Millisecond, 4 * time.Second}},
		// Con la pausa justo en el límite, la frase se cierra en el mismo bloque en que
		// empieza la voz siguiente: su previo son los 200 ms anteriores.
		{"pausa justo en el límite: dos frases", 600 * time.Millisecond, []time.Duration{800 * time.Millisecond, 2 * time.Second, 2400 * time.Millisecond, 3600 * time.Millisecond}},
	}
	for _, c := range casos {
		t.Run(c.nombre, func(t *testing.T) {
			pcm := une(senalSilencio(time.Second), senalVoz(time.Second), senalSilencio(c.pausa), senalVoz(time.Second), senalSilencio(time.Second))
			segs := recoge(t, New(DefaultConfig()), pcm, audio.BlockSamples)
			if len(segs) != len(c.tramos)/2 {
				t.Fatalf("se esperaban %d segmentos, hay %d", len(c.tramos)/2, len(segs))
			}
			for i, g := range segs {
				if quiero := audio.DurationToSamples(c.tramos[2*i]); g.Inicio != quiero {
					t.Errorf("segmento %d: Inicio = %d muestras, se esperaban %d", i, g.Inicio, quiero)
				}
				if quiero := audio.DurationToSamples(c.tramos[2*i+1]); g.Fin != quiero {
					t.Errorf("segmento %d: Fin = %d muestras, se esperaban %d", i, g.Fin, quiero)
				}
			}
		})
	}
}

func TestVozMasCortaQueElMinimo(t *testing.T) {
	casos := []struct {
		nombre    string
		d         time.Duration
		segmentos int
	}{
		{"muy corta", 100 * time.Millisecond, 0},
		{"un bloque menos que el mínimo", 240 * time.Millisecond, 0},
		{"justo por encima del mínimo", 260 * time.Millisecond, 1},
		{"larga", time.Second, 1},
	}
	for _, c := range casos {
		t.Run(c.nombre, func(t *testing.T) {
			pcm := une(senalSilencio(500*time.Millisecond), senalVoz(c.d), senalSilencio(time.Second))
			segs := recoge(t, New(DefaultConfig()), pcm, audio.BlockSamples)
			if len(segs) != c.segmentos {
				t.Errorf("se esperaban %d segmentos, hay %d", c.segmentos, len(segs))
			}
		})
	}
}

func TestFraseMasLargaQueElMaximo(t *testing.T) {
	pcm := une(senalSilencio(500*time.Millisecond), senalVoz(25*time.Second), senalSilencio(time.Second))
	segs := recoge(t, New(DefaultConfig()), pcm, audio.BlockSamples)
	if len(segs) != 2 {
		t.Fatalf("se esperaban 2 segmentos, hay %d", len(segs))
	}
	primero, segundo := segs[0], segs[1]
	if quiero := audio.DurationToSamples(300 * time.Millisecond); primero.Inicio != quiero {
		t.Errorf("Inicio = %d muestras, se esperaban %d", primero.Inicio, quiero)
	}
	d := primero.Fin - primero.Inicio
	if d < audio.DurationToSamples(18*time.Second) || d > audio.DurationToSamples(20*time.Second) {
		t.Errorf("el primer segmento dura %v; el corte forzado debe caer en los últimos 2 s antes del máximo", audio.SamplesToDuration(d))
	}
	if segundo.Inicio != primero.Fin {
		t.Errorf("el segundo segmento empieza en %d y el primero acabó en %d", segundo.Inicio, primero.Fin)
	}
	if quiero := audio.DurationToSamples(25500 * time.Millisecond); segundo.Fin != quiero {
		t.Errorf("Fin del segundo = %d muestras, se esperaban %d", segundo.Fin, quiero)
	}
	if len(primero.PCM)+len(segundo.PCM) != audio.DurationToSamples(25200*time.Millisecond) {
		t.Error("entre los dos segmentos no se conserva todo el audio de la frase")
	}
}

func TestCorteEnElPuntoMasSilencioso(t *testing.T) {
	// 25 s de voz con un hueco de 60 ms a los 19 s: el corte forzado debe caer en el hueco.
	pcm := une(senalSilencio(500*time.Millisecond), senalVoz(25*time.Second), senalSilencio(time.Second))
	desde := audio.DurationToSamples(19 * time.Second)
	hasta := audio.DurationToSamples(19060 * time.Millisecond)
	for i := desde; i < hasta; i++ {
		pcm[i] /= 20
	}
	segs := recoge(t, New(DefaultConfig()), pcm, audio.BlockSamples)
	if len(segs) != 2 {
		t.Fatalf("se esperaban 2 segmentos, hay %d", len(segs))
	}
	if segs[0].Fin < desde || segs[0].Fin > hasta {
		t.Errorf("el corte cae en %v; el hueco está entre 19 s y 19,06 s", audio.SamplesToDuration(segs[0].Fin))
	}
}

func TestRuidoConstante(t *testing.T) {
	// Ruido uniforme con RMS de unos -50 dBFS: no es voz.
	segs := recoge(t, New(DefaultConfig()), ruido(5*time.Second, 0.0055, 1), audio.BlockSamples)
	if len(segs) != 0 {
		t.Errorf("el ruido de fondo constante no debe dar segmentos, hay %d", len(segs))
	}
}

func TestSilencioTotal(t *testing.T) {
	segs := recoge(t, New(DefaultConfig()), senalSilencio(5*time.Second), audio.BlockSamples)
	if len(segs) != 0 {
		t.Errorf("el silencio no debe dar segmentos, hay %d", len(segs))
	}
}

func TestRuidoQueSube(t *testing.T) {
	// Ruido a -70 dBFS que sube a -35 dBFS durante 5 s y luego silencio: la señal es
	// constante, así que se descarta como ruido.
	pcm := une(ruido(3*time.Second, 0.00055, 1), ruido(5*time.Second, 0.03, 2), senalSilencio(2*time.Second))
	segs := recoge(t, New(DefaultConfig()), pcm, audio.BlockSamples)
	if len(segs) != 0 {
		t.Errorf("un ruido constante que sube no debe dar segmentos, hay %d", len(segs))
	}
}

func TestVozAlPrincipio(t *testing.T) {
	// La llamada empieza con voz: el ajuste inicial no debe perder la primera frase.
	pcm := une(senalVoz(2*time.Second), senalSilencio(time.Second))
	segs := recoge(t, New(DefaultConfig()), pcm, audio.BlockSamples)
	if len(segs) != 1 {
		t.Fatalf("se esperaba 1 segmento, hay %d", len(segs))
	}
	if segs[0].Inicio != 0 {
		t.Errorf("Inicio = %d muestras, se esperaba 0", segs[0].Inicio)
	}
	if segs[0].Fin != audio.DurationToSamples(2*time.Second) {
		t.Errorf("Fin = %d muestras, se esperaban %d", segs[0].Fin, audio.DurationToSamples(2*time.Second))
	}
}

func TestRuidoFuerteDesdeElPrincipio(t *testing.T) {
	// Ruido constante a unos -45 dBFS, más alto que el suelo inicial supuesto: se detecta
	// como señal constante y se descarta.
	segs := recoge(t, New(DefaultConfig()), ruido(5*time.Second, 0.01, 3), audio.BlockSamples)
	if len(segs) != 0 {
		t.Errorf("el ruido constante no debe dar segmentos, hay %d", len(segs))
	}
}

func TestBloquesDeDistintoTamano(t *testing.T) {
	pcm := une(senalSilencio(500*time.Millisecond), senalVoz(1500*time.Millisecond), senalSilencio(time.Second), senalVoz(700*time.Millisecond), senalSilencio(time.Second))
	referencia := recoge(t, New(DefaultConfig()), pcm, audio.BlockSamples)
	if len(referencia) != 2 {
		t.Fatalf("se esperaban 2 segmentos, hay %d", len(referencia))
	}
	for _, trozo := range []int{1, 7, 100, 1000, 4096, len(pcm)} {
		got := recoge(t, New(DefaultConfig()), pcm, trozo)
		if !reflect.DeepEqual(got, referencia) {
			t.Errorf("con trozos de %d muestras los segmentos son distintos", trozo)
		}
	}
}

func TestFlush(t *testing.T) {
	casos := []struct {
		nombre string
		final  []int16
		fin    int
	}{
		{"frase abierta", nil, audio.DurationToSamples(1300 * time.Millisecond)},
		{"bloque incompleto al final", senalVoz(100 * time.Millisecond)[:100], audio.DurationToSamples(1300*time.Millisecond) + 100},
	}
	for _, c := range casos {
		t.Run(c.nombre, func(t *testing.T) {
			s := New(DefaultConfig())
			hecho := make(chan []Segmento, 1)
			go func() {
				var segs []Segmento
				for seg := range s.Segments() {
					segs = append(segs, seg)
				}
				hecho <- segs
			}()
			s.Write(une(senalSilencio(300*time.Millisecond), senalVoz(time.Second)))
			if !s.Speaking() {
				t.Fatal("con la voz en curso Speaking() debería ser cierto")
			}
			s.Write(c.final)
			s.Flush()
			if s.Speaking() {
				t.Error("tras Flush no debería quedar ninguna frase abierta")
			}
			s.Close()
			segs := <-hecho
			if len(segs) != 1 {
				t.Fatalf("se esperaba 1 segmento, hay %d", len(segs))
			}
			if segs[0].Fin != c.fin {
				t.Errorf("Fin = %d muestras, se esperaban %d", segs[0].Fin, c.fin)
			}
		})
	}
}

func TestHablando(t *testing.T) {
	s := New(DefaultConfig())
	if s.Speaking() {
		t.Error("al empezar no hay voz")
	}
	s.Write(senalSilencio(500 * time.Millisecond))
	if s.Speaking() {
		t.Error("en silencio no hay voz")
	}
	s.Write(senalVoz(500 * time.Millisecond))
	if !s.Speaking() {
		t.Error("con la voz en curso Speaking() debería ser cierto")
	}
	s.Write(senalSilencio(700 * time.Millisecond))
	if s.Speaking() {
		t.Error("tras la pausa la frase se ha cerrado")
	}
	s.Close()
}

func TestClose(t *testing.T) {
	s := New(DefaultConfig())
	s.Close()
	s.Close()
	s.Write(senalVoz(time.Second))
	if _, abierto := <-s.Segments(); abierto {
		t.Error("el canal de salida debería estar cerrado")
	}
}

func TestConfig(t *testing.T) {
	if got := New(Config{}).cfg; got != DefaultConfig().normalizado() {
		t.Error("la configuración vacía debería ser la de por defecto")
	}
	c := DefaultConfig()
	c.Pausa = -1
	c.Previo = -1
	c.Minimo = -1
	c.Maximo = time.Millisecond
	c.Capacidad = 0
	n := New(c).cfg
	if n.Pausa != DefaultPausa || n.Previo != DefaultPrevio || n.Minimo != DefaultMinimo || n.Maximo != DefaultMaximo || n.Capacidad != DefaultCapacidad {
		t.Errorf("los valores no válidos no se han sustituido: %+v", n)
	}
	if n.ajuste != 10 {
		t.Errorf("el ajuste inicial por defecto son 10 bloques, son %d", n.ajuste)
	}
	if n.pausa != 9600 || n.previo != 3200 || n.minimo != 4000 || n.maximo != 320000 {
		t.Errorf("muestras por defecto inesperadas: pausa %d, previo %d, mínimo %d, máximo %d", n.pausa, n.previo, n.minimo, n.maximo)
	}
}

// audioLargo son 10 minutos de voz y silencio alternados.
func audioLargo() []int16 {
	var pcm []int16
	for i := 0; i < 150; i++ {
		pcm = append(pcm, senalVoz(3*time.Second)...)
		pcm = append(pcm, senalSilencio(time.Second)...)
	}
	return pcm
}

func TestRendimientoMuyPorEncimaDelTiempoReal(t *testing.T) {
	pcm := audioLargo()
	inicio := time.Now()
	segs := recoge(t, New(DefaultConfig()), pcm, audio.BlockSamples)
	transcurrido := time.Since(inicio)
	if len(segs) != 150 {
		t.Fatalf("se esperaban 150 segmentos, hay %d", len(segs))
	}
	if transcurrido > 2*time.Second {
		t.Errorf("procesar 10 min de audio ha tardado %v", transcurrido)
	}
	t.Logf("10 min de audio en %v: %.0f veces el tiempo real", transcurrido, float64(600*time.Second)/float64(transcurrido))
}

func BenchmarkSegmenter(b *testing.B) {
	pcm := audioLargo()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		s := New(DefaultConfig())
		go func() {
			for range s.Segments() {
			}
		}()
		s.Write(pcm)
		s.Close()
	}
	b.ReportMetric(float64(b.Elapsed().Nanoseconds())/float64(b.N*len(pcm)), "ns/muestra")
}
