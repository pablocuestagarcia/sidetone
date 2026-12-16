package informe

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/pablocuestagarcia/sidetone/internal/audio"
	"github.com/pablocuestagarcia/sidetone/internal/engine"
	"github.com/pablocuestagarcia/sidetone/internal/record"
	"github.com/pablocuestagarcia/sidetone/internal/timeline"
)

// Estados posibles de una comprobación.
const (
	// EstadoOK es una comprobación que ha pasado.
	EstadoOK = "ok"
	// EstadoAviso es una comprobación que ha pasado pero con un margen justo.
	EstadoAviso = "aviso"
	// EstadoFallo es una comprobación que no ha pasado.
	EstadoFallo = "fallo"
	// EstadoNoComprobable es una comprobación que no se puede hacer con estos datos.
	EstadoNoComprobable = "no_comprobable"
)

const (
	// toleranciaWAV es la diferencia admitida entre la duración de los WAV y la de la
	// llamada.
	toleranciaWAV = time.Second
	// toleranciaCruce es el solapamiento admisible entre los dos canales. Algo de
	// solapamiento es normal: el segmentador no sabe quién estaba hablando.
	toleranciaCruce = 300 * time.Millisecond
	// maxDeriva es el silencio de relleno admitido por deriva de la captura.
	maxDeriva = time.Second
	// maxCola es el retraso máximo admitido en el motor.
	maxCola = 30 * time.Second
	// maxCrecimientoMemoria es lo que puede crecer el heap durante la llamada, en MB.
	maxCrecimientoMemoria = 16.0
)

// Nombres de los ficheros de una llamada.
const (
	nombreDiario = "eventos.jsonl"
	nombreMeta   = "llamada.json"
)

// Comprobacion es el resultado de una de las comprobaciones del informe.
type Comprobacion struct {
	// Nombre es lo que se comprueba, en pocas palabras.
	Nombre string `json:"nombre"`
	// Estado es uno de EstadoOK, EstadoAviso, EstadoFallo o EstadoNoComprobable.
	Estado string `json:"estado"`
	// Detalle explica el resultado.
	Detalle string `json:"detalle"`
}

// Informe es el veredicto sobre una llamada.
type Informe struct {
	// Carpeta es la carpeta de la llamada analizada.
	Carpeta string `json:"carpeta"`
	// Titulo es el título de la llamada, si lo tiene.
	Titulo string `json:"titulo,omitempty"`
	// Inicio y Fin son las horas de la llamada.
	Inicio time.Time `json:"inicio"`
	Fin    time.Time `json:"fin"`
	// DuracionS es la duración de la llamada en segundos.
	DuracionS float64 `json:"duracion_s"`
	// Motor es el motor con el que se transcribió.
	Motor string `json:"motor,omitempty"`
	// Estado es el veredicto global: ok, aviso o fallo.
	Estado string `json:"estado"`
	// Comprobaciones son las comprobaciones una a una.
	Comprobaciones []Comprobacion `json:"comprobaciones"`
	// Notas son cosas que no se pueden comprobar y hay que saber.
	Notas []string `json:"notas,omitempty"`
}

// Fallos devuelve el número de comprobaciones que han fallado.
func (i Informe) Fallos() int {
	n := 0
	for _, c := range i.Comprobaciones {
		if c.Estado == EstadoFallo {
			n++
		}
	}
	return n
}

// Avisos devuelve el número de comprobaciones que han pasado con un margen justo.
func (i Informe) Avisos() int {
	n := 0
	for _, c := range i.Comprobaciones {
		if c.Estado == EstadoAviso {
			n++
		}
	}
	return n
}

// Analizar examina la carpeta de una llamada y devuelve el veredicto.
//
// No falla si faltan datos: cada comprobación que no se puede hacer queda como «no
// comprobable» y se dice por qué. Solo falla si la carpeta no existe o no se puede
// leer.
func Analizar(dir string) (Informe, error) {
	info, err := os.Stat(dir)
	if err != nil {
		return Informe{}, fmt.Errorf("informe: abrir la carpeta %s: %w", dir, err)
	}
	if !info.IsDir() {
		return Informe{}, fmt.Errorf("informe: %s no es una carpeta", dir)
	}

	inf := Informe{Carpeta: dir, Estado: EstadoOK}
	if meta, err := record.LeerMeta(filepath.Join(dir, nombreMeta)); err == nil {
		inf.Titulo = meta.Titulo
		inf.Inicio = meta.Inicio
		inf.Fin = meta.Fin
		inf.Motor = meta.Motor
	}
	if !inf.Inicio.IsZero() && !inf.Fin.IsZero() && inf.Fin.After(inf.Inicio) {
		inf.DuracionS = inf.Fin.Sub(inf.Inicio).Seconds()
	}

	// El resumen lo escribe el orquestador al terminar la llamada. Si no está, la
	// llamada es anterior a la observabilidad: se sigue mirando lo que se pueda.
	resumen, hayResumen := Resumen{}, false
	if r, err := LeerResumen(dir); err == nil {
		resumen, hayResumen = r, true
		if inf.DuracionS == 0 && r.DuracionS > 0 {
			inf.DuracionS = r.DuracionS
		}
		if inf.Motor == "" {
			inf.Motor = r.Motor
		}
		if inf.Inicio.IsZero() {
			inf.Inicio = r.Inicio
		}
		if inf.Fin.IsZero() {
			inf.Fin = r.Fin
		}
	}

	// El diario tiene las intervenciones: sirven para contar los tramos fallidos y
	// detectar cruces entre canales.
	utters, err := timeline.ReadJournal(filepath.Join(dir, nombreDiario))
	if err != nil {
		return Informe{}, err
	}

	inf.Comprobaciones = append(inf.Comprobaciones,
		comprobarWAV(dir, inf.DuracionS),
		comprobarDeriva(resumen, hayResumen),
		comprobarTramos(resumen, hayResumen, utters),
		comprobarCruces(utters),
		comprobarCanales(resumen, hayResumen),
		comprobarMotor(resumen, hayResumen),
		comprobarMemoria(resumen, hayResumen),
	)
	inf.Notas = append(inf.Notas,
		"no se puede comprobar si en «ellos» hablaba más de una persona: la diarización no está implementada",
	)

	// El veredicto global: si algo falla, falla; si no, hay algún aviso, hay aviso.
	for _, c := range inf.Comprobaciones {
		switch c.Estado {
		case EstadoFallo:
			inf.Estado = EstadoFallo
		case EstadoAviso:
			if inf.Estado != EstadoFallo {
				inf.Estado = EstadoAviso
			}
		}
	}
	return inf, nil
}

// comprobarWAV comprueba que los dos WAV existen y duran lo que la llamada.
func comprobarWAV(dir string, duracionS float64) Comprobacion {
	c := Comprobacion{Nombre: "Los dos WAV están y duran lo esperado", Estado: EstadoOK}
	duraciones := make([]string, 0, 2)
	for _, ch := range []engine.Channel{engine.Yo, engine.Ellos} {
		ruta := filepath.Join(dir, string(ch)+".wav")
		rd, err := audio.Open(ruta)
		if err != nil {
			c.Estado = EstadoFallo
			c.Detalle = "no se puede abrir el WAV de «" + string(ch) + "»"
			return c
		}
		d := rd.Duracion()
		_ = rd.Close()
		duraciones = append(duraciones, fmt.Sprintf("%s %.1f s", ch, d.Seconds()))
	}
	c.Detalle = strings.Join(duraciones, ", ")
	if duracionS <= 0 {
		c.Estado = EstadoNoComprobable
		c.Detalle += "; no se sabe la duración de la llamada"
		return c
	}
	for _, ch := range []engine.Channel{engine.Yo, engine.Ellos} {
		ruta := filepath.Join(dir, string(ch)+".wav")
		rd, err := audio.Open(ruta)
		if err != nil {
			continue
		}
		d := rd.Duracion()
		_ = rd.Close()
		if dif := d - time.Duration(duracionS*float64(time.Second)); dif > toleranciaWAV || dif < -toleranciaWAV {
			c.Estado = EstadoFallo
			c.Detalle += fmt.Sprintf("; «%s» dura %.1f s y la llamada %.1f s", ch, d.Seconds(), duracionS)
			return c
		}
	}
	return c
}

// comprobarDeriva comprueba que el relleno de silencio por deriva no sea excesivo.
func comprobarDeriva(r Resumen, hay bool) Comprobacion {
	c := Comprobacion{Nombre: "El relleno por deriva es pequeño", Estado: EstadoOK}
	if !hay {
		c.Estado = EstadoNoComprobable
		c.Detalle = "la llamada no tiene resumen.json"
		return c
	}
	c.Detalle = fmt.Sprintf("%d ms insertados, %d ms sobrantes", r.DerivaInsertadoMS, r.DerivaSobranteMS)
	insertado := time.Duration(r.DerivaInsertadoMS) * time.Millisecond
	if insertado > maxDeriva {
		c.Estado = EstadoFallo
		c.Detalle += "; se ha insertado demasiado silencio"
		return c
	}
	if insertado > maxDeriva/2 {
		c.Estado = EstadoAviso
		c.Detalle += "; conviene mirar la deriva de la captura"
	}
	return c
}

// comprobarTramos comprueba que no haya tramos sin transcribir.
func comprobarTramos(r Resumen, hay bool, utters []timeline.Utterance) Comprobacion {
	c := Comprobacion{Nombre: "No hay tramos sin transcribir", Estado: EstadoOK}
	fallos := 0
	for _, u := range utters {
		if u.Err != "" {
			fallos++
		}
	}
	if hay {
		fallos = r.Fallos
		c.Detalle = fmt.Sprintf("%d tramos fallidos de %d", fallos, r.Intervenciones)
	} else {
		c.Detalle = fmt.Sprintf("%d tramos fallidos en el diario", fallos)
	}
	if fallos > 0 {
		c.Estado = EstadoFallo
		c.Detalle += "; se recuperan con «sidetone retranscribir»"
	}
	return c
}

// comprobarCruces comprueba que no haya habladuras de «yo» y «ellos» solapadas.
func comprobarCruces(utters []timeline.Utterance) Comprobacion {
	c := Comprobacion{Nombre: "No hay cruces entre los dos canales", Estado: EstadoOK}
	var yo, ellos []timeline.Utterance
	for _, u := range utters {
		switch u.Channel {
		case engine.Yo:
			yo = append(yo, u)
		case engine.Ellos:
			ellos = append(ellos, u)
		}
	}
	solapes := 0
	var peor time.Duration
	for _, a := range yo {
		for _, b := range ellos {
			inicio := max(a.Start, b.Start)
			fin := min(a.End, b.End)
			if fin-inicio > toleranciaCruce {
				solapes++
				peor = max(peor, fin-inicio)
			}
		}
	}
	if solapes == 0 {
		c.Detalle = "ninguna habladura se solapa con la del otro canal"
		return c
	}
	c.Estado = EstadoFallo
	c.Detalle = fmt.Sprintf("%d solapes; el mayor es de %d ms", solapes, peor.Milliseconds())
	return c
}

// comprobarCanales comprueba que ninguno de los dos canales esté mudo.
func comprobarCanales(r Resumen, hay bool) Comprobacion {
	c := Comprobacion{Nombre: "Los dos canales tienen voz", Estado: EstadoOK}
	if !hay {
		c.Estado = EstadoNoComprobable
		c.Detalle = "la llamada no tiene resumen.json"
		return c
	}
	canales := make([]string, 0, len(r.Niveles))
	for _, ch := range []string{"yo", "ellos"} {
		n, ok := r.Niveles[ch]
		if !ok {
			continue
		}
		canales = append(canales, fmt.Sprintf("%s medio %.1f dBFS (min %.1f, max %.1f)", ch, n.Medio, n.Min, n.Max))
		if n.Medio < UmbralMudo {
			c.Estado = EstadoFallo
			c.Detalle += fmt.Sprintf("«%s» está mudo; ", ch)
		}
	}
	if len(canales) == 0 {
		c.Estado = EstadoNoComprobable
		c.Detalle = "no hay datos de nivel"
		return c
	}
	if c.Estado != EstadoFallo {
		c.Detalle = strings.Join(canales, "; ")
	}
	return c
}

// comprobarMotor comprueba que el motor no se haya atrasado ni se haya descartado audio.
func comprobarMotor(r Resumen, hay bool) Comprobacion {
	c := Comprobacion{Nombre: "El motor no se ha atrasado", Estado: EstadoOK}
	if !hay {
		c.Estado = EstadoNoComprobable
		c.Detalle = "la llamada no tiene resumen.json"
		return c
	}
	c.Detalle = fmt.Sprintf("cola máxima %.1f s, %.1f s descartados", r.ColaMaxS, r.ColaDescartadaS)
	if r.ColaDescartadaS > 0 {
		c.Estado = EstadoFallo
		c.Detalle += "; se ha descartado audio para el motor"
		return c
	}
	if r.ColaMaxS > maxCola.Seconds() {
		c.Estado = EstadoFallo
		c.Detalle += "; el motor se ha atrasado más de 30 s"
		return c
	}
	if r.ColaMaxS > maxCola.Seconds()/2 {
		c.Estado = EstadoAviso
		c.Detalle += "; el motor se ha atrasado bastante"
	}
	return c
}

// comprobarMemoria comprueba que la memoria no crezca durante la llamada.
func comprobarMemoria(r Resumen, hay bool) Comprobacion {
	c := Comprobacion{Nombre: "La memoria no crece", Estado: EstadoOK}
	if !hay {
		c.Estado = EstadoNoComprobable
		c.Detalle = "la llamada no tiene resumen.json"
		return c
	}
	c.Detalle = fmt.Sprintf("heap de %.1f MB a %.1f MB (máximo %.1f MB, %d goroutines)",
		r.MemoriaInicialMB, r.MemoriaFinalMB, r.MemoriaMaxMB, r.GoroutinesMax)
	if r.MemoriaFinalMB-r.MemoriaInicialMB > maxCrecimientoMemoria {
		c.Estado = EstadoFallo
		c.Detalle += "; la memoria crece demasiado"
	}
	return c
}

// Escribir guarda el informe en la carpeta de la llamada: «informe.json» y
// «informe.md». Los permisos son 0600.
func Escribir(dir string, inf Informe) error {
	datos, err := json.MarshalIndent(inf, "", "  ")
	if err != nil {
		return fmt.Errorf("informe: preparar el informe: %w", err)
	}
	datos = append(datos, '\n')
	if err := escribirAtomico(filepath.Join(dir, "informe.json"), datos); err != nil {
		return err
	}
	return escribirAtomico(filepath.Join(dir, "informe.md"), []byte(inf.Markdown()))
}

// escribirAtomico escribe un fichero con un temporal y un renombrado, para que no
// quede a medias si el programa muere.
func escribirAtomico(ruta string, datos []byte) error {
	tmp := ruta + ".tmp"
	if err := os.WriteFile(tmp, datos, 0o600); err != nil {
		return fmt.Errorf("informe: escribir %s: %w", ruta, err)
	}
	if err := os.Rename(tmp, ruta); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("informe: guardar %s: %w", ruta, err)
	}
	return nil
}

// Markdown devuelve el informe en Markdown.
func (i Informe) Markdown() string {
	var b strings.Builder
	b.WriteString("# Informe de la llamada\n\n")
	if i.Titulo != "" {
		b.WriteString("**Título:** " + i.Titulo + "\n\n")
	}
	b.WriteString("**Carpeta:** " + i.Carpeta + "\n\n")
	if !i.Inicio.IsZero() {
		b.WriteString("**Inicio:** " + i.Inicio.Format(time.RFC3339) + "\n\n")
	}
	if !i.Fin.IsZero() {
		b.WriteString("**Fin:** " + i.Fin.Format(time.RFC3339) + "\n\n")
	}
	if i.DuracionS > 0 {
		fmt.Fprintf(&b, "**Duración:** %.1f s\n\n", i.DuracionS)
	}
	if i.Motor != "" {
		b.WriteString("**Motor:** " + i.Motor + "\n\n")
	}
	b.WriteString("**Veredicto:** " + i.Estado + "\n\n")
	b.WriteString("## Comprobaciones\n\n")
	for _, c := range i.Comprobaciones {
		b.WriteString("- **" + c.Estado + "** — " + c.Nombre + ": " + c.Detalle + "\n")
	}
	if len(i.Notas) > 0 {
		b.WriteString("\n## Notas\n\n")
		for _, n := range i.Notas {
			b.WriteString("- " + n + "\n")
		}
	}
	return b.String()
}

// Texto devuelve el informe en texto plano, para el terminal.
func (i Informe) Texto() string {
	var b strings.Builder
	b.WriteString("Informe de la llamada " + i.Carpeta + "\n")
	if !i.Inicio.IsZero() && !i.Fin.IsZero() {
		fmt.Fprintf(&b, "  %s — %s (%.1f s)\n",
			i.Inicio.Format("15:04:05"), i.Fin.Format("15:04:05"), i.DuracionS)
	}
	b.WriteString("\n")
	for _, c := range i.Comprobaciones {
		marca := "ok   "
		switch c.Estado {
		case EstadoFallo:
			marca = "FALLA"
		case EstadoAviso:
			marca = "aviso"
		case EstadoNoComprobable:
			marca = "n/d  "
		}
		fmt.Fprintf(&b, "  %s %s: %s\n", marca, c.Nombre, c.Detalle)
	}
	if len(i.Notas) > 0 {
		b.WriteString("\n")
		for _, n := range i.Notas {
			b.WriteString("  nota: " + n + "\n")
		}
	}
	switch i.Estado {
	case EstadoFallo:
		fmt.Fprintf(&b, "\nVeredicto: fallo (%d comprobación(es) sin superar)\n", i.Fallos())
	case EstadoAviso:
		fmt.Fprintf(&b, "\nVeredicto: aviso (%d comprobación(es) con margen justo)\n", i.Avisos())
	default:
		b.WriteString("\nVeredicto: todo bien\n")
	}
	return b.String()
}
