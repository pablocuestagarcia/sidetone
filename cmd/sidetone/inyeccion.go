package main

import (
	"context"
	"os/exec"
	"time"

	"github.com/pablocuestagarcia/sidetone/internal/capture"
	"github.com/pablocuestagarcia/sidetone/internal/engine"
	"github.com/pablocuestagarcia/sidetone/internal/record"
)

// Puntos de inyección de las órdenes que miran el entorno.
//
// «comprobar» y «dispositivos» hablan con PipeWire, con el disco y con el motor: sin
// estos puntos no se pueden probar sin una máquina de verdad. Son variables de paquete
// para que las pruebas las puedan sustituir y dejar el resto del programa intacto.
var (
	// buscarPrograma busca un ejecutable en el PATH.
	buscarPrograma = exec.LookPath
	// dispositivosDevuelve lista las fuentes y salidas de PipeWire.
	dispositivosDevuelve = capture.Devices
	// comprobarPipeWire dice si PipeWire responde.
	comprobarPipeWire = capture.Check
	// fuentePorDefectoDevuelve la fuente de audio por defecto.
	fuentePorDefectoDevuelve = capture.DefaultSource
	// salidaPorDefectoDevuelve la salida de audio por defecto.
	salidaPorDefectoDevuelve = capture.DefaultSink
	// comprobarEspacio comprueba el espacio libre en disco.
	comprobarEspacio = record.CheckSpace
	// crearMotor construye un motor por su nombre.
	crearMotor = engine.New
)

// restaurarPuntos deja los puntos de inyección como estaban. Las pruebas la llaman al
// terminar para no dejar el programa con Sustituciones.
func restaurarPuntos() {
	buscarPrograma = exec.LookPath
	dispositivosDevuelve = capture.Devices
	comprobarPipeWire = capture.Check
	fuentePorDefectoDevuelve = capture.DefaultSource
	salidaPorDefectoDevuelve = capture.DefaultSink
	comprobarEspacio = record.CheckSpace
	crearMotor = engine.New
}

// tiempoComprobacion es el tiempo que tienen las órdenes que miran el entorno para
// responder.
const tiempoComprobacion = 20 * time.Second

// contextoDeComprobacion es el contexto que usan las órdenes que miran el entorno.
func contextoDeComprobacion() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), tiempoComprobacion)
}
