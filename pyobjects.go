package main

// Objets Python (constantes, objets code) et lecteur marshal complet.

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"math/big"
	"strconv"
	"strings"
	"unicode"
)

type pyNone struct{}
type pyEllipsis struct{}
type pyBytes string
type pyFrozenSet []any

// Code représente un objet code Python 3.11+.
type Code struct {
	ArgCount, PosOnly, KwOnly, StackSize, Flags int
	Code                                       []byte
	Consts                                     []any
	Names                                      []string
	LocalsPlus                                 []string
	LocalsKinds                                []byte
	Filename, Name, QualName                   string
	FirstLine                                  int
	LineTable, ExcTable                        []byte
}

type pair struct{ k, v any }
type null struct{} // TYPE_NULL (fin de dict) ≠ None

type marshalReader struct {
	b    []byte
	pos  int
	refs []any
}

var errEOF = errors.New("marshal : fin de données inattendue")

func (r *marshalReader) take(n int) ([]byte, error) {
	if n < 0 || r.pos+n > len(r.b) {
		return nil, errEOF
	}
	s := r.b[r.pos : r.pos+n]
	r.pos += n
	return s, nil
}

func (r *marshalReader) u8() (int, error) {
	s, err := r.take(1)
	if err != nil {
		return 0, err
	}
	return int(s[0]), nil
}

func (r *marshalReader) i32() (int, error) {
	s, err := r.take(4)
	if err != nil {
		return 0, err
	}
	return int(int32(binary.LittleEndian.Uint32(s))), nil
}

func (r *marshalReader) strN(n int) (string, error) {
	s, err := r.take(n)
	if err != nil {
		return "", err
	}
	return string(s), nil
}

func (r *marshalReader) seq(n int) ([]any, error) {
	if n < 0 || n > len(r.b) {
		return nil, errors.New("marshal : taille de séquence invalide")
	}
	out := make([]any, 0, n)
	for i := 0; i < n; i++ {
		o, err := r.obj(1)
		if err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	return out, nil
}

func asString(v any) string {
	switch t := v.(type) {
	case string:
		return t
	case pyBytes:
		return string(t)
	}
	return ""
}

func (r *marshalReader) strTuple(what string) ([]string, error) {
	o, err := r.obj(1)
	if err != nil {
		return nil, err
	}
	l, ok := o.([]any)
	if !ok {
		return nil, fmt.Errorf("marshal : %s attendu (tuple)", what)
	}
	res := make([]string, len(l))
	for i, x := range l {
		res[i] = asString(x)
	}
	return res, nil
}

func (r *marshalReader) readCode() (*Code, error) {
	c := &Code{}
	var err error
	fields := []*int{&c.ArgCount, &c.PosOnly, &c.KwOnly, &c.StackSize, &c.Flags}
	for _, f := range fields {
		if *f, err = r.i32(); err != nil {
			return nil, err
		}
	}
	o, err := r.obj(1)
	if err != nil {
		return nil, err
	}
	bc, ok := o.(pyBytes)
	if !ok {
		return nil, errors.New("marshal : co_code invalide")
	}
	c.Code = []byte(bc)
	o, err = r.obj(1)
	if err != nil {
		return nil, err
	}
	c.Consts, _ = o.([]any)
	if c.Names, err = r.strTuple("co_names"); err != nil {
		return nil, err
	}
	if c.LocalsPlus, err = r.strTuple("co_localsplusnames"); err != nil {
		return nil, err
	}
	o, err = r.obj(1)
	if err != nil {
		return nil, err
	}
	kb, _ := o.(pyBytes)
	c.LocalsKinds = []byte(kb)
	for _, p := range []*string{&c.Filename, &c.Name, &c.QualName} {
		o, err = r.obj(1)
		if err != nil {
			return nil, err
		}
		*p = asString(o)
	}
	if c.FirstLine, err = r.i32(); err != nil {
		return nil, err
	}
	o, err = r.obj(1)
	if err != nil {
		return nil, err
	}
	lt, _ := o.(pyBytes)
	c.LineTable = []byte(lt)
	o, err = r.obj(1)
	if err != nil {
		return nil, err
	}
	et, _ := o.(pyBytes)
	c.ExcTable = []byte(et)
	return c, nil
}

func (r *marshalReader) obj(depth int) (any, error) {
	if depth > 400 {
		return nil, errors.New("marshal : imbrication trop profonde")
	}
	c, err := r.u8()
	if err != nil {
		return nil, err
	}
	isRef := c&0x80 != 0
	t := byte(c &^ 0x80)
	idx := -1
	if isRef {
		idx = len(r.refs)
		r.refs = append(r.refs, nil)
	}

	var v any
	switch t {
	case '0':
		v = null{}
	case 'N':
		v = pyNone{}
	case '.':
		v = pyEllipsis{}
	case 'S':
		v = pyNone{}
	case 'F':
		v = false
	case 'T':
		v = true
	case 'i':
		n, e := r.i32()
		v, err = int64(n), e
	case 'I':
		s, e := r.take(8)
		err = e
		if e == nil {
			v = int64(binary.LittleEndian.Uint64(s))
		}
	case 'l':
		n, e := r.i32()
		if e != nil {
			return nil, e
		}
		cnt := n
		if cnt < 0 {
			cnt = -cnt
		}
		digits := make([]uint16, cnt)
		for i := 0; i < cnt; i++ {
			s, e := r.take(2)
			if e != nil {
				return nil, e
			}
			digits[i] = binary.LittleEndian.Uint16(s)
		}
		x := new(big.Int)
		for i := cnt - 1; i >= 0; i-- {
			x.Lsh(x, 15)
			x.Or(x, big.NewInt(int64(digits[i])))
		}
		if n < 0 {
			x.Neg(x)
		}
		if x.IsInt64() {
			v = x.Int64()
		} else {
			v = x
		}
	case 'g':
		s, e := r.take(8)
		err = e
		if e == nil {
			v = math.Float64frombits(binary.LittleEndian.Uint64(s))
		}
	case 'y':
		s, e := r.take(16)
		err = e
		if e == nil {
			v = complex(math.Float64frombits(binary.LittleEndian.Uint64(s[:8])), math.Float64frombits(binary.LittleEndian.Uint64(s[8:])))
		}
	case 'f', 'x':
		n, e := r.u8()
		if e != nil {
			return nil, e
		}
		s, e := r.strN(n)
		if e != nil {
			return nil, e
		}
		f, _ := strconv.ParseFloat(s, 64)
		if t == 'x' {
			n2, e := r.u8()
			if e != nil {
				return nil, e
			}
			s2, e := r.strN(n2)
			if e != nil {
				return nil, e
			}
			f2, _ := strconv.ParseFloat(s2, 64)
			v = complex(f, f2)
		} else {
			v = f
		}
	case 's':
		n, e := r.i32()
		if e != nil {
			return nil, e
		}
		s, e := r.strN(n)
		v, err = pyBytes(s), e
	case 't', 'u', 'a', 'A':
		n, e := r.i32()
		if e != nil {
			return nil, e
		}
		v, err = r.strN(n)
	case 'z', 'Z':
		n, e := r.u8()
		if e != nil {
			return nil, e
		}
		v, err = r.strN(n)
	case '(', '[':
		n, e := r.i32()
		if e != nil {
			return nil, e
		}
		v, err = r.seq(n)
	case ')':
		n, e := r.u8()
		if e != nil {
			return nil, e
		}
		v, err = r.seq(n)
	case '<', '>':
		n, e := r.i32()
		if e != nil {
			return nil, e
		}
		l, e := r.seq(n)
		err = e
		v = pyFrozenSet(l)
	case '{':
		var d []pair
		for {
			k, e := r.obj(depth + 1)
			if e != nil {
				return nil, e
			}
			if _, end := k.(null); end {
				break
			}
			val, e := r.obj(depth + 1)
			if e != nil {
				return nil, e
			}
			d = append(d, pair{k, val})
		}
		v = d
	case 'c':
		v, err = r.readCode()
	case 'r':
		n, e := r.i32()
		if e != nil {
			return nil, e
		}
		if n < 0 || n >= len(r.refs) {
			return nil, errors.New("marshal : référence invalide")
		}
		v = r.refs[n]
	default:
		return nil, fmt.Errorf("marshal : type %q non supporté", t)
	}
	if err != nil {
		return nil, err
	}
	if idx >= 0 {
		r.refs[idx] = v
	}
	return v, nil
}

// loadPyc lit un fichier .pyc (en-tête de 16 octets pour Python ≥ 3.7).
func loadPyc(data []byte) (*Code, error) {
	if len(data) < 17 {
		return nil, errors.New("fichier .pyc trop court")
	}
	r := &marshalReader{b: data[16:]}
	o, err := r.obj(0)
	if err != nil {
		return nil, err
	}
	c, ok := o.(*Code)
	if !ok {
		return nil, errors.New("le .pyc ne contient pas d'objet code")
	}
	return c, nil
}

// ───────────── repr à la Python ─────────────

func pyStrRepr(s string) string {
	quote := '\''
	if strings.Contains(s, "'") && !strings.Contains(s, "\"") {
		quote = '"'
	}
	var b strings.Builder
	b.WriteRune(quote)
	for _, r := range s {
		switch {
		case r == quote || r == '\\':
			b.WriteByte('\\')
			b.WriteRune(r)
		case r == '\n':
			b.WriteString("\\n")
		case r == '\r':
			b.WriteString("\\r")
		case r == '\t':
			b.WriteString("\\t")
		case r < 0x20 || r == 0x7f:
			fmt.Fprintf(&b, "\\x%02x", r)
		case r < 0x7f:
			b.WriteRune(r)
		case unicode.IsPrint(r):
			b.WriteRune(r)
		case r <= 0xff:
			fmt.Fprintf(&b, "\\x%02x", r)
		case r <= 0xffff:
			fmt.Fprintf(&b, "\\u%04x", r)
		default:
			fmt.Fprintf(&b, "\\U%08x", r)
		}
	}
	b.WriteRune(quote)
	return b.String()
}

func pyBytesRepr(s string) string {
	quote := byte('\'')
	if strings.Contains(s, "'") && !strings.Contains(s, "\"") {
		quote = '"'
	}
	var b strings.Builder
	b.WriteByte('b')
	b.WriteByte(quote)
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == quote || c == '\\':
			b.WriteByte('\\')
			b.WriteByte(c)
		case c == '\n':
			b.WriteString("\\n")
		case c == '\r':
			b.WriteString("\\r")
		case c == '\t':
			b.WriteString("\\t")
		case c < 0x20 || c >= 0x7f:
			fmt.Fprintf(&b, "\\x%02x", c)
		default:
			b.WriteByte(c)
		}
	}
	b.WriteByte(quote)
	return b.String()
}

// pyFloatStr reproduit repr(float) de Python.
func pyFloatStr(f float64, addDot bool) string {
	if math.IsInf(f, 1) {
		return "inf"
	}
	if math.IsInf(f, -1) {
		return "-inf"
	}
	if math.IsNaN(f) {
		return "nan"
	}
	neg := math.Signbit(f)
	if neg {
		f = -f
	}
	e := strconv.FormatFloat(f, 'e', -1, 64) // d.ddddde±XX
	mant, expS, _ := strings.Cut(e, "e")
	exp, _ := strconv.Atoi(expS)
	digits := strings.Replace(mant, ".", "", 1)
	var out string
	if f == 0 {
		out = "0"
		if addDot {
			out = "0.0"
		}
	} else if exp >= -4 && exp < 16 {
		if exp >= 0 {
			if len(digits) <= exp+1 {
				out = digits + strings.Repeat("0", exp+1-len(digits))
				if addDot {
					out += ".0"
				}
			} else {
				out = digits[:exp+1] + "." + digits[exp+1:]
			}
		} else {
			out = "0." + strings.Repeat("0", -exp-1) + digits
		}
	} else {
		m := digits[:1]
		if len(digits) > 1 {
			m += "." + digits[1:]
		}
		sign := "+"
		if exp < 0 {
			sign = "-"
			exp = -exp
		}
		out = fmt.Sprintf("%se%s%02d", m, sign, exp)
	}
	if neg {
		out = "-" + out
	}
	return out
}

func pyRepr(v any) string {
	switch t := v.(type) {
	case nil:
		return "None"
	case pyNone:
		return "None"
	case pyEllipsis:
		return "..."
	case bool:
		if t {
			return "True"
		}
		return "False"
	case int64:
		return strconv.FormatInt(t, 10)
	case *big.Int:
		return t.String()
	case float64:
		if math.IsInf(t, 0) || math.IsNaN(t) {
			return "float('" + pyFloatStr(t, true) + "')"
		}
		return pyFloatStr(t, true)
	case complex128:
		re, im := real(t), imag(t)
		if re == 0 && !math.Signbit(re) {
			return pyFloatStr(im, false) + "j"
		}
		sign := "+"
		if im < 0 || math.Signbit(im) {
			sign = ""
		}
		return "(" + pyFloatStr(re, false) + sign + pyFloatStr(im, false) + "j)"
	case string:
		return pyStrRepr(t)
	case pyBytes:
		return pyBytesRepr(string(t))
	case []any:
		parts := make([]string, len(t))
		for i, x := range t {
			parts[i] = pyRepr(x)
		}
		if len(t) == 1 {
			return "(" + parts[0] + ",)"
		}
		return "(" + strings.Join(parts, ", ") + ")"
	case pyFrozenSet:
		if len(t) == 0 {
			return "frozenset()"
		}
		parts := make([]string, len(t))
		for i, x := range t {
			parts[i] = pyRepr(x)
		}
		return "frozenset({" + strings.Join(parts, ", ") + "})"
	case *Code:
		return "<code " + t.Name + ">"
	}
	return "None"
}