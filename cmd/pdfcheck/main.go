// Command pdfcheck checks PDFs against veraPDF's validation rules (PDF/UA-1,
// PDF/A-2a and the other flavours), read from a veraPDF install's jar.
// It checks only the rules whose properties pdfcheck computes and says how
// many it did not check; veraPDF itself stays the reference.
//
//	pdfcheck -flavour ua1 bill.pdf
//	pdfcheck -flavour ua1,2a -anon -json out.json folder
//
// It prints rule numbers, their descriptions and counts, never document text.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/legacyparity/pdfcheck/pdfcheck"
	"github.com/legacyparity/pdfcheck/pdfcheck/ua1rules"
	"github.com/legacyparity/pdfcheck/pdfread"
)

// loadProfile reads the rules from a veraPDF install, or for PDF/UA-1 from
// the copy built in when there is none.
func loadProfile(jar, flavour string) (*pdfcheck.Profile, error) {
	if jar == "" && flavour == "ua1" {
		return ua1rules.Profile()
	}
	return pdfcheck.LoadProfile(jar, flavour)
}

func main() {
	jar := flag.String("verapdf", findJar(), "veraPDF jar (cli-*.jar in the install's bin folder) or a profile XML file")
	flavours := flag.String("flavour", "ua1", "flavours to check, comma-separated: "+strings.Join(pdfcheck.Flavours(), ", "))
	anon := flag.Bool("anon", false, "print file1.pdf, file2.pdf... instead of file names")
	jsonOut := flag.String("json", "", "also write the results as JSON to this file")
	verbose := flag.Bool("v", false, "list the rules that were not checked, and why")
	flag.Parse()
	if flag.NArg() == 0 || *jar == "" && *flavours != "ua1" {
		fmt.Fprintln(os.Stderr, "usage: pdfcheck [-verapdf PATH] [-flavour ua1,2a] [-anon] [-v] [-json OUT] FILE.pdf|FOLDER...")
		if *jar == "" {
			fmt.Fprintln(os.Stderr, "pdfcheck: no veraPDF jar found; give one with -verapdf")
		}
		os.Exit(2)
	}
	var profiles []*pdfcheck.Profile
	var names []string
	for _, fl := range strings.Split(*flavours, ",") {
		p, err := loadProfile(*jar, strings.TrimSpace(fl))
		if err != nil {
			fmt.Fprintln(os.Stderr, "pdfcheck:", err)
			os.Exit(2)
		}
		profiles = append(profiles, p)
		names = append(names, strings.TrimSpace(fl))
	}
	files := collect(flag.Args())
	type fileResult struct {
		File    string                      `json:"file"`
		Error   string                      `json:"error,omitempty"`
		Results map[string]*pdfcheck.Result `json:"results,omitempty"`
	}
	var all []fileResult
	bad := 0
	for i, path := range files {
		label := filepath.Base(path)
		if *anon {
			label = fmt.Sprintf("file%d.pdf", i+1)
		}
		fr := fileResult{File: label, Results: map[string]*pdfcheck.Result{}}
		data, err := os.ReadFile(path)
		var f *pdfread.File
		if err == nil {
			f, err = pdfread.Open(data)
		}
		if err != nil {
			fr.Error = err.Error()
			fmt.Printf("%s: cannot be read: %v\n", label, err)
			all = append(all, fr)
			bad++
			continue
		}
		objs := pdfcheck.Build(f)
		if os.Getenv("PDFCHECK_DUMP") == "1" {
			count := map[string]int{}
			for _, o := range objs {
				count[o.Type+" @ "+o.Where]++
			}
			for k, n := range count {
				fmt.Fprintf(os.Stderr, "  %5d %s\n", n, k)
			}
		}
		for k, p := range profiles {
			r := pdfcheck.Run(p, objs)
			fr.Results[names[k]] = r
			verdict := "PASS on checked rules"
			if !r.Compliant {
				verdict = "FAIL"
				bad++
			}
			fmt.Printf("%s %s: %s (%d of %d rules checked, %d failed)\n", label, names[k], verdict, r.Checked, len(p.Rules), r.Failed)
			for _, rr := range r.Rules {
				switch {
				case rr.Status == pdfcheck.Failed:
					fmt.Printf("  FAIL %-12s %s (%d of %d)\n", rr.ID, rr.Description, rr.Failures, rr.Checked)
				case rr.Status == pdfcheck.NotChecked && *verbose:
					fmt.Printf("  not checked %-12s %s: %s\n", rr.ID, rr.Object, rr.Missing)
				}
			}
		}
		all = append(all, fr)
	}
	if *jsonOut != "" {
		b, _ := json.MarshalIndent(all, "", "  ")
		if err := os.WriteFile(*jsonOut, append(b, '\n'), 0o644); err != nil {
			fmt.Fprintln(os.Stderr, "pdfcheck:", err)
			os.Exit(2)
		}
	}
	if bad > 0 {
		os.Exit(1)
	}
}

// findJar looks for veraPDF where it is usually installed.
func findJar() string {
	var dirs []string
	for _, d := range []string{`C:\Program Files\veraPDF\bin`, "/opt/verapdf/bin", "/opt/vera"} {
		dirs = append(dirs, d)
	}
	if h, err := os.UserHomeDir(); err == nil {
		dirs = append(dirs, filepath.Join(h, "verapdf", "bin"))
	}
	for _, d := range dirs {
		m, _ := filepath.Glob(filepath.Join(d, "cli-*.jar"))
		sort.Strings(m)
		if len(m) > 0 {
			return m[len(m)-1]
		}
	}
	return ""
}

func collect(args []string) []string {
	var out []string
	for _, a := range args {
		st, err := os.Stat(a)
		if err != nil || !st.IsDir() {
			out = append(out, a)
			continue
		}
		var found []string
		_ = filepath.WalkDir(a, func(p string, d fs.DirEntry, err error) error {
			if err == nil && !d.IsDir() && strings.EqualFold(filepath.Ext(p), ".pdf") {
				found = append(found, p)
			}
			return nil
		})
		sort.Strings(found)
		out = append(out, found...)
	}
	return out
}
