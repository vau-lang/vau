package main

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// The klisp corpus: klisp's own test files, run with its check helpers.

const (
	klispSteps      = 16_000_000 // the heaviest form that finishes takes about 10M
	klispSetupSteps = 10_000_000
)

// klispReader accepts the klisp syntax that R-1RK does not have:
//
//	#0= #0#          datum labels, including cycles
//	#real            a real with no primary value
//	#| ... |#        nested block comments
//	'x               ($quote x)
//	+inf.0 -inf.0    exact infinities
//	1. .5 1e3        short decimals
//	#:name, others   any other token is a symbol
//
// Tokens the report defines keep vau's meaning.
type klispReader struct {
	reader
	labels map[string]Value
}

func readKlisp(src string) []Value {
	r := &klispReader{reader{src: src}, map[string]Value{}}
	var out []Value
	for r.skip() {
		out = append(out, r.datum())
	}
	return out
}

func (r *klispReader) at(s string) bool { return strings.HasPrefix(r.src[r.i:], s) }

func (r *klispReader) skip() bool {
	for r.more() {
		if !r.at("#|") {
			return true
		}
		depth := 0
		for {
			switch {
			case r.i >= len(r.src):
				fail("klisp read: unclosed block comment")
			case r.at("#|"):
				depth++
				r.i += 2
			case r.at("|#"):
				depth--
				r.i += 2
			default:
				r.i++
			}
			if depth == 0 {
				break
			}
		}
	}
	return false
}

var (
	klispLabel   = regexp.MustCompile(`^#(\d+)([=#])`)
	klispDecimal = regexp.MustCompile(`^((?:#[eidEID])*[+-]?)(\d*)(?:(\.)(\d*))?([eEsSfFdDlL][+-]?\d+)?$`)
)

func (r *klispReader) datum() Value {
	if !r.skip() {
		fail("klisp read: unexpected end")
	}
	if m := klispLabel.FindStringSubmatch(r.src[r.i:min(len(r.src), r.i+12)]); m != nil {
		r.i += len(m[0])
		return r.label(m[1], m[2] == "#")
	}
	switch c := r.src[r.i]; {
	case r.at(`#\`):
		r.i += 2
		return r.char()
	case c == '(':
		r.i++
		return r.list()
	case c == ')':
		fail("klisp read: unexpected )")
	case c == '"':
		r.i++
		return r.str()
	case c == '\'':
		r.i++
		return list(intern("$quote"), r.datum())
	}
	start := r.i
	for r.i < len(r.src) && !r.delimiter() {
		r.i++
	}
	return klispAtom(r.src[start:r.i])
}

// References inside a labelled pair see that pair.
func (r *klispReader) label(id string, reference bool) Value {
	if reference {
		v, ok := r.labels[id]
		if !ok {
			fail("klisp read: unknown datum label #" + id + "#")
		}
		return v
	}
	hole := cons(nil, nil)
	r.labels[id] = hole
	d := r.datum()
	p, ok := d.(*Pair)
	if !ok {
		r.labels[id] = d
		return d
	}
	hole.car, hole.cdr = p.car, p.cdr
	return hole
}

func (r *klispReader) list() Value {
	var items []Value
	for {
		if !r.skip() {
			fail("klisp read: unclosed list")
		}
		if r.src[r.i] == ')' {
			r.i++
			return list(items...)
		}
		if r.src[r.i] == '.' {
			r.i++
			if r.i >= len(r.src) || r.delimiter() {
				tail := r.datum()
				if !r.skip() || r.src[r.i] != ')' {
					fail("klisp read: bad dotted list")
				}
				r.i++
				return listTail(items, tail)
			}
			r.i--
		}
		items = append(items, r.datum())
	}
}

func (r *klispReader) str() Value {
	var b strings.Builder
	for r.i < len(r.src) {
		c := r.src[r.i]
		r.i++
		if c == '"' {
			return constStr(b.String())
		}
		if c == '\\' && r.i < len(r.src) {
			c = r.src[r.i]
			r.i++
			if k := strings.IndexByte("ntr", c); k >= 0 {
				c = "\n\t\r"[k]
			}
		}
		b.WriteByte(c)
	}
	return fail("klisp read: unclosed string")
}

func klispAtom(s string) (v Value) {
	switch s {
	case "#real":
		return NoPrimary
	case "+inf.0":
		return ExactPosInf
	case "-inf.0":
		return ExactNegInf
	}
	text := s
	// Give short decimals the digits the report's grammar requires.
	if m := klispDecimal.FindStringSubmatch(s); m != nil && m[2]+m[4] != "" && m[3]+m[5] != "" {
		text = m[1] + first(m[2], "0") + "." + first(m[4], "0") + m[5]
	}
	if p := attempt(func() { v = readAll(text)[0] }); p != nil {
		if !strings.HasPrefix(p.msg, "read: ") {
			panic(p)
		}
		return intern(s)
	}
	return v
}

func first(s, otherwise string) string {
	if s != "" {
		return s
	}
	return otherwise
}

// ---- which failures count -----------------------------------------------------

var klispExtensionFiles = map[string]string{
	"bytevectors.k":  "bytevector feature not in R-1RK",
	"characters.k":   "character library not in R-1RK",
	"keywords.k":     "keyword syntax not in R-1RK",
	"libraries.k":    "klisp library loader extension not in R-1RK",
	"memory-ports.k": "bytevector ports extension not in R-1RK",
	"strings.k":      "string library not in R-1RK",
	"tables.k":       "table extension not in R-1RK",
	"vectors.k":      "vector library not in R-1RK",
	"system.k":       "time and system extension not in R-1RK",
	"error.k":        "error-object extension not in R-1RK",
}

var (
	reUnbound    = regexp.MustCompile(`problem unbound \(([^)]+)\)`)
	reExtension  = regexp.MustCompile(`^(vector|make-vector|bytevector|make-bytevector|string-for-each|string-map|char-upcase|char-downcase|table|make-table|keyword|#:|get-current-second|get-current-jiffy|get-jiffies-per-second|error-object|make-error-object|read-u8|peek-u8|write-u8)`)
	reRealText   = regexp.MustCompile(`\(string->number \\?"#real\\?"\)`)
	reWriteLabel = regexp.MustCompile(`\$output-test \(write .*#<cycle>.*#0=`)
	reFiles      = regexp.MustCompile(`file-exists\?|delete-file|rename-file|test-input-file`)
	reFormUses   = regexp.MustCompile(`make-bytevector|make-vector|bytevector|vector|string-|char-|keyword|table|get-current-second|get-current-jiffy|jiffies|error-object`)
)

// klispReason says why a failure is outside R-1RK, or "" when it counts.
func klispReason(file, text string) string {
	if r := klispExtensionFiles[file]; r != "" {
		return r
	}
	has := func(s string) bool { return strings.Contains(text, s) }
	name := ""
	if m := reUnbound.FindStringSubmatch(text); m != nil {
		name = m[1]
	}
	switch {
	// The printer hides a name that is not an R-1RK identifier, such as #:key.
	case has("problem unbound (#<symbol>)"):
		return "klisp keyword syntax not in R-1RK"
	case reRealText.MatchString(text):
		return "#real external representation not in R-1RK"
	case reWriteLabel.MatchString(text):
		return "datum labels in write output are not in R-1RK"
	case reExtension.MatchString(name):
		return "optional klisp feature not in R-1RK: " + name
	case has("$when") || has("$unless"):
		return "$when/$unless extensions are not in R-1RK"
	case has("make-kernel-standard-environment") && has("$binds?"):
		return "standard environment probe names optional klisp extensions not in R-1RK"
	case has("mut-ls!") || has("eval ls"):
		return "operand evaluation order and mutation during operand evaluation are unspecified by R-1RK §3.3"
	case file == "ports.k" && reFiles.MatchString(text):
		return "klisp file-system extension outside R-1RK"
	case file == "promises.k" && has("lazy-test-3"):
		return "klisp lazy stream test exceeds the form step budget"
	}
	return ""
}

func klispFormReason(file, text, status string) string {
	if r := klispReason(file, text); r != "" {
		return r
	}
	switch {
	case strings.Contains(text, "make-kernel-standard-environment"):
		return "standard environment probe names optional klisp extensions not in R-1RK"
	case status != "budget" && reFormUses.MatchString(text):
		return "form uses optional klisp extension not in R-1RK"
	case status == "budget":
		return "form exceeds the 16M step budget"
	}
	return ""
}

func (g *gates) klisp() {
	corpus := filepath.Join(g.dir, "corpus", "klisp")
	base := g.w.child(g.w.ground)
	for _, f := range forms(filepath.Join(g.dir, "klisp-prelude.vau")) {
		if o := g.w.try(f, base, 0); o.status != "ok" {
			fail("klisp-prelude.vau: " + o.text)
		}
	}
	names, _ := filepath.Glob(filepath.Join(corpus, "*.k"))
	names = slices.DeleteFunc(names, func(n string) bool {
		return filepath.Base(n) == "check.k" || filepath.Base(n) == "test-helpers.k"
	})
	sources := map[string]string{}
	for _, n := range names {
		sources[n], _ = readText(n)
	}

	// The port tests write files, so they get a folder of their own.
	work, err := os.MkdirTemp("", "vau-klisp-")
	if err != nil {
		fail(err.Error())
	}
	defer os.RemoveAll(work)
	os.Mkdir(filepath.Join(work, "tests"), 0o755)
	os.WriteFile(filepath.Join(work, "tests", "ports.k"), []byte(sources[filepath.Join(corpus, "ports.k")]), 0o644)
	home, _ := os.Getwd()
	os.Chdir(work)
	defer os.Chdir(home)

	reason := func(why string) (core bool, field Value) {
		if why == "" {
			return true, false
		}
		return false, constStr(why)
	}
	tally := regexp.MustCompile(`Tests Passed: (\d+)\nTests Failed: (\d+)\nTests Total: (\d+)`)
	total := map[string]int{}
	var files, failures, issues, results []Value
	for _, path := range names {
		file := filepath.Base(path)
		total["files"]++
		var program []Value
		if p := attempt(func() { program = readKlisp(sources[path]) }); p != nil {
			total["parse-error-files"]++
			g.complain("klisp %s: %s", file, p.msg)
			files = append(files, row("file", file, intern("parse-error"), 0, 0, 0, 0, 0, 0, 0, 0, 0, p.msg))
			results = append(results, row("result", file+"#parse", file, -1, intern("parse-error"), false, p.msg))
			continue
		}
		total["parsed-files"]++
		env := g.w.child(base)
		if o := g.w.try(readAll("(check-reset!)")[0], base, klispSetupSteps); o.status != "ok" {
			fail(file + ": check-reset! failed: " + o.text)
		}
		n := map[string]int{}
		for i, f := range program {
			o := g.w.try(f, env, klispSteps)
			status := o.status
			if status == "target-error" {
				status = "error"
				if o.unbound() {
					status = "unbound"
				}
			}
			n[status]++
			id := file + "#" + strconv.Itoa(i)
			if status == "ok" {
				results = append(results, row("result", id, file, i, intern(status), o.text, false))
				continue
			}
			results = append(results, row("result", id, file, i, intern(status), false, o.text))
			core, why := reason(klispFormReason(file, print(f), status))
			issues = append(issues, row("issue", file, i, intern(status), core, why))
			if core {
				total["core-issues"]++
				g.complain("klisp %s: %s: %s", id, status, o.text)
			} else {
				total["optional-issues"]++
			}
		}
		passed, failed, trouble := 0, 0, Value(false)
		report := g.w.try(readAll("(check-report)")[0], base, klispSetupSteps)
		if report.status != "ok" {
			trouble = constStr("check-report: " + report.text)
		} else if m := tally.FindStringSubmatch(str(report.value)); m != nil {
			passed, _ = strconv.Atoi(m[1])
			failed, _ = strconv.Atoi(m[2])
		} else {
			trouble = constStr("check-report: no counts in " + report.text)
		}
		if o := g.w.try(readAll("(check-failures)")[0], base, klispSetupSteps); o.status == "ok" {
			for p, ok := o.value.(*Pair); ok; p, ok = p.cdr.(*Pair) {
				text := print(p.car)
				core, why := reason(klispReason(file, text))
				failures = append(failures, row("failure", file, core, why, text))
				if core {
					total["core-failures"]++
					g.complain("klisp %s: %s", file, text)
				} else {
					total["optional-failures"]++
				}
			}
		}
		errors := n["unbound"] + n["error"]
		files = append(files, row("file", file, intern("parsed"), len(program), n["ok"], errors, n["budget"], 0,
			passed+failed, passed, failed, n["budget"], trouble))
		for k, v := range map[string]int{"forms": len(program), "form-ok": n["ok"], "form-error": errors, "form-budget": n["budget"],
			"checks": passed + failed, "passed": passed, "failed": failed, "skipped": n["budget"]} {
			total[k] += v
		}
	}
	total["parse-error"] = total["parse-error-files"]

	counts := []Value{intern("counts")}
	for _, k := range []string{"files", "parsed-files", "parse-error-files", "forms", "form-ok", "form-error", "form-budget",
		"form-host-error", "parse-error", "checks", "passed", "failed", "skipped", "core-failures", "optional-failures",
		"core-issues", "optional-issues"} {
		counts = append(counts, row(k, total[k]))
	}
	all := slices.Concat([]Value{list(counts...)}, files, failures, issues, results)
	g.record(filepath.Join(g.dir, "klisp-baseline.vau"),
		"; klisp-baseline.vau: (counts ...), (file ...), (failure file core reason text), (issue file index status core reason), (result id file index status value error)\n"+
			print(list(all...))+"\n")
	fmt.Printf("klisp: %d files, %d of %d checks pass, %d core failures\n", total["files"], total["passed"], total["checks"],
		total["core-failures"]+total["core-issues"])
}
