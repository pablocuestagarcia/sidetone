package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/pablocuestagarcia/sidetone/internal/audio"
	"github.com/pablocuestagarcia/sidetone/internal/call"
	"github.com/pablocuestagarcia/sidetone/internal/capture"
	"github.com/pablocuestagarcia/sidetone/internal/config"
	"github.com/pablocuestagarcia/sidetone/internal/engine"
	"github.com/pablocuestagarcia/sidetone/internal/output/markdown"
	"github.com/pablocuestagarcia/sidetone/internal/record"
	"github.com/pablocuestagarcia/sidetone/internal/timeline"
)

// cmdReproducir pasa dos WAV por el programa como si fueran una llamada.
func cmdReproducir(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("reproducir", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var (
		yo     = fs.String("yo", "", "WAV del canal «yo»")
		ellos  = fs.String("ellos", "", "WAV del canal «ellos»")
		rapido = fs.Bool("rapido", false, "Reproducir lo más rápido posible")
		motor  = fs.String("motor", "", "Motor de transcripción")
		idioma = fs.String("idioma", "", "Idioma del audio: es o en")
		salida = fs.String("salida", "", "Carpeta donde guardar el resultado")
		titulo = fs.String("titulo", "", "Título de la reproducción")
	)
	if err := fs.Parse(args); err != nil {
		return salidaUso
	}
	if *yo == "" || *ellos == "" {
		_, _ = fmt.Fprintln(stderr, "sidetone reproducir: hacen falta --yo y --ellos")
		return salidaUso
	}

	cfg, err := config.Cargar(config.Opciones{
		Salida: *salida,
		Motor:  *motor,
		Idioma: *idioma,
	})
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "sidetone: %v\n", err)
		return salidaUso
	}
	if !motorConocido(cfg.Motor) {
		_, _ = fmt.Fprintf(stderr, "sidetone: motor desconocido %q; los disponibles son: %v\n",
			cfg.Motor, nombresMotores())
		return salidaUso
	}
	raiz, err := cfg.RutaSalida()
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "sidetone: %v\n", err)
		return salidaUso
	}

	fuentes := map[engine.Channel]capture.Source{}
	for ch, ruta := range map[engine.Channel]string{engine.Yo: *yo, engine.Ellos: *ellos} {
		src, err := capture.NewWAVFile(ruta, !*rapido)
		if err != nil {
			_, _ = fmt.Fprintf(stderr, "sidetone: %v\n", err)
			return salidaUso
		}
		fuentes[ch] = src
	}

	color := usarColor(stdout, cfg)
	c, err := call.New(call.Options{
		Titulo:   *titulo,
		Motor:    cfg.Motor,
		Idioma:   cfg.Idioma,
		Raiz:     raiz,
		MotorCfg: cfg.MotorCfg(cfg.Motor),
		Fuentes:  fuentes,
		Terminal: stdout,
		Color:    color,
		ZonaViva: color,
	})
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "sidetone: %v\n", err)
		return salidaUso
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	err = c.Run(ctx)
	if err != nil {
		if errors.Is(err, call.ErrSinTranscribir) {
			_, _ = fmt.Fprintf(stderr, "sidetone: %v\n", err)
			return salidaSinTranscribir
		}
		_, _ = fmt.Fprintf(stderr, "sidetone: %v\n", err)
		return salidaEntorno
	}
	_, _ = fmt.Fprintf(stdout, "Reproducción guardada en %s\n", c.Dir())
	imprimeResumen(c.Resumen(), stdout)
	return salidaOK
}

// cmdRetranscribir vuelve a transcribir una llamada ya grabada y rehace su Markdown.
func cmdRetranscribir(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("retranscribir", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var (
		motor  = fs.String("motor", "", "Motor de transcripción")
		idioma = fs.String("idioma", "", "Idioma del audio: es o en")
	)
	// La carpeta es un argumento posicional y las opciones pueden ir antes o después.
	posicionales, opciones := separaOpciones(args, map[string]bool{"motor": true, "idioma": true})
	if err := fs.Parse(opciones); err != nil {
		return salidaUso
	}
	if len(posicionales) != 1 {
		_, _ = fmt.Fprintln(stderr, "sidetone retranscribir: hace falta la carpeta de la llamada")
		return salidaUso
	}
	carpeta := posicionales[0]

	cfg, err := config.Cargar(config.Opciones{Motor: *motor, Idioma: *idioma})
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "sidetone: %v\n", err)
		return salidaUso
	}
	if !motorConocido(cfg.Motor) {
		_, _ = fmt.Fprintf(stderr, "sidetone: motor desconocido %q; los disponibles son: %v\n",
			cfg.Motor, nombresMotores())
		return salidaUso
	}

	fuentes := map[engine.Channel]capture.Source{}
	for ch, nombre := range map[engine.Channel]string{engine.Yo: "yo.wav", engine.Ellos: "ellos.wav"} {
		ruta := filepath.Join(carpeta, nombre)
		if _, err := os.Stat(ruta); err != nil {
			_, _ = fmt.Fprintf(stderr, "sidetone: no está el audio %s\n", ruta)
			return salidaUso
		}
		src, err := capture.NewWAVFile(ruta, false)
		if err != nil {
			_, _ = fmt.Fprintf(stderr, "sidetone: %v\n", err)
			return salidaUso
		}
		fuentes[ch] = src
	}

	color := usarColor(stdout, cfg)
	c, err := call.New(call.Options{
		Motor:     cfg.Motor,
		Idioma:    cfg.Idioma,
		Carpeta:   carpeta,
		SinGrabar: true,
		MotorCfg:  cfg.MotorCfg(cfg.Motor),
		Fuentes:   fuentes,
		Terminal:  stdout,
		Color:     color,
		ZonaViva:  color,
	})
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "sidetone: %v\n", err)
		return salidaUso
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	err = c.Run(ctx)
	if err != nil && !errors.Is(err, call.ErrSinTranscribir) {
		_, _ = fmt.Fprintf(stderr, "sidetone: %v\n", err)
		return salidaEntorno
	}
	_, _ = fmt.Fprintf(stdout, "Markdown rehecho en %s\n", filepath.Join(carpeta, "transcripcion.md"))
	return salidaOK
}

// separaOpciones parte una lista de argumentos en posicionales y opciones. Permite
// escribir la carpeta antes de las opciones («retranscribir CARPETA --motor M»), que es
// como lo documenta el plan: el paquete «flag» estándar solo acepta las opciones antes
// del primer argumento posicional.
//
// conValor son las opciones que llevan un valor detrás; las demás son banderas.
func separaOpciones(args []string, conValor map[string]bool) ([]string, []string) {
	var posicionales, opciones []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if !strings.HasPrefix(a, "-") || a == "-" {
			posicionales = append(posicionales, a)
			continue
		}
		nombre := strings.TrimLeft(a, "-")
		if strings.Contains(nombre, "=") {
			// La opción ya trae su valor detrás del signo «=».
			opciones = append(opciones, a)
			continue
		}
		opciones = append(opciones, a)
		if conValor[nombre] && i+1 < len(args) {
			i++
			opciones = append(opciones, args[i])
		}
	}
	return posicionales, opciones
}

// cmdReparar corrige las cabeceras de los WAV de una llamada y rehace su Markdown a
// partir del diario de eventos.
func cmdReparar(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("reparar", flag.ContinueOnError)
	fs.SetOutput(stderr)
	posicionales, opciones := separaOpciones(args, nil)
	if err := fs.Parse(opciones); err != nil {
		return salidaUso
	}
	if len(posicionales) != 1 {
		_, _ = fmt.Fprintln(stderr, "sidetone reparar: hace falta la carpeta de la llamada")
		return salidaUso
	}
	carpeta := posicionales[0]

	for _, nombre := range []string{"yo.wav", "ellos.wav"} {
		ruta := filepath.Join(carpeta, nombre)
		if _, err := os.Stat(ruta); err != nil {
			continue
		}
		if err := audio.Repair(ruta); err != nil {
			_, _ = fmt.Fprintf(stderr, "sidetone: no se puede reparar %s: %v\n", ruta, err)
			return salidaEntorno
		}
		_, _ = fmt.Fprintf(stdout, "reparado %s\n", ruta)
	}

	intervenciones, err := timeline.ReadJournal(filepath.Join(carpeta, "eventos.jsonl"))
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "sidetone: %v\n", err)
		return salidaEntorno
	}
	meta, err := record.LeerMeta(filepath.Join(carpeta, "llamada.json"))
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "sidetone: %v\n", err)
		return salidaEntorno
	}
	ruta := filepath.Join(carpeta, "transcripcion.md")
	resumen := timeline.Summary{
		Inicio: meta.Inicio,
		Fin:    meta.Fin,
		Titulo: meta.Titulo,
		Motor:  meta.Motor,
		Idioma: meta.Idioma,
	}
	if err := markdown.Write(ruta, intervenciones, resumen); err != nil {
		_, _ = fmt.Fprintf(stderr, "sidetone: %v\n", err)
		return salidaEntorno
	}
	_, _ = fmt.Fprintf(stdout, "Markdown reconstruido en %s (%d intervenciones)\n", ruta, len(intervenciones))
	return salidaOK
}

// cmdConfig escribe un fichero de configuración de ejemplo.
func cmdConfig(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("config", flag.ContinueOnError)
	fs.SetOutput(stderr)
	salida := fs.String("salida", "", "Fichero donde escribir el ejemplo")
	if err := fs.Parse(args); err != nil {
		return salidaUso
	}
	if *salida == "" {
		_, _ = stdout.Write(config.Ejemplo())
		return salidaOK
	}
	if err := os.WriteFile(*salida, config.Ejemplo(), 0o600); err != nil {
		_, _ = fmt.Fprintf(stderr, "sidetone: no se puede escribir %s: %v\n", *salida, err)
		return salidaEntorno
	}
	_, _ = fmt.Fprintf(stdout, "Configuración de ejemplo escrita en %s\n", *salida)
	return salidaOK
}
