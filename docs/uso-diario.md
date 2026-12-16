# Uso diario y solución de problemas

## Antes de la llamada

```bash
sidetone comprobar
```

Comprueba que PipeWire responde, que hay una fuente y una salida por defecto, que el
motor está en marcha y que queda espacio en el disco. Cada línea dice qué hacer si
falla. Si todo está en verde, se puede llamar.

Para ver los dispositivos disponibles:

```bash
sidetone dispositivos
```

## Durante la llamada

```bash
sidetone llamada --titulo "revisión del proyecto"
```

El terminal muestra lo que se dice, canal por canal. Ctrl+C para la primera vez para
la llamada: para de forma ordenada, vacía el motor y cierra los ficheros. Una segunda
vez sale de inmediato (código 130) cerrando solo los WAV: lo que no se haya transcrito
se recupera después.

## Después de la llamada

Cada llamada vive en su carpeta dentro de `salida:` (por defecto `~/Llamadas`):

```
2026-12-16_1815_revision-del-proyecto/
├── llamada.json      # ficha: inicio, fin, motor, idioma, dispositivos
├── yo.wav            # el micrófono
├── ellos.wav         # el monitor de la salida
├── transcripcion.md  # la llamada escrita
├── eventos.jsonl     # el diario: una línea por intervención
├── resumen.json      # los agregados: intervenciones, fallos, deriva, memoria…
├── informe.md        # el veredicto (se escribe con «sidetone informe»)
├── informe.json      # el mismo veredicto, para máquinas
└── sidetone.log      # el registro del programa
```

Para juzgar si la llamada ha ido bien:

```bash
sidetone informe ~/Llamadas/2026-12-16_1815_revision-del-proyecto
```

Devuelve 0 si todo está bien, 1 si hay avisos y 2 si algo falla. Cada comprobación
dice qué ha pasado: los dos WAV, el relleno por deriva, los tramos sin transcribir, los
cruces entre canales, los canales mudos, el retraso del motor y la memoria.

## Avisos que conviene conocer

- **El monitor recoge todo lo que suena.** El canal «ellos» es el monitor de la salida
  de audio: si reproduces música o un aviso por los altavoces, entra como «ellos».
  Con auriculares no pasa; con altavoces, la otra persona puede oír lo que suena en tu
  equipo.
- **Silenciar el micrófono en la aplicación de llamadas no lo silencia en la captura.**
  El programa captura el micrófono de verdad: para que no se grabe tu voz, silencia el
  micrófono en el sistema (en los ajustes de sonido) o usa auriculares.
- **Las llamadas se guardan en tu carpeta, no en el repositorio.** El texto transcrito
  es confidencial: por eso el registro (`sidetone.log`) nunca lo escribe.

## Problemas frecuentes

### Un canal sale mudo

El terminal lo dice al final: «2 intervenciones, 0 sin transcribir…». Si un canal no
tiene nada:

- Comprueba que el micrófono no está silenciado en los ajustes del sistema.
- Mira los niveles en `sidetone informe`: la comprobación «Los dos canales tienen voz»
  dice el nivel medio de cada uno.
- Si el canal es «ellos», mira el dispositivo: el monitor de la salida recoge lo que
  suena por la tarjeta, no lo que entra por el micrófono.

### El otro lado no se oye (o sale por el sitio equivocado)

- `sidetone dispositivos` lista las fuentes y salidas con un `*` en la predeterminada.
- Fíjala en la configuración:

```yaml
audio:
  yo: alsa_input.usb-046d_HD_Pro_Webcam_C920_05EE99AF-02.analog-stereo
  ellos: alsa_output.pci-0000_79_00.6.analog-stereo
```

### Los auriculares Bluetooth no funcionan

En esta máquina, los auriculares Bluetooth no sirven con sidetone: falta el módulo
`bluez5` de PipeWire (solo están los códecs de SPA). Se puede comprobar con
`spa-inspect` y se resuelve instalando el paquete de módulos de Bluetooth de PipeWire.
Mientras tanto, con auriculares de cable o con el micrófono de la cámara.

### El motor se ha caído

Si el servidor de transcripción se para a mitad de llamada, la grabación sigue: el tramo
queda marcado como «sin transcribir» en el Markdown y se recupera después:

```bash
sidetone retranscribir ~/Llamadas/2026-12-16_1815_revision-del-proyecto
```

Vuelve a pasar los dos WAV por el motor y rehace el Markdown. No toca el audio.

### El programa se ha muerto de golpe

Después de un `kill -9` o de un apagón, los WAV pueden quedar con la cabecera
provisional. Se arregla así:

```bash
sidetone reparar ~/Llamadas/2026-12-16_1815_revision-del-proyecto
```

Corrige las cabeceras y rehace el Markdown a partir del diario de eventos.

### Faltan tramos en el Markdown

Mira `resumen.json`: si `cola_descartada_s` es mayor que cero, el motor se retrasó y se
tiró audio *para el motor* (el WAV está completo). `sidetone retranscribir` lo
recupera. Si `deriva_insertado_ms` es grande, la captura perdió muestras y el hueco se
rellenó con silencio.

### El terminal no tiene color

La configuración dice `terminal.color: auto`: se usa el color si la salida es un
terminal. Si rediriges la salida a un fichero, no hay color (es lo normal). Se puede
forzar con `yes` o `no`.
