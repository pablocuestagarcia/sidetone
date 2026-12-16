# Sidetone

[![CI](https://github.com/pablocuestagarcia/sidetone/actions/workflows/ci.yml/badge.svg)](https://github.com/pablocuestagarcia/sidetone/actions/workflows/ci.yml)
[![Go](https://img.shields.io/badge/go-1.27-blue.svg)](https://go.dev/)

Programa en Go que captura a vez el micrófono («yo») y la salida de la tarjeta de sonido
(«ellos»), lo envía a un motor de transcripción local y muestra la llamada en el terminal
mientras ocurre. Guarda el audio de los dos canales y un fichero Markdown por llamada.

Todo se ejecuta en local: el audio no sale de la máquina.

## Estado

Versión 1.0.0. El programa está completo para su uso previsto: capturar una llamada,
transcribirla en vivo y guardar el audio, el Markdown y un informe de cómo ha ido.

Lo que **no** está: la diarización (repartir el canal de «ellos» entre hablantes) y el
motor Voxtral. La configuración los acepta y el programa avisa de que no hacen nada.

Documentación: [uso diario y solución de problemas](docs/uso-diario.md),
[arquitectura](docs/arquitectura.md) y [motores](docs/motores.md).

## Requisitos

- Linux con PipeWire (`pw-record`, `wpctl`, `pw-dump`).
- Go 1.27 o posterior para compilar.
- Un motor de transcripción: el servidor [`achetronic/parakeet`](https://github.com/achetronic/parakeet)
  en Docker, que es el motor por defecto.

## Compilar

```bash
make build      # binario estático en bin/sidetone
make test       # pruebas unitarias con -race
make ci         # formato, go vet, linter, pruebas y cobertura (mínimo 80 %)
make fuzz       # fuzzing corto del lector de WAV
make e2e        # prueba de extremo a extremo con PipeWire virtual (tarda ~40 s)
```

## Con Docker

```bash
make docker-build   # construye la imagen del programa
make up             # levanta el servidor de transcripción y el programa
make llamada        # hace una llamada con el programa dentro del contenedor
make docker-test    # comprueba que el contenedor funciona de verdad
make down           # para todo
```

El contenedor ve la sesión de audio del host: se monta el socket de PipeWire
(`/run/user/<uid>`) y el programa corre con el UID del usuario, así que las llamadas se
guardan en `~/Llamadas` con tus permisos. La imagen del servidor de transcripción está
fijada por su *digest*, de modo que el servidor que se levanta es siempre el mismo.

## Pruebas de extremo a extremo

`make e2e` monta dos salidas de audio virtuales con `pw-cli` y reproduce la llamada
simulada: el canal «yo» se captura del nodo que reproduce el audio y el «ellos» del
monitor de una salida virtual. Comprueba que la transcripción sale bien atribuida, que
el desfase entre los dos canales es el del guion y que `sidetone reparar` salva una
llamada cerrada de golpe. La prueba se salta con un mensaje claro si no hay PipeWire o
no está el servidor de transcripción.

## Servidor de transcripción

```bash
make parakeet       # levanta el contenedor y espera a que responda
make parakeet-stop  # lo para
```

## Órdenes

| Orden | Qué hace |
|---|---|
| `sidetone llamada` | Captura, graba y transcribe hasta Ctrl+C |
| `sidetone dispositivos` | Lista las fuentes y salidas de PipeWire |
| `sidetone comprobar` | Revisa lo que hace falta para poder llamar |
| `sidetone reproducir` | Pasa dos WAV por el programa como si fueran una llamada |
| `sidetone retranscribir` | Vuelve a transcribir una llamada grabada |
| `sidetone reparar` | Corrige los WAV y rehace el Markdown de una llamada |
| `sidetone informe` | Dictamina si una llamada grabada ha ido bien |
| `sidetone config` | Escribe un fichero de configuración de ejemplo |
| `sidetone version` | Muestra la versión y los motores disponibles |

Cada orden tiene su ayuda: `sidetone <orden> --help`.

### Códigos de salida

| Código | Significa |
|---|---|
| 0 | Todo bien |
| 1 | Error de uso o de configuración; en `informe`, avisos |
| 2 | Falta algo del entorno (PipeWire, motor, espacio); en `informe`, fallos |
| 3 | La llamada terminó con tramos sin transcribir |
| 130 | Parada inmediata (segunda señal) |

### `sidetone llamada`

```bash
sidetone llamada --titulo "revisión semanal" [--motor parakeet] [--idioma es] \
                 [--yo <dispositivo>] [--ellos <dispositivo>] [--sin-motor] \
                 [--estereo] [--depurar] [--salida <carpeta>]
```

La primera señal (`Ctrl+C` o `SIGTERM`) para la llamada de forma ordenada: se cierran
las fuentes, el motor transcribe lo que queda, se escribe el Markdown y se cierra la
grabación. La segunda señal sale de inmediato.

### `sidetone comprobar`

Revisa que estén `pw-record`, PipeWire, los dispositivos por defecto, el motor y el
espacio en disco. Cada fallo dice cómo arreglarlo. Códigos de salida: 0 si todo va bien,
2 si falta algo del entorno.

### `sidetone reproducir`

```bash
sidetone reproducir --yo a.wav --ellos b.wav [--rapido] [--motor parakeet] [--salida <carpeta>]
```

Pasa los dos WAV por el mismo orquestador que una llamada real. Con `--rapido` va lo más
rápido posible en vez de a velocidad real.

### `sidetone informe`

```bash
sidetone informe <carpeta>
```

Lee una llamada ya grabada (el `resumen.json`, el diario y los dos WAV) y dictamina si
ha ido bien: los dos WAV y su duración, el relleno por deriva, los tramos sin
transcribir, los cruces entre canales, los canales mudos, el retraso del motor y la
memoria. Deja `informe.md` e `informe.json` en la carpeta y devuelve 0 si todo está
bien, 1 si hay avisos y 2 si algo falla.

### `sidetone retranscribir` y `sidetone reparar`

```bash
sidetone retranscribir <carpeta> [--motor parakeet]
sidetone reparar <carpeta>
```

`retranscribir` vuelve a pasar los WAV de la carpeta por el motor y regenera el
Markdown. `reparar` corrige las cabeceras de los WAV y reconstruye el Markdown a partir
del diario `eventos.jsonl`.

## Configuración

Se lee de `~/.config/sidetone/config.yaml`. La precedencia es:

**opción de la línea de órdenes > variable de entorno `SIDETONE_*` > fichero > valor por defecto**

```yaml
salida: ~/Llamadas        # carpeta de las llamadas
idioma: es                # es o en
motor: parakeet           # motor de transcripción
audio:
  yo: default             # micrófono
  ellos: default          # monitor de la salida
  frecuencia: 16000
segmentador:
  pausa_ms: 600
  previo_ms: 200
  minimo_ms: 250
  maximo_s: 20
motores:
  parakeet:
    url: http://127.0.0.1:5092
    espera: 30s
terminal:
  color: auto             # auto, yes o no
```

Para tener un fichero de ejemplo comentado en casa:

```bash
sidetone config --salida ~/.config/sidetone/config.yaml
```

## Salida de una llamada

Cada llamada se guarda en una carpeta propia bajo la carpeta de salida:

```
2026-12-16_1015_revisión semanal/
├── llamada.json      # ficha: título, inicio, fin, motor, idioma y offsets
├── yo.wav            # canal del micrófono
├── ellos.wav         # canal del monitor de la salida
├── transcripcion.md  # la llamada escrita, por turnos
├── eventos.jsonl     # diario: una línea por intervención final o fallo
├── resumen.json      # agregados: intervenciones, fallos, deriva, cola, memoria…
├── informe.md        # veredicto de «sidetone informe»
├── informe.json      # el mismo veredicto, para máquinas
└── sidetone.log      # registro del programa (sin el texto transcrito)
```

El Markdown se reescribe de forma atómica en cada final, así que nunca se ve a medias.
El diario se sincroniza a disco en cuanto se escribe, así que de él se puede rehacer el
Markdown aunque el programa muera de golpe.
