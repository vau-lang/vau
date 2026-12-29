package main

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

const identifierExtras = "!$%&*+-./:<=>?@^_~|"

func isLetter(c byte) bool { return c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' }
func isDigit(c byte) bool  { return c >= '0' && c <= '9' }

func isIdentifier(s string) bool {
	if s == "+" || s == "-" {
		return true
	}
	if s == "" || s[0] == '.' || s[0] == '+' || s[0] == '-' || isDigit(s[0]) {
		return false
	}
	for i := 0; i < len(s); i++ {
		if c := s[i]; !isLetter(c) && !isDigit(c) && strings.IndexByte(identifierExtras, c) < 0 {
			return false
		}
	}
	return true
}

var charNames = map[string]rune{
	"newline": '\n', "space": ' ', "tab": '\t', "return": '\r', "nul": 0,
	"null": 0, "alarm": 7, "backspace": 8, "delete": 127, "escape": 27,
	"page": '\f', "vtab": '\v',
}

type reader struct {
	src   string
	i     int
	lines bool // whether each list is given its line
}

// space answers the width of the white space at i, or 0.
func (r *reader) space() int {
	c := r.src[r.i]
	if c < utf8.RuneSelf {
		if c == ' ' || c >= '\t' && c <= '\r' {
			return 1
		}
		return 0
	}
	p, n := utf8.DecodeRuneInString(r.src[r.i:])
	if p == '\ufeff' || unicode.IsSpace(p) && p != '\u0085' {
		return n
	}
	return 0
}
func (r *reader) delimiter() bool {
	return strings.IndexByte("()\";", r.src[r.i]) >= 0 || r.space() > 0
}

// more skips white space and comments and says whether anything is left.
func (r *reader) more() bool {
	for r.i < len(r.src) {
		if n := r.space(); n > 0 {
			r.i += n
		} else if r.src[r.i] == ';' {
			if n := strings.IndexByte(r.src[r.i:], '\n'); n >= 0 {
				r.i += n
			} else {
				r.i = len(r.src)
			}
		} else {
			return true
		}
	}
	return false
}

func (r *reader) datum() Value {
	if !r.more() {
		fail("read: unexpected end")
	}
	switch c := r.src[r.i]; c {
	case '#':
		if strings.HasPrefix(r.src[r.i:], `#\`) {
			r.i += 2
			return r.char()
		}
		if strings.HasPrefix(r.src[r.i:], "#(") {
			fail("read: illegal lexeme #(")
		}
	case '\'', '`', ',':
		fail("read: illegal lexeme " + string(rune(c)))
	case '(':
		at := r.i
		r.i++
		v := r.list()
		if p, ok := v.(*Pair); ok && r.lines {
			p.line = int32(1 + strings.Count(r.src[:at], "\n"))
		}
		return v
	case ')':
		fail("read: unexpected )")
	case '"':
		r.i++
		return constStr(r.str())
	}
	return r.atom()
}

func (r *reader) list() Value {
	var items []Value
	for {
		if !r.more() {
			fail("read: unclosed list")
		}
		if r.src[r.i] == ')' {
			r.i++
			return list(items...)
		}
		if r.src[r.i] == '.' {
			r.i++
			if r.i >= len(r.src) || r.delimiter() {
				if len(items) == 0 {
					fail("read: leading dot")
				}
				tail := r.datum()
				if !r.more() || r.src[r.i] != ')' {
					fail("read: bad dotted list")
				}
				r.i++
				return listTail(items, tail)
			}
			r.i--
		}
		items = append(items, r.datum())
	}
}

func (r *reader) char() Value {
	if r.i >= len(r.src) {
		fail("read: bad char literal")
	}
	start := r.i
	for r.i < len(r.src) && (isLetter(r.src[r.i]) || isDigit(r.src[r.i])) {
		r.i++
	}
	tok := r.src[start:r.i]
	if tok == "" {
		c, n := utf8.DecodeRuneInString(r.src[r.i:])
		r.i += n
		return Char(c)
	}
	if len(tok) == 1 {
		return Char(tok[0])
	}
	c, ok := charNames[strings.ToLower(tok)]
	if !ok {
		fail("read: unknown char name " + tok)
	}
	return Char(c)
}

func (r *reader) str() string {
	var b strings.Builder
	for r.i < len(r.src) {
		c := r.src[r.i]
		r.i++
		if c == '"' {
			return b.String()
		}
		if c != '\\' {
			b.WriteByte(c)
			continue
		}
		if r.i >= len(r.src) {
			break
		}
		c = r.src[r.i]
		r.i++
		if c == 'u' {
			b.WriteRune(r.hex4())
			continue
		}
		k := strings.IndexByte(`ntrbf"\/`, c)
		if k < 0 {
			fail("read: bad string escape")
		}
		b.WriteByte("\n\t\r\b\f\"\\/"[k])
	}
	fail("read: unclosed string")
	return ""
}

func (r *reader) hex4() rune {
	var n rune
	for k := 0; k < 4; k++ {
		d := -1
		if r.i < len(r.src) {
			d = strings.IndexByte("0123456789abcdef", r.src[r.i]|0x20)
			if isDigit(r.src[r.i]) {
				d = int(r.src[r.i] - '0')
			} else if d < 10 {
				d = -1
			}
		}
		if d < 0 {
			fail("read: bad string escape")
		}
		n = n*16 + rune(d)
		r.i++
	}
	// Two escapes may spell one code point above #xffff.
	if n >= 0xd800 && n < 0xdc00 && strings.HasPrefix(r.src[r.i:], `\u`) {
		save := r.i
		r.i += 2
		if low := r.hex4(); low >= 0xdc00 && low < 0xe000 {
			return (n-0xd800)<<10 + (low - 0xdc00) + 0x10000
		}
		r.i = save
	}
	return n
}

func (r *reader) atom() Value {
	start := r.i
	for r.i < len(r.src) && !r.delimiter() {
		_, n := utf8.DecodeRuneInString(r.src[r.i:])
		r.i += n
	}
	s := r.src[start:r.i]
	switch strings.ToLower(s) {
	case "#t":
		return true
	case "#f":
		return false
	case "#ignore":
		return Ignore
	case "#inert":
		return Inert
	}
	if n := parseNumber(s, 0); n != nil {
		return n
	}
	if !isIdentifier(s) {
		fail("read: bad token " + s)
	}
	return intern(s)
}

func readAll(src string) []Value { return (&reader{src: src}).all() }

// readLines is readAll for a program whose run is to be shown beside its source.
func readLines(src string) []Value { return (&reader{src: src, lines: true}).all() }

func (r *reader) all() []Value {
	var out []Value
	for r.more() {
		out = append(out, r.datum())
	}
	return out
}
