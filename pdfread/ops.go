package pdfread

import "strings"

// Op is one operator of a content stream with its operands, for readers
// that need the operators themselves (a validator, say). Inline images
// come as the operator "BI" with their dictionary as the only operand and
// the image data left out.
type Op struct {
	Name     string
	Operands []any
}

// Ops splits decoded content stream data into operators.
func Ops(data []byte) []Op {
	lx := &lexer{b: data}
	var out []Op
	var operands []any
	for n := 0; n < maxOps; n++ {
		t, err := lx.object()
		if err != nil {
			break
		}
		k, ok := t.(keyword)
		if !ok {
			if len(operands) < 64 {
				operands = append(operands, t)
			}
			continue
		}
		if k == "BI" {
			d := Dict{}
			for i := 0; i < 200; i++ {
				t, err := lx.object()
				if err != nil || t == keyword("ID") {
					break
				}
				if name, ok := t.(Name); ok {
					v, _ := lx.object()
					d[name] = v
				}
			}
			lx.p++
			for p := lx.p; p+2 <= len(lx.b); p++ {
				if lx.b[p] == 'E' && lx.b[p+1] == 'I' && p > lx.p && isSpace(lx.b[p-1]) && (p+2 == len(lx.b) || isSpace(lx.b[p+2]) || isDelim(lx.b[p+2])) {
					lx.p = p + 2
					break
				}
				if p+3 > len(lx.b) {
					lx.p = len(lx.b)
				}
			}
			out = append(out, Op{Name: "BI", Operands: []any{d}})
			operands = nil
			continue
		}
		out = append(out, Op{Name: string(k), Operands: operands})
		operands = nil
	}
	return out
}

// Font decodes the strings a content stream shows in one font.
type Font struct{ ft *font }

// FontOf reads a font dictionary (or a reference to one).
func (f *File) FontOf(v any) *Font { return &Font{f.loadFont(v)} }

// Char is one character code of a shown string.
type Char struct {
	Code  uint32
	Bytes []byte
	// Text is its Unicode value from the font's ToUnicode map or its
	// encoding; empty when the font gives none.
	Text  string
	Width float64 // advance from the font's widths, per unit of font size
}

// Decode splits a shown string into character codes.
func (fo *Font) Decode(s []byte) []Char {
	var out []Char
	for _, g := range fo.ft.decode(s) {
		t := g.text
		if t == "\uFFFD" {
			t = ""
		}
		out = append(out, Char{Code: g.code, Bytes: g.bytes, Text: t, Width: g.width})
	}
	return out
}

// HasToUnicode is true when the font has a ToUnicode entry for code.
func (fo *Font) HasToUnicode(code uint32) bool {
	_, ok := fo.ft.toUni[code]
	return ok
}

// Raw is the file's bytes as read.
func (f *File) Raw() []byte { return f.data }

// ToUnicode is what the font's ToUnicode map gives for code ("" if none).
func (fo *Font) ToUnicode(code uint32) string { return fo.ft.toUni[code] }

// EncodingNames gives the glyph names of a standard encoding by code:
// StandardEncoding, WinAnsiEncoding or MacRomanEncoding.
func EncodingNames(name string) [256]string {
	switch name {
	case "WinAnsiEncoding":
		return winAnsiNames
	case "MacRomanEncoding":
		return macRomanNames
	}
	return standardNames
}

const maxOps = 5_000_000 // operators and operands per page

// ListedRune is GlyphRune for the entries of the Adobe Glyph List itself,
// without the forms its rules derive (uni0041, u1F600, A.alt, f_i).
func ListedRune(name string) rune {
	if strings.ContainsAny(name, "._") {
		return 0
	}
	return glyphNames[name]
}

// GlyphRune maps a glyph name to its Unicode value (0 if unknown).
func GlyphRune(name string) rune { return glyphRune(name) }
