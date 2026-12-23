// Package pdfcheck checks a PDF against the rules of a veraPDF validation
// profile (PDF/UA-1, PDF/A-2a and the others veraPDF ships). The rules are
// read from the profile files themselves, for instance out of the veraPDF
// program's jar, so they are veraPDF's own wording and tests; this package
// supplies the model the tests run on, computed with pdfread.
//
// Only rules whose properties the model computes are checked: every result
// says how many rules were checked and which were not. veraPDF itself
// remains the reference: a file this package passes is not thereby
// declared valid.
package pdfcheck

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"
)

// Profile is a parsed validation profile.
type Profile struct {
	Name      string
	Flavour   string
	Rules     []*Rule
	Variables []*Variable
}

// Rule is one test on every object of one type.
type Rule struct {
	ID          string // clause-testNumber, as veraPDF prints it: "7.1-3"
	Object      string // the object type it applies to
	Description string
	Test        string
	Deferred    bool
	expr        node
	parseErr    error
}

// Variable is a value worked out from objects as they are met, such as
// whether the document's catalog has a language.
type Variable struct {
	Name    string
	Object  string
	Default string
	Value   string
	def     node
	val     node
}

type xmlProfile struct {
	Details struct {
		Name string `xml:"name"`
	} `xml:"details"`
	Flavour string `xml:"flavour,attr"`
	Rules   []struct {
		Object   string `xml:"object,attr"`
		Deferred string `xml:"deferred,attr"`
		ID       struct {
			Clause     string `xml:"clause,attr"`
			TestNumber string `xml:"testNumber,attr"`
		} `xml:"id"`
		Description string `xml:"description"`
		Test        string `xml:"test"`
	} `xml:"rules>rule"`
	Variables []struct {
		Name    string `xml:"name,attr"`
		Object  string `xml:"object,attr"`
		Default string `xml:"defaultValue"`
		Value   string `xml:"value"`
	} `xml:"variables>variable"`
}

// ParseProfile reads a profile's XML.
func ParseProfile(data []byte) (*Profile, error) {
	var x xmlProfile
	if err := xml.Unmarshal(data, &x); err != nil {
		return nil, err
	}
	p := &Profile{Name: strings.TrimSpace(x.Details.Name), Flavour: x.Flavour}
	for _, r := range x.Rules {
		rule := &Rule{ID: r.ID.Clause + "-" + r.ID.TestNumber, Object: r.Object, Description: strings.TrimSpace(r.Description),
			Test: strings.TrimSpace(r.Test), Deferred: r.Deferred == "true"}
		rule.expr, rule.parseErr = parse(rule.Test)
		p.Rules = append(p.Rules, rule)
	}
	for _, v := range x.Variables {
		vr := &Variable{Name: v.Name, Object: v.Object, Default: strings.TrimSpace(v.Default), Value: strings.TrimSpace(v.Value)}
		var err error
		if vr.def, err = parse(vr.Default); err != nil {
			return nil, fmt.Errorf("variable %s: %v", v.Name, err)
		}
		if vr.val, err = parse(vr.Value); err != nil {
			return nil, fmt.Errorf("variable %s: %v", v.Name, err)
		}
		p.Variables = append(p.Variables, vr)
	}
	if len(p.Rules) == 0 {
		return nil, fmt.Errorf("no rules: not a veraPDF validation profile")
	}
	return p, nil
}

// Profiles in veraPDF's jar, by the flavour names its command line takes.
var flavourFiles = map[string]string{
	"ua1": "PDFUA-1.xml", "ua2": "PDFUA-2-ISO32005.xml",
	"1a": "PDFA-1A.xml", "1b": "PDFA-1B.xml",
	"2a": "PDFA-2A.xml", "2b": "PDFA-2B.xml", "2u": "PDFA-2U.xml",
	"3a": "PDFA-3A.xml", "3b": "PDFA-3B.xml", "3u": "PDFA-3U.xml",
	"4": "PDFA-4.xml", "4e": "PDFA-4E.xml", "4f": "PDFA-4F.xml",
}

// Flavours lists the flavour names LoadProfile accepts.
func Flavours() []string {
	var out []string
	for k := range flavourFiles {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// LoadProfile reads a flavour's profile from a veraPDF jar (cli-*.jar or
// gui-*.jar, in the bin folder of the veraPDF install), or a profile XML
// file when path ends in .xml.
func LoadProfile(path, flavour string) (*Profile, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if strings.HasSuffix(strings.ToLower(path), ".xml") {
		return ParseProfile(data)
	}
	file, ok := flavourFiles[strings.ToLower(flavour)]
	if !ok {
		return nil, fmt.Errorf("unknown flavour %q (one of %s)", flavour, strings.Join(Flavours(), ", "))
	}
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, fmt.Errorf("%s: not a jar: %v", path, err)
	}
	for _, f := range zr.File {
		if f.Name == "org/verapdf/pdfa/validation/"+file {
			rc, err := f.Open()
			if err != nil {
				return nil, err
			}
			b, err := io.ReadAll(rc)
			rc.Close()
			if err != nil {
				return nil, err
			}
			return ParseProfile(b)
		}
	}
	return nil, fmt.Errorf("%s has no profile %s", path, file)
}
