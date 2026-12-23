package pdfread

// Glyph names of the standard encodings, worked out from their Unicode
// values and the Adobe Glyph List: the shortest name for each character.
var standardNames, winAnsiNames, macRomanNames [256]string

func init() {
	best := map[rune]string{}
	for n, r := range glyphNames {
		if old, ok := best[r]; !ok || len(n) < len(old) || (len(n) == len(old) && n < old) {
			best[r] = n
		}
	}
	best[' '], best[0xA0], best[0xAD] = "space", "space", "hyphen"
	for _, t := range []struct {
		dst *[256]string
		src *[256]rune
	}{{&standardNames, &standardEncoding}, {&winAnsiNames, &winAnsiEncoding}, {&macRomanNames, &macRomanEncoding}} {
		for i, r := range t.src {
			if r != 0 {
				t.dst[i] = best[r]
			}
		}
	}
}
