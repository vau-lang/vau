package main

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
)

// The desk's rows, from Rex, mise, and atuin, and what is done with one.  What
// is picked is in src/ext/desk.vau.  History can hold secrets, so its rows stay
// on this screen: nothing here logs them or gives them to an agent.

// A row is a pane, a command that could run or did, an agent whose pane is gone,
// something copied, or a door to the rows of one kind.
type deskRow struct {
	kind, id, title, mark, detail, where string
	open                                 bool   // atuin did not see it end
	program                              string // what runs in a pane
}

func (r deskRow) value() Value {
	return list(constStr(r.kind), constStr(r.id), constStr(r.title), constStr(r.mark), constStr(r.detail), constStr(r.where))
}

type desk struct {
	dir        string // where commands ran, and run
	block      string // the pane this is in, or "" outside Rex
	session    string
	all        []deskRow
	store      *flowStore
	copied     map[string]string // the text of each clip by its id
	changes    []waitingChange
	talk       []deskRow     // what vau and its actor answered, newest first
	g          *gardenClient // the Garden loopback, when a profile is present
	place      string        // opened Garden document: "graphId/documentId"
	placeTitle string        // its title, for block rows
	at         string        // current Garden place, "graphId/documentId[#blockId]"

	actorWaiting bool   // a question is waiting for the actor
	actorTask    string // the last question, for the actor row

	// The screen does not wait for Garden: it searches when typing pauses.
	searches chan placesFound // nil where the search is waited for
	seeking  bool
	wanted   string // the words last asked for
	found    placesFound
}

func newDesk() *desk {
	d := &desk{block: strings.TrimSpace(os.Getenv("REX_BLOCK"))}
	d.dir, _ = os.Getwd()
	return d
}

func (d *desk) name() string {
	home, _ := os.UserHomeDir()
	if rest, ok := strings.CutPrefix(d.dir, home); ok {
		return "~" + rest
	}
	return d.dir
}

func (d *desk) read() {
	var panes, tasks, ran, clips []deskRow
	var places []deskRow
	var garden *gardenClient
	var gardenErr string
	var wait sync.WaitGroup
	wait.Add(6)
	go func() { defer wait.Done(); panes = d.panes() }()
	go func() { defer wait.Done(); tasks = d.tasks() }()
	go func() { defer wait.Done(); ran = d.ran() }()
	go func() { defer wait.Done(); clips = d.clips() }()
	go func() { defer wait.Done(); d.store = readStore(flowPath()) }()
	go func() { defer wait.Done(); garden, places, gardenErr = d.gardenRows(d.place, d.placeTitle) }()
	wait.Wait()
	if garden != nil {
		d.g = garden
	}
	if gardenErr != "" && len(places) == 0 {
		places = []deskRow{{kind: "why", id: "garden", title: "garden unavailable", detail: gardenErr}}
	}
	d.changes = d.waiting()
	past := withActors(panes, d.store)
	// In Garden mode the places lead the desk; the panes stay beside them.
	if len(places) > 0 {
		d.all = append(places, oneEach(d.session, panes, tasks, ran)...)
	} else {
		d.all = oneEach(d.session, panes, tasks, ran)
	}
	d.all = append(append(d.all, past...), clips...)
}

// oneEach gives each thing one row.  A task takes in the last time it ran, by
// either of its commands, and a pane takes in the command that is open in it.
func oneEach(session string, panes, tasks, ran []deskRow) []deskRow {
	taken := map[string]bool{}
	for i, t := range tasks {
		found := false
		for _, r := range ran {
			if r.id != t.id && r.id != t.detail {
				continue
			}
			if taken[r.id] = true; !found { // ran is newest first
				found = true
				tasks[i].mark, tasks[i].detail = r.mark, strings.TrimSpace(t.detail+"  "+r.detail)
			}
		}
	}
	live := map[string]bool{}
	for _, p := range panes {
		if p.where == session {
			live[p.program] = true
		}
	}
	out := append(append([]deskRow{}, panes...), tasks...)
	for _, r := range ran {
		if !taken[r.id] && !(r.open && live[program(r.id)]) {
			out = append(out, r)
		}
	}
	return out
}

// These words open doors.  Without clipWord, no search shows a clip, since one can
// be private; without agentWord, none shows a past agent, since there are many and
// they would bury what can still be gone to.
const clipWord, agentWord = "clip", "agent"

func (d *desk) clips() (rows []deskRow) {
	shots, clips, texts := readRecent(80)
	d.copied = texts
	for _, c := range slices.Concat(clips, shots) {
		kind := map[bool]string{true: "text", false: "image"}[c.kind == "text"]
		rows = append(rows, deskRow{kind: "clip", id: c.id, title: c.preview, detail: kind + "  " + shortAge(c.at)})
	}
	return
}

// withActors tells each pane what its agent is doing, and answers the agents
// that have no pane now, newest first.
func withActors(panes []deskRow, store *flowStore) (past []deskRow) {
	at := map[string]int{}
	for i, p := range panes {
		at[p.id] = i
	}
	told := map[string]bool{}
	for i := len(store.order) - 1; i >= 0; i-- {
		id := store.order[i]
		a := store.info[id]
		block := a["block"]
		if n, open := at[block]; open {
			// Only the latest agent of a pane is the one in it.
			if task := oneLine(a["task"]); task != "" && !told[block] {
				panes[n].detail = strings.TrimSpace(task + "  " + strings.TrimSpace(panes[n].detail))
			}
			told[block] = true
			continue
		}
		mark := ""
		if a["status"] == "failed" {
			mark = "✗"
		}
		past = append(past, deskRow{kind: "actor", id: id, title: first(oneLine(a["task"]), a["name"]), mark: mark, detail: a["name"] + "  " + shortAge(a.started())})
	}
	return
}

// program is the name a command starts with.
func program(command string) string {
	if f := strings.Fields(command); len(f) > 0 {
		return filepath.Base(strings.TrimPrefix(f[0], "^"))
	}
	return ""
}

// tellApart keeps the detail only of panes whose titles are the same.
func tellApart(rows []deskRow) {
	count := map[string]int{}
	for _, r := range rows {
		count[r.title]++
	}
	for i, r := range rows {
		if count[r.title] < 2 {
			rows[i].detail = ""
		}
	}
}

type rexBlock struct {
	ID     string `json:"block_id"`
	Label  string `json:"label"`
	Window string `json:"window_id"`
}

func blocksOf(session string) []rexBlock {
	var reply struct{ Blocks []rexBlock }
	rexJSON(&reply, "block", "ls", "-s", session, "--json")
	return reply.Blocks
}

// running names the program in a pane, and its folder unless that is the desk's.
func (d *desk) running(session, block string) string {
	var reply struct {
		Foreground struct{ Argv0, Name, Cwd string }
	}
	if !rexJSON(&reply, "block", "call", "-s", session, "-b", block, "process") {
		return "shell"
	}
	f := reply.Foreground
	name := strings.TrimPrefix(filepath.Base(first(f.Argv0, first(f.Name, "shell"))), "-")
	if home, _ := os.UserHomeDir(); f.Cwd == home {
		return name + " ~"
	} else if f.Cwd == "" || f.Cwd == d.dir {
		return name
	}
	return name + " " + filepath.Base(f.Cwd)
}

// A label made by a program, such as pi-1b6e1179, tells a person nothing.
var madeUp = regexp.MustCompile(`^(shell|Window .*|.*-[0-9a-f]{8})?$`)

// panes are those of this session first, then of the others.
func (d *desk) panes() []deskRow {
	if d.block == "" {
		return nil
	}
	var reply struct {
		Sessions []struct {
			ID    string `json:"session_id"`
			Label string `json:"label"`
		}
	}
	rexJSON(&reply, "session", "ls", "--json")
	rows := make([][]deskRow, len(reply.Sessions))
	home := make([]bool, len(reply.Sessions))
	var wait sync.WaitGroup
	for i, s := range reply.Sessions {
		wait.Add(1)
		go func() {
			defer wait.Done()
			var tabs struct {
				Windows []struct {
					ID    string `json:"window_id"`
					Label string `json:"label"`
				}
			}
			rexJSON(&tabs, "window", "ls", "-s", s.ID, "--json")
			tab := map[string]string{}
			for _, w := range tabs.Windows {
				tab[w.ID] = w.Label
			}
			for _, b := range blocksOf(s.ID) {
				if b.ID == d.block {
					home[i] = true
					continue
				}
				title, front := b.Label, d.running(s.ID, b.ID)
				name := program(front)
				if madeUp.MatchString(title) {
					title = tab[b.Window]
				}
				if madeUp.MatchString(title) {
					title, front = front, shortID(b.ID)
				}
				rows[i] = append(rows[i], deskRow{kind: "pane", id: b.ID, title: title, mark: "●", detail: front, where: s.ID, program: name})
			}
		}()
	}
	wait.Wait()
	var here, there []deskRow
	for i := range rows {
		if home[i] {
			d.session, here = reply.Sessions[i].ID, rows[i]
			tellApart(here)
		} else {
			for j := range rows[i] {
				rows[i][j].detail += "  " + reply.Sessions[i].Label
			}
			there = append(there, rows[i]...)
		}
	}
	return append(here, there...)
}

// tool runs a program in the desk's folder, and answers nothing if it fails or
// is not there.
func (d *desk) tool(name string, args ...string) string {
	c := exec.Command(name, args...)
	c.Dir = d.dir
	out, _ := c.Output()
	return string(out)
}

func (d *desk) tasks() (rows []deskRow) {
	var tasks []struct {
		Name string
		Run  []any
	}
	json.Unmarshal([]byte(d.tool("mise", "tasks", "ls", "--json")), &tasks)
	for _, t := range tasks {
		does := ""
		if len(t.Run) == 1 {
			does, _ = t.Run[0].(string)
		}
		rows = append(rows, deskRow{kind: "command", id: "mise run " + shellWord(t.Name), title: t.Name, detail: does, where: d.dir})
	}
	return
}

func (d *desk) ran() []deskRow {
	return historyRows(d.tool("atuin", "history", "list", "--print0", "--format",
		"{time}\t{exit}\t{directory}\t{command}"), d.dir)
}

// historyRows are the commands that ran in dir, newest first, each once.  A folder
// may be known by the name of a link to it.
func historyRows(text, dir string) (rows []deskRow) {
	same := map[string]bool{dir: true}
	real := func(path string) string {
		if to, err := filepath.EvalSymlinks(path); err == nil {
			return to
		}
		return path
	}
	home := real(dir)
	seen := map[string]bool{}
	entries := strings.Split(text, "\x00")
	for i := len(entries) - 1; i >= 0; i-- {
		f := strings.SplitN(strings.TrimPrefix(entries[i], "\n"), "\t", 4)
		if len(f) < 4 || strings.TrimSpace(f[3]) == "" || seen[f[3]] {
			continue
		}
		if _, known := same[f[2]]; !known {
			same[f[2]] = real(f[2]) == home
		}
		if !same[f[2]] {
			continue
		}
		seen[f[3]] = true
		mark := "" // only a failure is worth a mark
		if f[1] != "0" && f[1] != "-1" {
			mark = "✗"
		}
		at, _ := time.ParseInLocation(time.DateTime, f[0], time.Local)
		rows = append(rows, deskRow{kind: "command", id: f[3], title: f[3], mark: mark, detail: shortAge(at.UnixMilli()), where: f[2], open: f[1] == "-1"})
	}
	return
}

// fits are the rows that hold every word.  Without words, they are what is here:
// changes to answer, this session's panes, the tasks, the last few commands, and the
// doors.  Words are the last row themselves, as a command to type, so there is always
// a row.
func (d *desk) fits(words string) Value { return d.fitsLens(words, "") }

// rowInLens says whether a row belongs in lens.  An empty lens is everything.
func rowInLens(r deskRow, lens string) bool {
	switch lens {
	case "garden":
		return r.kind == "place" || r.kind == "why" && r.id == "garden" ||
			r.kind == "door" && strings.HasPrefix(r.id, changeWord+" ")
	case "outline":
		return r.kind == "pane" || r.kind == "command" || r.kind == "door" ||
			r.kind == "answer" || r.kind == "why" || r.kind == "line" || r.kind == "form"
	case "actors":
		return r.kind == "actor" || r.kind == "line"
	case "flow":
		return r.kind == "clip"
	}
	return true
}

// placesFound are the Garden rows that have the words.
type placesFound struct {
	words string
	rows  []deskRow
}

// searched are the Garden rows for the words.  The screen gets those that seek has
// found, which may be none yet.
func (d *desk) searched(words string) []deskRow {
	if d.searches == nil {
		rows, _ := d.g.searchPlaceRows(words, 8)
		return rows
	}
	if d.wanted = words; d.found.words != words {
		return nil
	}
	return d.found.rows
}

// seek runs at each tick, and says whether there is something new to show.  It takes
// what a search found, and starts one if other words are wanted by now.
func (d *desk) seek() (news bool) {
	select {
	case d.found = <-d.searches:
		d.seeking = false
		news = d.found.words == d.wanted && len(d.found.rows) > 0
	default:
	}
	if d.g == nil || d.seeking || d.wanted == d.found.words {
		return
	}
	d.seeking = true
	g, words := *d.g, d.wanted // its own copy, since the screen uses the other meanwhile
	go func() {
		rows, _ := g.searchPlaceRows(words, 8)
		d.searches <- placesFound{words, rows}
	}()
	return
}

// fitsLens are the rows that fit the words in one lens: garden places, the
// outline of what is here, actors, or the flow trail.
func (d *desk) fitsLens(words, lens string) Value {
	var out []Value
	rows := d.opened(words)
	if isForm(words) {
		rows = d.forms(words)
	} else if strings.TrimSpace(words) == changeWord { // the word that opens one lists them
		for _, c := range d.changes {
			rows = append(rows, c.door())
		}
	}
	if len(rows) > 0 {
		for _, r := range rows {
			out = append(out, r.value())
		}
		return list(out...)
	}
	look, past := strings.Fields(strings.ToLower(words)), 0
	behind := "" // the kind behind the door that is open
	if len(look) > 0 {
		for word, kind := range map[string]string{clipWord: "clip", agentWord: "actor"} {
			if strings.HasPrefix(look[0], word) {
				behind = kind
			}
		}
	}
	if behind != "" {
		look = look[1:]
	}
	typed, known := strings.TrimSpace(words), false
	all := append(append([]deskRow{}, d.talk...), d.all...)
	if d.actorWaiting || len(d.talk) > 0 {
		mark, detail := "●", "chat in inspect; ⌘⏎ asks"
		if d.actorWaiting {
			mark, detail = "…", "thinking…"
		} else if d.actorTask != "" {
			detail = "last: " + previewText(d.actorTask, 36)
		}
		all = append([]deskRow{{kind: "actor", id: "vau-actor", title: "vau actor", mark: mark, detail: detail, where: "vau"}}, all...)
	}
	for i := len(d.changes) - 1; i >= 0; i-- {
		all = append([]deskRow{d.changes[i].door()}, all...)
	}
	for _, r := range all {
		if lens != "" && !rowInLens(r, lens) {
			continue
		}
		ok := r.kind == behind || behind == "" && r.kind != "clip" && (r.kind != "actor" || r.id == "vau-actor")
		if len(look) == 0 && behind == "" {
			if r.kind == "command" && r.id == r.title {
				past++
			}
			ok = ok && (r.kind != "command" || past <= 6) && (r.kind != "pane" || r.where == d.session)
		}
		text := strings.ToLower(r.title + " " + r.detail)
		for _, w := range look {
			ok = ok && strings.Contains(text, w)
		}
		if ok {
			out = append(out, r.value())
			known = known || r.kind == "command" && r.id == typed
		}
	}
	// Garden search reaches the whole graph, not only the loaded page of places.
	if d.g != nil && typed != "" && behind == "" && !isForm(words) {
		if extra := d.searched(typed); len(extra) > 0 {
			seen := map[string]bool{}
			for _, v := range out {
				r := rowOf(v)
				seen[r.kind+"|"+r.id+"|"+r.where] = true
			}
			for _, r := range extra {
				k := r.kind + "|" + r.id + "|" + r.where
				if !seen[k] {
					seen[k] = true
					out = append(out, r.value())
				}
			}
		}
	}
	if typed != "" && !known && (behind == "" || len(out) == 0) {
		out = append(out, deskRow{kind: "command", id: typed, title: typed, detail: "as typed", where: d.dir}.value())
	}
	return list(out...)
}

func rexSay(args ...string) string {
	out, err := exec.Command(rexCommand(), args...).CombinedOutput()
	if err == nil {
		return ""
	}
	return oneLine(first(strings.TrimSpace(string(out)), err.Error()))
}

func problemOf(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

// typable says whether text can be typed at a prompt and do nothing until the
// person presses enter.  A new line would run it, and a tab may complete it.
func typable(text string) bool {
	return !strings.ContainsFunc(text, unicode.IsControl)
}

// goTo shows a pane, or types a command in a new one.  The person presses enter.
func (d *desk) goTo(r deskRow) string {
	switch text, isText := d.copied[r.id]; {
	case r.kind == "line" || r.kind == "why":
		return ""
	case r.kind == "place":
		note, _ := d.openPlace(r)
		return note
	case r.kind == "clip" && isText:
		return first(problemOf(copyText(text)), "copied again")
	case r.kind == "clip":
		return first(problemOf(copyImage(r.id)), "copied again")
	case r.kind == "actor":
		return first(problemOf(copyText(d.text(r))), "its pane is gone, so its task and last acts are copied")
	}
	if d.block == "" {
		return "this is not in Rex, so there is no pane to go to"
	}
	if r.kind == "pane" {
		problem := rexSay("focus", "-s", r.where, r.id)
		if problem == "" && r.where != d.session {
			problem = rexSay("do", "session.select", "session_id="+r.where)
		}
		return first(problem, "went to "+r.title)
	}
	if !typable(r.id) {
		return "this command has more than one line, so typing it would run it; tab takes its text"
	}
	out, err := exec.Command(rexCommand(), "split", "-b", d.block, "-c", first(r.where, d.dir), "--json").Output()
	var made struct {
		IDs []string `json:"block_ids"`
	}
	if err != nil || json.Unmarshal(out, &made) != nil || len(made.IDs) == 0 {
		return "Rex did not open a pane"
	}
	waitForPrompt(made.IDs[0])
	return first(rexSay("send", "-b", made.IDs[0], r.id), "typed in a new pane; enter runs it")
}

// waitForPrompt waits until a new shell has drawn something and stopped, so that
// it does not lose what is typed.
func waitForPrompt(block string) {
	last := ""
	for range 40 {
		time.Sleep(150 * time.Millisecond)
		out, _ := exec.Command(rexCommand(), "capture", "-b", block, "--trim").Output()
		now := strings.TrimSpace(string(out))
		if now != "" && now == last {
			return
		}
		last = now
	}
}

func (d *desk) swap(r deskRow) string {
	switch {
	case r.kind != "pane":
		return "only a pane can be swapped"
	case d.block == "" || r.where != d.session:
		return "that pane is in another session"
	}
	return first(rexSay("swap", "-s", d.session, d.block, r.id), "swapped with "+r.title)
}

// text is what a row stands for: its command, or the end of what a pane shows.
func (d *desk) text(r deskRow) string {
	if text, ok := d.copied[r.id]; ok && r.kind == "clip" {
		return text
	}
	if r.kind == "actor" && r.id == "vau-actor" {
		var lines []string
		for _, row := range d.talk {
			lines = append(lines, row.mark+" "+row.title)
		}
		for _, c := range recentCrossings(8) {
			digest := c.ArgsDigest
			if len(digest) > 8 {
				digest = digest[:8]
			}
			lines = append(lines, fmt.Sprintf("%s %s %s %s", c.Kind, c.Target, c.Outcome, digest))
		}
		return strings.Join(lines, "\n")
	}
	if r.kind == "actor" && d.store != nil {
		acts := d.store.acts[r.id]
		lines := []string{d.store.info[r.id]["task"]}
		for _, a := range acts[max(0, len(acts)-6):] {
			lines = append(lines, a.op+"  "+oneLine(a.result))
		}
		return strings.Join(lines, "\n")
	}
	if r.kind == "answer" {
		return r.title
	}
	if r.kind == "place" {
		if g, err := d.ensureGarden(); err == nil {
			if graphID, docID, ok := splitPlace(r.where); ok {
				if _, blockID, isBlock := splitBlock(r.id); isBlock {
					if blocks, err := g.readBlocks(graphID, docID, blockID); err == nil {
						for _, b := range blocks {
							if b.BlockID == blockID && b.Content != "" {
								return b.Content
							}
						}
						if len(blocks) > 0 {
							return blocks[0].Content
						}
					}
				} else if raw, err := g.readDocument(docID, "markdown"); err == nil {
					var doc struct {
						Content string `json:"content"`
					}
					if json.Unmarshal(raw, &doc) == nil && strings.TrimSpace(doc.Content) != "" {
						return doc.Content
					}
				}
			}
		}
		return first(r.title, r.id)
	}
	if r.kind != "pane" {
		return r.id
	}
	out, _ := exec.Command(rexCommand(), "capture", "-s", r.where, "-b", r.id, "--trim", "--unwrap").Output()
	lines := strings.Split(strings.TrimRight(string(out), "\n "), "\n")
	for i := range lines {
		lines[i] = strings.TrimRight(lines[i], " ")
	}
	return strings.Join(lines[max(0, len(lines)-40):], "\n")
}

// deskSeat is where a desk stands in a host's view: get is the source of its
// state, and set makes the source that changes it by a combiner.
type deskSeat struct {
	*desk
	h     *treesHost
	get   string
	set   func(change string) string
	actor *deskActor

	running      bool // a form is
	answers      chan formAnswer
	inspectCache map[string][]deskRow
	models       []modelRow
	modelsCome   chan []modelRow
}

func (d *deskSeat) tell(change string) {
	d.h.eval("($define! view " + d.set(change) + ")")
}

func (d *deskSeat) lens() string {
	if d.h == nil {
		return ""
	}
	lens, _ := d.h.eval("(desk-ref " + d.get + " ($quote lens))")
	return str(lens)
}

func (d *deskSeat) show() {
	words, _ := d.h.eval("(desk-ref " + d.get + " ($quote words))")
	rows := toSlice(d.fitsLens(str(words), d.lens()))
	if held := d.heldRows(str(words)); len(held) > 0 {
		var all []Value
		for _, r := range held {
			all = append(all, r.value())
		}
		if words := str(words); words == "" {
			all = append(all, rows...)
		}
		rows = all
	}
	if models := d.modelRows(str(words)); len(models) > 0 {
		var all []Value
		for _, r := range models {
			all = append(all, r.value())
		}
		if strings.TrimSpace(str(words)) == modelWord { // which may be a word to look for
			all = append(all, rows...)
		}
		rows = all
	}
	d.tell("desk-load ($quote " + print(list(rows...)) + ")")
	d.showInspect(str(words))
}

func (d *deskSeat) picked() (r deskRow) {
	v, _ := d.h.eval("(desk-picked " + d.get + ")")
	return rowOf(v)
}

func rowOf(v Value) (r deskRow) {
	if f := toSlice(v); len(f) == 6 {
		r = deskRow{kind: str(f[0]), id: str(f[1]), title: str(f[2]), mark: str(f[3]), detail: str(f[4]), where: str(f[5])}
	}
	return
}

// after carries out what the desk asks for, but not put, which differs.
func (d *deskSeat) showInspect(words string) {
	r := d.picked()
	rows := d.inspectRows(r, words)
	d.tell("desk-inspect ($quote " + print(rowsValue(rows)) + ")")
}

func rowsValue(rows []deskRow) Value {
	vals := make([]Value, len(rows))
	for i, r := range rows {
		vals[i] = r.value()
	}
	return list(vals...)
}

func (d *deskSeat) after() {
	note := ""
	switch {
	case d.h.has("read"):
		d.read()
		d.show()
	case d.h.has("look"):
		d.show()
	case d.h.has("leave"):
		d.closePlace()
		d.read()
		d.tell(`desk-place ""`)
		d.tell(`desk-look ""`)
		d.show()
	case d.h.has("go"):
		r := d.picked()
		if r.kind == "place" {
			n, reload := d.openPlace(r)
			note = n
			if reload {
				d.read()
				d.tell("desk-place " + print(constStr(d.placeTitle)))
			}
			d.tell(`desk-look ""`)
			d.show()
			break
		}
		if r.kind == "door" {
			d.tell("desk-look " + print(constStr(r.id)))
			d.show()
			break
		}
		if r.kind == "answer" && strings.HasPrefix(r.id, "held ") {
			note = d.answerHeld(r.id == "held yes")
			d.tell(`desk-look ""`)
			d.show()
			break
		}
		if name, ok := strings.CutPrefix(r.id, modelWord+" "); ok && r.kind == "answer" {
			if err := chooseModel(name); err != nil {
				note = err.Error()
			} else if note = "asks " + name + " from now on; " + r.detail; modelNow() != name {
				note = "kept, but $VAU_MODEL or $VAU_LLM_URL says " + modelNow() + " here"
			}
			d.modelsCome = nil // the next look asks again
			d.tell(`desk-look ""`)
			d.show()
			break
		}
		if r.kind == "answer" {
			if note = d.answer(r); strings.HasPrefix(note, "accepted") {
				startRecord()
			}
			d.changes = d.waiting()
			d.tell("desk-look " + print(constStr("")))
			d.show()
			break
		}
		if r.kind == "form" {
			d.tell(`desk-lens "outline"`)
			note = d.run(r.id)
			break
		}
		note = d.goTo(r)
	case d.h.has("ask"):
		words, _ := d.h.eval("(desk-ref " + d.get + " ($quote words))")
		if note = d.ask(str(words)); note != "" { // the words stay, to be asked later
			break
		}
		d.tell(`desk-lens "actors"`)
		d.tell(`desk-look ""`)
		d.show()
	case d.h.has("swap"):
		note = d.swap(d.picked())
	default:
		d.showInspect("")
		d.h.step("")
		return
	}
	if note != "" {
		d.tell("desk-note " + print(constStr(oneLine(note))))
	}
	d.h.step("")
}

func deskMain(args []string) {
	if len(args) > 0 {
		exit(2, "usage: vau desk")
	}
	if !isTerminal(os.Stdout) || !isTerminal(os.Stdin) {
		exit(1, "vau: this app needs a terminal")
	}
	h := &treesHost{}
	if e := attempt(func() { h.w = loadAll(findRoot()); h.env = h.w.child(h.w.ground) }); e != nil {
		exit(1, "vau:", e.msg, e.detail())
	}
	d := &deskSeat{desk: newDesk(), h: h, get: "(surface-state view)"}
	d.set = func(change string) string {
		name, rest, _ := strings.Cut(change, " ")
		return fmt.Sprintf("(desk-surface (%s (surface-state view) %s))", name, rest)
	}
	d.searches = make(chan placesFound, 1)
	d.read()
	lens := "outline"
	if d.g != nil {
		lens = "garden"
	}
	h.eval("($define! view (desk-surface (make-desk " + print(constStr(filepath.ToSlash(d.name()))) + ` "copy"` +
		" " + print(constStr(lens)) + ")))")
	d.goOn()
	d.show()
	h.loop(func(key string) {
		if key == "" {
			d.hear()
			d.heed()
			if d.news() {
				return
			}
			if d.modelsNews() {
				d.show()
				h.step("")
				return
			}
			if d.seek() {
				// Words that had only themselves now have something to open.
				if index, _ := h.eval("(desk-ref " + d.get + " ($quote index))"); d.picked().detail == "as typed" && intOf(index) == 0 {
					d.tell("desk-look " + print(constStr(d.wanted)))
				}
				d.show()
				h.step("")
				return
			}
		}
		if h.has("put") {
			note := "copied"
			if err := copyText(d.text(d.picked())); err != nil {
				note = err.Error()
			}
			d.tell("desk-note " + print(constStr(oneLine(note))))
			h.step("")
			return
		}
		d.after()
	})
}
