package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestApachetaLines(t *testing.T) {
	d := &desk{dir: "/v", all: []deskRow{{kind: "command", id: "ls", title: "ls"}},
		talk: append([]deskRow{{kind: "form", id: "(+ 1 2)", title: "(+ 1 2)", mark: "›"}}, talkRows("why", "so")...)}
	kinds := func(words string) (out string) {
		for _, v := range toSlice(d.fits(words)) {
			r := rowOf(v)
			out += r.kind + " " + r.title + "|"
		}
		return
	}
	// A form is itself, and the earlier ones that have it; a line of words is not a form.
	for words, want := range map[string]string{"(+ 1": "form (+ 1|form (+ 1 2)|", "(+ 1 2)": "form (+ 1 2)|", "ls": "command ls|"} {
		if got := kinds(words); got != want {
			t.Errorf("%q: %q", words, got)
		}
	}
}

// An accepted change is kept in git by the actor that offered it, and what was
// changed in between is not laid to it.
func TestAcceptedChangeIsKept(t *testing.T) {
	t.Setenv("VAU_PROPOSALS", filepath.Join(t.TempDir(), "proposals"))
	dir := t.TempDir()
	run := func(args ...string) string {
		out, err := git(dir, "", args...)
		if err != nil {
			t.Fatal(args, err)
		}
		return out
	}
	run("init", "-q")
	file := filepath.Join(dir, "a.vau")
	write := func(text string) { os.WriteFile(file, []byte(text), 0o666) }
	accept := func(who, old, new, why string) {
		t.Helper()
		if err := (proposal{"waiting", old, new, why, who}).write(file); err != nil {
			t.Fatal(err)
		}
		d := &desk{dir: dir}
		d.changes = d.waiting()
		if note := d.answer(d.opened("change a.vau")[0]); note != "accepted; a.vau is changed" {
			t.Fatal(note)
		}
	}
	write("($define! a 1)\n($define! b 2)\n")
	accept("ada", "a 1", "a 10", "ten is right")
	accept("bo", "b 2", "b 20", "so is twenty")
	record := func() {
		t.Helper()
		if out, err := vau(nil, "record").Output(); err != nil {
			t.Fatal(string(out), err)
		}
	}
	record()
	write("($define! a 10)\n($define! b 20)\n($define! c 3)\n") // by hand
	accept("ada", "c 3", "c 30", "and thirty")
	record()
	ref := "refs/vau/a.vau/main"
	if got := run("log", "--reverse", "--format=%an: %s", ref); got != "unkept: as it was\nada: ten is right\nbo: so is twenty\nunkept: changed without being offered\nada: and thirty\n" {
		t.Error(got)
	}
	if got := run("show", ref+":a.vau"); got != "($define! a 10)\n($define! b 20)\n($define! c 30)\n" {
		t.Error(got)
	}
	if got := run("show", "--format=", ref+"~2", "--", "a.vau"); !strings.Contains(got, "-($define! b 2)\n+($define! b 20)") || strings.Contains(got, "+($define! a") {
		t.Error(got)
	}
	if left, _ := filepath.Glob(filepath.Join(recordsDir(), "*.json*")); len(left) != 0 {
		t.Error(left)
	}
}
