package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/pablocuestagarcia/sidetone/internal/call"
	"github.com/pablocuestagarcia/sidetone/internal/config"
	"github.com/pablocuestagarcia/sidetone/internal/informe"
	"github.com/pablocuestagarcia/sidetone/internal/output/terminal"
)

// cmdLlamada captura, graba y transcribe una llamada hasta que se pulse Ctrl+C.
func cmdLlamada(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("llamada", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var (
		titulo   = fs.String("titulo", "", "Título de la llamada")
		motor    = fs.String("motor", "", "Motor de transcripción")
		idioma   = fs.String("idioma", "", "Idioma del audio: es o en")
		yo       = fs.String("yo", "", "Dispositivo del micrófono")
		ellos    = fs.String("ellos", "", "Dispositivo de la salida")
		salida   = fs.String("salida", "", "Carpeta donde guardar la llamada")
		sinMotor = fs.Bool("sin-motor", false, "Grabar la llamada sin transcribir")
		estereo  = fs.Bool("estereo", false, "Generar también la mezcla estéreo")
		depurar  = fs.Bool("depurar", false, "Más información en el registro")
	)
	if err := fs.Parse(args); err != nil {
		return salidaUso
	}
	if fs.NArg() > 0 {
		_, _ = fmt.Fprintf(stderr, "sidetone llamada: sobran argumentos: %v\n", fs.Args())
		return salidaUso
	}

	cfg, err := config.Cargar(config.Opciones{
		Salida: *salida,
		Idioma: *idioma,
		Motor:  *motor,
		Yo:     *yo,
		Ellos:  *ellos,
	})
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "sidetone: %v\n", err)
		return salidaUso
	}

	avisaDiarizacion(cfg, stderr)
	if !*sinMotor && !motorConocido(cfg.Motor) {
		_, _ = fmt.Fprintf(stderr, "sidetone: motor desconocido %q; los disponibles son: %s\n",
			cfg.Motor, strings.Join(nombresMotores(), ", "))
		return salidaUso
	}

	raiz, err := cfg.RutaSalida()
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "sidetone: %v\n", err)
		return salidaUso
	}

	nivel := slog.LevelInfo
	if *depurar {
		nivel = slog.LevelDebug
	}
	color := usarColor(stdout, cfg)

	c, err := call.New(call.Options{
		Titulo:        *titulo,
		Motor:         cfg.Motor,
		Idioma:        cfg.Idioma,
		Yo:            cfg.Audio.Yo,
		Ellos:         cfg.Audio.Ellos,
		Raiz:          raiz,
		SinMotor:      *sinMotor,
		Estereo:       *estereo,
		MotorCfg:      cfg.MotorCfg(cfg.Motor),
		Terminal:      stdout,
		Color:         color,
		ZonaViva:      color,
		ConRegistro:   true,
		NivelRegistro: nivel,
	})
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "sidetone: %v\n", err)
		return salidaUso
	}

	// La primera señal para la llamada de forma ordenada; la segunda sale de inmediato.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	senales := make(chan os.Signal, 2)
	signal.Notify(senales, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(senales)
	go func() {
		<-senales
		_, _ = fmt.Fprintln(stderr, "sidetone: parando la llamada…")
		cancel()
		<-senales
		_, _ = fmt.Fprintln(stderr, "sidetone: segunda señal: salida inmediata")
		// Los WAV se cierran para que el audio no se quede a medias; lo que no se
		// haya transcrito se recupera con «sidetone retranscribir».
		c.CerrarWAV()
		os.Exit(130)
	}()

	err = c.Run(ctx)
	if err != nil {
		if errors.Is(err, call.ErrSinTranscribir) {
			_, _ = fmt.Fprintf(stderr, "sidetone: %v\n", err)
			return salidaSinTranscribir
		}
		_, _ = fmt.Fprintf(stderr, "sidetone: %v\n", err)
		return salidaEntorno
	}
	_, _ = fmt.Fprintf(stdout, "Llamada guardada en %s\n", c.Dir())
	imprimeResumen(c.Resumen(), stdout)
	return salidaOK
}

// imprimeResumen escribe la línea de resumen de la llamada: cuántas intervenciones
// hubo, cuántas se quedaron sin transcribir, la deriva de la captura y el retraso
// máximo del motor. Es lo primero que hay que mirar para saber si la llamada fue bien.
func imprimeResumen(res informe.Resumen, stdout io.Writer) {
	_, _ = fmt.Fprintf(stdout,
		"%d intervenciones, %d sin transcribir, deriva %.2f s, cola máx %.1f s\n",
		res.Intervenciones, res.Fallos,
		float64(res.DerivaInsertadoMS)/1000, res.ColaMaxS)
}

// avisaDiarizacion avisa si la configuración tiene activada la diarización. Todavía
// no está implementada (es la tarea 13), así que avisar es mejor que dejar que el
// usuario crea que las voces van a salir separadas.
func avisaDiarizacion(cfg config.Config, stderr io.Writer) {
	if !cfg.Diarizacion.Activa {
		return
	}
	_, _ = fmt.Fprintln(stderr,
		"sidetone: la diarización está activada en la configuración pero todavía no está implementada; "+
			"todo lo que habla el otro lado saldrá como «Ellos»")
}

// usarColor decide si la salida lleva color: lo que diga la configuración, salvo que
// NO_COLOR esté puesto o que la salida no sea un terminal.
func usarColor(w io.Writer, cfg config.Config) bool {
	switch cfg.Terminal.Color {
	case "yes":
		return true
	case "no":
		return false
	}
	if os.Getenv("NO_COLOR") != "" {
		return false
	}
	f, ok := w.(*os.File)
	if !ok {
		return false
	}
	return terminal.IsTerminal(f)
}
