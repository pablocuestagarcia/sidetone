# Audios de prueba de sidetone

Corpus de audios con texto de referencia para las pruebas de transcripción, intercalado y diarización de sidetone. Todos los WAV están a **16 kHz, mono, PCM de 16 bits**.

## Origen, licencia y atribución

Todo el material hablado procede de **FLEURS** (`google/fleurs` en Hugging Face):

- Configuraciones usadas: `es_419` (español) y `en_us` (inglés).
- Splits usados: `dev` en español y `validation` en inglés.
- Licencia: [Creative Commons Attribution 4.0 International (CC BY 4.0)](https://creativecommons.org/licenses/by/4.0/).
- Atribución y cita (según la ficha del conjunto de datos):

  > Conneau, Alexis; Ma, Min; Khanuja, Simran; Zhang, Yu; Axelrod, Vera; Dalmia, Siddharth; Riesa, Jason; Rivera, Clara; Bapna, Ankur. «FLEURS: Few-shot Learning Evaluation of Universal Representations of Speech». arXiv:2205.12446 (2022). https://arxiv.org/abs/2205.12446

Los ficheros originales de FLEURS son WAV float32 de 16 kHz y mono; aquí se han convertido a PCM entero de 16 bits y, en los audios compuestos, se han concatenado con pausas de silencio. No se ha modificado el contenido de las locuciones. Los clips se identifican por el `id` de frase de FLEURS y por el nombre del fichero de audio original.

**Limitación importante de FLEURS:** el conjunto de datos no publica identificadores de hablante. Por eso no se puede garantizar que varios ficheros distintos sean de la misma persona. En la llamada simulada se ha usado el mismo género en cada canal (hombre para `yo`, mujer para `ellos`) como aproximación; en `ellos-dos-voces.wav` los dos hablantes son de géneros distintos según el campo `gender`, lo que garantiza que son personas distintas.

## Frases cortas en español

Para WER en español y pruebas del segmentador. Cada WAV tiene su `.txt` con la transcripción normalizada exacta.

| Fichero | Duración | Origen (config / split / id / fichero / género) | Para qué sirve |
|---|---:|---|---|
| `es-01.wav` | 14,28 s | `es_419` / `dev` / id 1635 / `4151236193246321517.wav` / MALE | WER en español; frase larga |
| `es-02.wav` | 7,26 s | `es_419` / `dev` / id 1551 / `809628312584936889.wav` / FEMALE | WER en español; frase corta |
| `es-03.wav` | 9,66 s | `es_419` / `dev` / id 1569 / `9132359738133842351.wav` / MALE | WER en español; frase media |
| `es-04.wav` | 13,98 s | `es_419` / `dev` / id 1573 / `15269603754875748715.wav` / FEMALE | WER en español; frase larga |

## Frases cortas en inglés

Para WER en inglés. Cada WAV tiene su `.txt` con la transcripción normalizada exacta.

| Fichero | Duración | Origen (config / split / id / fichero / género) | Para qué sirve |
|---|---:|---|---|
| `en-01.wav` | 6,54 s | `en_us` / `validation` / id 1548 / `10010138729160973689.wav` / male | WER en inglés; frase corta |
| `en-02.wav` | 7,92 s | `en_us` / `validation` / id 1510 / `1009709090964908274.wav` / male | WER en inglés; frase media |
| `en-03.wav` | 10,02 s | `en_us` / `validation` / id 1595 / `10290896634244679159.wav` / female | WER en inglés; frase larga |

## Llamada simulada

- `llamada-yo.wav` y `llamada-ellos.wav`: dos canales de **126,06 s** (misma longitud exacta, 2 016 960 muestras cada uno).
- Construcción: 10 turnos alternos, 5 de `yo` y 5 de `ellos`, sin solape, con **900 ms de silencio** entre turnos. Cada canal contiene el audio de sus turnos y silencio en los del otro canal. La llamada empieza en el primer turno (inicio 0 ms).
- `yo`: 5 clips de `es_419`/`dev` de género MALE; `ellos`: 5 clips de `es_419`/`dev` de género FEMALE. Como FLEURS no da identificador de hablante, no se puede verificar que los cinco clips de un canal sean de la misma persona; se ha mantenido el género constante en cada canal.
- `llamada-guion.tsv`: una fila por turno, sin cabecera, con columnas `canal`, `inicio_ms`, `fin_ms`, `texto` separadas por tabuladores.

Clips usados en la llamada:

| Canal | Turno | Clip de FLEURS (id / fichero / género) | Duración |
|---|---:|---|---:|
| `yo` | 1 | 1603 / `1348280729357499175.wav` / MALE | 12,00 s |
| `ellos` | 2 | 1516 / `10361147817044300684.wav` / FEMALE | 11,82 s |
| `yo` | 3 | 1536 / `9339556618420255574.wav` / MALE | 12,00 s |
| `ellos` | 4 | 1657 / `892663350397088590.wav` / FEMALE | 11,76 s |
| `yo` | 5 | 1579 / `12038955361254221352.wav` / MALE | 11,94 s |
| `ellos` | 6 | 1595 / `1724246153888262069.wav` / FEMALE | 11,70 s |
| `yo` | 7 | 1625 / `12291114565197572410.wav` / MALE | 11,88 s |
| `ellos` | 8 | 1649 / `15307486077870336096.wav` / FEMALE | 11,52 s |
| `yo` | 9 | 1544 / `7794739255980215433.wav` / MALE | 11,88 s |
| `ellos` | 10 | 1634 / `17123705031998772740.wav` / FEMALE | 11,46 s |

## Diarización: dos voces «ellos»

- `ellos-dos-voces.wav`: **56,74 s**, 8 turnos alternos A/B con **1,0 s de silencio** entre turnos.
- `A` es un hablante hombre y `B` una hablante mujer, según el campo `gender` de FLEURS; al ser de géneros distintos son personas distintas con certeza (esta es la limitación de FLEURS: no hay ID de hablante, y se ha elegido el par por género). Se alternan 4 turnos de cada uno.
- `ellos-dos-voces.txt`: texto de referencia de todos los turnos en orden (unidos por espacios).
- `ellos-dos-voces-turnos.tsv`: una fila por turno, sin cabecera, con columnas `hablante`, `inicio_ms`, `fin_ms`, `texto`.

| Hablante | Turno | Clip de FLEURS (id / fichero / género) | Duración |
|---|---:|---|---:|
| A (hombre) | 1 | 1659 / `1117069152014383599.wav` / MALE | 6,36 s |
| B (mujer) | 2 | 1587 / `9072175803483717623.wav` / FEMALE | 6,48 s |
| A (hombre) | 3 | 1545 / `11246039338847509796.wav` / MALE | 6,36 s |
| B (mujer) | 4 | 1554 / `9503684755265891051.wav` / FEMALE | 6,36 s |
| A (hombre) | 5 | 1577 / `9112831776083636504.wav` / MALE | 6,24 s |
| B (mujer) | 6 | 1582 / `2572372527541764304.wav` / FEMALE | 6,24 s |
| A (hombre) | 7 | 1612 / `5876113140235381044.wav` / MALE | 6,12 s |
| B (mujer) | 8 | 1515 / `16255658476875547265.wav` / FEMALE | 5,58 s |

## Audio largo (más de 13 min)

No se versiona: se genera con `testdata/audio/generar-largo.py`, que concatena de forma determinista y sin descargas los WAV guardados en esta carpeta con pausas de 0,5 s hasta obtener exactamente 14 min (840 s, 26 880 044 bytes). El resultado va a `testdata/audio/generado/largo-14min.wav`, ruta ignorada por git.

```bash
python3 testdata/audio/generar-largo.py
```

## Silencio y ruido

No hay ficheros de silencio ni de ruido: las pruebas de VAD los generan por código, como indica el plan.
