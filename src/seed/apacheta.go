package main

import (
	"fmt"
	"os"
	"strings"
	"time"
)

// apacheta is the desk and the shell as one line to type on.  A line that begins
// with ( is a program, and runs in the shared session; any other line is words, and
// looks for what is here.  It is the same on the screen and as one command:
//
//	apacheta             the screen
//	apacheta '(+ 1 2)'   runs it
//	apacheta make        what is here that has the word
//
// The name is from the prototype in LFE, where too a line was a program: the cairn
// at a mountain pass, to which each traveller adds a stone.

const apachetaUsage = `usage: apacheta             the screen: lenses Garden, Outline, Actors, Flow;
                            type words to search, ← → switch lens, enter open,
                            esc back, tab copy, ⌘⏎ ask the actor
       apacheta '(FORM)'    run a form in the shared session
       apacheta WORDS       rows that have the words: Garden places and what is here;
                            '' is all of them
       apacheta < FILE      run each line of a file

Past commands and what was copied can be private, so only the screen shows them, and
only the screen answers a change.  vau apacheta is the same program.`

// isForm says whether a line is a program.
func isForm(line string) bool { return strings.HasPrefix(strings.TrimSpace(line), "(") }

func apachetaMain(args []string) {
	switch line := strings.Join(args, " "); {
	case len(args) == 1 && (line == "-h" || line == "--help"):
		fmt.Println(apachetaUsage)
	case len(args) == 0 && isTerminal(os.Stdin):
		deskMain(nil)
	case len(args) == 0:
		entryMain()
	case strings.HasPrefix(line, "-"):
		exit(2, apachetaUsage)
	case isForm(line):
		evalMain(args)
	default:
		d := newDesk()
		rows := d.open(line)
		for _, r := range rows {
			fmt.Println(strings.TrimRight(strings.Join([]string{r.title, r.kind, oneLine(r.detail)}, "\t"), "\t"))
		}
		if len(rows) == 0 {
			exit(1, "apacheta: nothing here has the words", line)
		}
	}
}

// open are the rows for a pipe or an agent to read: no history, no clips, and none
// that is only the words again.
func (d *desk) open(words string) (rows []deskRow) {
	local := append(d.panes(), d.tasks()...)
	if g, places, problem := d.gardenRows("", ""); problem != "" {
		d.all = append(local, deskRow{kind: "why", id: "garden", title: "garden unavailable", detail: problem})
	} else {
		d.g = g
		d.all = append(append([]deskRow{}, places...), local...)
	}
	d.changes = d.waiting()
	for _, v := range toSlice(d.fits(words)) {
		if r := rowOf(v); r.kind != "command" || r.detail != "as typed" {
			rows = append(rows, r)
		}
	}
	return
}

// forms are what a line that begins with ( can run: itself, and earlier ones that
// have it.
func (d *desk) forms(words string) (rows []deskRow) {
	typed := strings.TrimSpace(words)
	rows = []deskRow{{kind: "form", id: typed, title: typed, detail: "vau"}}
	seen := map[string]bool{typed: true}
	for _, r := range d.talk {
		if r.kind == "form" && !seen[r.id] && strings.Contains(r.id, typed) {
			seen[r.id] = true
			rows = append(rows, r)
		}
	}
	return
}

type formAnswer struct {
	form string
	r    sessionReply
	err  error
}

// quick is how long the screen waits for an answer before it goes on without it.
const quick = 250 * time.Millisecond

// run gives a form to the shared session, and answers why it could not, or "".
func (d *deskSeat) run(form string) string {
	if d.running {
		return "still running the last one"
	}
	if d.answers == nil {
		d.answers = make(chan formAnswer, 1)
	}
	d.running = true
	go func() {
		socket := defaultSocket()
		a := formAnswer{form: form}
		if a.err = ensureSession(socket); a.err == nil {
			a.r, a.err = request(socket, map[string]any{"source": form})
		}
		d.answers <- a
	}()
	select {
	case a := <-d.answers:
		return d.told(a)
	case <-time.After(quick):
		d.tell(`desk-look ""`)
		d.show()
		return "running " + form
	}
}

// told shows what a form answered.  One that is not finished stays to be typed on.
func (d *deskSeat) told(a formAnswer) string {
	d.running = false
	if a.err == nil {
		a.err = a.r.err()
	}
	if a.err != nil && a.r.Read {
		d.tell("desk-look " + print(constStr(a.form)))
		d.show()
		return "not run: " + oneLine(a.err.Error())
	}
	text := first(plainOutput(a.r.Output), "done")
	if a.err != nil {
		text = "! " + a.err.Error()
	}
	rows := talkRows(a.form, text)
	rows[0].kind = "form"
	at := 0
	if d.actor != nil && (d.actor.waiting || d.actor.held != nil) { // its question and its … stay on top
		at = 2
	}
	d.talk = append(append(append([]deskRow{}, d.talk[:at]...), rows...), d.talk[at:]...)
	d.tell(`desk-look ""`)
	d.show()
	return ""
}

// heed shows the answer of a form that took longer, if it has come.
func (d *deskSeat) heed() {
	select {
	case a := <-d.answers:
		words, _ := d.h.eval("(desk-ref " + d.get + " ($quote words))")
		note := d.told(a)
		if typed := str(words); typed != "" { // what was being typed is still there
			d.tell("desk-look " + print(constStr(typed)))
			d.show()
		}
		d.tell("desk-note " + print(constStr(note))) // it no longer runs
		d.h.step("")
	default:
	}
}
