package main

import (
	"errors"
	"io/fs"
	"math"
	"math/big"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"unicode/utf8"
)

// This file is the primitive algebra/platform floor and the sealed fast door.
// It is not a second evaluator or language: core semantics live in self.vau,
// and the door only runs derived pure terms behind its allowlist and result
// boundary.
func primitive(k kind, fn func([]Value) Value) *Comb {
	return &Comb{kind: kAp, inner: &Comb{kind: k, fn: fn}}
}
func define(name string, fn func([]Value) Value) {
	intern(name).ground = primitive(kPrim, fn)
}

// defineEnv defines a primitive that needs the calling environment, such as
// the sealed door, whose state belongs to the world reached through env.
func defineEnv(name string, fn func([]Value, *Env) Value) {
	intern(name).ground = &Comb{kind: kPrim, withEnv: true, fnEnv: fn}
}

// arity defines a primitive that takes exactly n arguments.
func arity(n int, name, complaint string, fn func([]Value) Value) {
	define(name, func(a []Value) Value {
		if len(a) != n {
			fail(complaint)
		}
		return fn(a)
	})
}

// predicate defines a type predicate on one or more arguments.
func predicate(name string, test func(Value) bool) {
	define(name, func(a []Value) Value {
		if len(a) < 1 {
			fail("shape: " + name)
		}
		return all(a, test)
	})
}
func all(a []Value, test func(Value) bool) bool {
	for _, x := range a {
		if !test(x) {
			return false
		}
	}
	return true
}
func is[T any](v Value) bool { _, ok := v.(T); return ok }
func same(x Value) func(Value) bool {
	return func(v Value) bool { return v == x }
}

// eq is identity, except that numbers and immutable strings are values.
func eq(a, b Value) bool {
	if a == b {
		return true
	}
	if x, ok := a.(*Str); ok {
		y, ok := b.(*Str)
		return ok && !x.mutable && !y.mutable && x.text == y.text
	}
	return isNumber(a) && isNumber(b) && !noPrimary(a) && !noPrimary(b) &&
		isExact(a) == isExact(b) && compare(a, b) == 0
}

func text(name string, v Value) *Str {
	s, ok := v.(*Str)
	if !ok {
		fail(name)
	}
	return s
}

// index reads a whole number small enough to use as a position.
func index(name string, v Value) int {
	switch n := v.(type) {
	case Int:
		return int(n)
	case Flo:
		if w := whole(n); w != nil && w.IsInt64() {
			return int(w.Int64())
		}
	}
	fail(name)
	return 0
}
func immutableText(name string, v Value) *Str {
	s := text(name, v)
	if s.mutable {
		fail(name)
	}
	return s
}
func numberBase(name string, v Value) int {
	if w := whole(v); w != nil && w.IsInt64() {
		if b := w.Int64(); b == 2 || b == 8 || b == 10 || b == 16 {
			return int(b)
		}
	}
	fail(name)
	return 0
}

// atLine is the line of the last combination evaluated that has one.
var atLine int32

func copyImmutable(x Value) Value {
	memo := map[*Pair]*Pair{}
	var walk func(Value) Value
	walk = func(x Value) Value {
		p, ok := x.(*Pair)
		if !ok || p.immutable {
			return x
		}
		if q := memo[p]; q != nil {
			return q
		}
		first := &Pair{immutable: true, line: p.line}
		q := first
		for {
			memo[p] = q
			q.car = walk(p.car)
			next, ok := p.cdr.(*Pair)
			if !ok || next.immutable {
				q.cdr = p.cdr
				return first
			}
			if done := memo[next]; done != nil {
				q.cdr = done
				return first
			}
			r := &Pair{immutable: true, line: next.line}
			q.cdr = r
			p, q = next, r
		}
	}
	return walk(x)
}

// fileError words a failure as a code, its meaning, and the file.
func fileError(err error, path string) string {
	var no syscall.Errno
	if errors.As(err, &no) {
		words := map[syscall.Errno]string{
			syscall.ENOENT:  "ENOENT: no such file or directory",
			syscall.EACCES:  "EACCES: permission denied",
			syscall.EISDIR:  "EISDIR: illegal operation on a directory",
			syscall.ENOTDIR: "ENOTDIR: not a directory",
		}[no]
		if words != "" {
			return words + ", open '" + path + "'"
		}
	}
	return err.Error()
}
func readText(path string) (string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	return strings.ToValidUTF8(string(b), "\ufffd"), nil
}

// doorState is one world's sealed door: the seed environment where self.vau
// was loaded, the allowlist, and the compiled-term cache.  Each world owns its
// state, so two worlds in one process cannot overwrite each other's allowlist
// or share cached terms.
type doorState struct {
	mu    sync.Mutex
	env   *Env
	allow map[*Sym]bool
	byPtr map[*Pair]*seedTermEntry
	byKey map[string]*seedTermEntry
}

// seedEvalMu serializes the seed evaluator's global stack and step counter
// while a door call runs; door state itself is still per world.
var seedEvalMu sync.Mutex

func newDoor(env *Env) *doorState {
	return &doorState{
		env:   env,
		allow: env.allow,
		byPtr: map[*Pair]*seedTermEntry{},
		byKey: map[string]*seedTermEntry{},
	}
}

// doorOf finds the world's door through the environment chain of a primitive call.
func doorOf(env *Env) *doorState {
	for e := env; e != nil; e = e.parent {
		if e.door != nil {
			return e.door
		}
	}
	return nil
}

// seedResultOK says a value can cross the door: only data, never a seed
// combiner, environment, encapsulation or continuation, alone or inside pairs.
// Unknown host value types are refused by default.
func seedResultOK(v Value) bool {
	seen := map[*Pair]bool{}
	n := 0
	var ok func(Value) bool
	ok = func(v Value) bool {
		n++
		if n > 100000 {
			return false
		}
		switch x := v.(type) {
		case *Pair:
			if seen[x] {
				return true
			}
			seen[x] = true
			return ok(x.car) && ok(x.cdr)
		case bool, Int, Flo, Char, *Sym, *Str, *big.Int, *big.Rat:
			return true
		case *Special:
			return x == Nil || x == Inert || x == Ignore || x == ExactPosInf || x == ExactNegInf
		default:
			return false
		}
	}
	return ok(v)
}

// seedTermStatic reports whether a term cannot change under mutation, so the
// pointer-keyed compile cache is safe for it.  Mutable terms are keyed by
// their current structure on every call instead.
func seedTermStatic(v Value) bool {
	seen := map[*Pair]bool{}
	n := 0
	var ok func(Value) bool
	ok = func(v Value) bool {
		n++
		if n > 100000 {
			return false
		}
		switch x := v.(type) {
		case *Pair:
			if !x.immutable || seen[x] {
				return false
			}
			seen[x] = true
			return ok(x.car) && ok(x.cdr)
		case *Str:
			return !x.mutable
		default:
			return true
		}
	}
	return ok(v)
}

func (d *doorState) run(term, args Value) (res Value) {
	if d == nil {
		return list(false)
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.env == nil {
		return list(false)
	}
	seedEvalMu.Lock()
	defer seedEvalMu.Unlock()
	return d.runLocked(term, args)
}

func (d *doorState) runLocked(term, args Value) (res Value) {
	base := len(stack)
	defer func() {
		if r := recover(); r != nil {
			_, ok := r.(*Problem)
			if !ok {
				panic(r)
			}
			drop(base)
			res = list(false)
		}
	}()
	if !seedResultOK(args) {
		return list(false)
	}
	c, ok := d.compiledLocked(term)
	if !ok {
		return list(false)
	}
	v := apply(c, args, &Env{parent: d.env.parent, door: d})
	if v == Value(NoPrimary) || v == Value(Undefined) || !seedResultOK(v) {
		return list(false)
	}
	return list(true, v)
}

// compiledLocked caches the combiner a derived term evaluates to in the door.
// The term is looked up by pair identity first only when it is frozen immutable,
// then by structural key, so a template built once is compiled once and an
// equal fresh template still hits.  %seed-admit clears the cache because it
// replaces the door allowlist.
type seedTermEntry struct{ comb *Comb }

const seedCacheMax = 512

func seedTermKey(v Value) (string, bool) {
	var b strings.Builder
	seen := map[*Pair]bool{}
	n := 0
	var walk func(Value) bool
	walk = func(x Value) bool {
		n++
		if n > 4096 {
			return false
		}
		switch y := x.(type) {
		case *Sym:
			b.WriteString("s")
			b.WriteString(y.name)
			b.WriteByte(';')
		case bool:
			if y {
				b.WriteString("b1;")
			} else {
				b.WriteString("b0;")
			}
		case Int:
			b.WriteString("i")
			b.WriteString(strconv.FormatInt(int64(y), 10))
			b.WriteByte(';')
		case Flo:
			b.WriteString("f")
			b.WriteString(strconv.FormatFloat(float64(y), 'g', -1, 64))
			b.WriteByte(';')
		case Char:
			b.WriteString("c")
			b.WriteString(strconv.FormatInt(int64(y), 10))
			b.WriteByte(';')
		case *big.Int:
			b.WriteString("i")
			b.WriteString(y.String())
			b.WriteByte(';')
		case *big.Rat:
			b.WriteString("r")
			b.WriteString(y.String())
			b.WriteByte(';')
		case *Str:
			b.WriteString("q")
			b.WriteString(strconv.Itoa(len(y.text)))
			b.WriteByte(':')
			b.WriteString(y.text)
			b.WriteByte(';')
		case *Pair:
			if seen[y] {
				return false
			}
			seen[y] = true
			b.WriteString("(")
			if !walk(y.car) {
				return false
			}
			b.WriteByte('.')
			if !walk(y.cdr) {
				return false
			}
			b.WriteString(")")
		case *Special:
			switch y {
			case Nil:
				b.WriteString("n;")
			case Inert:
				b.WriteString("t;")
			case Ignore:
				b.WriteString("g;")
			case ExactPosInf:
				b.WriteString("i+inf;")
			case ExactNegInf:
				b.WriteString("i-inf;")
			default:
				return false
			}
		default:
			return false
		}
		return true
	}
	if !walk(v) {
		return "", false
	}
	return b.String(), true
}

func (d *doorState) compiledLocked(term Value) (*Comb, bool) {
	if d.env == nil {
		return nil, false
	}
	static := seedTermStatic(term)
	if p, ok := term.(*Pair); ok && static {
		if e, ok := d.byPtr[p]; ok {
			return e.comb, true
		}
	}
	key, keyOK := "", false
	if len(d.byKey) > 0 {
		key, keyOK = seedTermKey(term)
		if keyOK {
			if e, ok := d.byKey[key]; ok {
				return e.comb, true
			}
		}
	}
	door := &Env{parent: d.env.parent, allow: d.allow, door: d}
	c, ok := eval(term, door).(*Comb)
	if !ok {
		return nil, false
	}
	if len(d.byPtr) >= seedCacheMax || len(d.byKey) >= seedCacheMax {
		d.byPtr = map[*Pair]*seedTermEntry{}
		d.byKey = map[string]*seedTermEntry{}
	}
	e := &seedTermEntry{comb: c}
	if p, ok := term.(*Pair); ok && static {
		d.byPtr[p] = e
	}
	if !keyOK {
		key, keyOK = seedTermKey(term)
	}
	if keyOK {
		d.byKey[key] = e
	}
	return c, true
}

func (d *doorState) setAllow(allow map[*Sym]bool) bool {
	if d == nil {
		return false
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.env == nil {
		return false
	}
	d.allow = allow
	d.env.allow = allow
	d.byPtr = map[*Pair]*seedTermEntry{}
	d.byKey = map[string]*seedTermEntry{}
	return true
}

// cacheSize reports the number of pointer and structural cache rows.
func (d *doorState) cacheSize() (int, int) {
	if d == nil {
		return 0, 0
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	return len(d.byPtr), len(d.byKey)
}

func makeGround() *Env {
	for name, k := range map[string]kind{"$if": kIf, "$vau": kVau, "$define!": kDefine, "%lambda-op": kLambda, "%let1": kLet1} {
		intern(name).ground = &Comb{kind: k}
	}
	intern("eval").ground = primitive(kEval, nil)

	// pairs
	arity(2, "cons", "shape: cons", func(a []Value) Value { return cons(a[0], a[1]) })
	part := func(name string, get func(*Pair) Value) {
		define(name, func(a []Value) Value {
			if len(a) == 1 {
				if p, ok := a[0].(*Pair); ok {
					return get(p)
				}
			}
			return fail(name)
		})
	}
	part("car", func(p *Pair) Value { return p.car })
	part("cdr", func(p *Pair) Value { return p.cdr })
	setPart := func(name string, set func(*Pair, Value)) {
		define(name, func(a []Value) Value {
			if len(a) == 2 {
				if p, ok := a[0].(*Pair); ok && !p.immutable {
					set(p, a[1])
					return Inert
				}
			}
			return fail(name)
		})
	}
	setPart("set-car!", func(p *Pair, v Value) { p.car = v })
	setPart("set-cdr!", func(p *Pair, v Value) { p.cdr = v })
	arity(1, "copy-es-immutable", "shape: copy-es-immutable", func(a []Value) Value { return copyImmutable(a[0]) })

	// types
	define("eq?", func(a []Value) Value {
		if len(a) < 2 {
			fail("shape: eq?")
		}
		for _, x := range a[1:] {
			if !eq(a[0], x) {
				return false
			}
		}
		return true
	})
	predicate("pair?", is[*Pair])
	predicate("null?", same(Nil))
	predicate("symbol?", is[*Sym])
	predicate("boolean?", is[bool])
	predicate("inert?", same(Inert))
	predicate("ignore?", same(Ignore))
	predicate("environment?", is[*Env])
	predicate("number?", isNumber)
	predicate("string?", is[*Str])
	predicate("char?", is[Char])
	predicate("%encapsulation?", is[*Encap])
	predicate("applicative?", func(v Value) bool { c, ok := v.(*Comb); return ok && c.kind == kAp })
	predicate("operative?", func(v Value) bool { c, ok := v.(*Comb); return ok && c.kind != kAp })
	define("exact?", func(a []Value) Value { return len(a) > 0 && all(a, isExact) })
	define("inexact?", func(a []Value) Value { return len(a) > 0 && all(a, isInexact) })

	// environments, combiners, encapsulations
	define("make-environment", func(a []Value) Value {
		e := &Env{}
		for i, x := range a {
			p, ok := x.(*Env)
			if !ok {
				fail("shape: make-environment")
			}
			if i == 0 {
				e.parent = p
			} else {
				e.others = append(e.others, p)
			}
		}
		return e
	})
	define("wrap", func(a []Value) Value {
		if len(a) == 1 {
			if c, ok := a[0].(*Comb); ok {
				return &Comb{kind: kAp, inner: c}
			}
		}
		return fail("shape: wrap")
	})
	define("unwrap", func(a []Value) Value {
		if len(a) == 1 {
			if c, ok := a[0].(*Comb); ok && c.kind == kAp {
				return c.inner
			}
		}
		return fail("shape: unwrap")
	})
	encapType := func([]Value) Value {
		b := &brand{}
		mine := func(v Value) bool { e, ok := v.(*Encap); return ok && e.brand == b }
		return list(
			primitive(kPrim, func(a []Value) Value {
				if len(a) != 1 {
					fail("seal")
				}
				return &Encap{brand: b, value: a[0]}
			}),
			primitive(kPrim, func(a []Value) Value { return all(a, mine) }),
			primitive(kPrim, func(a []Value) Value {
				if len(a) != 1 || !mine(a[0]) {
					fail("open")
				}
				return a[0].(*Encap).value
			}))
	}
	define("make-encapsulation-type", encapType)
	// Raw host tools for the inner evaluator's own %make-target-enctype; a
	// depth-2 evaluator must wrap these once in its own combiner brand.
	define("%seed-make-encapsulation-type", encapType)

	definePrimitiveNumbers()
	defineStrings()
	defineFrames()

	// reading, printing, files
	arity(1, "%seed-object->string", "shape: %seed-object->string", func(a []Value) Value { return constStr(print(a[0])) })
	arity(1, "%seed-string->object", "shape: %seed-string->object", func(a []Value) Value {
		forms := readAll(immutableText("shape: %seed-string->object", a[0]).text)
		if len(forms) == 0 {
			fail("read: no datum")
		}
		return forms[0]
	})
	arity(1, "%seed-read-one", "shape: %seed-read-one", func(a []Value) Value {
		s := immutableText("shape: %seed-read-one", a[0])
		r := &reader{src: s.text}
		if !r.more() {
			return list(false)
		}
		form := r.datum()
		return list(true, form, s.tail(r.i))
	})
	arity(1, "%seed-file-read", "shape: %seed-file-read", func(a []Value) Value {
		s, err := readText(text("shape: %seed-file-read", a[0]).text)
		if err != nil {
			return false
		}
		return constStr(s)
	})
	arity(2, "%seed-file-write", "shape: %seed-file-write", func(a []Value) Value {
		path := text("shape: %seed-file-write", a[0]).text
		body := text("shape: %seed-file-write", a[1]).text
		if err := os.WriteFile(path, []byte(body), fs.FileMode(0o666)); err != nil {
			fail("file: " + fileError(err, path))
		}
		return true
	})
	defineEnv("%seed-run", func(a []Value, env *Env) Value {
		if len(a) != 2 {
			fail("shape: %seed-run")
		}
		return doorOf(env).run(a[0], a[1])
	})
	defineEnv("%seed-admit", func(a []Value, env *Env) Value {
		if len(a) != 1 {
			fail("shape: %seed-admit")
		}
		d := doorOf(env)
		if d == nil {
			return false
		}
		allow := map[*Sym]bool{}
		for x := a[0]; x != Value(Nil); {
			p, ok := x.(*Pair)
			if !ok {
				fail("shape: %seed-admit")
			}
			s, ok := p.car.(*Sym)
			if !ok {
				fail("shape: %seed-admit")
			}
			allow[s] = true
			x = p.cdr
		}
		return d.setAllow(allow)
	})
	arity(1, "%seed-file-delete", "shape: %seed-file-delete", func(a []Value) Value {
		path := text("shape: %seed-file-delete", a[0]).text
		if st, err := os.Lstat(path); err != nil || st.IsDir() {
			return false
		}
		return os.Remove(path) == nil
	})

	// control
	arity(1, "%seed-head", "shape: %seed-head", func(a []Value) Value {
		p := a[0].(*Pair)
		if p.line != 0 {
			atLine = p.line
		}
		return p.car
	})
	define("%seed-line", func(a []Value) Value {
		if len(a) == 1 {
			atLine = int32(intOf(a[0]))
			return Inert
		}
		return integer(int64(atLine))
	})
	arity(0, "%seed-steps", "shape: %seed-steps", func([]Value) Value { return integer(steps) })
	arity(1, "%seed-throw", "shape: %seed-throw", func(a []Value) Value { return targetError(a[0]) })
	define("%seed-try", func(a []Value) Value {
		if len(a) == 1 {
			if c, ok := a[0].(*Comb); ok {
				return try(c)
			}
		}
		return fail("shape: %seed-try")
	})
	define("%seed-call-combiner", func(a []Value) Value {
		if len(a) == 2 {
			if c, ok := a[0].(*Comb); ok {
				return apply(c, a[1], &Env{})
			}
		}
		return fail("shape: %seed-call-combiner")
	})
	intern("error-continuation").ground = errorCont
	arity(2, "apply-continuation", "shape: apply-continuation", func(a []Value) Value {
		if a[0] == Value(errorCont) {
			failWith("vau error", a[1])
		}
		return fail("continuation not implemented in seed")
	})
	return &Env{ground: true}
}

func definePrimitiveNumbers() {
	fold := func(name string, f func(a, b Value) Value) {
		define(name, func(a []Value) Value {
			if len(a) < 2 || !all(a, isNumber) {
				fail("shape: " + name)
			}
			r := a[0]
			for _, x := range a[1:] {
				r = f(r, x)
			}
			return r
		})
	}
	fold("+", add)
	fold("-", sub)
	fold("*", mul)
	fold("/", div)
	chain := func(name string, ok func(int) bool) {
		define(name, func(a []Value) Value {
			if !all(a, isNumber) {
				fail("shape: " + name)
			}
			for i := 0; i+1 < len(a); i++ {
				if !ok(compare(a[i], a[i+1])) {
					return false
				}
			}
			return true
		})
	}
	chain("<", func(c int) bool { return c < 0 })
	chain("<=", func(c int) bool { return c <= 0 })
	chain(">", func(c int) bool { return c > 0 })
	chain(">=", func(c int) bool { return c >= 0 })
	define("=", func(a []Value) Value {
		if !all(a, isNumber) {
			fail("shape: =")
		}
		if unknownIn(a) != nil {
			fail("no primary value")
		}
		for _, x := range a[min(1, len(a)):] {
			if compare(x, a[0]) != 0 {
				return false
			}
		}
		return true
	})
	ratioPart := func(name string, part func(*big.Rat) *big.Int) {
		arity(1, name, name, func(a []Value) Value {
			if v := a[0]; isNumber(v) && (isInfinite(v) || noPrimary(v)) {
				failWith("number required", v)
			}
			r, exact := realRat(name, a[0])
			n := new(big.Int).Set(part(r))
			if exact {
				return bigInteger(n)
			}
			return Flo(bigFloat(n))
		})
	}
	ratioPart("numerator", (*big.Rat).Num)
	ratioPart("denominator", (*big.Rat).Denom)
	for i, name := range []string{"quotient", "remainder"} {
		arity(2, name, name, func(a []Value) Value {
			if !all(a, isNumber) {
				fail(name)
			}
			q, r := quoRem(name, a[0], a[1])
			return [2]Value{q, r}[i]
		})
	}
	arity(1, "%number-sum-list", "shape: +", func(a []Value) Value { return sumList(a[0]) })
	arity(1, "%number-mul-list", "shape: *", func(a []Value) Value { return productList(a[0]) })
	arity(2, "%number-cmp-chain", "shape: compare", func(a []Value) Value {
		return compareList(immutableText("shape: compare", a[0]).text, a[1])
	})

	one := func(name string, fn func(Value) Value) {
		arity(1, "%num-"+name, "shape: "+name, func(a []Value) Value { return fn(a[0]) })
	}
	one("floor", func(v Value) Value { return rounded("floor", v, floorRat, math.Floor) })
	one("ceiling", func(v Value) Value { return rounded("ceiling", v, ceilRat, math.Ceil) })
	one("truncate", func(v Value) Value { return rounded("truncate", v, truncRat, math.Trunc) })
	one("round", func(v Value) Value { return rounded("round", v, roundRat, math.RoundToEven) })
	arity(2, "%num-rationalize", "shape: rationalize", func(a []Value) Value { return rationalize(a[0], a[1]) })
	arity(2, "%num-simplest-rational", "shape: simplest-rational", func(a []Value) Value { return simplestRational(a[0], a[1]) })

	primary := func(name string, v Value) Value {
		if !isNumber(v) || noPrimary(v) {
			fail(name)
		}
		return v
	}
	one("real->exact", func(v Value) Value { return toExact("real->exact", primary("real->exact", v)) })
	one("real->inexact", func(v Value) Value {
		if !isNumber(v) {
			fail("real->inexact")
		}
		if isInexact(v) {
			return v
		}
		return inexact(float(v))
	})
	arity(3, "%num-make-inexact", "shape: make-inexact", func(a []Value) Value {
		if !all(a, func(v Value) bool { return isNumber(v) && v != Value(Undefined) }) {
			fail("make-inexact")
		}
		return inexact(float(a[1]))
	})
	// R-1RK 12.2: no bounds are tracked, so every inexact real spans both infinities.
	bounds := func(name string, lo, hi Value) {
		one(name, func(v Value) Value {
			if !isNumber(v) || v == Value(Undefined) {
				fail(name)
			}
			if isInexact(v) {
				return list(lo, hi)
			}
			return list(v, v)
		})
	}
	bounds("get-real-internal-bounds", Flo(math.Inf(-1)), Flo(math.Inf(1)))
	bounds("get-real-exact-bounds", ExactNegInf, ExactPosInf)
	one("get-real-internal-primary", func(v Value) Value { return primary("get-real-internal-primary", v) })
	one("get-real-exact-primary", func(v Value) Value {
		return toExact("real->exact", primary("get-real-exact-primary", v))
	})

	arg := func(name string, v Value) float64 { return float(primary(name, v)) }
	for name, f := range map[string]func(float64) float64{
		"exp": math.Exp, "log": math.Log, "sin": math.Sin, "cos": math.Cos,
		"tan": math.Tan, "asin": math.Asin, "acos": math.Acos,
	} {
		one(name, func(v Value) Value { return inexact(f(arg(name, v))) })
	}
	define("%num-atan", func(a []Value) Value {
		switch len(a) {
		case 1:
			return inexact(math.Atan(arg("atan", a[0])))
		case 2:
			return inexact(math.Atan2(arg("atan", a[0]), arg("atan", a[1])))
		}
		return fail("shape: atan")
	})
	one("sqrt", func(v Value) Value {
		x := arg("sqrt", v)
		if x < 0 {
			fail("sqrt")
		}
		return Flo(math.Sqrt(x))
	})
	arity(2, "%num-expt", "shape: expt", func(a []Value) Value { return expt(a[0], a[1]) })

	define("%num-number->string", func(a []Value) Value {
		if len(a) < 1 || len(a) > 2 || !isNumber(a[0]) {
			fail("shape: number->string")
		}
		base := 10
		if len(a) == 2 {
			base = numberBase("number->string base", a[1])
		}
		return constStr(numberText(a[0], base))
	})
	define("%num-string->number", func(a []Value) Value {
		if len(a) < 1 || len(a) > 2 {
			fail("shape: string->number")
		}
		s := immutableText("shape: string->number", a[0])
		base := 0
		if len(a) == 2 {
			base = numberBase("string->number base", a[1])
		}
		v := parseNumber(s.text, base)
		if v == nil {
			fail("string->number")
		}
		return v
	})
}

func joined(a []Value) string {
	var b strings.Builder
	for _, x := range a {
		b.WriteString(text("string-append", x).text)
	}
	return b.String()
}

func defineStrings() {
	arity(1, "string->symbol", "string->symbol", func(a []Value) Value {
		return intern(text("string->symbol", a[0]).text)
	})
	arity(1, "symbol->string", "symbol->string", func(a []Value) Value {
		s, ok := a[0].(*Sym)
		if !ok {
			fail("symbol->string")
		}
		return constStr(s.name)
	})
	define("string-append", func(a []Value) Value { return constStr(joined(a)) })
	arity(1, "%seed-string-append", "shape: string-append", func(a []Value) Value { return newStr(joined(toSlice(a[0]))) })
	cell := func(name, complaint string, take bool) {
		arity(1, name, complaint, func(a []Value) Value {
			p, ok := a[0].(*Pair)
			if !ok {
				fail(complaint)
			}
			s := immutableText(complaint, p.car)
			if s.text == "" {
				return false
			}
			c, n := utf8.DecodeRuneInString(s.text)
			if take {
				s.isASCII()
				p.car = s.tail(n)
			}
			return Char(c)
		})
	}
	cell("%seed-cell-read-char", "shape: read-char", true)
	cell("%seed-cell-peek-char", "shape: peek-char", false)
	arity(1, "string-length", "string-length", func(a []Value) Value {
		return integer(int64(text("string-length", a[0]).length()))
	})
	arity(3, "substring", "substring", func(a []Value) Value {
		s, from, to := text("substring", a[0]), index("substring", a[1]), index("substring", a[2])
		if from < 0 || to < from || to > s.length() {
			fail("substring")
		}
		return newStr(s.slice(from, to))
	})
	define("%seed-mutable-string?", func(a []Value) Value {
		return len(a) == 1 && is[*Str](a[0]) && a[0].(*Str).mutable
	})
	define("%seed-immutable-string?", func(a []Value) Value {
		return len(a) == 1 && is[*Str](a[0]) && !a[0].(*Str).mutable
	})
	define("string=?", func(a []Value) Value {
		if len(a) < 2 || !all(a, is[*Str]) {
			fail("string=?")
		}
		return all(a[1:], func(v Value) bool { return v.(*Str).text == a[0].(*Str).text })
	})
	orders := map[string]func(int) bool{
		"=?":  func(c int) bool { return c == 0 },
		"<?":  func(c int) bool { return c < 0 },
		"<=?": func(c int) bool { return c <= 0 },
		">?":  func(c int) bool { return c > 0 },
		">=?": func(c int) bool { return c >= 0 },
	}
	for op, ok := range orders {
		str := func(name string, fold func(string) string) {
			arity(2, name, name, func(a []Value) Value {
				x, y := text(name, a[0]).text, text(name, a[1]).text
				return ok(strings.Compare(fold(x), fold(y)))
			})
		}
		if op != "=?" {
			str("string"+op, func(s string) string { return s })
		}
		str("string-ci"+op, strings.ToLower)
		// char-ci compares like char here; core-self.vau folds the case first.
		for _, name := range []string{"char" + op, "char-ci" + op} {
			arity(2, name, name, func(a []Value) Value {
				x, xok := a[0].(Char)
				y, yok := a[1].(Char)
				if !xok || !yok {
					fail(name)
				}
				return ok(int(x) - int(y))
			})
		}
	}
	define("make-string", func(a []Value) Value {
		if len(a) < 1 || len(a) > 2 {
			fail("make-string")
		}
		fill := Char(' ')
		if len(a) == 2 {
			c, ok := a[1].(Char)
			if !ok {
				fail("make-string")
			}
			fill = c
		}
		n := index("make-string", a[0])
		if n < 0 {
			fail("make-string")
		}
		return newStr(strings.Repeat(string(rune(fill)), n))
	})
	change := func(name string, f func(string) string) {
		arity(1, name, name, func(a []Value) Value { return newStr(f(text(name, a[0]).text)) })
	}
	change("string-upcase", strings.ToUpper)
	change("string-downcase", strings.ToLower)
	change("string-foldcase", strings.ToLower)
	change("string-copy", func(s string) string { return s })
	change("string-titlecase", func(s string) string {
		b := []byte(s)
		for i, c := range b {
			if !isLetter(c) {
				continue
			}
			if i > 0 && isLetter(b[i-1]) {
				b[i] = c | 0x20
			} else {
				b[i] = c &^ 0x20
			}
		}
		return string(b)
	})
	arity(1, "string->immutable-string", "string->immutable-string", func(a []Value) Value {
		return constStr(text("string->immutable-string", a[0]).text)
	})
	position := func(name string, s *Str, v Value) int {
		k := index(name, v)
		if k < 0 || k >= s.length() {
			fail(name)
		}
		return k
	}
	arity(2, "string-ref", "string-ref", func(a []Value) Value {
		s := text("string-ref", a[0])
		return s.at(position("string-ref", s, a[1]))
	})
	mutableText := func(name string, v Value) *Str {
		s := text(name, v)
		if !s.mutable {
			fail(name)
		}
		return s
	}
	arity(3, "string-set!", "string-set!", func(a []Value) Value {
		s := mutableText("string-set!", a[0])
		c, ok := a[2].(Char)
		if !ok {
			fail("string-set!")
		}
		k := position("string-set!", s, a[1])
		s.set(s.slice(0, k) + string(rune(c)) + s.slice(k+1, s.length()))
		return Inert
	})
	arity(2, "string-fill!", "string-fill!", func(a []Value) Value {
		s := mutableText("string-fill!", a[0])
		c, ok := a[1].(Char)
		if !ok {
			fail("string-fill!")
		}
		s.set(strings.Repeat(string(rune(c)), s.length()))
		return Inert
	})
	arity(1, "string->list", "string->list", func(a []Value) Value {
		var out []Value
		for _, c := range text("string->list", a[0]).text {
			out = append(out, Char(c))
		}
		return list(out...)
	})
	arity(1, "list->string", "list->string", func(a []Value) Value {
		var b strings.Builder
		x, slow := a[0], a[0]
		for n := 0; ; n++ {
			p, ok := x.(*Pair)
			if !ok {
				break
			}
			c, ok := p.car.(Char)
			if !ok {
				fail("list->string")
			}
			b.WriteRune(rune(c))
			x = p.cdr
			if n%2 == 1 {
				slow = slow.(*Pair).cdr
			}
			if x == slow && is[*Pair](x) { // a cyclic list
				fail("list->string")
			}
		}
		if x != Value(Nil) {
			fail("list->string")
		}
		return newStr(b.String())
	})
	arity(1, "char->integer", "char->integer", func(a []Value) Value {
		c, ok := a[0].(Char)
		if !ok {
			fail("char->integer")
		}
		return integer(int64(c))
	})
	arity(1, "integer->char", "integer->char", func(a []Value) Value {
		k := index("integer->char", a[0])
		if k < 0 || k > utf8.MaxRune || !utf8.ValidRune(rune(k)) {
			fail("integer->char")
		}
		return Char(k)
	})
}

// ---- target environment frames --------------------------------------------
//
// A target environment is a sealed (bindings . parents) record whose bindings
// are mutable (key . value) pairs.  Frame indexes one record's bindings.

type Frame struct {
	record *Pair
	cells  []*Pair         // while there are few
	index  map[Value]*Pair // once there are many
}

func (f *Frame) find(key Value) *Pair {
	if f.index != nil {
		return f.index[key]
	}
	for _, c := range f.cells {
		if c.car == key {
			return c
		}
	}
	return nil
}
func (f *Frame) bind(key, v Value) {
	if c := f.find(key); c != nil {
		c.cdr = v
		return
	}
	f.insert(cons(key, v))
}
func (f *Frame) insert(c *Pair) {
	f.record.car = cons(c, f.record.car)
	if f.index != nil {
		f.index[c.car] = c
		return
	}
	f.cells = append(f.cells, c)
	if len(f.cells) > 12 {
		f.index = make(map[Value]*Pair, 32)
		for _, c := range f.cells {
			f.index[c.car] = c
		}
		f.cells = nil
	}
}

func frameOf(v Value) *Frame {
	if e, ok := v.(*Encap); ok && e.frame != nil {
		return e.frame
	}
	targetError(problem("type", list(v)))
	return nil
}

// findCell searches env and its ancestors, depth first (R-1RK 3.2).
func findCell(env, key Value, seen map[Value]bool) Value {
	for {
		f := frameOf(env)
		if c := f.find(key); c != nil {
			return c
		}
		parents := f.record.cdr
		p, ok := parents.(*Pair)
		if ok && seen == nil && p.cdr == Value(Nil) {
			env = p.car // one parent, by far the usual case
			continue
		}
		if seen == nil {
			seen = map[Value]bool{}
		}
		if seen[env] {
			return Nil
		}
		seen[env] = true
		visited := []*Pair{}
		for ok {
			if slices.Contains(visited, p) {
				return Nil
			}
			visited = append(visited, p)
			if hit := findCell(p.car, key, seen); hit != Value(Nil) {
				return hit
			}
			parents = p.cdr
			p, ok = parents.(*Pair)
		}
		if parents != Value(Nil) {
			failWith("shape: parents", parents)
		}
		return Nil
	}
}

func defineFrames() {
	define("%seed-env-register!", func(a []Value) Value {
		if len(a) == 1 {
			if e, ok := a[0].(*Encap); ok {
				if p, ok := e.value.(*Pair); ok {
					e.frame = &Frame{record: p}
					return e
				}
			}
		}
		return fail("shape: %seed-env-register!")
	})
	arity(2, "%seed-env-find", "shape: %seed-env-find", func(a []Value) Value { return findCell(a[0], a[1], nil) })
	arity(3, "%seed-env-bind!", "shape: %seed-env-bind!", func(a []Value) Value {
		frameOf(a[0]).bind(a[1], a[2])
		return Inert
	})
}
