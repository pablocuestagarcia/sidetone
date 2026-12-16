#!/usr/bin/env python3
"""Genera testdata/audio/generado/largo-14min.wav de forma determinista y sin red."""
from pathlib import Path
import array
import wave

AQUI = Path(__file__).resolve().parent
SALIDA = AQUI / "generado" / "largo-14min.wav"
DURACION_OBJETIVO_S = 14 * 60
PAUSA_S = 0.5
FRECUENCIA = 16000
FUENTES = [
    "en-01.wav", "en-02.wav", "en-03.wav",
    "es-01.wav", "es-02.wav", "es-03.wav", "es-04.wav",
    "ellos-dos-voces.wav", "llamada-ellos.wav", "llamada-yo.wav",
]

def leer_pcm16(ruta):
    with wave.open(str(ruta), "rb") as w:
        if (w.getnchannels(), w.getsampwidth(), w.getframerate()) != (1, 2, FRECUENCIA):
            raise SystemExit(f"Formato inesperado en {ruta}")
        datos = w.readframes(w.getnframes())
    pcm = array.array("h")
    pcm.frombytes(datos)
    return pcm

def main():
    pausa = array.array("h", [0]) * int(PAUSA_S * FRECUENCIA)
    clips = [(nombre, leer_pcm16(AQUI / nombre)) for nombre in FUENTES]
    objetivo = DURACION_OBJETIVO_S * FRECUENCIA
    salida = array.array("h")
    i = 0
    while len(salida) < objetivo:
        nombre, clip = clips[i % len(clips)]
        if salida:
            salida.extend(pausa)
        salida.extend(clip)
        i += 1
    if len(salida) > objetivo:
        del salida[objetivo:]
    SALIDA.parent.mkdir(parents=True, exist_ok=True)
    with wave.open(str(SALIDA), "wb") as w:
        w.setnchannels(1)
        w.setsampwidth(2)
        w.setframerate(FRECUENCIA)
        w.writeframes(salida.tobytes())
    print(f"{SALIDA}: {len(salida)/FRECUENCIA:.0f} s, {SALIDA.stat().st_size} bytes")

if __name__ == "__main__":
    main()
