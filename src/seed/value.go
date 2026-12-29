// Values of the seed host.
//
// The seed supplies the 132 names that src/kernel/self.vau stands on: storage,
// numbers, strings, the reader and printer, files, and the first evaluator.
// Everything else in vau is written in vau.
package main

import (
	"math/big"
	"strings"
	"unicode/utf8"
)

// Value is one of: bool, Int, *big.Int, *big.Rat, Flo, Char, *Sym, *Str,
// *Pair, *Env, *Comb, *Encap, *Special.  A *big.Int never fits an Int and a
// *big.Rat is never a whole number, so each number has one representation.
type Value any

type Special struct{ text string }

var (
	Nil         = &Special{"()"}
	Inert       = &Special{"#inert"}
	Ignore      = &Special{"#ignore"}
	ExactPosInf = &Special{"#e+infinity"}
	ExactNegInf = &Special{"#e-infinity"}
	Undefined   = &Special{"#undefined"}
	NoPrimary   = &Special{"#real"}
	errorCont   = &Special{"#<continuation>"}
)

type Int int64
type Flo float64
type Char rune

type Sym struct {
	name string
	// The seed has one ground environment; its bindings live in the symbols.
	ground Value
}

var symtab = map[string]*Sym{}

// R-1RK 2: case is not significant for identifiers.
func intern(name string) *Sym {
	if s := symtab[name]; s != nil {
		return s
	}
	key := strings.ToLower(name)
	s := symtab[key]
	if s == nil {
		s = &Sym{name: key}
		symtab[key] = s
	}
	return s
}

type Pair struct {
	car, cdr  Value
	immutable bool
	line      int32 // where a list of a program begins, or 0; see readLines
}

func cons(a, d Value) *Pair { return &Pair{car: a, cdr: d} }

func list(xs ...Value) Value { return listTail(xs, Nil) }

func listTail(xs []Value, tail Value) Value {
	for i := len(xs) - 1; i >= 0; i-- {
		tail = cons(xs[i], tail)
	}
	return tail
}

func toSlice(x Value) []Value {
	var out []Value
	for {
		p, ok := x.(*Pair)
		if !ok {
			break
		}
		out = append(out, p.car)
		x = p.cdr
	}
	if x != Value(Nil) {
		failWith("proper list required", x)
	}
	return out
}

// Str is a string of code points.  Literals and symbol names are immutable;
// immutable strings with the same text are the same object to eq?.
type Str struct {
	text    string
	runes   []rune // only for text that is not ASCII, made on demand
	ascii   int8   // 0 not yet known, 1 yes, -1 no
	mutable bool
}

func constStr(s string) *Str { return &Str{text: s} }

// The empty string has nothing to mutate, so it is always immutable.
func newStr(s string) *Str { return &Str{text: s, mutable: len(s) > 0} }

func (s *Str) isASCII() bool {
	if s.ascii == 0 {
		s.ascii = 1
		for i := 0; i < len(s.text); i++ {
			if s.text[i] >= utf8.RuneSelf {
				s.ascii = -1
				break
			}
		}
	}
	return s.ascii > 0
}
func (s *Str) points() []rune {
	if s.runes == nil {
		s.runes = []rune(s.text)
	}
	return s.runes
}
func (s *Str) length() int {
	if s.isASCII() {
		return len(s.text)
	}
	return len(s.points())
}
func (s *Str) at(i int) Char {
	if s.isASCII() {
		return Char(s.text[i])
	}
	return Char(s.points()[i])
}
func (s *Str) slice(from, to int) string {
	if s.isASCII() {
		return s.text[from:to]
	}
	return string(s.points()[from:to])
}
func (s *Str) set(text string) { s.text, s.runes, s.ascii = text, nil, 0 }

// tail is the immutable rest of s after n bytes, without copying.
func (s *Str) tail(n int) *Str {
	t := &Str{text: s.text[n:]}
	if s.ascii > 0 {
		t.ascii = 1
	}
	return t
}

type brand struct{ _ byte }

type Encap struct {
	brand *brand
	value Value
	frame *Frame // set for target environments by %seed-env-register!
}

// Problem is the seed's error: a message, and the value vau code sees.
type Problem struct {
	msg    string
	value  Value
	budget bool
}

func fail(msg string) Value { panic(&Problem{msg: msg, value: constStr(msg)}) }
func failWith(msg string, v Value) Value {
	panic(&Problem{msg: msg, value: v})
}
func targetError(v Value) Value { return failWith("target error", v) }

func problem(kind string, v Value) Value {
	return list(intern("problem"), intern(kind), v)
}

func isNumber(v Value) bool {
	switch v := v.(type) {
	case Int, Flo, *big.Int, *big.Rat:
		return true
	case *Special:
		return v == ExactPosInf || v == ExactNegInf || v == Undefined || v == NoPrimary
	}
	return false
}
