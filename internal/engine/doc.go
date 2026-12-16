// Package engine define el contrato de los motores de transcripción y su registro.
//
// Un motor convierte audio continuo en intervenciones con hora. El resto del programa no
// sabe qué motor hay detrás: el orquestador abre una sesión por canal, le escribe el audio
// según llega y lee los eventos.
//
// Un motor por frases (Parakeet) lleva dentro el segmentador y pide al servidor una
// transcripción por frase, así que sus eventos son todos Final. Un motor en continuo
// (Voxtral) reenvía el audio según llega y emite Partial mientras se habla y Final al
// cerrar la intervención. Lo que los distingue para el resto del programa es
// Capabilities().Streaming.
//
// # El contrato
//
// Lo comprueba el paquete enginetest, que todo motor pasa en sus pruebas:
//
//  1. Open devuelve una sesión por canal y dos sesiones a la vez no se estorban.
//  2. Write acepta bloques de cualquier tamaño, no espera al backend y no retiene el
//     búfer que recibe.
//  3. Cada intervención termina en exactamente un evento Final o Failed. Los Partial de
//     una intervención llevan el mismo ID que su Final, y los ID no se repiten en un
//     canal, ni entre sesiones distintas de la misma llamada.
//  4. Start y End están en tiempo de la llamada (incluyen el Offset del canal), Start es
//     menor que End y los finales de un canal salen en orden.
//  5. El silencio no produce eventos.
//  6. Close vacía lo pendiente, emite los finales que falten y cierra Events. Llamarlo dos
//     veces no falla, y llamarlo sin nadie leyendo Events no se queda bloqueado.
//  7. Cancelar el contexto corta la sesión en menos de 2 s.
//  8. Un error del backend produce Failed con el tramo de tiempo afectado; la sesión sigue
//     aceptando audio.
//
// # Cómo añadir un motor
//
//  1. Crear internal/engine/<nombre> con un tipo que cumpla Engine.
//  2. Registrarlo en su init: engine.Register("<nombre>", New).
//  3. Importar el paquete con _ desde cmd/sidetone.
//  4. Añadir su bloque en «motores:» de la configuración.
//  5. Pasar enginetest.Run en sus pruebas.
package engine
