package main

import (
	"bufio"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

// The vau actor of a desk.  A model may take a minute to answer, so the
// conversation is in a vau of its own, started at the first question, and the desk
// goes on while it waits.  It answers in vau: src/ext/form-actor.vau, under the rules of
// src/ext/harness.vau.  What is sent is the question, those before it, their answers,
// and what the actor read to answer.
//
// The conversation is a file at each step, so an act that waits for the person still
// waits when this program was closed, and a turn that was cut off goes on.

const actorSystem = "You are the vau actor, asked from apacheta, a person's desk."

// actorGrants are what the actor has besides what computes.  Edit the rules here.
const actorGrants = `(list
  (list ($quote nu)
    "a Nushell line, as (nu \"ls | get name\"). It answers data: a table is a list of rows, a row is a list of (\"column\" . value). A line that only reads in this folder runs; any other waits for the person."
    (make-nu (rule-of nu-reads "it may do more than read here"))))`

const gardenGrants = `($let ((reads ($lambda (name op)
    (harness name ($lambda (act) go)
      ($lambda args
        ($let (((ok? value) (%act-host "data" (apply %garden-host (cons op args))))) value))))))
  (list
    (list ($quote garden-search) "(garden-search words): documents and blocks of the person's Garden that have the words" (reads ($quote garden-search) "search"))
    (list ($quote garden-read) "(garden-read document-id): a document as markdown" (reads ($quote garden-read) "read"))
    (list ($quote garden-blocks) "(garden-blocks document-id): the blocks of a document" (reads ($quote garden-blocks) "blocks"))
    (list ($quote garden-query) "(garden-query document-id text): the blocks of a document that have the text" (reads ($quote garden-query) "query"))))`

type deskActor struct {
	in      io.WriteCloser
	out     *bufio.Reader
	waiting bool
	garden  bool
	answers chan actorAnswer
	held    *heldAct // what waits for the person
	source  string   // what it is to evaluate first
}

// heldAct is an act that a rule held: the act as text, and why.
type heldAct struct{ act, why string }

type actorAnswer struct {
	text string
	err  error
}

func startActor(extra ...string) (*deskActor, error) {
	self, err := selfPath()
	if err != nil {
		return nil, err
	}
	c := exec.Command(self, "serve", "--stdio")
	c.Env = append(os.Environ(), "VAU_ROOT="+findRoot())
	c.Env = append(c.Env, extra...)
	in, err := c.StdinPipe()
	if err != nil {
		return nil, err
	}
	out, err := c.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := c.Start(); err != nil {
		return nil, err
	}
	go c.Wait() // it ends when this program does
	a := &deskActor{in: in, out: bufio.NewReader(out), answers: make(chan actorAnswer, 1)}
	return a, nil
}

// say evaluates source there and answers its value as text.
func (a *deskActor) say(source string) (string, error) {
	line, _ := json.Marshal(map[string]any{"id": 1, "source": source})
	if _, err := a.in.Write(append(line, '\n')); err != nil {
		return "", err
	}
	answer, err := a.out.ReadBytes('\n')
	if err != nil {
		return "", errors.New("the actor's vau ended")
	}
	var r sessionReply
	if err := json.Unmarshal(answer, &r); err != nil {
		return "", err
	}
	return plainOutput(r.Output), r.err()
}

// gardenAsk says whether this desk is in Garden mode for the actor, connecting
// the loopback if a profile is present but not yet connected.
func (d *deskSeat) gardenAsk() (bool, error) {
	if d.g != nil {
		return true, nil
	}
	if d.at == "" {
		return false, nil
	}
	g, present, err := openGardenClient()
	if err != nil {
		return false, err
	}
	if !present {
		return false, nil
	}
	d.g = g
	return true, nil
}

// gardenContext is what the actor is told with a question: the open place, its
// neighbourhood from Garden, and the last few receipts.
func (d *deskSeat) gardenContext() (string, error) {
	g, err := d.ensureGarden()
	if err != nil {
		return "", err
	}
	var b strings.Builder
	if d.at != "" {
		b.WriteString("The current place is " + d.at + ".\n")
		if ctx, err := g.placeContext(d.at, d.placeTitle, 4000); err == nil && ctx != "" {
			b.WriteString("Place context:\n" + ctx + "\n")
		}
	} else {
		b.WriteString("No Garden place is open.\n")
	}
	if recs := recentCrossings(5); len(recs) > 0 {
		b.WriteString("Recent receipts:\n")
		for _, c := range recs {
			b.WriteString(fmt.Sprintf("- %s %s %s\n", c.Kind, c.Target, c.Outcome))
		}
	}
	return b.String() + questionMark, nil
}

const questionMark = "\nThe question: "

// runFile is where the conversation of the desk with this pid is kept.
func (d *desk) runFile(pid string) string {
	dir := strings.TrimSpace(os.Getenv("VAU_RUNS"))
	if dir == "" {
		home, _ := os.UserHomeDir()
		dir = filepath.Join(home, ".vau", "runs")
	}
	return filepath.Join(dir, fmt.Sprintf("%x", sha256.Sum256([]byte(d.dir)))[:16]+"-"+pid+".vau")
}

// unfinished is a conversation in this folder that ended in the middle, now this desk's
// own, with its last question.  One whose desk is still open is left alone.
func (d *desk) unfinished() (text, question string) {
	files, _ := filepath.Glob(d.runFile("*"))
	for i := len(files) - 1; i >= 0; i-- {
		name := strings.TrimSuffix(filepath.Base(files[i]), ".vau")
		pid, err := strconv.Atoi(name[strings.LastIndex(name, "-")+1:])
		if err != nil || syscall.Kill(pid, 0) != syscall.ESRCH {
			continue
		}
		b, err := os.ReadFile(files[i])
		if err != nil {
			continue
		}
		attempt(func() { // a damaged file is no conversation
			forms := toSlice(readAll(string(b))[0])
			last := toSlice(forms[len(forms)-1])
			if print(last[1]) == "open" {
				question = str(toSlice(last[0])[1])
			}
		})
		if question != "" && os.Rename(files[i], d.runFile(fmt.Sprint(os.Getpid()))) == nil {
			if _, after, ok := strings.Cut(question, questionMark); ok {
				question = after
			}
			return string(b), question
		}
		question = ""
	}
	return "", ""
}

// wake starts the actor, with the text of a conversation to go on with, or "".  It
// answers why it could not, or "".
func (d *deskSeat) wake(text string) string {
	garden, err := d.gardenAsk()
	if err != nil {
		return "garden: " + oneLine(err.Error())
	}
	if d.actor != nil && d.actor.garden != garden {
		d.actor.in.Close()
		d.actor = nil
	}
	if d.actor != nil {
		return ""
	}
	extra := []string{}
	grants := actorGrants
	if garden {
		extra = append(extra, "VAU_GARDEN_DOOR=1")
		grants = "(append " + actorGrants + " " + gardenGrants + ")"
	}
	a, err := startActor(extra...)
	if err != nil {
		return "actor: " + oneLine(err.Error())
	}
	a.garden = garden
	parts := grants + " " + print(constStr(actorSystem)) + " llm-chat-response ($lambda (text) (%act-host \"keep\" " +
		print(constStr(d.runFile(fmt.Sprint(os.Getpid())))) + " text))"
	a.source = "($define! desk-run (make-form-actor " + parts + ")) "
	if text != "" {
		a.source = "($define! desk-run (form-actor-load " + parts + " " + print(constStr(text)) + ")) "
	}
	d.actor = a
	return ""
}

// send gives the actor a form, whose answer is one of the run's.
func (d *deskSeat) send(form string) {
	a := d.actor
	source := a.source + "(written " + form + ")"
	a.source, a.held, a.waiting, d.actorWaiting = "", nil, true, true
	go func() {
		text, err := a.say(source)
		a.answers <- actorAnswer{text, err}
	}()
}

// ask sends the question, and answers why it could not, or "".
func (d *deskSeat) ask(question string) string {
	q := strings.TrimSpace(question)
	switch {
	case d.actor != nil && d.actor.waiting:
		return "still waiting for the last answer"
	case d.actor != nil && d.actor.held != nil:
		return "the actor waits for you: answer its " + holdWord + " first"
	}
	if why := d.wake(""); why != "" {
		return why
	}
	said := q
	if d.actor.garden {
		context, err := d.gardenContext()
		if err != nil {
			return "garden: " + oneLine(err.Error())
		}
		said = context + q
	}
	d.actorTask = q
	d.talk = append(talkRows(q, "…")[:2], d.talk...)
	d.send("(form-actor-ask desk-run " + print(constStr(said)) + ")")
	return ""
}

// goOn takes up a conversation that ended in the middle.
func (d *deskSeat) goOn() {
	text, question := d.unfinished()
	if text == "" || d.wake(text) != "" {
		return
	}
	d.actorTask = question
	d.talk = append([]deskRow{talkRows(question, "…")[0], talkRows("", "…")[1]}, d.talk...)
	d.send("($let ((held (run-held desk-run))) ($if (null? held) (run-again desk-run) (cons ($quote held) held)))")
}

// holdWord opens the act that waits.
const holdWord = "hold"

func (d *deskSeat) heldRows(words string) []deskRow {
	if d.actor == nil || d.actor.held == nil {
		return nil
	}
	h := d.actor.held
	if strings.TrimSpace(words) != holdWord {
		if words != "" {
			return nil
		}
		return []deskRow{{kind: "door", id: holdWord + " ", title: oneLine(h.act), mark: "?", detail: "the actor asks"}}
	}
	rows := []deskRow{{kind: "answer", id: "held yes", title: "allow it once"}, {kind: "answer", id: "held no", title: "refuse"},
		{kind: "why", id: h.why, title: h.why}}
	for _, line := range strings.Split(h.act, "\n") {
		for _, part := range wrapWords(line, 72) {
			rows = append(rows, deskRow{kind: "line", id: part, title: part})
		}
	}
	return rows
}

// answerHeld lets what is held be done, or not, and the actor goes on.
func (d *deskSeat) answerHeld(yes bool) string {
	if d.actor == nil || d.actor.held == nil {
		return "nothing waits"
	}
	d.talk[1] = talkRows("", "…")[1]
	d.send("(run-answer desk-run " + map[bool]string{true: "#t", false: "#f"}[yes] + ")")
	return map[bool]string{true: "allowed", false: "refused"}[yes]
}

// actText is an act for a person to read: a nu line as it will run, or else the form.
func actText(act Value) string {
	if x := toSlice(act); len(x) == 2 && print(x[0]) == "nu" {
		if line, ok := x[1].(*Str); ok {
			return "nu: " + line.text
		}
	}
	return print(act)
}

// outcomeOf reads what a run answered.
func outcomeOf(got actorAnswer) (text string, held *heldAct, err error) {
	if got.err != nil {
		return "", nil, got.err
	}
	err = errors.New("the actor answered " + oneLine(got.text))
	attempt(func() {
		switch x := toSlice(readAll(got.text)[0]); print(x[0]) {
		case "done":
			text, err = str(x[1]), nil
		case "held":
			held, err = &heldAct{actText(x[1]), str(x[2])}, nil
		case "failed":
			err = errors.New(str(x[1]))
		}
	})
	return
}

// hear puts an answer that has come in the place of its "…".
func (d *deskSeat) hear() {
	if d.actor == nil {
		return
	}
	select {
	case got := <-d.actor.answers:
		question := d.talk[0].id
		d.actor.waiting, d.actorWaiting = false, false
		text, held, err := outcomeOf(got)
		if held != nil {
			d.actor.held = held
			d.talk[1] = deskRow{kind: "line", id: held.act, title: "waits for you: " + oneLine(held.act), mark: "?"}
		} else {
			if err != nil {
				text = "no answer: " + err.Error()
				d.actor.in.Close() // the next question starts again
				d.actor = nil
			}
			d.talk = append(talkRows(question, text), d.talk[2:]...)
		}
		d.show()
		d.h.step("")
	default:
	}
}

// talkRows is the question and the answer as rows to read and copy.
func talkRows(question, reply string) []deskRow {
	rows := []deskRow{{kind: "line", id: question, title: question, mark: "›"}}
	for _, line := range strings.Split(strings.TrimRight(reply, "\n"), "\n") {
		for _, part := range wrapWords(line, 72) {
			rows = append(rows, deskRow{kind: "line", id: part, title: part, mark: "↳"})
		}
	}
	return rows
}
