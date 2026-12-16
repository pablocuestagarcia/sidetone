package terminal

import "unicode"

// anchoRune devuelve las posiciones de pantalla que ocupa un carácter: dos para los emojis y
// los caracteres CJK, cero para las marcas combinantes y los caracteres de formato, y una
// para el resto.
func anchoRune(r rune) int {
	if r == 0 || r < 0x20 || (r >= 0x7f && r < 0xa0) {
		return 0
	}
	// Marcas combinantes, selectores de variación y caracteres de formato como el ZWJ.
	if unicode.Is(unicode.Mn, r) || unicode.Is(unicode.Me, r) || unicode.Is(unicode.Cf, r) {
		return 0
	}
	if (r >= 0xfe00 && r <= 0xfe0f) || (r >= 0xe0100 && r <= 0xe01ef) {
		return 0
	}
	if esAncho(r) {
		return 2
	}
	return 1
}

// esAncho indica si un carácter ocupa dos posiciones. Cubre los bloques CJK, hangul,
// kana, formas de ancho completo y los emojis de presentación ancha más habituales.
func esAncho(r rune) bool {
	switch {
	case r >= 0x1100 && r <= 0x115f, // hangul jamo
		r == 0x2329 || r == 0x232a,
		r >= 0x2e80 && r <= 0x303e, // radicales y puntuación CJK
		r >= 0x3041 && r <= 0x33ff, // hiragana, katakana y compatibilidad
		r >= 0x3400 && r <= 0x4dbf, // CJK extensión A
		r >= 0x4e00 && r <= 0x9fff, // CJK unificado
		r >= 0xa000 && r <= 0xa4cf, // yi
		r >= 0xa960 && r <= 0xa97f,
		r >= 0xac00 && r <= 0xd7a3, // hangul
		r >= 0xf900 && r <= 0xfaff, // CJK compatibilidad
		r >= 0xfe10 && r <= 0xfe19,
		r >= 0xfe30 && r <= 0xfe6f,
		r >= 0xff00 && r <= 0xff60, // ancho completo
		r >= 0xffe0 && r <= 0xffe6,
		r >= 0x1f000 && r <= 0x1faff, // emojis y símbolos
		r >= 0x20000 && r <= 0x3fffd: // CJK B y siguientes
		return true
	}
	// Emojis fuera del bloque principal que el terminal suele pintar con dos posiciones.
	switch {
	case r >= 0x231a && r <= 0x231b,
		r >= 0x23e9 && r <= 0x23ec,
		r == 0x23f0 || r == 0x23f3,
		r >= 0x25fd && r <= 0x25fe,
		r >= 0x2614 && r <= 0x2615,
		r >= 0x2648 && r <= 0x2653,
		r == 0x267f || r == 0x2693 || r == 0x26a1,
		r >= 0x26aa && r <= 0x26ab,
		r >= 0x26bd && r <= 0x26be,
		r >= 0x26c4 && r <= 0x26c5,
		r == 0x26ce || r == 0x26d4 || r == 0x26ea,
		r >= 0x26f2 && r <= 0x26f3,
		r == 0x26f5 || r == 0x26fa || r == 0x26fd,
		r == 0x2705 || (r >= 0x270a && r <= 0x270b) || r == 0x2728,
		r == 0x274c || r == 0x274e,
		r >= 0x2753 && r <= 0x2755,
		r == 0x2757,
		r >= 0x2795 && r <= 0x2797,
		r == 0x27b0 || r == 0x27bf,
		r >= 0x2b1b && r <= 0x2b1c,
		r == 0x2b50 || r == 0x2b55:
		return true
	}
	return false
}

// recortar deja el texto en las posiciones de pantalla indicadas, sin partir caracteres.
func recortar(s string, width int) string {
	if width <= 0 {
		return ""
	}
	var b []rune
	usadas := 0
	for _, r := range s {
		w := anchoRune(r)
		if w > 0 && usadas+w > width {
			break
		}
		b = append(b, r)
		usadas += w
	}
	return string(b)
}
