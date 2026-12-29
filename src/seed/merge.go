package main

import (
	"fmt"
	"os"
	"os/exec"
)

// vau merge is how git joins two versions of a .vau file: by definition, as
// src/modules/changes.vau does.  When both sides wrote one definition, or the
// result would not read, git's own merge by lines marks the conflict.

func mergeMain(args []string) {
	if len(args) != 3 && len(args) != 4 {
		exit(2, "usage: vau merge BASE OURS THEIRS [NAME]")
	}
	name := args[len(args)-1]
	var texts [3]string
	for i := range texts {
		b, err := os.ReadFile(args[i])
		if err != nil {
			exit(2, "vau merge:", err)
		}
		texts[i] = string(b)
	}
	text, why := mergeTexts(texts[0], texts[1], texts[2])
	if why == "" {
		if err := os.WriteFile(args[1], []byte(text), 0o666); err != nil {
			exit(2, "vau merge:", err)
		}
		return
	}
	fmt.Fprintf(os.Stderr, "%s: %s; merging by lines\n", name, why)
	c := exec.Command("git", "merge-file", "-L", "ours", "-L", "base", "-L", "theirs", args[1], args[0], args[2])
	c.Stderr = os.Stderr
	// Lines may merge where definitions do not, as when both sides add one name.
	// That still needs a person, so the merge is not called clean.
	if c.Run() == nil {
		fmt.Fprintf(os.Stderr, "%s: the lines join, so nothing is marked; look it over, then git add it\n", name)
	}
	os.Exit(1)
}

// mergeTexts is the joined file, or why there is none.
func mergeTexts(base, ours, theirs string) (text, why string) {
	switch { // the quick cases
	case ours == theirs || base == theirs:
		return ours, ""
	case base == ours:
		return theirs, ""
	}
	e := attempt(func() {
		h := &treesHost{w: loadAll(findRoot())}
		h.env = h.w.child(h.w.ground)
		var both []clash
		if text, both, why = h.join(base, ours, theirs); why != "" {
			why = "cannot join: " + why
		} else if len(both) > 0 {
			why = "both sides changed"
			for _, c := range both {
				why += " " + c.id
			}
		} else {
			readAll(text)
		}
	})
	if e != nil {
		why = "cannot join: " + oneLine(e.msg+" "+e.detail())
	}
	return text, why
}
