package pdfcheck

import (
	"strings"

	"github.com/legacyparity/pdfcheck/pdfread"
)

// Tables: the grid that a Table element's rows and cells make, with the row
// and column spans, and the header cells of each data cell.

// cell is a TH or TD of a table.
type cell struct {
	obj        *Object
	th         bool
	id         string
	row, col   int
	rows, cols int // spans
	scope      string
	headers    []string
	hasHeaders bool
	intersects bool
}

// table lays out a table's cells and sets the properties that the rules on
// SETable, SETH and SETD test. The first row gives the number of columns and
// the first column the number of rows. As veraPDF does, it stops at the first
// fault: what a broken grid means for the cells after it is not known.
func (b *builder) table(t *Object, rows [][]*cell) {
	for _, p := range []string{"numberOfColumnWithWrongRowSpan", "numberOfRowWithWrongColumnSpan", "columnSpan", "wrongColumnSpan"} {
		t.Props[p] = nil
	}
	for _, row := range rows {
		for _, x := range row {
			x.obj.Props["hasIntersection"] = false
			x.obj.Props["hasConnectedHeader"], x.obj.Props["unknownHeaders"] = nil, ""
		}
	}
	if len(rows) == 0 {
		return
	}
	width := 0
	for _, x := range rows[0] {
		width += x.cols
	}
	wrongRow := func(r int, found any) {
		t.Props["numberOfRowWithWrongColumnSpan"] = float64(r)
		t.Props["columnSpan"], t.Props["wrongColumnSpan"] = float64(width), found
	}
	total := 0 // rows, by the first column
	for total < len(rows) {
		n := 1
		if len(rows[total]) > 0 {
			n = rows[total][0].rows
		}
		total += n
	}
	type pos struct{ r, c int }
	at := map[pos]*cell{}
	count := map[int]int{} // columns covered in each row
	for r, row := range rows {
		if len(row) == 0 && width > 0 { // even when cells above reach into it
			wrongRow(r, 0.0)
			return
		}
		c := 0
		for _, x := range row {
			for at[pos{r, c}] != nil {
				c++
			}
			if c+x.cols > width {
				wrongRow(r, nil)
				return
			}
			if r+x.rows > total {
				t.Props["numberOfColumnWithWrongRowSpan"] = float64(c)
				return
			}
			for i := r; i < r+x.rows; i++ {
				for j := c; j < c+x.cols; j++ {
					if o := at[pos{i, j}]; o != nil {
						o.obj.Props["hasIntersection"], x.obj.Props["hasIntersection"] = true, true
						return
					}
					at[pos{i, j}] = x
					count[i]++
				}
			}
			c += x.cols
		}
	}
	for r := 0; r < total; r++ {
		if count[r] != width {
			wrongRow(r, float64(count[r]))
			return
		}
	}
	headers(rows)
}

// headers finds the first data cell whose headers cannot be determined. They
// can when every header cell has a Scope, or when the data cell names them.
func headers(rows [][]*cell) {
	ids := map[string]bool{}
	scoped := true
	for _, row := range rows {
		for _, x := range row {
			if x.th {
				scoped = scoped && x.scope != ""
				if x.id != "" {
					ids[x.id] = true
				}
			}
		}
	}
	if scoped {
		return
	}
	for i, row := range rows {
		for j, x := range row {
			if x.th || i == 0 && j == 0 { // the corner needs no header
				continue
			}
			var unknown []string
			for _, h := range x.headers {
				if !ids[h] {
					unknown = append(unknown, h)
				}
			}
			if len(x.headers) == 0 || len(unknown) > 0 {
				x.obj.Props["hasConnectedHeader"] = false
				x.obj.Props["unknownHeaders"] = strings.Join(unknown, ",")
				return
			}
		}
	}
}

// tableAttr finds an attribute of the Table owner on a structure element, in
// its A entry or in a class of the class map.
func (b *builder) tableAttr(d pdfread.Dict, key pdfread.Name) any {
	f := b.f
	var look func(v any) any
	look = func(v any) any {
		switch x := f.Resolve(v).(type) {
		case pdfread.Array:
			for _, y := range x {
				if r := look(y); r != nil {
					return r
				}
			}
		case pdfread.Stream:
			return look(x.Dict)
		case pdfread.Dict:
			if o, _ := f.Resolve(x["O"]).(pdfread.Name); o == "Table" {
				return f.Resolve(x[key])
			}
		}
		return nil
	}
	if r := look(d["A"]); r != nil {
		return r
	}
	classes := f.Dict(f.Dict(b.root["StructTreeRoot"])["ClassMap"])
	names := []any{d["C"]}
	if a, ok := f.Resolve(d["C"]).(pdfread.Array); ok {
		names = a
	}
	for _, n := range names {
		if s, ok := f.Resolve(n).(pdfread.Name); ok && classes != nil {
			if r := look(classes[s]); r != nil {
				return r
			}
		}
	}
	return nil
}

func (b *builder) newCell(d pdfread.Dict, obj *Object, std string) *cell {
	c := &cell{obj: obj, th: std == "TH", rows: 1, cols: 1}
	if s, ok := b.f.Resolve(d["ID"]).(pdfread.String); ok {
		c.id = string(s)
	}
	if v, ok := b.f.Num(b.tableAttr(d, "RowSpan")); ok && v >= 1 && v < 1<<15 {
		c.rows = int(v)
	}
	if v, ok := b.f.Num(b.tableAttr(d, "ColSpan")); ok && v >= 1 && v < 1<<15 {
		c.cols = int(v)
	}
	if s, ok := b.tableAttr(d, "Scope").(pdfread.Name); ok {
		c.scope = string(s)
	}
	if a, ok := b.tableAttr(d, "Headers").(pdfread.Array); ok {
		for _, h := range a {
			if s, ok := b.f.Resolve(h).(pdfread.String); ok {
				c.headers = append(c.headers, string(s))
			}
		}
	}
	return c
}
