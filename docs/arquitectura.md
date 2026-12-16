# Arquitectura de sidetone

Qué piezas tiene el programa, cómo se pasan los datos entre ellas y qué interfaces las
separan. Si quieres cambiar algo, esta es la mapa.

## Vista general

```
 micrófono ──► pw-record ──┐                      ┌──► WAV yo.wav
                           ├─► Canal «yo» ────────┤
                           │                      └──► Sesión del motor ──┐
                           │                                              ├─► Línea de tiempo ─┬─► Terminal
 monitor   ──► pw-record ──┤                      ┌──► Sesión del motor ──┘                    ├─► Markdown
 de salida                 ├─► Canal «ellos» ─────┤                                            └─► eventos.jsonl
                           │                      └──► WAV ellos.wav
                           │
                           └──► cola intermedia (hasta 120 s) ──► sesión del motor
```

Cada canal es independiente hasta la línea de tiempo: tiene su fuente, su grabador y su
sesión del motor. Un fallo en un canal no para al otro, y los motores no saben nada de
canales ni de PipeWire.

## Componentes

| Componente | Paquete | Qué hace | Qué no hace |
|---|---|---|---|
| Fuente | `internal/capture` | Entrega audio PCM de 16 kHz mono en bloques de 20 ms. Implementaciones: `pw-record` y fichero WAV. | No decide qué es voz. |
| Grabador | `internal/record` | Escribe cada canal en un WAV y la ficha de la llamada. | No transcribe. |
| Segmentador | `internal/vad` | Detecta voz por energía y corta en las pausas. | Solo lo usan los motores que trabajan por frases. |
| Motor | `internal/engine/...` | Convierte audio continuo en intervenciones con hora. | No captura ni escribe ficheros. |
| Línea de tiempo | `internal/timeline` | Intercala los canales por hora y guarda el diario de eventos. | No pinta nada. |
| Salidas | `internal/output/...` | Terminal y Markdown. | No ordenan: reciben la línea de tiempo. |
| Orquestador | `internal/call` | Arranca, conecta y para todo lo anterior. | No contiene lógica de audio ni de motores. |
| Informe | `internal/informe` | Resume una llamada guardada y dictamina si ha ido bien. | No transcribe ni captura. |
| Configuración | `internal/config` | Fichero YAML, variables de entorno y opciones. | — |

## Estructura del repositorio

```
sidetone/
├── cmd/sidetone/               # punto de entrada y las nueve órdenes
├── internal/
│   ├── audio/                  # tipos PCM, lectura y escritura de WAV, niveles
│   ├── capture/                # Source, pw-record, WAV de fichero, dispositivos
│   ├── vad/                    # detector de energía y segmentador
│   ├── engine/                 # interfaces, registro de motores
│   │   ├── enginetest/         # batería de contrato que pasa todo motor
│   │   ├── fake/               # motor falso para pruebas
│   │   ├── parakeet/           # motor por frases (HTTP)
│   │   └── voxtral/            # motor en continuo (websocket), sin terminar
│   ├── diarize/                # interfaz de reparto de hablantes (sin implementar)
│   ├── record/                 # grabación y carpeta de la llamada
│   ├── timeline/               # orden, diario de eventos
│   ├── output/terminal/        # salida en vivo
│   ├── output/markdown/        # Markdown por llamada
│   ├── call/                   # orquestador
│   ├── config/                 # YAML, entorno y opciones
│   ├── informe/                # resumen de la llamada y veredicto
│   └── wer/                    # tasa de error por palabras, para pruebas
├── testdata/                   # audios de prueba y textos de referencia
├── deploy/                     # Dockerfile y compose
├── docs/                       # esta documentación
├── .github/                    # CI y Dependabot
├── Makefile
└── README.md
```

Todo va en `internal/`: es un programa, no una librería, y así se puede cambiar
cualquier interfaz sin romper a nadie.

## Interfaces

### Fuente de audio

```go
package capture

// Source entrega audio PCM16 mono a 16 kHz.
type Source interface {
    // Start arranca la captura. La hora de la primera muestra queda en StartedAt.
    Start(ctx context.Context) error
    // Read bloquea hasta llenar buf o hasta que la fuente termine (io.EOF).
    Read(buf []int16) (int, error)
    StartedAt() time.Time
    Close() error
}
```

Implementaciones: `pw-record` (proceso `pw-record`) y WAV de fichero (con
`Realtime: true` lo entrega a la velocidad del reloj). La de fichero es la que permite
probar el programa entero sin tarjeta de sonido.

Hay una interfaz opcional más, `capture.Deriva`, que solo implementan las fuentes que
saben cuánto relleno han hecho para alinear su reloj: el orquestador la consulta al
cerrar la llamada para escribir el resumen.

### Motor

```go
package engine

type Channel string

const (
    Yo    Channel = "yo"
    Ellos Channel = "ellos"
)

type Capabilities struct {
    Streaming   bool // emite parciales mientras se habla
    Diarization bool // implementa además Diarizer
}

// Engine es un backend de transcripción. Una instancia sirve a toda la llamada.
type Engine interface {
    Name() string
    Capabilities() Capabilities
    // Check comprueba que el backend responde y está listo.
    Check(ctx context.Context) error
    // Open abre una sesión para un canal.
    Open(ctx context.Context, o SessionOptions) (Session, error)
}

type SessionOptions struct {
    Channel  Channel
    Language string        // "es", "en" o "" si el motor lo detecta
    Offset   time.Duration // retraso de la primera muestra del canal respecto al inicio
}

// Session recibe audio continuo y devuelve intervenciones.
type Session interface {
    // Write recibe PCM16 mono a 16 kHz, sin huecos.
    Write(pcm []int16) error
    // Events entrega parciales y finales. Se cierra cuando Close termina.
    Events() <-chan Event
    // Close procesa lo pendiente, espera al backend y cierra Events.
    Close() error
}

type EventKind int

const (
    Partial EventKind = iota // texto provisional de una intervención abierta
    Final                    // texto definitivo
    Failed                   // un trozo no se pudo transcribir
)

type Event struct {
    Kind    EventKind
    ID      string        // igual en los parciales y en el final de la misma intervención
    Channel Channel
    Start   time.Duration // desde el inicio de la llamada
    End     time.Duration
    Text    string
    Err     error         // solo en Failed
}
```

La clave del diseño es que **todos los motores reciben audio continuo**. Un motor por
frases (Parakeet) lleva dentro el segmentador y envía cada frase al servidor; un motor
en continuo (Voxtral) reenvía el audio según llega. El resto del programa no distingue
uno de otro, salvo por `Capabilities().Streaming`, que la salida usa para saber si
habrá parciales.

### Registro de motores

```go
package engine

type Factory func(cfg map[string]any) (Engine, error)

func Register(name string, f Factory)
func New(name string, cfg map[string]any) (Engine, error)
func Names() []string
```

Cada motor se registra en su `init()`. `cmd/sidetone` importa los paquetes de los
motores con `_`. Añadir un motor es crear un paquete y una línea de importación: ver
[docs/motores.md](motores.md).

### Salida

```go
package timeline

type Utterance struct {
    ID      string
    Channel engine.Channel
    Speaker int           // -1 si no hay diarización
    Start   time.Duration
    End     time.Duration
    Text    string
    Final   bool
    Err     string         // el motivo del fallo, si lo hubo
}

// Sink recibe los cambios de la línea de tiempo.
type Sink interface {
    Update(u Utterance) error // nueva intervención o cambio de una existente
    Close(summary Summary) error
}
```

Terminal y Markdown son dos `Sink`. El diario de eventos (`eventos.jsonl`) es un
tercero, y es lo que permite reconstruir el Markdown después de un cierre brusco.

## Concurrencia

Por cada canal hay tres goroutines:

1. **Lectura:** lee bloques de 20 ms de la fuente, los graba y los deja en la cola del
   motor.
2. **Escritura al motor:** vacía la cola hacia la sesión del motor.
3. **Eventos:** lee `Session.Events()` y los pasa a la línea de tiempo.

Y en común: la goroutine de la línea de tiempo (única, dueña del estado: no hacen falta
mutex), la del estado (cada 100 ms) y la que atiende `SIGINT`/`SIGTERM`.

Reglas:

- Todo cuelga de un `context.Context` raíz. Cancelarlo para la captura; después se
  cierran las sesiones (que vacían lo pendiente), después la línea de tiempo y por
  último las salidas.
- **La grabación nunca se descarta.** Si el motor no da abasto, lo que crece es la cola
  intermedia (hasta 120 s de audio) y, si se pasa, se descarta lo más antiguo *para el
  motor*, nunca para el WAV. Lo que se pierde queda registrado y se recupera con
  `sidetone retranscribir`.
- Las sesiones del motor usan un contexto aparte del de la llamada, que se cancela
  después de cerrarlas: así, al pulsar Ctrl+C, la última intervención llega al
  Markdown en vez de tirarse.
- Segunda pulsación de Ctrl+C: salida inmediata, cerrando solo los WAV (código 130).
- Se prueba siempre con `go test -race`.

## Reloj y marcas de tiempo

- El inicio de la llamada (`t0`) es la hora del sistema al arrancar el orquestador.
- Cada canal tiene un `Offset`: la hora de su primera muestra menos `t0`. Los dos
  `pw-record` no arrancan en el mismo instante.
- Dentro de un canal, el tiempo se cuenta **por número de muestras**: la muestra `n`
  ocurre en `Offset + n/16000` s. No depende de cuánto tarde el motor.
- La hora del Markdown es `t0 + Start`.
- Deriva: si se pierden muestras, este reloj se retrasa. La fuente compara cada 10 s
  las muestras recibidas con el tiempo transcurrido y, si faltan más de 100 ms,
  rellena con silencio. Lo que sobra no se descarta: se anota.

## Errores

| Situación | Comportamiento |
|---|---|
| El motor no responde al arrancar (`Check` falla) | El programa no empieza la llamada y dice qué falta (código 2). Con `--sin-motor` graba igualmente. |
| El motor falla a mitad de llamada | La grabación sigue. Se reintenta una vez; si vuelve a fallar, evento `Failed` visible en el terminal y en el Markdown. |
| El motor se retrasa más de 120 s | Se descarta lo más antiguo *para el motor* y queda registrado como tramo sin transcribir. |
| `pw-record` muere | Se relanza hasta 5 veces, rellenando el hueco con silencio. Aviso en el terminal. |
| Disco lleno o sin permiso | Fallo al arrancar (hace falta al menos 1 GB libre). A mitad de llamada, aviso de poco disco cada minuto. |
| Cierre brusco (`kill -9`) | Los WAV quedan con la cabecera provisional; `sidetone reparar` la corrige y rehace el Markdown desde el diario. |

Nada se pierde en silencio: todo fallo deja una línea en `sidetone.log` y, si afecta al
texto, una marca en el Markdown.

## Configuración

Precedencia: opción de línea de órdenes > variable de entorno (`SIDETONE_*`) >
`~/.config/sidetone/config.yaml` > valor por defecto.

```yaml
salida: ~/Llamadas
idioma: es
motor: parakeet            # parakeet | voxtral

audio:
  yo: default              # o el node.name de una fuente
  ellos: default           # o el node.name de una salida; se captura su monitor
  frecuencia: 16000

segmentador:
  pausa_ms: 600            # silencio que cierra una frase
  previo_ms: 200           # audio anterior al inicio de la voz que se conserva
  minimo_ms: 250           # voz más corta que esto se descarta
  maximo_s: 20             # corte forzado

motores:
  parakeet:
    url: http://127.0.0.1:5092
    espera: 30s

diarizacion:
  activa: false            # todavía no está implementado: el programa avisa
  motor: parakeet

terminal:
  color: auto              # auto | yes | no
```

## Dependencias de Go

Lo mínimo, para que el binario sea estático (`CGO_ENABLED=0`):

- Biblioteca estándar para HTTP, JSON, `flag`, `log/slog`, `os/exec` y pruebas.
- Una librería de YAML: `gopkg.in/yaml.v3`.

Sin cgo no hay enlace directo con `libpipewire`: por eso la captura usa el proceso
`pw-record`.

## Decisiones de diseño y su porqué

| Decisión | Alternativa descartada | Porqué |
|---|---|---|
| Capturar con el proceso `pw-record` | Enlazar `libpipewire` con cgo | Funciona hoy, sin cgo, y el binario queda estático. La interfaz `Source` permite cambiarlo. |
| Todos los motores reciben audio continuo | Una interfaz para frases y otra para continuo | Un solo camino en el orquestador; el corte por pausas es asunto del motor que lo necesite. |
| Segmentar por energía | Silero VAD con ONNX Runtime | Con auriculares y canales separados la señal es limpia; ONNX obligaría a cgo. |
| Cola intermedia entre el grabador y el motor | Escribir en el motor desde el bucle de lectura | Si el motor se retrasa, la grabación se quedaría sin audio. Con la cola, el grabador nunca espera. |
| Diario de eventos y Markdown reescrito entero | Añadir líneas al Markdown según llegan | Los canales terminan sus frases desordenados; reescribir un fichero de pocos KB es barato y siempre queda ordenado. El diario resiste un corte de luz. |
| Un `resumen.json` por llamada | Calcular los agregados al vuelo | El resumen permite que `sidetone informe` juzgue una llamada ya terminada, sin volver a mirar nada. |
| No modificar `parakeet` | Hacer un fork | Menos mantenimiento. |
