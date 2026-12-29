package main

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

// vau flow as a normal terminal app: one process owns its screen, view, and
// clock. Vau computes rows, lenses, detail, and the frame; Go reads the flow
// store, talks to rex, and draws.

type flowScreen struct {
	count     int
	index     int
	lens      int
	lensName  string
	locus     string
	text      string
	left      string
	right     string
	invariant string
}

type flowTerm struct {
	w          *world
	env        *Encap
	storePath  string
	target     string
	lens       int
	index      int
	message    string
	lastMod       int64
	lastSize      int64
	lastRecent    int64
	lastRecentKey string
	store         *flowStore
	ids        []string
	payloads   map[string]string
	targets    map[string]string
	lastPaint  string
	lastBuild  int64
	actorsVal  Value
	shotsVal   Value
	clipsVal   Value
	trailVal   Value
	pane       int
	detailScroll int
}

// flowPath is the log that flow writes.
func flowPath() string {
	home, _ := os.UserHomeDir()
	return first(strings.TrimSpace(os.Getenv("FLOW_STORE")), filepath.Join(home, ".pi", "flow", "flow.vau"))
}

func flowTermMain(lens int) {
	t := &flowTerm{
		w:         loadAll(findRoot()),
		storePath: flowPath(),
		target:    first(strings.TrimSpace(os.Getenv("REX_BLOCK")), strings.TrimSpace(os.Getenv("REX_SESSION"))),
		lens:      ((lens % 5) + 5) % 5,
		payloads:  map[string]string{},
		targets:   map[string]string{},
	}
	t.env = t.w.child(t.w.ground)
	if !isTerminal(os.Stdin) {
		exit(1, "vau: this app needs a terminal")
	}
	s := openScreen()
	defer s.close()
	t.refresh()
	t.repaint(s)
	tick, keys := time.Tick(time.Second), keyTable("flow")
	for {
		select {
		case <-s.stop:
			return
		case <-s.resized:
			t.repaint(s)
		case <-tick:
			if t.refresh() {
				t.repaint(s)
			}
		case key := <-s.keys:
			t.message = ""
			switch keys[key] {
			case "quit":
				return
			case "pane":
				t.pane = 1 - t.pane
			case "back":
				if t.pane == 0 {
					continue
				}
				t.pane = 0
			case "down":
				t.move(1)
			case "up":
				t.move(-1)
			case "top":
				if t.pane == 0 {
					t.setIndex(0)
				} else {
					t.detailScroll = 0
				}
			case "bottom":
				if t.pane == 0 {
					t.setIndex(1 << 20)
				} else {
					t.detailScroll = 1 << 20
				}
			case "lens-prev":
				if t.pane == 0 {
					t.setLens(t.lens - 1)
				}
			case "lens-next":
				if t.pane == 0 {
					t.setLens(t.lens + 1)
				}
			case "act":
				t.act()
			default:
				continue
			}
			t.repaint(s)
		}
	}
}

func (t *flowTerm) repaint(s *screen) {
	text := t.text()
	if text == t.lastPaint {
		return
	}
	t.lastPaint = text
	s.paint(text)
}

func vstr(s string) Value { return constStr(s) }

func (w *world) call(env *Encap, name string, args ...Value) Value {
	q := intern("$quote")
	items := make([]Value, 0, 1+len(args))
	items = append(items, intern(name))
	for _, a := range args {
		items = append(items, list(q, a))
	}
	return w.eval(list(items...), env)
}

// refresh reads the store and recent items and reports whether what the frame
// shows changed.  Rendering is a vau call, so an idle tick must not redraw.
func (t *flowTerm) refresh() bool {
	changed := false
	stale := t.store == nil
	if st, err := os.Stat(t.storePath); err == nil {
		stale = stale || st.ModTime().UnixMilli() != t.lastMod || st.Size() != t.lastSize
	}
	now := time.Now().UnixMilli()
	if stale && (t.store == nil || now-t.lastBuild >= 1500) {
		if st, err := os.Stat(t.storePath); err == nil {
			t.lastMod, t.lastSize = st.ModTime().UnixMilli(), st.Size()
		}
		t.lastBuild = now
		t.store = readStore(t.storePath)
		app := &flowApp{store: t.store, target: t.target}
		app.choose()
		t.ids = app.ids
		t.buildActors()
		t.buildTrail()
		changed = true
	}
	if t.lastRecent == 0 || now-t.lastRecent > 10000 {
		t.lastRecent = now
		shots, clips, payloads := readRecent(120)
		key := print(recentValue(shots)) + print(recentValue(clips))
		if key != t.lastRecentKey {
			t.lastRecentKey = key
			t.payloads = payloads
			t.buildRecent(shots, clips)
			changed = true
		}
	}
	return changed
}

func (t *flowTerm) buildActors() {
	t.targets = map[string]string{}
	var rows []Value
	for _, id := range t.ids {
		info := t.store.info[id]
		acts := t.store.acts[id]
		name := first(info["name"], id)
		if info["block"] != "" {
			t.targets[name] = info["session"] + "\t" + info["block"]
		}
		var trail []string
		for i := len(acts) - 1; i >= 0 && len(trail) < 6; i-- {
			trail = append(trail, first(acts[i].op, "-")+" "+oneLine(acts[i].result))
		}
		model := info["model"]
		if i := strings.LastIndex(model, "/"); i >= 0 {
			model = model[i+1:]
		}
		phase := first(info["phase"], first(info["status"], "-"))
		rows = append(rows, list(
			vstr(id), vstr(name),
			vstr(shortAge(info.started())), vstr(phase),
			vstr(oneLine(info["task"])), vstr(first(info["locus"], "-")),
			vstr(shortID(first(info["block"], info["session"]))),
			vstr(strings.Join(trail, " · ")),
			vstr(info["cwd"]), vstr(model),
			vstr(first(info["kind"], "-")), vstr(first(info["status"], "-")),
			vstr(shortID(info["session"])), vstr(shortID(info["window"])),
		))
	}
	t.actorsVal = list(rows...)
}

func (t *flowTerm) buildTrail() {
	type actRow struct {
		at   int64
		text Value
	}
	var recentActs []actRow
	for _, id := range t.ids {
		info := t.store.info[id]
		name := first(info["name"], id)
		acts := t.store.acts[id]
		for i := len(acts) - 1; i >= 0; i-- {
			at := acts[i].at
			text := list(
				vstr(id), vstr(name),
				vstr(shortAge(at)), vstr(fmt.Sprintf("%d", i+1)),
				vstr(first(acts[i].op, "-")), vstr(oneLine(acts[i].result)),
				vstr(time.UnixMilli(at).Format("15:04:05")), vstr(fmt.Sprintf("%d", len(acts))),
			)
			recentActs = append(recentActs, actRow{at: at, text: text})
		}
	}
	sort.SliceStable(recentActs, func(i, j int) bool { return recentActs[i].at > recentActs[j].at })
	if len(recentActs) > 300 {
		recentActs = recentActs[:300]
	}
	var rows []Value
	for _, a := range recentActs {
		rows = append(rows, a.text)
	}
	t.trailVal = list(rows...)
}

func recentValue(items []recentItem) Value {
	var rows []Value
	for _, it := range items {
		rows = append(rows, list(
			vstr(it.id), vstr(it.kind), vstr(it.clock), vstr(it.where),
			vstr(it.preview), vstr(it.detail),
		))
	}
	return list(rows...)
}

func (t *flowTerm) buildRecent(shots, clips []recentItem) {
	t.shotsVal = recentValue(shots)
	t.clipsVal = recentValue(clips)
}

func (t *flowTerm) screen(cols int) flowScreen {
	v := t.w.call(t.env, "flow-screen",
		t.actorsVal, t.shotsVal, t.clipsVal, t.trailVal,
		Int(t.lens), Int(t.index), Int(cols))
	xs := toSlice(v)
	if len(xs) < 9 {
		return flowScreen{invariant: "(no flow frame)"}
	}
	intOf := func(v Value) int {
		if n, ok := v.(Int); ok {
			return int(n)
		}
		return 0
	}
	strOf := func(v Value) string {
		if s, ok := v.(*Str); ok {
			return s.text
		}
		return print(v)
	}
	return flowScreen{
		count:     intOf(xs[0]),
		index:     intOf(xs[1]),
		lens:      intOf(xs[2]),
		lensName:  strOf(xs[3]),
		locus:     strOf(xs[4]),
		text:      strOf(xs[5]),
		left:      strOf(xs[6]),
		right:     strOf(xs[7]),
		invariant: strOf(xs[8]),
	}
}

func (t *flowTerm) text() string {
	cols, height := screenSize()
	scr := t.screen(cols)
	t.index = scr.index
	t.lens = scr.lens
	leftLines := strings.Split(strings.TrimSuffix(scr.left, "\n"), "\n")
	rightLines := strings.Split(strings.TrimSuffix(scr.right, "\n"), "\n")
	bodyH := max(1, height-2)
	maxScroll := max(0, len(rightLines)-bodyH)
	if t.detailScroll > maxScroll {
		t.detailScroll = maxScroll
	}
	if t.detailScroll < 0 {
		t.detailScroll = 0
	}
	rs := t.detailScroll
	re := min(len(rightLines), rs+bodyH)
	visibleRight := rightLines[rs:re]

	var body []string
	if cols >= 72 {
		leftCols := max(22, cols*45/100)
		rightCols := cols - 1 - leftCols
		lw := paneLines(strings.Join(leftLines, "\n"), leftCols)
		rw := paneLines(strings.Join(visibleRight, "\n"), rightCols)
		sep := style(sDim, "│")
		for i := 0; i < bodyH; i++ {
			l, r := strings.Repeat(" ", leftCols), strings.Repeat(" ", rightCols)
			if i < len(lw) {
				l = t.styleLeft(lw[i], i)
			}
			if i < len(rw) {
				r = t.styleRight(rw[i], i)
			}
			body = append(body, l+sep+r)
		}
	} else {
		for i, line := range paneLines(strings.Join(leftLines, "\n"), cols) {
			body = append(body, t.styleLeft(line, i))
		}
		body = append(body, style(sDim, ruleText(cols)))
		for _, line := range paneLines(strings.Join(visibleRight, "\n"), cols) {
			body = append(body, t.styleRight(line, 0))
		}
		if len(body) > bodyH {
			body = body[:bodyH]
		}
		for len(body) < bodyH {
			body = append(body, strings.Repeat(" ", cols))
		}
	}

	inv := strings.SplitN(scr.invariant, "\n", 2)
	invLine := inv[0]
	reads := ""
	if len(inv) > 1 {
		reads = inv[1]
	}
	leftStatus := " NOR   " + invLine
	rightStatus := scr.lensName + "  pane " + fmt.Sprintf("%d/2", t.pane+1)
	pad := max(1, cols-utf8.RuneCountInString(leftStatus)-utf8.RuneCountInString(rightStatus))
	status := style(sStatus, fitText(leftStatus+strings.Repeat(" ", pad)+rightStatus, cols))
	hint := "j/k move  h/l lens  tab pane  g/G ends  ⏎ focus·copy  q quit   " + reads
	if t.message != "" {
		hint = t.message
	}
	body = append(body, status, style(sDim, fitText(" "+strings.TrimLeft(hint, " "), cols)))
	if len(body) > height {
		body = body[:height]
	}
	return strings.Join(body, "\n")
}

const (
	sBold   = "\x1b[1m"
	sDim    = "\x1b[2m"
	sCyan   = "\x1b[36m"
	sStatus = "\x1b[48;5;238m\x1b[38;5;252m"
	sSelect = "\x1b[48;5;24m\x1b[38;5;255m"
)

func style(code, s string) string {
	if os.Getenv("NO_COLOR") != "" || code == "" {
		return s
	}
	return code + s + "\x1b[0m"
}

func (t *flowTerm) styleLeft(line string, i int) string {
	if i == 0 {
		if t.pane == 0 {
			return style(sBold+sCyan, line)
		}
		return style(sDim, line)
	}
	if i == 1 {
		return style(sDim, line)
	}
	if strings.Contains(line, "▸") {
		if t.pane == 0 {
			return style(sSelect+sBold, line)
		}
		return style(sDim+sCyan, line)
	}
	return line
}

func (t *flowTerm) styleRight(line string, i int) string {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" {
		return line
	}
	if strings.HasPrefix(trimmed, "TRAIL · TIME") || strings.HasPrefix(trimmed, "READS") {
		return style(sBold+sCyan, line)
	}
	for _, lab := range []string{"task", "cwd", "status", "session", "locus", "act", "result", "at", "actor", "block"} {
		if trimmed == lab || strings.HasPrefix(trimmed, lab+" ") {
			idx := strings.Index(line, lab)
			return strings.Repeat(" ", idx) + style(sDim, lab) + line[idx+len(lab):]
		}
	}
	if i == 0 && t.pane == 1 {
		return style(sBold, line)
	}
	return line
}

func (t *flowTerm) move(delta int) {
	if t.pane == 0 {
		t.index += delta
		t.detailScroll = 0
		cols, _ := screenSize()
		scr := t.screen(cols)
		t.index = scr.index
		return
	}
	t.detailScroll += delta
	if t.detailScroll < 0 {
		t.detailScroll = 0
	}
}

func (t *flowTerm) setIndex(n int) {
	t.index = n
	t.detailScroll = 0
	cols, _ := screenSize()
	scr := t.screen(cols)
	t.index = scr.index
}

func (t *flowTerm) setLens(next int) {
	t.lens = ((next % 5) + 5) % 5
	t.index = 0
	t.detailScroll = 0
}

func (t *flowTerm) act() {
	cols, _ := screenSize()
	scr := t.screen(cols)
	if scr.lens < 2 || scr.lens == 4 {
		name := ""
		locus := scr.locus
		if strings.HasPrefix(locus, "(actor ") {
			rest := strings.TrimPrefix(locus, "(actor ")
			if i := strings.IndexAny(rest, "#)"); i >= 0 {
				rest = rest[:i]
			}
			name = rest
		}
		t.message = t.focus(name)
		return
	}
	t.message = t.copySelected(scr.locus, scr.text)
}

func (t *flowTerm) focus(name string) string {
	target := t.targets[name]
	if target == "" {
		return "no block for " + name
	}
	parts := strings.SplitN(target, "\t", 2)
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return "no block for " + name
	}
	payload, _ := json.Marshal(map[string]string{"session_id": parts[0], "block_id": parts[1]})
	out, err := exec.Command(rexCommand(), "api", "call", "session.focus_block", string(payload)).CombinedOutput()
	if err != nil {
		if s := strings.TrimSpace(string(out)); s != "" {
			return oneLine(s)
		}
		return oneLine(err.Error())
	}
	return "focused " + name
}

func (t *flowTerm) copySelected(locus, text string) string {
	switch {
	case strings.HasPrefix(locus, "(clip "):
		body, ok := t.payloads[text]
		if !ok {
			return "nothing to copy"
		}
		if err := copyText(body); err != nil {
			return oneLine(err.Error())
		}
		return "copied text"
	case strings.HasPrefix(locus, "(shot "), strings.HasPrefix(locus, "(image "):
		if err := copyImage(text); err != nil {
			return oneLine(err.Error())
		}
		return "copied image"
	}
	return "nothing to copy"
}
