// Package capture entrega audio PCM de 16 bits, mono, a 16 kHz: bien desde un proceso
// pw-record (micrófono o monitor de una salida) o bien desde un fichero WAV.
//
// La captura real se hace lanzando pw-record y leyendo su salida estándar en bruto, sin
// enlazar con PipeWire mediante cgo. La fuente de fichero sirve para reproducir una
// llamada sin tarjeta de sonido y para las pruebas. El paquete también consulta PipeWire
// para listar los dispositivos y resolver cuál es la fuente o la salida por defecto.
package capture
