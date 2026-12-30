package main

import "strconv"

// This file is the bootstrap evaluator and the --seed measurement/test oracle.
// It is not a second language path: src/kernel/self.vau is the semantic
// authority, and core conformance runs through self.vau.  The seed exists to
// load self.vau and to provide the deterministic floor for measurements.

// Env is a seed environment.  parent is nil only for an environment made with
// no parents; the ground keeps its bindings in the symbols themselves.
type Env struct {
	names  []*Sym
	vals   []Value
	parent *Env
	others []*Env // further parents, searched after parent
	ground bool
	allow  map[*Sym]bool
	door   *doorState // the world's door, found through the environment chain
}

func (e *Env) find(s *Sym) (Value, bool) {
	for ; e != nil; e = e.parent {
		if e.allow != nil && !e.allow[s] {
			return nil, false
		}
		if e.ground {
			if s.ground != nil {
				return s.ground, true
			}
			continue
		}
		for i, n := range e.names {
			if n == s {
				return e.vals[i], true
			}
		}
		if e.others != nil {
			if v, ok := e.parent.find(s); ok {
				return v, true
			}
			for _, p := range e.others {
				if v, ok := p.find(s); ok {
					return v, true
				}
			}
			return nil, false
		}
	}
	return nil, false
}

func (e *Env) bind(s *Sym, v Value) {
	if e.ground {
		s.ground = v
		return
	}
	for i, n := range e.names {
		if n == s {
			e.vals[i] = v
			return
		}
	}
	// names may be shared with a combiner; its capacity is clipped, so this copies.
	e.names = append(e.names, s)
	e.vals = append(e.vals, v)
}

func match(pat, v Value, env *Env) bool {
	for {
		switch p := pat.(type) {
		case *Sym:
			env.bind(p, v)
			return true
		case *Special:
			return p == Ignore || p == Nil && v == Value(Nil)
		case *Pair:
			vp, ok := v.(*Pair)
			if !ok || !match(p.car, vp.car, env) {
				return false
			}
			pat, v = p.cdr, vp.cdr
		default:
			return false
		}
	}
}

type kind uint8

const (
	kOp   kind = iota // compound operative
	kAp               // applicative around inner
	kPrim             // primitive on evaluated arguments
	kEval             // the eval primitive, a tail call
	kIf               // the primitive operatives
	kVau
	kDefine
	kLambda
	kLet1
)

type Comb struct {
	kind    kind
	inner   *Comb
	fn      func([]Value) Value
	withEnv bool
	fnEnv   func([]Value, *Env) Value
	formals Value
	eformal Value
	body    Value
	env     *Env
	// When formals is a plain list of distinct symbols, params holds them and
	// rest is the dotted symbol, if any.
	params []*Sym
	simple bool
	rest   *Sym
}

func newOp(formals, eformal, body Value, env *Env) *Comb {
	c := &Comb{kind: kOp, formals: formals, eformal: eformal, body: body, env: env}
	p := formals
	for {
		switch q := p.(type) {
		case *Pair:
			s, ok := q.car.(*Sym)
			if !ok {
				return c
			}
			for _, n := range c.params {
				if n == s {
					return c
				}
			}
			c.params = append(c.params, s)
			p = q.cdr
			continue
		case *Sym:
			for _, n := range c.params {
				if n == q {
					return c
				}
			}
			c.rest = q
		case *Special:
			if q != Nil {
				return c
			}
		default:
			return c
		}
		break
	}
	c.simple = true
	if c.rest != nil {
		c.params = append(c.params, c.rest)
	}
	c.params = c.params[:len(c.params):len(c.params)]
	return c
}

func (c *Comb) misfit(ops Value) {
	failWith("nofit", list(c.formals, ops))
}

func (c *Comb) enter(args []Value, env *Env) *Env {
	child := &Env{parent: c.env}
	if c.simple {
		n := len(c.params)
		if c.rest != nil {
			if len(args) < n-1 {
				c.misfit(list(args...))
			}
			child.vals = make([]Value, n)
			copy(child.vals, args[:n-1])
			child.vals[n-1] = list(args[n-1:]...)
		} else {
			if len(args) != n {
				c.misfit(list(args...))
			}
			if n > 0 {
				child.vals = make([]Value, n)
				copy(child.vals, args)
			}
		}
		child.names = c.params
	} else if ops := list(args...); !match(c.formals, ops, child) {
		c.misfit(ops)
	}
	c.bindEnv(child, env)
	return child
}

func (c *Comb) enterRaw(ops Value, env *Env) *Env {
	child := &Env{parent: c.env}
	if !match(c.formals, ops, child) {
		c.misfit(ops)
	}
	c.bindEnv(child, env)
	return child
}

func (c *Comb) bindEnv(child, env *Env) {
	if c.eformal != Value(Ignore) && !match(c.eformal, env, child) {
		fail("nofit eformal")
	}
}

// One step is one combiner entry or one body expression.
var (
	steps     int64
	stepLimit int64 = 1<<63 - 1
)

func step() {
	steps++
	if steps&0xfff == 0 && interrupted.Load() {
		panic(&Problem{msg: "interrupted", value: constStr("interrupted")})
	}
	if steps > stepLimit {
		msg := "step budget exceeded: " + strconv.FormatInt(stepLimit, 10)
		panic(&Problem{msg: msg, value: constStr(msg), budget: true})
	}
}

// Evaluated arguments wait on one stack, so a primitive call allocates nothing.
var stack []Value

func drop(base int) {
	clear(stack[base:])
	stack = stack[:base]
}

func pushArgs(ops Value, env *Env) {
	for {
		p, ok := ops.(*Pair)
		if !ok {
			break
		}
		v := eval(p.car, env)
		stack = append(stack, v)
		ops = p.cdr
	}
	if ops != Value(Nil) {
		fail("improper operand list")
	}
}

// eval follows R-1RK 3.3.  Tail contexts loop, so tail calls take no stack.
func eval(term Value, env *Env) Value {
	for {
		var ops Value
		var c *Comb
		switch t := term.(type) {
		case *Sym:
			if v, ok := env.find(t); ok {
				return v
			}
			failWith("unbound "+t.name, problem("unbound", list(t)))
		case *Pair:
			var f Value
			if s, ok := t.car.(*Sym); ok {
				if f, ok = env.find(s); !ok {
					failWith("unbound "+s.name, problem("unbound", list(s)))
				}
			} else {
				f = eval(t.car, env)
			}
			var ok bool
			if c, ok = f.(*Comb); !ok {
				failWith("not a combiner", f)
			}
			ops = t.cdr
		default:
			return term
		}

		var body Value
		if c.kind == kAp || c.kind == kPrim || c.kind == kEval {
			base := len(stack)
			pushArgs(ops, env)
			for c.kind == kAp {
				c = c.inner
			}
			args := stack[base:]
			switch c.kind {
			case kPrim:
				var v Value
				if c.withEnv {
					v = c.fnEnv(args, env)
				} else {
					v = c.fn(args)
				}
				drop(base)
				return v
			case kEval:
				term, env = evalArgs(args)
				drop(base)
				continue
			case kOp:
				step()
				env = c.enter(args, env)
				drop(base)
				body = c.body
			default:
				ops = list(args...)
				drop(base)
			}
		} else if c.kind == kOp {
			step()
			env = c.enterRaw(ops, env)
			body = c.body
		}

		switch c.kind {
		case kIf:
			var then, els Value
			if p, ok := ops.(*Pair); ok {
				if q, ok := p.cdr.(*Pair); ok {
					if r, ok := q.cdr.(*Pair); ok && r.cdr == Value(Nil) {
						then, els = q.car, r.car
					}
				}
			}
			if then == nil {
				fail("shape: $if")
			}
			switch v := eval(ops.(*Pair).car, env).(type) {
			case bool:
				if v {
					term = then
				} else {
					term = els
				}
				continue
			default:
				failWith("type: $if test", v)
			}
		case kVau:
			a := toSlice(ops)
			if len(a) < 2 {
				fail("shape: $vau")
			}
			return newOp(copyImmutable(a[0]), a[1], copyImmutable(list(a[2:]...)), env)
		case kLambda:
			p, ok := ops.(*Pair)
			if !ok {
				fail("shape: $lambda")
			}
			return &Comb{kind: kAp, inner: newOp(copyImmutable(p.car), Ignore, copyImmutable(p.cdr), env)}
		case kDefine:
			a := toSlice(ops)
			if len(a) != 2 {
				fail("shape: $define!")
			}
			if v := eval(a[1], env); !match(a[0], v, env) {
				failWith("nofit", list(a[0], v))
			}
			return Inert
		case kLet1:
			p, ok := ops.(*Pair)
			if !ok {
				fail("shape: %let1")
			}
			q, ok := p.cdr.(*Pair)
			if !ok {
				fail("shape: %let1")
			}
			v := eval(q.car, env)
			child := &Env{parent: env}
			if s, ok := p.car.(*Sym); ok {
				bind := &struct {
					n [1]*Sym
					v [1]Value
				}{[1]*Sym{s}, [1]Value{v}}
				child.names, child.vals = bind.n[:], bind.v[:]
			} else if !match(p.car, v, child) {
				failWith("nofit", list(p.car, v))
			}
			env, body = child, q.cdr
		}

		// A body: every expression but the last, then loop on the last.
		for {
			step()
			p, ok := body.(*Pair)
			if !ok {
				if body == Value(Nil) {
					return Inert
				}
				fail("improper body")
			}
			if p.cdr == Value(Nil) {
				term = p.car
				break
			}
			eval(p.car, env)
			body = p.cdr
		}
	}
}

func evalArgs(args []Value) (Value, *Env) {
	if len(args) == 2 {
		if e, ok := args[1].(*Env); ok {
			return args[0], e
		}
	}
	fail("shape: eval")
	return nil, nil
}

// apply calls c on operands that need no evaluation.
func apply(c *Comb, ops Value, env *Env) Value {
	if c.kind != kAp && c.kind != kPrim && c.kind != kEval {
		return eval(cons(c, ops), env)
	}
	args := toSlice(ops)
	for c.kind == kAp {
		c = c.inner
	}
	switch c.kind {
	case kPrim:
		if c.withEnv {
			return c.fnEnv(args, env)
		}
		return c.fn(args)
	case kEval:
		return eval(evalArgs(args))
	case kOp:
		step()
		child := c.enter(args, env)
		body := c.body
		for {
			step()
			p, ok := body.(*Pair)
			if !ok {
				return Inert
			}
			if p.cdr == Value(Nil) {
				return eval(p.car, child)
			}
			eval(p.car, child)
			body = p.cdr
		}
	}
	return eval(cons(c, list(args...)), env)
}

// try answers (#t value) or (#f what), where what describes the error.
func try(c *Comb) (result Value) {
	base := len(stack)
	defer func() {
		if r := recover(); r != nil {
			p, ok := r.(*Problem)
			if !ok {
				panic(r) // a fault in the seed itself, not in the program
			}
			drop(base)
			result = list(false, p.value)
		}
	}()
	return list(true, apply(c, Nil, &Env{}))
}
