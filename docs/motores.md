# Motores de transcripción

Un motor es lo que convierte el audio en texto. El programa habla con todos ellos
mediante la misma interfaz, así que se pueden cambiar sin tocar nada más.

## Contrato que cumple todo motor

```go
type Engine interface {
    Name() string
    Capabilities() Capabilities
    Check(ctx context.Context) error
    Open(ctx context.Context, o SessionOptions) (Session, error)
}

type Session interface {
    Write(pcm []int16) error
    Events() <-chan Event
    Close() error
}
```

Lo que significa cada cosa, en la práctica:

- `Write` recibe PCM16 mono a 16 kHz, sin huecos, en bloques de 20 ms. **No debe
  bloquear más de lo que dura el bloque**: si el backend va lento, el motor tiene que
  guardarse el audio él mismo (hasta 60 s) y avisar con un evento `Failed` si se pasa.
- `Events` entrega `Partial` (provisional), `Final` (definitivo) y `Failed` (un tramo
  que no se pudo transcribir). El parcial y su final comparten ID.
- `Close` procesa lo pendiente, espera al backend y cierra `Events`. Se puede llamar
  dos veces y, si nadie lee, no se cuelga.
- `Check` se llama al arrancar la llamada: si falla, la llamada no empieza.
- `Open` recibe el idioma y el `Offset` del canal: las horas de los eventos tienen que
  incluir ese retraso.

Hay una batería de contrato en `internal/engine/enginetest` que comprueba todo esto.
Un motor nuevo la tiene que pasar:

```go
func TestMiMotor(t *testing.T) {
    enginetest.Run(t, func(t *testing.T) enginetest.Harness {
        return enginetest.Harness{
            Engine:   NewMiMotor(...),
            Say:      ...,
            Fail:     ...,
            Delay:    ...,
            Received: ...,
        }
    })
}
```

## Motor Parakeet (por defecto)

El servidor [`achetronic/parakeet`](https://github.com/achetronic/parakeet) corre en
Docker y expone:

- `GET /health` → `{"status":"ok"}`.
- `POST /v1/audio/transcriptions` con `multipart/form-data`: el fichero (`file`), el
  idioma (`language`, por defecto `en`) y `response_format=verbose_json`. La respuesta
  es `{"task","language","duration","text","segments":[{"start","end","text",…}]}`
  con los tiempos en segundos relativos al audio enviado.

Cómo trabaja la sesión:

1. El audio entra en el segmentador (`internal/vad`), que corta por pausas.
2. Cada frase se envía al servidor en una petición HTTP, con un reintento si hay error
   de transporte, espera agotada, 429 o 5xx.
3. Cada `segment` de la respuesta es una intervención con su hora; si no hay
   `segments` pero sí `text`, la frase entera es una intervención.
4. Si la frase no cabe en la cola (60 s de audio), se descartan las frases más
   antiguas y se avisa con `Failed`: el audio sigue en el WAV y se recupera con
   `sidetone retranscribir`.

Configuración:

```yaml
motores:
  parakeet:
    url: http://127.0.0.1:5092
    espera: 30s
```

La clave de API, si la hubiera, se lee de `PARAKEET_API_KEY`, nunca del fichero de
configuración.

## Motor falso

`internal/engine/fake` es un motor de mentira que sigue un guion: emite las
intervenciones que se le pasan cuando el reloj de muestras llega a su hora. Sirve para
probar el programa entero sin servidor, y es el que usan las pruebas de la CLI.

## Cómo añadir un motor

1. Crea el paquete `internal/engine/mi-motor`.
2. Implementa `Engine` y `Session`.
3. Registra el motor en su `init()`:

```go
func init() {
    engine.Register("mi-motor", func(cfg map[string]any) (engine.Engine, error) {
        return New(cfg)
    })
}
```

4. Añade la importación en `cmd/sidetone/main.go`:

```go
import _ "github.com/pablocuestagarcia/sidetone/internal/engine/mi-motor"
```

5. Escribe la prueba de contrato con `enginetest.Run` y las pruebas propias.

La configuración del motor llega en `map[string]any`: la sección `motores.<nombre>` del
fichero YAML más las variables `SIDETONE_MOTORES_<MOTOR>_<CLAVE>`, con el nombre del
motor en mayúsculas y guiones bajos.

## Diarización

La interfaz `internal/diarize` reparte el canal de «ellos» entre hablantes. Está
definida pero **no implementada**: la configuración acepta `diarizacion.activa` y el
programa avisa de que todavía no hace nada, en vez de dar la impresión de que sí.
