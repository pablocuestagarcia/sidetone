// Package record crea la carpeta de una llamada, graba cada canal en su WAV y mantiene
// la ficha llamada.json.
//
// Una llamada ocupa una carpeta propia, con permisos 0700, llamada
// AAAA-MM-DD_HHMM_<titulo>. Dentro van yo.wav y ellos.wav (PCM de 16 bits, mono, a
// 16 kHz, permisos 0600), la ficha llamada.json y, si se pide al cerrar, la mezcla
// estéreo llamada.wav con «yo» a la izquierda y «ellos» a la derecha.
//
// Cada canal graba con un Recorder que copia las muestras a una cola propia y las
// escribe en una goroutine aparte: un disco lento no frena al motor. La cola está
// acotada y, si se llena, Write se bloquea; nunca se descarta audio. Los errores de
// escritura son pegajosos y llevan el nombre del fichero.
//
// Los WAV se abren con el silencio inicial correspondiente al Offset del canal, de
// modo que la muestra n de cualquiera de los dos ocurre en el instante n/16000 de la
// llamada. La cabecera se corrige al cerrar y cada 30 s; si el programa muere, Repair
// la recalcula a partir del tamaño real de los ficheros.
package record
