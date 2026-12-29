package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// The test program is also vau itself: with VAU_AS_MAIN set it runs main.
func TestMain(m *testing.M) {
	if os.Getenv("VAU_AS_MAIN") != "" {
		main()
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func vau(env []string, args ...string) *exec.Cmd {
	c := exec.Command(os.Args[0], args...)
	c.Env = append(append(os.Environ(), "VAU_AS_MAIN=1", "VAU_ROOT="+testRoot(),
		"VAU_MANIFESTS="+filepath.Join(testRoot(), "apps.vau")), env...)
	c.Stderr = os.Stderr
	return c
}
func testRoot() string {
	root, _ := filepath.Abs("../..")
	return root
}

// Every name self.vau takes from the seed, with thousands of arguments, valid
// and not.  The answers are those on which this seed and the node host it
// replaced agreed.
func TestSeedNames(t *testing.T) {
	source, err := os.ReadFile("testdata/calls.vau")
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile("testdata/answers.txt")
	if err != nil {
		t.Fatal(err)
	}
	env := makeGround()
	var calls, got []string
	for _, f := range readAll(string(source)) {
		if v := eval(f, env); v != Value(Inert) {
			calls, got = append(calls, print(f)), append(got, print(v))
		}
	}
	answers := strings.Split(strings.TrimSpace(string(want)), "\n")
	if len(got) != len(answers) {
		t.Fatalf("%d answers, want %d", len(got), len(answers))
	}
	// Processors may differ in the last digits of these; nothing else may.
	loose := regexp.MustCompile(`\(%num-(exp|log|sin|cos|tan|asin|acos|atan|expt) `)
	number := func(s string) float64 {
		x, err := strconv.ParseFloat(strings.TrimSuffix(strings.TrimPrefix(s, "(#t "), ")"), 64)
		if err != nil {
			return math.NaN()
		}
		return x
	}
	for i := range got {
		if got[i] == answers[i] {
			continue
		}
		x, y := number(got[i]), number(answers[i])
		if loose.MatchString(calls[i]) && math.Abs(x-y) <= 1e-12*max(math.Abs(x), math.Abs(y)) {
			continue
		}
		t.Errorf("%s\n got %s\nwant %s", calls[i], got[i], answers[i])
	}
}

// The evaluator in self.vau runs a second copy of itself.
func TestEvaluatorRunsItself(t *testing.T) {
	root := testRoot()
	w := newWorld(root)
	inner := w.eval(readAll("(make-environment (($vau () e e)))")[0], w.private).(*Encap)
	for _, f := range forms(filepath.Join(root, "src/kernel/self.vau")) {
		w.eval(f, inner)
	}
	run := func(source string) string {
		form := list(intern("ev"), list(intern("$quote"), readAll(source)[0]), intern("%ground"))
		return print(w.eval(form, inner))
	}
	run("($define! $quote ($vau (x) #ignore x))")
	run("($define! $lambda ($vau (formals . body) env (wrap (eval (cons $vau (cons formals (cons #ignore body))) env))))")
	for source, want := range map[string]string{
		"42":      "42",
		"(+ 1 2)": "3",
		"(call/cc ($lambda (k) (apply-continuation k 4)))":               "4",
		"(= (+ 1 (call/cc ($lambda (k) (apply-continuation k 11)))) 12)": "#t",
		"(= (guard-dynamic-extent () ($lambda () 13) ()) 13)":            "#t",
	} {
		if got := run(source); got != want {
			t.Errorf("%s: got %s, want %s", source, got, want)
		}
	}
}

// The last operand of $and? and $or? is a tail context (R-1RK 6.1.4, 6.1.5): a
// long loop through it takes no more memory than a short one.
func TestLastOperandIsTail(t *testing.T) {
	peak := func(op string, turns int) int64 {
		file := filepath.Join(t.TempDir(), "loop.vau")
		source := fmt.Sprintf("($define! f ($lambda (n) (%s ($if (=? n 0) #t (f (- n 1))))))\n(f %d)\n", op, turns)
		if err := os.WriteFile(file, []byte(source), 0o644); err != nil {
			t.Fatal(err)
		}
		c := vau(nil, file)
		if out, err := c.Output(); err != nil || strings.TrimSpace(string(out)) != "#t" {
			t.Fatalf("%s: %q %v", op, out, err)
		}
		return int64(c.ProcessState.SysUsage().(*syscall.Rusage).Maxrss)
	}
	for _, op := range []string{"$and? #t", "$or? #f"} {
		if short, long := peak(op, 100), peak(op, 30000); long > 3*short {
			t.Errorf("(%s ...): peak memory grew from %d to %d", op, short, long)
		}
	}
}

// A jump is work for the guards it passes, not for the frames, and guards add up.
func TestJumpsGoByGuards(t *testing.T) {
	defer func(limit int64) { stepLimit = limit }(stepLimit)
	w := loadAll(testRoot())
	cost := func(source string, n int) int64 {
		from := steps
		if o := w.try(readAll(fmt.Sprintf(source, n))[0], w.child(w.ground), caseSteps); o.status != "ok" || print(o.value) != "#t" {
			t.Fatalf("%s: %s %s", source, o.status, o.text)
		}
		return steps - from
	}
	const nest = "($define! nest ($lambda (n f) ($if (=? n 0) (f) (guard-dynamic-extent () ($lambda () (nest (- n 1) f)) ()))))"
	for what, source := range map[string]string{
		"a missed name under n frames": "($let () ($define! deep ($lambda (n) ($if (=? n 0) 0 ($sequence (eval (list $binds? (get-current-environment) ($quote nosuch)) (get-current-environment)) (+ 1 (deep (- n 1))))))) (<? 0 (deep %d)))",
		"from n guards into n others": "($let ((n %d) (k0 (list ())) (first (list #t))) " + nest +
			" (nest n ($lambda () (call/cc ($lambda (k) (set-car! k0 k))))) ($if (car first) ($sequence (set-car! first #f) (nest n ($lambda () (apply-continuation (car k0) 1)))) #t))",
	} {
		if short, long := cost(source, 100), cost(source, 400); long > 5*short {
			t.Errorf("%s: %d steps at 100, %d at 400", what, short, long)
		}
	}
}

func TestExtraManifests(t *testing.T) {
	dir := t.TempDir()
	write := func(name, text string) string {
		p := filepath.Join(dir, name)
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	write("lab/src/ext/probe.vau", "($define! lab-probe 41)")
	absolute := write("other/abs.vau", "($define! abs-probe 1)")
	manifests := write("lab/lab.vau", `((x "src/ext/probe.vau"))`) + ":" + write("more.vau", `((x "`+absolute+`"))`)
	out, err := vau([]string{"VAU_MANIFESTS=" + manifests}, write("ask.vau", "(+ lab-probe abs-probe)")).Output()
	if err != nil || strings.TrimSpace(string(out)) != "42" {
		t.Fatalf("got %q, %v", out, err)
	}
}

// client is one connection to a session in this process.
type client struct {
	t  *testing.T
	in *bufio.Reader
	c  net.Conn
}

func connect(t *testing.T, s *session) *client {
	here, there := net.Pipe()
	go s.talk(there, there)
	t.Cleanup(func() { here.Close() })
	return &client{t, bufio.NewReader(here), here}
}
func (c *client) send(q string) sessionReply {
	c.t.Helper()
	var r sessionReply
	io.WriteString(c.c, q+"\n")
	line, err := c.in.ReadBytes('\n')
	if err == nil {
		err = json.Unmarshal(line, &r)
	}
	if err != nil {
		c.t.Fatal(err)
	}
	return r
}
func (c *client) eval(source string) sessionReply {
	c.t.Helper()
	q, _ := json.Marshal(map[string]any{"id": 1, "source": source, "json": true})
	return c.send(string(q))
}
func (c *client) want(source, output string) {
	c.t.Helper()
	if r := c.eval(source); !r.OK || r.Output != output {
		c.t.Errorf("%s: got %+v, want %s", source, r, output)
	}
}

func testSession(t *testing.T) *session {
	s := newSession(testRoot(), "")
	if p := s.boot(); p != nil {
		t.Fatal(p.msg, p.detail())
	}
	return s
}

func TestSessionIsShared(t *testing.T) {
	s := testSession(t)
	a, b := connect(t, s), connect(t, s)
	a.want("($define! shared 40)", "")
	b.want("(+ shared 2)", "42")
	if r := b.eval("(session)"); !strings.Contains(r.Output, "pid") {
		t.Error("no session facts:", r)
	}
	if r := b.eval("(help)"); !strings.Contains(r.Output, "session") {
		t.Error("no help:", r)
	}
	// The session's top level shadows a ground name for itself only (R-1RK 3.2).
	a.want("($define! car 999)", "")
	b.want("(eval ($quote (car ($quote (1 2)))) (make-kernel-standard-environment))", "1")
	if r := a.send("nonsense"); r.OK || r.Problem != "malformed request" {
		t.Error(r)
	}
	if r := a.eval("(+ 1"); r.OK || !r.Read {
		t.Error("an unclosed form should be a read problem:", r)
	}
	if r := a.send(`{"op":"reset"}`); !r.OK {
		t.Error(r)
	}
	if r := b.eval("shared"); r.OK {
		t.Error("a reset keeps nothing:", r)
	}
}

func TestSessionSurface(t *testing.T) {
	s := testSession(t)
	a, b := connect(t, s), connect(t, s)
	frame := func(c *client, source string) (f map[string]any) {
		t.Helper()
		if r := c.eval(source); !r.OK {
			t.Fatal(r)
		} else if err := json.Unmarshal(r.JSON, &f); err != nil {
			t.Fatal(err)
		}
		return f
	}
	step := func(name, action string) string {
		return "($define! %step (surface-step " + name + " " + action + " 60)) ($define! " + name + " (car %step)) (cadr %step)"
	}
	moved := frame(a, step("surface", "(key-action ($quote down))"))
	if moved["locus"] != "(1)" || moved["lens"] != "form" || moved["depth"] != 1.0 {
		t.Error("down:", moved)
	}
	if seen := frame(b, "(surface-frame surface 60)"); seen["left"] != moved["left"] || seen["locus"] != "(1)" {
		t.Error("the other client sees", seen)
	}
	// Two surfaces replay the same keys to the same frame.
	a.want("($define! sa (make-surface (surface-state surface))) ($define! sb (make-surface (surface-state surface)))", "")
	for _, key := range []string{"down", "enter", "lens-next"} {
		x, y := frame(a, step("sa", "(key-action ($quote "+key+"))")), frame(b, step("sb", "(key-action ($quote "+key+"))"))
		if !reflect.DeepEqual(x, y) {
			t.Errorf("%s: %v and %v", key, x, y)
		}
	}
	if end := frame(a, "(surface-frame sa 60)"); end["locus"] != "(2 0)" || end["lens"] != "row" {
		t.Error("replay ends at", end)
	}
	if top := frame(a, "($define! sc (make-surface (surface-state surface))) "+step("sc", "(key-action ($quote esc))")); !reflect.DeepEqual(top["effects"], []any{"quit"}) {
		t.Error("esc at the top asks to quit:", top["effects"])
	}
}

// An endless request stops once its client has gone; others are then served.
func TestSessionDropsLostClients(t *testing.T) {
	s := testSession(t)
	lost := connect(t, s)
	io.WriteString(lost.c, `{"source":"($define! f ($lambda () (f))) (f)"}`+"\n")
	time.Sleep(100 * time.Millisecond)
	lost.c.Close()
	done := make(chan bool)
	other := connect(t, s)
	go func() { other.want("(+ 1 2)", "3"); close(done) }()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("the session is stuck")
	}
}

// A reset that meets a broken file keeps the session as it was.
func TestSessionSurvivesBadFiles(t *testing.T) {
	dir := t.TempDir()
	if err := os.CopyFS(filepath.Join(dir, "src"), os.DirFS(filepath.Join(testRoot(), "src"))); err != nil {
		t.Fatal(err)
	}
	list, _ := os.ReadFile(filepath.Join(testRoot(), "vau.vau"))
	os.WriteFile(filepath.Join(dir, "vau.vau"), list, 0o644)
	apps, _ := os.ReadFile(filepath.Join(testRoot(), "apps.vau"))
	os.WriteFile(filepath.Join(dir, "apps.vau"), apps, 0o644)
	s := newSession(dir, "")
	if p := s.boot(); p != nil {
		t.Fatal(p.msg, p.detail())
	}
	c := connect(t, s)
	c.want("($define! kept 7)", "")
	file := filepath.Join(dir, "src/ext/channel.vau")
	good, _ := os.ReadFile(file)
	os.WriteFile(file, []byte("(no-such-name)"), 0o644)
	if r := c.send(`{"op":"reset"}`); r.OK || !strings.Contains(r.Detail, "no-such-name") {
		t.Error(r)
	}
	c.want("kept", "7")
	os.WriteFile(file, good, 0o644)
	if r := c.send(`{"op":"reset"}`); !r.OK {
		t.Error(r)
	}
}

// Started together, one server serves and the other steps aside.
func TestOneSessionPerSocket(t *testing.T) {
	dir, err := os.MkdirTemp("", "vau") // t.TempDir is too long for a socket
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	socket := filepath.Join(dir, "s")
	ended := make(chan error, 2)
	for range 2 {
		c := vau(nil, "serve", "--socket", socket)
		if err := c.Start(); err != nil {
			t.Fatal(err)
		}
		defer c.Process.Kill()
		go func() { ended <- c.Wait() }()
	}
	if err := <-ended; err != nil {
		t.Error("the second server should leave quietly:", err)
	}
	for !reachable(socket) {
		time.Sleep(20 * time.Millisecond)
	}
	if out, err := vau([]string{"VAU_SESSION_SOCK=" + socket}, "eval", "(+ 40 2)").Output(); string(out) != "42\n" {
		t.Errorf("got %q, %v", out, err)
	}
}

// The editor and flow take their keys from the table in keys.vau.
func TestKeyTable(t *testing.T) {
	t.Setenv("VAU_ROOT", testRoot())
	for where, want := range map[string]map[string]string{
		"flow":   {"k": "up", "G": "bottom", "enter": "act", "esc": "back", "tab": "pane"},
	} {
		table := keyTable(where)
		for key, command := range want {
			if table[key] != command {
				t.Errorf("%s %s: %q, not %q", where, key, table[key], command)
			}
		}
	}
}

// Text from a program cannot move the cursor, and a style becomes a color.
func TestStyledLines(t *testing.T) {
	lines := toSlice(readAll(`((("ab" now (call 1)) "c") () ("d"))`)[0])
	if got := styledLines(lines, true); got != "\x1b[1;36mab\x1b[0mc\r\n\r\nd" {
		t.Errorf("%q", got)
	}
	if got := styledLines([]Value{list(newStr("a\x1b[2J\nb"))}, false); got != "a·[2J·b" {
		t.Errorf("%q", got)
	}
}

func TestKeyNames(t *testing.T) {
	for seq, want := range map[string]string{"A": "up", "1;2B": "shift-down", "1;4C": "shift-alt-right", "1;9D": "cmd-left",
		"115;9u": "cmd-s", "122;10u": "shift-cmd-z", "99;5u": "quit", "27u": "esc", "5~": "pageup", "3~": "delete", "Z": "shift-tab",
		"<0;3;4M": "click 3 4", "<0;3;4m": "", "<65;1;1M": "wheel-down 1 1", "1;2R": ""} {
		if got := keyName(seq[:len(seq)-1], seq[len(seq)-1]); got != want {
			t.Errorf("%s: %q, not %q", seq, got, want)
		}
	}
}

func TestProposals(t *testing.T) {
	t.Setenv("VAU_PROPOSALS", t.TempDir())
	file := filepath.Join(t.TempDir(), "a.vau")
	if p, _ := readProposal(file); p.state != "" {
		t.Errorf("%v", p)
	}
	want := proposal{"waiting", "a\n\"b\"", "c\\", "why", "ada"}
	if err := want.write(file); err != nil {
		t.Fatal(err)
	}
	if got, _ := readProposal(file); got != want {
		t.Errorf("%q", got)
	}
}

func TestDeskRows(t *testing.T) {
	dir := t.TempDir()
	line := func(clock, exit, dir, command string) string {
		return "2026-01-01 " + clock + "\t" + exit + "\t" + dir + "\t" + command + "\x00"
	}
	rows := historyRows(line("09:00:00", "0", "/elsewhere", "no")+line("10:00:00", "0", dir, "make")+
		line("11:00:00", "2", dir, "ls\ta\nb")+line("11:30:00", "2", dir, "make test")+
		line("12:00:00", "0", dir, "make")+line("12:30:00", "-1", dir, "pi --x"), dir)
	titles := func(rows []deskRow) (out string) {
		for _, r := range rows {
			out += r.mark + r.title + "|"
		}
		return
	}
	if got := titles(rows); got != "pi --x|make|✗make test|✗ls\ta\nb|" {
		t.Errorf("%q", got)
	}
	// One row for each thing: the task took in its last run, and the pane pi.
	d := &desk{session: "s1"}
	d.all = oneEach("s1", []deskRow{{kind: "pane", id: "b1", title: "notes", program: "pi", mark: "●", where: "s1"}, {kind: "pane", id: "b2", title: "far", mark: "●", detail: "  other", where: "s2"}},
		[]deskRow{{kind: "command", id: "mise run test", title: "test", detail: "make test"}}, rows)
	if got := titles(d.all); got != "●notes|●far|✗test|make|✗ls\ta\nb|" {
		t.Errorf("%q", got)
	}
	for words, want := range map[string]int{"": 4, "OTHER far": 2, "make": 2, "none": 1} {
		if got := toSlice(d.fits(words)); len(got) != want {
			t.Errorf("%q %v", words, got)
		}
	}
	for text, want := range map[string]bool{"make test": true, "rm -r é": true, "a\nb": false, "a\r": false, "a\tb": false, "\x1b[A": false} {
		if typable(text) != want {
			t.Errorf("typable %q", text)
		}
	}
}

func TestDeskTalkRows(t *testing.T) {
	rows := talkRows("why", "because it is\nand that is all")
	if got := rows[0]; got.mark != "›" || got.title != "why" {
		t.Errorf("question %v", got)
	}
	if len(rows) != 3 || rows[1].mark != "↳" || rows[1].title != "because it is" {
		t.Errorf("answer %v", rows)
	}
	d := &desk{session: "s1", all: []deskRow{{kind: "pane", id: "b1", title: "shell", where: "s1"}}, talk: rows}
	got := toSlice(d.fits(""))
	if len(got) != 5 || str(toSlice(got[0])[0]) != "actor" || str(toSlice(got[1])[2]) != "why" || str(toSlice(got[4])[2]) != "shell" {
		t.Errorf("fits %v", got)
	}
	if got := toSlice(d.fits("why")); len(got) != 2 || str(toSlice(got[0])[0]) != "line" {
		t.Errorf("filtered %v", got)
	}
}

// The line that control is on at each move, also after a call that did not return.
func TestRunLines(t *testing.T) {
	t.Setenv("VAU_ROOT", "../..")
	h := &treesHost{}
	if e := attempt(func() { h.w = loadAll(findRoot()); h.env = h.w.child(h.w.ground) }); e != nil {
		t.Fatal(e.msg)
	}
	for text, want := range map[string]string{
		"($define! f\n ($lambda (x)\n  ($if (=? x 0)\n   (list 0)\n   (f\n    (- x 1)))))\n(f 1)": "0 7 6 4 6 0",
		"($define! g ($lambda (k)\n (apply-continuation k 1)))\n(list\n ($let/cc k\n  (g k)))":  "0 4 5 2 2 5 0",
	} {
		if p := h.run("run", text, treesSteps).problem(); p != "" {
			t.Fatal(p)
		}
		moves, _ := h.eval("(trees-moves run)")
		var got []string
		for i := range intOf(moves) {
			line, _ := h.eval(fmt.Sprintf("(trees-line run %d)", i+1))
			got = append(got, print(line))
		}
		if s := strings.Join(got, " "); s != want {
			t.Errorf("%s\nlines %s, not %s", text, s, want)
		}
	}
}

func TestDeskActorsAndClips(t *testing.T) {
	panes := []deskRow{{kind: "pane", id: "b1", title: "pi", detail: "  far", where: "s1"}}
	store := &flowStore{order: []string{"old", "gone", "now"}, info: map[string]flowInfo{
		"old":  {"name": "old", "block": "b1", "task": "before"},
		"gone": {"name": "gone", "block": "b9", "task": "fix it", "status": "failed"},
		"now":  {"name": "now", "block": "b1", "task": "write"}}}
	past := withActors(panes, store)
	if panes[0].detail != "write  far" || len(past) != 1 || past[0].title != "fix it" || past[0].mark != "✗" {
		t.Errorf("%v %v", panes, past)
	}
	d := &desk{session: "s1", copied: map[string]string{"c1": "hunter2\nx"}, all: append(append(panes, past...),
		deskRow{kind: "door", id: "clip ", title: "clipboard"}, deskRow{kind: "clip", id: "c1", title: "hunter2 x"})}
	// A clip or a past agent is shown only when its kind is asked for.  Otherwise
	// the one row is the words, as a command.
	for words, want := range map[string]string{"hunter2": "command", "clip": "clip", "clip hunter2": "clip", "clip no": "command", "fix": "command", "agent": "actor", "agents fix": "actor"} {
		if got := toSlice(d.fits(words)); len(got) != 1 || str(toSlice(got[0])[0]) != want {
			t.Errorf("%q %v", words, got)
		}
	}
	if got := toSlice(d.fits("")); len(got) != 2 {
		t.Errorf("%v", got)
	}
	if d.text(d.all[3]) != "hunter2\nx" {
		t.Error("the whole clip")
	}
}
