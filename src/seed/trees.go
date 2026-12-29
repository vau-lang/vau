package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// vau trees FILE draws a program beside its run.  Everything seen is a surface
// in vau, src/ext/trees-view.vau, and the keys are in src/ext/keys.vau.  This
// runs the file, again when it is saved, sends keys and ticks, and draws lines
// of spans.  --print writes the picture once.

const treesSteps = 50_000_000

type treesHost struct {
	w       *world
	env     *Encap
	file    string
	changed time.Time
	frame   Value
	before  Value  // the frame before that
	problem string // why the last step failed
	textToo bool   // a file that is not a program is shown, and not run
	// first is given each key before the view, and says whether it took it.
	first func(key string) bool
	// view is the source of the surface to show after a run.  problem is why
	// there is no run.
	view func(problem string) string
}

func (h *treesHost) eval(source string) (Value, string) {
	o := h.w.try(readAll(source)[0], h.env, treesSteps)
	return o.value, o.problem()
}

func (o outcome) problem() string {
	if o.status == "ok" {
		return ""
	}
	return strings.TrimSpace(o.text)
}

// run binds name to the run of a program, which knows the lines it was on.
func (h *treesHost) run(name, text string, budget int64) (o outcome) {
	if e := attempt(func() {
		h.w.eval(list(intern("$define!"), intern("where"), h.w.eval(intern("%seed-line"), h.w.private)), h.env)
		forms := list(intern("$quote"), list(readLines(text)...))
		atLine = 0
		o = h.w.try(list(intern("$define!"), intern(name), list(intern("run-trees"), forms, intern("where"))), h.env, budget)
	}); e != nil {
		return outcome{status: "read", text: e.msg}
	}
	return o
}

// load runs the file and sets the view.
func (h *treesHost) load() (problem string) {
	if info, err := os.Stat(h.file); err == nil {
		h.changed = info.ModTime()
	}
	if isProgram(h.file) || !h.textToo {
		if text, err := readText(h.file); err != nil {
			problem = fileError(err, h.file)
		} else {
			problem = h.run("run", text, treesSteps).problem()
		}
	}
	_, h.problem = h.eval("($define! view " + h.view(oneLine(problem)) + ")")
	return problem
}

// open finds the file and loads vau.
func (h *treesHost) open(name string) {
	file, err := filepath.Abs(name)
	if err == nil {
		_, err = os.Stat(file)
	}
	if err != nil {
		exit(1, "vau:", err)
	}
	h.file = file
	if e := attempt(func() { h.w = loadAll(findRoot()); h.env = h.w.child(h.w.ground) }); e != nil {
		exit(1, "vau:", e.msg, e.detail())
	}
}

func (h *treesHost) has(effect string) bool {
	for _, e := range toSlice(field(h.frame, "effects")) {
		if str(e) == effect {
			return true
		}
	}
	return false
}

// loop draws and answers keys until the person leaves.  after follows each key,
// and each tick, when key is "".
func (h *treesHost) loop(after func(key string)) {
	s := openScreen()
	defer s.close()
	if h.first != nil { // a view that is also typed in
		s.ask("\x1b[>1u\x1b[?2004h\x1b[?1002h\x1b[?1006h", "\x1b[<u\x1b[?2004l\x1b[?1002l\x1b[?1006l\x1b[0 q")
	}
	h.step("")
	h.paint(s)
	for tick := time.Tick(600 * time.Millisecond); ; h.paint(s) {
		key := ""
		select {
		case <-s.stop:
			return
		case <-s.resized:
			h.step("")
			continue
		case <-tick:
			if info, err := os.Stat(h.file); err == nil && !info.ModTime().Equal(h.changed) {
				h.load()
				h.step("")
			} else if print(field(h.frame, "playing")) == "#t" {
				h.step("(tick-action)")
			}
		case key = <-s.keys:
			if h.first != nil && h.first(key) {
				continue
			}
			h.step("(key-action " + print(newStr(key)) + ")")
			if key == "quit" || h.has("quit") {
				return
			}
		}
		if after != nil {
			after(key)
		}
	}
}

// step does an action, or only draws when there is none.  A step that fails
// leaves the view as it was.
func (h *treesHost) step(action string) {
	cols, rows := screenSize()
	source := fmt.Sprintf("(surface-frame view %d %d)", cols, rows)
	if action != "" {
		source = fmt.Sprintf("($sequence ($define! step (surface-step view %s %d %d)) ($define! view (car step)) (cadr step))", action, cols, rows)
	}
	v, problem := h.eval(source)
	if h.problem = problem; problem == "" {
		h.before, h.frame = h.frame, v
	}
}

func (h *treesHost) paint(s *screen) {
	if len(s.keys) > 0 { // more was typed already, so this would not be seen
		return
	}
	lines := toSlice(field(h.frame, "lines"))
	if panes := toSlice(field(h.frame, "panes")); len(panes) > 0 {
		lines = layPanes(panes, field(h.frame, "beside") == true)
	}
	foot := toSlice(field(h.frame, "foot"))
	if cols, _ := screenSize(); h.first != nil && len(foot) == 3 { // where it stands is a bar
		foot[1] = list(spanOf(fitText(" "+spanText(toSlice(foot[1])[0]), cols), "bar"))
	}
	lines = append(lines, foot...)
	if h.problem != "" {
		lines = append(lines, list(newStr(oneLine(h.problem))))
	}
	s.paint(styledLines(lines, os.Getenv("NO_COLOR") == "") + caretOf(lines))
}

// field is the value of a name in a frame.
func field(frame Value, name string) Value {
	if frame == nil { // nothing was drawn yet
		return Nil
	}
	for _, row := range toSlice(frame) {
		if p := row.(*Pair); str(p.car) == name {
			return p.cdr
		}
	}
	return Nil
}

// What the words for a span's meaning look like; see src/ext/span.vau.
var spanStyles = map[string]string{
	"head": "1", "rule": "2", "arrow": "36", "now": "1;36", "good": "32",
	"warn": "33", "bad": "31", "bug": "1;31", "again": "35",
	// Source text, and what is behind it.
	"changed": "1;33", "note": "90", "text": "32", "number": "33", "word": "35", "name": "34",
	"line": "48;2;42;43;60", "lit": "48;2;36;74;72", "picked": "48;2;69;71;110", "match": "30;43", "bar": "48;2;49;50;68",
}

// codeOf is the color code of a style, or of several joined by +.
func codeOf(style string) string {
	var codes []string
	for _, word := range strings.Split(style, "+") {
		if code := spanStyles[word]; code != "" {
			codes = append(codes, code)
		}
	}
	return strings.Join(codes, ";")
}

// caretOf puts the terminal's own cursor, a bar, where a line has a caret span.
func caretOf(lines []Value) string {
	for y, line := range lines {
		x := 1
		for _, item := range toSlice(line) {
			if p, ok := item.(*Pair); ok {
				if more, ok := p.cdr.(*Pair); ok && print(more.car) == "caret" {
					return fmt.Sprintf("\x1b[%d;%dH\x1b[6 q\x1b[?25h", y+1, x)
				}
			}
			x += cellsOf(spanText(item))
		}
	}
	return ""
}

func styledLines(lines []Value, color bool) string {
	var b strings.Builder
	for i, line := range lines {
		if i > 0 {
			b.WriteString("\r\n")
		}
		for _, item := range toSlice(line) {
			text, style := item, ""
			if p, ok := item.(*Pair); ok {
				text = p.car
				if more, ok := p.cdr.(*Pair); ok {
					style = codeOf(print(more.car))
				}
			}
			// A string in the program may hold a newline or an escape.
			shown := strings.Map(func(r rune) rune {
				if r < ' ' || r == 0x7f {
					return '·'
				}
				return r
			}, str(text))
			if color && style != "" && shown != "" {
				shown = "\x1b[" + style + "m" + shown + "\x1b[0m"
			}
			b.WriteString(shown)
		}
	}
	return b.String()
}

// page prints one page of the run for a reader with no keys; see the pages in
// src/ext/trees-view.vau.
func (h *treesHost) page(source string) {
	v, problem := h.eval(source)
	if problem != "" {
		exit(1, "vau trees:", problem)
	}
	parts := toSlice(v)
	if parts[0] != true {
		exit(1, "vau trees:", str(parts[1]))
	}
	fmt.Println(str(parts[1]))
}

// keysMain prints the keys of the places named, or of those a person meets first.
func keysMain(args []string) {
	if len(args) == 0 {
		args = []string{"tree", "card", "ask", "desk"}
	}
	h := &treesHost{}
	if e := attempt(func() { h.w = loadAll(findRoot()); h.env = h.w.child(h.w.ground) }); e != nil {
		exit(1, "vau:", e.msg, e.detail())
	}
	var places []Value
	for _, a := range args {
		if len(keyTable(a)) == 0 {
			exit(2, "vau keys: no place", a)
		}
		places = append(places, intern(a))
	}
	v, problem := h.eval("(key-page ($quote " + print(list(places...)) + "))")
	if problem != "" {
		exit(1, "vau keys:", problem)
	}
	fmt.Println(str(v))
}

// shellWord is s as one word of a shell line.
func shellWord(s string) string {
	if strings.Trim(s, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_-./") == "" {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func treesMain(args []string) {
	var once, fold, values bool
	page := ""
	switch {
	case len(args) == 2 && args[0] == "--calls":
		page, args = "(trees-calls-page run)", args[1:]
	case len(args) == 3 && args[0] == "--card":
		page, args = "(trees-card-page run "+print(newStr(args[1]))+")", args[2:]
	case len(args) == 3 && args[0] == "--ask":
		page, args = "(trees-ask-page run "+print(newStr(args[1]))+` "bin/vau trees --ask" `+print(newStr(shellWord(args[2])))+")", args[2:]
	}
	for option := map[string]*bool{"--print": &once, "--fold": &fold, "--values": &values}; len(args) > 1 && option[args[0]] != nil; args = args[1:] {
		*option[args[0]] = true
	}
	if len(args) != 1 || strings.HasPrefix(args[0], "-") {
		exit(2, "usage: vau trees [--print] [--fold] [--values] FILE\n       vau trees --calls FILE | --card N FILE | --ask ANSWERS FILE")
	}
	h := &treesHost{}
	h.open(args[0])
	flag := map[bool]string{false: "#f", true: "#t"}
	started := false
	h.view = func(problem string) string {
		state := "(surface-state view)"
		if !started {
			run := map[bool]string{true: "run", false: "()"}[problem == ""]
			state = "(make-trees-view " + run + " " + print(newStr(filepath.Base(h.file))) + " " + flag[fold] + " " + flag[values] + ")"
		} else if problem == "" {
			state = "(trees-view-reload " + state + " run)"
		}
		if problem != "" {
			state = "(trees-view-problem " + state + " " + print(newStr(problem)) + ")"
		}
		started = true
		return "(trees-surface " + state + ")"
	}
	problem := h.load()
	if page != "" {
		if problem != "" {
			exit(1, "vau trees:", problem)
		}
		h.page(page)
		return
	}
	if once || !isTerminal(os.Stdout) || !isTerminal(os.Stdin) {
		if problem != "" {
			exit(1, "vau trees:", problem)
		}
		h.load() // a new view starts at the first move, a reloaded one at the last
		cols, _ := screenSize()
		h.frame, _ = h.eval(fmt.Sprintf("(surface-frame view %d #f)", cols))
		fmt.Println(strings.ReplaceAll(styledLines(toSlice(field(h.frame, "lines")), false), "\r", ""))
		return
	}
	h.loop(nil)
}
