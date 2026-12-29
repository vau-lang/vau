package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDeskChanges(t *testing.T) {
	t.Setenv("VAU_PROPOSALS", t.TempDir())
	dir := t.TempDir()
	file := filepath.Join(dir, "a.vau")
	reset := func(text string) {
		if err := os.WriteFile(file, []byte(text), 0o666); err != nil {
			t.Fatal(err)
		}
	}
	reset("(f\n  1)\n(g)\n")
	propose := func(file, old, new string) {
		if err := (proposal{"waiting", old, new, "f takes 2", "ada"}).write(file); err != nil {
			t.Fatal(err)
		}
	}
	propose(file, "(f\n  1)", "(f\n  2)")
	propose(filepath.Join(t.TempDir(), "far.vau"), "1", "2") // not in this folder
	d := &desk{dir: dir, all: []deskRow{{kind: "command", id: "ls", title: "ls"}}}
	d.changes = d.waiting()
	if len(d.changes) != 1 || d.changes[0].name != "a.vau" {
		t.Fatalf("%v", d.changes)
	}
	// The change is first, and what opens it shows the answers and then the lines.
	row := toSlice(toSlice(d.fits(""))[0])
	if str(row[0]) != "door" || str(row[2]) != "f takes 2" {
		t.Errorf("%v", print(d.fits("")))
	}
	got := ""
	for _, r := range d.opened(str(row[1])) {
		got += r.mark + r.title + "|"
	}
	if got != "accept|decline|f takes 2|(f|+  2)|-  1)|" {
		t.Errorf("%q", got)
	}
	// Nothing is cut off, and the pick stays on its row.
	long := list(deskRow{kind: "why", title: "one two three"}.value(), deskRow{kind: "line", title: "abcdefghij", mark: "+"}.value(), deskRow{kind: "answer", title: "accept"}.value())
	whole, at := wholeRows(toSlice(long), 2, 8)
	got = ""
	for _, r := range whole {
		got += str(toSlice(r)[2]) + "|"
	}
	if got != "one two|three|abcdefgh|ij|accept|" || at != 4 {
		t.Errorf("%q %d", got, at)
	}
	if n := len(toSlice(d.fits("change log"))); n != 1 { // only the words, as a command
		t.Error(n)
	}
	read := func() string { b, _ := os.ReadFile(file); return string(b) }
	accept := d.opened("change a.vau")[0]
	// A change that came after the one shown is not the one answered.
	propose(file, "(g)", "(h)")
	if d.answer(accept); read() != "(f\n  1)\n(g)\n" {
		t.Error(read())
	}
	// Nor is one written that no longer fits; it still waits.
	reset("(x)")
	d.changes = d.waiting()
	accept = d.opened("change a.vau")[0]
	if d.answer(accept); read() != "(x)" || len(d.waiting()) != 1 {
		t.Error(read())
	}
	reset("(f)\n(g)\n")
	if d.answer(accept); read() != "(f)\n(h)\n" {
		t.Error(read())
	}
	if p, _ := readProposal(file); p.state != "accepted" || len(d.waiting()) != 0 {
		t.Error(p.state)
	}
	propose(file, "(h)", "(i)")
	d.changes = d.waiting()
	d.answer(d.opened("change a.vau")[1])
	if p, _ := readProposal(file); p.state != "declined" || read() != "(f)\n(h)\n" {
		t.Error(p.state, read())
	}
}
