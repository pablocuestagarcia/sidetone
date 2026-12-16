package main

import (
	"flag"
	"fmt"
	"io"

	"github.com/pablocuestagarcia/sidetone/internal/informe"
)

// cmdInforme examina una llamada ya grabada y dictamina si ha ido bien.
//
// Los códigos de salida son: 0 si todo está bien, 1 si hay avisos y 2 si algo falla.
func cmdInforme(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("informe", flag.ContinueOnError)
	fs.SetOutput(stderr)
	posicionales, opciones := separaOpciones(args, nil)
	if err := fs.Parse(opciones); err != nil {
		return salidaUso
	}
	if len(posicionales) != 1 {
		_, _ = fmt.Fprintln(stderr, "sidetone informe: hace falta la carpeta de la llamada")
		return salidaUso
	}
	carpeta := posicionales[0]

	inf, err := informe.Analizar(carpeta)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "sidetone: %v\n", err)
		return salidaEntorno
	}
	_, _ = fmt.Fprint(stdout, inf.Texto())
	if err := informe.Escribir(carpeta, inf); err != nil {
		_, _ = fmt.Fprintf(stderr, "sidetone: %v\n", err)
		return salidaEntorno
	}
	_, _ = fmt.Fprintf(stdout, "\nInforme guardado en %s\n", carpeta)

	switch inf.Estado {
	case informe.EstadoFallo:
		return salidaEntorno
	case informe.EstadoAviso:
		return salidaAviso
	default:
		return salidaOK
	}
}
