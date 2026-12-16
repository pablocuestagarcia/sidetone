// Package markdown escribe el fichero Markdown de la llamada.
//
// El fichero tiene una cabecera con propiedades YAML, un título con la fecha y un párrafo
// por intervención agrupada. Se reescribe entero en cada intervención final y el cambio se
// hace con un fichero temporal y un renombrado, de modo que quien lo lea siempre ve una
// versión completa y ordenada por hora.
package markdown
