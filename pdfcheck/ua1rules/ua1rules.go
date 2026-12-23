// Package ua1rules holds the PDF/UA-1 rules as veraPDF publishes them, for
// programs that have no veraPDF install to read them from, such as the web
// page. See LICENSE.md for the credit the licence asks for.
package ua1rules

import (
	_ "embed"
	"sync"

	"github.com/legacyparity/pdfcheck/pdfcheck"
)

//go:embed PDFUA-1.xml
var profile []byte

// Profile gives the rules, parsed on first use.
var Profile = sync.OnceValues(func() (*pdfcheck.Profile, error) {
	return pdfcheck.ParseProfile(profile)
})
