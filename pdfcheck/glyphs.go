package pdfcheck

import (
	"bytes"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/legacyparity/pdfcheck/pdfread"
)

// fontInfo is what the glyph rules need of one font: how codes map to
// glyph names or ids, the embedded program, and the dictionary's widths.
type fontInfo struct {
	sub      string
	names    [256]string // simple fonts: glyph name by code
	widths   map[int]float64
	dw       float64 // CID fonts: default width
	hasDW    bool
	symbolic bool
	embedded bool
	kind     string // "type1", "truetype", "cidtype2", "type3", "cff", "" (none)
	t1       *t1Program
	tt       *ttProgram
	cff      *cffProgram
	cidToGID []byte         // nil: identity
	cmap     *cidMap        // Type 0: codes to CIDs; nil when nobody knows the CMap
	byName   bool           // the CMap is one of the published ones
	fromCIDs []cidRange     // the CIDs that have a published Unicode value
	procs    map[string]any // Type 3: the width each glyph procedure sets
	unknown  bool           // glyph properties cannot be worked out for this font
	// namesUnknown: the codes' glyph names come from a program this
	// package does not read (a CFF font with no Encoding entry).
	namesUnknown bool
	hasEnc       bool // simple fonts: there is an Encoding entry
	encKnown     bool // and it gives the codes names
	dingbats     bool // ZapfDingbats with its own encoding
}

func (b *builder) fontInfo(v any) *fontInfo {
	f := b.f
	d := f.Dict(v)
	fi := &fontInfo{widths: map[int]float64{}}
	if d == nil {
		fi.unknown = true
		return fi
	}
	fi.sub, _ = b.name(d, "Subtype").(string)
	desc := f.Dict(d["FontDescriptor"])
	cd := pdfread.Dict(nil)
	if fi.sub == "Type0" {
		if kids := f.Array(d["DescendantFonts"]); len(kids) > 0 {
			cd = f.Dict(kids[0])
			desc = f.Dict(cd["FontDescriptor"])
		}
		enc, _ := b.name(d, "Encoding").(string)
		fi.cmap = publishedCMap(enc)
		fi.byName = fi.cmap != nil && !fi.cmap.identity
		if st, ok := f.Resolve(d["Encoding"]).(pdfread.Stream); ok {
			if data, err := f.Decode(st); err == nil {
				fi.cmap = parseCIDMap(data)
				if u, ok := f.Resolve(st.Dict["UseCMap"]).(pdfread.Name); ok && fi.cmap.base == nil {
					fi.cmap.base = publishedCMap(string(u))
				}
			}
		}
		// The CIDs of these collections have published Unicode values: the
		// CMap's collection when it has one, otherwise the font's.
		collection := func(d pdfread.Dict) string {
			if b.str(d, "Registry") != "Adobe" {
				return ""
			}
			o, _ := b.str(d, "Ordering").(string)
			return o
		}
		order := collection(f.Dict(cd["CIDSystemInfo"]))
		if st, ok := f.Resolve(d["Encoding"]).(pdfread.Stream); ok {
			order = collection(f.Dict(st.Dict["CIDSystemInfo"]))
		} else if o := cmapCollection[enc].ordering; o != "" {
			order = o
		} else if !strings.HasPrefix(enc, "Identity-") {
			order = ""
		}
		fi.fromCIDs = published().unicode[order]
	}
	if desc != nil {
		fl, _ := f.Num(desc["Flags"])
		fi.symbolic = int(fl)&4 != 0
	}
	// Widths from the dictionary.
	if fi.sub == "Type0" && cd != nil {
		fi.dw, fi.hasDW = 1000, true
		if v, ok := f.Num(cd["DW"]); ok {
			fi.dw = v
		}
		w := f.Array(cd["W"])
		for i := 0; i < len(w); {
			first, ok := f.Num(w[i])
			if !ok || i+1 >= len(w) {
				break
			}
			if arr, ok := f.Resolve(w[i+1]).(pdfread.Array); ok {
				for k, x := range arr {
					if v, ok := f.Num(x); ok && k < 65536 {
						fi.widths[int(first)+k] = v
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
			for c := int(first); c <= int(last) && c-int(first) < 65536; c++ {
				fi.widths[c] = v
			}
			i += 3
		}
	} else {
		if desc != nil { // for codes outside the Widths array; 0 when not given
			fi.dw, _ = f.Num(desc["MissingWidth"])
		}
		first, _ := f.Num(d["FirstChar"])
		for i, x := range f.Array(d["Widths"]) {
			if v, ok := f.Num(x); ok {
				fi.widths[int(first)+i] = v
			}
		}
	}
	// The program.
	if desc != nil {
		if st, ok := f.Resolve(desc["FontFile"]).(pdfread.Stream); ok {
			fi.embedded = true
			data, err := f.Decode(st)
			if err == nil {
				l1, _ := f.Num(st.Dict["Length1"])
				l2, _ := f.Num(st.Dict["Length2"])
				fi.t1 = parseType1(data, int(l1), int(l2))
			}
			fi.kind = "type1"
			if fi.t1 == nil {
				fi.unknown = true
			}
		} else if st, ok := f.Resolve(desc["FontFile2"]).(pdfread.Stream); ok {
			fi.embedded = true
			data, err := f.Decode(st)
			if err == nil {
				fi.tt = parseTrueType(data)
			}
			fi.kind = "truetype"
			if fi.sub == "Type0" {
				fi.kind = "cidtype2"
				switch g := f.Resolve(cd["CIDToGIDMap"]).(type) {
				case pdfread.Stream:
					fi.cidToGID, _ = f.Decode(g)
				}
			}
			if fi.tt == nil {
				fi.unknown = true
			}
		} else if desc["FontFile3"] != nil {
			fi.embedded = true
			fi.kind = "cff"
			fi.unknown = true
			if st, ok := f.Resolve(desc["FontFile3"]).(pdfread.Stream); ok {
				if data, err := f.Decode(st); err == nil {
					if cff, err := parseCFF(data); err == nil {
						fi.cff, fi.unknown = cff, false
					}
				}
			}
		}
	}
	if fi.sub == "Type3" {
		fi.kind = "type3"
		fi.procs = map[string]any{}
		for k, v := range f.Dict(d["CharProcs"]) {
			fi.procs[string(k)] = nil
			if st, ok := f.Resolve(v).(pdfread.Stream); ok {
				if data, err := f.Decode(st); err == nil {
					fi.procs[string(k)] = type3Width(data)
				}
			}
		}
	}
	// Simple fonts: glyph names by code.
	if fi.sub != "Type0" {
		base := ""
		var diffs pdfread.Array
		switch e := f.Resolve(d["Encoding"]).(type) {
		case pdfread.Name:
			base = string(e)
		case pdfread.Dict:
			if bn, ok := f.Resolve(e["BaseEncoding"]).(pdfread.Name); ok {
				base = string(bn)
			}
			diffs = f.Array(e["Differences"])
		}
		hasEnc := d["Encoding"] != nil
		fi.hasEnc = hasEnc
		bf, _ := b.name(d, "BaseFont").(string)
		switch {
		case base == "" && fi.kind == "cff" && (fi.cff == nil || fi.cff.expert):
			fi.namesUnknown = true
		case base == "" && fi.cff != nil && fi.cff.encoding != nil:
			for c, n := range fi.cff.encoding {
				if c >= 0 && c < 256 {
					fi.names[c] = n
				}
			}
		case strings.Contains(bf, "Dingbats") && fi.kind == "":
			// ZapfDingbats, not embedded: veraPDF gives its characters no
			// Unicode value, with or without an encoding entry.
			fi.dingbats = true
		case !hasEnc && strings.Contains(bf, "Symbol") && fi.kind == "":
			fi.namesUnknown = true
		case base != "":
			fi.names = pdfread.EncodingNames(base)
		case fi.t1 != nil && fi.t1.encoding != nil:
			for c, n := range fi.t1.encoding {
				fi.names[c] = n
			}
		case fi.sub == "TrueType" && fi.symbolic:
			// Symbolic TrueType: codes go straight to the (3,0) or (1,0) map.
		default:
			fi.names = pdfread.EncodingNames("StandardEncoding")
			if fi.sub == "TrueType" {
				fi.names = pdfread.EncodingNames("WinAnsiEncoding")
			}
		}
		fi.encKnown = hasEnc && (base == "" || slices.Contains(encodingNames, base))
		// In WinAnsiEncoding the unused codes above 40 (octal) are bullets.
		if base == "WinAnsiEncoding" {
			for c := 0o41; c < 256; c++ {
				if fi.names[c] == "" {
					fi.names[c] = "bullet"
				}
			}
		}
		// Codes the named encoding leaves undefined: an embedded Type 1
		// program's own encoding names them.
		if fi.t1 != nil && fi.t1.encoding != nil && base != "" {
			for c, n := range fi.t1.encoding {
				if fi.names[c] == "" {
					fi.names[c] = n
				}
			}
		}
		code := 0
		for _, x := range diffs {
			switch t := f.Resolve(x).(type) {
			case int64:
				code = int(t)
			case float64:
				code = int(t)
			case pdfread.Name:
				if code >= 0 && code < 256 {
					fi.names[code] = string(t)
				}
				code++
			}
		}
	}
	return fi
}

// glyphProps (code is the CID in a Type 0 font) adds name, isGlyphPresent, widthFromFontProgram and
// widthFromDictionary for one code, or nothing when they cannot be
// worked out (the rules that need them are then not checked).
func (fi *fontInfo) glyphProps(code int, props map[string]any) {
	if v, ok := fi.widths[code]; ok {
		props["widthFromDictionary"] = v
	} else if fi.hasDW || fi.sub != "Type0" && len(fi.widths) > 0 {
		props["widthFromDictionary"] = fi.dw
	} else {
		props["widthFromDictionary"] = nil
	}
	if fi.unknown {
		return
	}
	name := ""
	if fi.sub != "Type0" && code >= 0 && code < 256 {
		name = fi.names[code]
	}
	// A simple font's glyph name is what the encoding gives, whether or not
	// the program has such a glyph; without a glyph, the one for missing
	// characters is drawn, with its width.
	if fi.sub != "Type0" {
		props["name"] = orNotdef(name)
	}
	switch fi.kind {
	case "":
		// Not embedded: no program to look in.
		props["isGlyphPresent"] = nil
		props["widthFromFontProgram"] = nil
	case "type3":
		w, ok := fi.procs[name]
		props["isGlyphPresent"] = name != "" && ok
		props["widthFromFontProgram"] = w
	case "type1":
		w, ok := fi.t1.widths[name]
		props["isGlyphPresent"] = name != "" && ok
		if !ok {
			w, ok = fi.t1.widths[".notdef"]
		}
		props["widthFromFontProgram"] = nil
		if ok && w >= 0 {
			props["widthFromFontProgram"] = w * fi.t1.matrix * 1000
		}
	case "cff":
		fi.cffProps(code, name, props)
	case "truetype":
		gid, found := fi.ttGlyph(code, name)
		fi.ttProps(gid, found && gid != 0, props)
		if !fi.encKnown {
			props["name"] = nil // the code leads to the glyph with no name between
		}
	case "cidtype2":
		gid, inMap := code, true
		if fi.cidToGID != nil {
			gid = 0
			if inMap = 2*code+1 < len(fi.cidToGID); inMap {
				gid = int(fi.cidToGID[2*code])<<8 | int(fi.cidToGID[2*code+1])
			}
		}
		fi.ttProps(gid, inMap || code == 0, props)
		props["name"] = "cid" + itoa(code)
		if code == 0 || props["isGlyphPresent"] == false {
			props["name"] = ".notdef"
		}
	}
}

// encodingNames are the encodings PDF defines by name.
var encodingNames = []string{"WinAnsiEncoding", "MacRomanEncoding", "MacExpertEncoding", "StandardEncoding"}

// type3Width is the width a glyph procedure starts with (d0 or d1), nil when
// it sets none.
func type3Width(data []byte) any {
	f := bytes.Fields(data[:min(len(data), 200)])
	for i, w := range f {
		if n := map[string]int{"d0": 2, "d1": 6}[string(w)]; n > 0 && i >= n {
			if v, err := strconv.ParseFloat(string(f[i-n]), 64); err == nil {
				return v
			}
		}
	}
	return nil
}

func nilNaN(v float64) any {
	if math.IsNaN(v) {
		return nil
	}
	return v
}

// cffProps are a glyph's properties in a compact font program, found by CID
// or by name.
func (fi *fontInfo) cffProps(code int, name string, props map[string]any) {
	c := fi.cff
	gid, ok := 0, false
	switch {
	case fi.sub != "Type0":
		if c.byName != nil {
			gid, ok = c.byName[name]
		} else {
			gid, ok = c.cids[code]
		}
	case c.cid:
		gid, ok = c.cids[code]
		if ok && code == 0 { // the glyph for missing characters
			props["isGlyphPresent"], props["name"] = false, ".notdef"
			props["widthFromFontProgram"] = nilNaN(c.widths[0])
			return
		}
	default: // a program without CIDs: the CID is the glyph's number
		gid, ok = code, code < len(c.widths)
	}
	present := ok && gid != 0
	if !ok || gid >= len(c.widths) {
		gid = 0
	}
	props["isGlyphPresent"] = present
	props["widthFromFontProgram"] = nilNaN(c.widths[gid])
	if fi.sub == "Type0" {
		props["name"] = ".notdef"
		if ok {
			props["name"] = "cid" + itoa(code)
			props["isGlyphPresent"] = true
		} else if _, listed := fi.widths[code]; !listed {
			// Neither the program nor the dictionary knows the glyph:
			// there are no two widths to compare.
			props["widthFromFontProgram"] = nil
		}
	}
}

func orNotdef(n string) string {
	if n == "" {
		return ".notdef"
	}
	return n
}

func (fi *fontInfo) ttProps(gid int, mapped bool, props map[string]any) {
	t := fi.tt
	inside := gid >= 0 && gid < t.numGlyphs
	props["isGlyphPresent"] = mapped && inside
	if !inside {
		gid = 0
	}
	props["widthFromFontProgram"] = nil
	if gid < len(t.advances) {
		props["widthFromFontProgram"] = float64(t.advances[gid]) * 1000 / float64(t.unitsPerEm)
	}
}

// ttGlyph finds a simple TrueType font's glyph for a code, as PDF 9.6.6.4
// describes, and whether the font's own rules lead to it. A symbolic font,
// or one that says nothing of its encoding, must have the code in its (3,0)
// character map, or in its (1,0) map when it has no (3,0) map. Where it
// does not, veraPDF reports the glyph as missing, and still takes the width
// of the glyph a viewer would most likely draw.
func (fi *fontInfo) ttGlyph(code int, name string) (int, bool) {
	t := fi.tt
	if fi.symbolic || !fi.hasEnc {
		for _, base := range []int{0, 0xF000, 0xF100, 0xF200} {
			if g := t.lookup([2]int{3, 0}, base+code); g != 0 {
				return g, true
			}
		}
		if t.has([2]int{1, 0}) {
			return t.lookup([2]int{1, 0}, code), !t.has([2]int{3, 0})
		}
		return t.lookup([2]int{3, 1}, code), false
	}
	return fi.ttByName(name), true
}

// ttByName finds a glyph by its name in the encoding: through the Unicode
// map, the Macintosh map, or the names the font program gives its glyphs.
func (fi *fontInfo) ttByName(name string) int {
	t := fi.tt
	if name == "" {
		return 0
	}
	if r := pdfread.ListedRune(name); r != 0 {
		if g := t.lookup([2]int{3, 1}, int(r)); g != 0 {
			return g
		}
	}
	for k, n := range pdfread.EncodingNames("MacRomanEncoding") {
		if n == name {
			if g := t.lookup([2]int{1, 0}, k); g != 0 {
				return g
			}
		}
	}
	return max(0, slices.Index(t.names, name))
}

func itoa(n int) string {
	var b strings.Builder
	if n == 0 {
		return "0"
	}
	var d []byte
	for n > 0 {
		d = append([]byte{byte('0' + n%10)}, d...)
		n /= 10
	}
	b.Write(d)
	return b.String()
}

// charSetComplete says whether a Type 1 font's CharSet lists the glyphs of
// its program, no fewer and no more; nil when the program cannot be read.
func (fi *fontInfo) charSetComplete(charSet string) any {
	have := map[string]bool{}
	switch {
	case fi.t1 != nil:
		for n := range fi.t1.widths {
			have[n] = true
		}
	case fi.cff != nil && fi.cff.byName != nil:
		for n := range fi.cff.byName {
			have[n] = true
		}
	default:
		return nil
	}
	delete(have, ".notdef")
	listed := map[string]bool{}
	for _, n := range strings.Split(charSet, "/") {
		if n = strings.TrimSpace(n); n != "" && n != ".notdef" {
			listed[n] = true
		}
	}
	return maps.Equal(have, listed)
}

// cidSetComplete says whether a CID font's CIDSet has the CIDs of its
// program; nil when the program cannot be read.
func (fi *fontInfo) cidSetComplete(set []byte) any {
	want := map[int]bool{}
	optional := math.MaxInt // from this CID on, a glyph need not be listed
	switch {
	case fi.cff != nil && fi.cff.cid:
		for cid := range fi.cff.cids {
			want[cid] = true
		}
	case fi.cff != nil:
		return false // a program without CIDs: veraPDF accepts no CIDSet for it
	case fi.tt != nil && fi.cidToGID != nil:
		// Every CID in the map counts, also one mapped to glyph 0.
		for cid := 0; 2*cid+1 < len(fi.cidToGID); cid++ {
			if int(fi.cidToGID[2*cid])<<8|int(fi.cidToGID[2*cid+1]) < fi.tt.numGlyphs {
				want[cid] = true
			}
		}
	case fi.tt != nil:
		for cid := 0; cid < fi.tt.numGlyphs; cid++ {
			want[cid] = true
		}
		// veraPDF asks only for the glyphs with a width of their own (a
		// font whose last glyphs are equally wide lists that width once).
		optional = fi.tt.ownWidths
	default:
		return nil
	}
	have := map[int]bool{}
	for cid := range 8 * len(set) {
		if set[cid/8]&(128>>(cid%8)) != 0 {
			have[cid] = true
		}
	}
	for cid := range want {
		if cid >= optional && !have[cid] {
			delete(want, cid)
		}
	}
	delete(want, 0)
	delete(have, 0)
	return maps.Equal(want, have)
}
