package main

import (
	"path/filepath"
	"testing"
	"time"
)

// towerLegs are the host-bound names carried explicitly into the level-2
// workspace (the bridge env).  Names beginning % never reach a program's
// standard environment; the ledger in examples/legs.vau records the original
// 47, and the extras below are the internal door/reader/encapsulation legs
// the evaluator itself reaches through %prim-list.
var towerLegs = []string{
	"%number-sum-list", "%number-mul-list", "%number-cmp-chain",
	"%num-floor", "%num-ceiling", "%num-truncate", "%num-round",
	"%num-rationalize", "%num-simplest-rational",
	"%num-real->inexact", "%num-real->exact", "%num-make-inexact",
	"%num-get-real-internal-bounds", "%num-get-real-exact-bounds",
	"%num-get-real-internal-primary", "%num-get-real-exact-primary",
	"%num-exp", "%num-log", "%num-sin", "%num-cos", "%num-tan",
	"%num-asin", "%num-acos", "%num-atan", "%num-sqrt", "%num-expt",
	"%num-number->string", "%num-string->number",
	"%seed-object->string", "%seed-string->object", "%seed-read-one",
	"%seed-string-append", "%seed-cell-read-char", "%seed-cell-peek-char",
	"%seed-mutable-string?", "%seed-immutable-string?",
	"%seed-file-read", "%seed-file-write", "%seed-file-delete",
	"%seed-env-register!", "%seed-env-find", "%seed-env-bind!",
	"%seed-try", "%seed-throw", "%seed-steps", "%seed-head", "%seed-line",
	"%lambda-op", "%let1",
	"%seed-run", "%seed-admit",
	"%seed-call-combiner", "%encapsulation?", "%seed-make-encapsulation-type",
}

type tower struct {
	w      *world
	inner  *Encap
	ground *Encap
	load   *Encap
}

// newTower loads self.vau into an isolated level-2 workspace whose only
// inherited bindings are the explicit host legs copied into a bridge env.
func newTower(root string) *tower {
	w := newWorld(root)
	w.private.frame.bind(intern("%tower-parent"), w.ground)
	bridge := w.eval(readAll("(make-environment %tower-parent)")[0], w.private).(*Encap)
	for _, name := range towerLegs {
		s := intern(name)
		c := findCell(w.private, s, nil)
		if c == Value(Nil) {
			panic("tower: private host leg missing: " + name)
		}
		bridge.frame.bind(s, c.(*Pair).cdr)
	}
	w.private.frame.bind(intern("%tower-parent"), bridge)
	inner := w.eval(readAll("(make-environment %tower-parent)")[0], w.private).(*Encap)
	for _, f := range forms(filepath.Join(root, "src/kernel/self.vau")) {
		w.eval(f, inner)
	}
	cell := func(name string) *Encap {
		c := findCell(inner, intern(name), nil)
		if c == Value(Nil) {
			panic("tower: missing " + name)
		}
		return c.(*Pair).cdr.(*Encap)
	}
	tw := &tower{w: w, inner: inner, ground: cell("%ground"), load: cell("%load-env")}
	tw.load.frame.bind(intern("%vau-root"), constStr(root))
	return tw
}

func (t *tower) eval2(form Value, env *Encap) Value {
	// Call the level-2 ev via level-1; pass the datum quoted and the target env.
	var envSym *Sym
	if env == t.ground {
		envSym = intern("%ground")
	} else if env == t.load {
		envSym = intern("%load-env")
	} else {
		t.inner.frame.bind(intern("%tower-env"), env)
		envSym = intern("%tower-env")
	}
	call := list(intern("ev"), list(intern("$quote"), form), envSym)
	return t.w.eval(call, t.inner)
}

func (t *tower) childOf(env *Encap) *Encap {
	return t.eval2(readAll("(make-environment (get-current-environment))")[0], env).(*Encap)
}

func publishEncap(from, to *Encap) {
	for p, ok := from.frame.record.car.(*Pair); ok; p, ok = p.cdr.(*Pair) {
		if c, ok := p.car.(*Pair); ok {
			if s, ok := c.car.(*Sym); ok && s.name[0] != '%' {
				to.frame.bind(s, c.cdr)
			}
		}
	}
}

func TestTowerDepth2(t *testing.T) {
	defer func() {
		if r := recover(); r != nil {
			if p, ok := r.(*Problem); ok {
				t.Fatalf("%s: %s", p.msg, p.detail())
			}
			panic(r)
		}
	}()
	stepLimit = 1<<63 - 1
	root := testRoot()
	start := time.Now()
	from := steps
	tw := newTower(root)
	for _, path := range manifest(root) {
		for _, f := range forms(path) {
			tw.eval2(f, tw.load)
		}
		publishEncap(tw.load, tw.ground)
	}
	loadTime := time.Since(start)
	loadSteps := steps - from
	t.Logf("depth-2 full core manifest: %d steps, %s", loadSteps, loadTime.Round(time.Millisecond))

	// No seed/host leg is visible in the level-2 standard ground.
	for _, name := range towerLegs {
		if findCell(tw.ground, intern(name), nil) != Value(Nil) {
			t.Fatalf("tower: seed name leaked into level-2 ground: %s", name)
		}
	}

	// Full sealed-ground suite at depth 2.
	top := tw.childOf(tw.ground)
	var rows Value
	for _, f := range forms(filepath.Join(root, "test/sealed-ground.vau")) {
		rows = tw.eval2(f, top)
	}
	rowList := toSlice(rows)
	for _, r := range rowList {
		a := toSlice(r)
		if len(a) != 2 || a[1] != Value(true) {
			t.Fatalf("depth-2 sealed-ground row failed: %s", print(r))
		}
	}

	// R-1RK binding inventory: every binding is present in the level-2 ground.
	inventory := datum(filepath.Join(root, "test", "conformance", "inventory.vau"))
	bound, total := 0, 0
	seen := map[string]bool{}
	for _, item := range inventory {
		a := toSlice(item)
		if print(a[0]) != "binding" {
			continue
		}
		name := str(a[1])
		key := name + "|" + str(a[2])
		if seen[key] {
			continue
		}
		seen[key] = true
		total++
		forms := readAll(name)
		if len(forms) != 1 {
			continue
		}
		if s, ok := forms[0].(*Sym); ok {
			if findCell(tw.ground, s, nil) != Value(Nil) {
				bound++
			}
			continue
		}
		bound++
	}
	if total != 210 || bound != 210 {
		t.Fatalf("depth-2 R-1RK binding inventory: %d/%d bound", bound, total)
	}

	// Conformance smoke probes: run the first budgeted rows at depth 2 and
	// require the same #t answers as depth 1.  The full 207-probe matrix stays
	// depth 1 because depth-2 evaluation is ~100x slower; this subset covers
	// core forms, pairs, lists, control, environments and guards.
	probes := datum(filepath.Join(root, "test", "conformance", "smoke-probes.vau"))
	limit := 24
	if len(probes) < limit {
		limit = len(probes)
	}
	for i := 0; i < limit; i++ {
		a := toSlice(probes[i])
		form := a[3]
		got := tw.eval2(list(intern("$let"), Nil, form), tw.ground)
		if got != Value(true) {
			t.Fatalf("depth-2 probe %s: got %s", str(a[1]), print(got))
		}
	}
	t.Logf("depth-2 probes: sealed-ground %d rows, bindings %d/%d, smoke %d/%d",
		len(rowList), bound, total, limit, len(probes))
}


