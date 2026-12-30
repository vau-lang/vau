package main

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"time"
)

// bench-wall measures wall seconds and deterministic steps for bench/ workloads
// in one process: plain self.vau, derived fast path, and the --seed floor.
// The manifest and derived primitives are loaded once; each script's last form
// is the timed workload, with one warmup and REPS samples.  Wall time is
// report-only; the deterministic gates live in test/bench.vau.

type benchRow struct {
	workload, mode string
	script         string
	seed           bool
}

type benchSample struct {
	seconds float64
	steps   int64
}

func benchRows(root string) []benchRow {
	row := func(workload, mode, name string, seed bool) benchRow {
		return benchRow{workload, mode, filepath.Join(root, "bench", name), seed}
	}
	return []benchRow{
		row("fib", "plain", "fib.plain.vau", false),
		row("fib", "derived", "fib.derived.vau", false),
		row("fib", "seed", "fib.seed.vau", true),
		row("lookup", "plain", "lookup.plain.vau", false),
		row("lookup", "derived", "lookup.derived.vau", false),
		row("lookup", "seed", "lookup.seed.vau", true),
		row("editor", "plain", "editor.plain.vau", false),
		row("editor", "derived", "editor.derived.vau", false),
		row("editor", "seed", "editor.seed.vau", true),
	}
}

func medianMin(xs []float64) (float64, float64) {
	if len(xs) == 0 {
		return 0, 0
	}
	ys := append([]float64(nil), xs...)
	sort.Float64s(ys)
	min := ys[0]
	med := ys[len(ys)/2]
	if len(ys)%2 == 0 {
		med = (ys[len(ys)/2-1] + ys[len(ys)/2]) / 2
	}
	return min, med
}

func timedCall(f func() Value) (d time.Duration, ds int64) {
	before := steps
	t0 := time.Now()
	defer func() { d = time.Since(t0); ds = steps - before }()
	f()
	return
}

func benchWallMain(args []string) {
	reps := 5
	if len(args) > 0 {
		n, err := strconv.Atoi(args[0])
		if err != nil || n < 1 {
			exit(2, "vau bench-wall: REPS must be a positive integer")
		}
		reps = n
	}
	root := findRoot()
	stepLimit = 1<<63 - 1
	rows := benchRows(root)

	defer func() {
		if r := recover(); r != nil {
			p, ok := r.(*Problem)
			if !ok {
				panic(r)
			}
			exit(1, "vau bench-wall: "+p.msg)
		}
	}()

	results := make(map[string]benchSample)
	rowMin := map[string]float64{}
	runSeed := func(row benchRow) {
		env := makeGround()
		prog := forms(row.script)
		if len(prog) == 0 {
			exit(1, "vau bench-wall: empty script "+row.script)
		}
		for _, f := range prog[:len(prog)-1] {
			eval(f, env)
		}
		last := prog[len(prog)-1]
		eval(last, env) // warmup
		var samples []float64
		var lastSteps int64
		for i := 0; i < reps; i++ {
			d, ds := timedCall(func() Value { return eval(last, env) })
			samples = append(samples, d.Seconds())
			lastSteps = ds
		}
		min, med := medianMin(samples)
		results[row.workload+"/"+row.mode] = benchSample{med, lastSteps}
		rowMin[row.workload+"/"+row.mode] = min
	}

	// Seed floor first: makeGround resets the ground symbols, so it runs before
	// the self.vau world is loaded.
	for _, row := range rows {
		if row.seed {
			runSeed(row)
		}
	}

	w := loadAll(root)
	for _, row := range rows {
		if row.seed {
			continue
		}
		top := w.child(w.ground)
		prog := forms(row.script)
		if len(prog) == 0 {
			exit(1, "vau bench-wall: empty script "+row.script)
		}
		for _, f := range prog[:len(prog)-1] {
			w.eval(f, top)
		}
		last := prog[len(prog)-1]
		w.eval(last, top) // warmup
		var samples []float64
		var lastSteps int64
		for i := 0; i < reps; i++ {
			d, ds := timedCall(func() Value { return w.eval(last, top) })
			samples = append(samples, d.Seconds())
			lastSteps = ds
		}
		min, med := medianMin(samples)
		results[row.workload+"/"+row.mode] = benchSample{med, lastSteps}
		rowMin[row.workload+"/"+row.mode] = min
	}

	fmt.Fprintf(os.Stdout, "%-10s %-8s %10s %10s %12s\n", "workload", "mode", "min_s", "median_s", "steps")
	for _, row := range rows {
		key := row.workload + "/" + row.mode
		res := results[key]
		fmt.Fprintf(os.Stdout, "%-10s %-8s %10.6f %10.6f %12d\n", row.workload, row.mode, rowMin[key], res.seconds, res.steps)
	}
}
