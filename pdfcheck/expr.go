package pdfcheck

import (
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
)

// The rule tests of veraPDF's profiles are JavaScript expressions over the
// properties of one object. This is the part of JavaScript they use:
// literals, property names, the usual operators, the ternary, regular
// expression literals, string and array methods and one-parameter arrow
// functions.

// Values are nil, bool, float64, string or []any.

type node interface {
	eval(env *env) (any, error)
}

// env resolves names: the arrow function's parameter, the object's
// properties, then the profile's variables.
type env struct {
	obj    *Object
	vars   map[string]any
	locals map[string]any
}

// errMissing reports a property the model does not compute: the rule is
// then not checked, rather than checked wrongly.
type errMissing struct{ name, object string }

func (e errMissing) Error() string {
	return fmt.Sprintf("property %s of %s is not computed", e.name, e.object)
}

func (e *env) lookup(name string) (any, error) {
	if v, ok := e.locals[name]; ok {
		return v, nil
	}
	if e.obj != nil {
		if v, ok := e.obj.Props[name]; ok {
			return v, nil
		}
	}
	if v, ok := e.vars[name]; ok {
		return v, nil
	}
	obj := ""
	if e.obj != nil {
		obj = e.obj.Type
	}
	return nil, errMissing{name, obj}
}

// Parsing.

type tok struct {
	kind string // num, str, ident, regex, op, eof
	s    string
	n    float64
}

type lexer struct {
	src  string
	p    int
	prev string // kind of the previous token, to tell / from a regex
}

func (l *lexer) next() (tok, error) {
	for l.p < len(l.src) && strings.ContainsRune(" \t\r\n", rune(l.src[l.p])) {
		l.p++
	}
	if l.p >= len(l.src) {
		return tok{kind: "eof"}, nil
	}
	c := l.src[l.p]
	switch {
	case c >= '0' && c <= '9' || c == '.' && l.p+1 < len(l.src) && l.src[l.p+1] >= '0' && l.src[l.p+1] <= '9':
		s := l.p
		for l.p < len(l.src) && (l.src[l.p] >= '0' && l.src[l.p] <= '9' || l.src[l.p] == '.' || l.src[l.p] == 'e' || l.src[l.p] == 'E' ||
			(l.src[l.p] == '+' || l.src[l.p] == '-') && l.p > s && (l.src[l.p-1] == 'e' || l.src[l.p-1] == 'E') && !strings.HasPrefix(l.src[s:], "0x") ||
			(l.src[l.p] == 'x' || l.src[l.p] == 'X') || (l.p > s+1 && (l.src[s+1] == 'x' || l.src[s+1] == 'X') && strings.ContainsRune("abcdefABCDEF", rune(l.src[l.p])))) {
			l.p++
		}
		t := l.src[s:l.p]
		var n float64
		var err error
		if strings.HasPrefix(t, "0x") || strings.HasPrefix(t, "0X") {
			var u uint64
			u, err = strconv.ParseUint(t[2:], 16, 64)
			n = float64(u)
		} else {
			n, err = strconv.ParseFloat(t, 64)
		}
		if err != nil {
			return tok{}, fmt.Errorf("bad number %q", t)
		}
		return tok{kind: "num", n: n}, nil
	case c == '\'' || c == '"':
		q := c
		l.p++
		var b strings.Builder
		for l.p < len(l.src) && l.src[l.p] != q {
			if l.src[l.p] == '\\' && l.p+1 < len(l.src) {
				l.p++
				switch e := l.src[l.p]; e {
				case 'n':
					b.WriteByte('\n')
				case 't':
					b.WriteByte('\t')
				case 'u':
					if l.p+4 < len(l.src) {
						v, err := strconv.ParseUint(l.src[l.p+1:l.p+5], 16, 32)
						if err == nil {
							b.WriteRune(rune(v))
							l.p += 4
						}
					}
				default:
					b.WriteByte(e)
				}
				l.p++
				continue
			}
			b.WriteByte(l.src[l.p])
			l.p++
		}
		l.p++
		return tok{kind: "str", s: b.String()}, nil
	case c == '_' || c == '$' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z':
		s := l.p
		for l.p < len(l.src) && (l.src[l.p] == '_' || l.src[l.p] == '$' || l.src[l.p] >= 'a' && l.src[l.p] <= 'z' || l.src[l.p] >= 'A' && l.src[l.p] <= 'Z' || l.src[l.p] >= '0' && l.src[l.p] <= '9') {
			l.p++
		}
		return tok{kind: "ident", s: l.src[s:l.p]}, nil
	case c == '/' && l.prev != "num" && l.prev != "str" && l.prev != "ident" && l.prev != ")" && l.prev != "]":
		// A regular expression literal.
		l.p++
		s := l.p
		inClass := false
		for l.p < len(l.src) && (l.src[l.p] != '/' || inClass) {
			switch l.src[l.p] {
			case '\\':
				l.p++
			case '[':
				inClass = true
			case ']':
				inClass = false
			}
			l.p++
		}
		pat := l.src[s:l.p]
		l.p++
		flags := ""
		for l.p < len(l.src) && strings.ContainsRune("gimsuy", rune(l.src[l.p])) {
			flags += string(l.src[l.p])
			l.p++
		}
		if strings.Contains(flags, "i") {
			pat = "(?i)" + pat
		}
		return tok{kind: "regex", s: pat}, nil
	}
	for _, op := range []string{"===", "!==", "=>", "==", "!=", "<=", ">=", "&&", "||", "<<", ">>", "!", "<", ">", "+", "-", "*", "/", "%", "&", "|", "^", "?", ":", "(", ")", "[", "]", ",", "."} {
		if strings.HasPrefix(l.src[l.p:], op) {
			l.p += len(op)
			return tok{kind: "op", s: op}, nil
		}
	}
	return tok{}, fmt.Errorf("unexpected %q", c)
}

type parser struct {
	toks []tok
	p    int
}

func parse(src string) (node, error) {
	l := &lexer{src: src}
	var toks []tok
	for {
		t, err := l.next()
		if err != nil {
			return nil, err
		}
		toks = append(toks, t)
		switch t.kind {
		case "op":
			l.prev = t.s
		default:
			l.prev = t.kind
		}
		if t.kind == "eof" {
			break
		}
	}
	p := &parser{toks: toks}
	n, err := p.expr(0)
	if err != nil {
		return nil, err
	}
	if p.peek().kind != "eof" {
		return nil, fmt.Errorf("unexpected %q", p.peek().s)
	}
	return n, nil
}

func (p *parser) peek() tok { return p.toks[p.p] }
func (p *parser) take() tok { t := p.toks[p.p]; p.p++; return t }

func (p *parser) isOp(s string) bool { t := p.peek(); return t.kind == "op" && t.s == s }

func (p *parser) expect(s string) error {
	if !p.isOp(s) {
		return fmt.Errorf("expected %q, found %q", s, p.peek().s)
	}
	p.p++
	return nil
}

var binPrec = map[string]int{
	"||": 1, "&&": 2, "|": 3, "^": 4, "&": 5,
	"==": 6, "!=": 6, "===": 6, "!==": 6,
	"<": 7, "<=": 7, ">": 7, ">=": 7,
	"<<": 8, ">>": 8,
	"+": 9, "-": 9, "*": 10, "/": 10, "%": 10,
}

func (p *parser) expr(min int) (node, error) {
	left, err := p.unary()
	if err != nil {
		return nil, err
	}
	for {
		t := p.peek()
		if t.kind == "op" && t.s == "?" && min == 0 {
			p.p++
			a, err := p.expr(0)
			if err != nil {
				return nil, err
			}
			if err := p.expect(":"); err != nil {
				return nil, err
			}
			b, err := p.expr(0)
			if err != nil {
				return nil, err
			}
			left = &ternary{left, a, b}
			continue
		}
		prec, ok := binPrec[t.s]
		if t.kind != "op" || !ok || prec <= min {
			return left, nil
		}
		p.p++
		right, err := p.expr(prec)
		if err != nil {
			return nil, err
		}
		left = &binOp{t.s, left, right}
	}
}

func (p *parser) unary() (node, error) {
	if p.isOp("!") || p.isOp("-") || p.isOp("+") {
		op := p.take().s
		x, err := p.unary()
		if err != nil {
			return nil, err
		}
		return &unaryOp{op, x}, nil
	}
	return p.postfix()
}

func (p *parser) postfix() (node, error) {
	x, err := p.primary()
	if err != nil {
		return nil, err
	}
	for {
		switch {
		case p.isOp("."):
			p.p++
			name := p.take()
			if name.kind != "ident" {
				return nil, fmt.Errorf("expected a name after '.'")
			}
			if p.isOp("(") {
				p.p++
				var args []node
				for !p.isOp(")") {
					a, err := p.arg()
					if err != nil {
						return nil, err
					}
					args = append(args, a)
					if p.isOp(",") {
						p.p++
					}
				}
				p.p++
				x = &call{x, name.s, args}
			} else {
				x = &member{x, name.s}
			}
		case p.isOp("["):
			p.p++
			i, err := p.expr(0)
			if err != nil {
				return nil, err
			}
			if err := p.expect("]"); err != nil {
				return nil, err
			}
			x = &index{x, i}
		default:
			return x, nil
		}
	}
}

// arg is a call argument: an expression or a one-parameter arrow function.
func (p *parser) arg() (node, error) {
	if t := p.peek(); t.kind == "ident" && p.toks[p.p+1].kind == "op" && p.toks[p.p+1].s == "=>" {
		p.p += 2
		body, err := p.expr(0)
		if err != nil {
			return nil, err
		}
		return &arrow{t.s, body}, nil
	}
	return p.expr(0)
}

func (p *parser) primary() (node, error) {
	t := p.take()
	switch t.kind {
	case "num":
		return &lit{t.n}, nil
	case "str":
		return &lit{t.s}, nil
	case "regex":
		re, err := regexp.Compile(t.s)
		if err != nil {
			return nil, fmt.Errorf("regular expression %q: %v", t.s, err)
		}
		return &lit{re}, nil
	case "ident":
		switch t.s {
		case "true":
			return &lit{true}, nil
		case "false":
			return &lit{false}, nil
		case "null", "undefined":
			return &lit{nil}, nil
		}
		return &name{t.s}, nil
	case "op":
		if t.s == "(" {
			x, err := p.expr(0)
			if err != nil {
				return nil, err
			}
			return x, p.expect(")")
		}
	}
	return nil, fmt.Errorf("unexpected %q", t.s)
}

// Evaluation.

type (
	lit     struct{ v any }
	name    struct{ s string }
	unaryOp struct {
		op string
		x  node
	}
	binOp struct {
		op   string
		a, b node
	}
	ternary struct{ c, a, b node }
	member  struct {
		x    node
		name string
	}
	index struct{ x, i node }
	call  struct {
		x    node
		name string
		args []node
	}
	arrow struct {
		param string
		body  node
	}
)

func (n *lit) eval(*env) (any, error)    { return n.v, nil }
func (n *name) eval(e *env) (any, error) { return e.lookup(n.s) }
func (n *arrow) eval(*env) (any, error)  { return n, nil }

func (n *unaryOp) eval(e *env) (any, error) {
	v, err := n.x.eval(e)
	if err != nil {
		return nil, err
	}
	switch n.op {
	case "!":
		return !truthy(v), nil
	case "-":
		return -toNum(v), nil
	}
	return toNum(v), nil
}

func (n *ternary) eval(e *env) (any, error) {
	c, err := n.c.eval(e)
	if err != nil {
		return nil, err
	}
	if truthy(c) {
		return n.a.eval(e)
	}
	return n.b.eval(e)
}

func (n *binOp) eval(e *env) (any, error) {
	a, err := n.a.eval(e)
	if err != nil {
		return nil, err
	}
	switch n.op {
	case "&&":
		if !truthy(a) {
			return a, nil
		}
		return n.b.eval(e)
	case "||":
		if truthy(a) {
			return a, nil
		}
		return n.b.eval(e)
	}
	b, err := n.b.eval(e)
	if err != nil {
		return nil, err
	}
	switch n.op {
	case "==", "===":
		return looseEq(a, b), nil
	case "!=", "!==":
		return !looseEq(a, b), nil
	case "<", "<=", ">", ">=":
		if sa, ok := a.(string); ok {
			if sb, ok := b.(string); ok {
				c := strings.Compare(sa, sb)
				return cmpOK(n.op, float64(c)), nil
			}
		}
		x, y := toNum(a), toNum(b)
		if math.IsNaN(x) || math.IsNaN(y) {
			return false, nil
		}
		return cmpOK(n.op, x-y), nil
	case "+":
		_, sa := a.(string)
		_, sb := b.(string)
		if sa || sb {
			return toStr(a) + toStr(b), nil
		}
		return toNum(a) + toNum(b), nil
	case "-":
		return toNum(a) - toNum(b), nil
	case "*":
		return toNum(a) * toNum(b), nil
	case "/":
		return toNum(a) / toNum(b), nil
	case "%":
		return math.Mod(toNum(a), toNum(b)), nil
	case "&":
		return float64(toInt(a) & toInt(b)), nil
	case "|":
		return float64(toInt(a) | toInt(b)), nil
	case "^":
		return float64(toInt(a) ^ toInt(b)), nil
	case "<<":
		return float64(toInt(a) << (uint(toInt(b)) & 31)), nil
	case ">>":
		return float64(toInt(a) >> (uint(toInt(b)) & 31)), nil
	}
	return nil, fmt.Errorf("operator %s", n.op)
}

func cmpOK(op string, d float64) bool {
	switch op {
	case "<":
		return d < 0
	case "<=":
		return d <= 0
	case ">":
		return d > 0
	}
	return d >= 0
}

func (n *member) eval(e *env) (any, error) {
	v, err := n.x.eval(e)
	if err != nil {
		return nil, err
	}
	if n.name == "length" {
		switch x := v.(type) {
		case string:
			return float64(len([]rune(x))), nil
		case []any:
			return float64(len(x)), nil
		}
	}
	return nil, fmt.Errorf("property %s of %T", n.name, v)
}

func (n *index) eval(e *env) (any, error) {
	v, err := n.x.eval(e)
	if err != nil {
		return nil, err
	}
	i, err := n.i.eval(e)
	if err != nil {
		return nil, err
	}
	k := int(toNum(i))
	switch x := v.(type) {
	case []any:
		if k >= 0 && k < len(x) {
			return x[k], nil
		}
	case string:
		r := []rune(x)
		if k >= 0 && k < len(r) {
			return string(r[k]), nil
		}
	}
	return nil, nil
}

func (n *call) eval(e *env) (any, error) {
	var recv any
	var err error
	if nm, ok := n.x.(*name); !ok || nm.s != "Math" {
		recv, err = n.x.eval(e)
		if err != nil {
			return nil, err
		}
	}
	var args []any
	for _, a := range n.args {
		v, err := a.eval(e)
		if err != nil {
			return nil, err
		}
		args = append(args, v)
	}
	arg := func(i int) any {
		if i < len(args) {
			return args[i]
		}
		return nil
	}
	// Math.abs and friends: Math is a name, not a property.
	if nm, ok := n.x.(*name); ok && nm.s == "Math" {
		switch n.name {
		case "abs":
			return math.Abs(toNum(arg(0))), nil
		case "floor":
			return math.Floor(toNum(arg(0))), nil
		case "ceil":
			return math.Ceil(toNum(arg(0))), nil
		case "round":
			return math.Floor(toNum(arg(0)) + 0.5), nil
		}
	}
	switch x := recv.(type) {
	case *regexp.Regexp:
		if n.name == "test" {
			return x.MatchString(toStr(arg(0))), nil
		}
	case string:
		switch n.name {
		case "length":
			return float64(len([]rune(x))), nil
		case "contains", "includes":
			return strings.Contains(x, toStr(arg(0))), nil
		case "indexOf":
			i := strings.Index(x, toStr(arg(0)))
			if i < 0 {
				return float64(-1), nil
			}
			return float64(len([]rune(x[:i]))), nil
		case "startsWith":
			return strings.HasPrefix(x, toStr(arg(0))), nil
		case "endsWith":
			return strings.HasSuffix(x, toStr(arg(0))), nil
		case "search":
			re, ok := arg(0).(*regexp.Regexp)
			if !ok {
				re = regexp.MustCompile(regexp.QuoteMeta(toStr(arg(0))))
			}
			loc := re.FindStringIndex(x)
			if loc == nil {
				return float64(-1), nil
			}
			return float64(len([]rune(x[:loc[0]]))), nil
		case "split":
			parts := strings.Split(x, toStr(arg(0)))
			out := make([]any, len(parts))
			for i, s := range parts {
				out[i] = s
			}
			return out, nil
		case "toString", "trim":
			if n.name == "trim" {
				return strings.TrimSpace(x), nil
			}
			return x, nil
		case "toLowerCase":
			return strings.ToLower(x), nil
		case "toUpperCase":
			return strings.ToUpper(x), nil
		case "substring", "slice":
			r := []rune(x)
			a, b := int(toNum(arg(0))), len(r)
			if len(args) > 1 {
				b = int(toNum(arg(1)))
			}
			a, b = clampIdx(a, len(r)), clampIdx(b, len(r))
			if a > b {
				return "", nil
			}
			return string(r[a:b]), nil
		case "charCodeAt":
			r := []rune(x)
			i := int(toNum(arg(0)))
			if i >= 0 && i < len(r) {
				return float64(r[i]), nil
			}
			return math.NaN(), nil
		}
	case []any:
		fn, _ := arg(0).(*arrow)
		apply := func(v any) (any, error) {
			if fn == nil {
				return nil, fmt.Errorf("%s needs a function", n.name)
			}
			locals := map[string]any{fn.param: v}
			for k, w := range e.locals {
				if k != fn.param {
					locals[k] = w
				}
			}
			return fn.body.eval(&env{obj: e.obj, vars: e.vars, locals: locals})
		}
		switch n.name {
		case "filter":
			var out []any
			for _, v := range x {
				ok, err := apply(v)
				if err != nil {
					return nil, err
				}
				if truthy(ok) {
					out = append(out, v)
				}
			}
			if out == nil {
				out = []any{}
			}
			return out, nil
		case "findIndex":
			for i, v := range x {
				ok, err := apply(v)
				if err != nil {
					return nil, err
				}
				if truthy(ok) {
					return float64(i), nil
				}
			}
			return float64(-1), nil
		case "some", "every":
			for _, v := range x {
				ok, err := apply(v)
				if err != nil {
					return nil, err
				}
				if truthy(ok) == (n.name == "some") {
					return n.name == "some", nil
				}
			}
			return n.name == "every", nil
		case "slice":
			a, b := int(toNum(arg(0))), len(x)
			if len(args) > 1 {
				b = int(toNum(arg(1)))
			}
			a, b = clampIdx(a, len(x)), clampIdx(b, len(x))
			if a > b {
				return []any{}, nil
			}
			return append([]any{}, x[a:b]...), nil
		case "indexOf", "includes", "contains":
			for i, v := range x {
				if looseEq(v, arg(0)) {
					if n.name == "indexOf" {
						return float64(i), nil
					}
					return true, nil
				}
			}
			if n.name == "indexOf" {
				return float64(-1), nil
			}
			return false, nil
		case "join", "toString":
			sep := ","
			if n.name == "join" && len(args) > 0 {
				sep = toStr(arg(0))
			}
			var ss []string
			for _, v := range x {
				ss = append(ss, toStr(v))
			}
			return strings.Join(ss, sep), nil
		}
	case nil:
		return nil, fmt.Errorf("method %s called on null", n.name)
	}
	return nil, fmt.Errorf("method %s of %T", n.name, recv)
}

func clampIdx(i, n int) int {
	if i < 0 {
		i += n
	}
	return max(0, min(i, n))
}

// JavaScript's loose equality, as far as these values need it.
func looseEq(a, b any) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	switch x := a.(type) {
	case string:
		switch y := b.(type) {
		case string:
			return x == y
		case float64, bool:
			return toNum(x) == toNum(y)
		}
	case float64:
		return x == toNum(b)
	case bool:
		if y, ok := b.(bool); ok {
			return x == y
		}
		return toNum(x) == toNum(b)
	}
	return false
}

func truthy(v any) bool {
	switch x := v.(type) {
	case nil:
		return false
	case bool:
		return x
	case float64:
		return x != 0 && !math.IsNaN(x)
	case string:
		return x != ""
	}
	return true
}

func toNum(v any) float64 {
	switch x := v.(type) {
	case nil:
		return 0
	case bool:
		if x {
			return 1
		}
		return 0
	case float64:
		return x
	case string:
		s := strings.TrimSpace(x)
		if s == "" {
			return 0
		}
		f, err := strconv.ParseFloat(s, 64)
		if err != nil {
			return math.NaN()
		}
		return f
	}
	return math.NaN()
}

func toInt(v any) int32 {
	f := toNum(v)
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return 0
	}
	return int32(int64(f))
}

func toStr(v any) string {
	switch x := v.(type) {
	case nil:
		return "null"
	case bool:
		return strconv.FormatBool(x)
	case float64:
		if x == math.Trunc(x) && math.Abs(x) < 1e15 {
			return strconv.FormatInt(int64(x), 10)
		}
		return strconv.FormatFloat(x, 'g', -1, 64)
	case string:
		return x
	case []any:
		var ss []string
		for _, e := range x {
			ss = append(ss, toStr(e))
		}
		return strings.Join(ss, ",")
	}
	return fmt.Sprint(v)
}
