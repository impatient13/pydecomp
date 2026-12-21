package main

import (
	"fmt"
	"math/big"
	"sort"
	"strings"
)

type failure struct{ msg string }

func fail(msg string) { panic(&failure{msg}) }

type Ins struct {
	Off, Arg, Nxt, Tgt int
	Op                 string
}

var jmpFwd = map[string]bool{"JUMP_FORWARD": true, "FOR_ITER": true, "SEND": true, "POP_JUMP_IF_FALSE": true, "POP_JUMP_IF_TRUE": true, "POP_JUMP_IF_NONE": true, "POP_JUMP_IF_NOT_NONE": true}
var jmpBwd = map[string]bool{"JUMP_BACKWARD": true, "JUMP_BACKWARD_NO_INTERRUPT": true}
var condJ = map[string]bool{"POP_JUMP_IF_FALSE": true, "POP_JUMP_IF_TRUE": true, "POP_JUMP_IF_NONE": true, "POP_JUMP_IF_NOT_NONE": true}
var terms = map[string]bool{"RETURN_VALUE": true, "RETURN_CONST": true, "RAISE_VARARGS": true, "RERAISE": true, "JUMP_FORWARD": true, "JUMP_BACKWARD": true, "JUMP_BACKWARD_NO_INTERRUPT": true}
var storesSimple = map[string]bool{"STORE_FAST": true, "STORE_NAME": true, "STORE_GLOBAL": true, "STORE_DEREF": true}
var pureOps = map[string]bool{}

func init() {
	for _, n := range []string{"LOAD_SMALL_INT", "LOAD_COMMON_CONSTANT", "CALL_KW", "CALL_FUNCTION", "LOAD_FAST", "LOAD_FAST_CHECK", "LOAD_CONST", "LOAD_NAME", "LOAD_GLOBAL", "LOAD_DEREF", "LOAD_ATTR", "LOAD_SUPER_ATTR", "BINARY_OP", "BINARY_SUBSCR", "BINARY_SLICE", "COMPARE_OP", "IS_OP", "CONTAINS_OP", "UNARY_NOT", "UNARY_NEGATIVE", "UNARY_INVERT", "CALL", "KW_NAMES", "PUSH_NULL", "BUILD_LIST", "BUILD_TUPLE", "BUILD_SET", "BUILD_MAP", "BUILD_CONST_KEY_MAP", "BUILD_STRING", "BUILD_SLICE", "FORMAT_VALUE", "COPY", "SWAP", "LIST_EXTEND", "LIST_APPEND", "SET_UPDATE", "DICT_UPDATE", "DICT_MERGE", "CALL_FUNCTION_EX", "CALL_INTRINSIC_1", "LOAD_CLASSDEREF", "LOAD_CLOSURE", "CHAIN_LINK"} {
		pureOps[n] = true
	}
}

var oldOperators = map[string]int{"ADD": 0, "AND": 1, "FLOOR_DIVIDE": 2, "LSHIFT": 3, "MATRIX_MULTIPLY": 4, "MULTIPLY": 5, "MODULO": 6, "OR": 7, "POWER": 8, "RSHIFT": 9, "SUBTRACT": 10, "TRUE_DIVIDE": 11, "DIVIDE": 11, "XOR": 12}

func decodeIns(co *Code) []*Ins {
	v, code := co.Version, co.Code
	table := opcodes[v]
	var ins []*Ins
	unit := 1
	if v >= 310 {
		unit = 2
	}
	for i := 0; i < len(code); {
		off, arg := i, 0
		var op string
		for {
			if i >= len(code) {
				fail("Truncated EXTENDED_ARG")
			}
			id := code[i]
			i++
			op = table[id]
			if op == "" {
				op = fmt.Sprintf("OP_%d", id)
			}
			if v >= 306 {
				if i >= len(code) {
					fail("Truncated instruction")
				}
				arg = arg<<8 | int(code[i])
				i++
			} else if id >= 90 {
				if i+2 > len(code) {
					fail("Truncated argument")
				}
				arg = arg<<16 | int(code[i]) | int(code[i+1])<<8
				i += 2
			}
			if arg < 0 || arg > 0x7fffffff {
				fail("Invalid argument")
			}
			if op != "EXTENDED_ARG" {
				break
			}
		}
		if op == "CACHE" {
			continue
		}
		if v >= 311 {
			for i+1 < len(code) && code[i] == 0 {
				i += 2
			}
		}
		target := -1
		if strings.HasPrefix(op, "POP_JUMP_BACKWARD_") {
			target = i - unit*arg
			op = strings.Replace(op, "BACKWARD_", "", 1)
		} else if strings.HasPrefix(op, "POP_JUMP_FORWARD_") {
			op = strings.Replace(op, "FORWARD_", "", 1)
		} else if op == "JUMP_ABSOLUTE" || v < 311 && condJ[op] {
			target = unit * arg

			if v < 203 && target+3 < len(code) && table[code[target]] == "SET_LINENO" && table[code[target+3]] == "FOR_ITER" {
				target += 3
			}
			if op == "JUMP_ABSOLUTE" {
				op = "JUMP_FORWARD"
				if target <= off {
					op = "JUMP_BACKWARD"
				}
			}
		}
		if target == -1 {
			if jmpFwd[op] {
				target = i + unit*arg
			} else if jmpBwd[op] {
				target = i - unit*arg
			}
		}
		switch op {
		case "NOT_TAKEN":
			continue
		case "TO_BOOL":
			if i+1 < len(code) && condJ[table[code[i]]] {
				op = table[code[i]]
				arg = int(code[i+1])
				i += 2
				for i+1 < len(code) && code[i] == 0 {
					i += 2
				}
				target = i + unit*arg
			} else {
				op = "NOP"
			}
		case "SET_LINENO", "PRECALL", "SETUP_LOOP", "POP_BLOCK":
			op = "NOP"
		case "LOAD_FAST_BORROW":
			op = "LOAD_FAST"
		case "IMPORT_NAME":
			if v >= 315 {
				arg >>= 2
			}
		case "LOAD_ATTR":
			if v < 312 {
				arg *= 2
			}
		case "LOAD_METHOD":
			op = "LOAD_ATTR"
			arg = arg*2 + 1
		case "LOAD_GLOBAL":
			if v < 311 {
				arg *= 2
			}
		case "LOAD_DEREF", "STORE_DEREF", "DELETE_DEREF", "LOAD_CLOSURE", "LOAD_CLASSDEREF":
			arg += co.DerefBase
		case "COMPARE_OP":
			if v >= 313 {
				arg = (arg >> 5) << 4
			} else if v < 312 {
				if arg < 6 {
					arg <<= 4
				} else if arg < 8 {
					op = "CONTAINS_OP"
					arg -= 6
				} else if arg < 10 {
					op = "IS_OP"
					arg -= 8
				} else {
					op = "OLD_COMPARE"
				}
			}
		case "BINARY_OP":
			if arg == 26 {
				op = "BINARY_SUBSCR"
			}
		case "FORMAT_SIMPLE":
			op = "FORMAT_VALUE"
			arg = 0
		case "FORMAT_WITH_SPEC":
			op = "FORMAT_VALUE"
			arg = 4
		case "CALL_METHOD":
			op = "CALL"
		case "CALL_FUNCTION_KW":
			if v >= 306 {
				op = "CALL_KW"
			}
		case "DUP_TOP":
			op = "COPY"
			arg = 1
		case "ROT_TWO":
			op = "SWAP"
			arg = 2
		case "LOAD_FAST_LOAD_FAST", "LOAD_FAST_BORROW_LOAD_FAST_BORROW", "STORE_FAST_STORE_FAST", "STORE_FAST_LOAD_FAST":
			first := "LOAD_FAST"
			if strings.HasPrefix(op, "STORE") {
				first = "STORE_FAST"
			}
			ins = append(ins, &Ins{Off: off, Op: first, Arg: arg >> 4, Nxt: off + 1, Tgt: -1})
			off++
			arg &= 15
			if op == "STORE_FAST_STORE_FAST" {
				op = "STORE_FAST"
			} else {
				op = "LOAD_FAST"
			}
		case "SET_FUNCTION_ATTRIBUTE":
			if len(ins) > 0 && ins[len(ins)-1].Op == "MAKE_FUNCTION" && arg < 16 {
				last := ins[len(ins)-1]
				last.Arg |= arg
				last.Nxt = i
				continue
			}
		default:
			if kind, name, ok := strings.Cut(op, "_"); ok && (kind == "BINARY" || kind == "INPLACE") {
				if idx, found := oldOperators[name]; found {
					op = "BINARY_OP"
					arg = idx
					if kind == "INPLACE" {
						arg += 13
					}
				}
			}
		}
		ins = append(ins, &Ins{Off: off, Op: op, Arg: arg, Nxt: i, Tgt: target})
	}
	return ins
}

func normalizeChains(ins []*Ins) []*Ins {
	oi := map[int]int{}
	for k, x := range ins {
		oi[x.Off] = k
	}
	n := len(ins)
	dead := map[int]bool{}
	var out []*Ins
	k := 0
	for k < n {
		x := ins[k]
		if x.Op == "SWAP" && x.Arg == 2 && k+4 < n && ins[k+1].Op == "COPY" && ins[k+1].Arg == 2 && ins[k+2].Op == "COMPARE_OP" {
			cmp := ins[k+2]
			var l1, used int
			if ins[k+3].Op == "POP_JUMP_IF_FALSE" {
				l1, used = ins[k+3].Tgt, 4
			} else if ins[k+3].Op == "COPY" && ins[k+3].Arg == 1 && ins[k+4].Op == "POP_JUMP_IF_FALSE" && k+5 < n && ins[k+5].Op == "POP_TOP" {
				l1, used = ins[k+4].Tgt, 6
			} else {
				out = append(out, x)
				k++
				continue
			}
			link := &Ins{Off: x.Off, Op: "CHAIN_LINK", Arg: cmp.Arg, Nxt: ins[k+used-1].Nxt, Tgt: -1}
			out = append(out, link)
			if s, ok := oi[l1]; ok && !dead[s] {
				e := s
				if e+1 < n && ins[e].Op == "SWAP" && ins[e+1].Op == "POP_TOP" && s > 0 && (ins[s-1].Op == "JUMP_FORWARD" || ins[s-1].Op == "RETURN_VALUE") {
					dead[e] = true
					dead[e+1] = true
				} else {
					for e < n && !terms[ins[e].Op] {
						e++
					}
					for q := s; q <= e && q < n; q++ {
						dead[q] = true
					}
				}
			}
			k += used
			continue
		}
		out = append(out, x)
		k++
	}
	deadOff := map[int]bool{}
	for q := range dead {
		deadOff[ins[q].Off] = true
	}
	var final []*Ins
	for _, x := range out {
		if !deadOff[x.Off] {
			final = append(final, x)
		}
	}
	var res []*Ins
	for q, x := range final {
		if x.Op == "JUMP_FORWARD" && q+1 < len(final) {
			nxtOff := final[q+1].Off
			if x.Tgt == nxtOff {
				continue
			}
			if x.Tgt > nxtOff {
				gap := false
				for d := range deadOff {
					if d >= x.Nxt && d < x.Tgt {
						gap = true
					}
				}
				between := false
				for _, y := range final {
					if y.Off >= x.Nxt && y.Off < x.Tgt {
						between = true
					}
				}
				if !between && gap {
					continue
				}
			}
		}
		res = append(res, x)
	}
	return res
}

type excEntry struct {
	Start, End, Target, Depth int
	Lasti                     bool
}

func parseExcTable(tb []byte) []excEntry {
	var res []excEntry
	i := 0
	varint := func() int {
		if i >= len(tb) {
			return 0
		}
		b := int(tb[i])
		i++
		v := b & 63
		for b&64 != 0 && i < len(tb) {
			b = int(tb[i])
			i++
			v = (v << 6) | (b & 63)
		}
		return v
	}
	for i < len(tb) {
		start := varint()
		ln := varint()
		target := varint()
		dl := varint()
		res = append(res, excEntry{start * 2, (start + ln) * 2, target * 2, dl >> 1, dl&1 == 1})
	}
	return res
}

type E struct {
	S      string
	P      int
	K      string
	Items  []string
	Code   *Code
	Defs   *E
	KwDefs *E
	Ann    *E
	Dup    *E
	Chain  []string
	Op     string
	OpI    int
	Left   *E
	Right  *E
	Coll   *Coll
	Idx    int
	Val    any
	Fresh  bool
	Pairs  [][2]string

	ImpMod     string
	ImpHasFrom bool
	ImpLevel   int

	ClsName  string
	ClsBases []string

	Tgt    string
	TgtSet bool
}

func newE(s string, p int, k string) *E { return &E{S: s, P: p, K: k} }

func par(e *E, minp int) string {
	if e.P < minp {
		return "(" + e.S + ")"
	}
	return e.S
}

var binOps = map[int]string{0: "+", 1: "&", 2: "//", 3: "<<", 4: "@", 5: "*", 6: "%", 7: "|", 8: "**", 9: ">>", 10: "-", 11: "/", 12: "^"}
var binPrec = map[string]int{"+": 10, "-": 10, "*": 11, "/": 11, "//": 11, "%": 11, "@": 11, "<<": 9, ">>": 9, "&": 8, "^": 7, "|": 6, "**": 13}
var cmps = []string{"<", "<=", "==", "!=", ">", ">="}

func constExpr(v any) *E {
	if c, ok := v.(*Code); ok {
		e := newE("<code>", 15, "code")
		e.Code = c
		return e
	}
	r := pyRepr(v)
	p := 15
	switch v.(type) {
	case int64, float64, complex128, *big.Int:
		if strings.HasPrefix(r, "-") {
			p = 12
		}
	}
	e := newE(r, p, "const")
	e.Val = v
	return e
}

func mkList(kind string, items []string) *E {
	e := newE("", 15, kind)
	e.Items = items
	refresh(e)
	return e
}

func refresh(e *E) {
	switch e.K {
	case "list":
		e.S = "[" + strings.Join(e.Items, ", ") + "]"
	case "tuple":
		e.S = "(" + strings.Join(e.Items, ", ")
		if len(e.Items) == 1 {
			e.S += ","
		}
		e.S += ")"
	case "set":
		if len(e.Items) == 0 {
			e.S = "set()"
		} else {
			e.S = "{" + strings.Join(e.Items, ", ") + "}"
		}
	case "dict":
		e.S = "{" + strings.Join(e.Items, ", ") + "}"
	}
}

func indentLines(lines []string, n int) []string {
	pad := strings.Repeat("    ", n)
	res := make([]string, len(lines))
	for i, l := range lines {
		res[i] = pad + l
	}
	return res
}

type Stack struct{ a []*E }

func (s *Stack) push(e *E) { s.a = append(s.a, e) }
func (s *Stack) pop() *E {
	if len(s.a) == 0 {
		fail("Empty stack")
	}
	e := s.a[len(s.a)-1]
	s.a = s.a[:len(s.a)-1]
	return e
}
func (s *Stack) n() int { return len(s.a) }
func (s *Stack) at(k int) *E {
	if k < 1 || k > len(s.a) {
		fail("Invalid stack index")
	}
	return s.a[len(s.a)-k]
}
func (s *Stack) copyS() *Stack {
	return &Stack{a: append([]*E(nil), s.a...)}
}

type Coll struct {
	n       int
	value   *E
	star    int
	targets []string
	filled  int
}

type genClause struct {
	target string
	iter   *E
	ifs    []string
}

type Comp struct {
	gens    []*genClause
	elt     *E
	eltK    *E
	eltV    *E
	kind    string
	builder *E
}

type loopCtx struct{ hdr, exit int }

type whileInfo struct {
	kind    string
	h, b, m int
}

type stmt = []string

type Dec struct {
	depth, steps int
	co           *Code
	mode         string
	ins          []*Ins
	oi           map[int]int
	exc          []excEntry
	lpn          []string
	kwnames      []string
	gl, nl       []string
	endMain      int
	doneHdr      map[int]bool
	genexp       bool
	copies       []*E
	skipset      map[int]bool
	consumed     map[int]bool
	used         map[int]bool
	excStart     map[int]excEntry
	whiles       map[int]whileInfo
}

var decStats = struct{ ok, bad int }{}

func newDec(co *Code, mode string) *Dec {
	s := &Dec{co: co, mode: mode}
	s.ins = normalizeChains(decodeIns(co))
	if co.Version >= 314 {
		ins := s.ins
		var out []*Ins
		for i := 0; i < len(ins); i++ {
			n := ins[i]

			if mode == "class" && i+1 < len(ins) {
				next := ins[i+1]
				if next.Op == "STORE_NAME" {
					switch s.name(next.Arg) {
					case "__firstlineno__", "__static_attributes__", "__classdictcell__":
						i++
						continue
					}
				}
				if n.Op == "LOAD_LOCALS" && next.Op == "STORE_DEREF" {
					i++
					continue
				}
				if n.Op == "LOAD_FAST" && next.Op == "COPY" && i+2 < len(ins) && ins[i+2].Op == "STORE_NAME" && s.name(ins[i+2].Arg) == "__classcell__" {
					break
				}
			}

			if n.Op == "COPY" && i+4 < len(ins) && ins[i+1].Op == "LOAD_COMMON_CONSTANT" && ins[i+2].Op == "IS_OP" && ins[i+3].Op == "POP_JUMP_IF_FALSE" && ins[i+4].Op == "POP_TOP" {
				for j := i + 5; j < len(ins); j++ {
					if ins[j].Off == ins[i+3].Tgt && ins[j].Op == "PUSH_NULL" {
						i = j
						n = ins[j]
						break
					}
				}
			}

			if n.Op == "COPY" && i+5 < len(ins) && ins[i+1].Op == "LOAD_SPECIAL" && ins[i+1].Arg == 1 && ins[i+4].Op == "LOAD_SPECIAL" && ins[i+5].Op == "CALL" {
				n.Op = "BEFORE_WITH"
				i += 5
				n.Nxt = ins[i].Nxt
			}
			out = append(out, n)
		}
		s.ins = out
	}
	s.oi = map[int]int{}
	for k, x := range s.ins {
		s.oi[x.Off] = k
	}
	s.oi[len(co.Code)] = len(s.ins)
	if co.Version >= 313 {
		for k, x := range s.ins {
			if condJ[x.Op] {
				for off := x.Off + 2; off < x.Nxt; off += 2 {
					s.oi[off] = k
				}
			}
		}
	}
	s.exc = parseExcTable(co.ExcTable)
	s.lpn = co.LocalsPlus
	s.endMain = len(s.ins)
	for _, e := range s.exc {
		if t, ok := s.oi[e.Target]; ok && t < s.endMain {
			s.endMain = t
		}
	}
	for _, e := range s.exc {
		if t, ok := s.oi[e.Target]; co.Version >= 314 && ok && t > s.endMain && t < len(s.ins) && s.ins[t].Op == "PUSH_EXC_INFO" {
			for j := t + 1; j < len(s.ins) && s.ins[j].Op != "RERAISE"; j++ {
				if s.ins[j].Op == "JUMP_FORWARD" && s.ins[j].Tgt > s.ins[t].Off {
					s.endMain = len(s.ins)
					break
				}
			}
		}
	}
	s.doneHdr = map[int]bool{}
	s.skipset = map[int]bool{}
	s.consumed = map[int]bool{}
	s.used = map[int]bool{}
	s.excStart = map[int]excEntry{}
	for _, e := range s.exc {
		s.excStart[e.Start] = e
	}
	s.whiles = map[int]whileInfo{}
	s.findWhiles()
	return s
}

func (s *Dec) name(n int) string {
	if n < 0 || n >= len(s.co.Names) {
		fail("Invalid name")
	}
	return s.co.Names[n]
}
func (s *Dec) fast(n int) string {
	if n < 0 || n >= len(s.lpn) {
		fail("Invalid local")
	}
	return s.lpn[n]
}
func (s *Dec) tidx(n *Ins) int {
	t, ok := s.oi[n.Tgt]
	if !ok {
		fail(fmt.Sprintf("Invalid jump target %d", n.Tgt))
	}
	return t
}
func (s *Dec) constAt(n int) any {
	if n < 0 || n >= len(s.co.Consts) {
		fail("Invalid constant")
	}
	return s.co.Consts[n]
}

func sameIns(x, y *Ins) bool {
	if x.Op != y.Op {
		return false
	}
	if x.Arg != y.Arg && !condJ[x.Op] {
		return false
	}
	return true
}

func (s *Dec) findWhiles() {
	ins := s.ins
	type reg struct{ fs, h, b, m int }
	var regs []reg
	for b := 0; b < len(ins); b++ {
		x := ins[b]
		if !jmpBwd[x.Op] || b >= s.endMain || (b > 0 && ins[b-1].Op == "POP_EXCEPT") {
			continue
		}
		h, ok := s.oi[x.Tgt]
		if !ok || h >= len(ins) {
			continue
		}
		if ins[h].Op == "FOR_ITER" {
			continue
		}
		if b-1 > h && h >= 1 && condJ[ins[b-1].Op] && condJ[ins[h-1].Op] {
			t1, ok1 := s.oi[ins[b-1].Tgt]
			t2, ok2 := s.oi[ins[h-1].Tgt]
			if !ok1 || !ok2 || t1 != b+1 || t2 < b+1 {
				continue
			}
			m := 0
			for {
				p := h - 1 - m
				q := b - 1 - m
				if p < 0 || q <= h {
					break
				}
				a1, a2 := ins[p], ins[q]
				okop := pureOps[a1.Op] || condJ[a1.Op] || (storesSimple[a1.Op] && p > 0 && ins[p-1].Op == "COPY")
				if !okop || !sameIns(a1, a2) {
					break
				}
				m++
			}
			if m == 0 {
				continue
			}
			regs = append(regs, reg{h - m, h, b, m})
		}
	}
	taken := map[int]bool{}
	for _, r := range regs {
		s.whiles[r.fs] = whileInfo{"cond", r.h, r.b, r.m}
		taken[r.fs] = true
	}
	for b := 0; b < len(ins); b++ {
		x := ins[b]
		if !jmpBwd[x.Op] || b >= s.endMain || (b > 0 && ins[b-1].Op == "POP_EXCEPT") {
			continue
		}
		h, ok := s.oi[x.Tgt]
		if !ok || h >= len(ins) || ins[h].Op == "FOR_ITER" || taken[h] {
			continue
		}
		belongs := false
		for fs0, w := range s.whiles {
			if w.kind == "cond" && (h == fs0 || h == w.h) {
				belongs = true
			}
		}
		if belongs {
			continue
		}
		if w, ok := s.whiles[h]; ok {
			if b > w.b {
				s.whiles[h] = whileInfo{"true", h, b, 0}
			}
			continue
		}
		s.whiles[h] = whileInfo{"true", h, b, 0}
	}
}

func unquoteName(s string) string {
	if len(s) >= 2 && (s[0] == '\'' || s[0] == '"') {
		return s[1 : len(s)-1]
	}
	return s
}

func (s *Dec) subs(k *E) string {
	if sl, ok := k.Val.(pySlice); ok && len(sl) == 3 {
		parts := make([]string, 3)
		for i, v := range sl {
			if _, none := v.(pyNone); !none {
				parts[i] = pyRepr(v)
			}
		}
		if parts[2] == "" {
			parts = parts[:2]
		}
		return strings.Join(parts, ":")
	}
	if k.K == "tuple" && len(k.Items) > 0 {
		r := strings.Join(k.Items, ", ")
		if len(k.Items) == 1 {
			r += ","
		}
		return r
	}
	return k.S
}

func (s *Dec) sliceS(b, e, c *E) string {
	f := func(x *E) string {
		if x == nil || x.S == "None" {
			return ""
		}
		return x.S
	}
	r := f(b) + ":" + f(e)
	if c != nil && c.S != "None" {
		r += ":" + c.S
	}
	return r
}

func (s *Dec) fstring(parts []*E) *E {
	var b strings.Builder
	for _, p := range parts {
		if str, ok := p.Val.(string); ok && p.K == "const" {
			r := strings.NewReplacer("\\", "\\\\", "{", "{{", "}", "}}", "\n", "\\n", "\r", "\\r", "\t", "\\t", "'", "\\'")
			b.WriteString(r.Replace(str))
		} else if p.K == "fv" {
			b.WriteString(s.fvS(p))
		} else {
			fail("Invalid f-string item")
		}
	}
	return newE("f'"+b.String()+"'", 15, "fstr")
}

func (s *Dec) fvS(p *E) string {
	x := p.Left.S
	if strings.HasPrefix(x, "{") {
		x = " " + x
	}
	r := "{" + x
	switch p.OpI {
	case 1:
		r += "!s"
	case 2:
		r += "!r"
	case 3:
		r += "!a"
	}
	if p.Right != nil {
		sp := p.Right
		if str, ok := sp.Val.(string); ok && sp.K == "const" {
			r += ":" + str
		} else if sp.K == "fstr" {
			r += ":" + sp.S[2:len(sp.S)-1]
		} else {
			fail("format spec")
		}
	}
	return r + "}"
}

func (s *Dec) tryStep(n *Ins, st *Stack) (ok bool) {
	saved := s.kwnames
	defer func() {
		if r := recover(); r != nil {
			s.kwnames = saved
			ok = false
		}
	}()
	return s.exprStep(n, st)
}

func (s *Dec) exprStep(n *Ins, st *Stack) bool {
	op, a := n.Op, n.Arg
	switch op {
	case "NOP", "RESUME", "MAKE_CELL", "COPY_FREE_VARS":
		return true
	case "RETURN_GENERATOR":
		st.push(newE("", 15, "marker"))
		return true
	case "LOAD_CONST":
		st.push(constExpr(s.constAt(a)))
		return true
	case "LOAD_FAST", "LOAD_FAST_CHECK", "LOAD_DEREF", "LOAD_CLASSDEREF":
		st.push(newE(s.fast(a), 15, "expr"))
		return true
	case "LOAD_FAST_AND_CLEAR":
		st.push(newE(s.fast(a), 15, "saved"))
		return true
	case "LOAD_CLOSURE":
		st.push(newE(s.fast(a), 15, "closure"))
		return true
	case "LOAD_NAME":
		st.push(newE(s.name(a), 15, "expr"))
		return true
	case "LOAD_GLOBAL":
		if a&1 != 0 {
			st.push(newE("", 15, "null"))
		}
		st.push(newE(s.name(a>>1), 15, "expr"))
		return true
	case "LOAD_SMALL_INT":
		st.push(constExpr(int64(a)))
		return true
	case "LOAD_COMMON_CONSTANT":
		common := []string{"AssertionError", "NotImplementedError", "tuple", "all", "any", "list", "set"}
		if a < len(common) {
			st.push(newE(common[a], 15, "expr"))
		} else {
			st.push(constExpr([]any{pyNone{}, "", true, false, int64(-1)}[a-7]))
		}
		return true
	case "CONVERT_VALUE":
		val := st.pop()
		val.OpI = a
		st.push(val)
		return true
	case "PUSH_NULL":
		if s.co.Version >= 314 && s.oi[n.Off]+1 < len(s.ins) && s.ins[s.oi[n.Off]+1].Op == "CALL_FUNCTION_EX" {
			st.push(newE("", 15, "null"))
			return true
		}
		if s.co.Version >= 313 {
			f := st.pop()
			st.push(newE("", 15, "null"))
			st.push(f)
			return true
		}
		st.push(newE("", 15, "null"))
		return true
	case "LOAD_BUILD_CLASS":
		st.push(newE("__build_class__", 15, "buildclass"))
		return true
	case "LOAD_ASSERTION_ERROR":
		st.push(newE("AssertionError", 15, "asserterr"))
		return true
	case "LOAD_ATTR":
		o := st.pop()
		nm := s.name(a >> 1)
		if a&1 != 0 {
			st.push(newE("", 15, "null"))
		}
		st.push(newE(par(o, 15)+"."+nm, 15, "expr"))
		return true
	case "LOAD_SUPER_ATTR":
		sl := st.pop()
		cl := st.pop()
		st.pop()
		nm := s.name(a >> 2)
		if a&1 != 0 {
			st.push(newE("", 15, "null"))
		}
		if a&2 != 0 {
			st.push(newE("super("+cl.S+", "+sl.S+")."+nm, 15, "expr"))
		} else {
			st.push(newE("super()."+nm, 15, "expr"))
		}
		return true
	case "BINARY_OP":
		r := st.pop()
		l := st.pop()
		if a >= 13 {
			o, ok := binOps[a-13]
			if !ok {
				fail("Unknown binary operator")
			}
			e := newE("("+l.S+" "+o+"= "+r.S+")", 0, "inplace")
			e.Left, e.Right, e.Op = l, r, o
			st.push(e)
			return true
		}
		o, ok := binOps[a]
		if !ok {
			fail("Unknown binary operator")
		}
		p := binPrec[o]
		var ls, rs string
		if o == "**" {
			ls, rs = par(l, p+1), par(r, p)
		} else {
			ls, rs = par(l, p), par(r, p+1)
		}
		st.push(newE(ls+" "+o+" "+rs, p, "expr"))
		return true
	case "UNARY_NEGATIVE", "UNARY_INVERT", "UNARY_NOT":
		x := st.pop()
		if op == "UNARY_NOT" {
			e := newE("not "+par(x, 4), 4, "not")
			e.Left = x
			st.push(e)
		} else if op == "UNARY_NEGATIVE" {
			st.push(newE("-"+par(x, 12), 12, "expr"))
		} else {
			st.push(newE("~"+par(x, 12), 12, "expr"))
		}
		return true
	case "CHAIN_LINK":
		r := st.pop()
		l := st.pop()
		var parts []string
		if l.K == "chain" {
			parts = append(parts, l.Items...)
		} else {
			parts = append(parts, par(l, 6))
		}
		parts = append(parts, cmps[(a>>4)%len(cmps)], par(r, 6))
		e := newE(strings.Join(parts, " "), 5, "chain")
		e.Items = parts
		st.push(e)
		return true
	case "COMPARE_OP":
		r := st.pop()
		l := st.pop()
		c := cmps[(a>>4)%len(cmps)]
		if l.K == "chain" {
			parts := append(append([]string(nil), l.Items...), c, par(r, 6))
			st.push(newE(strings.Join(parts, " "), 5, "expr"))
			return true
		}
		st.push(newE(par(l, 6)+" "+c+" "+par(r, 6), 5, "expr"))
		return true
	case "IS_OP":
		r := st.pop()
		l := st.pop()
		w := " is "
		if a != 0 {
			w = " is not "
		}
		st.push(newE(par(l, 6)+w+par(r, 6), 5, "expr"))
		return true
	case "CONTAINS_OP":
		r := st.pop()
		l := st.pop()
		w := " in "
		if a != 0 {
			w = " not in "
		}
		st.push(newE(par(l, 6)+w+par(r, 6), 5, "expr"))
		return true
	case "BINARY_SUBSCR":
		k := st.pop()
		o := st.pop()
		st.push(newE(par(o, 15)+"["+s.subs(k)+"]", 15, "expr"))
		return true
	case "BINARY_SLICE":
		e := st.pop()
		b := st.pop()
		o := st.pop()
		st.push(newE(par(o, 15)+"["+s.sliceS(b, e, nil)+"]", 15, "expr"))
		return true
	case "BUILD_SLICE":
		var c *E
		if a == 3 {
			c = st.pop()
		}
		e := st.pop()
		b := st.pop()
		st.push(newE(s.sliceS(b, e, c), 15, "slice"))
		return true
	case "BUILD_LIST", "BUILD_TUPLE", "BUILD_SET":
		items := make([]string, a)
		for i := a - 1; i >= 0; i-- {
			items[i] = st.pop().S
		}
		k := map[string]string{"BUILD_LIST": "list", "BUILD_TUPLE": "tuple", "BUILD_SET": "set"}[op]
		x := mkList(k, items)
		x.Fresh = a == 0
		st.push(x)
		return true
	case "BUILD_MAP":
		items := make([]string, a)
		prs := make([][2]string, a)
		for i := a - 1; i >= 0; i-- {
			v := st.pop()
			k := st.pop()
			items[i] = k.S + ": " + v.S
			prs[i] = [2]string{k.S, v.S}
		}
		x := mkList("dict", items)
		x.Fresh = a == 0
		x.Pairs = prs
		st.push(x)
		return true
	case "BUILD_CONST_KEY_MAP":
		kt := st.pop()
		ks, ok := kt.Val.([]any)
		if !ok || len(ks) != a {
			fail("Invalid dict keys")
		}
		vals := make([]string, a)
		for i := a - 1; i >= 0; i-- {
			vals[i] = st.pop().S
		}
		items := make([]string, a)
		prs := make([][2]string, a)
		for i := range ks {
			items[i] = pyRepr(ks[i]) + ": " + vals[i]
			prs[i] = [2]string{pyRepr(ks[i]), vals[i]}
		}
		x := mkList("dict", items)
		x.Pairs = prs
		st.push(x)
		return true
	case "LIST_EXTEND", "SET_UPDATE":
		v := st.pop()
		t := st.at(a)
		t.Items = append(t.Items, "*"+par(v, 6))
		refresh(t)
		return true
	case "DICT_UPDATE", "DICT_MERGE":
		v := st.pop()
		t := st.at(a)
		t.Items = append(t.Items, "**"+par(v, 6))
		refresh(t)
		return true
	case "LIST_APPEND", "SET_ADD", "MAP_ADD":
		return false
	case "CALL_INTRINSIC_1":
		x := st.pop()
		if a == 6 {
			if x.K != "list" {
				fail("list_to_tuple")
			}
			st.push(mkList("tuple", x.Items))
			return true
		}
		if a == 5 {
			st.push(newE("+"+par(x, 12), 12, "expr"))
			return true
		}
		fail(fmt.Sprintf("Unsupported intrinsic %d", a))
	case "FORMAT_VALUE":
		var spec *E
		if a&4 != 0 {
			spec = st.pop()
		}
		v := st.pop()
		e := newE("", 15, "fv")
		e.Left, e.Right, e.OpI = v, spec, a&3
		if s.co.Version >= 313 && v.OpI != 0 {
			e.OpI = v.OpI
		}
		e.S = s.fstring([]*E{e}).S
		st.push(e)
		return true
	case "BUILD_STRING":
		parts := make([]*E, a)
		for i := a - 1; i >= 0; i-- {
			parts[i] = st.pop()
		}
		st.push(s.fstring(parts))
		return true
	case "GET_ITER":
		x := st.pop()
		e := newE(x.S, x.P, "iter")
		e.Left = x
		st.push(e)
		return true
	case "KW_NAMES":
		t, ok := s.constAt(a).([]any)
		if !ok {
			fail("kwnames")
		}
		s.kwnames = make([]string, len(t))
		for i, x := range t {
			s.kwnames[i] = asString(x)
		}
		return true
	case "CALL_FUNCTION", "CALL_KW", "CALL":
		if op == "CALL_KW" {
			keys, ok := st.pop().Val.([]any)
			if !ok {
				fail("Invalid keyword names")
			}
			for _, key := range keys {
				s.kwnames = append(s.kwnames, asString(key))
			}
		}
		if op == "CALL_FUNCTION" && s.co.Version < 306 && a >= 256 {
			fail("Legacy keyword call")
		}
		if s.co.Version < 311 && op != "CALL" {
			idx := st.n() - a - 1
			if idx < 0 {
				fail("Invalid call")
			}
			st.a = append(st.a, nil)
			copy(st.a[idx+1:], st.a[idx:])
			st.a[idx] = newE("", 15, "null")
		}
		return s.doCall(a, st)
	case "CALL_FUNCTION_EX":
		var kw *E
		if s.co.Version >= 314 {
			kw = st.pop()
			if kw.K == "null" {
				kw = nil
			}
		} else if a&1 != 0 {
			kw = st.pop()
		}
		ar := st.pop()
		f := st.pop()
		if st.n() > 0 && st.at(1).K == "null" {
			st.pop()
		}
		var args []string
		if ar.K == "tuple" || ar.K == "list" {
			args = append(args, ar.Items...)
		} else if t, ok := ar.Val.([]any); ok && ar.K == "const" {
			for _, x := range t {
				args = append(args, pyRepr(x))
			}
		} else {
			args = append(args, "*"+par(ar, 6))
		}
		if kw != nil {
			if kw.K == "dict" && len(kw.Items) == 1 && strings.HasPrefix(kw.Items[0], "**") {
				args = append(args, kw.Items[0])
			} else if kw.K == "dict" {
				args = append(args, "**"+kw.S)
			} else {
				args = append(args, "**"+par(kw, 6))
			}
		}
		st.push(newE(par(f, 15)+"("+strings.Join(args, ", ")+")", 15, "expr"))
		return true
	case "MAKE_FUNCTION":
		if s.co.Version >= 303 && s.co.Version < 311 {
			st.pop()
		}
		if s.co.Version < 306 && a != 0 {
			if a > 255 || a >= st.n() {
				fail("Legacy parameters")
			}
			code := st.pop()
			items := make([]string, a)
			for j := a - 1; j >= 0; j-- {
				items[j] = st.pop().S
			}
			st.push(mkList("tuple", items))
			st.push(code)
			a = 1
		}
		return s.makeFunction(a, st)
	case "COPY":
		k0 := s.oi[n.Off]
		if a == 1 && k0+1 < len(s.ins) && storesSimple[s.ins[k0+1].Op] {
			j := k0
			for j+1 < len(s.ins) && s.ins[j].Op == "COPY" && s.ins[j].Arg == 1 && storesSimple[s.ins[j+1].Op] {
				j += 2
			}
			if j < len(s.ins) && storesSimple[s.ins[j-1].Op] && j-k0 == 2 {
				nxt := s.ins[j].Op
				switch nxt {
				case "STORE_FAST", "STORE_NAME", "STORE_GLOBAL", "STORE_DEREF", "STORE_ATTR", "STORE_SUBSCR", "STORE_SLICE", "UNPACK_SEQUENCE", "LOAD_FAST", "LOAD_NAME", "LOAD_GLOBAL", "LOAD_DEREF", "COPY":
				default:
					stn := s.ins[k0+1]
					var nm string
					if stn.Op == "STORE_NAME" || stn.Op == "STORE_GLOBAL" {
						nm = s.name(stn.Arg)
					} else {
						nm = s.fast(stn.Arg)
					}
					if stn.Op == "STORE_GLOBAL" {
						s.gl = append(s.gl, nm)
					}
					x := st.pop()
					st.push(newE("("+nm+" := "+x.S+")", 15, "walrus"))
					s.skipset[k0+1] = true
					return true
				}
			}
		}
		x := st.at(a)
		d := *x
		d.Dup = x
		d.Chain = nil
		s.copies = append(s.copies, x)
		st.push(&d)
		return true
	case "SWAP":
		if a < 1 || a > st.n() {
			fail(fmt.Sprintf("Invalid SWAP at %d", n.Off))
		}
		l := len(st.a)
		st.a[l-1], st.a[l-a] = st.a[l-a], st.a[l-1]
		return true
	case "IMPORT_NAME":
		fl := st.pop()
		lv := constExpr(int64(0))
		if s.co.Version >= 205 {
			lv = st.pop()
		}
		e := newE("", 15, "import")
		e.ImpMod = s.name(a)
		_, isNone := fl.Val.(pyNone)
		e.ImpHasFrom = !isNone
		if l, ok := lv.Val.(int64); ok && l > 0 {
			e.ImpLevel = int(l)
		}
		st.push(e)
		return true
	case "IMPORT_FROM":
		e := newE(s.name(a), 15, "importfrom")
		e.Left = st.at(1)
		st.push(e)
		return true
	case "YIELD_VALUE":
		v := st.pop()
		if v.S != "None" {
			st.push(newE("(yield "+v.S+")", 15, "yield"))
		} else {
			st.push(newE("(yield)", 15, "yield"))
		}
		return true
	}
	return false
}

func (s *Dec) doCall(a int, st *Stack) bool {
	kwn := s.kwnames
	s.kwnames = nil
	nk := len(kwn)
	if a > st.n() {
		fail("Invalid call")
	}
	args := make([]*E, a)
	for i := a - 1; i >= 0; i-- {
		args[i] = st.pop()
	}
	second := st.pop()
	first := st.pop()
	var f *E
	if first.K == "null" {
		f = second
	} else {
		f = first
		args = append([]*E{second}, args...)
	}
	if nk > len(args) {
		fail("Invalid keyword count")
	}
	pos := args[:len(args)-nk]
	kws := args[len(args)-nk:]
	if f.K == "buildclass" {
		if len(pos) < 2 || pos[0].K != "func" {
			fail("Invalid class definition")
		}
		e := newE("<class>", 15, "classdef")
		e.Code = pos[0].Code
		nm, _ := pos[1].Val.(string)
		e.ClsName = nm
		for _, x := range pos[2:] {
			e.ClsBases = append(e.ClsBases, x.S)
		}
		for i := 0; i < nk; i++ {
			e.ClsBases = append(e.ClsBases, kwn[i]+"="+kws[i].S)
		}
		st.push(e)
		return true
	}
	if f.K == "func" && f.Code.Name == "<genexpr>" && len(pos) == 1 && nk == 0 {
		st.push(s.genexpr(f.Code, pos[0]))
		return true
	}
	if len(pos) == 1 && nk == 0 && (pos[0].K == "func" || pos[0].K == "deco" || pos[0].K == "classdef") {
		d := newE("<deco>", 15, "deco")
		d.Left, d.Right = pos[0], f
		st.push(d)
		return true
	}
	var al []string
	for _, x := range pos {
		al = append(al, x.S)
	}
	for i := 0; i < nk; i++ {
		al = append(al, kwn[i]+"="+kws[i].S)
	}
	if len(al) == 1 && len(pos) == 1 && pos[0].K == "genexpr" {
		st.push(newE(par(f, 15)+"("+pos[0].S[1:len(pos[0].S)-1]+")", 15, "expr"))
		return true
	}
	st.push(newE(par(f, 15)+"("+strings.Join(al, ", ")+")", 15, "expr"))
	return true
}

func (s *Dec) genexpr(code *Code, it *E) *E {
	d := newDec(code, "func")
	body := d.runGenexpr()
	return newE(strings.Replace(body, "$ITER", it.S, 1), 15, "genexpr")
}

func (s *Dec) makeFunction(a int, st *Stack) bool {
	code := st.pop()
	if code.K != "code" {
		fail("Missing function code")
	}
	var ann, kwd, dfl *E
	if a&8 != 0 {
		st.pop()
	}
	if a&4 != 0 {
		ann = st.pop()
	}
	if a&2 != 0 {
		kwd = st.pop()
	}
	if a&1 != 0 {
		dfl = st.pop()
	}
	e := newE("<func>", 15, "func")
	e.Code = code.Code
	e.Defs, e.KwDefs, e.Ann = dfl, kwd, ann
	if code.Code.Name == "<lambda>" {
		st.push(s.lambdaE(e))
		return true
	}
	st.push(e)
	return true
}

func (s *Dec) neg(e *E) *E {
	if e.K == "not" {
		return e.Left
	}
	if e.K == "or" || e.K == "and" {
		k := "and"
		if e.K == "and" {
			k = "or"
		}
		return s.mkBool(k, s.neg(e.Left), s.neg(e.Right))
	}
	r := newE("not "+par(e, 4), 4, "not")
	r.Left = e
	return r
}

func (s *Dec) mkBool(kind string, a, b *E) *E {
	var r *E
	if kind == "and" {
		r = newE(par(a, 3)+" and "+par(b, 3), 3, "and")
	} else {
		r = newE(par(a, 2)+" or "+par(b, 2), 2, "or")
	}
	r.Left, r.Right = a, b
	return r
}

func (s *Dec) exprStepSafe(n *Ins, stl *Stack) bool {
	switch n.Op {
	case "LIST_APPEND", "SET_ADD", "MAP_ADD", "FOR_ITER", "SEND":
		return false
	}
	if n.Op == "COPY" {
		k := s.oi[n.Off]
		if k+1 < len(s.ins) && condJ[s.ins[k+1].Op] {
			return false
		}
	}
	return s.tryStep(n, stl)
}

func (s *Dec) atomRun(j int, stl *Stack, end int) int {
	for j < end && j < len(s.ins) {
		n := s.ins[j]
		if s.skipset[j] {
			j++
			continue
		}
		if condJ[n.Op] {
			return j
		}
		if !s.exprStepSafe(n, stl) {
			return -1
		}
		j++
	}
	return -1
}

func (s *Dec) jumpExpr(v *E, op string) (*E, *E) {
	switch op {
	case "POP_JUMP_IF_FALSE":
		return s.neg(v), v
	case "POP_JUMP_IF_TRUE":
		return v, s.neg(v)
	}
	isn := newE(par(v, 6)+" is None", 5, "cmp")
	isnn := newE(par(v, 6)+" is not None", 5, "cmp")
	if op == "POP_JUMP_IF_NONE" {
		return isn, isnn
	}
	return isnn, isn
}

type firstAtom struct {
	v *E
	k int
}

type condAtom struct {
	v    *E
	op   string
	t, k int
}

func (s *Dec) parseCond(i int, st *Stack, end int, first *firstAtom) (*E, int, int) {
	var atoms []condAtom
	var starts []int
	j := i
	stl := st.copyS()
	base := st.n()
	bestOK := false
	bestCnt, bestHi, bestT := 0, 0, 0
	for {
		var v *E
		var k int
		var n *Ins
		if first != nil {
			v, k = first.v, first.k
			first = nil
			n = s.ins[k]
			starts = append(starts, -1)
		} else {
			k = s.atomRun(j, stl, end)
			if k < 0 {
				break
			}
			n = s.ins[k]
			if stl.n() < base+1 {
				break
			}
			v = stl.pop()
			if stl.n() != base {
				break
			}
			starts = append(starts, j)
		}
		t := s.tidx(n)
		atoms = append(atoms, condAtom{v, n.Op, t, k})
		j = k + 1
		hi, T := j, t
		ok := true
		for _, a := range atoms {
			if !(a.t == T || a.t <= hi) {
				ok = false
			}
		}
		if ok && T >= hi {
			bestOK, bestCnt, bestHi, bestT = true, len(atoms), hi, T
		}
	}
	if !bestOK {
		fail("condition")
	}
	atoms = atoms[:bestCnt]
	starts = starts[:bestCnt]
	hi, T := bestHi, bestT
	pos2 := map[int]int{}
	for m := 0; m < bestCnt; m++ {
		pos2[starts[m]] = m
	}
	var build func(lo, up int) *E
	build = func(lo, up int) *E {
		if lo >= up {
			return nil
		}
		a := atoms[lo]
		jt, fc := s.jumpExpr(a.v, a.op)
		if a.t == T {
			r := build(lo+1, up)
			if r == nil {
				return fc
			}
			return s.mkBool("and", fc, r)
		}
		if a.t == hi {
			r := build(lo+1, up)
			if r == nil {
				return jt
			}
			return s.mkBool("or", jt, r)
		}
		if m, ok := pos2[a.t]; ok && m < up {
			b := atoms[lo+1:]
			if m == lo+2 && len(b) > 0 && b[0].t == hi && (b[0].op == "POP_JUMP_IF_TRUE" || b[0].op == "POP_JUMP_IF_NOT_NONE") && (a.op == "POP_JUMP_IF_FALSE" || a.op == "POP_JUMP_IF_NONE") {
				jt2, _ := s.jumpExpr(b[0].v, b[0].op)
				left := s.mkBool("and", fc, jt2)
				r := build(m, up)
				if r == nil {
					return left
				}
				return s.mkBool("or", left, r)
			}
			if a.op == "POP_JUMP_IF_TRUE" || a.op == "POP_JUMP_IF_NOT_NONE" {
				x := build(lo+1, m)
				left := jt
				if x != nil {
					left = s.mkBool("or", jt, x)
				}
				r := build(m, up)
				if r == nil {
					return left
				}
				return s.mkBool("and", left, r)
			}
		}
		fail("Invalid condition")
		return nil
	}
	e := build(0, bestCnt)
	if e == nil {
		fail("Empty condition")
	}
	return e, hi, T
}

func (s *Dec) assign(tgt string, v *E, out *[]stmt) {
	if tgt == "__classcell__" {
		return
	}
	if v.K == "slot" {
		c := v.Coll
		c.targets[v.Idx] = tgt
		c.filled++
		if c.filled == c.n {
			parts := append([]string(nil), c.targets...)
			if c.star >= 0 {
				parts[c.star] = "*" + parts[c.star]
			}
			js := strings.Join(parts, ", ")
			if len(parts) == 1 && c.star < 0 {
				js += ","
			}
			if c.value.K == "slot" {
				js = "(" + js + ")"
			}
			s.assign(js, c.value, out)
		}
		return
	}
	if v.K == "iterval" {
		v.Tgt, v.TgtSet = tgt, true
		return
	}
	if v.K == "saved" {
		return
	}
	if v.Dup != nil {
		v.Dup.Chain = append(v.Dup.Chain, tgt)
		return
	}
	if v.K == "import" {
		if v.ImpHasFrom {
			fail("import-from store")
		}
		first := strings.Split(v.ImpMod, ".")[0]
		if tgt != first {
			*out = append(*out, stmt{"import " + v.ImpMod + " as " + tgt})
			return
		}
		*out = append(*out, stmt{"import " + v.ImpMod})
		return
	}
	if v.K == "importfrom" {
		node := v
		for node.Left != nil && node.Left.K == "importfrom" {
			node = node.Left
		}
		imp := node.Left
		if imp == nil || imp.K != "import" {
			fail("importfrom")
		}
		if !imp.ImpHasFrom {
			*out = append(*out, stmt{"import " + imp.ImpMod + " as " + tgt})
			return
		}
		m := strings.Repeat(".", imp.ImpLevel) + imp.ImpMod
		line := "from " + m + " import " + v.S
		if tgt != v.S {
			line += " as " + tgt
		}
		*out = append(*out, stmt{line})
		return
	}
	targets := append(append([]string(nil), v.Chain...), tgt)
	v.Chain = nil
	if v.K == "inplace" && len(targets) == 1 && v.Left.S == tgt {
		*out = append(*out, stmt{tgt + " " + v.Op + "= " + v.Right.S})
		return
	}
	if v.K == "inplace" {
		fail("inplace")
	}
	if v.K == "func" || v.K == "deco" || v.K == "classdef" {
		s.emitDef(targets[0], v, out)
		return
	}
	val := v.S
	if v.K == "yield" {
		val = v.S[1 : len(v.S)-1]
	}
	*out = append(*out, stmt{strings.Join(targets, " = ") + " = " + val})
}

func (s *Dec) emitDef(name string, v *E, out *[]stmt) {
	var decos []string
	x := v
	for x.K == "deco" {
		decos = append(decos, "@"+x.Right.S)
		x = x.Left
	}
	var lines []string
	switch x.K {
	case "func":
		if x.Code.Name != name {
			fail("Invalid function name")
		}
		lines = s.defLines(name, x)
	case "classdef":
		if x.ClsName != name {
			fail("Invalid class name")
		}
		lines = s.classLines(name, x)
	default:
		fail("Invalid decorator")
	}
	*out = append(*out, append(decos, lines...))
}

func (s *Dec) sig(f *E) (string, string) {
	co := f.Code
	a, po, ko := co.ArgCount, co.PosOnly, co.KwOnly
	names := co.LocalsPlus
	need := a + ko
	if co.Flags&4 != 0 {
		need++
	}
	if co.Flags&8 != 0 {
		need++
	}
	if len(names) < need {
		fail("Invalid arguments")
	}
	pos := names[:a]
	kwo := names[a : a+ko]
	idx := a + ko
	va, vk := "", ""
	hasVa, hasVk := false, false
	if co.Flags&4 != 0 {
		va, hasVa = names[idx], true
		idx++
	}
	if co.Flags&8 != 0 {
		vk, hasVk = names[idx], true
	}
	var defs []string
	if f.Defs != nil {
		if t, ok := f.Defs.Val.([]any); ok && f.Defs.K == "const" {
			for _, x := range t {
				defs = append(defs, pyRepr(x))
			}
		} else {
			defs = f.Defs.Items
		}
	}
	kwd := map[string]string{}
	if f.KwDefs != nil {
		if f.KwDefs.K != "dict" {
			fail("kwdefaults")
		}
		for _, pr := range f.KwDefs.Pairs {
			kwd[pr[0]] = pr[1]
		}
	}
	ann := map[string]string{}
	if f.Ann != nil {
		var it []string
		if f.Ann.K == "tuple" {
			it = f.Ann.Items
		} else if t, ok := f.Ann.Val.([]any); ok && f.Ann.K == "const" {
			for _, x := range t {
				it = append(it, pyRepr(x))
			}
		} else {
			fail("annotations")
		}
		for q := 0; q+1 < len(it); q += 2 {
			ann[unquoteName(it[q])] = it[q+1]
		}
	}
	an := func(nm string) string {
		if v, ok := ann[nm]; ok {
			return ": " + v
		}
		return ""
	}
	eq := func(nm string) string {
		if _, ok := ann[nm]; ok {
			return " = "
		}
		return "="
	}
	var parts []string
	nd := len(defs)
	for q, nm := range pos {
		t := nm + an(nm)
		if q >= a-nd && q-(a-nd) < nd {
			t += eq(nm) + defs[q-(a-nd)]
		}
		parts = append(parts, t)
		if po > 0 && q == po-1 {
			parts = append(parts, "/")
		}
	}
	if hasVa {
		parts = append(parts, "*"+va+an(va))
	} else if len(kwo) > 0 {
		parts = append(parts, "*")
	}
	for _, nm := range kwo {
		t := nm + an(nm)
		if v, ok := kwd[pyRepr(nm)]; ok {
			t += eq(nm) + v
		}
		parts = append(parts, t)
	}
	if hasVk {
		parts = append(parts, "**"+vk+an(vk))
	}
	ret := ""
	if v, ok := ann["return"]; ok {
		ret = " -> " + v
	}
	return strings.Join(parts, ", "), ret
}

func (s *Dec) defLines(name string, f *E) []string {
	sg, ret := s.sig(f)
	d := newDec(f.Code, "func")
	body := d.runSafe()
	kw := "def"
	if f.Code.Flags&0x80 != 0 || f.Code.Flags&0x200 != 0 {
		kw = "async def"
	}
	return append([]string{kw + " " + name + "(" + sg + ")" + ret + ":"}, indentLines(body, 1)...)
}

func (s *Dec) classLines(name string, c *E) []string {
	d := newDec(c.Code, "class")
	body := d.runSafe()
	head := "class " + name
	if len(c.ClsBases) > 0 {
		head += "(" + strings.Join(c.ClsBases, ", ") + ")"
	}
	return append([]string{head + ":"}, indentLines(body, 1)...)
}

func (s *Dec) lambdaE(f *E) *E {
	sg, _ := s.sig(f)
	d := newDec(f.Code, "func")
	body := d.runLambda()
	h := "lambda"
	if sg != "" {
		h += " " + sg
	}
	return newE(h+": "+body, 1, "lambda")
}

func (s *Dec) runSafe() (res []string) {
	defer func() {
		if r := recover(); r != nil {
			decStats.bad++
			res = []string{"pass"}
		}
	}()
	r := s.run()
	for _, x := range s.copies {
		if len(x.Chain) > 0 {
			fail("Unsupported assignment expression")
		}
	}
	decStats.ok++
	return r
}

func (s *Dec) run() []string {
	st := &Stack{}

	out := s.block(0, s.endMain, st, nil, nil)
	for _, e := range s.exc {
		if h, ok := s.oi[e.Target]; ok && h < len(s.ins) && s.ins[h].Op == "PUSH_EXC_INFO" && !s.used[h] {
			fail("Unused exception handler")
		}
	}
	return s.finish(out)
}

func (s *Dec) finish(out []stmt) []string {
	if len(out) > 0 && len(out[len(out)-1]) == 1 && out[len(out)-1][0] == "return" {
		out = out[:len(out)-1]
	}
	stmts := out
	var pre []stmt
	co := s.co
	if s.mode == "func" {
		if len(s.gl) > 0 {
			pre = append(pre, stmt{"global " + joinUniqueSorted(s.gl)})
		}
		if len(s.nl) > 0 {
			pre = append(pre, stmt{"nonlocal " + joinUniqueSorted(s.nl)})
		}
		if len(co.Consts) > 0 && (co.Version < 314 || co.Flags&0x4000000 != 0) {
			if d, ok := co.Consts[0].(string); ok {
				pre = append(pre, stmt{pyRepr(d)})
			}
		}
	}
	if s.mode == "class" {
		for len(stmts) > 0 && (stmts[0][0] == "__module__ = __name__" || strings.HasPrefix(stmts[0][0], "__qualname__ = ")) {
			stmts = stmts[1:]
		}
	}
	if (s.mode == "class" || s.mode == "module") && len(stmts) > 0 && strings.HasPrefix(stmts[0][0], "__doc__ = ") {
		first := stmt{stmts[0][0][len("__doc__ = "):]}
		stmts = append([]stmt{first}, stmts[1:]...)
	}
	stmts = append(pre, stmts...)
	if len(stmts) == 0 {
		stmts = []stmt{{"pass"}}
	}
	stmts = mergeFrom(stmts)
	var lines []string
	for _, x := range stmts {
		lines = append(lines, x...)
	}
	return lines
}

func joinUniqueSorted(l []string) string {
	seen := map[string]bool{}
	var u []string
	for _, x := range l {
		if !seen[x] {
			seen[x] = true
			u = append(u, x)
		}
	}
	sort.Strings(u)
	return strings.Join(u, ", ")
}

func mergeFrom(stmts []stmt) []stmt {
	var res []stmt
	for _, x := range stmts {
		if len(res) > 0 && len(x) == 1 && len(res[len(res)-1]) == 1 {
			p := res[len(res)-1][0]
			if strings.HasPrefix(x[0], "from ") && strings.HasPrefix(p, "from ") && !strings.Contains(x[0], "*") && !strings.Contains(p, "*") {
				a := strings.SplitN(p, " import ", 2)
				b := strings.SplitN(x[0], " import ", 2)
				if len(a) == 2 && len(b) == 2 && a[0] == b[0] {
					res[len(res)-1] = stmt{a[0] + " import " + a[1] + ", " + b[1]}
					continue
				}
			}
		}
		res = append(res, x)
	}
	return res
}

func (s *Dec) runLambda() string {
	st := &Stack{}
	out := s.block(0, s.endMain, st, nil, nil)
	if len(out) == 1 && len(out[0]) == 1 && strings.HasPrefix(out[0][0], "return ") {
		return out[0][0][7:]
	}
	if len(out) == 1 && len(out[0]) == 1 && out[0][0] == "return" {
		return "None"
	}
	if len(out) == 2 && len(out[1]) == 1 && out[1][0] == "return" {
		out[1][0] = "return None"
	}
	if len(out) == 2 && len(out[0]) == 2 && len(out[1]) == 1 && strings.HasPrefix(out[0][0], "if ") && strings.HasPrefix(strings.TrimSpace(out[0][1]), "return ") && strings.HasPrefix(out[1][0], "return ") {
		return strings.TrimSpace(out[0][1])[7:] + " if " + strings.TrimSuffix(out[0][0][3:], ":") + " else " + out[1][0][7:]
	}

	fail("Invalid lambda body")
	return ""
}

func (s *Dec) runGenexpr() string {
	st := &Stack{}
	s.genexp = true
	out := s.block(0, s.endMain, st, nil, nil)
	if len(out) == 2 && len(out[1]) == 1 && out[1][0] == "return" {
		out = out[:1]
	}
	if len(out) == 1 && len(out[0]) == 1 && strings.HasPrefix(out[0][0], "$GEN ") {
		return out[0][0][5:]
	}
	fail("Invalid generator body")
	return ""
}

func (s *Dec) bodyLines(ob []stmt) []string {
	var l []string
	for _, x := range ob {
		l = append(l, x...)
	}
	if len(l) == 0 {
		l = []string{"pass"}
	}
	return indentLines(l, 1)
}

func withLoop(loops []loopCtx, l loopCtx) []loopCtx {
	return append(append([]loopCtx(nil), loops...), l)
}

func excStack(n int) *Stack {
	st := &Stack{}
	for i := 0; i < n; i++ {
		st.push(newE("", 15, "excinfo"))
	}
	return st
}

func (s *Dec) block(i, end int, st *Stack, loops []loopCtx, comp *Comp) []stmt {
	var out []stmt
	ins := s.ins
	co := s.co

	s.depth++
	defer func() { s.depth-- }()
	if s.depth > 300 {
		fail("Block nesting too deep")
	}
	previous := -1
	for i < end {
		s.steps++
		if i <= previous || s.steps > 50*len(ins)+1000 {
			fail("Unknown control flow cycle")
		}
		previous = i
		n := ins[i]
		op, a := n.Op, n.Arg
		if s.skipset[i] {
			i++
			continue
		}
		if ent, ok := s.excStart[n.Off]; ok && !s.consumed[n.Off] {
			kind := s.handlerKind(ent)
			if kind == "except" || kind == "finally" {
				i = s.tryStmt(i, end, st, loops, comp, &out, ent, kind)
				continue
			}
		}
		if op == "POP_EXCEPT" {
			if st.n() > 0 && st.at(1).K == "excinfo" {
				st.pop()
			}
			i++
			continue
		}
		if op == "BEFORE_WITH" {
			i = s.withStmt(i, end, st, loops, comp, &out)
			continue
		}
		if op == "LOAD_CONST" && st.n() > 0 && st.at(1).K == "exitfn" && i+4 < len(ins) && ins[i+1].Op == "LOAD_CONST" && ins[i+2].Op == "LOAD_CONST" && ins[i+3].Op == "CALL" && ins[i+3].Arg == 2 && ins[i+4].Op == "POP_TOP" {
			st.pop()
			i += 5
			continue
		}
		if _, ok := s.whiles[i]; ok && !s.doneHdr[i] {
			i = s.whileLoop(i, end, st, loops, comp, &out)
			continue
		}
		if condJ[op] {
			i = s.condStmt(i, end, st, loops, comp, &out)
			continue
		}
		if op == "FOR_ITER" {
			i = s.forLoop(i, end, st, loops, comp, &out)
			continue
		}
		switch op {
		case "JUMP_FORWARD":
			t := s.tidx(n)
			if len(loops) > 0 && t == loops[len(loops)-1].exit {
				out = append(out, stmt{"break"})
				i++
				continue
			}
			if t == end {
				i++
				continue
			}
			fail("Unexpected forward jump")
		case "JUMP_BACKWARD", "JUMP_BACKWARD_NO_INTERRUPT":
			if len(loops) > 0 && n.Tgt == ins[loops[len(loops)-1].hdr].Off {
				out = append(out, stmt{"continue"})
				i++
				continue
			}
			fail(fmt.Sprintf("Backward jump %d -> %d, end %d", n.Off, n.Tgt, end))
		case "COPY":
			if a == 1 && i+2 < len(ins) && (ins[i+1].Op == "POP_JUMP_IF_FALSE" || ins[i+1].Op == "POP_JUMP_IF_TRUE") && ins[i+2].Op == "POP_TOP" {
				T := s.tidx(ins[i+1])
				left := st.pop()
				stb := st.copyS()
				stop := T
				if T > 0 && T < len(ins) && ins[T].Op == "RETURN_VALUE" && ins[T-1].Op == "RETURN_VALUE" {
					stop--
				}
				ob := s.block(i+3, stop, stb, loops, comp)
				if len(ob) > 0 || stb.n() != st.n()+1 {
					fail("Invalid boolean operator")
				}
				kind := "or"
				if ins[i+1].Op == "POP_JUMP_IF_FALSE" {
					kind = "and"
				}
				st.push(s.mkBool(kind, left, stb.at(1)))
				i = T
				continue
			}
		case "RETURN_VALUE":
			v := st.pop()
			if s.mode == "module" && v.S == "None" {
				i++
				continue
			}
			if v.K != "closure" {
				if v.S == "None" {
					out = append(out, stmt{"return"})
				} else {
					out = append(out, stmt{"return " + v.S})
				}
			}
			i++
			continue
		case "RETURN_CONST":
			v := constExpr(s.constAt(a))
			if v.S == "None" {
				out = append(out, stmt{"return"})
			} else {
				out = append(out, stmt{"return " + v.S})
			}
			i++
			continue
		case "RAISE_VARARGS":
			switch a {
			case 0:
				out = append(out, stmt{"raise"})
			case 1:
				out = append(out, stmt{"raise " + st.pop().S})
			default:
				c := st.pop()
				x := st.pop()
				out = append(out, stmt{"raise " + x.S + " from " + c.S})
			}
			i++
			continue
		case "PRINT_ITEM":
			line := "print " + st.pop().S
			if i+1 < len(ins) && ins[i+1].Op == "PRINT_NEWLINE" {
				i++
			} else {
				line += ","
			}
			out = append(out, stmt{line})
			i++
			continue
		case "PRINT_NEWLINE":
			out = append(out, stmt{"print"})
			i++
			continue
		case "POP_TOP":
			x := st.pop()
			switch x.K {
			case "marker", "saved", "import", "importfrom", "iter", "null", "closure", "slot", "iterval", "excinfo", "exitfn":
			case "yield":
				out = append(out, stmt{x.S[1 : len(x.S)-1]})
			default:
				if x.Dup == nil {
					out = append(out, stmt{x.S})
				}
			}
			i++
			continue
		case "STORE_FAST", "STORE_NAME", "STORE_GLOBAL", "STORE_DEREF":
			var nm string
			switch op {
			case "STORE_NAME":
				nm = s.name(a)
			case "STORE_GLOBAL":
				nm = s.name(a)
				s.gl = append(s.gl, nm)
			default:
				nm = s.fast(a)
				if op == "STORE_DEREF" && a < len(co.LocalsKinds) && co.LocalsKinds[a]&0x80 != 0 {
					s.nl = append(s.nl, nm)
				}
			}
			v := st.pop()
			s.assign(nm, v, &out)
			i++
			continue
		case "STORE_ATTR":
			o := st.pop()
			v := st.pop()
			s.assign(par(o, 15)+"."+s.name(a), v, &out)
			i++
			continue
		case "STORE_SUBSCR":
			k := st.pop()
			o := st.pop()
			v := st.pop()
			s.assign(par(o, 15)+"["+s.subs(k)+"]", v, &out)
			i++
			continue
		case "STORE_SLICE":
			e := st.pop()
			b := st.pop()
			o := st.pop()
			v := st.pop()
			s.assign(par(o, 15)+"["+s.sliceS(b, e, nil)+"]", v, &out)
			i++
			continue
		case "DELETE_FAST", "DELETE_NAME", "DELETE_GLOBAL", "DELETE_DEREF":
			var nm string
			if op == "DELETE_NAME" || op == "DELETE_GLOBAL" {
				nm = s.name(a)
			} else {
				nm = s.fast(a)
			}
			if op == "DELETE_GLOBAL" {
				s.gl = append(s.gl, nm)
			}
			out = append(out, stmt{"del " + nm})
			i++
			continue
		case "DELETE_ATTR":
			o := st.pop()
			out = append(out, stmt{"del " + par(o, 15) + "." + s.name(a)})
			i++
			continue
		case "DELETE_SUBSCR":
			k := st.pop()
			o := st.pop()
			out = append(out, stmt{"del " + par(o, 15) + "[" + s.subs(k) + "]"})
			i++
			continue
		case "UNPACK_SEQUENCE", "UNPACK_EX":
			v := st.pop()
			cnt, star := a, -1
			if op == "UNPACK_EX" {
				cnt = (a & 255) + (a >> 8) + 1
				star = a & 255
			}
			coll := &Coll{n: cnt, value: v, star: star, targets: make([]string, cnt)}
			for q := cnt - 1; q >= 0; q-- {
				sl := newE("", 15, "slot")
				sl.Coll, sl.Idx = coll, q
				st.push(sl)
			}
			i++
			continue
		case "CALL_INTRINSIC_1":
			if a == 2 {
				v := st.pop()
				if v.K != "import" {
					fail("import *")
				}
				out = append(out, stmt{"from " + strings.Repeat(".", v.ImpLevel) + v.ImpMod + " import *"})
				st.push(newE("", 15, "marker"))
				i++
				continue
			}
		case "LIST_APPEND", "SET_ADD":
			item := st.pop()
			t := st.at(a)
			if comp != nil && t == comp.builder {
				comp.elt = item
			} else {
				t.Items = append(t.Items, item.S)
				refresh(t)
			}
			i++
			continue
		case "MAP_ADD":
			v := st.pop()
			k := st.pop()
			t := st.at(a)
			if comp != nil && t == comp.builder {
				comp.eltK, comp.eltV = k, v
			} else {
				t.Items = append(t.Items, k.S+": "+v.S)
				refresh(t)
			}
			i++
			continue
		case "YIELD_VALUE":
			if comp != nil && comp.kind == "gen" {
				comp.elt = st.pop()
				st.push(newE("", 15, "marker"))
				i++
				continue
			}
		case "END_FOR":
			fail("Unexpected END_FOR")
		}
		if !s.exprStep(n, st) {
			fail("Unsupported opcode " + op)
		}
		i++
	}
	return out
}

func (s *Dec) whileLoop(i, end int, st *Stack, loops []loopCtx, comp *Comp, out *[]stmt) int {
	s.doneHdr[i] = true
	w := s.whiles[i]
	if w.b >= end {
		fail("While out of bounds")
	}
	stb := st.copyS()
	var ob []stmt
	var head string
	exit := w.b + 1
	if w.kind == "true" && s.co.Version >= 313 {
		for j := i; j < w.b; j++ {
			if condJ[s.ins[j].Op] && s.tidx(s.ins[j]) == exit {
				w.kind = "head"
				break
			}
			if !pureOps[s.ins[j].Op] {
				break
			}
		}
	}
	if w.kind == "head" {
		e, hi, T := s.parseCond(i, st, end, nil)
		if T != exit {
			fail("Invalid loop condition")
		}
		ob = s.block(hi, w.b, stb, withLoop(loops, loopCtx{i, exit}), comp)
		head = "while " + e.S + ":"
	} else if w.kind == "cond" {
		e, hi, T := s.parseCond(i, st, end, nil)
		if hi != w.h || T < w.b+1 {
			fail("Invalid while loop")
		}
		ob = s.block(hi, w.b-w.m, stb, withLoop(loops, loopCtx{i, exit}), comp)
		head = "while " + e.S + ":"
	} else {
		ob = s.block(i, w.b, stb, withLoop(loops, loopCtx{i, exit}), comp)
		head = "while True:"
	}
	if stb.n() != st.n() {
		fail("Invalid while stack")
	}
	*out = append(*out, append([]string{head}, s.bodyLines(ob)...))
	return exit
}

func (s *Dec) condStmt(i, end int, st *Stack, loops []loopCtx, comp *Comp, out *[]stmt) int {
	ins := s.ins
	v := st.pop()
	e, hi, T := s.parseCond(i, st, end, &firstAtom{v, i})
	if T > end {
		fail("Condition out of bounds")
	}
	if hi < T && ins[hi].Op == "LOAD_ASSERTION_ERROR" && ins[T-1].Op == "RAISE_VARARGS" && ins[T-1].Arg == 1 {
		stb := st.copyS()
		ob := s.block(hi, T, stb, loops, comp)
		if len(ob) == 1 && len(ob[0]) == 1 && strings.HasPrefix(ob[0][0], "raise AssertionError") {
			rest := ob[0][0][len("raise AssertionError"):]
			msg := ""
			if len(rest) >= 2 {
				msg = ", " + rest[1:len(rest)-1]
			}
			*out = append(*out, stmt{"assert " + s.neg(e).S + msg})
			return T
		}
	}
	if comp != nil && T == hi+1 && hi < len(ins) && jmpBwd[ins[hi].Op] && len(loops) > 0 && ins[hi].Tgt == ins[loops[len(loops)-1].hdr].Off {
		g := comp.gens[len(comp.gens)-1]
		g.ifs = append(g.ifs, par(s.neg(e), 2))
		return T
	}
	elseEnd := -1
	bodyEnd := T
	last := ins[T-1]
	if T-1 >= hi && last.Op == "JUMP_FORWARD" {
		t2 := s.tidx(last)
		if t2 > T && !(len(loops) > 0 && t2 == loops[len(loops)-1].exit) {
			elseEnd, bodyEnd = t2, T-1
		}
	}
	base := st.n()
	stb := st.copyS()
	ob := s.block(hi, bodyEnd, stb, loops, comp)
	if elseEnd >= 0 {
		if elseEnd > end {
			fail(fmt.Sprintf("Else out of bounds %d / %d", ins[elseEnd].Off, ins[end].Off))
		}
		ste := st.copyS()
		oe := s.block(T, elseEnd, ste, loops, comp)
		if len(ob) == 0 && len(oe) == 0 && stb.n() == base+1 && ste.n() == base+1 {
			st.push(newE(par(stb.at(1), 2)+" if "+par(e, 2)+" else "+par(ste.at(1), 1), 1, "ternary"))
			return elseEnd
		}
		if stb.n() != base || ste.n() != base {
			fail("Invalid if/else stack")
		}
		lines := append([]string{"if " + e.S + ":"}, s.bodyLines(ob)...)
		if len(oe) == 1 && strings.HasPrefix(oe[0][0], "if ") {
			lines = append(lines, "el"+oe[0][0])
			lines = append(lines, oe[0][1:]...)
		} else {
			lines = append(lines, "else:")
			lines = append(lines, s.bodyLines(oe)...)
		}
		*out = append(*out, lines)
		return elseEnd
	}
	if stb.n() != base && !terms[last.Op] && !(last.Op == "POP_ITER" && stb.n() < base) {
		fail("Invalid if stack")
	}
	*out = append(*out, append([]string{"if " + e.S + ":"}, s.bodyLines(ob)...))
	return T
}

func (s *Dec) forLoop(i, end int, st *Stack, loops []loopCtx, comp *Comp, out *[]stmt) int {
	ins := s.ins
	n := ins[i]
	X := s.tidx(n)
	if X <= 0 || X > len(ins) || s.co.Version >= 312 && (X == len(ins) || ins[X].Op != "END_FOR") {
		fail("Invalid loop end")
	}
	b := X
	if jmpBwd[ins[X-1].Op] && ins[X-1].Tgt == n.Off {
		b = X - 1
	}
	exit := X
	if s.co.Version >= 312 {
		exit++
	}
	if s.co.Version >= 313 && exit < len(ins) && (ins[exit].Op == "POP_ITER" || ins[exit].Op == "POP_TOP") {
		exit++
	}
	it := st.at(1)
	iv := newE("", 15, "iterval")
	nl := withLoop(loops, loopCtx{i, exit})
	src := it
	if it.K == "iter" {
		src = it.Left
	}
	dropIter := func() {
		if st.n() > 0 && st.at(1) == it {
			st.pop()
		}
	}
	if s.genexp && comp == nil && it.S == ".0" {
		c := &Comp{kind: "gen"}
		c.gens = append(c.gens, &genClause{iter: newE("$ITER", 15, "expr")})
		st.push(iv)
		s.block(i+1, b, st, nl, c)
		c.gens[0].target = iv.Tgt
		dropIter()
		*out = append(*out, stmt{"$GEN " + s.compExpr(c)})
		return exit
	}
	if st.n() >= 2 && (st.at(2).K == "list" || st.at(2).K == "set" || st.at(2).K == "dict") && st.at(2).Fresh {
		c := &Comp{kind: st.at(2).K, builder: st.at(2)}
		c.gens = append(c.gens, &genClause{iter: src})
		st.push(iv)
		s.block(i+1, b, st, nl, c)
		c.gens[0].target = iv.Tgt
		dropIter()
		st.pop()
		st.push(newE(s.compExpr(c), 15, "comp"))
		return exit
	}
	if comp != nil && st.n() >= 2 && st.at(2).K == "iter" {
		comp.gens = append(comp.gens, &genClause{iter: src})
		idx := len(comp.gens) - 1
		st.push(iv)
		s.block(i+1, b, st, nl, comp)
		comp.gens[idx].target = iv.Tgt
		dropIter()
		return exit
	}
	bodyStack := st.copyS()
	bodyStack.push(iv)
	ob := s.block(i+1, b, bodyStack, nl, comp)
	dropIter()
	if !iv.TgtSet {
		fail("Invalid loop target")
	}
	*out = append(*out, append([]string{"for " + iv.Tgt + " in " + src.S + ":"}, s.bodyLines(ob)...))
	return exit
}

func (s *Dec) compExpr(c *Comp) string {
	gens := ""
	for _, g := range c.gens {
		gens += " for " + g.target + " in " + par(g.iter, 2)
		for _, f := range g.ifs {
			gens += " if " + f
		}
	}
	switch c.kind {
	case "dict":
		if c.eltK == nil || c.eltV == nil {
			fail("Invalid comprehension item")
		}
		return "{" + c.eltK.S + ": " + c.eltV.S + gens + "}"
	}
	if c.elt == nil {
		fail("Invalid comprehension item")
	}
	switch c.kind {
	case "list":
		return "[" + c.elt.S + gens + "]"
	case "set":
		return "{" + c.elt.S + gens + "}"
	}
	return "(" + c.elt.S + gens + ")"
}

func (s *Dec) regionEnts(target, start, end int) []excEntry {
	lim := len(s.co.Code)
	if end < len(s.ins) {
		lim = s.ins[end].Off
	}
	var res []excEntry
	for _, e := range s.exc {
		if e.Target == target && e.Start >= start && e.Start < lim {
			res = append(res, e)
		}
	}
	return res
}

func (s *Dec) handlerKind(ent excEntry) string {
	ins := s.ins
	H, ok := s.oi[ent.Target]
	if !ok || H+1 >= len(ins) || ins[H].Op != "PUSH_EXC_INFO" {
		return ""
	}
	switch ins[H+1].Op {
	case "WITH_EXCEPT_START":
		return "with"
	case "POP_TOP":
		return "except"
	}
	stl := excStack(2)
	j := H + 1
	for j < len(ins) && s.exprStepSafe(ins[j], stl) {
		j++
	}
	if j < len(ins) && ins[j].Op == "CHECK_EXC_MATCH" {
		return "except"
	}
	return "finally"
}

func (s *Dec) seqMatch(a, b []*Ins) bool {
	if len(a) != len(b) {
		return false
	}
	for q := range a {
		if a[q].Op != b[q].Op {
			return false
		}
		if jmpFwd[a[q].Op] || jmpBwd[a[q].Op] {
			continue
		}
		if a[q].Arg != b[q].Arg {
			return false
		}
	}
	return true
}

func (s *Dec) findSeq(rem []*Ins, start int) int {
	L := len(rem)
	if L == 0 {
		return start
	}
	for k := start; k+L <= s.endMain; k++ {
		if s.seqMatch(s.ins[k:k+L], rem) {
			return k
		}
	}
	return -1
}

func (s *Dec) handlerEnd(H int) int {
	best := -1
	hoff := s.ins[H].Off
	for _, e := range s.exc {
		if e.Start >= hoff {
			t, ok := s.oi[e.Target]
			if ok && t > H && t+1 < len(s.ins) && s.ins[t].Op == "COPY" && s.ins[t+1].Op == "POP_EXCEPT" {
				if best < 0 || t < best {
					best = t
				}
			}
		}
	}
	return best
}

func (s *Dec) finallyBody(h int, loops []loopCtx, comp *Comp) ([]*Ins, []stmt) {
	ins := s.ins
	r := h + 1
	for r < len(ins) && !(ins[r].Op == "RERAISE" && ins[r].Arg == 0) {
		r++
	}
	if r >= len(ins) {
		fail("Missing RERAISE")
	}
	fin := ins[h+1 : r]
	of := s.block(h+1, r, excStack(2), loops, comp)
	return fin, of
}

type exClause struct {
	typ, name string
	hasTyp    bool
	body      []stmt
}

func (s *Dec) tryStmt(i, end int, st *Stack, loops []loopCtx, comp *Comp, out *[]stmt, ent excEntry, kind string) int {
	ins := s.ins
	s.consumed[ent.Start] = true
	H := s.oi[ent.Target]
	s.used[H] = true
	maxEnd := 0
	for _, e := range s.regionEnts(ent.Target, ent.Start, end) {
		s.consumed[e.Start] = true
		if e.End > maxEnd {
			maxEnd = e.End
		}
	}
	eIdx, ok := s.oi[maxEnd]
	if !ok {
		fail(fmt.Sprintf("Missing try end %d", maxEnd))
	}
	if eIdx > end && end < len(ins) && jmpBwd[ins[end].Op] && eIdx == end+1 {
		eIdx = end
	}
	if eIdx > end {
		fail(fmt.Sprintf("Try out of bounds %d / %d", maxEnd, ins[end].Off))
	}

	for eIdx+1 < end && ins[eIdx].Op == "LOAD_CONST" && ins[eIdx+1].Op == "RETURN_VALUE" {
		eIdx += 2
	}
	if eIdx < end && ins[eIdx].Op == "RETURN_VALUE" && eIdx > 0 && ins[eIdx-1].Op == "POP_TOP" {
		eIdx++
	}
	stb0 := st.copyS()
	bodyEnd := eIdx

	if eIdx == H {
		for j := i + 1; j < eIdx; j++ {
			if ins[j].Op == "PUSH_EXC_INFO" && jmpBwd[ins[j-1].Op] {
				bodyEnd = j
				break
			}
		}
	}
	bodyOb := s.block(i, bodyEnd, stb0, loops, comp)
	if stb0.n() > st.n() && eIdx+2 < len(ins) && ins[eIdx].Op == "SWAP" && ins[eIdx+1].Op == "POP_TOP" && ins[eIdx+2].Op == "RETURN_VALUE" {
		bodyOb = append(bodyOb, stmt{"return " + stb0.pop().S})
		eIdx += 3
	}
	if stb0.n() > st.n() && eIdx < len(ins) && ins[eIdx].Op == "RETURN_VALUE" {
		bodyOb = append(bodyOb, s.block(eIdx, eIdx+1, stb0, loops, comp)...)
		eIdx++
	}
	if kind == "finally" {
		fin, of := s.finallyBody(H, loops, comp)
		if len(fin) > 0 {
			if q := s.findSeq(fin, i); q != -1 && q+len(fin) <= eIdx {
				fail("Duplicate finally block")
			}
		}
		k := eIdx
		if eIdx+len(fin) <= len(ins) && s.seqMatch(ins[eIdx:eIdx+len(fin)], fin) {
			k = eIdx + len(fin)
		}
		lines := append([]string{"try:"}, s.bodyLines(bodyOb)...)
		lines = append(lines, "finally:")
		lines = append(lines, s.bodyLines(of)...)
		*out = append(*out, lines)
		return k
	}

	C := s.handlerEnd(H)
	if C < 0 {
		fail("Missing try cleanup")
	}
	var clauses []exClause
	j := H + 1
	kAfter := -1
	for {
		if j >= len(ins) {
			fail("Truncated handler")
		}
		op := ins[j].Op
		if op == "RERAISE" {
			break
		}
		var typ, name string
		var c0, rend, nxt int
		hasTyp := true
		if op == "POP_TOP" {
			hasTyp = false
			c0, rend = j+1, C
		} else {
			stl := excStack(2)
			for ins[j].Op != "CHECK_EXC_MATCH" {
				if !s.exprStep(ins[j], stl) {
					fail("Invalid exception type")
				}
				j++
			}
			typ = stl.pop().S
			if ins[j+1].Op != "POP_JUMP_IF_FALSE" {
				fail("Invalid except block")
			}
			nxt = s.tidx(ins[j+1])
			if nxt <= j+1 {
				fail("Exception handler cycle")
			}
			nm := ins[j+2]
			switch {
			case nm.Op == "POP_TOP":
			case nm.Op == "STORE_NAME" || nm.Op == "STORE_GLOBAL":
				name = s.name(nm.Arg)
			case storesSimple[nm.Op]:
				name = s.fast(nm.Arg)
			default:
				fail("Invalid except target")
			}
			c0, rend = j+3, nxt
		}
		rend2 := rend
		if name != "" {
			if !(rend-4 >= c0 && ins[rend-1].Op == "RERAISE" && ins[rend-4].Op == "LOAD_CONST" && ins[rend-3].Op == "STORE_FAST") {
				fail("Invalid exception cleanup")
			}
			rend2 = rend - 4
		}
		pe := -1
		for q := c0; q < rend2; q++ {
			if ins[q].Op == "POP_EXCEPT" {
				pe = q
				break
			}
		}
		sth := excStack(1)
		var ob []stmt

		if pe < 0 {
			ob = s.block(c0, rend2, sth, loops, comp)
		} else {
			ob = s.block(c0, pe, sth, loops, comp)
			if sth.n() > 0 && sth.at(1).K == "excinfo" {
				sth.pop()
			}
			rs := pe + 1
			for rs < rend2 && ins[rs].Op == "POP_EXCEPT" {
				rs++
			}
			if rs < rend2 && ins[rs].Op == "JUMP_BACKWARD_NO_INTERRUPT" && s.tidx(ins[rs]) <= eIdx {
				rend2 = rs + 1
			}
			if name != "" {
				if !(rs+2 < len(ins) && ins[rs].Op == "LOAD_CONST" && ins[rs+1].Op == "STORE_FAST" && ins[rs+2].Op == "DELETE_FAST") {
					fail("Invalid except exit")
				}
				rs += 3
			}
			if rs > rend2 {
				fail("Truncated except block")
			}
			rem := ins[rs:rend2]
			term := false
			if len(rem) == 3 && rem[0].Op == "POP_TOP" && rem[1].Op == "LOAD_CONST" && rem[2].Op == "RETURN_VALUE" && len(loops) > 0 {
				ob = append(ob, stmt{"return"})
				term = true
			} else if len(rem) == 0 {
				term = true
			} else if len(rem) == 1 && (jmpFwd[rem[0].Op] || jmpBwd[rem[0].Op]) && rem[0].Op != "FOR_ITER" {
				ka := s.tidx(rem[0])
				isLoop := len(loops) > 0 && (rem[0].Tgt == ins[loops[len(loops)-1].hdr].Off || ka == loops[len(loops)-1].exit)
				if isLoop {
					if eIdx < len(ins) && ins[eIdx].Op == rem[0].Op && ins[eIdx].Tgt == rem[0].Tgt {
						term = true
					}
				} else {
					term = true
					if kAfter < 0 {
						kAfter = ka
					}
				}
			} else if ka := s.findSeq(rem, eIdx); ka != -1 {
				term = true
				if kAfter < 0 {
					kAfter = ka
				}
			}
			if !term {
				ob = append(ob, s.block(rs, rend2, sth, loops, comp)...)
			}
		}
		clauses = append(clauses, exClause{typ, name, hasTyp, ob})
		if op == "POP_TOP" {
			break
		}
		j = nxt
	}
	if kAfter < 0 {
		kAfter = eIdx
	}
	lines := append([]string{"try:"}, s.bodyLines(bodyOb)...)
	for _, cl := range clauses {
		h := "except"
		if cl.hasTyp {
			h += " " + cl.typ
		}
		if cl.name != "" {
			h += " as " + cl.name
		}
		lines = append(lines, h+":")
		lines = append(lines, s.bodyLines(cl.body)...)
	}
	k := eIdx
	if kAfter > eIdx {
		var oe []stmt
		if eIdx != H {
			oe = s.block(eIdx, kAfter, st.copyS(), loops, comp)
		}
		if len(oe) > 0 {
			lines = append(lines, "else:")
			lines = append(lines, s.bodyLines(oe)...)
		}
		k = kAfter
	}
	for _, e2 := range s.exc {
		if e2.Start >= ins[H].Off && e2.Start < ins[C].Off {
			h2, ok := s.oi[e2.Target]
			if ok && h2 != C && ins[h2].Op == "PUSH_EXC_INFO" && s.handlerKind(e2) == "finally" {
				s.used[h2] = true
				fin, of := s.finallyBody(h2, loops, comp)
				if k+len(fin) <= len(ins) && s.seqMatch(ins[k:k+len(fin)], fin) {
					k += len(fin)
				}
				wrapped := append([]string{"try:"}, indentLines(lines, 1)...)
				wrapped = append(wrapped, "finally:")
				lines = append(wrapped, s.bodyLines(of)...)
				break
			}
		}
	}
	*out = append(*out, lines)
	return k
}

func (s *Dec) withStmt(i, end int, st *Stack, loops []loopCtx, comp *Comp, out *[]stmt) int {
	ins := s.ins
	ctx := st.pop()
	if i+1 >= len(ins) {
		fail("Truncated with block")
	}
	ent, ok := s.excStart[ins[i+1].Off]
	if !ok || s.handlerKind(ent) != "with" {
		fail("Invalid with handler")
	}
	H := s.oi[ent.Target]
	s.used[H] = true
	s.consumed[ent.Start] = true
	maxEnd := 0
	for _, e := range s.regionEnts(ent.Target, ent.Start, end) {
		s.consumed[e.Start] = true
		if e.End > maxEnd {
			maxEnd = e.End
		}
	}
	eIdx, ok := s.oi[maxEnd]
	for _, nested := range s.exc {
		if nested.Start >= ent.Start && (nested.Start < maxEnd || nested.Start == maxEnd+2 && ins[eIdx].Op == "NOP") && nested.End > maxEnd && nested.Target != ent.Target && s.handlerKind(nested) == "except" {
			maxEnd = nested.End
			eIdx, ok = s.oi[maxEnd]
		}
	}
	if !ok || eIdx > end {
		fail("With out of bounds")
	}
	em := newE("", 15, "exitfn")
	iv := newE("", 15, "iterval")
	stb := st.copyS()
	if s.co.Version >= 314 {
		stb.push(em)
	}
	stb.push(em)
	stb.push(iv)
	ob := s.block(i+1, eIdx, stb, loops, comp)
	k := eIdx
	returned := false
	if k+1 < len(ins) && ins[k].Op == "SWAP" && ins[k+1].Op == "SWAP" && stb.n() > st.n()+2 {
		returned = true
		ob = append(ob, stmt{"return " + stb.pop().S})
		k += 2
	}
	if k+4 < len(ins) && ins[k].Op == "LOAD_CONST" && ins[k+3].Op == "CALL" && ins[k+4].Op == "POP_TOP" {
		k += 5
	}
	if returned && k < end && k < len(ins) && ins[k].Op == "RETURN_VALUE" {
		k++
	}
	head := ctx.S
	if iv.TgtSet {
		head += " as " + iv.Tgt
	}
	var lines []string
	if len(ob) == 1 && len(ob[0]) > 0 && strings.HasPrefix(ob[0][0], "with ") && strings.HasSuffix(ob[0][0], ":") {
		lines = append([]string{"with " + head + ", " + ob[0][0][5:]}, ob[0][1:]...)
	} else {
		lines = append([]string{"with " + head + ":"}, s.bodyLines(ob)...)
	}
	*out = append(*out, lines)
	return k
}

const sourceHeader = `# Decompiled with pydecomp
# Github: https://github.com/impatient13/pydecomp
# Dev by vyv

`

func decompileModule(co *Code) string {
	d := newDec(co, "module")
	return sourceHeader + strings.Join(d.runSafe(), "\n") + "\n"
}
