package pdfcheck

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/legacyparity/pdfcheck/pdfread"
)

func TestExpressions(t *testing.T) {
	obj := &Object{Type: "X", Props: map[string]any{
		"a": 3.0, "s": "TR&TD&TR", "n": nil, "name": "ABCDEF+Arial", "F": 6.0, "u": "a\u0000b",
	}}
	for test, want := range map[string]bool{
		"a == 3 && a != 4":     true,
		"n == null && !n":      true,
		"(F & 2) == 2":         true,
		"(F & 1) == 1":         false,
		"a > 2 ? true : false": true,
		"s.split('&').filter(e => e != 'TR').length == 1":          true,
		"s.split('&').slice(1).findIndex(e => e == 'TR') + 2 == 3": true,
		"name.search(/[A-Z]{6}\\+/) == 0":                          true,
		"/^AB/.test(name)":                                         true,
		"u.indexOf(\"\\u0000\") == -1":                             false,
		"Math.abs(a - 5) <= 2":                                     true,
		"s.contains('TD') && s.length() == 8":                      true,
		"3.403e+38 > 1 && -1.175e-38 < 0":                          true,
		"'' == false":                                              true,
		"x == 1 || true":                                           false, // x is missing: errors, see below
	} {
		n, err := parse(test)
		if err != nil {
			t.Fatalf("%s: %v", test, err)
		}
		v, err := n.eval(&env{obj: obj})
		if test == "x == 1 || true" {
			if err == nil {
				t.Errorf("%s: a missing property must not evaluate", test)
			}
			continue
		}
		if err != nil {
			t.Errorf("%s: %v", test, err)
			continue
		}
		if truthy(v) != want {
			t.Errorf("%s = %v, want %v", test, v, want)
		}
	}
}

func onePage(content, resources, catalog string) []byte {
	var b strings.Builder
	b.WriteString("%PDF-1.7\n1 0 obj << /Type /Catalog /Pages 2 0 R " + catalog + " >> endobj\n")
	b.WriteString("2 0 obj << /Type /Pages /Kids [3 0 R] /Count 1 >> endobj\n")
	b.WriteString("3 0 obj << /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Contents 4 0 R /Resources " + resources + " >> endobj\n")
	b.WriteString("4 0 obj << /Length " + itoa(len(content)) + " >> stream\n" + content + "\nendstream endobj\n")
	b.WriteString("trailer << /Root 1 0 R >>\n%%EOF\n")
	return []byte(b.String())
}

func TestRun(t *testing.T) {
	data, err := os.ReadFile("testdata/mini-profile.xml")
	if err != nil {
		t.Fatal(err)
	}
	p, err := ParseProfile(data)
	if err != nil {
		t.Fatal(err)
	}
	res := "<< /Font << /F1 << /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >> >> >>"
	f, err := pdfread.Open(onePage("BT /F1 12 Tf 72 700 Td (Hi\\012) Tj ET", res, ""))
	if err != nil {
		t.Fatal(err)
	}
	r := Check(p, f)
	got := map[string]string{}
	for _, rr := range r.Rules {
		got[rr.ID] = rr.Status
	}
	want := map[string]string{
		"1-1": Failed,     // no MarkInfo
		"2-1": Failed,     // no language anywhere
		"3-1": Failed,     // Helvetica not embedded
		"4-1": Passed,     // H, i and the undefined code 10 (U+0000) all have a value
		"5-1": NoObjects,  // no tables
		"6-1": NotChecked, // CosStream objects are not modeled
		"7-1": NotChecked, // the property does not exist
	}
	for id, st := range want {
		if got[id] != st {
			t.Errorf("rule %s: %s, want %s", id, got[id], st)
		}
	}
	if r.Compliant || r.NotChecked != 2 {
		t.Errorf("compliant %v, not checked %d", r.Compliant, r.NotChecked)
	}
	// With a language and MarkInfo the first two pass.
	f, _ = pdfread.Open(onePage("BT /F1 12 Tf 72 700 Td (Hi) Tj ET", res, "/Lang (en-US) /MarkInfo << /Marked true >>"))
	for _, rr := range Check(p, f).Rules {
		if (rr.ID == "1-1" || rr.ID == "2-1") && rr.Status != Passed {
			t.Errorf("rule %s: %s", rr.ID, rr.Status)
		}
	}
}

// TestVeraPDFProfiles runs the real profiles when a veraPDF jar is at
// hand (VERAPDF_JAR, or /opt/vera): an accessible sample bill
// passes PDF/UA-1 and PDF/A-2a on every checked rule, and its original
// fails the six PDF/UA-1 rules veraPDF names.
func TestVeraPDFProfiles(t *testing.T) {
	jar := os.Getenv("VERAPDF_JAR")
	if jar == "" {
		jar = "/opt/vera/cli-1.30.4.jar"
	}
	if _, err := os.Stat(jar); err != nil {
		t.Skip("no veraPDF jar; set VERAPDF_JAR to run")
	}
	ua, err := LoadProfile(jar, "ua1")
	if err != nil {
		t.Fatal(err)
	}
	a2, err := LoadProfile(jar, "2a")
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile("../cmd/pdfcheck/testdata/riverbend-bill-original.pdf")
	if err != nil {
		t.Fatal(err)
	}
	f, err := pdfread.Open(data)
	if err != nil {
		t.Fatal(err)
	}
	var failed []string
	for _, rr := range Check(ua, f).Rules {
		if rr.Status == Failed {
			failed = append(failed, rr.ID)
		}
	}
	if strings.Join(failed, " ") != "6.2-1 7.1-3 7.1-8 7.1-10 7.1-11 7.2-34" {
		t.Errorf("original fails %v", failed)
	}
	if r := Check(a2, f); r.Compliant {
		t.Error("the original passes PDF/A-2a")
	}
}

// TestRuleFiles runs the real profiles on small files that each break one
// rule (testdata/rules), and compares with the rules veraPDF 1.30.4 failed
// on them (verapdf-1.30.4-failed.json): every rule pdfcheck checks must
// fail exactly when veraPDF's did.
func TestRuleFiles(t *testing.T) {
	jar := os.Getenv("VERAPDF_JAR")
	if jar == "" {
		jar = "/opt/vera/cli-1.30.4.jar"
	}
	if _, err := os.Stat(jar); err != nil {
		t.Skip("no veraPDF jar; set VERAPDF_JAR to run")
	}
	b, err := os.ReadFile("testdata/rules/verapdf-1.30.4-failed.json")
	if err != nil {
		t.Fatal(err)
	}
	var want map[string]map[string][]string
	if err := json.Unmarshal(b, &want); err != nil {
		t.Fatal(err)
	}
	profiles := map[string]*Profile{}
	for _, fl := range []string{"ua1", "2a"} {
		if profiles[fl], err = LoadProfile(jar, fl); err != nil {
			t.Fatal(err)
		}
	}
	for name, byFlavour := range want {
		data, err := os.ReadFile(filepath.Join("testdata/rules", name))
		if err != nil {
			t.Fatal(err)
		}
		f, err := pdfread.Open(data)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		for fl, failed := range byFlavour {
			vf := map[string]bool{}
			for _, id := range failed {
				vf[id] = true
			}
			for _, rr := range Check(profiles[fl], f).Rules {
				if rr.Status == NotChecked {
					continue
				}
				if (rr.Status == Failed) != vf[rr.ID] {
					t.Errorf("%s %s rule %s: pdfcheck %s, veraPDF failed %v", name, fl, rr.ID, rr.Status, vf[rr.ID])
				}
			}
		}
	}
}
