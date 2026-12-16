// Package timeline intercala los dos canales por hora, guarda el diario de eventos y
// avisa a las salidas.
//
// La línea de tiempo es la única dueña del estado de la llamada: una goroutine recibe los
// eventos de las dos sesiones del motor, los ordena por hora de inicio y reparte cada
// cambio a las salidas (terminal, Markdown y diario de eventos), que cumplen Sink.
//
// Las salidas no ordenan: reciben cada cambio en cuanto ocurre. El terminal imprime las
// intervenciones finales en el orden en que terminan; el Markdown y el diario mantienen su
// propia lista y la escriben ordenada.
package timeline
