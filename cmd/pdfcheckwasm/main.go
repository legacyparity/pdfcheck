//go:build js && wasm

// Command pdfcheckwasm is the PDF/UA-1 checker for a web page: it sets
// pdfCheckRun and waits. The files stay in the browser.
//
//	GOOS=js GOARCH=wasm go build -trimpath -ldflags "-s -w" -o pdfcheck.wasm ./cmd/pdfcheckwasm
//
// pdfCheckRun(bytes) returns {report} (JSON) or {error, code}; code is
// password, not-pdf or failed.
package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"syscall/js"

	"github.com/legacyparity/pdfcheck/pdfcheck"
	"github.com/legacyparity/pdfcheck/pdfcheck/ua1rules"
	"github.com/legacyparity/pdfcheck/pdfread"
)

type report struct {
	Pages int `json:"pages"`
	// Text and Pictures count the pages that show text, and those that show
	// only pictures: a scan has no text to read out.
	Text     int              `json:"textPages"`
	Pictures int              `json:"picturePages"`
	Tagged   bool             `json:"tagged"`
	Result   *pdfcheck.Result `json:"result"`
}

func run(data []byte) (out string, err error) {
	defer func() {
		if p := recover(); p != nil {
			err = fmt.Errorf("the program stopped on this file: %v", p)
		}
	}()
	f, err := pdfread.Open(data)
	if err != nil {
		return "", err
	}
	profile, err := ua1rules.Profile()
	if err != nil {
		return "", err
	}
	objs := pdfcheck.Build(f)
	r := report{Result: pdfcheck.Run(profile, objs)}
	r.Tagged = f.Dict(f.Dict(f.Trailer["Root"])["StructTreeRoot"]) != nil
	text, pics := map[int]bool{}, map[int]bool{}
	for _, o := range objs {
		switch o.Type {
		case "PDPage":
			r.Pages++
		case "SETextItem":
			text[o.Page] = true
		case "SEImageItem":
			pics[o.Page] = true
		}
	}
	r.Text = len(text)
	for n := range pics {
		if !text[n] {
			r.Pictures++
		}
	}
	if r.Pages == 0 {
		return "", errors.New("no pages")
	}
	b, err := json.Marshal(r)
	return string(b), err
}

func code(data []byte, err error) string {
	switch {
	case errors.Is(err, pdfread.ErrPassword):
		return "password"
	case !strings.Contains(string(data[:min(len(data), 1024)]), "%PDF-"):
		return "not-pdf"
	}
	return "failed"
}

func main() {
	js.Global().Set("pdfCheckRun", js.FuncOf(func(_ js.Value, args []js.Value) any {
		data := make([]byte, args[0].Get("length").Int())
		js.CopyBytesToGo(data, args[0])
		r, err := run(data)
		if err != nil {
			return map[string]any{"error": err.Error(), "code": code(data, err)}
		}
		return map[string]any{"report": r}
	}))
	select {}
}
