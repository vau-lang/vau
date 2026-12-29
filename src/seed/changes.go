package main

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// The desk's rows for changes that wait for an answer (vau propose).  A change is
// a door, first in the list; behind it are accept, decline, why, and the lines.

// changeWord opens a change, when one is waiting.
const changeWord = "change"

type waitingChange struct {
	proposal
	file, name string // name is the file from the desk's folder
	stamp      string // tells this change from a later one to the same file
}

// waiting are the changes to files in the desk's folder that have no answer.
func (d *desk) waiting() (out []waitingChange) {
	home := d.dir
	if real, err := filepath.EvalSymlinks(home); err == nil {
		home = real
	}
	records, _ := filepath.Glob(filepath.Join(filepath.Dir(proposalPath("")), "*.vau"))
	for _, record := range records {
		b, err := os.ReadFile(record)
		if err != nil {
			continue
		}
		file := ""
		attempt(func() { file = str(toSlice(readAll(string(b))[0])[0]) })
		if file == "" || proposalPath(file) != record {
			continue
		}
		p, raw := readProposal(file)
		real := file
		if to, err := filepath.EvalSymlinks(file); err == nil {
			real = to
		}
		name, err := filepath.Rel(home, real)
		if p.state != "waiting" || err != nil || name == ".." || strings.HasPrefix(name, "../") {
			continue
		}
		out = append(out, waitingChange{p, file, name, fmt.Sprintf("%x", sha256.Sum256([]byte(raw)))[:16]})
	}
	return
}

func stamps(changes []waitingChange) (out string) {
	for _, c := range changes {
		out += c.stamp + " "
	}
	return
}

func (c waitingChange) door() deskRow {
	return deskRow{kind: "door", id: changeWord + " " + c.name + " ", title: first(oneLine(c.why), "a change to "+c.name), mark: "?", detail: strings.TrimSpace(c.who + "  " + c.name)}
}

// opened are the rows of the change to the file named, if the words ask for one.
func (d *desk) opened(words string) (rows []deskRow) {
	name, asked := strings.CutPrefix(strings.TrimSpace(words), changeWord+" ")
	if !asked {
		return nil
	}
	for _, c := range d.changes {
		if c.name != strings.TrimSpace(name) {
			continue
		}
		rows = append(rows,
			deskRow{kind: "answer", id: "accepted " + c.stamp, title: "accept", detail: c.name},
			deskRow{kind: "answer", id: "declined " + c.stamp, title: "decline"})
		if why := oneLine(c.why); why != "" {
			rows = append(rows, deskRow{kind: "why", id: why, title: why})
		}
		rows = append(rows, changedLines(strings.Split(c.old, "\n"), strings.Split(c.new, "\n"))...)
	}
	return
}

func wrapWords(text string, wide int) (out []string) {
	line := ""
	for _, w := range strings.Fields(text) {
		if line != "" && len([]rune(line+" "+w)) > wide {
			out, line = append(out, line), ""
		}
		line = strings.TrimSpace(line + " " + w)
	}
	if line != "" {
		out = append(out, line)
	}
	return
}

// changedLines are the text as it would be, with + on a line that comes, and then the
// lines that go, with -.  What is new is what there is to read, so it is first.
func changedLines(a, b []string) (rows []deskRow) {
	same := make([][]int, len(a)+1) // the most lines that a[i:] and b[j:] share
	for i := range same {
		same[i] = make([]int, len(b)+1)
	}
	for i := len(a) - 1; i >= 0; i-- {
		for j := len(b) - 1; j >= 0; j-- {
			if same[i][j] = max(same[i+1][j], same[i][j+1]); a[i] == b[j] {
				same[i][j] = same[i+1][j+1] + 1
			}
		}
	}
	row := func(mark, line string) deskRow {
		return deskRow{kind: "line", id: line, title: line, mark: mark}
	}
	var gone []deskRow
	i, j := 0, 0
	for i < len(a) || j < len(b) {
		switch {
		case i < len(a) && j < len(b) && a[i] == b[j]:
			rows = append(rows, row("", a[i]))
			i, j = i+1, j+1
		case j == len(b) || i < len(a) && same[i+1][j] >= same[i][j+1]:
			gone = append(gone, row("-", a[i]))
			i++
		default:
			rows = append(rows, row("+", b[j]))
			j++
		}
	}
	return append(rows, gone...)
}

// wholeRows gives a change's reason and lines as many rows as they need, so that
// nothing to be answered is cut off, and tells where the picked row went.
func wholeRows(items []Value, index, wide int) (out []Value, at int) {
	for i, item := range items {
		if i == index {
			at = len(out)
		}
		f := toSlice(item)
		parts := []string{str(f[2])}
		switch str(f[0]) {
		case "why":
			parts = wrapWords(parts[0], wide)
		case "line":
			for text := []rune(parts[0]); len(text) > wide; text = []rune(parts[len(parts)-1]) {
				parts = append(parts[:len(parts)-1], string(text[:wide]), string(text[wide:]))
			}
		default:
			out = append(out, item)
			continue
		}
		for _, part := range parts {
			out = append(out, list(f[0], f[1], constStr(part), f[3], f[4], f[5]))
		}
	}
	return
}

// answer writes the file if the change was accepted, and then the answer.  It
// answers only the change that was shown.
func (d *desk) answer(r deskRow) string {
	state, stamp, _ := strings.Cut(r.id, " ")
	for _, c := range d.waiting() {
		if c.stamp != stamp {
			continue
		}
		before := ""
		if state == "accepted" {
			b, err := os.ReadFile(c.file)
			text := string(b)
			before = text
			if err != nil {
				return fileError(err, c.file)
			}
			if c.old == "" || strings.Count(text, c.old) != 1 {
				return "nothing written: " + c.name + " has changed since, and this no longer fits"
			}
			text = strings.Replace(text, c.old, c.new, 1)
			if isProgram(c.file) && attempt(func() { readAll(text) }) != nil {
				return "nothing written: " + c.name + " would not read"
			}
			if err := os.WriteFile(c.file, []byte(text), 0o666); err != nil {
				return "not written: " + fileError(err, c.file)
			}
		}
		c.state = state
		if err := c.write(c.file); err != nil {
			return state + ", but the answer was not kept: " + err.Error()
		}
		if state == "accepted" {
			after := strings.Replace(before, c.old, c.new, 1)
			k := toKeep{c.file, before, after, first(c.who, "someone"), c.why, time.Now().Unix()}
			if err := k.leave(); err != nil {
				return "accepted; " + c.name + " is changed, but the change is not kept: " + err.Error()
			}
			return "accepted; " + c.name + " is changed"
		}
		return "declined; nothing is changed"
	}
	return "nothing written: that change was taken back or replaced"
}

// news shows changes that came or went since the last look.  One that is open
// closes, so that enter never answers a change that was not read.
func (d *deskSeat) news() bool {
	now := d.waiting()
	if stamps(now) == stamps(d.changes) {
		return false
	}
	v, _ := d.h.eval("(desk-ref " + d.get + " ($quote words))")
	if len(d.opened(str(v))) > 0 {
		d.tell("desk-look " + print(constStr("")))
	}
	d.changes = now
	d.show()
	d.h.step("")
	return true
}
