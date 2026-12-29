package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// Which model is asked.  src/ext/models.vau has the table and does the asking; this lists
// what answers now, and keeps the choice.

// modelMain is vau model: the list, or a choice.
func modelMain(args []string) {
	if len(args) > 1 || len(args) == 1 && strings.HasPrefix(args[0], "-") {
		exit(2, "usage: vau model              those that answer now; the one that is asked has a mark\n       vau model NAME/ID      ask that one from now on")
	}
	h := &treesHost{}
	if e := attempt(func() { h.w = loadAll(findRoot()); h.env = h.w.child(h.w.ground) }); e != nil {
		exit(1, "vau:", e.msg, e.detail())
	}
	if len(args) == 1 {
		if _, problem := h.eval("(model-chat " + print(constStr(args[0])) + ")"); problem != "" {
			exit(1, "vau model:", problem)
		}
		if err := chooseModel(args[0]); err != nil {
			exit(1, "vau model:", err)
		}
		if now := modelNow(); now != args[0] {
			fmt.Println("kept, but $VAU_MODEL or $VAU_LLM_URL says " + now + " here")
		}
		return
	}
	v, problem := h.eval("(model-list)")
	if problem != "" {
		exit(1, "vau model:", problem)
	}
	now, seen := modelNow(), false
	for _, x := range toSlice(v) {
		row, mark := toSlice(x), " "
		if str(row[0]) == now {
			mark, seen = "●", true
		}
		fmt.Printf("%s %s\t%s\n", mark, str(row[0]), whereOf(str(row[1])))
	}
	if !seen {
		fmt.Printf("● %s\tdoes not answer, or has no key here\n", now)
	}
}

// whereOf is where the words go when a model is asked.
func whereOf(url string) string {
	_, rest, ok := strings.Cut(url, "://")
	if !ok {
		return url
	}
	host, _, _ := strings.Cut(rest, "/")
	if name, _, _ := strings.Cut(host, ":"); isLocal(name) {
		return "on this machine"
	}
	return "sends to " + host
}

func chooseModel(name string) error {
	_, err := keepFile(modelFile(), name+"\n")
	return err
}

// modelWord lists the models in the screen.
const modelWord = "model"

type modelRow struct{ name, where string }

// modelRows are the models that have the words after modelWord, if that is the first word.
// With none that fits, the words are for something else.
func (d *deskSeat) modelRows(words string) (rows []deskRow) {
	f := strings.Fields(words)
	if len(f) == 0 || f[0] != modelWord {
		return nil
	}
	if d.modelsCome == nil {
		d.modelsCome = make(chan []modelRow, 1)
		go func() { d.modelsCome <- listModels() }() // each is asked, which takes time
	}
	now := modelNow()
	for _, m := range d.models {
		ok := true
		for _, w := range f[1:] {
			ok = ok && strings.Contains(m.name, w)
		}
		if ok {
			rows = append(rows, deskRow{kind: "answer", id: "model " + m.name, title: m.name, detail: m.where, mark: map[bool]string{true: "●"}[m.name == now]})
		}
	}
	if len(f) == 1 && len(rows) == 0 {
		rows = []deskRow{{kind: "why", id: now, title: "looking for models; " + now + " is asked now"}}
	}
	return
}

// modelsNews says whether a list has come.  The next look asks again.
func (d *deskSeat) modelsNews() bool {
	select {
	case d.models = <-d.modelsCome:
		if len(d.models) == 0 {
			d.models = []modelRow{{modelNow(), "does not answer, or has no key here"}}
		}
		return true
	default:
		return false
	}
}

func listModels() (rows []modelRow) {
	self, err := selfPath()
	if err != nil {
		return nil
	}
	c := exec.Command(self, "model")
	c.Env = append(os.Environ(), "VAU_ROOT="+findRoot(),
		"VAU_MANIFESTS="+filepath.Join(findRoot(), "apps.vau"))
	out, _ := c.Output()
	for _, line := range strings.Split(string(out), "\n") {
		if name, where, ok := strings.Cut(line, "\t"); ok {
			rows = append(rows, modelRow{strings.TrimLeft(name, "● "), where})
		}
	}
	return
}
