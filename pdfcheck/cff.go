package pdfcheck

import (
	"encoding/binary"
	"errors"
	"math"
	"strconv"
	"strings"
)

// cffProgram is a compact font program (CFF, Adobe Technical Note 5176): the
// glyphs it holds, their names or CIDs, and their widths.
type cffProgram struct {
	cid      bool
	names    []string    // by glyph id; for a font that is not CID-keyed
	cids     map[int]int // CID -> glyph id, for one that is
	byName   map[string]int
	encoding map[int]string // the program's own encoding; nil: StandardEncoding
	expert   bool           // it has the expert encoding, which is not read
	widths   []float64      // by glyph id, in 1/1000 em; NaN when not found
}

var errCFF = errors.New("unreadable CFF font program")

// cffIndex reads an INDEX at p and gives its items and where it ends.
func cffIndex(b []byte, p int) ([][]byte, int, error) {
	if p < 0 || p+2 > len(b) {
		return nil, 0, errCFF
	}
	n := int(binary.BigEndian.Uint16(b[p:]))
	if n == 0 {
		return nil, p + 2, nil
	}
	if p+3 > len(b) {
		return nil, 0, errCFF
	}
	size := int(b[p+2])
	at := p + 3
	data := at + (n+1)*size - 1
	if size < 1 || size > 4 || data > len(b) {
		return nil, 0, errCFF
	}
	offset := func(i int) int {
		v := 0
		for _, c := range b[at+i*size : at+(i+1)*size] {
			v = v<<8 | int(c)
		}
		return v
	}
	items := make([][]byte, n)
	for i := range items {
		x, y := data+offset(i), data+offset(i+1)
		if x <= data-1 || y < x || y > len(b) {
			return nil, 0, errCFF
		}
		items[i] = b[x:y]
	}
	return items, data + offset(n), nil
}

// cffDict reads a DICT: operator -> operands. Two-byte operators are 1200+n.
func cffDict(b []byte) map[int][]float64 {
	d := map[int][]float64{}
	var st []float64
	for i := 0; i < len(b); {
		v := int(b[i])
		switch {
		case v <= 21:
			op := v
			i++
			if v == 12 && i < len(b) {
				op = 1200 + int(b[i])
				i++
			}
			d[op] = st
			st = nil
		case v == 28 && i+2 < len(b):
			st = append(st, float64(int16(binary.BigEndian.Uint16(b[i+1:]))))
			i += 3
		case v == 29 && i+4 < len(b):
			st = append(st, float64(int32(binary.BigEndian.Uint32(b[i+1:]))))
			i += 5
		case v == 30: // a decimal number, two characters a byte
			var s strings.Builder
			done := false
			for i++; i < len(b) && !done; i++ {
				for _, n := range []byte{b[i] >> 4, b[i] & 15} {
					if n == 15 {
						done = true
						break
					}
					s.WriteString([]string{"0", "1", "2", "3", "4", "5", "6", "7", "8", "9", ".", "E", "E-", "", "-"}[n])
				}
			}
			x, _ := strconv.ParseFloat(s.String(), 64)
			st = append(st, x)
		case v >= 32 && v <= 246:
			st = append(st, float64(v-139))
			i++
		case v >= 247 && v <= 250 && i+1 < len(b):
			st = append(st, float64((v-247)*256+int(b[i+1])+108))
			i += 2
		case v >= 251 && v <= 254 && i+1 < len(b):
			st = append(st, float64(-(v-251)*256-int(b[i+1])-108))
			i += 2
		default:
			i++
		}
	}
	return d
}

func first(v []float64, or float64) float64 {
	if len(v) > 0 {
		return v[0]
	}
	return or
}

// cffPrivate is what a Private DICT says about widths.
type cffPrivate struct {
	def, nominal float64
	subrs        [][]byte
}

func parseCFF(b []byte) (*cffProgram, error) {
	// An OpenType file holds the program in its CFF table.
	if len(b) > 12 && string(b[:4]) == "OTTO" {
		n := int(binary.BigEndian.Uint16(b[4:]))
		for i := 0; i < n && 12+16*i+16 <= len(b); i++ {
			e := b[12+16*i:]
			off, ln := int(binary.BigEndian.Uint32(e[8:])), int(binary.BigEndian.Uint32(e[12:]))
			if string(e[:4]) == "CFF " && off+ln <= len(b) {
				b = b[off : off+ln]
				break
			}
		}
	}
	if len(b) < 4 || b[0] != 1 {
		return nil, errCFF
	}
	_, p, err := cffIndex(b, int(b[2])) // names
	if err != nil {
		return nil, err
	}
	tops, p, err := cffIndex(b, p)
	if err != nil || len(tops) == 0 {
		return nil, errCFF
	}
	strs, p, err := cffIndex(b, p)
	if err != nil {
		return nil, err
	}
	gsubrs, _, err := cffIndex(b, p)
	if err != nil {
		return nil, err
	}
	top := cffDict(tops[0])
	glyphs, _, err := cffIndex(b, int(first(top[17], 0)))
	if err != nil || len(glyphs) == 0 {
		return nil, errCFF
	}
	sid := func(s int) string {
		switch {
		case s < 0:
		case s < len(cffStrings):
			return cffStrings[s]
		case s-len(cffStrings) < len(strs):
			return string(strs[s-len(cffStrings)])
		}
		return ""
	}
	f := &cffProgram{}
	_, f.cid = top[1230]

	// charset: the name (SID) or the CID of each glyph after the first.
	ids := make([]int, 1, len(glyphs))
	switch at := int(first(top[15], 0)); at {
	case 0, 1, 2:
		if f.cid {
			for g := 1; g < len(glyphs); g++ {
				ids = append(ids, g)
			}
			break
		}
		if at != 0 {
			return nil, errors.New("CFF font program with an expert character set")
		}
		for g := 1; g < len(glyphs) && g < 229; g++ {
			ids = append(ids, g)
		}
	default:
		if at < 0 || at >= len(b) {
			return nil, errCFF
		}
		format := b[at]
		at++
		for len(ids) < len(glyphs) {
			if at+2 > len(b) {
				return nil, errCFF
			}
			id, left := int(binary.BigEndian.Uint16(b[at:])), 0
			at += 2
			switch {
			case format == 1 && at < len(b):
				left = int(b[at])
				at++
			case format == 2 && at+1 < len(b):
				left = int(binary.BigEndian.Uint16(b[at:]))
				at += 2
			case format != 0:
				return nil, errCFF
			}
			for k := 0; k <= left && len(ids) < len(glyphs); k++ {
				ids = append(ids, id+k)
			}
		}
	}
	if f.cid {
		f.cids = map[int]int{}
		for g, id := range ids {
			if _, dup := f.cids[id]; !dup {
				f.cids[id] = g
			}
		}
	} else {
		f.byName = map[string]int{}
		for g, id := range ids {
			n := sid(id)
			f.names = append(f.names, n)
			if _, dup := f.byName[n]; !dup {
				f.byName[n] = g
			}
		}
		if err := f.readEncoding(b, int(first(top[16], 0)), sid); err != nil {
			return nil, err
		}
	}

	// Widths: from the Private DICT of the font, or of each glyph's font DICT.
	private := func(d map[int][]float64) cffPrivate {
		var pr cffPrivate
		if v := d[18]; len(v) == 2 {
			size, at := int(v[0]), int(v[1])
			if size >= 0 && at >= 0 && size <= len(b) && at <= len(b)-size {
				q := cffDict(b[at : at+size])
				pr.def, pr.nominal = first(q[20], 0), first(q[21], 0)
				if o := first(q[19], 0); o != 0 {
					pr.subrs, _, _ = cffIndex(b, at+int(o))
				}
			}
		}
		return pr
	}
	scale := 1.0 // to 1/1000 em
	matrix := func(d map[int][]float64) float64 {
		if m := d[1207]; len(m) == 6 && m[0] != 0 {
			return m[0] * 1000
		}
		return 0
	}
	topScale := matrix(top)
	if topScale != 0 {
		scale = topScale
	}
	var privates []cffPrivate
	scales := []float64{scale}
	sel := func(int) int { return 0 }
	if f.cid {
		fds, _, err := cffIndex(b, int(first(top[1236], 0)))
		if err != nil || len(fds) == 0 {
			return nil, errCFF
		}
		scales = nil
		for _, fd := range fds {
			d := cffDict(fd)
			privates = append(privates, private(d))
			s := matrix(d)
			switch {
			case s == 0:
				s = scale
			case topScale != 0:
				s = s * topScale / 1000
			}
			scales = append(scales, s)
		}
		if sel, err = cffSelect(b, int(first(top[1237], 0)), len(glyphs)); err != nil {
			return nil, err
		}
	} else {
		privates = []cffPrivate{private(top)}
	}
	for g, cs := range glyphs {
		k := sel(g)
		if k >= len(privates) {
			return nil, errCFF
		}
		w := glyphWidth(cs, privates[k], gsubrs)
		f.widths = append(f.widths, w*scales[k])
	}
	return f, nil
}

func (f *cffProgram) readEncoding(b []byte, at int, sid func(int) string) error {
	switch {
	case at == 0:
		return nil
	case at == 1:
		f.expert = true
		return nil
	case at < 0 || at+2 > len(b):
		return errCFF
	}
	f.encoding = map[int]string{}
	format, n := b[at], int(b[at+1])
	at += 2
	g := 1
	set := func(code int) {
		if g < len(f.names) {
			f.encoding[code] = f.names[g]
		}
		g++
	}
	for i := 0; i < n; i++ {
		switch format & 127 {
		case 0:
			if at >= len(b) {
				return errCFF
			}
			set(int(b[at]))
			at++
		case 1:
			if at+1 >= len(b) {
				return errCFF
			}
			for k := 0; k <= int(b[at+1]); k++ {
				set(int(b[at]) + k)
			}
			at += 2
		default:
			return errCFF
		}
	}
	if format&128 != 0 && at < len(b) {
		n = int(b[at])
		at++
		for i := 0; i < n && at+3 <= len(b); i++ {
			f.encoding[int(b[at])] = sid(int(binary.BigEndian.Uint16(b[at+1:])))
			at += 3
		}
	}
	return nil
}

// cffSelect reads which font DICT each glyph of a CID-keyed font uses.
func cffSelect(b []byte, at, glyphs int) (func(int) int, error) {
	if at <= 0 || at+3 > len(b) {
		return nil, errCFF
	}
	fd := make([]byte, glyphs)
	switch b[at] {
	case 0:
		if at+1+glyphs > len(b) {
			return nil, errCFF
		}
		copy(fd, b[at+1:])
	case 3:
		n := int(binary.BigEndian.Uint16(b[at+1:]))
		if at+3+3*n+2 > len(b) {
			return nil, errCFF
		}
		for i := 0; i < n; i++ {
			r := b[at+3+3*i:]
			for g := int(binary.BigEndian.Uint16(r)); g < int(binary.BigEndian.Uint16(r[3:])) && g < glyphs; g++ {
				fd[g] = r[2]
			}
		}
	default:
		return nil, errCFF
	}
	return func(g int) int { return int(fd[g]) }, nil
}

// glyphWidth runs a Type 2 charstring up to its first drawing operator, which
// tells whether a width comes before that operator's own numbers.
func glyphWidth(cs []byte, pr cffPrivate, gsubrs [][]byte) float64 {
	var st []float64
	width, found := math.NaN(), false
	steps := 0
	var run func(cs []byte, depth int) bool // true: finished
	run = func(cs []byte, depth int) bool {
		take := func(extra bool) bool {
			found = true
			width = pr.def
			if extra && len(st) > 0 {
				width = pr.nominal + st[0]
			}
			return true
		}
		for i := 0; i < len(cs); {
			if steps++; steps > 10000 || depth > 10 {
				return true
			}
			v := int(cs[i])
			i++
			switch {
			case v == 28 && i+1 < len(cs):
				st = append(st, float64(int16(binary.BigEndian.Uint16(cs[i:]))))
				i += 2
			case v >= 32 && v <= 246:
				st = append(st, float64(v-139))
			case v >= 247 && v <= 250 && i < len(cs):
				st = append(st, float64((v-247)*256+int(cs[i])+108))
				i++
			case v >= 251 && v <= 254 && i < len(cs):
				st = append(st, float64(-(v-251)*256-int(cs[i])-108))
				i++
			case v == 255 && i+3 < len(cs):
				st = append(st, float64(int32(binary.BigEndian.Uint32(cs[i:])))/65536)
				i += 4
			case v == 1 || v == 3 || v == 18 || v == 23 || v == 19 || v == 20: // stems and masks take pairs
				return take(len(st)%2 == 1)
			case v == 21: // rmoveto
				return take(len(st) > 2)
			case v == 22 || v == 4: // hmoveto, vmoveto
				return take(len(st) > 1)
			case v == 14: // endchar, with four numbers for an accented letter
				return take(len(st) == 1 || len(st) == 5)
			case v == 10 || v == 29: // callsubr, callgsubr
				subrs := pr.subrs
				if v == 29 {
					subrs = gsubrs
				}
				if len(st) == 0 {
					return true
				}
				bias := 32768
				switch {
				case len(subrs) < 1240:
					bias = 107
				case len(subrs) < 33900:
					bias = 1131
				}
				n := int(st[len(st)-1]) + bias
				st = st[:len(st)-1]
				if n < 0 || n >= len(subrs) || run(subrs[n], depth+1) {
					return true
				}
			case v == 11: // return
				return false
			default:
				return true
			}
		}
		return false
	}
	run(cs, 0)
	if !found {
		return math.NaN()
	}
	return width
}

// cffStrings are the strings every CFF font knows (Technical Note 5176,
// Appendix A); the first 229 are also the ISOAdobe character set.
var cffStrings = strings.Fields(`.notdef space exclam quotedbl numbersign dollar percent ampersand quoteright parenleft parenright asterisk plus
comma hyphen period slash zero one two three four five six seven eight nine colon semicolon less equal greater
question at A B C D E F G H I J K L M N O P Q R S T U V W X Y Z bracketleft backslash bracketright asciicircum
underscore quoteleft a b c d e f g h i j k l m n o p q r s t u v w x y z braceleft bar braceright asciitilde
exclamdown cent sterling fraction yen florin section currency quotesingle quotedblleft guillemotleft guilsinglleft
guilsinglright fi fl endash dagger daggerdbl periodcentered paragraph bullet quotesinglbase quotedblbase
quotedblright guillemotright ellipsis perthousand questiondown grave acute circumflex tilde macron breve dotaccent
dieresis ring cedilla hungarumlaut ogonek caron emdash AE ordfeminine Lslash Oslash OE ordmasculine ae dotlessi
lslash oslash oe germandbls onesuperior logicalnot mu trademark Eth onehalf plusminus Thorn onequarter divide
brokenbar degree thorn threequarters twosuperior registered minus eth multiply threesuperior copyright Aacute
Acircumflex Adieresis Agrave Aring Atilde Ccedilla Eacute Ecircumflex Edieresis Egrave Iacute Icircumflex Idieresis
Igrave Ntilde Oacute Ocircumflex Odieresis Ograve Otilde Scaron Uacute Ucircumflex Udieresis Ugrave Yacute Ydieresis
Zcaron aacute acircumflex adieresis agrave aring atilde ccedilla eacute ecircumflex edieresis egrave iacute
icircumflex idieresis igrave ntilde oacute ocircumflex odieresis ograve otilde scaron uacute ucircumflex udieresis
ugrave yacute ydieresis zcaron exclamsmall Hungarumlautsmall dollaroldstyle dollarsuperior ampersandsmall Acutesmall
parenleftsuperior parenrightsuperior twodotenleader onedotenleader zerooldstyle oneoldstyle twooldstyle
threeoldstyle fouroldstyle fiveoldstyle sixoldstyle sevenoldstyle eightoldstyle nineoldstyle commasuperior
threequartersemdash periodsuperior questionsmall asuperior bsuperior centsuperior dsuperior esuperior isuperior
lsuperior msuperior nsuperior osuperior rsuperior ssuperior tsuperior ff ffi ffl parenleftinferior
parenrightinferior Circumflexsmall hyphensuperior Gravesmall Asmall Bsmall Csmall Dsmall Esmall Fsmall Gsmall Hsmall
Ismall Jsmall Ksmall Lsmall Msmall Nsmall Osmall Psmall Qsmall Rsmall Ssmall Tsmall Usmall Vsmall Wsmall Xsmall
Ysmall Zsmall colonmonetary onefitted rupiah Tildesmall exclamdownsmall centoldstyle Lslashsmall Scaronsmall
Zcaronsmall Dieresissmall Brevesmall Caronsmall Dotaccentsmall Macronsmall figuredash hypheninferior Ogoneksmall
Ringsmall Cedillasmall questiondownsmall oneeighth threeeighths fiveeighths seveneighths onethird twothirds
zerosuperior foursuperior fivesuperior sixsuperior sevensuperior eightsuperior ninesuperior zeroinferior oneinferior
twoinferior threeinferior fourinferior fiveinferior sixinferior seveninferior eightinferior nineinferior
centinferior dollarinferior periodinferior commainferior Agravesmall Aacutesmall Acircumflexsmall Atildesmall
Adieresissmall Aringsmall AEsmall Ccedillasmall Egravesmall Eacutesmall Ecircumflexsmall Edieresissmall Igravesmall
Iacutesmall Icircumflexsmall Idieresissmall Ethsmall Ntildesmall Ogravesmall Oacutesmall Ocircumflexsmall
Otildesmall Odieresissmall OEsmall Oslashsmall Ugravesmall Uacutesmall Ucircumflexsmall Udieresissmall Yacutesmall
Thornsmall Ydieresissmall 001.000 001.001 001.002 001.003 Black Bold Book Light Medium Regular Roman Semibold`)
