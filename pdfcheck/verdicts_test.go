package pdfcheck_test

import (
	"archive/zip"
	"encoding/json"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/legacyparity/pdfcheck/pdfcheck"
	"github.com/legacyparity/pdfcheck/pdfcheck/ua1rules"
	"github.com/legacyparity/pdfcheck/pdfread"
)

// compare checks files against veraPDF's verdicts: name -> rules failed.
func compare(t *testing.T, verdicts string, files map[string]func() ([]byte, error)) {
	t.Helper()
	b, err := os.ReadFile(verdicts)
	if err != nil {
		t.Fatal(err)
	}
	var want map[string][]string
	if err := json.Unmarshal(b, &want); err != nil {
		t.Fatal(err)
	}
	p, err := ua1rules.Profile()
	if err != nil {
		t.Fatal(err)
	}
	same := 0
	for name, failed := range want {
		open := files[name]
		if open == nil {
			t.Errorf("%s: not found", name)
			continue
		}
		data, err := open()
		if err != nil {
			t.Fatal(err)
		}
		f, err := pdfread.Open(data)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		vera := map[string]bool{}
		for _, id := range failed {
			vera[id] = true
		}
		ok := true
		for _, r := range pdfcheck.Check(p, f).Rules {
			if r.Status == pdfcheck.NotChecked {
				t.Errorf("%s: rule %s not checked", name, r.ID)
				ok = false
			} else if (r.Status == pdfcheck.Failed) != vera[r.ID] {
				t.Errorf("%s: rule %s: %v, veraPDF failed it: %v", name, r.ID, r.Status, vera[r.ID])
				ok = false
			}
		}
		if ok {
			same++
		}
	}
	t.Logf("%d of %d files: same verdict on every rule", same, len(want))
}

func folder(t *testing.T, dir string) map[string]func() ([]byte, error) {
	files := map[string]func() ([]byte, error){}
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			files[d.Name()] = func() ([]byte, error) { return os.ReadFile(p) }
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func TestInventedFiles(t *testing.T) {
	z, err := zip.OpenReader("testdata/invented.zip")
	if err != nil {
		t.Fatal(err)
	}
	defer z.Close()
	files := map[string]func() ([]byte, error){}
	for _, e := range z.File {
		files[e.Name] = func() ([]byte, error) {
			r, err := e.Open()
			if err != nil {
				return nil, err
			}
			defer r.Close()
			return io.ReadAll(r)
		}
	}
	compare(t, "testdata/invented-verapdf-1.30.4.json", files)
}

func TestVeraPDFCorpus(t *testing.T) {
	dir := os.Getenv("PDFCHECK_CORPUS")
	if dir == "" {
		t.Skip("set PDFCHECK_CORPUS to a copy of github.com/veraPDF/veraPDF-corpus")
	}
	compare(t, "testdata/corpus-ua1-verapdf-1.30.4.json", folder(t, filepath.Join(dir, "PDF_UA-1")))
}

func TestFreshSet(t *testing.T) {
	if os.Getenv("PDFCHECK_SET") == "" {
		t.Skip("see tools/veracheck/README.md")
	}
	compare(t, os.Getenv("PDFCHECK_VERDICTS"), folder(t, os.Getenv("PDFCHECK_SET")))
}
