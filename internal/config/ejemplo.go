package config

// Ejemplo devuelve un fichero de configuración de ejemplo, comentado. Es lo que escribe
// la orden «sidetone config» para que se pueda editar.
func Ejemplo() []byte {
	return []byte(`# Configuración de sidetone.
#
# La precedencia es: opción de la línea de órdenes > variable de entorno
# (SIDETONE_*) > este fichero > valor por defecto.

# Carpeta donde se guardan las llamadas. Fuera del repositorio y de los vaults:
# aquí hay llamadas de trabajo.
salida: ~/Llamadas

# Idioma del audio: es o en.
idioma: es

# Motor de transcripción: parakeet o voxtral.
motor: parakeet

audio:
  # Dispositivo del micrófono: default o el node.name de una fuente.
  yo: default
  # Dispositivo de la salida: se captura su monitor. default o el node.name.
  ellos: default
  # Solo se admite 16000.
  frecuencia: 16000

segmentador:
  # Silencio que cierra una frase.
  pausa_ms: 600
  # Audio anterior al inicio de la voz que se conserva.
  previo_ms: 200
  # Voz más corta que esto se descarta.
  minimo_ms: 250
  # Corte forzado de una frase.
  maximo_s: 20

motores:
  parakeet:
    # Dirección del servidor de transcripción.
    url: http://127.0.0.1:5092
    # Tiempo de espera de cada petición.
    espera: 30s

diarizacion:
  # Diarizar el canal de «ellos» al terminar la llamada, para separar a las varias
  # personas que hablan. OJO: todavía NO está implementado (es la tarea 13), así que
  # activarlo no hace nada: todo lo que habla el otro lado sale como «Ellos».
  activa: false
  motor: parakeet

terminal:
  # Color: auto, yes o no.
  color: auto
`)
}
