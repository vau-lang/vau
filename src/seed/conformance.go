package main

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// vau conformance runs the two R-1RK gates and compares each with its record
// in test/conformance/: the binding matrix and the klisp corpus.  --write renews
// the records.

const caseSteps = 20_000_000

// outcome is what one form did.
type outcome struct {
	status string // ok, target-error, or budget
	value  Value
	text   string // the printed value or problem
}

var problemHead = regexp.MustCompile(`^\(problem ([^\s()]+)`)

func (o outcome) unbound() bool {
	m := problemHead.FindStringSubmatch(o.text)
	return o.status == "target-error" && m != nil && m[1] == "unbound"
}

// try evaluates form in env within a step budget; 0 is no budget.
func (w *world) try(form Value, env *Encap, budget int64) outcome {
	stepLimit = 1<<63 - 1
	if budget > 0 {
		stepLimit = steps + budget
	}
	var v Value
	if p := attempt(func() { v = w.eval(form, env) }); p != nil {
		if p.budget {
			return outcome{status: "budget", text: fmt.Sprintf("step budget %d", budget)}
		}
		return outcome{status: "target-error", text: print(p.value)}
	}
	return outcome{status: "ok", value: v, text: print(v)}
}

func (w *world) child(env *Encap) *Encap {
	stepLimit = 1<<63 - 1
	return w.eval(readAll("(make-environment (get-current-environment))")[0], env).(*Encap)
}

// tryFresh evaluates form in a new child of the ground.
func (w *world) tryFresh(form Value) outcome {
	return w.try(list(intern("$let"), Nil, form), w.ground, caseSteps)
}

// datum reads a file that holds one list.
func datum(path string) []Value {
	all := forms(path)
	if len(all) != 1 {
		fail(path + ": expected one datum")
	}
	return toSlice(all[0])
}

func str(v Value) string {
	if s, ok := v.(*Str); ok {
		return s.text
	}
	return print(v)
}

// row makes a record from Go values.
func row(kind string, fields ...any) Value {
	out := []Value{intern(kind)}
	for _, f := range fields {
		switch f := f.(type) {
		case string:
			out = append(out, constStr(f))
		case int:
			out = append(out, integer(int64(f)))
		case []string:
			var names []Value
			for _, s := range f {
				names = append(names, constStr(s))
			}
			out = append(out, list(names...))
		default:
			out = append(out, f)
		}
	}
	return list(out...)
}

type gates struct {
	w     *world
	dir   string // test
	write bool
	bad   int
}

func (g *gates) complain(format string, a ...any) {
	g.bad++
	fmt.Printf("  "+format+"\n", a...)
}

// record compares text with a file, or writes the file.
func (g *gates) record(path, text string) {
	if g.write {
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			g.complain("%v", err)
		}
		return
	}
	if old, _ := os.ReadFile(path); string(old) != text {
		was, now := strings.Split(string(old), "\n"), strings.Split(text, "\n")
		at := 0
		for at < len(was) && at < len(now) && was[at] == now[at] {
			at++
		}
		g.complain("%s is stale from line %d; if the change is right, run vau conformance --write", filepath.Base(path), at+1)
	}
}

// ---- binding matrix ---------------------------------------------------------

func (g *gates) matrix() {
	type module struct {
		id, title string
		required  bool
	}
	type binding struct {
		name, module   string
		required       bool
		status, result string
	}
	var modules []module
	var rows []binding
	seen := map[string]bool{}
	for _, item := range datum(filepath.Join(g.dir, "inventory.vau")) {
		a := toSlice(item)
		switch print(a[0]) {
		case "module":
			modules = append(modules, module{str(a[1]), str(a[2]), a[5] == Value(true)})
		case "binding":
			if key := str(a[2]) + "|" + str(a[1]); !seen[key] {
				seen[key] = true
				rows = append(rows, binding{name: str(a[1]), module: str(a[2]), required: a[4] == Value(true)})
			}
		default:
			fail("inventory.vau: unknown record " + print(a[0]))
		}
	}
	type probe struct {
		kind string
		form Value
	}
	probes := map[string]probe{}
	for _, item := range datum(filepath.Join(g.dir, "smoke-probes.vau")) {
		a := toSlice(item)
		probes[str(a[1])] = probe{print(a[2]), a[3]}
	}

	for i := range rows {
		r := &rows[i]
		r.status, r.result = "bound", "present"
		var names []Value
		if attempt(func() { names = readAll(r.name) }) != nil || len(names) != 1 {
			r.result = "no probe"
		} else if o := g.w.tryFresh(list(intern("list"), names[0])); o.unbound() {
			r.status, r.result = "missing", "unbound"
			continue
		}
		p, ok := probes[r.name]
		if !ok {
			continue
		}
		switch o := g.w.tryFresh(p.form); {
		case o.value == Value(true):
			r.status, r.result = "ok", "#t"
			if p.kind == "shape" {
				r.status = "shape"
			}
		case o.status == "budget":
			r.status, r.result = "failing", "budget"
		default:
			r.status, r.result = "failing", o.text
		}
	}

	statuses := []string{"ok", "shape", "bound", "failing", "missing"}
	count := func(module, status string) (n int) {
		for _, r := range rows {
			if (module == "" || r.module == module) && (status == "" || r.status == status) {
				n++
			}
		}
		return
	}
	yes := func(b bool) string {
		if b {
			return "yes"
		}
		return "no"
	}
	cell := strings.NewReplacer("|", `\|`, "\n", " ").Replace
	out := []string{
		"# Kernel R-1RK conformance matrix", "",
		"Generated by `vau conformance --write`. Do not edit by hand.",
		"Required-module gate: on; required rows must be `ok`.",
		"Inventory: `test/conformance/inventory.vau`; probes: `test/conformance/smoke-probes.vau`;",
		"evaluator: `self.vau` and `core-self.vau` on `bin/vau`.", "",
		"| Status | Meaning |", "|---|---|",
		"| `ok` | Bound and its behavioural smoke answers `#t`. |",
		"| `shape` | Bound and its smoke checks the kind of object (not conformance). |",
		"| `bound` | Bound, with no smoke yet. Not evidence of conformance. |",
		"| `failing` | Bound and its smoke failed; the detail row carries the value or error. |",
		"| `missing` | Not bound under the Report's name. |", "",
		"## Summary", "", "| | Bindings | Share |", "|---|---:|---:|",
	}
	for _, s := range statuses {
		out = append(out, fmt.Sprintf("| `%s` | %d | %.0f%% |", s, count("", s), 100*float64(count("", s))/float64(max(1, len(rows)))))
	}
	out = append(out, fmt.Sprintf("| **total** | **%d** | |", len(rows)), "",
		"## Modules", "", "| Module | Title | Required | Bindings | ok | shape | bound | failing | missing |", "|---|---|---|---:|---:|---:|---:|---:|---:|")
	for _, m := range modules {
		line := fmt.Sprintf("| %s | %s | %s | %d |", m.id, cell(m.title), yes(m.required), count(m.id, ""))
		for _, s := range statuses {
			line += fmt.Sprintf(" %d |", count(m.id, s))
		}
		out = append(out, line)
	}
	out = append(out, "", "## Bindings", "", "| Module | Binding | Required | Status | Detail |", "|---|---|---|---|---|")
	var records []Value
	for _, r := range rows {
		out = append(out, fmt.Sprintf("| %s | %s | %s | `%s` | %s |", r.module, cell(r.name), yes(r.required), r.status, cell(r.result)))
		records = append(records, row("result", r.name, r.module, r.required, intern(r.status), r.result))
		if i := slices.IndexFunc(modules, func(m module) bool { return m.id == r.module }); modules[i].required && r.status != "ok" {
			g.complain("required binding %s (%s): %s %s", r.name, r.module, r.status, r.result)
		}
	}
	g.record(filepath.Join(g.dir, "kernel-conformance.txt"), strings.Join(append(out, ""), "\n"))
	g.record(filepath.Join(g.dir, "matrix-baseline.vau"),
		"; matrix-baseline.vau: (result binding module required status detail)\n"+print(list(records...))+"\n")
	fmt.Printf("bindings: %d, %d ok\n", len(rows), count("", "ok"))
}

func conformanceMain(args []string) {
	write := len(args) == 1 && args[0] == "--write"
	if len(args) > 0 && !write {
		exit(2, "usage: vau conformance [--write]")
	}
	root := findRoot()
	g := &gates{dir: filepath.Join(root, "test", "conformance"), write: write}
	if p := attempt(func() {
		g.w = loadCore(root)
		g.matrix()
		g.klisp()
	}); p != nil {
		exit(1, strings.TrimSpace("vau conformance: "+p.msg+" "+p.detail()))
	}
	if g.bad > 0 {
		fmt.Printf("conformance: FAILED, %d problems\n", g.bad)
		os.Exit(1)
	}
	fmt.Println("conformance: ok")
}
