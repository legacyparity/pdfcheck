package pdfcheck

import (
	"bufio"
	"bytes"
	"cmp"
	"compress/gzip"
	_ "embed"
	"encoding/binary"
	"io"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
)

// predefinedCMaps are the CMaps PDF viewers know by name, with the character
// collection each one maps to (ordering and supplement; the registry is
// always Adobe). From the headers of Adobe's published CMap resources.
const predefinedCMaps = `
CNS1 0: Adobe-CNS1-0 B5pc-H B5pc-V CNS-EUC-H CNS-EUC-V ETen-B5-H ETen-B5-V ETenms-B5-H ETenms-B5-V
CNS1 1: Adobe-CNS1-1
CNS1 2: Adobe-CNS1-2
CNS1 3: Adobe-CNS1-3 UniCNS-UCS2-H UniCNS-UCS2-V
CNS1 4: Adobe-CNS1-4
CNS1 5: Adobe-CNS1-5
CNS1 6: Adobe-CNS1-6 HKscs-B5-H HKscs-B5-V
CNS1 7: Adobe-CNS1-7 UniCNS-UTF16-H UniCNS-UTF16-V
GB1 0: Adobe-GB1-0 GB-EUC-H GB-EUC-V GB-H GB-V GBpc-EUC-H GBpc-EUC-V
GB1 1: Adobe-GB1-1 GBT-EUC-H GBT-EUC-V GBT-H GBT-V GBTpc-EUC-H GBTpc-EUC-V
GB1 2: Adobe-GB1-2 GBK-EUC-H GBK-EUC-V GBKp-EUC-H GBKp-EUC-V
GB1 3: Adobe-GB1-3
GB1 4: Adobe-GB1-4 UniGB-UCS2-H UniGB-UCS2-V
GB1 5: Adobe-GB1-5
GB1 6: Adobe-GB1-6 GBK2K-H GBK2K-V UniGB-UTF16-H UniGB-UTF16-V UniGB-UTF32-H UniGB-UTF32-V UniGB-UTF8-H UniGB-UTF8-V
Japan1 0: Adobe-Japan1-0
Japan1 1: 83pv-RKSJ-H 90pv-RKSJ-H 90pv-RKSJ-V Add-RKSJ-H Add-RKSJ-V Adobe-Japan1-1 EUC-H EUC-V H V
Japan1 2: 90ms-RKSJ-H 90ms-RKSJ-V 90msp-RKSJ-H 90msp-RKSJ-V Adobe-Japan1-2 Ext-RKSJ-H Ext-RKSJ-V
Japan1 3: Adobe-Japan1-3
Japan1 4: Adobe-Japan1-4 UniJIS-UCS2-H UniJIS-UCS2-HW-H UniJIS-UCS2-HW-V UniJIS-UCS2-V
Japan1 5: Adobe-Japan1-5
Japan1 6: Adobe-Japan1-6
Japan1 7: Adobe-Japan1-7 UniJIS-UTF16-H UniJIS-UTF16-V
Japan2 0: Adobe-Japan2-0
KR 0: Adobe-KR-0
KR 1: Adobe-KR-1
KR 2: Adobe-KR-2
KR 3: Adobe-KR-3
KR 4: Adobe-KR-4
KR 5: Adobe-KR-5
KR 6: Adobe-KR-6
KR 7: Adobe-KR-7
KR 8: Adobe-KR-8
KR 9: Adobe-KR-9 UniAKR-UTF16-H
Korea1 0: Adobe-Korea1-0 KSC-EUC-H KSC-EUC-V KSCpc-EUC-H KSCpc-EUC-V
Korea1 1: Adobe-Korea1-1 KSCms-UHC-H KSCms-UHC-HW-H KSCms-UHC-HW-V KSCms-UHC-V UniKS-UCS2-H UniKS-UCS2-V
  UniKS-UTF16-H UniKS-UTF16-V
Korea1 2: Adobe-Korea1-2
`

type collection struct {
	ordering   string
	supplement float64
}

// cmapCollection finds the character collection of a predefined CMap.
var cmapCollection = func() map[string]collection {
	m := map[string]collection{}
	var c collection
	for _, w := range strings.Fields(predefinedCMaps) {
		if n, ok := strings.CutSuffix(w, ":"); ok {
			c.supplement, _ = strconv.ParseFloat(n, 64)
			continue
		}
		if !strings.Contains(w, "-") && w != "H" && w != "V" {
			c.ordering = w
			continue
		}
		if reIdentityCMap.MatchString(w) { // not among the CMaps PDF lists
			continue
		}
		m[w] = c
	}
	return m
}()

var reIdentityCMap = regexp.MustCompile(`^(Identity-[HV]|Adobe-(CNS1|GB1|Japan1|Japan2|KR|Korea1)-\d)$`)

// PredefinedCMaps lists the names of the published CMaps, in order.
func PredefinedCMaps() []string {
	var names []string
	for _, w := range strings.Fields(predefinedCMaps) {
		if strings.Contains(w, "-") || w == "H" || w == "V" {
			names = append(names, w)
		}
	}
	slices.Sort(names)
	return names
}

// cidMap maps character codes to CIDs, from an embedded CMap or one of
// Adobe's published ones.
type cidMap struct {
	spaces   []codeSpace
	ranges   []cidRange // sorted by code length and first code
	notdef   []cidRange // what to show for codes with no character
	identity bool       // codes outside the ranges are their own CIDs
	use      string     // the CMap this one builds on
	base     *cidMap
}

type codeSpace struct{ n, lo, hi int }

type cidRange struct{ n, lo, hi, cid int }

//go:embed cmapdata/cmaps.gz
var cmapData []byte

// published reads Adobe's CMaps, packed by tools/gencmaps, on first use.
var published = sync.OnceValue(func() (p struct {
	cmaps   map[string]*cidMap
	unicode map[string][]cidRange // the CIDs of a collection that have a Unicode value
}) {
	z, err := gzip.NewReader(bytes.NewReader(cmapData))
	if err != nil {
		return
	}
	r := bufio.NewReader(z)
	num := func() int { v, _ := binary.ReadUvarint(r); return int(v) }
	text := func() string { b := make([]byte, num()); io.ReadFull(r, b); return string(b) }
	list := func(cid bool) []cidRange {
		es := make([]cidRange, num())
		last := map[int]int{}
		for i := range es {
			n := num()
			lo := last[n] + num()
			es[i] = cidRange{n: n, lo: lo, hi: lo + num()}
			if cid {
				es[i].cid = num()
			}
			last[n] = lo
		}
		return es
	}
	p.cmaps, p.unicode = map[string]*cidMap{}, map[string][]cidRange{}
	for range num() {
		name := text()
		m := &cidMap{use: text()}
		for range num() {
			m.spaces = append(m.spaces, codeSpace{num(), num(), num()})
		}
		m.ranges, m.notdef = list(true), list(true)
		p.cmaps[name] = m
	}
	for range num() {
		order := text()
		p.unicode[order] = list(false)
	}
	for _, m := range p.cmaps {
		m.base = p.cmaps[m.use]
	}
	return p
})

// publishedCMap finds one of Adobe's CMaps by name, nil when unknown.
func publishedCMap(name string) *cidMap {
	if strings.HasPrefix(name, "Identity-") {
		return &cidMap{identity: true, spaces: []codeSpace{{2, 0, 0xFFFF}}}
	}
	if !slices.Contains(PredefinedCMaps(), name) {
		return nil // without unpacking the tables
	}
	return published().cmaps[name]
}

var (
	reUseCMap   = regexp.MustCompile(`/(\S+)\s+usecmap`)
	reCIDRange  = regexp.MustCompile(`(?s)begincidrange(.*?)endcidrange`)
	reNotdef    = regexp.MustCompile(`(?s)beginnotdefrange(.*?)endnotdefrange`)
	reCIDChar   = regexp.MustCompile(`(?s)begincidchar(.*?)endcidchar`)
	reSpaces    = regexp.MustCompile(`(?s)begincodespacerange(.*?)endcodespacerange`)
	reSpaceLine = regexp.MustCompile(`<([0-9A-Fa-f\s]+)>\s*<([0-9A-Fa-f\s]+)>`)
	reRangeLine = regexp.MustCompile(`<([0-9A-Fa-f\s]+)>\s*<([0-9A-Fa-f\s]+)>\s*(\d+)`)
	reCharLine  = regexp.MustCompile(`<([0-9A-Fa-f\s]+)>\s*(\d+)`)
)

// parseCIDMap reads a CMap stream.
func parseCIDMap(b []byte) *cidMap {
	m := &cidMap{}
	if u := reUseCMap.FindSubmatch(b); u != nil {
		m.use = string(u[1])
		m.base = publishedCMap(m.use)
	}
	hex := func(s []byte) (v, n int) {
		h := strings.Join(strings.Fields(string(s)), "")
		x, _ := strconv.ParseInt(h, 16, 64)
		return int(x), (len(h) + 1) / 2
	}
	for _, sec := range reSpaces.FindAllSubmatch(b, -1) {
		for _, l := range reSpaceLine.FindAllSubmatch(sec[1], -1) {
			lo, n := hex(l[1])
			hi, _ := hex(l[2])
			if n <= 4 {
				m.spaces = append(m.spaces, codeSpace{n, lo, hi})
			}
		}
	}
	read := func(sec []byte) (out []cidRange) {
		for _, l := range reRangeLine.FindAllSubmatch(sec, -1) {
			cid, _ := strconv.Atoi(string(l[3]))
			lo, n := hex(l[1])
			hi, _ := hex(l[2])
			out = append(out, cidRange{n, lo, hi, cid})
		}
		return out
	}
	for _, sec := range reCIDRange.FindAllSubmatch(b, -1) {
		m.ranges = append(m.ranges, read(sec[1])...)
	}
	for _, sec := range reNotdef.FindAllSubmatch(b, -1) {
		m.notdef = append(m.notdef, read(sec[1])...)
	}
	for _, sec := range reCIDChar.FindAllSubmatch(b, -1) {
		for _, l := range reCharLine.FindAllSubmatch(sec[1], -1) {
			cid, _ := strconv.Atoi(string(l[2]))
			lo, n := hex(l[1])
			m.ranges = append(m.ranges, cidRange{n, lo, lo, cid})
		}
	}
	sortRanges(m.ranges)
	sortRanges(m.notdef)
	return m
}

func sortRanges(r []cidRange) {
	slices.SortStableFunc(r, func(a, b cidRange) int {
		return cmp.Or(cmp.Compare(a.n, b.n), cmp.Compare(a.lo, b.lo))
	})
}

// findRange looks a code of n bytes up in sorted ranges.
func findRange(rs []cidRange, code, n int) (cidRange, bool) {
	i := sort.Search(len(rs), func(i int) bool {
		return rs[i].n > n || rs[i].n == n && rs[i].lo > code
	})
	// Ranges seldom overlap: a few steps back are enough.
	for k := i - 1; k >= 0 && k >= i-4; k-- {
		if rs[k].n == n && code >= rs[k].lo && code <= rs[k].hi {
			return rs[k], true
		}
	}
	return cidRange{}, false
}

// cid is the character a code of n bytes stands for, 0 when there is none.
func (m *cidMap) cid(code, n int) int {
	for c, k := m, 0; c != nil && k < 8; c, k = c.base, k+1 {
		if r, ok := findRange(c.ranges, code, n); ok {
			return r.cid + code - r.lo
		}
		if c.identity {
			return code
		}
	}
	for c, k := m, 0; c != nil && k < 8; c, k = c.base, k+1 {
		if r, ok := findRange(c.notdef, code, n); ok {
			return r.cid
		}
	}
	return 0
}

// next reads one code from the start of a shown string, with its length and
// whether the string ends before the code does.
func (m *cidMap) next(s []byte) (code, n int, cut bool) {
	var spaces []codeSpace
	for c, k := m, 0; c != nil && k < 8; c, k = c.base, k+1 {
		spaces = append(spaces, c.spaces...)
	}
	for n = 1; n <= 4 && n <= len(s); n++ {
		code = code<<8 | int(s[n-1])
		for _, sp := range spaces {
			if sp.n == n && inSpace(code, sp) {
				return code, n, false
			}
		}
	}
	// Outside every range: as many bytes as the shortest code has, read as
	// code 0 whatever they are (as veraPDF does).
	short := 4
	for _, sp := range spaces {
		short = min(short, sp.n)
	}
	if len(spaces) == 0 {
		short = 2
	}
	if len(s) < short { // the string ends in the middle of a code
		code = 0
		for _, c := range s {
			code = code<<8 | int(c)
		}
		return code, len(s), true
	}
	return 0, short, false
}

// inSpace: each byte of the code is within the range's bytes.
func inSpace(code int, sp codeSpace) bool {
	for k := 0; k < sp.n; k++ {
		c := code >> (8 * k) & 255
		if c < sp.lo>>(8*k)&255 || c > sp.hi>>(8*k)&255 {
			return false
		}
	}
	return true
}
