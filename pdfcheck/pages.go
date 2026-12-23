package pdfcheck

import (
	"bytes"
	"fmt"
	"maps"
	"os"
	"slices"
	"sort"
	"strings"

	"github.com/legacyparity/pdfcheck/pdfread"
)

// Pages: each page, its annotations, and what its content streams draw.

type pageEntry struct {
	ref    pdfread.Ref
	d, inh pdfread.Dict
}

func (b *builder) pageList() []pageEntry {
	f := b.f
	var out []pageEntry
	seen := map[pdfread.Ref]bool{}
	var walk func(v any, inh pdfread.Dict, depth int)
	walk = func(v any, inh pdfread.Dict, depth int) {
		if r, ok := v.(pdfread.Ref); ok {
			if seen[r] {
				return
			}
			seen[r] = true
		}
		d := f.Dict(v)
		if d == nil || depth > 64 {
			return
		}
		next := pdfread.Dict{}
		for k, x := range inh {
			next[k] = x
		}
		for _, k := range []pdfread.Name{"Resources", "MediaBox", "CropBox", "Rotate"} {
			if x, ok := d[k]; ok {
				next[k] = x
			}
		}
		if t, _ := f.Resolve(d["Type"]).(pdfread.Name); t == "Pages" || (t == "" && d["Kids"] != nil) {
			for _, k := range f.Array(d["Kids"]) {
				walk(k, next, depth+1)
			}
			return
		}
		ref, _ := v.(pdfread.Ref)
		out = append(out, pageEntry{ref, d, next})
	}
	walk(b.root["Pages"], pdfread.Dict{}, 0)
	return out
}

func (b *builder) box(v any) [4]float64 {
	var r [4]float64
	a := b.f.Array(v)
	if len(a) != 4 {
		return [4]float64{0, 0, 612, 792}
	}
	for i := range r {
		r[i], _ = b.f.Num(a[i])
	}
	if r[0] > r[2] {
		r[0], r[2] = r[2], r[0]
	}
	if r[1] > r[3] {
		r[1], r[3] = r[3], r[1]
	}
	return r
}

func (b *builder) pages() {
	f := b.f
	for i, pe := range b.pageList() {
		b.pageNo = i + 1
		b.same = map[string]*Object{}
		// Fonts are mostly shared by many pages, or used on one page of
		// thousands: keep the latest ones only.
		if len(b.finfo) > 200 {
			b.finfo, b.reader = map[string]*fontInfo{}, map[string]*pdfread.Font{}
		}
		where := fmt.Sprintf("page %d", b.pageNo)
		annots := f.Array(pe.d["Annots"])
		group := f.Dict(pe.d["Group"])
		b.add("PDPage", nil, where, map[string]any{
			"containsAnnotations": len(annots) > 0,
			"Tabs":                b.name(pe.d, "Tabs"),
			"containsAA":          pe.d["AA"] != nil,
			"containsPresSteps":   pe.d["PresSteps"] != nil,
			"containsGroupCS":     group != nil && group["CS"] != nil,
		})
		crop := b.box(pe.inh["MediaBox"])
		if pe.inh["CropBox"] != nil {
			crop = b.box(pe.inh["CropBox"])
		}
		for _, a := range annots {
			ad := f.Dict(a)
			b.annotation(ad, crop, where)
			b.appearance(ad, where)
		}
		key := -1
		if v, ok := f.Num(pe.d["StructParents"]); ok {
			key = int(v)
		}
		c := &content{b: b, key: key, where: where}
		var data []byte
		switch x := f.Resolve(pe.d["Contents"]).(type) {
		case pdfread.Stream:
			data, _ = f.Decode(x)
		case pdfread.Array:
			for _, y := range x {
				if s, ok := f.Resolve(y).(pdfread.Stream); ok {
					d, _ := f.Decode(s)
					data = append(append(data, d...), '\n')
				}
			}
		}
		c.run(data, f.Dict(pe.inh["Resources"]), 0)
	}
	b.pageNo = 0
}

// appearance reads an annotation's normal appearance for the fonts and
// glyphs it uses; its content is not page content (no SE objects).
func (b *builder) appearance(d pdfread.Dict, where string) {
	if d == nil {
		return
	}
	f := b.f
	// Hidden annotations count too: veraPDF reads every appearance.
	// Every state of the normal appearance (a check box's on and off),
	// as veraPDF reads them, not only the one shown.
	var streams []pdfread.Stream
	switch n := f.Resolve(f.Dict(d["AP"])["N"]).(type) {
	case pdfread.Stream:
		streams = append(streams, n)
	case pdfread.Dict:
		keys := make([]string, 0, len(n))
		for k := range n {
			keys = append(keys, string(k))
		}
		sort.Strings(keys)
		for _, k := range keys {
			if st, ok := f.Resolve(n[pdfread.Name(k)]).(pdfread.Stream); ok {
				streams = append(streams, st)
			}
		}
	}
	for _, st := range streams {
		data, err := f.Decode(st)
		if err != nil {
			continue
		}
		c := &content{b: b, key: -1, where: where + ", annotation appearance", noSE: true}
		res := f.Dict(st.Dict["Resources"])
		if res == nil {
			res = f.Dict(f.Dict(b.root["AcroForm"])["DR"])
		}
		c.run(data, res, 1)
	}
}

var annotTypes = map[string]string{
	"Widget": "PDWidgetAnnot", "Link": "PDLinkAnnot", "TrapNet": "PDTrapNetAnnot",
	"PrinterMark": "PDPrinterMarkAnnot", "3D": "PD3DAnnot", "Screen": "PDScreenAnnot",
	"Movie": "PDMovieAnnot", "Sound": "PDSoundAnnot", "FileAttachment": "PDFileAttachmentAnnot",
	"Popup": "PDPopupAnnot", "RichMedia": "PDRichMediaAnnot",
}

func (b *builder) annotation(d pdfread.Dict, crop [4]float64, where string) {
	if d == nil {
		return
	}
	f := b.f
	sub, _ := f.Resolve(d["Subtype"]).(pdfread.Name)
	var flags any
	if v, ok := f.Num(d["F"]); ok {
		flags = v
	}
	r := b.box(d["Rect"])
	outside := r[2] <= crop[0] || r[0] >= crop[2] || r[3] <= crop[1] || r[1] >= crop[3]
	props := map[string]any{
		"Subtype": string(sub), "F": flags, "Contents": b.str(d, "Contents"),
		"isOutsideCropBox": outside, "containsLang": d["Lang"] != nil || b.structLang(d) != nil,
		"Alt": nil, "structParentStandardType": nil, "structParentType": nil,
	}
	if v, ok := f.Num(d["StructParent"]); ok {
		if e := b.parentObj[int(v)]; e != nil {
			if s, ok := f.Resolve(e["S"]).(pdfread.Name); ok {
				std, _, _ := b.standardType(string(s))
				props["structParentStandardType"] = std
				props["structParentType"] = string(s)
			}
			props["Alt"] = b.str(e, "Alt")
		}
	}
	if sub == "Widget" {
		isField := d["FT"] != nil || d["T"] != nil
		// The tooltip is the field's: a widget without a name of its own
		// is a part of the field above it.
		tu, named := b.str(d, "TU"), d["T"] != nil
		for p, i := f.Dict(d["Parent"]), 0; p != nil && i < 32; p, i = f.Dict(p["Parent"]), i+1 {
			if p["FT"] != nil || p["T"] != nil {
				isField = true
			}
			if !named {
				tu, named = b.str(p, "TU"), p["T"] != nil
			}
		}
		props["isFieldWidget"] = isField
		props["TU"] = tu
	}
	if fs := f.Resolve(d["FS"]); fs != nil {
		b.fileSpec(fs)
	}
	b.actions(d["A"], where+", annotation "+string(sub))
	aa := f.Dict(d["AA"])
	for _, k := range sortedKeys(aa) {
		b.actions(aa[k], where+", annotation "+string(sub))
	}
	typ := annotTypes[string(sub)]
	supers := []string{"PDAnnot"}
	if typ == "" {
		typ = "PDAnnot"
		supers = nil
	}
	b.add(typ, supers, where+", annotation "+string(sub), props)
}

// Content streams.

type mcEntry struct {
	tag    string
	mcid   int // -1: none
	lang   any
	tagged bool
}

// gstate is the part of the graphics state the rules need: q saves it, Q
// brings it back.
type gstate struct {
	mode  int
	font  any
	fdict pdfread.Dict
}

type content struct {
	b     *builder
	key   int // the page's StructParents
	where string
	mc    []mcEntry
	mode  int
	stack []gstate
	font  any // the current font object, as resolved
	fdict pdfread.Dict
	forms int
	noSE  bool // an annotation appearance: fonts and glyphs only
}

func (c *content) tags() string {
	var t []string
	for _, e := range c.mc {
		t = append(t, e.tag)
	}
	return strings.Join(t, "&")
}

func (c *content) tagged() bool {
	for _, e := range c.mc {
		if e.tagged {
			return true
		}
	}
	return false
}

func (c *content) lang() any {
	for i := len(c.mc) - 1; i >= 0; i-- {
		if c.mc[i].lang != nil {
			return c.mc[i].lang
		}
	}
	return nil
}

var simpleItem = []string{"SESimpleContentItem", "SEContentItem"}

// again counts an object that is just like an earlier one on the page,
// instead of keeping thousands of copies.
func (b *builder) again(key string, make func() *Object) {
	if o := b.same[key]; o != nil {
		o.More++
		return
	}
	b.same[key] = make()
}

func (c *content) item(typ string) {
	if c.noSE {
		return
	}
	tagged, tags, lang := c.tagged(), c.tags(), c.lang()
	c.b.again(fmt.Sprintf("%s|%s|%t|%v|%s", typ, c.where, tagged, lang, tags), func() *Object {
		return c.b.add(typ, simpleItem, c.where, map[string]any{
			"isTaggedContent": tagged, "parentsTags": tags, "Lang": lang,
		})
	})
}

func (c *content) run(data []byte, res pdfread.Dict, depth int) {
	f := c.b.f
	for _, op := range pdfread.Ops(data) {
		args := op.Operands
		switch op.Name {
		case "q":
			c.stack = append(c.stack, gstate{c.mode, c.font, c.fdict})
			level := len(c.stack)
			c.b.again("q|"+c.where+"|"+itoa(level), func() *Object {
				return c.b.add("Op_q_gsave", []string{"Operator"}, c.where+", q", map[string]any{"nestingLevel": float64(level)})
			})
		case "gs":
			if len(args) > 0 {
				if n, ok := args[0].(pdfread.Name); ok {
					if d := f.Dict(f.Dict(res["ExtGState"])[n]); d != nil {
						c.b.extGState(d, c.where+", graphics state "+string(n))
					}
				}
			}
		case "ri":
			if len(args) > 0 {
				if n, ok := args[0].(pdfread.Name); ok {
					c.b.add("CosRenderingIntent", []string{"CosName"}, c.where+", ri", map[string]any{"internalRepresentation": string(n)})
				}
			}
		case "Q":
			if n := len(c.stack); n > 0 {
				s := c.stack[n-1]
				c.mode, c.font, c.fdict = s.mode, s.font, s.fdict
				c.stack = c.stack[:n-1]
			}
		case "Tr":
			if len(args) > 0 {
				if v, ok := f.Num(args[0]); ok {
					c.mode = int(v)
				}
			}
		case "Tf":
			if len(args) >= 1 {
				if n, ok := args[0].(pdfread.Name); ok {
					fonts := f.Dict(res["Font"])
					c.font, c.fdict = nil, nil
					if fonts != nil && fonts[n] != nil {
						c.font, c.fdict = fonts[n], f.Dict(fonts[n])
					} else if c.noSE {
						// Form field appearances may take their fonts from
						// the form's default resources.
						if dr := f.Dict(f.Dict(f.Dict(c.b.root["AcroForm"])["DR"])["Font"]); dr != nil && dr[n] != nil {
							c.font, c.fdict = dr[n], f.Dict(dr[n])
						}
					}
				}
			}
		case "BMC", "BDC":
			e := mcEntry{mcid: -1}
			if len(args) > 0 {
				if n, ok := args[0].(pdfread.Name); ok {
					e.tag = string(n)
				}
			}
			var props pdfread.Dict
			if len(args) > 1 {
				switch p := args[1].(type) {
				case pdfread.Dict:
					props = p
				case pdfread.Name:
					props = f.Dict(f.Dict(res["Properties"])[p])
				}
			}
			if props != nil {
				if v, ok := f.Num(props["MCID"]); ok {
					e.mcid = int(v)
					if m := c.b.parentTree[c.key]; m != nil {
						if ref := m[e.mcid]; ref != nil {
							e.tagged = true
							e.lang = ref.lang
						}
					}
				}
				if l := c.b.str(props, "Lang"); l != nil {
					e.lang = l
					c.b.cosLang(l.(string), c.where+", marked content")
				}
			}
			inherited := c.lang()
			parentTagged := c.tagged()
			c.mc = append(c.mc, e)
			parents := c.tags() // its own tag included: an artifact inside tagged content is a fault
			var own any
			if props != nil {
				own = c.b.str(props, "Lang")
			}
			if c.noSE {
				continue
			}
			c.b.add("SEMarkedContent", []string{"SEContentItem"}, c.where+", marked content "+e.tag, map[string]any{
				"tag": e.tag, "isTaggedContent": e.tagged || parentTagged, "parentsTags": parents,
				"ActualText": c.b.str(props, "ActualText"), "Alt": c.b.str(props, "Alt"), "E": c.b.str(props, "E"),
				"Lang": own, "inheritedLang": inherited,
			})
		case "EMC":
			if n := len(c.mc); n > 0 {
				c.mc = c.mc[:n-1]
			}
		case "Tj", "'", "\"", "TJ":
			c.item("SETextItem")
			c.glyphs(args)
		case "S", "s", "f", "F", "f*", "B", "B*", "b", "b*":
			c.item("SELineArtItem")
		case "sh":
			c.item("SEShadingItem")
		case "BI":
			c.item("SEImageItem")
			if len(args) > 0 {
				if d, ok := args[0].(pdfread.Dict); ok {
					c.b.image(d, true, c.where+", inline image")
				}
			}
		case "Do":
			if len(args) == 0 {
				continue
			}
			n, ok := args[0].(pdfread.Name)
			if !ok {
				continue
			}
			xo := f.Dict(res["XObject"])
			st, ok := f.Resolve(xo[n]).(pdfread.Stream)
			if !ok {
				continue
			}
			switch sub, _ := f.Resolve(st.Dict["Subtype"]).(pdfread.Name); sub {
			case "Image":
				c.item("SEImageItem")
				c.b.image(st.Dict, false, c.where+", image "+string(n))
			case "PS":
				c.b.add("PDXObject", nil, c.where+", PostScript XObject", map[string]any{"Subtype": "PS"})
			case "Form":
				if depth > 16 || c.forms > 2000 {
					continue
				}
				// A form drawn again is not read again, as in veraPDF: its
				// content counts where it is drawn first.
				ref, isRef := xo[n].(pdfread.Ref)
				if isRef && !c.noSE {
					if first := c.b.xforms[ref]; first != nil {
						if first.Props["mcids"] == true {
							again := maps.Clone(first.Props)
							again["isUniqueSemanticParent"] = false
							c.b.add("PDXForm", first.Supers, first.Where, again)
						}
						continue
					}
				}
				data, err := f.Decode(st)
				if !c.noSE {
					xf := c.b.add("PDXForm", []string{"PDXObject"}, c.where+", form", map[string]any{
						"containsRef": st.Dict["Ref"] != nil, "Subtype2": c.b.name(st.Dict, "Subtype2"),
						"containsPS": st.Dict["PS"] != nil, "containsOPI": st.Dict["OPI"] != nil, "Subtype": "Form",
						"isUniqueSemanticParent": true, "mcids": bytes.Contains(data, []byte("/MCID")),
					})
					if isRef {
						c.b.xforms[ref] = xf
					}
				}
				c.forms++
				r := f.Dict(st.Dict["Resources"])
				if r == nil {
					r = res
				}
				if err == nil {
					save, key := gstate{c.mode, c.font, c.fdict}, c.key
					// A form with a StructParents entry numbers its own
					// marked content.
					if v, ok := f.Num(st.Dict["StructParents"]); ok {
						c.key = int(v)
					}
					// A form that belongs to a structure element as a whole.
					mc := c.mc
					if v, ok := f.Num(st.Dict["StructParent"]); ok && c.b.parentObj[int(v)] != nil {
						e := c.b.parentObj[int(v)]
						c.mc = append(slices.Clone(mc), mcEntry{tag: "", mcid: -1, tagged: true, lang: c.b.inheritedLang(e)})
					}
					c.run(data, r, depth+1)
					c.mc = mc
					c.mode, c.font, c.fdict, c.key = save.mode, save.font, save.fdict, key
				}
			}
		}
	}
}

// glyphs records the font and each distinct character code it draws.
func (c *content) glyphs(args []any) {
	b := c.b
	if c.font == nil {
		return
	}
	fk := fontKey(c.font)
	key := fk + "|" + itoa(c.mode)
	fo, ok := b.fonts[key]
	if !ok {
		fo = b.fontObject(c.font, c.mode)
		b.fonts[key] = fo
	}
	if fo == nil {
		return
	}
	font := b.reader[fk]
	if font == nil {
		font = b.f.FontOf(c.font)
		b.reader[fk] = font
	}
	fi := b.infoOf(c.font)
	var strs []pdfread.String
	for _, a := range args {
		switch x := a.(type) {
		case pdfread.String:
			strs = append(strs, x)
		case pdfread.Array:
			for _, y := range x {
				if s, ok := y.(pdfread.String); ok {
					strs = append(strs, s)
				}
			}
		}
	}
	for _, s := range strs {
		for _, ch := range fi.decode(font, []byte(s)) {
			gk := glyphKey{key, ch.Code, len(ch.Bytes)}
			if b.glyphs[gk] {
				continue
			}
			b.glyphs[gk] = true
			tu := b.toUnicode(fo, fi, font, ch)
			props := map[string]any{"toUnicode": tu, "renderingMode": float64(c.mode)}
			if tu == nil && fi.unknown {
				delete(props, "toUnicode")
			}
			cid := int(ch.Code)
			if fi.cmap != nil {
				cid = fi.cmap.cid(cid, len(ch.Bytes))
			}
			if ch.Text == cutCode {
				cid = 0
			}
			fi.glyphProps(cid, props)
			if ch.Text == cutCode {
				props["isGlyphPresent"], props["name"] = false, ".notdef"
			} else if ch.Code == 0 && props["isGlyphPresent"] == false {
				props["isGlyphPresent"] = true // veraPDF never counts code 0 as missing
			}
			where := fo.Where
			if debugCodes {
				where += fmt.Sprintf(" code %d", ch.Code)
			}
			b.add("Glyph", nil, where, props)
		}
	}
}

// cutCode marks a code whose last bytes are missing at the end of a string.
const cutCode = "\x00cut"

// decode splits a shown string into codes. pdfread reads simple fonts; the
// codes of a Type 0 font come from its CMap, and none can be told when that
// is neither in the file nor among the published ones.
func (fi *fontInfo) decode(font *pdfread.Font, s []byte) []pdfread.Char {
	if fi.sub != "Type0" {
		return font.Decode(s)
	}
	var out []pdfread.Char
	for fi.cmap != nil && len(s) > 0 {
		code, n, cut := fi.cmap.next(s)
		c := pdfread.Char{Code: uint32(code), Bytes: s[:n]}
		if cut && !fi.byName {
			c.Text = cutCode
		}
		out = append(out, c)
		s = s[n:]
	}
	return out
}

type glyphKey struct {
	font string // and rendering mode
	code uint32
	n    int // bytes in the code
}

func fontKey(v any) string {
	if r, ok := v.(pdfread.Ref); ok {
		return itoa(r.Num) + " " + itoa(r.Gen)
	}
	return fmt.Sprintf("%v", v)
}

// infoOf reads a font once.
func (b *builder) infoOf(v any) *fontInfo {
	key := fontKey(v)
	fi, ok := b.finfo[key]
	if !ok {
		fi = b.fontInfo(v)
		b.finfo[key] = fi
	}
	return fi
}

// fontObject makes the model object of a font as used in one rendering
// mode, with its descendant CID font if it has one.
func (b *builder) fontObject(v any, mode int) *Object {
	f := b.f
	d := f.Dict(v)
	if d == nil {
		return nil
	}
	sub := b.name(d, "Subtype")
	base := b.name(d, "BaseFont")
	desc := f.Dict(d["FontDescriptor"])
	flags := 0.0
	if desc != nil {
		flags, _ = f.Num(desc["Flags"])
	}
	// A FontFile3 of a kind PDF does not define is not a font program.
	hasFile := func(desc pdfread.Dict) bool {
		if desc == nil {
			return false
		}
		if desc["FontFile"] != nil || desc["FontFile2"] != nil {
			return true
		}
		if st, ok := f.Resolve(desc["FontFile3"]).(pdfread.Stream); ok {
			switch sub, _ := f.Resolve(st.Dict["Subtype"]).(pdfread.Name); sub {
			case "Type1C", "CIDFontType0C", "OpenType":
				return true
			}
		}
		return false
	}
	fileSub := func(desc pdfread.Dict) any {
		if desc == nil {
			return nil
		}
		if st, ok := f.Resolve(desc["FontFile3"]).(pdfread.Stream); ok {
			return b.name(st.Dict, "Subtype")
		}
		return nil
	}
	props := map[string]any{
		"Subtype": sub, "fontName": base, "renderingMode": float64(mode),
		"containsFontFile": hasFile(desc), "isSymbolic": int(flags)&4 != 0,
		"Type": b.name(d, "Type"), "fontFileSubtype": fileSub(desc),
	}
	if sub != "Type0" {
		props["FirstChar"], props["LastChar"] = b.num(d, "FirstChar"), b.num(d, "LastChar")
		props["Widths_size"] = nil
		if w, ok := f.Resolve(d["Widths"]).(pdfread.Array); ok {
			props["Widths_size"] = float64(len(w))
		}
		bn, _ := base.(string)
		props["isStandard"] = (sub == "Type1") && !hasFile(desc) && standard14[bn]
	}
	var enc any
	containsDiff := false
	switch e := f.Resolve(d["Encoding"]).(type) {
	case pdfread.Name:
		enc = string(e)
	case pdfread.Dict:
		if bn, ok := f.Resolve(e["BaseEncoding"]).(pdfread.Name); ok {
			enc = string(bn)
		} else {
			enc = nil // a base encoding is not named
		}
		containsDiff = len(f.Array(e["Differences"])) > 0
	case pdfread.Stream:
		enc = b.name(e.Dict, "CMapName")
	}
	props["Encoding"] = enc
	props["containsDifferences"] = containsDiff
	if containsDiff && sub == "TrueType" {
		// Every name in the Adobe Glyph List, and a Unicode map in the font
		// to find it in.
		good := true
		for _, x := range f.Array(f.Dict(d["Encoding"])["Differences"]) {
			if n, ok := f.Resolve(x).(pdfread.Name); ok && n != ".notdef" && pdfread.ListedRune(string(n)) == 0 {
				good = false
			}
		}
		tt := b.infoOf(v).tt
		props["differencesAreUnicodeCompliant"] = good && tt != nil && tt.has([2]int{3, 1})
	}
	where := fmt.Sprintf("font %v", base)
	typ, supers := "PDFont", []string(nil)
	switch sub {
	case "Type1", "MMType1":
		typ, supers = "PDType1Font", []string{"PDSimpleFont", "PDFont"}
		props["CharSet"] = b.str(desc, "CharSet")
		if cs, ok := props["CharSet"].(string); ok && hasFile(desc) {
			if full := b.infoOf(v).charSetComplete(cs); full != nil {
				props["charSetListsAllGlyphs"] = full
			}
		}
	case "TrueType":
		typ, supers = "PDTrueTypeFont", []string{"PDSimpleFont", "PDFont"}
		if st, ok := f.Resolve(desc["FontFile2"]).(pdfread.Stream); ok && desc != nil {
			if data, err := f.Decode(st); err == nil {
				if tt := parseTrueType(data); tt != nil {
					has30 := false
					for _, c := range tt.cmaps {
						if c == [2]int{3, 0} {
							has30 = true
						}
					}
					b.add("TrueTypeFontProgram", []string{"FontProgram"}, fmt.Sprintf("font %v (program)", base), map[string]any{
						"isSymbolic": int(flags)&4 != 0, "nrCmaps": float64(len(tt.cmaps)), "cmap30Present": has30,
					})
				}
			}
		}
	case "Type3":
		typ, supers = "PDType3Font", []string{"PDSimpleFont", "PDFont"}
	case "Type0":
		typ, supers = "PDType0Font", []string{"PDFont"}
		props["cmapName"] = enc
		kids := f.Array(d["DescendantFonts"])
		if len(kids) > 0 {
			cd := f.Dict(kids[0])
			if cd != nil {
				cdesc := f.Dict(cd["FontDescriptor"])
				si := f.Dict(cd["CIDSystemInfo"])
				props["CIDFontOrdering"] = b.str(si, "Ordering")
				props["CIDFontRegistry"] = b.str(si, "Registry")
				props["CIDFontSupplement"] = b.num(si, "Supplement")
				cid := map[string]any{
					"Type": b.name(cd, "Type"), "fontFileSubtype": fileSub(cdesc),
					"Subtype": b.name(cd, "Subtype"), "fontName": b.name(cd, "BaseFont"), "renderingMode": float64(mode),
					"containsFontFile": hasFile(cdesc), "CIDToGIDMap": nil, "containsCIDSet": cdesc != nil && cdesc["CIDSet"] != nil,
				}
				switch g := f.Resolve(cd["CIDToGIDMap"]).(type) {
				case pdfread.Name: // the only name PDF defines
					if g == "Identity" {
						cid["CIDToGIDMap"] = string(g)
					}
				case pdfread.Stream:
					cid["CIDToGIDMap"] = "Stream"
				}
				if st, ok := f.Resolve(cdesc["CIDSet"]).(pdfread.Stream); ok {
					if set, err := f.Decode(st); err == nil {
						if full := b.infoOf(v).cidSetComplete(set); full != nil {
							cid["cidSetListsAllGlyphs"] = full
						}
					}
				}
				b.add("PDCIDFont", []string{"PDFont"}, where+" (CID font)", cid)
			}
		}
		switch e := f.Resolve(d["Encoding"]).(type) {
		case pdfread.Name:
			b.add("PDCMap", nil, where+" (CMap)", map[string]any{"CMapName": string(e), "containsEmbeddedFile": false})
		case pdfread.Stream:
			b.add("PDCMap", nil, where+" (CMap)", map[string]any{"CMapName": b.name(e.Dict, "CMapName"), "containsEmbeddedFile": true})
			wmode := 0.0
			if data, err := f.Decode(e); err == nil {
				if i := strings.Index(string(data), "/WMode"); i >= 0 {
					fl := strings.Fields(string(data[i+6 : min(len(data), i+20)]))
					if len(fl) > 0 && fl[0] == "1" {
						wmode = 1
					}
				}
			}
			dict := 0.0
			if v, ok := f.Num(e.Dict["WMode"]); ok {
				dict = v
			}
			b.add("CMapFile", nil, where+" (CMap file)", map[string]any{"WMode": wmode, "dictWMode": dict})
			if u, ok := f.Resolve(e.Dict["UseCMap"]).(pdfread.Name); ok {
				b.add("PDReferencedCMap", []string{"PDCMap"}, where+" (used CMap)", map[string]any{"CMapName": string(u), "containsEmbeddedFile": false})
			}
		}
		if n, ok := enc.(string); ok {
			props["CMapOrdering"], props["CMapRegistry"], props["CMapSupplement"] = nil, nil, nil
			if c, known := cmapCollection[n]; known {
				props["CMapOrdering"], props["CMapRegistry"], props["CMapSupplement"] = c.ordering, "Adobe", c.supplement
			}
		}
		if st, ok := f.Resolve(d["Encoding"]).(pdfread.Stream); ok {
			si := f.Dict(st.Dict["CIDSystemInfo"])
			props["CMapOrdering"] = b.str(si, "Ordering")
			props["CMapRegistry"] = b.str(si, "Registry")
			props["CMapSupplement"] = b.num(si, "Supplement")
		}
	}
	return b.add(typ, supers, where, props)
}

// toUnicode is a character's Unicode value as veraPDF finds it: from the
// ToUnicode map when it has the code (whatever it maps to), otherwise from
// the encoding of a simple font that names one. A font with no encoding
// entry gives none for TrueType; a Type 1 font's own encoding is taken as
// pdfread reads it.
func (b *builder) toUnicode(fo *Object, fi *fontInfo, font *pdfread.Font, ch pdfread.Char) any {
	if font.HasToUnicode(ch.Code) {
		return font.ToUnicode(ch.Code)
	}
	switch fo.Props["Subtype"] {
	case "Type0":
		if fi == nil || fi.cmap == nil || ch.Text == cutCode {
			return nil
		}
		if _, ok := findRange(fi.fromCIDs, fi.cmap.cid(int(ch.Code), len(ch.Bytes)), 2); ok {
			return "\uFFFD" // it has one, in Adobe's tables; which one no rule asks
		}
		return nil
	case "TrueType":
		// A TrueType font with no encoding draws by its own (3,0) map:
		// no Unicode values can be derived.
		if fi == nil || !fi.hasEnc {
			return nil
		}
	case "Type1", "MMType1":
		// No encoding entry and no usable font program to take the
		// built-in encoding from: unknown, unless a standard 14 font.
		if fo.Props["Encoding"] == nil && fo.Props["containsFontFile"] == false && fo.Props["isStandard"] != true {
			return nil
		}
	}
	if fi != nil && !fi.namesUnknown && fi.sub != "Type0" && ch.Code < 256 {
		// From the glyph name, by the entries of the Adobe Glyph List
		// only, as veraPDF does. A code the encoding leaves undefined comes
		// out as U+0000, as in veraPDF.
		if fi.dingbats {
			return nil
		}
		name := fi.names[ch.Code]
		if name == "" {
			return "\u0000"
		}
		if r := pdfread.ListedRune(name); r != 0 {
			return string(r)
		}
		return nil
	}
	if ch.Text == "" {
		return nil
	}
	return ch.Text
}

// debugCodes adds character codes (numbers, no text) to glyph locations,
// for comparing with veraPDF while developing: PDFCHECK_CODES=1.
var debugCodes = os.Getenv("PDFCHECK_CODES") == "1"

var standard14 = map[string]bool{
	"Times-Roman": true, "Times-Bold": true, "Times-Italic": true, "Times-BoldItalic": true,
	"Helvetica": true, "Helvetica-Bold": true, "Helvetica-Oblique": true, "Helvetica-BoldOblique": true,
	"Courier": true, "Courier-Bold": true, "Courier-Oblique": true, "Courier-BoldOblique": true,
	"Symbol": true, "ZapfDingbats": true,
}

// extGState: a graphics state dictionary set with gs.
func (b *builder) extGState(d pdfread.Dict, where string) {
	f := b.f
	tr2, _ := f.Resolve(d["TR2"]).(pdfread.Name)
	var tr2v any
	if tr2 != "" {
		tr2v = string(tr2)
	}
	b.add("PDExtGState", nil, where, map[string]any{
		"containsTR": d["TR"] != nil, "containsTR2": d["TR2"] != nil, "TR2NameValue": tr2v,
		"containsHTP": d["HTP"] != nil,
	})
	switch bm := f.Resolve(d["BM"]).(type) {
	case pdfread.Name:
		b.add("CosBM", []string{"CosName"}, where+", blend mode", map[string]any{"internalRepresentation": string(bm)})
	case pdfread.Array:
		for _, x := range bm {
			if n, ok := f.Resolve(x).(pdfread.Name); ok {
				b.add("CosBM", []string{"CosName"}, where+", blend mode", map[string]any{"internalRepresentation": string(n)})
			}
		}
	}
	if ri, ok := f.Resolve(d["RI"]).(pdfread.Name); ok {
		b.add("CosRenderingIntent", []string{"CosName"}, where+", rendering intent", map[string]any{"internalRepresentation": string(ri)})
	}
}

// image: an image XObject's or inline image's dictionary.
func (b *builder) image(d pdfread.Dict, inline bool, where string) {
	f := b.f
	get := func(long, short pdfread.Name) any {
		if v, ok := d[long]; ok {
			return f.Resolve(v)
		}
		if inline && short != "" {
			return f.Resolve(d[short])
		}
		return nil
	}
	interp, _ := get("Interpolate", "I").(bool)
	mask, _ := get("ImageMask", "IM").(bool)
	var bpc any
	if v, ok := f.Num(get("BitsPerComponent", "BPC")); ok {
		bpc = v
	}
	typ, supers := "PDXImage", []string{"PDXObject"}
	if inline {
		typ, supers = "PDInlineImage", []string{"PDXImage", "PDXObject"}
	}
	b.add(typ, supers, where, map[string]any{
		"Interpolate": interp, "isMask": mask, "BitsPerComponent": bpc, "Subtype": "Image",
		"containsAlternates": d["Alternates"] != nil, "containsOPI": d["OPI"] != nil,
	})
	if ri, ok := f.Resolve(d["Intent"]).(pdfread.Name); ok {
		b.add("CosRenderingIntent", []string{"CosName"}, where+", rendering intent", map[string]any{"internalRepresentation": string(ri)})
	}
	if !inline {
		if m, ok := f.Resolve(d["Mask"]).(pdfread.Stream); ok {
			var mb any
			if v, ok := f.Num(m.Dict["BitsPerComponent"]); ok {
				mb = v
			}
			b.add("PDMaskImage", []string{"PDXImage", "PDXObject"}, where+", mask", map[string]any{
				"BitsPerComponent": mb, "isMask": true, "Interpolate": false, "Subtype": "Image",
				"containsAlternates": false, "containsOPI": false,
			})
		}
	}
}
