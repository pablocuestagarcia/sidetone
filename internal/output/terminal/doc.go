// Package terminal muestra la llamada en vivo en el terminal.
//
// Cada intervención final se imprime como una línea que queda en el historial del terminal.
// Si Live es cierto, al pie se mantiene una zona viva con los parciales en curso y la barra
// de estado; se repinta como mucho a 10 Hz y solo cuando cambia algo. Todo se hace con
// secuencias ANSI, sin librería de interfaz de texto.
//
// El ancho de las líneas se consulta en cada repintado con Options.Width y se recorta por
// posiciones de pantalla, no por bytes, para que las tildes, los emojis y los caracteres CJK
// no descuadren ni se partan a la mitad.
package terminal
