package pdfcheck

import (
	"bytes"
	"encoding/binary"
	"regexp"
	"strconv"
	"strings"
)

// Embedded font programs, read far enough to answer the glyph rules:
// whether each code drawn has a glyph, the glyph's width and its name.

// ttProgram is a TrueType font program.
type ttProgram struct {
	numGlyphs  int
	unitsPerEm int
	ownWidths  int   // how many glyphs have a width entry; the rest repeat the last
	advances   []int // by glyph id
	cmaps      [][2]int
	sub        map[[2]int][]byte // subtables by platform and encoding
	names      []string          // post table names by glyph id, when given
}

func parseTrueType(b []byte) *ttProgram {
	if len(b) < 12 {
		return nil
	}
	n := int(binary.BigEndian.Uint16(b[4:]))
	tables := map[string][]byte{}
	for i := 0; i < n && 12+16*i+16 <= len(b); i++ {
		e := b[12+16*i:]
		off, ln := int(binary.BigEndian.Uint32(e[8:])), int(binary.BigEndian.Uint32(e[12:]))
		if off < 0 || ln < 0 || off+ln > len(b) {
			continue
		}
		tables[string(e[:4])] = b[off : off+ln]
	}
	p := &ttProgram{unitsPerEm: 1000, sub: map[[2]int][]byte{}}
	if h := tables["head"]; len(h) >= 20 {
		p.unitsPerEm = int(binary.BigEndian.Uint16(h[18:]))
		if p.unitsPerEm == 0 {
			p.unitsPerEm = 1000
		}
	}
	if m := tables["maxp"]; len(m) >= 6 {
		p.numGlyphs = int(binary.BigEndian.Uint16(m[4:]))
	}
	nh := 0
	if h := tables["hhea"]; len(h) >= 36 {
		nh = int(binary.BigEndian.Uint16(h[34:]))
	}
	p.ownWidths = nh
	if hm := tables["hmtx"]; nh > 0 {
		last := 0
		for g := 0; g < p.numGlyphs; g++ {
			if g < nh && 4*g+2 <= len(hm) {
				last = int(binary.BigEndian.Uint16(hm[4*g:]))
			}
			p.advances = append(p.advances, last)
		}
	}
	if c := tables["cmap"]; len(c) >= 4 {
		for i, cnt := 0, int(binary.BigEndian.Uint16(c[2:])); i < cnt && 4+8*i+8 <= len(c); i++ {
			e := c[4+8*i:]
			pl, en, off := int(binary.BigEndian.Uint16(e)), int(binary.BigEndian.Uint16(e[2:])), int(binary.BigEndian.Uint32(e[4:]))
			p.cmaps = append(p.cmaps, [2]int{pl, en})
			if off < len(c) {
				p.sub[[2]int{pl, en}] = c[off:]
			}
		}
	}
	if post := tables["post"]; len(post) >= 4 && binary.BigEndian.Uint32(post) == 0x00010000 {
		p.names = macGlyphNames[:]
	} else if len(post) >= 34 && binary.BigEndian.Uint32(post) == 0x00020000 {
		cnt := int(binary.BigEndian.Uint16(post[32:]))
		idx := make([]int, 0, cnt)
		for i := 0; i < cnt && 34+2*i+2 <= len(post); i++ {
			idx = append(idx, int(binary.BigEndian.Uint16(post[34+2*i:])))
		}
		var extra []string
		for q := 34 + 2*cnt; q < len(post); {
			l := int(post[q])
			if q+1+l > len(post) {
				break
			}
			extra = append(extra, string(post[q+1:q+1+l]))
			q += 1 + l
		}
		for _, k := range idx {
			switch {
			case k < len(macGlyphNames):
				p.names = append(p.names, macGlyphNames[k])
			case k-len(macGlyphNames) < len(extra):
				p.names = append(p.names, extra[k-len(macGlyphNames)])
			default:
				p.names = append(p.names, "")
			}
		}
	}
	return p
}

// lookup maps a character code through one cmap subtable (formats 0, 4, 6
// and 12); 0 when it is not there.
func (p *ttProgram) lookup(key [2]int, c int) int {
	s, ok := p.sub[key]
	if !ok || len(s) < 4 {
		return 0
	}
	switch binary.BigEndian.Uint16(s) {
	case 0:
		if c >= 0 && c < 256 && 6+c < len(s) {
			return int(s[6+c])
		}
	case 4:
		if len(s) < 14 {
			return 0
		}
		segs := int(binary.BigEndian.Uint16(s[6:])) / 2
		ends, starts, deltas, ranges := 14, 16+2*segs, 16+4*segs, 16+6*segs
		if len(s) < ranges+2*segs {
			return 0
		}
		for i := 0; i < segs; i++ {
			end, start := int(binary.BigEndian.Uint16(s[ends+2*i:])), int(binary.BigEndian.Uint16(s[starts+2*i:]))
			if c < start || c > end {
				continue
			}
			delta, ro := int(binary.BigEndian.Uint16(s[deltas+2*i:])), int(binary.BigEndian.Uint16(s[ranges+2*i:]))
			if ro == 0 {
				return (c + delta) & 0xFFFF
			}
			at := ranges + 2*i + ro + 2*(c-start)
			if at+2 > len(s) {
				return 0
			}
			g := int(binary.BigEndian.Uint16(s[at:]))
			if g == 0 {
				return 0
			}
			return (g + delta) & 0xFFFF
		}
	case 6:
		if len(s) < 10 {
			return 0
		}
		first, cnt := int(binary.BigEndian.Uint16(s[6:])), int(binary.BigEndian.Uint16(s[8:]))
		if c >= first && c < first+cnt && 10+2*(c-first)+2 <= len(s) {
			return int(binary.BigEndian.Uint16(s[10+2*(c-first):]))
		}
	case 12:
		if len(s) < 16 {
			return 0
		}
		n := int(binary.BigEndian.Uint32(s[12:]))
		for i := 0; i < n && 16+12*i+12 <= len(s); i++ {
			g := s[16+12*i:]
			a, z, gid := int(binary.BigEndian.Uint32(g)), int(binary.BigEndian.Uint32(g[4:])), int(binary.BigEndian.Uint32(g[8:]))
			if c >= a && c <= z {
				return gid + c - a
			}
		}
	}
	return 0
}

func (p *ttProgram) has(key [2]int) bool { _, ok := p.sub[key]; return ok }

// t1Program is a Type 1 font program: glyph names and widths.
type t1Program struct {
	widths   map[string]float64 // in glyph space units (normally 1/1000 em)
	encoding map[int]string     // the program's own encoding
	matrix   float64            // FontMatrix a, to convert widths to 1/1000 em
}

// eexec decrypts Type 1 encrypted data.
func eexec(b []byte, r uint16) []byte {
	out := make([]byte, len(b))
	for i, c := range b {
		out[i] = c ^ byte(r>>8)
		r = (uint16(c)+r)*52845 + 22719
	}
	return out
}

func parseType1(data []byte, l1, l2 int) *t1Program {
	if l1 <= 0 || l1 > len(data) {
		if i := bytes.Index(data, []byte("eexec")); i > 0 {
			l1 = i + 5
			for l1 < len(data) && (data[l1] == '\r' || data[l1] == '\n' || data[l1] == ' ') {
				l1++
			}
		} else {
			return nil
		}
	}
	if l2 <= 0 || l1+l2 > len(data) {
		l2 = len(data) - l1
	}
	clear, enc := data[:l1], data[l1:l1+l2]
	if len(enc) >= 4 && isHex(enc[:4]) {
		enc = unhex(enc)
	}
	p := &t1Program{widths: map[string]float64{}, encoding: map[int]string{}, matrix: 0.001}
	if i := bytes.Index(clear, []byte("/FontMatrix")); i >= 0 {
		f := bytes.Fields(bytes.Trim(clear[i+11:min(len(clear), i+80)], " [{"))
		if len(f) > 0 {
			if v, err := strconv.ParseFloat(strings.Trim(string(f[0]), "[{"), 64); err == nil && v != 0 {
				p.matrix = v
			}
		}
	}
	for _, m := range reDup.FindAllSubmatch(clear, -1) {
		if c, err := strconv.Atoi(string(m[1])); err == nil && c >= 0 && c < 256 {
			p.encoding[c] = string(m[2])
		}
	}
	if bytes.Contains(clear, []byte("/Encoding StandardEncoding")) {
		p.encoding = nil // the standard encoding
	}
	dec := eexec(enc, 55665)
	if len(dec) < 4 {
		return p
	}
	dec = dec[4:]
	lenIV := 4
	if i := bytes.Index(dec, []byte("/lenIV")); i >= 0 {
		f := bytes.Fields(dec[i+6 : min(len(dec), i+20)])
		if len(f) > 0 {
			if v, err := strconv.Atoi(string(f[0])); err == nil {
				lenIV = v
			}
		}
	}
	at := bytes.Index(dec, []byte("/CharStrings"))
	if at < 0 {
		return p
	}
	q := at + len("/CharStrings")
	// Skip to "begin".
	if b := bytes.Index(dec[q:], []byte("begin")); b >= 0 {
		q += b + 5
	}
	for q < len(dec) {
		for q < len(dec) && dec[q] != '/' {
			if bytes.HasPrefix(dec[q:], []byte("end")) && (q+3 == len(dec) || dec[q+3] <= ' ') {
				return p
			}
			q++
		}
		if q++; q > len(dec) {
			break
		}
		s := q
		for q < len(dec) && dec[q] > ' ' && dec[q] != '/' {
			q++
		}
		name := string(dec[s:q])
		for q < len(dec) && dec[q] == ' ' {
			q++
		}
		s = q
		for q < len(dec) && dec[q] >= '0' && dec[q] <= '9' {
			q++
		}
		n, err := strconv.Atoi(string(dec[s:q]))
		if err != nil {
			continue
		}
		q++ // space
		for q < len(dec) && dec[q] > ' ' {
			q++ // RD or -|
		}
		q++
		if q > len(dec) || n > len(dec)-q {
			return p
		}
		cs := eexec(dec[q:q+n], 4330)
		if lenIV >= 0 && lenIV <= len(cs) {
			cs = cs[lenIV:]
		}
		p.widths[name] = hsbwWidth(cs)
		q += n
	}
	return p
}

// hsbwWidth reads the width from a charstring's first operator (hsbw or
// sbw); -1 when it has none.
func hsbwWidth(cs []byte) float64 {
	var st []float64
	for i := 0; i < len(cs); {
		v := int(cs[i])
		switch {
		case v >= 32 && v <= 246:
			st = append(st, float64(v-139))
			i++
		case v >= 247 && v <= 250 && i+1 < len(cs):
			st = append(st, float64((v-247)*256+int(cs[i+1])+108))
			i += 2
		case v >= 251 && v <= 254 && i+1 < len(cs):
			st = append(st, float64(-(v-251)*256-int(cs[i+1])-108))
			i += 2
		case v == 255 && i+4 < len(cs):
			st = append(st, float64(int32(binary.BigEndian.Uint32(cs[i+1:]))))
			i += 5
		case v == 13: // hsbw: sbx wx
			if len(st) >= 2 {
				return st[1]
			}
			return -1
		case v == 12 && i+1 < len(cs) && cs[i+1] == 7: // sbw: sbx sby wx wy
			if len(st) >= 3 {
				return st[2]
			}
			return -1
		case v == 12 && i+1 < len(cs) && cs[i+1] == 12: // div
			if len(st) >= 2 {
				a, b := st[len(st)-2], st[len(st)-1]
				st = st[:len(st)-2]
				if b != 0 {
					st = append(st, a/b)
				}
			}
			i += 2
		default:
			return -1
		}
	}
	return -1
}

func isHex(b []byte) bool {
	for _, c := range b {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F' || c <= ' ') {
			return false
		}
	}
	return true
}

func unhex(b []byte) []byte {
	var out []byte
	hi := -1
	for _, c := range b {
		var v int
		switch {
		case c >= '0' && c <= '9':
			v = int(c - '0')
		case c >= 'a' && c <= 'f':
			v = int(c-'a') + 10
		case c >= 'A' && c <= 'F':
			v = int(c-'A') + 10
		default:
			continue
		}
		if hi < 0 {
			hi = v
		} else {
			out = append(out, byte(hi<<4|v))
			hi = -1
		}
	}
	return out
}

// The 258 standard Macintosh glyph names that post table format 2 indexes.
var macGlyphNames = strings.Fields(`.notdef .null nonmarkingreturn space exclam quotedbl numbersign dollar percent
ampersand quotesingle parenleft parenright asterisk plus comma hyphen period slash zero one two three four five
six seven eight nine colon semicolon less equal greater question at A B C D E F G H I J K L M N O P Q R S T U V W
X Y Z bracketleft backslash bracketright asciicircum underscore grave a b c d e f g h i j k l m n o p q r s t u v
w x y z braceleft bar braceright asciitilde Adieresis Aring Ccedilla Eacute Ntilde Odieresis Udieresis aacute
agrave acircumflex adieresis atilde aring ccedilla eacute egrave ecircumflex edieresis iacute igrave icircumflex
idieresis ntilde oacute ograve ocircumflex odieresis otilde uacute ugrave ucircumflex udieresis dagger degree
cent sterling section bullet paragraph germandbls registered copyright trademark acute dieresis notequal AE
Oslash infinity plusminus lessequal greaterequal yen mu partialdiff summation product pi integral ordfeminine
ordmasculine Omega ae oslash questiondown exclamdown logicalnot radical florin approxequal Delta guillemotleft
guillemotright ellipsis nonbreakingspace Agrave Atilde Otilde OE oe endash emdash quotedblleft quotedblright
quoteleft quoteright divide lozenge ydieresis Ydieresis fraction currency guilsinglleft guilsinglright fi fl
daggerdbl periodcentered quotesinglbase quotedblbase perthousand Acircumflex Ecircumflex Aacute Edieresis Egrave
Iacute Icircumflex Idieresis Igrave Oacute Ocircumflex apple Ograve Uacute Ucircumflex Ugrave dotlessi
circumflex tilde macron breve dotaccent ring cedilla hungarumlaut ogonek caron Lslash lslash Scaron scaron Zcaron
zcaron brokenbar Eth eth Yacute yacute Thorn thorn minus multiply onesuperior twosuperior threesuperior onehalf
onequarter threequarters franc Gbreve gbreve Idotaccent Scedilla scedilla Cacute cacute Ccaron ccaron dcroat`)

// reDup finds "dup <code> /<name> put" in a Type 1 encoding, spaces optional.
var reDup = regexp.MustCompile(`dup\s+(\d+)\s*/([^\s/\[\]{}()<>%]+)\s*put`)
