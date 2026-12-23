package pdfcheck

import (
	"fmt"
	"slices"

	"github.com/legacyparity/pdfcheck/pdfread"
)

// actions follows an action and the ones after it to the media clips that
// rendition actions play.
func (b *builder) actions(v any, where string) {
	f := b.f
	for i := 0; v != nil && i < 64; i++ {
		d := f.Dict(v)
		if d == nil {
			for _, x := range f.Array(v) {
				if f.Dict(x) != nil {
					b.actions(x, where)
				}
			}
			return
		}
		if s, _ := f.Resolve(d["S"]).(pdfread.Name); s == "Rendition" {
			b.rendition(d["R"], where, 0)
		}
		v = d["Next"]
	}
}

func (b *builder) rendition(v any, where string, depth int) {
	f := b.f
	d := f.Dict(v)
	if d == nil || depth > 16 {
		return
	}
	if s, _ := f.Resolve(d["S"]).(pdfread.Name); s == "SR" { // a selector: any of its renditions may be played
		for _, r := range f.Array(d["R"]) {
			b.rendition(r, where, depth+1)
		}
		return
	}
	clip := f.Dict(d["C"])
	if clip == nil {
		return
	}
	if r, ok := d["C"].(pdfread.Ref); ok {
		key := fmt.Sprint(r)
		if b.clips[key] {
			return
		}
		b.clips[key] = true
	}
	alt, isArray := f.Resolve(clip["Alt"]).(pdfread.Array)
	b.add("PDMediaClip", nil, where+", media clip", map[string]any{
		"CT": b.str(clip, "CT"), "Alt": nilIfNone(clip["Alt"]), "hasCorrectAlt": isArray && b.multiLang(alt),
	})
}

// multiLang says whether an array is a multi-language text: pairs of a
// language and a text.
func (b *builder) multiLang(a pdfread.Array) bool {
	if len(a)%2 != 0 {
		return false
	}
	for i := 0; i < len(a); i += 2 {
		if s, ok := textOf(b.f.Resolve(a[i+1])); !ok || s == "" {
			return false
		}
	}
	return true
}

func sortedKeys(d pdfread.Dict) []pdfread.Name {
	keys := make([]pdfread.Name, 0, len(d))
	for k := range d {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}
