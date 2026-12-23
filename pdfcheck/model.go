package pdfcheck

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strings"
	"unicode/utf16"

	"github.com/legacyparity/pdfcheck/pdfread"
)

// The validation model: the objects veraPDF's rules test, with the
// properties this package computes. A property it does not compute is
// simply absent, so a rule that needs it is reported as not checked.

type builder struct {
	f    *pdfread.File
	objs []*Object
	root pdfread.Dict
	// Structure: marked-content ids of each page that belong to a
	// structure element, and the element's language.
	parentTree map[int]map[int]*structRef // StructParents key -> MCID -> element
	parentObj  map[int]pdfread.Dict       // StructParent key -> element (annotations, forms)
	roleMap    pdfread.Dict
	fonts      map[any]*Object
	finfo      map[string]*fontInfo
	reader     map[string]*pdfread.Font
	glyphs     map[glyphKey]bool
	same       map[string]*Object // objects of the current page that repeat
	pageNo     int
	xforms     map[pdfread.Ref]*Object // form XObjects read
	clips      map[string]bool         // media clips read
}

type structRef struct {
	dict pdfread.Dict
	lang any // nil: none on the element or above it; an empty string is a language entry too
}

func (b *builder) add(typ string, supers []string, where string, props map[string]any) *Object {
	o := &Object{Type: typ, Supers: supers, Props: props, Where: where, Page: b.pageNo}
	b.objs = append(b.objs, o)
	return o
}

// Build computes the model objects of a file.
func Build(f *pdfread.File) []*Object {
	b := &builder{f: f, fonts: map[any]*Object{}, finfo: map[string]*fontInfo{}, glyphs: map[glyphKey]bool{},
		reader: map[string]*pdfread.Font{}, same: map[string]*Object{},
		xforms: map[pdfread.Ref]*Object{}, clips: map[string]bool{}}
	b.root = f.Dict(f.Trailer["Root"])
	if b.root == nil {
		b.root = pdfread.Dict{}
	}
	b.document()
	b.metadata()
	b.structure()
	b.pages()
	b.forms()
	b.actions(b.root["OpenAction"], "document")
	return b.objs
}

// textOf decodes a PDF text string (PDFDocEncoding or UTF-16).
func textOf(v any) (string, bool) {
	s, ok := v.(pdfread.String)
	if !ok {
		if n, ok := v.(pdfread.Name); ok {
			return string(n), true
		}
		return "", false
	}
	b := []byte(s)
	if len(b) >= 2 && b[0] == 0xFE && b[1] == 0xFF {
		u := make([]uint16, 0, len(b)/2)
		for i := 2; i+1 < len(b); i += 2 {
			u = append(u, uint16(b[i])<<8|uint16(b[i+1]))
		}
		return string(utf16.Decode(u)), true
	}
	if len(b) >= 3 && b[0] == 0xEF && b[1] == 0xBB && b[2] == 0xBF {
		return string(b[3:]), true
	}
	r := make([]rune, len(b))
	for i, c := range b {
		r[i] = rune(c)
	}
	return string(r), true
}

// str gives a text property, or nil when the entry is absent.
func (b *builder) str(d pdfread.Dict, key pdfread.Name) any {
	if d == nil {
		return nil
	}
	if s, ok := textOf(b.f.Resolve(d[key])); ok {
		return s
	}
	return nil
}

func (b *builder) name(d pdfread.Dict, key pdfread.Name) any {
	if d == nil {
		return nil
	}
	if n, ok := b.f.Resolve(d[key]).(pdfread.Name); ok {
		return string(n)
	}
	return nil
}

func (b *builder) num(d pdfread.Dict, key pdfread.Name) any {
	if d == nil {
		return nil
	}
	if v, ok := b.f.Num(d[key]); ok {
		return v
	}
	return nil
}

func (b *builder) boolean(d pdfread.Dict, key pdfread.Name) any {
	if d == nil {
		return nil
	}
	if v, ok := b.f.Resolve(d[key]).(bool); ok {
		return v
	}
	return nil
}

// Document level.

var reHeader = regexp.MustCompile(`%PDF-\d\.\d`)

func (b *builder) document() {
	f := b.f
	raw := f.Raw()
	header := ""
	offset := -1
	if loc := reHeader.FindIndex(raw[:min(len(raw), 1024)]); loc != nil {
		header, offset = string(raw[loc[0]:loc[1]]), loc[0]
	}
	markInfo := f.Dict(b.root["MarkInfo"])
	vp := f.Dict(b.root["ViewerPreferences"])
	// The comment after the header: four bytes over 127 mark the file
	// as binary; -1 where there are not four.
	hb := [4]float64{-1, -1, -1, -1}
	if offset >= 0 {
		rest := raw[offset+len(header):]
		i := 0
		for i < len(rest) && (rest[i] == '\r' || rest[i] == '\n') {
			i++
		}
		if i < len(rest) && rest[i] == '%' {
			for k := 0; k < 4 && i+1+k < len(rest); k++ {
				hb[k] = float64(rest[i+1+k])
			}
		}
	}
	// Bytes after the last %%EOF, one end-of-line marker allowed.
	post := 0.0
	if i := bytes.LastIndex(raw, []byte("%%EOF")); i >= 0 {
		tail := raw[i+5:]
		switch {
		case bytes.HasPrefix(tail, []byte("\r\n")):
			tail = tail[2:]
		case bytes.HasPrefix(tail, []byte("\n")), bytes.HasPrefix(tail, []byte("\r")):
			tail = tail[1:]
		}
		post = float64(len(tail))
	}
	var lastID any
	if ids := f.Array(f.Trailer["ID"]); len(ids) > 1 {
		if s, ok := f.Resolve(ids[1]).(pdfread.String); ok {
			lastID = fmt.Sprintf("%x", []byte(s))
		}
	}
	needs, _ := f.Resolve(b.root["NeedsRendering"]).(bool)
	props := map[string]any{
		"header": header, "headerOffset": float64(offset),
		"headerByte1": hb[0], "headerByte2": hb[1], "headerByte3": hb[2], "headerByte4": hb[3],
		"postEOFDataSize": post, "lastID": lastID, "nrIndirects": float64(f.NumObjects()),
		"NeedsRendering": needs, "Requirements": nilIfNone(f.Resolve(b.root["Requirements"])),
		"Marked": b.boolean(markInfo, "Marked"), "Suspects": b.boolean(markInfo, "Suspects"),
		"DisplayDocTitle": b.boolean(vp, "DisplayDocTitle"),
		"isLinearized":    false,
	}
	if markInfo == nil {
		props["Marked"], props["Suspects"] = nil, nil
	}
	b.add("CosDocument", nil, "document", props)
	b.add("CosTrailer", nil, "trailer", map[string]any{"isEncrypted": f.Trailer["Encrypt"] != nil})
	if enc := f.Dict(f.Trailer["Encrypt"]); enc != nil {
		b.add("PDEncryption", nil, "encryption", map[string]any{"P": b.num(enc, "P")})
	}
	lang := b.str(b.root, "Lang")
	b.add("PDDocument", nil, "document", map[string]any{
		"containsMetadata":               b.root["Metadata"] != nil,
		"containsStructTreeRoot":         f.Dict(b.root["StructTreeRoot"]) != nil,
		"containsLang":                   lang != nil,
		"containsAlternatePresentations": f.Dict(b.root["Names"]) != nil && f.Dict(b.root["Names"])["AlternatePresentations"] != nil,
		"containsAA":                     b.root["AA"] != nil,
	})
	b.outputIntents()
	if lang != nil {
		b.cosLang(lang.(string), "catalog")
	}
	// Outlines: each item.
	if ol := f.Dict(b.root["Outlines"]); ol != nil {
		seen := map[pdfread.Ref]bool{}
		var walk func(v any, depth int)
		walk = func(v any, depth int) {
			for depth < 64 {
				if r, ok := v.(pdfread.Ref); ok {
					if seen[r] {
						return
					}
					seen[r] = true
				}
				d := f.Dict(v)
				if d == nil {
					return
				}
				b.add("PDOutline", nil, "outline", map[string]any{})
				if d["First"] != nil {
					walk(d["First"], depth+1)
				}
				v = d["Next"]
			}
		}
		walk(ol["First"], 0)
	}
	// Optional content configurations.
	if oc := f.Dict(b.root["OCProperties"]); oc != nil {
		cfgs := []any{oc["D"]}
		cfgs = append(cfgs, f.Array(oc["Configs"])...)
		for _, c := range cfgs {
			if d := f.Dict(c); d != nil {
				b.add("PDOCConfig", nil, "optional content", map[string]any{"Name": b.str(d, "Name"), "AS": d["AS"]})
			}
		}
	}
	// Embedded files.
	if names := f.Dict(b.root["Names"]); names != nil {
		b.nameTree(f.Dict(names["EmbeddedFiles"]), func(v any) { b.fileSpec(v) }, 0)
	}
}

func (b *builder) nameTree(n pdfread.Dict, fn func(any), depth int) {
	if n == nil || depth > 32 {
		return
	}
	a := b.f.Array(n["Names"])
	for i := 1; i < len(a); i += 2 {
		fn(a[i])
	}
	for _, k := range b.f.Array(n["Kids"]) {
		b.nameTree(b.f.Dict(k), fn, depth+1)
	}
}

func (b *builder) fileSpec(v any) {
	d := b.f.Dict(v)
	if d == nil {
		return
	}
	b.add("CosFileSpecification", nil, "embedded file", map[string]any{
		"containsEF": d["EF"] != nil, "F": b.str(d, "F"), "UF": b.str(d, "UF"),
	})
}

func (b *builder) cosLang(s, where string) {
	b.add("CosLang", nil, where, map[string]any{"unicodeValue": s})
}

// XMP metadata.

var (
	reUAPart   = regexp.MustCompile(`(?s)(\w+):part\s*=\s*["']([^"']*)["']|<(\w+):part>\s*([^<]*)<`)
	reNSPrefix = regexp.MustCompile(`xmlns:(\w+)\s*=\s*["']([^"']+)["']`)
)

func (b *builder) metadata() {
	st, ok := b.f.Resolve(b.root["Metadata"]).(pdfread.Stream)
	if !ok {
		return
	}
	x, err := b.f.Decode(st)
	if err != nil {
		return
	}
	// UTF-16 packets are read as UTF-8 text.
	enc := "UTF-8"
	head := x[:min(len(x), 64)]
	switch {
	case bytes.HasPrefix(x, []byte{0xFE, 0xFF}) || bytes.Contains(head, []byte{0, '<', 0, '?'}):
		enc, x = "UTF-16BE", utf16to8(x, true)
	case bytes.HasPrefix(x, []byte{0xFF, 0xFE}) || bytes.Contains(head, []byte{'<', 0, '?', 0}):
		enc, x = "UTF-16LE", utf16to8(x, false)
	}
	if !wellFormed(x) {
		// veraPDF cannot read the packet: no encoding, and nothing
		// identified from it.
		b.add("MainXMPPackage", []string{"XMPPackage"}, "metadata", map[string]any{
			"containsPDFUAIdentification": false, "dc_title": nil, "containsPDFAIdentification": false,
			"actualEncoding": nil, "bytes": nil, "encoding": nil,
		})
		return
	}
	prefixes := map[string][]string{} // namespace -> its prefixes, in order
	for _, m := range reNSPrefix.FindAllSubmatch(x, -1) {
		ns, p := string(m[2]), string(m[1])
		if !slices.Contains(prefixes[ns], p) {
			prefixes[ns] = append(prefixes[ns], p)
		}
	}
	pkg := map[string]any{"containsPDFUAIdentification": false, "dc_title": nil, "containsPDFAIdentification": false}
	// The xpacket header's bytes and encoding attributes (deprecated), the
	// encoding the packet is actually in, and whether it is well-formed XML.
	pkg["bytes"], pkg["encoding"] = nil, nil
	if m := reXPacket.FindSubmatch(x); m != nil {
		if a := reAttr("bytes").FindSubmatch(m[0]); a != nil {
			pkg["bytes"] = string(a[1])
		}
		if a := reAttr("encoding").FindSubmatch(m[0]); a != nil {
			pkg["encoding"] = string(a[1])
		}
	}
	pkg["actualEncoding"] = enc
	// dc:title, and every rdf:Alt with its x-default entry.
	if i := bytes.Index(x, []byte("<dc:title")); i >= 0 {
		if j := bytes.Index(x[i:], []byte("</dc:title>")); j > 0 {
			block := x[i : i+j]
			pkg["dc_title"] = stripTags(string(block))
		}
	}
	reAlt := regexp.MustCompile(`(?s)<rdf:Alt>(.*?)</rdf:Alt>`)
	for _, m := range reAlt.FindAllSubmatch(x, -1) {
		b.add("XMPLangAlt", nil, "metadata", map[string]any{"xDefault": onlyXDefault(m[1])})
	}
	uaNS := "http://www.aiim.org/pdfua/ns/id/"
	aNS := "http://www.aiim.org/pdfa/ns/id/"
	// value and prefix of a property of a namespace, whichever of the
	// namespace's prefixes the packet uses for it.
	find := func(ns, name string) (value, prefix any) {
		for _, p := range prefixes[ns] {
			if v := xmpValue(x, p, name); v != nil {
				return v, p
			}
		}
		return nil, nil
	}
	prefix := func(ns, name string) any { _, p := find(ns, name); return p }
	if part, p := find(uaNS, "part"); part != nil {
		pkg["containsPDFUAIdentification"] = true
		b.add("PDFUAIdentification", nil, "metadata", map[string]any{
			"part": toNum(part), "partPrefix": p, "amdPrefix": prefix(uaNS, "amd"), "corrPrefix": prefix(uaNS, "corr"),
		})
	}
	if part, p := find(aNS, "part"); part != nil {
		pkg["containsPDFAIdentification"] = true
		conf, confPrefix := find(aNS, "conformance")
		b.add("PDFAIdentification", nil, "metadata", map[string]any{
			"part": toNum(part), "conformance": conf, "partPrefix": p, "conformancePrefix": confPrefix,
			"amdPrefix": prefix(aNS, "amd"), "revPrefix": prefix(aNS, "rev"), "corrPrefix": prefix(aNS, "corr"),
		})
	}
	b.add("MainXMPPackage", []string{"XMPPackage"}, "metadata", pkg)
}

var reXPacket = regexp.MustCompile(`<\?xpacket\s+begin=[^?]*\?>`)

func reAttr(name string) *regexp.Regexp {
	return regexp.MustCompile(`\b` + name + `\s*=\s*["']([^"']*)["']`)
}

// wellFormed reports whether an XMP packet parses as XML.
func wellFormed(x []byte) bool {
	d := xml.NewDecoder(bytes.NewReader(x))
	d.Strict = true
	d.CharsetReader = func(label string, in io.Reader) (io.Reader, error) { return in, nil }
	for {
		_, err := d.Token()
		if err == io.EOF {
			return true
		}
		if err != nil {
			return false
		}
	}
}

func utf16to8(x []byte, be bool) []byte {
	if len(x) >= 2 && (x[0] == 0xFE && x[1] == 0xFF || x[0] == 0xFF && x[1] == 0xFE) {
		x = x[2:]
	}
	u := make([]uint16, len(x)/2)
	for i := range u {
		if be {
			u[i] = uint16(x[2*i])<<8 | uint16(x[2*i+1])
		} else {
			u[i] = uint16(x[2*i+1])<<8 | uint16(x[2*i])
		}
	}
	return []byte(string(utf16.Decode(u)))
}

func nilIfNone(v any) any {
	if v == nil {
		return nil
	}
	return "present"
}

// outputIntents: the catalog's output intents and their ICC profiles.
func (b *builder) outputIntents() {
	f := b.f
	arr := f.Array(b.root["OutputIntents"])
	if len(arr) == 0 {
		return
	}
	var first any
	same := true
	for i, oi := range arr {
		d := f.Dict(oi)
		if d == nil {
			continue
		}
		where := fmt.Sprintf("output intent %d", i+1)
		b.add("PDOutputIntent", nil, where, map[string]any{
			"S": b.name(d, "S"), "containsDestOutputProfileRef": d["DestOutputProfileRef"] != nil,
		})
		ref, isRef := d["DestOutputProfile"].(pdfread.Ref)
		if d["DestOutputProfile"] != nil {
			if first == nil {
				first = d["DestOutputProfile"]
			} else if !isRef || first != any(ref) {
				same = false
			}
		}
		st, ok := f.Resolve(d["DestOutputProfile"]).(pdfread.Stream)
		if !ok {
			continue
		}
		data, err := f.Decode(st)
		if err != nil || len(data) < 128 {
			continue
		}
		major, minor := float64(data[8]), float64(data[9]>>4)
		b.add("ICCOutputProfile", []string{"ICCProfile"}, where+" (profile)", map[string]any{
			"S": b.name(d, "S"), "deviceClass": string(data[12:16]), "colorSpace": string(data[16:20]),
			"version": major + minor/10, "N": b.num(st.Dict, "N"),
		})
	}
	b.add("OutputIntents", nil, "output intents", map[string]any{"sameOutputProfileIndirect": same})
}

func stripTags(s string) string {
	var out strings.Builder
	in := false
	for _, c := range s {
		switch {
		case c == '<':
			in = true
		case c == '>':
			in = false
		case !in:
			out.WriteRune(c)
		}
	}
	return strings.TrimSpace(out.String())
}

// xmpValue finds prefix:name as an attribute or an element.
func xmpValue(x []byte, prefix, name string) any {
	re := regexp.MustCompile(`(?s)` + regexp.QuoteMeta(prefix+":"+name) + `\s*=\s*["']([^"']*)["']|<` + regexp.QuoteMeta(prefix+":"+name) + `>\s*([^<]*)<`)
	m := re.FindSubmatch(x)
	if m == nil {
		return nil
	}
	if m[1] != nil {
		return strings.TrimSpace(string(m[1]))
	}
	return strings.TrimSpace(string(m[2]))
}

var reXMLLang = regexp.MustCompile(`xml:lang\s*=\s*["']([^"']*)["']`)

// onlyXDefault says whether an alternative text has an x-default entry and
// no entry in a named language.
func onlyXDefault(alt []byte) bool {
	any := false
	for _, m := range reXMLLang.FindAllSubmatch(alt, -1) {
		if string(m[1]) != "x-default" {
			return false
		}
		any = true
	}
	return any
}

// Structure tree.

// standardTypes are the standard structure types of PDF 1.7. A package
// variable initialiser, so it is ready before any init function runs.
var standardTypes = func() map[string]bool {
	m := map[string]bool{}
	for _, s := range strings.Fields(`Document Part Art Sect Div BlockQuote Caption TOC TOCI Index NonStruct Private
		P H H1 H2 H3 H4 H5 H6 L LI Lbl LBody Table TR TH TD THead TBody TFoot
		Span Quote Note Reference BibEntry Code Link Annot Ruby RB RT RP Warichu WT WP
		Figure Formula Form`) {
		m[s] = true
	}
	return m
}()

// seType is the model type of a structure element of a standard type.
func seType(std string) string {
	switch std {
	case "H1", "H2", "H3", "H4", "H5", "H6":
		return "SEHn"
	case "":
		return "SENonStandard"
	}
	return "SE" + std
}

func (b *builder) structure() {
	f := b.f
	st := f.Dict(b.root["StructTreeRoot"])
	if st == nil {
		return
	}
	b.roleMap = f.Dict(st["RoleMap"])
	b.parentTree = map[int]map[int]*structRef{}
	b.parentObj = map[int]pdfread.Dict{}
	// The parent tree: page key -> array of elements by MCID.
	var pt func(v any, depth int)
	pt = func(v any, depth int) {
		d := f.Dict(v)
		if d == nil || depth > 32 {
			return
		}
		nums := f.Array(d["Nums"])
		for i := 0; i+1 < len(nums); i += 2 {
			key, ok := f.Num(nums[i])
			if !ok {
				continue
			}
			arr, isArr := f.Resolve(nums[i+1]).(pdfread.Array)
			if !isArr {
				if ed := f.Dict(nums[i+1]); ed != nil {
					b.parentObj[int(key)] = ed
				}
				continue
			}
			m := map[int]*structRef{}
			for mcid, e := range arr {
				if ed := f.Dict(e); ed != nil {
					m[mcid] = &structRef{dict: ed, lang: b.inheritedLang(ed)}
				}
			}
			b.parentTree[int(key)] = m
		}
		for _, k := range f.Array(d["Kids"]) {
			pt(k, depth+1)
		}
	}
	pt(st["ParentTree"], 0)

	seen := map[pdfread.Ref]bool{}
	var hnLevels []int
	// The table being read: its rows, each a list of cells. Tables nest.
	type grid struct {
		obj  *Object
		rows [][]*cell
	}
	var tables []*grid
	var notes []*Object
	pageNo := map[pdfread.Ref]int{}
	for i, p := range b.pageList() {
		pageNo[p.ref] = i + 1
	}
	pageNo[pdfread.Ref{}] = 0
	// walk reads one element and what is under it, and gives the first page
	// it has content on (0 when it does not say).
	var walk func(v any, parentStd string, parentLang any, depth int) int
	walk = func(v any, parentStd string, parentLang any, depth int) int {
		if depth > 200 {
			return 0
		}
		if r, ok := v.(pdfread.Ref); ok {
			if seen[r] {
				return 0
			}
			seen[r] = true
		}
		d := f.Dict(v)
		if d == nil {
			return 0
		}
		pg, _ := d["Pg"].(pdfread.Ref)
		s, ok := f.Resolve(d["S"]).(pdfread.Name)
		if !ok {
			return pageNo[pg] // marked-content or object reference
		}
		std, circular, remapped := b.standardType(string(s))
		var kidsStd []string
		var kids []any
		switch k := f.Resolve(d["K"]).(type) {
		case pdfread.Array:
			kids = k
		case nil:
		default:
			kids = []any{d["K"]}
		}
		for _, k := range kids {
			kd := f.Dict(k)
			if kd == nil {
				continue
			}
			if ks, ok := f.Resolve(kd["S"]).(pdfread.Name); ok {
				kstd, _, _ := b.standardType(string(ks))
				kidsStd = append(kidsStd, kstd)
			}
		}
		lang := b.str(d, "Lang")
		if lang != nil {
			b.cosLang(lang.(string), "structure element")
		}
		typ := seType(std)
		props := map[string]any{
			"standardType":              std,
			"valueS":                    string(s),
			"kidsStandardTypes":         strings.Join(kidsStd, "&"),
			"parentStandardType":        parentStd,
			"ActualText":                b.str(d, "ActualText"),
			"Alt":                       b.str(d, "Alt"),
			"E":                         b.str(d, "E"),
			"containsLang":              lang != nil,
			"parentLang":                parentLang,
			"containsParent":            d["P"] != nil,
			"circularMappingExist":      circular,
			"remappedStandardType":      remapped,
			"isNotMappedToStandardType": std == "" && !circular, // a circle is a fault of its own (7.1-6)
		}
		if std == "Note" {
			props["noteID"] = b.str(d, "ID")
		}
		if std == "Form" {
			props["roleAttribute"] = nil
			for _, a := range b.attributes(d) {
				if a["O"] == "PrintField" && a["Role"] != nil {
					props["roleAttribute"] = a["Role"]
				}
			}
		}
		if typ == "SEHn" {
			level := int(std[1] - '0')
			ok := len(hnLevels) == 0 && level == 1 || len(hnLevels) > 0 && level <= hnLevels[len(hnLevels)-1]+1
			props["hasCorrectNestingLevel"] = ok
			hnLevels = append(hnLevels, level)
		}
		supers := []string{"PDStructElem"}
		if std == "TD" || std == "TH" {
			supers = append(supers, "SETableCell")
		}
		obj := b.add(typ, supers, "structure element "+string(s), props)
		obj.Page = pageNo[pg]
		if std == "Note" {
			notes = append(notes, obj)
		}
		if std == "Form" {
			props["hasOneInteractiveChild"] = b.oneWidget(kids)
		}
		inTable := len(tables) > 0
		switch {
		case std == "Table":
			tables = append(tables, &grid{obj: obj})
			defer func() {
				g := tables[len(tables)-1]
				tables = tables[:len(tables)-1]
				b.table(g.obj, g.rows)
			}()
		case std == "TR" && inTable && (parentStd == "Table" || parentStd == "THead" || parentStd == "TBody" || parentStd == "TFoot"):
			g := tables[len(tables)-1]
			g.rows = append(g.rows, nil)
		case (std == "TH" || std == "TD") && inTable && parentStd == "TR" && len(tables[len(tables)-1].rows) > 0:
			g := tables[len(tables)-1]
			g.rows[len(g.rows)-1] = append(g.rows[len(g.rows)-1], b.newCell(d, obj, std))
		case std == "TH" || std == "TD": // a cell outside a table's rows: in no grid
			props["hasIntersection"], props["hasConnectedHeader"], props["unknownHeaders"] = false, true, ""
		}
		nextLang := parentLang
		if lang != nil {
			nextLang = lang
		}
		for _, k := range kids {
			if n := walk(k, std, nextLang, depth+1); obj.Page == 0 {
				obj.Page = n
			}
		}
		return obj.Page
	}
	rootKids := f.Resolve(st["K"])
	if a, ok := rootKids.(pdfread.Array); ok {
		for _, k := range a {
			walk(k, "", nil, 0)
		}
	} else if rootKids != nil {
		walk(st["K"], "", nil, 0)
	}
	used := map[string]bool{} // the first note with an ID is right, the later ones are not
	for _, n := range notes {
		id, ok := n.Props["noteID"].(string)
		n.Props["hasDuplicateNoteID"] = ok && used[id]
		if ok {
			used[id] = true
		}
	}
}

// oneWidget says whether a Form element holds exactly one child, a widget.
func (b *builder) oneWidget(kids []any) bool {
	if len(kids) != 1 {
		return false
	}
	k := b.f.Dict(kids[0])
	if t, _ := b.f.Resolve(k["Type"]).(pdfread.Name); t != "OBJR" {
		return false
	}
	sub, _ := b.f.Resolve(b.f.Dict(k["Obj"])["Subtype"]).(pdfread.Name)
	return sub == "Widget"
}

// standardType follows the role map to a standard type ("" if none), and
// says whether the mapping is circular and whether a standard type was
// itself remapped.
func (b *builder) standardType(s string) (std string, circular bool, remapped any) {
	seen := map[string]bool{}
	cur := s
	remapped = nil
	for i := 0; i < 32; i++ {
		if b.roleMap != nil {
			if next, ok := b.f.Resolve(b.roleMap[pdfread.Name(cur)]).(pdfread.Name); ok {
				if string(next) == cur { // mapped to itself
					if standardTypes[cur] {
						return cur, true, remapped
					}
					return "", true, remapped
				}
				if standardTypes[cur] && i == 0 {
					remapped = string(next)
				}
				if standardTypes[cur] {
					return cur, false, remapped
				}
				if seen[string(next)] {
					return "", true, remapped
				}
				seen[cur] = true
				cur = string(next)
				continue
			}
		}
		if standardTypes[cur] {
			return cur, false, remapped
		}
		return "", false, remapped
	}
	return "", true, remapped
}

func (b *builder) attributes(d pdfread.Dict) []map[string]any {
	var out []map[string]any
	add := func(v any) {
		if a := b.f.Dict(v); a != nil {
			m := map[string]any{"O": b.name(a, "O"), "Role": b.name(a, "Role")}
			out = append(out, m)
		}
	}
	switch a := b.f.Resolve(d["A"]).(type) {
	case pdfread.Array:
		for _, x := range a {
			add(x)
		}
	case pdfread.Dict:
		add(a)
	}
	return out
}

func (b *builder) inheritedLang(d pdfread.Dict) any {
	for i := 0; d != nil && i < 64; i++ {
		if l := b.str(d, "Lang"); l != nil {
			return l
		}
		d = b.f.Dict(d["P"])
	}
	return nil
}

// structLang is the language entry of the structure element that an
// annotation or a form field belongs to: its own, not one above it.
func (b *builder) structLang(d pdfread.Dict) any {
	if v, ok := b.f.Num(d["StructParent"]); ok {
		return b.str(b.parentObj[int(v)], "Lang")
	}
	return nil
}

// Interactive forms.

func (b *builder) forms() {
	af := b.f.Dict(b.root["AcroForm"])
	if af == nil {
		return
	}
	// XFA forms: their config packet says whether they render dynamically.
	dyn := any(nil)
	var xfa []byte
	switch x := b.f.Resolve(af["XFA"]).(type) {
	case pdfread.Stream:
		xfa, _ = b.f.Decode(x)
	case pdfread.Array:
		for i := 1; i < len(x); i += 2 {
			if st, ok := b.f.Resolve(x[i]).(pdfread.Stream); ok {
				d, _ := b.f.Decode(st)
				xfa = append(xfa, d...)
			}
		}
	}
	if m := regexp.MustCompile(`<dynamicRender[^>]*>\s*([A-Za-z]+)\s*</dynamicRender`).FindSubmatch(xfa); m != nil {
		dyn = string(m[1])
	}
	b.add("PDAcroForm", nil, "form", map[string]any{"dynamicRender": dyn, "NeedAppearances": b.boolean(af, "NeedAppearances"), "containsXFA": af["XFA"] != nil})
	seen := map[pdfread.Ref]bool{}
	var walk func(v any, depth int)
	walk = func(v any, depth int) {
		if depth > 32 {
			return
		}
		if r, ok := v.(pdfread.Ref); ok {
			if seen[r] {
				return
			}
			seen[r] = true
		}
		d := b.f.Dict(v)
		if d == nil {
			return
		}
		lang := b.str(d, "Lang")
		b.add("PDFormField", nil, "form field", map[string]any{"TU": b.str(d, "TU"), "containsLang": lang != nil || b.structLang(d) != nil, "FT": b.name(d, "FT")})
		for _, k := range b.f.Array(d["Kids"]) {
			if kd := b.f.Dict(k); kd != nil && (kd["T"] != nil || kd["Kids"] != nil) {
				walk(k, depth+1)
			}
		}
	}
	for _, fld := range b.f.Array(af["Fields"]) {
		walk(fld, 0)
	}
}

func (b *builder) where(format string, a ...any) string { return fmt.Sprintf(format, a...) }
