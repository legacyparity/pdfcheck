package pdfcheck

import (
	"errors"
	"slices"
	"sort"
	"strings"

	"github.com/legacyparity/pdfcheck/pdfread"
)

// Object is one object of the validation model: a type, the types it
// also counts as (a PDTrueTypeFont is a PDFont too), and its properties.
type Object struct {
	Type   string
	Supers []string
	Props  map[string]any
	// Where says where it is, for reports: "page 3", "font F1". It never
	// holds document text.
	Where string
	More  int // how many more objects are exactly like this one
	Page  int // the page it is on, or first met on; 0 when it is on none
}

func (o *Object) is(t string) bool {
	if o.Type == t {
		return true
	}
	for _, s := range o.Supers {
		if s == t {
			return true
		}
	}
	return false
}

// Status of a rule on a file.
const (
	Passed     = "passed"
	Failed     = "failed"
	NotChecked = "not checked" // the model does not compute what the test needs
	NoObjects  = "no objects"  // the file has no object the rule applies to
)

// RuleResult is the outcome of one rule.
type RuleResult struct {
	ID          string   `json:"id"`
	Object      string   `json:"object"`
	Description string   `json:"description"`
	Status      string   `json:"status"`
	Failures    int      `json:"failures,omitempty"`
	Checked     int      `json:"checked,omitempty"` // objects tested
	Where       []string `json:"where,omitempty"`   // the first few failing objects
	Pages       []int    `json:"pages,omitempty"`   // the pages of the failing objects that are on one
	Missing     string   `json:"missing,omitempty"` // why it was not checked
}

// Result is the outcome of a profile on a file.
type Result struct {
	Profile string        `json:"profile"`
	Rules   []*RuleResult `json:"rules"`
	// Compliant is true when no checked rule failed. With rules not
	// checked, it is not a statement that the file is valid.
	Compliant  bool   `json:"compliantOnCheckedRules"`
	Checked    int    `json:"rulesChecked"`
	Failed     int    `json:"rulesFailed"`
	NotChecked int    `json:"rulesNotChecked"`
	Error      string `json:"error,omitempty"`
}

// Check runs a profile on a PDF.
func Check(p *Profile, f *pdfread.File) *Result {
	return Run(p, Build(f))
}

// Run runs a profile on model objects, in the order given.
func Run(p *Profile, objs []*Object) *Result {
	res := &Result{Profile: p.Name}
	// Variables first, over every object in order, as veraPDF sets them
	// while it walks the document.
	vars := map[string]any{}
	for _, v := range p.Variables {
		d, _ := v.def.eval(&env{vars: vars})
		vars[v.Name] = d
	}
	for _, o := range objs {
		for _, v := range p.Variables {
			if o.is(v.Object) {
				if x, err := v.val.eval(&env{obj: o, vars: vars}); err == nil {
					vars[v.Name] = x
				}
			}
		}
	}
	byType := map[string][]*Object{}
	for _, o := range objs {
		byType[o.Type] = append(byType[o.Type], o)
		for _, s := range o.Supers {
			if s != o.Type {
				byType[s] = append(byType[s], o)
			}
		}
	}
	for _, r := range p.Rules {
		rr := &RuleResult{ID: r.ID, Object: r.Object, Description: r.Description}
		res.Rules = append(res.Rules, rr)
		if r.parseErr != nil {
			rr.Status, rr.Missing = NotChecked, "test not understood: "+r.parseErr.Error()
			continue
		}
		if !modeled[r.Object] {
			rr.Status, rr.Missing = NotChecked, "objects of type "+r.Object+" are not modeled"
			continue
		}
		any := false
		pages := map[int]bool{}
		for _, o := range byType[r.Object] {
			any = true
			v, err := r.expr.eval(&env{obj: o, vars: vars})
			if err != nil {
				var m errMissing
				if errors.As(err, &m) {
					rr.Missing = m.Error()
				} else {
					rr.Missing = err.Error()
				}
				rr.Status = NotChecked
				break
			}
			rr.Checked += 1 + o.More
			if !truthy(v) {
				rr.Failures += 1 + o.More
				pages[o.Page] = true
				if len(rr.Where) < 5 {
					rr.Where = append(rr.Where, o.Where)
				}
			}
		}
		delete(pages, 0)
		for n := range pages {
			rr.Pages = append(rr.Pages, n)
		}
		slices.Sort(rr.Pages)
		switch {
		case rr.Status == NotChecked:
			rr.Failures, rr.Where, rr.Pages = 0, nil, nil
		case !any:
			rr.Status = NoObjects
		case rr.Failures > 0:
			rr.Status = Failed
		default:
			rr.Status = Passed
		}
	}
	res.Compliant = true
	for _, rr := range res.Rules {
		switch rr.Status {
		case Failed:
			res.Failed++
			res.Checked++
			res.Compliant = false
		case Passed, NoObjects:
			res.Checked++
		case NotChecked:
			res.NotChecked++
		}
	}
	sort.SliceStable(res.Rules, func(i, j int) bool { return rank(res.Rules[i].Status) < rank(res.Rules[j].Status) })
	return res
}

func rank(s string) int {
	return map[string]int{Failed: 0, NotChecked: 1, Passed: 2, NoObjects: 3}[s]
}

// modeled are the object types Build makes (directly or as a supertype):
// a rule on any other type is not checked, rather than passed for want of
// objects.
var modeled = map[string]bool{}

func init() {
	for _, t := range strings.Fields(`CosDocument CosTrailer PDDocument CosLang PDOutline PDOCConfig
		CosFileSpecification MainXMPPackage XMPPackage XMPLangAlt PDFUAIdentification PDFAIdentification
		PDStructElem SENonStandard SETableCell PDAcroForm PDFormField PDPage PDAnnot
		PDWidgetAnnot PDLinkAnnot PDTrapNetAnnot PDPrinterMarkAnnot PD3DAnnot PDScreenAnnot PDMovieAnnot
		PDSoundAnnot PDFileAttachmentAnnot PDPopupAnnot PDRichMediaAnnot
		SEContentItem SESimpleContentItem SETextItem SELineArtItem SEShadingItem SEImageItem SEMarkedContent
		PDFont PDSimpleFont PDType1Font PDTrueTypeFont PDType3Font PDType0Font PDCIDFont Glyph
		TrueTypeFontProgram PDCMap CMapFile PDReferencedCMap PDXForm PDEncryption
		OutputIntents PDOutputIntent ICCOutputProfile Op_q_gsave PDExtGState CosBM CosRenderingIntent
		PDXObject PDXImage PDInlineImage PDMaskImage PDMediaClip`) {
		modeled[t] = true
	}
	for std := range standardTypes {
		modeled[seType(std)] = true
	}
}
