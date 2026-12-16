# Registro de cambios

## 1.0.0 (2026-12-16)

Primera versión estable: el programa captura una llamada, la transcribe mientras
ocurre, guarda el audio de los dos canales y dictamina cómo ha ido.

### Añadido

- `sidetone informe CARPETA`: dictamina si una llamada grabada ha ido bien (WAV y su
  duración, deriva, tramos sin transcribir, cruces entre canales, canales mudos,
  retraso del motor y memoria) y deja `informe.md` e `informe.json`.
- `resumen.json` por llamada: los agregados que usa el informe.
- El registro de la llamada cuenta la historia: cada intervención, la cola del motor,
  la deriva de la captura, los niveles por canal, la memoria y un resumen al final. El
  texto transcrito no se escribe nunca.
- Pruebas de extremo a extremo con PipeWire virtual (`make e2e`): la llamada simulada
  se pasa por el programa de verdad, con dos salidas de audio virtuales.
- CI en GitHub Actions: lint, pruebas con detector de carreras, cobertura con umbral
  mínimo del 80 %, fuzzing, integración contra el servidor de transcripción y
  `govulncheck`. Dependabot para el módulo de Go y las acciones.
- Imagen del programa y despliegue con Docker Compose: el servidor de transcripción con
  la imagen fijada por *digest* y el programa con el socket de PipeWire montado.
- Documentación: [uso diario](docs/uso-diario.md), [arquitectura](docs/arquitectura.md)
  y [motores](docs/motores.md).

### Corregido

- Al pulsar Ctrl+C se perdía la última intervención: las sesiones del motor usaban el
  contexto de la llamada, así que se abortaba la petición en vuelo.
- El grabador y el motor compartían bucle: si el motor se retrasaba, la grabación se
  quedaba sin audio. Ahora van en goroutines distintas con una cola intermedia.
- `sidetone retranscribir` fallaba pidiendo la carpeta de salida de las llamadas.
- Las opciones después del posicional no se aceptaban (`retranscribir CARPETA --motor M`).
- La diarización venía activada por defecto sin hacer nada: ahora avisa.

### Sin hacer (queda fuera de la 1.0)

- Diarización: repartir el canal de «ellos» entre hablantes.
- Motor Voxtral Realtime y comparativa de motores.
- Parciales con Parakeet.
- Interfaz gráfica, resumen con un LLM, cancelación de eco, macOS y Windows.
