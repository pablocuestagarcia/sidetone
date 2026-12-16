// Command sidetone captura el micrófono y la salida de la tarjeta de sonido,
// transcribe la llamada con un motor local y la muestra en el terminal y en un Markdown.
package main

import (
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	"github.com/pablocuestagarcia/sidetone/internal/engine"

	// Los motores se dan de alta al importarlos.
	_ "github.com/pablocuestagarcia/sidetone/internal/engine/parakeet"
)

// version y commit se fijan al compilar con -ldflags (ver Makefile).
var (
	version = "dev"
	commit  = "none"
)

// Códigos de salida.
const (
	// salidaOK es todo bien.
	salidaOK = 0
	// salidaUso es un error de uso o de configuración.
	salidaUso = 1
	// salidaEntorno es que falta algo del entorno: PipeWire, motor, espacio.
	salidaEntorno = 2
	// salidaSinTranscribir es que la llamada terminó con tramos sin transcribir.
	salidaSinTranscribir = 3
	// salidaAviso es que todo está bien pero hay avisos.
	salidaAviso = 1
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

// run ejecuta una orden y devuelve su código de salida.
func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		usage(stderr)
		return salidaUso
	}
	orden := args[0]
	resto := args[1:]
	switch orden {
	case "version", "--version", "-v":
		return cmdVersion(resto, stdout, stderr)
	case "help", "--help", "-h":
		usage(stdout)
		return salidaOK
	case "llamada":
		return cmdLlamada(resto, stdout, stderr)
	case "dispositivos":
		return cmdDispositivos(resto, stdout, stderr)
	case "comprobar":
		return cmdComprobar(resto, stdout, stderr)
	case "reproducir":
		return cmdReproducir(resto, stdout, stderr)
	case "retranscribir":
		return cmdRetranscribir(resto, stdout, stderr)
	case "reparar":
		return cmdReparar(resto, stdout, stderr)
	case "informe":
		return cmdInforme(resto, stdout, stderr)
	case "config":
		return cmdConfig(resto, stdout, stderr)
	default:
		_, _ = fmt.Fprintf(stderr, "sidetone: orden desconocida %q\n\n", orden)
		usage(stderr)
		return salidaUso
	}
}

// cmdVersion muestra la versión, el commit y los motores registrados.
func cmdVersion(args []string, stdout, stderr io.Writer) int {
	if len(args) > 0 {
		_, _ = fmt.Fprintf(stderr, "sidetone version: sobran argumentos: %v\n", args)
		return salidaUso
	}
	_, _ = fmt.Fprintf(stdout, "sidetone %s (%s)\n", version, commit)
	nombres := engine.Names()
	if len(nombres) == 0 {
		_, _ = fmt.Fprintln(stdout, "no hay ningún motor registrado")
		return salidaOK
	}
	_, _ = fmt.Fprintf(stdout, "motores: %s\n", strings.Join(nombres, ", "))
	return salidaOK
}

// uso es el texto de la ayuda del programa.
const uso = `Uso: sidetone <orden> [opciones]

Órdenes:
  llamada         Captura, graba y transcribe hasta Ctrl+C
  dispositivos    Lista las fuentes y salidas de PipeWire
  comprobar       Revisa lo que hace falta para poder llamar
  reproducir      Pasa dos WAV por el programa como si fueran una llamada
  retranscribir   Vuelve a transcribir una llamada grabada
  reparar         Corrige los WAV y rehace el Markdown de una llamada
  config          Escribe un fichero de configuración de ejemplo
  informe         Dictamina si una llamada grabada ha ido bien
  version         Muestra la versión y los motores disponibles

Ejecuta «sidetone <orden> --help» para ver las opciones de cada orden.
`

// usage escribe la ayuda del programa.
func usage(w io.Writer) {
	_, _ = fmt.Fprint(w, uso)
}

// nombresMotores devuelve los nombres de los motores registrados.
func nombresMotores() []string {
	return engine.Names()
}

// motorConocido dice si el motor está registrado.
func motorConocido(nombre string) bool {
	return slices.Contains(engine.Names(), nombre)
}
