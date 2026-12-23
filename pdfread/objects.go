// Package pdfread reads PDF files: objects, streams, fonts and the operators
// that draw a page. It supports classic and stream
// cross-reference tables, object streams, Flate, LZW, RunLength, ASCIIHex and ASCII85
// streams, simple, Type 0 (CID) and Type 3 fonts, and encrypted files that
// open without a password (see crypt.go).
package pdfread

import (
	"bytes"
	"errors"
	"fmt"
	"regexp"
	"strconv"
)

// Object kinds.
type (
	Name   string
	String []byte
	Array  []any
	Dict   map[Name]any
	Ref    struct{ Num, Gen int }
	Stream struct {
		Dict Dict
		Raw  []byte
	}
	keyword string
)

// File is an opened PDF.
type File struct {
	data    []byte
	xref    map[int]xent
	Trailer Dict
	cache   map[int]any
	depth   int
	// Encrypted is true for an encrypted file that opened without a
	// password; its permission flags are not carried over.
	Encrypted bool
	crypt     *crypter
	hidden    map[int]map[string]int
	// Repaired is true when the cross-reference table was unusable and the
	// objects were found by scanning the file.
	Repaired bool
}

type xent struct {
	off    int64 // byte offset, or object stream number
	inStm  bool
	index  int
	exists bool
}

// Limits keep hostile files from exhausting memory or time.
const (
	MaxObjects      = 10_000_000
	MaxStreamOutput = 256 << 20
	maxDepth        = 64
)

// Open parses a PDF held in memory.
func Open(data []byte) (*File, error) {
	f := &File{data: data, xref: map[int]xent{}, cache: map[int]any{}}
	if err := f.readXref(); err != nil || f.Trailer["Root"] == nil {
		f.xref, f.Trailer, f.Repaired = map[int]xent{}, nil, true
		if err := f.scan(); err != nil {
			return nil, err
		}
	}
	if f.Trailer["Encrypt"] != nil {
		if err := f.setupCrypt(); err != nil {
			return nil, err
		}
		f.Encrypted = true
		f.cache = map[int]any{} // objects read before the key was known
	}
	return f, nil
}

var reStartXref = regexp.MustCompile(`startxref\s+(\d+)`)

func (f *File) readXref() error {
	tail := f.data
	if len(tail) > 4096 {
		tail = tail[len(tail)-4096:]
	}
	ms := reStartXref.FindAllSubmatch(tail, -1)
	if ms == nil {
		return errors.New("no startxref")
	}
	off, _ := strconv.ParseInt(string(ms[len(ms)-1][1]), 10, 64)
	seen := map[int64]bool{}
	for off > 0 && !seen[off] {
		seen[off] = true
		if off >= int64(len(f.data)) {
			return errors.New("xref offset out of range")
		}
		trailer, err := f.readXrefAt(off)
		if err != nil {
			return err
		}
		if f.Trailer == nil {
			f.Trailer = trailer
		}
		if hy, ok := trailer["XRefStm"].(int64); ok && !seen[hy] {
			seen[hy] = true
			if _, err := f.readXrefAt(hy); err != nil {
				return err
			}
		}
		prev, _ := trailer["Prev"].(int64)
		off = prev
	}
	return nil
}

// readXrefAt reads one cross-reference section. Entries already known (from
// a newer section) are kept.
func (f *File) readXrefAt(off int64) (Dict, error) {
	lx := &lexer{b: f.data, p: int(off)}
	lx.skipSpace()
	if bytes.HasPrefix(f.data[lx.p:], []byte("xref")) {
		lx.p += 4
		for {
			lx.skipSpace()
			if bytes.HasPrefix(f.data[lx.p:], []byte("trailer")) {
				lx.p += 7
				t, err := lx.object()
				if err != nil {
					return nil, err
				}
				d, ok := t.(Dict)
				if !ok {
					return nil, errors.New("bad trailer")
				}
				return d, nil
			}
			a, err1 := lx.object()
			b, err2 := lx.object()
			start, ok1 := a.(int64)
			count, ok2 := b.(int64)
			if err1 != nil || err2 != nil || !ok1 || !ok2 || count < 0 || start < 0 || start+count > MaxObjects {
				return nil, errors.New("bad xref subsection")
			}
			lx.skipSpace()
			for i := int64(0); i < count; i++ {
				if lx.p+18 > len(f.data) {
					return nil, errors.New("truncated xref")
				}
				line := f.data[lx.p : lx.p+18]
				lx.p += 18
				for lx.p < len(f.data) && (f.data[lx.p] == '\r' || f.data[lx.p] == '\n' || f.data[lx.p] == ' ') {
					lx.p++
				}
				o, err := strconv.ParseInt(string(bytes.TrimSpace(line[:10])), 10, 64)
				if err != nil {
					return nil, errors.New("bad xref entry")
				}
				n := int(start + i)
				if _, known := f.xref[n]; !known {
					f.xref[n] = xent{off: o, exists: line[17] == 'n'}
				}
			}
		}
	}
	// Cross-reference stream.
	_, _, obj, err := f.objectAt(off)
	if err != nil {
		return nil, err
	}
	s, ok := obj.(Stream)
	if !ok || s.Dict["Type"] != Name("XRef") {
		return nil, errors.New("no xref at offset")
	}
	data, err := f.Decode(s)
	if err != nil {
		return nil, err
	}
	w, _ := s.Dict["W"].(Array)
	if len(w) != 3 {
		return nil, errors.New("bad xref stream W")
	}
	var ws [3]int
	for i := range ws {
		v, _ := w[i].(int64)
		if v < 0 || v > 8 {
			return nil, errors.New("bad xref stream W")
		}
		ws[i] = int(v)
	}
	size, _ := s.Dict["Size"].(int64)
	index := Array{int64(0), size}
	if ix, ok := s.Dict["Index"].(Array); ok {
		index = ix
	}
	p, rec := 0, ws[0]+ws[1]+ws[2]
	if rec == 0 {
		return nil, errors.New("bad xref stream W")
	}
	field := func(b []byte, def int64) int64 {
		if len(b) == 0 {
			return def
		}
		var v int64
		for _, c := range b {
			v = v<<8 | int64(c)
		}
		return v
	}
	for i := 0; i+1 < len(index); i += 2 {
		start, _ := index[i].(int64)
		count, _ := index[i+1].(int64)
		if start < 0 || count < 0 || start+count > MaxObjects {
			return nil, errors.New("bad xref stream index")
		}
		for j := int64(0); j < count && p+rec <= len(data); j++ {
			e := data[p : p+rec]
			p += rec
			typ := field(e[:ws[0]], 1)
			a, b := field(e[ws[0]:ws[0]+ws[1]], 0), field(e[ws[0]+ws[1]:], 0)
			n := int(start + j)
			if _, known := f.xref[n]; known {
				continue
			}
			switch typ {
			case 1:
				f.xref[n] = xent{off: a, exists: true}
			case 2:
				f.xref[n] = xent{off: a, inStm: true, index: int(b), exists: true}
			default:
				f.xref[n] = xent{}
			}
		}
	}
	return s.Dict, nil
}

var reObj = regexp.MustCompile(`(?m)(?:^|[\r\n\s])(\d+)\s+(\d+)\s+obj\b`)

// scan rebuilds the cross-reference table by finding "n g obj" in the file.
func (f *File) scan() error {
	for _, m := range reObj.FindAllSubmatchIndex(f.data, -1) {
		n, _ := strconv.Atoi(string(f.data[m[2]:m[3]]))
		if n > 0 && n < MaxObjects {
			f.xref[n] = xent{off: int64(m[2]), exists: true}
		}
	}
	// The trailer: the last one in the file, or a catalog found by type.
	if i := bytes.LastIndex(f.data, []byte("trailer")); i >= 0 {
		lx := &lexer{b: f.data, p: i + 7}
		if t, err := lx.object(); err == nil {
			if d, ok := t.(Dict); ok {
				f.Trailer = d
			}
		}
	}
	if f.Trailer == nil || f.Trailer["Root"] == nil {
		for n := range f.xref {
			if d, ok := f.Resolve(Ref{n, 0}).(Dict); ok && d["Type"] == Name("Catalog") {
				f.Trailer = Dict{"Root": Ref{n, 0}}
				break
			}
		}
	}
	// Objects in object streams.
	for n, e := range f.xref {
		if s, ok := f.Resolve(Ref{n, 0}).(Stream); ok && s.Dict["Type"] == Name("ObjStm") {
			count, _ := s.Dict["N"].(int64)
			data, err := f.Decode(s)
			if err != nil {
				continue
			}
			lx := &lexer{b: data}
			for i := 0; i < int(count) && i < MaxObjects; i++ {
				a, _ := lx.object()
				num, ok := a.(int64)
				lx.object()
				if !ok {
					break
				}
				if _, known := f.xref[int(num)]; !known {
					f.xref[int(num)] = xent{off: int64(n), inStm: true, index: i, exists: true}
				}
			}
			_ = e
		}
	}
	if f.Trailer == nil || f.Trailer["Root"] == nil {
		return errors.New("not a PDF file, or too damaged to read")
	}
	return nil
}

// objectAt parses "n g obj ... endobj" at an offset.
func (f *File) objectAt(off int64) (int, int, any, error) {
	if off < 0 || off >= int64(len(f.data)) {
		return 0, 0, nil, errors.New("offset out of range")
	}
	lx := &lexer{b: f.data, p: int(off), file: f}
	a, err := lx.object()
	if err != nil {
		return 0, 0, nil, err
	}
	g, _ := lx.object()
	kw, _ := lx.object()
	n, ok := a.(int64)
	gen, _ := g.(int64)
	if !ok || kw != keyword("obj") {
		return 0, 0, nil, fmt.Errorf("no object at offset %d", off)
	}
	obj, err := lx.object()
	if err != nil {
		return 0, 0, nil, err
	}
	if d, ok := obj.(Dict); ok {
		save := lx.p
		if k, _ := lx.object(); k == keyword("stream") {
			obj, err = lx.stream(d)
			if err != nil {
				return 0, 0, nil, err
			}
		} else {
			lx.p = save
		}
	}
	return int(n), int(gen), obj, nil
}

// Resolve follows references.
func (f *File) Resolve(v any) any {
	for i := 0; i < 8; i++ {
		r, ok := v.(Ref)
		if !ok {
			return v
		}
		v = f.load(r.Num)
	}
	return nil
}

func (f *File) load(n int) any {
	if v, ok := f.cache[n]; ok {
		return v
	}
	if f.depth > maxDepth {
		return nil
	}
	f.depth++
	defer func() { f.depth-- }()
	f.cache[n] = nil // breaks cycles
	e, ok := f.xref[n]
	if !ok || !e.exists {
		return nil
	}
	var v any
	if e.inStm {
		v = f.fromObjStm(int(e.off), e.index, n)
	} else if num, gen, obj, err := f.objectAt(e.off); err == nil && num == n {
		v = f.decryptObject(obj, num, gen)
	}
	f.cache[n] = v
	return v
}

func (f *File) fromObjStm(stm, index, want int) any {
	s, ok := f.Resolve(Ref{stm, 0}).(Stream)
	if !ok {
		return nil
	}
	data, err := f.Decode(s)
	if err != nil {
		return nil
	}
	count, _ := s.Dict["N"].(int64)
	first, _ := s.Dict["First"].(int64)
	if index >= int(count) || first < 0 || first > int64(len(data)) {
		return nil
	}
	lx := &lexer{b: data}
	var off int64 = -1
	for i := 0; i <= index; i++ {
		a, _ := lx.object()
		b, _ := lx.object()
		if i == index {
			num, _ := a.(int64)
			o, ok := b.(int64)
			if !ok || int(num) != want {
				return nil
			}
			off = o
		}
	}
	if off < 0 || first+off >= int64(len(data)) {
		return nil
	}
	lx = &lexer{b: data, p: int(first + off), file: f}
	v, err := lx.object()
	if err != nil {
		return nil
	}
	return v
}

// NumObjects is the number of objects the cross-reference table lists.
func (f *File) NumObjects() int {
	n := 0
	for _, e := range f.xref {
		if e.exists {
			n++
		}
	}
	return n
}

// Dict returns v resolved as a dictionary (a stream's dictionary too).
func (f *File) Dict(v any) Dict {
	switch t := f.Resolve(v).(type) {
	case Dict:
		return t
	case Stream:
		return t.Dict
	}
	return nil
}

// Num returns v resolved as a number.
func (f *File) Num(v any) (float64, bool) {
	switch t := f.Resolve(v).(type) {
	case int64:
		return float64(t), true
	case float64:
		return t, true
	}
	return 0, false
}

// Array returns v resolved as an array.
func (f *File) Array(v any) Array {
	a, _ := f.Resolve(v).(Array)
	return a
}

// lexer reads PDF tokens and objects.
type lexer struct {
	b    []byte
	p    int
	file *File
	deep int
}

func isSpace(c byte) bool {
	return c == ' ' || c == '\n' || c == '\r' || c == '\t' || c == '\f' || c == 0
}

func isDelim(c byte) bool {
	return bytes.IndexByte([]byte("()<>[]{}/%"), c) >= 0
}

func (l *lexer) skipSpace() {
	for l.p < len(l.b) {
		c := l.b[l.p]
		if isSpace(c) {
			l.p++
		} else if c == '%' {
			for l.p < len(l.b) && l.b[l.p] != '\n' && l.b[l.p] != '\r' {
				l.p++
			}
		} else {
			return
		}
	}
}

var errEOF = errors.New("unexpected end of data")

// token reads one token: a number, name, string, keyword, or a delimiter
// ("[", "]", "<<", ">>") returned as a keyword.
func (l *lexer) token() (any, error) {
	l.skipSpace()
	if l.p >= len(l.b) {
		return nil, errEOF
	}
	c := l.b[l.p]
	switch {
	case c == '/':
		l.p++
		var nb []byte
		for l.p < len(l.b) && !isSpace(l.b[l.p]) && !isDelim(l.b[l.p]) {
			if l.b[l.p] == '#' && l.p+2 < len(l.b) {
				if v, err := strconv.ParseUint(string(l.b[l.p+1:l.p+3]), 16, 8); err == nil {
					nb = append(nb, byte(v))
					l.p += 3
					continue
				}
			}
			nb = append(nb, l.b[l.p])
			l.p++
		}
		return Name(nb), nil
	case c == '(':
		return l.literal()
	case c == '<':
		if l.p+1 < len(l.b) && l.b[l.p+1] == '<' {
			l.p += 2
			return keyword("<<"), nil
		}
		l.p++
		var hexs []byte
		for l.p < len(l.b) && l.b[l.p] != '>' {
			if !isSpace(l.b[l.p]) {
				hexs = append(hexs, l.b[l.p])
			}
			l.p++
		}
		l.p++
		if len(hexs)%2 == 1 {
			hexs = append(hexs, '0')
		}
		out := make([]byte, len(hexs)/2)
		for i := range out {
			v, _ := strconv.ParseUint(string(hexs[2*i:2*i+2]), 16, 8)
			out[i] = byte(v)
		}
		return String(out), nil
	case c == '>':
		if l.p+1 < len(l.b) && l.b[l.p+1] == '>' {
			l.p += 2
			return keyword(">>"), nil
		}
		l.p++
		return keyword(">"), nil
	case c == '[' || c == ']' || c == '{' || c == '}':
		l.p++
		return keyword(string(c)), nil
	case c == ')':
		l.p++
		return keyword(")"), nil
	}
	start := l.p
	for l.p < len(l.b) && !isSpace(l.b[l.p]) && !isDelim(l.b[l.p]) {
		l.p++
	}
	w := string(l.b[start:l.p])
	if w == "" {
		l.p++
		return keyword(string(c)), nil
	}
	if c == '+' || c == '-' || c == '.' || (c >= '0' && c <= '9') {
		if i, err := strconv.ParseInt(w, 10, 64); err == nil {
			return i, nil
		}
		if v, err := strconv.ParseFloat(w, 64); err == nil {
			return v, nil
		}
		if w == "-" || w == "--" {
			return int64(0), nil
		}
	}
	switch w {
	case "true":
		return true, nil
	case "false":
		return false, nil
	case "null":
		return nil, nil
	}
	return keyword(w), nil
}

func (l *lexer) literal() (any, error) {
	l.p++
	var out []byte
	depth := 1
	for l.p < len(l.b) {
		c := l.b[l.p]
		l.p++
		switch c {
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				return String(out), nil
			}
		case '\\':
			if l.p >= len(l.b) {
				return String(out), nil
			}
			e := l.b[l.p]
			l.p++
			switch e {
			case 'n':
				c = '\n'
			case 'r':
				c = '\r'
			case 't':
				c = '\t'
			case 'b':
				c = '\b'
			case 'f':
				c = '\f'
			case '\r':
				if l.p < len(l.b) && l.b[l.p] == '\n' {
					l.p++
				}
				continue
			case '\n':
				continue
			default:
				if e >= '0' && e <= '7' {
					v := int(e - '0')
					for k := 0; k < 2 && l.p < len(l.b) && l.b[l.p] >= '0' && l.b[l.p] <= '7'; k++ {
						v = v*8 + int(l.b[l.p]-'0')
						l.p++
					}
					c = byte(v)
				} else {
					c = e
				}
			}
		}
		out = append(out, c)
	}
	return String(out), nil
}

// object reads a complete object, combining "n g R" into a reference.
func (l *lexer) object() (any, error) {
	if l.deep > maxDepth {
		return nil, errors.New("objects nested too deeply")
	}
	l.deep++
	defer func() { l.deep-- }()
	t, err := l.token()
	if err != nil {
		return nil, err
	}
	switch t {
	case keyword("["):
		var a Array
		for {
			save := l.p
			t, err := l.token()
			if err != nil {
				return a, err
			}
			if t == keyword("]") {
				return a, nil
			}
			l.p = save
			v, err := l.object()
			if err != nil {
				return a, err
			}
			a = append(a, v)
		}
	case keyword("<<"):
		d := Dict{}
		for {
			t, err := l.token()
			if err != nil {
				return d, err
			}
			if t == keyword(">>") {
				return d, nil
			}
			k, ok := t.(Name)
			if !ok {
				continue
			}
			save := l.p
			if nt, _ := l.token(); nt == keyword(">>") {
				return d, nil
			}
			l.p = save
			v, err := l.object()
			if err != nil {
				return d, err
			}
			d[k] = v
		}
	}
	if n, ok := t.(int64); ok {
		save := l.p
		if g, err := l.token(); err == nil {
			if gen, ok := g.(int64); ok {
				if r, err := l.token(); err == nil && r == keyword("R") {
					return Ref{int(n), int(gen)}, nil
				}
			}
		}
		l.p = save
	}
	return t, nil
}

// stream reads stream data after the "stream" keyword.
func (l *lexer) stream(d Dict) (Stream, error) {
	if l.p < len(l.b) && l.b[l.p] == '\r' {
		l.p++
	}
	if l.p < len(l.b) && l.b[l.p] == '\n' {
		l.p++
	}
	start := l.p
	length := int64(-1)
	if l.file != nil {
		if v, ok := l.file.Num(d["Length"]); ok {
			length = int64(v)
		}
	} else if v, ok := d["Length"].(int64); ok {
		length = v
	}
	end := -1
	if length >= 0 && start+int(length) <= len(l.b) {
		e := start + int(length)
		rest := l.b[e:min(len(l.b), e+20)]
		if bytes.Contains(rest, []byte("endstream")) {
			end = e
		}
	}
	if end < 0 {
		i := bytes.Index(l.b[start:], []byte("endstream"))
		if i < 0 {
			return Stream{}, errors.New("stream without endstream")
		}
		end = start + i
		for end > start && (l.b[end-1] == '\n' || l.b[end-1] == '\r') {
			end--
		}
	}
	l.p = end
	return Stream{Dict: d, Raw: l.b[start:end]}, nil
}
