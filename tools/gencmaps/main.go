// Command gencmaps packs Adobe's published CMaps, the tables that turn the
// codes of Chinese, Japanese and Korean text into character numbers, for
// pdfcheck. Sources (BSD licence, copied to pdfcheck/cmapdata/LICENSE):
//
//	git clone https://github.com/adobe-type-tools/cmap-resources
//	git clone https://github.com/adobe-type-tools/mapping-resources-pdf
//	go run ./tools/gencmaps cmap-resources mapping-resources-pdf pdfcheck/cmapdata/cmaps.gz
package main

import (
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/legacyparity/pdfcheck/pdfcheck"
)

var (
	section = regexp.MustCompile(`(?s)begin(codespacerange|cidrange|cidchar|notdefrange|bfrange|bfchar)(.*?)end(codespacerange|cidrange|cidchar|notdefrange|bfrange|bfchar)`)
	useCMap = regexp.MustCompile(`/(\S+)\s+usecmap`)
	pair    = regexp.MustCompile(`<([0-9A-Fa-f]+)>\s*<([0-9A-Fa-f]+)>`)
	rng     = regexp.MustCompile(`<([0-9A-Fa-f]+)>\s*<([0-9A-Fa-f]+)>\s*(\d+)`)
	char    = regexp.MustCompile(`<([0-9A-Fa-f]+)>\s*(\d+)`)
	first   = regexp.MustCompile(`(?m)^\s*<([0-9A-Fa-f]+)>(?:\s*<([0-9A-Fa-f]+)>)?`)
)

func num(b []byte) (v, n uint64) {
	d, err := hex.DecodeString(string(b))
	if err != nil {
		log.Fatal(err)
	}
	for _, c := range d {
		v = v<<8 | uint64(c)
	}
	return v, uint64(len(d))
}

type entry struct{ n, lo, hi, cid uint64 }

func main() {
	files := map[string]string{}
	for _, dir := range os.Args[1:3] {
		err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
			if err == nil && !d.IsDir() && files[d.Name()] == "" {
				files[d.Name()] = p
			}
			return err
		})
		if err != nil {
			log.Fatal(err)
		}
	}
	var out bytes.Buffer
	put := func(vs ...uint64) {
		for _, v := range vs {
			out.Write(binary.AppendUvarint(nil, v))
		}
	}
	text := func(s string) { put(uint64(len(s))); out.WriteString(s) }
	list := func(es []entry, cid bool) {
		put(uint64(len(es)))
		last := map[uint64]uint64{}
		for _, e := range es {
			d := e.lo - last[e.n]
			put(e.n, d, e.hi-e.lo)
			if cid {
				put(e.cid)
			}
			last[e.n] = e.lo
		}
	}
	names := pdfcheck.PredefinedCMaps()
	put(uint64(len(names)))
	for _, n := range names {
		b, err := os.ReadFile(files[n])
		if err != nil {
			log.Fatal(n, err)
		}
		var spaces, cids, notdef []entry
		for _, s := range section.FindAllSubmatch(b, -1) {
			switch string(s[1]) {
			case "codespacerange":
				for _, m := range pair.FindAllSubmatch(s[2], -1) {
					lo, l := num(m[1])
					hi, _ := num(m[2])
					spaces = append(spaces, entry{l, lo, hi, 0})
				}
			case "cidrange", "notdefrange":
				for _, m := range rng.FindAllSubmatch(s[2], -1) {
					lo, l := num(m[1])
					hi, _ := num(m[2])
					c, _ := strconv.ParseUint(string(m[3]), 10, 32)
					if string(s[1]) == "cidrange" {
						cids = append(cids, entry{l, lo, hi, c})
					} else {
						notdef = append(notdef, entry{l, lo, hi, c})
					}
				}
			case "cidchar":
				for _, m := range char.FindAllSubmatch(s[2], -1) {
					lo, l := num(m[1])
					c, _ := strconv.ParseUint(string(m[2]), 10, 32)
					cids = append(cids, entry{l, lo, lo, c})
				}
			}
		}
		byCode := func(es []entry) {
			sort.SliceStable(es, func(i, j int) bool {
				return es[i].n < es[j].n || es[i].n == es[j].n && es[i].lo < es[j].lo
			})
		}
		byCode(cids)
		byCode(notdef)
		use := ""
		if m := useCMap.FindSubmatch(b); m != nil {
			use = string(m[1])
		}
		text(n)
		text(use)
		put(uint64(len(spaces)))
		for _, s := range spaces {
			put(s.n, s.lo, s.hi)
		}
		list(cids, true)
		list(notdef, true)
	}
	// Which characters of each collection have a Unicode value.
	orders := []string{"CNS1", "GB1", "Japan1", "Korea1", "KR"}
	put(uint64(len(orders)))
	for _, o := range orders {
		b, err := os.ReadFile(files["Adobe-"+o+"-UCS2"])
		if err != nil {
			log.Fatal(err)
		}
		has := map[uint64]bool{}
		for _, s := range section.FindAllSubmatch(b, -1) {
			if !strings.HasPrefix(string(s[1]), "bf") {
				continue
			}
			for _, m := range first.FindAllSubmatch(s[2], -1) {
				lo, _ := num(m[1])
				hi := lo
				if string(s[1]) == "bfrange" {
					hi, _ = num(m[2])
				}
				for ; lo <= hi; lo++ {
					has[lo] = true
				}
			}
		}
		var es []entry
		for c := uint64(0); c < 65536; c++ {
			if has[c] && (c == 0 || !has[c-1]) {
				e := entry{2, c, c, 0}
				for has[e.hi+1] {
					e.hi++
				}
				es = append(es, e)
			}
		}
		text(o)
		list(es, false)
	}
	f, err := os.Create(os.Args[3])
	if err != nil {
		log.Fatal(err)
	}
	z, _ := gzip.NewWriterLevel(f, gzip.BestCompression)
	if _, err := z.Write(out.Bytes()); err != nil {
		log.Fatal(err)
	}
	if err := z.Close(); err != nil {
		log.Fatal(err)
	}
	if err := f.Close(); err != nil {
		log.Fatal(err)
	}
	fmt.Println(len(names), "CMaps,", out.Len(), "bytes before compression")
}
