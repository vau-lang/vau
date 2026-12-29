package main

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// vau conformance runs the three R-1RK gates and compares each with its record
// in r1rk/conformance: the binding matrix, the examples in the report's own
// text, and the klisp corpus.  --write renews the records.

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
	dir   string // r1rk/conformance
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
		"Inventory: `r1rk/conformance/inventory.vau`; probes: `r1rk/conformance/smoke-probes.vau`;",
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
	g.record(filepath.Join(g.dir, "..", "kernel-conformance.txt"), strings.Join(append(out, ""), "\n"))
	g.record(filepath.Join(g.dir, "matrix-baseline.vau"),
		"; matrix-baseline.vau: (result binding module required status detail)\n"+print(list(records...))+"\n")
	fmt.Printf("bindings: %d, %d ok\n", len(rows), count("", "ok"))
}

// ---- the report's own examples ------------------------------------------------

type example struct {
	num      string
	names    []string
	line     int
	lhs, rhs string
	status   string
	detail   string
}

func (g *gates) examples(root string) {
	raw, err := readText(filepath.Join(root, "r1rk", "KERNEL-REPORT.vau"))
	if err != nil {
		fail(err.Error())
	}
	control := regexp.MustCompile("[\x00-\x08\x0b\x0c\x0e-\x1f]")
	var lines []string
	for _, l := range strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n") {
		if t := strings.TrimSpace(l); len(t) > 0 && t[0] == '"' && l[0] != '"' {
			var s string
			if err := json.Unmarshal([]byte(control.ReplaceAllString(t, " ")), &s); err != nil {
				fail("r1rk/KERNEL-REPORT.vau: " + err.Error())
			}
			lines = append(lines, s)
		}
	}
	split := func(t string) (string, string, bool) {
		l, r, ok := strings.Cut(t, "=⇒")
		return strings.TrimSpace(l), strings.TrimSpace(r), ok
	}

	var all []*example
	have := map[string]bool{}
	add := func(e *example, always bool) {
		key := strings.TrimSpace(e.lhs) + "\x00" + strings.TrimSpace(e.rhs)
		if always || !have[key] {
			have[key] = true
			all = append(all, e)
		}
	}
	parser := exec.Command("nu", filepath.Join(root, "r1rk", "kernel-parse.nu"), "examples")
	parser.Dir = root
	parser.Stderr = os.Stderr
	parsed, err := parser.Output()
	if err != nil {
		fail("r1rk/kernel-parse.nu: " + err.Error())
	}
	for _, item := range toSlice(readAll(string(parsed))[0]) {
		a := toSlice(item)
		e := &example{num: str(a[1]), lhs: str(a[4]), rhs: str(a[5])}
		e.line, _ = strconv.Atoi(str(a[3]))
		for _, n := range toSlice(a[2]) {
			e.names = append(e.names, str(n))
		}
		add(e, true)
	}
	heading, headings := "1.3.5", regexp.MustCompile(`^\s*(\d+(?:\.\d+)+)\s{2,}\S`)
	for i, t := range lines {
		if m := headings.FindStringSubmatch(t); m != nil && !strings.Contains(t, ". . .") {
			heading = m[1]
		}
		if l, r, ok := split(t); ok && strings.HasPrefix(l, "(") {
			add(&example{num: heading, line: i + 1, lhs: l, rhs: r}, false)
		}
	}

	// Some examples use definitions the report gives just before them.
	setup := func(e *example) []Value {
		at := slices.IndexFunc(lines, func(t string) bool {
			l, r, ok := split(t)
			return ok && l == strings.TrimSpace(e.lhs) && r == strings.TrimSpace(e.rhs)
		})
		for i := at - 1; i >= max(0, at-80); i-- {
			if !strings.HasPrefix(strings.TrimSpace(lines[i]), "($provide!") {
				continue
			}
			for j := i; j < at; j++ {
				var block []Value
				text := strings.Join(lines[i:j+1], "\n")
				if attempt(func() { block = readAll(text) }) == nil && len(block) > 0 {
					return block
				}
			}
		}
		return nil
	}

	good := 0
	prepared := map[string]*Encap{}
	var records []Value
	for _, e := range all {
		e.status, e.detail = "schematic", "metavariable"
		if !strings.ContainsAny(e.lhs, "⟨⟩") {
			g.example(e, setup, prepared)
			if e.status == "ok" {
				good++
			} else {
				g.complain("report example %s:%d: %s %s", e.num, e.line, e.status, e.detail)
			}
		}
		records = append(records, row("result", fmt.Sprintf("%s:%d", e.num, e.line), e.num, e.names, e.line,
			intern(e.status), e.lhs, e.rhs, e.detail))
	}
	g.record(filepath.Join(g.dir, "report-examples-baseline.vau"),
		"; report-examples-baseline.vau: (result id num names line status lhs rhs detail)\n"+print(list(records...))+"\n")
	fmt.Printf("report examples: %d, %d ok\n", len(all), good)
}

func (g *gates) example(e *example, setup func(*example) []Value, prepared map[string]*Encap) {
	var program []Value
	if p := attempt(func() { program = readAll(e.lhs) }); p != nil {
		e.status, e.detail = "error", "parse: "+p.msg
		return
	}
	if len(program) != 1 {
		e.status, e.detail = "error", fmt.Sprintf("parse: expected one form, got %d", len(program))
		return
	}
	o := g.w.tryFresh(program[0])
	if o.unbound() {
		if before := setup(e); before != nil {
			// Examples with the same setup run in one environment, in order.
			key := print(list(before...))
			env := prepared[key]
			if env == nil {
				env = g.w.child(g.w.ground)
				prepared[key] = env
				for _, f := range before {
					if o = g.w.try(f, env, caseSteps); o.status != "ok" {
						break
					}
				}
			}
			o = g.w.try(program[0], env, caseSteps)
		}
	}
	want := strings.TrimSpace(e.rhs)
	attempt(func() {
		if f := readAll(e.rhs); len(f) == 1 {
			want = print(f[0])
		}
	})
	e.status, e.detail = "error", o.text
	switch {
	case o.status == "ok" && o.text == want:
		e.status = "ok"
	case o.status == "ok":
		e.status, e.detail = "mismatch", fmt.Sprintf("got %s; want %s", o.text, want)
	case o.status == "budget":
		e.status = "budget"
	case o.unbound():
		e.status = "unbound"
	}
}

func conformanceMain(args []string) {
	write := len(args) == 1 && args[0] == "--write"
	if len(args) > 0 && !write {
		exit(2, "usage: vau conformance [--write]")
	}
	root := findRoot()
	g := &gates{dir: filepath.Join(root, "r1rk", "conformance"), write: write}
	if p := attempt(func() {
		g.w = loadAll(root)
		g.matrix()
		g.examples(root)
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
