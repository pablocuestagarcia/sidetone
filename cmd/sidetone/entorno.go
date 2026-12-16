package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os/exec"
	"time"

	"github.com/pablocuestagarcia/sidetone/internal/capture"
	"github.com/pablocuestagarcia/sidetone/internal/config"
	"github.com/pablocuestagarcia/sidetone/internal/engine"
	"github.com/pablocuestagarcia/sidetone/internal/record"
)

// cmdDispositivos lista las fuentes y salidas de audio de PipeWire.
func cmdDispositivos(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("dispositivos", flag.ContinueOnError)
	fs.SetOutput(stderr)
	if err := fs.Parse(args); err != nil {
		return salidaUso
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	devs, err := capture.Devices(ctx)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "sidetone: no se pueden leer los dispositivos de PipeWire: %v\n", err)
		return salidaEntorno
	}

	for _, d := range devs {
		marca := " "
		if d.Default {
			marca = "*"
		}
		_, _ = fmt.Fprintf(stdout, "%s %-12s %s", marca, d.Class, d.Name)
		if d.Description != "" && d.Description != d.Name {
			_, _ = fmt.Fprintf(stdout, "  (%s)", d.Description)
		}
		_, _ = fmt.Fprintln(stdout)
	}

	if len(devs) == 0 {
		_, _ = fmt.Fprintln(stderr, "sidetone: no hay dispositivos de audio")
		return salidaEntorno
	}
	return salidaOK
}

// cmdComprobar revisa lo que hace falta para poder hacer una llamada.
func cmdComprobar(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("comprobar", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var (
		motor  = fs.String("motor", "", "Motor de transcripción")
		salida = fs.String("salida", "", "Carpeta donde guardar las llamadas")
	)
	if err := fs.Parse(args); err != nil {
		return salidaUso
	}

	cfg, err := config.Cargar(config.Opciones{Motor: *motor, Salida: *salida})
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "sidetone: %v\n", err)
		return salidaUso
	}

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	fallos := 0
	comprobar := func(nombre string, err error, arreglo string) {
		if err == nil {
			_, _ = fmt.Fprintf(stdout, "ok    %s\n", nombre)
			return
		}
		fallos++
		_, _ = fmt.Fprintf(stdout, "FALLA %s\n", nombre)
		_, _ = fmt.Fprintf(stdout, "      %v\n", err)
		_, _ = fmt.Fprintf(stdout, "      cómo arreglarlo: %s\n", arreglo)
	}

	_, err = exec.LookPath("pw-record")
	comprobar("pw-record está instalado", err,
		"instala pipewire-bin (sudo apt install pipewire-bin)")

	comprobar("PipeWire responde", capture.Check(ctx),
		"arranca PipeWire o la sesión de audio de tu usuario")

	fuente, err := capture.DefaultSource(ctx)
	comprobar("hay una fuente de audio por defecto", err,
		"revisa «sidetone dispositivos» y el micrófono en los ajustes de sonido")
	if err == nil {
		_, _ = fmt.Fprintf(stdout, "      la fuente por defecto es %s\n", fuente)
	}

	salidaDef, err := capture.DefaultSink(ctx)
	comprobar("hay una salida de audio por defecto", err,
		"revisa «sidetone dispositivos» y la salida en los ajustes de sonido")
	if err == nil {
		_, _ = fmt.Fprintf(stdout, "      la salida por defecto es %s\n", salidaDef)
	}

	if motorConocido(cfg.Motor) {
		m, err := engine.New(cfg.Motor, cfg.MotorCfg(cfg.Motor))
		if err != nil {
			comprobar("el motor "+cfg.Motor, err, "revisa la configuración del motor")
		} else {
			comprobar("el motor "+cfg.Motor+" responde", m.Check(ctx),
				"arranca el servidor con «make parakeet»")
		}
	} else {
		comprobar("el motor "+cfg.Motor+" está registrado", fmt.Errorf("no hay ningún motor con ese nombre"),
			"los motores disponibles son: "+fmt.Sprint(nombresMotores()))
	}

	raiz, err := cfg.RutaSalida()
	if err == nil {
		comprobar("hay espacio para grabar la llamada", record.CheckSpace(raiz),
			"libera espacio en el disco o cambia la carpeta de salida")
	}

	if fallos > 0 {
		_, _ = fmt.Fprintf(stderr, "sidetone: %d comprobación(es) sin superar\n", fallos)
		return salidaEntorno
	}
	_, _ = fmt.Fprintln(stdout, "todo listo")
	return salidaOK
}
