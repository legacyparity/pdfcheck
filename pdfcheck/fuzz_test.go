package pdfcheck

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/legacyparity/pdfcheck/pdfread"
)

// Damaged programs and files must end in an error or a verdict, never in a
// crash or a loop: the checker also runs on strangers' files.

func FuzzCFF(f *testing.F) {
	f.Add([]byte{1, 0, 4, 1, 0, 1, 1, 1, 2, 'A'})
	for _, n := range []string{"testdata/font.cff"} {
		if b, err := os.ReadFile(n); err == nil {
			f.Add(b)
		}
	}
	f.Fuzz(func(t *testing.T, b []byte) { parseCFF(b) })
}

func FuzzTrueType(f *testing.F) {
	if m, _ := filepath.Glob("../font/fonts/*.ttf"); len(m) > 0 {
		if b, err := os.ReadFile(m[0]); err == nil {
			f.Add(b)
		}
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		if p := parseTrueType(b); p != nil {
			for c := range 256 {
				p.lookup([2]int{3, 1}, c)
				p.lookup([2]int{1, 0}, c)
			}
		}
	})
}

func FuzzCIDMap(f *testing.F) {
	f.Add([]byte("1 begincidrange <0000> <00FF> 0 endcidrange 1 begincidchar <0101> 7 endcidchar"))
	f.Fuzz(func(t *testing.T, b []byte) {
		if m := parseCIDMap(b); m != nil {
			code, n, _ := m.next([]byte{1, 1})
			m.cid(code, n)
		}
	})
}

func FuzzType1(f *testing.F) {
	f.Add([]byte("%!PS-AdobeFont\n/Encoding 256 array\ndup 65 /A put\nreadonly def\ncurrentfile eexec\n"))
	f.Fuzz(func(t *testing.T, b []byte) { parseType1(b, len(b)/2, len(b)/2) })
}

func FuzzBuild(f *testing.F) {
	m, _ := filepath.Glob("testdata/rules/*.pdf")
	for _, n := range m {
		if b, err := os.ReadFile(n); err == nil && len(b) < 60000 {
			f.Add(b)
		}
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		if file, err := pdfread.Open(b); err == nil {
			Build(file)
		}
	})
}
