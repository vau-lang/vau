package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"math/big"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"time"
)

// The flow store is append-only vau data under ~/.pi/flow/flow.vau.
// This file reads its actor and act rows and picks the actors to show.

// record is one line of the store: names in order, with their values.
type storeRecord struct {
	values map[string]Value
}

func (r storeRecord) text(name string) string {
	if s, ok := r.values[name].(*Str); ok {
		return s.text
	}
	return ""
}

// millis reads a time given as ISO text or as a number of milliseconds.
func (r storeRecord) millis(name string) int64 {
	switch v := r.values[name].(type) {
	case *Str:
		if t, err := time.Parse(time.RFC3339, v.text); err == nil {
			return t.UnixMilli()
		}
	case Int, Flo, *big.Int, *big.Rat:
		return int64(float(v))
	}
	return 0
}

// The store is JSON-like data in vau's syntax: strings, numbers, and the names
// true, false, and null.
func storeValue(v Value) Value {
	if s, ok := v.(*Sym); ok {
		switch s.name {
		case "null":
			return Nil
		case "true":
			return true
		case "false":
			return false
		}
		return constStr(s.name)
	}
	return v
}

type act struct {
	at         int64
	op, result string
}

type flowInfo map[string]string // an actor's latest text fields

type flowStore struct {
	order []string // actor ids as they first appear
	info  map[string]flowInfo
	acts  map[string][]act
}

var actorFields = []string{"id", "name", "kind", "locus", "session", "block", "window", "status", "phase", "phaseKind", "progress",
	"task", "model", "cwd", "started", "command", "pid", "app", "title", "msg", "phaseRecord", "ownerName", "ownerPid", "phaseAt"}

func readStore(path string) *flowStore {
	s := &flowStore{info: map[string]flowInfo{}, acts: map[string][]act{}}
	f, err := os.Open(path)
	if err != nil {
		return s
	}
	defer f.Close()
	kind := regexp.MustCompile(`"type"\s*\.\s*"(actor|act)"`)
	unescape := strings.NewReplacer(`\"`, `"`, `\n`, " ", `\t`, " ", `\\`, `\`)
	in := bufio.NewReaderSize(f, 1<<20)
	for {
		line, err := in.ReadString('\n')
		if kind.MatchString(line) {
			var data []Value
			attempt(func() { data = toSlice(readAll(line)[0]) }) // a damaged line is skipped
			_, values, ok := record(data)
			r := storeRecord{values}
			for n, v := range values {
				values[n] = storeValue(v)
			}
			switch {
			case !ok:
			case r.text("type") == "actor" && strings.TrimSpace(r.text("id")) != "" && strings.TrimSpace(r.text("name")) != "":
				s.addActor(r)
			case r.text("type") == "act" && r.text("actor") != "":
				id := r.text("actor")
				s.acts[id] = append(s.acts[id], act{r.millis("at"), r.text("op"), unescape.Replace(r.text("result"))})
			}
		}
		if err != nil {
			return s
		}
	}
}

func (s *flowStore) addActor(r storeRecord) {
	id := strings.TrimSpace(r.text("id"))
	if s.info[id] == nil {
		s.order = append(s.order, id)
		s.info[id] = flowInfo{}
	}
	for _, n := range actorFields {
		if t := r.text(n); strings.TrimSpace(t) != "" {
			s.info[id][n] = t
		}
	}
}

func rexCommand() string {
	if r := strings.TrimSpace(os.Getenv("REX_BIN")); r != "" {
		return r
	}
	return "rex"
}

// rexJSON runs rex and reads its answer into out.
func rexJSON(out any, args ...string) bool {
	b, err := exec.Command(rexCommand(), args...).Output()
	return err == nil && json.Unmarshal(b, out) == nil
}

type flowApp struct {
	store  *flowStore
	ids    []string
	target string
}

func (i flowInfo) started() int64 {
	t, err := time.Parse(time.RFC3339, i["started"])
	if err != nil {
		return 0
	}
	return t.UnixMilli()
}

func oneLine(s string) string {
	return clipText(strings.Join(strings.Fields(s), " "), 90)
}
func shortID(s string) string {
	for _, p := range []string{"session:", "block:", "window:"} {
		s = strings.TrimPrefix(s, p)
	}
	return s[max(0, len(s)-6):]
}
func shortAge(at int64) string {
	if at == 0 {
		return "-"
	}
	switch d := max(0, time.Since(time.UnixMilli(at))); {
	case d < time.Minute:
		return fmt.Sprintf("%ds", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh", int(d.Hours()))
	default:
		return fmt.Sprintf("%dd", int(d.Hours()/24))
	}
}

// choose picks the actors to show: those in the target rex session, or without
// a target the last eight that have a place.
func (a *flowApp) choose() {
	var view struct {
		Label   string `json:"label"`
		Session string `json:"session_id"`
		Windows []struct {
			Layers []struct {
				Blocks []struct {
					ID string `json:"block_id"`
				} `json:"blocks"`
			} `json:"layers"`
		} `json:"windows"`
	}
	keep := func(i flowInfo) bool { return i["block"] != "" || i["locus"] != "" || i["phase"] != "" }
	if a.target != "" {
		if rexJSON(&view, "api", "call", "-s", a.target, "session.view") {
			live := map[string]bool{}
			for _, w := range view.Windows {
				for _, l := range w.Layers {
					for _, b := range l.Blocks {
						live[b.ID] = true
					}
				}
			}
			keep = func(i flowInfo) bool { return live[i["block"]] }
		} else {
			session := a.target
			for _, i := range a.store.info {
				if i["block"] == a.target {
					session = first(i["session"], session)
				}
			}
			keep = func(i flowInfo) bool { return i["block"] == a.target || i["session"] == session }
		}
	}
	for _, id := range a.store.order {
		if keep(a.store.info[id]) {
			a.ids = append(a.ids, id)
		}
	}
	if a.target == "" {
		a.ids = a.ids[max(0, len(a.ids)-8):]
	}
	recent := func(id string) int64 {
		t := a.store.info[id].started()
		if acts := a.store.acts[id]; len(acts) > 0 {
			t = max(t, acts[len(acts)-1].at)
		}
		return t
	}
	slices.SortStableFunc(a.ids, func(x, y string) int { return cmpInt(recent(y), recent(x)) })
}
