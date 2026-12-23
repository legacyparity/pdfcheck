package pdfread

import (
	"strings"
	"unicode/utf16"
)

// font is what text extraction needs from a PDF font.
type font struct {
	name     string
	type3    bool
	vertical bool
	spaces   []codespace // empty: one byte per code
	toUni    map[uint32]string
	enc      *[256]rune // simple fonts
	widths   map[uint32]float64
	dw       float64        // default width, text space units per unit font size
	std      map[rune]int16 // standard font widths, when the PDF gives none
	// Unknown is the number of codes drawn that had no Unicode value.
	unknown int
}

type codespace struct {
	n      int
	lo, hi uint32
}

type glyph struct {
	code  uint32
	bytes []byte // the code as written in the string
	text  string
	width float64 // text space units per unit font size
	space bool    // single-byte code 32: word spacing applies
}

func (f *File) loadFont(v any) *font {
	d := f.Dict(v)
	ft := &font{widths: map[uint32]float64{}}
	if d == nil {
		ft.std = std14Widths["Helvetica-Regular"]
		ft.enc = &standardEncoding
		ft.dw = 0.5
		return ft
	}
	base, _ := f.Resolve(d["BaseFont"]).(Name)
	ft.name = string(base)
	sub, _ := f.Resolve(d["Subtype"]).(Name)
	if tu, ok := f.Resolve(d["ToUnicode"]).(Stream); ok {
		if data, err := f.Decode(tu); err == nil {
			ft.toUni, _ = parseCMap(data)
		}
	}
	switch sub {
	case "Type0":
		enc := f.Resolve(d["Encoding"])
		switch e := enc.(type) {
		case Name:
			ft.spaces = []codespace{{2, 0, 0xFFFF}}
			ft.vertical = strings.HasSuffix(string(e), "-V")
		case Stream:
			if data, err := f.Decode(e); err == nil {
				_, ft.spaces = parseCMap(data)
			}
			if len(ft.spaces) == 0 {
				ft.spaces = []codespace{{2, 0, 0xFFFF}}
			}
		default:
			ft.spaces = []codespace{{2, 0, 0xFFFF}}
		}
		desc := f.Array(d["DescendantFonts"])
		cid := Dict(nil)
		if len(desc) > 0 {
			cid = f.Dict(desc[0])
		}
		ft.dw = 1
		if cid != nil {
			if v, ok := f.Num(cid["DW"]); ok {
				ft.dw = v / 1000
			}
			w := f.Array(cid["W"])
			for i := 0; i < len(w); {
				first, ok := f.Num(w[i])
				if !ok || i+1 >= len(w) {
					break
				}
				if arr, ok := f.Resolve(w[i+1]).(Array); ok {
					for k, x := range arr {
						if v, ok := f.Num(x); ok && k < 65536 {
							ft.widths[uint32(first)+uint32(k)] = v / 1000
						}
					}
					i += 2
					continue
				}
				if i+2 >= len(w) {
					break
				}
				last, _ := f.Num(w[i+1])
				v, _ := f.Num(w[i+2])
				for c := first; c <= last && c-first < 65536; c++ {
					ft.widths[uint32(c)] = v / 1000
				}
				i += 3
			}
		}
		return ft
	case "Type3":
		ft.type3 = true
	}
	// Simple fonts: base encoding and differences.
	enc := new([256]rune)
	if sub == "TrueType" || sub == "Type3" {
		*enc = winAnsiEncoding
	} else {
		*enc = standardEncoding
	}
	if strings.Contains(ft.name, "Symbol") || strings.Contains(ft.name, "Dingbats") {
		for i := range enc {
			enc[i] = 0
		}
	}
	switch e := f.Resolve(d["Encoding"]).(type) {
	case Name:
		*enc = baseEncoding(e, *enc)
	case Dict:
		if b, ok := f.Resolve(e["BaseEncoding"]).(Name); ok {
			*enc = baseEncoding(b, *enc)
		}
		code := 0
		for _, x := range f.Array(e["Differences"]) {
			switch t := f.Resolve(x).(type) {
			case int64:
				code = int(t)
			case float64:
				code = int(t)
			case Name:
				if code >= 0 && code < 256 {
					enc[code] = glyphRune(string(t))
				}
				code++
			}
		}
	}
	ft.enc = enc
	scale := 1.0 / 1000
	if ft.type3 {
		scale = 0.001
		if m := f.Array(d["FontMatrix"]); len(m) == 6 {
			if v, ok := f.Num(m[0]); ok {
				scale = v
			}
		}
	}
	firstChar, _ := f.Num(d["FirstChar"])
	for i, x := range f.Array(d["Widths"]) {
		if v, ok := f.Num(x); ok {
			ft.widths[uint32(int(firstChar)+i)] = v * scale
		}
	}
	if len(ft.widths) == 0 {
		ft.std = standardWidths(ft.name)
	}
	if fd := f.Dict(d["FontDescriptor"]); fd != nil {
		if v, ok := f.Num(fd["MissingWidth"]); ok {
			ft.dw = v * scale
		}
	}
	return ft
}

// standardWidths returns the widths of a standard font (Helvetica, Times,
// Courier and their styles) drawn without a Widths array.
func standardWidths(name string) map[rune]int16 {
	family := "Helvetica"
	switch {
	case strings.Contains(name, "Times"):
		family = "Times"
	case strings.Contains(name, "Courier"):
		family = "Courier"
	}
	style := "Regular"
	bold := strings.Contains(name, "Bold")
	italic := strings.Contains(name, "Italic") || strings.Contains(name, "Oblique")
	switch {
	case bold && italic:
		style = "BoldItalic"
	case bold:
		style = "Bold"
	case italic:
		style = "Italic"
	}
	return std14Widths[family+"-"+style]
}

func baseEncoding(n Name, def [256]rune) [256]rune {
	switch n {
	case "WinAnsiEncoding":
		return winAnsiEncoding
	case "MacRomanEncoding":
		return macRomanEncoding
	case "StandardEncoding":
		return standardEncoding
	}
	return def
}

// glyphRune maps a glyph name to Unicode: the Adobe Glyph List, then the
// uniXXXX and uXXXX[XX] conventions, then moreNames.
func glyphRune(n string) rune {
	if r, ok := glyphNames[n]; ok {
		return r
	}
	if i := strings.IndexByte(n, '.'); i > 0 {
		return glyphRune(n[:i])
	}
	hexv := func(s string) rune {
		var v rune
		for _, c := range s {
			switch {
			case c >= '0' && c <= '9':
				v = v*16 + c - '0'
			case c >= 'A' && c <= 'F':
				v = v*16 + c - 'A' + 10
			default:
				return 0
			}
		}
		return v
	}
	switch {
	case strings.HasPrefix(n, "uni") && len(n) == 7:
		return hexv(n[3:])
	case strings.HasPrefix(n, "u") && len(n) >= 5 && len(n) <= 7:
		return hexv(n[1:])
	}
	if moreNames != nil {
		return moreNames(n)
	}
	return 0
}

// moreNames can add ways to read glyph names that are not standard.
var moreNames func(string) rune

// decode splits a string into glyphs.
func (ft *font) decode(s []byte) []glyph {
	var out []glyph
	for i := 0; i < len(s); {
		n := 1
		if len(ft.spaces) > 0 {
			n = 0
			for _, cs := range ft.spaces {
				if i+cs.n > len(s) {
					continue
				}
				var c uint32
				for _, b := range s[i : i+cs.n] {
					c = c<<8 | uint32(b)
				}
				if c >= cs.lo && c <= cs.hi {
					n = cs.n
					break
				}
			}
			if n == 0 {
				n = min(len(s)-i, ft.spaces[0].n)
			}
		}
		var code uint32
		for _, b := range s[i : i+n] {
			code = code<<8 | uint32(b)
		}
		i += n
		g := glyph{code: code, bytes: s[i-n : i], space: n == 1 && code == 32}
		if t, ok := ft.toUni[code]; ok {
			g.text = t
		} else if ft.enc != nil && code < 256 && ft.enc[code] != 0 {
			g.text = string(ft.enc[code])
		} else {
			g.text = "�"
			ft.unknown++
		}
		if w, ok := ft.widths[code]; ok {
			g.width = w
		} else if ft.std != nil {
			for _, r := range g.text {
				g.width = float64(ft.std[r]) / 1000
				break
			}
		} else {
			g.width = ft.dw
		}
		out = append(out, g)
	}
	return out
}

// parseCMap reads a CMap stream: bfchar and bfrange entries (a ToUnicode
// map) and codespace ranges.
func parseCMap(data []byte) (map[uint32]string, []codespace) {
	m := map[uint32]string{}
	var spaces []codespace
	lx := &lexer{b: data}
	code := func(v any) (uint32, int, bool) {
		s, ok := v.(String)
		if !ok || len(s) == 0 || len(s) > 4 {
			return 0, 0, false
		}
		var c uint32
		for _, b := range s {
			c = c<<8 | uint32(b)
		}
		return c, len(s), true
	}
	text := func(v any) (string, bool) {
		s, ok := v.(String)
		if !ok {
			return "", false
		}
		u := make([]uint16, 0, len(s)/2)
		for i := 0; i+1 < len(s); i += 2 {
			u = append(u, uint16(s[i])<<8|uint16(s[i+1]))
		}
		return string(utf16.Decode(u)), true
	}
	mode := ""
	room := 1 << 19 // entries in all: a small damaged file must not ask for billions
	for n := 0; n < 1_000_000; n++ {
		t, err := lx.object()
		if err != nil {
			break
		}
		if k, ok := t.(keyword); ok {
			switch k {
			case "begincodespacerange", "beginbfchar", "beginbfrange":
				mode = string(k)
			case "endcodespacerange", "endbfchar", "endbfrange":
				mode = ""
			}
			continue
		}
		switch mode {
		case "begincodespacerange":
			lo, n1, ok1 := code(t)
			b, _ := lx.object()
			hi, _, ok2 := code(b)
			if ok1 && ok2 {
				spaces = append(spaces, codespace{n1, lo, hi})
			}
		case "beginbfchar":
			c, _, ok1 := code(t)
			b, _ := lx.object()
			if s, ok2 := text(b); ok1 && ok2 {
				m[c] = s
			}
		case "beginbfrange":
			lo, _, ok1 := code(t)
			b, _ := lx.object()
			hi, _, ok2 := code(b)
			dst, _ := lx.object()
			if !ok1 || !ok2 || hi < lo || hi-lo > 65535 || int(hi-lo) > room {
				continue
			}
			room -= int(hi-lo) + 1
			if arr, ok := dst.(Array); ok {
				for i, x := range arr {
					if s, ok := text(x); ok {
						m[lo+uint32(i)] = s
					}
				}
				continue
			}
			s, ok := text(dst)
			if !ok || s == "" {
				continue
			}
			rs := []rune(s)
			for c := lo; c <= hi; c++ {
				r := append([]rune(nil), rs...)
				r[len(r)-1] += rune(c - lo)
				m[c] = string(r)
			}
		}
	}
	return m, spaces
}
