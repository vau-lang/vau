package main

import (
	"fmt"
	"sync"
	"testing"
)

// TestDoorStateIsPerWorld checks that two doors in one process own separate
// allowlists and caches, so admitting or clearing one does not touch the other.
func TestDoorStateIsPerWorld(t *testing.T) {
	w := newWorld(testRoot())
	a := w.door
	b := newDoor(&Env{parent: w.env, allow: map[*Sym]bool{}})
	b.env.door = b
	base := map[*Sym]bool{intern("%lambda-op"): true, intern("cons"): true}
	with := func(names ...string) map[*Sym]bool {
		m := map[*Sym]bool{}
		for k, v := range base {
			m[k] = v
		}
		for _, n := range names {
			m[intern(n)] = true
		}
		return m
	}
	a.setAllow(with("car"))
	b.setAllow(with("cdr"))
	term := readAll("(%lambda-op () (car (cons 1 ())))")[0]
	if got := print(a.run(term, Nil)); got != "(#t 1)" {
		t.Fatalf("door a: %s", got)
	}
	if got := print(b.run(term, Nil)); got != "(#f)" {
		t.Fatalf("door b should deny car: %s", got)
	}
	if _, keys := a.cacheSize(); keys == 0 {
		t.Fatal("door a cache was not populated")
	}
	ptrBefore, keyBefore := a.cacheSize()
	b.setAllow(with("cdr", "car"))
	if ptr, key := a.cacheSize(); ptr != ptrBefore || key != keyBefore {
		t.Fatalf("door b admit cleared door a cache: %d,%d -> %d,%d", ptrBefore, keyBefore, ptr, key)
	}
	if got := print(b.run(term, Nil)); got != "(#t 1)" {
		t.Fatalf("door b after own admit: %s", got)
	}
	// A second world has its own door object; replacing its allowlist cannot
	// change the first world's.
	w2 := newWorld(testRoot())
	if w2.door == a {
		t.Fatal("two worlds share one door")
	}
	w2.door.setAllow(with("cdr"))
	if got := print(a.run(term, Nil)); got != "(#t 1)" {
		t.Fatalf("second world admit changed first: %s", got)
	}
	if got := print(w2.door.run(term, Nil)); got != "(#f)" {
		t.Fatalf("second world should deny car: %s", got)
	}
}

// TestDoorCacheBounded evicts when the cache fills and keeps answers right.
func TestDoorCacheBounded(t *testing.T) {
	w := newWorld(testRoot())
	d := w.door
	d.setAllow(map[*Sym]bool{
		intern("%lambda-op"): true, intern("cons"): true, intern("car"): true,
		intern("+"): true,
	})
	for i := 0; i < seedCacheMax+100; i++ {
		term := readAll(fmt.Sprintf("(%%lambda-op () (car (cons %d ())))", i))[0]
		got := print(d.run(term, Nil))
		want := fmt.Sprintf("(#t %d)", i)
		if got != want {
			t.Fatalf("term %d: got %s want %s", i, got, want)
		}
		ptr, key := d.cacheSize()
		if ptr > seedCacheMax || key > seedCacheMax {
			t.Fatalf("cache over bound at %d: ptr %d key %d", i, ptr, key)
		}
	}
	ptr, key := d.cacheSize()
	if ptr > seedCacheMax || key > seedCacheMax {
		t.Fatalf("cache over bound: ptr %d key %d", ptr, key)
	}
	// The structural cache holds the current terms, so an immutable pointer
	// term also gets one pointer row and stays correct.
	imm := copyImmutable(readAll("(%lambda-op () (car (cons 9 ())))")[0])
	if got := print(d.run(imm, Nil)); got != "(#t 9)" {
		t.Fatalf("immutable term: %s", got)
	}
	if p1, _ := d.cacheSize(); p1 == 0 {
		t.Fatal("immutable term used no pointer cache")
	}
	if got := print(d.run(imm, Nil)); got != "(#t 9)" {
		t.Fatalf("immutable cached term: %s", got)
	}
}

// TestDoorMutableTerm tests that a mutated term is recompiled rather than
// returning a stale translation.
func TestDoorMutableTerm(t *testing.T) {
	w := newWorld(testRoot())
	d := w.door
	d.setAllow(map[*Sym]bool{intern("%lambda-op"): true, intern("list"): true})
	term := readAll("(%lambda-op () (list 1))")[0]
	if got := print(d.run(term, Nil)); got != "(#t (1))" {
		t.Fatalf("first: %s", got)
	}
	root := term.(*Pair)
	body := root.cdr.(*Pair)         // (() (list 1))
	body.cdr.(*Pair).car.(*Pair).cdr.(*Pair).car = Int(2)
	if got := print(d.run(term, Nil)); got != "(#t (2))" {
		t.Fatalf("mutated term: %s", got)
	}
}

// TestDoorResultAndArgsBoundary pins the default-deny boundary: combiners,
// environments, encapsulations and continuations never cross alone or nested.
func TestDoorResultAndArgsBoundary(t *testing.T) {
	comb := primitive(kPrim, func([]Value) Value { return Inert })
	env := &Env{}
	enc := &Encap{value: Int(1)}
	values := []Value{comb, env, enc, Value(errorCont), Value(NoPrimary), Value(Undefined)}
	for _, v := range values {
		if seedResultOK(v) {
			t.Fatalf("seedResultOK accepted %T", v)
		}
		if seedResultOK(list(v)) {
			t.Fatalf("seedResultOK accepted nested %T", v)
		}
		if seedResultOK(list(list(v))) {
			t.Fatalf("seedResultOK accepted deeply nested %T", v)
		}
	}
	if !seedResultOK(list(Int(1), constStr("x"), Nil, Inert)) {
		t.Fatal("seedResultOK refused plain data")
	}
	// The door also validates arguments before evaluation.
	w := newWorld(testRoot())
	d := w.door
	d.setAllow(map[*Sym]bool{intern("%lambda-op"): true, intern("car"): true, intern("cons"): true})
	term := readAll("(%lambda-op () (car (cons 1 ())))")[0]
	if got := print(d.run(term, list(comb))); got != "(#f)" {
		t.Fatalf("combiner argument crossed: %s", got)
	}
	if got := print(d.run(term, list(env, list(enc)))); got != "(#f)" {
		t.Fatalf("env/encap argument crossed: %s", got)
	}
}

// TestSeedMatchesSelf pins the bootstrap/measurement seed evaluator to the
// semantic authority self.vau on a shared subset, and checks that seed names
// stay out of the published standard ground.
func TestSeedMatchesSelf(t *testing.T) {
	sources := []string{"(+ 1 2)", "(* 6 7)", "($if #t (cons 1 2) ())", "(car (cons 7 ()))", "(eq? 1 1)", "(- 10 3)"}
	env := makeGround()
	var seedOut []string
	for _, src := range sources {
		seedOut = append(seedOut, print(eval(readAll(src)[0], env)))
	}
	w := loadAll(testRoot())
	for i, src := range sources {
		o := w.tryFresh(readAll(src)[0])
		if o.status != "ok" || o.text != seedOut[i] {
			t.Errorf("%s: seed %s, self.vau %s (%s)", src, seedOut[i], o.text, o.status)
		}
	}
	for _, name := range []string{"%seed-run", "%seed-admit", "%seed-file-write", "%seed-table-new"} {
		if findCell(w.ground, intern(name), nil) != Value(Nil) {
			t.Errorf("standard ground exposes seed name %s", name)
		}
	}
}

// TestDoorConcurrent exercises admit/run under -race.
func TestDoorConcurrent(t *testing.T) {
	w := newWorld(testRoot())
	d := w.door
	allow := map[*Sym]bool{intern("%lambda-op"): true, intern("car"): true, intern("cons"): true}
	d.setAllow(allow)
	term := copyImmutable(readAll("(%lambda-op () (car (cons 7 ())))")[0])
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			for j := 0; j < 10; j++ {
				if got := print(d.run(term, Nil)); got != "(#t 7)" {
					t.Errorf("run: %s", got)
				}
				if i == 0 && j%5 == 0 {
					d.setAllow(map[*Sym]bool{intern("%lambda-op"): true, intern("car"): true, intern("cons"): true})
				}
			}
		}(i)
	}
	wg.Wait()
}
