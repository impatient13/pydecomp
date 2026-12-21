package main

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

type Code struct {
	Version, DerefBase                          int
	ArgCount, PosOnly, KwOnly, StackSize, Flags int
	Code                                        []byte
	Consts                                      []any
	Names                                       []string
	LocalsPlus                                  []string
	LocalsKinds                                 []byte
	Filename, Name, QualName                    string
	FirstLine                                   int
	LineTable, ExcTable                         []byte
}

type pair struct{ k, v any }
type null struct{}

type pySlice []any
type marshalReader struct {
	version int
	intern  []any
	b       []byte
	pos     int
	refs    []any
}

var errEOF = errors.New("marshal: unexpected EOF")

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
		return nil, errors.New("marshal: invalid sequence size")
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
		return nil, fmt.Errorf("marshal: expected tuple for %s", what)
	}
	res := make([]string, len(l))
	for i, x := range l {
		res[i] = asString(x)
	}
	return res, nil
}

func (r *marshalReader) readCode() (*Code, error) {
	v := r.version
	c := &Code{Version: v}
	var err error
	fields := []*int{&c.ArgCount}
	if v >= 308 {
		fields = append(fields, &c.PosOnly)
	}
	if v >= 300 {
		fields = append(fields, &c.KwOnly)
	}
	var nlocals int
	if v < 311 {
		fields = append(fields, &nlocals)
	}
	fields = append(fields, &c.StackSize, &c.Flags)
	if v < 103 {
		fields = nil
	} else if v < 105 {
		fields = []*int{&c.ArgCount, &nlocals, &c.Flags}
	}
	for _, f := range fields {
		if v < 203 {
			b, e := r.take(2)
			if e != nil {
				return nil, e
			}
			*f = int(binary.LittleEndian.Uint16(b))
			continue
		}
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
		return nil, errors.New("marshal: invalid co_code")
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
	if v >= 103 {
		if c.LocalsPlus, err = r.strTuple("co_localsplusnames"); err != nil {
			return nil, err
		}
	}
	names := []*string{&c.Filename, &c.Name}
	if v < 311 {
		c.DerefBase = len(c.LocalsPlus)
		if v >= 201 {
			free, e := r.strTuple("co_freevars")
			if e != nil {
				return nil, e
			}
			cells, e := r.strTuple("co_cellvars")
			if e != nil {
				return nil, e
			}
			c.LocalsPlus = append(append(c.LocalsPlus, cells...), free...)
			c.LocalsKinds = make([]byte, len(c.LocalsPlus))
			for i := len(c.LocalsPlus) - len(free); i < len(c.LocalsPlus); i++ {
				c.LocalsKinds[i] = 0x80
			}
		}
	} else {
		names = append(names, &c.QualName)
		o, err = r.obj(1)
		if err != nil {
			return nil, err
		}
		kb, _ := o.(pyBytes)
		c.LocalsKinds = []byte(kb)
	}
	for _, p := range names {
		o, err = r.obj(1)
		if err != nil {
			return nil, err
		}
		*p = asString(o)
	}
	if v < 105 {
		c.QualName = c.Name
		return c, nil
	}
	if v < 203 {
		b, e := r.take(2)
		if e != nil {
			return nil, e
		}
		c.FirstLine = int(binary.LittleEndian.Uint16(b))
	} else if c.FirstLine, err = r.i32(); err != nil {
		return nil, err
	}
	o, err = r.obj(1)
	if err != nil {
		return nil, err
	}
	lt, _ := o.(pyBytes)
	c.LineTable = []byte(lt)
	if v < 311 {
		c.QualName = c.Name
		return c, nil
	}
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
		return nil, errors.New("marshal: nesting too deep")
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
		if cnt < 0 || cnt > (len(r.b)-r.pos)/2 {
			return nil, errEOF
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
		if t == 't' && r.version < 304 && err == nil {
			r.intern = append(r.intern, v)
		}
	case 'R':
		i, e := r.i32()
		if e != nil || i < 0 || i >= len(r.intern) {
			return nil, errors.New("Invalid string reference")
		}
		v = r.intern[i]
	case ':':
		parts, e := r.seq(3)
		v, err = pySlice(parts), e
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
	case 'c', 'C':
		v, err = r.readCode()
	case 'r':
		n, e := r.i32()
		if e != nil {
			return nil, e
		}
		if n < 0 || n >= len(r.refs) {
			return nil, errors.New("marshal: invalid reference")
		}
		v = r.refs[n]
	default:
		return nil, fmt.Errorf("marshal: unsupported type %q", t)
	}
	if err != nil {
		return nil, err
	}
	if idx >= 0 {
		r.refs[idx] = v
	}
	return v, nil
}

func loadPyc(data []byte) (*Code, error) {
	if len(data) < 4 {
		return nil, errors.New("Invalid .pyc header")
	}
	magic := binary.LittleEndian.Uint16(data)
	v := 0
	for version, m := range magicByVersion {
		if magic == m {
			v = version
			break
		}
	}

	switch magic {
	case 0x9903:
		v = 101
	case 3350:
		v = 305
	case 62011:
		v = 203
	case 3372:
		v = 306
	case 3393:
		v = 307
	}
	suffix := binary.LittleEndian.Uint16(data[2:])
	if v >= 100 && v <= 102 && suffix != 0x99 || v >= 103 && suffix != 0x0a0d {
		return nil, errors.New("Invalid .pyc signature")
	}
	if v == 0 {
		return nil, fmt.Errorf("Unknown .pyc magic %d", magic)
	}
	size := headerSize(v)
	if len(data) <= size {
		return nil, errEOF
	}
	r := &marshalReader{version: v, b: data[size:]}
	o, err := r.obj(0)
	if err != nil {
		return nil, err
	}
	c, ok := o.(*Code)
	if !ok {
		return nil, errors.New("Missing code object")
	}
	return c, nil
}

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
	e := strconv.FormatFloat(f, 'e', -1, 64)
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
	case pySlice:
		return "slice(" + pyRepr(t[0]) + ", " + pyRepr(t[1]) + ", " + pyRepr(t[2]) + ")"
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
