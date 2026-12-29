package main

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// vau propose offers the person one change to a file, and leaves it where the desk
// and the editor find it.

// isProgram says whether a file is vau.  Anything else is only text.
func isProgram(file string) bool { return strings.HasSuffix(file, ".vau") }

// A proposal is one change to one file.  Its record is a list of strings; who is
// last, and the oldest records do not have it.
type proposal struct{ state, old, new, why, who string }

func proposalPath(file string) string {
	dir := strings.TrimSpace(os.Getenv("VAU_PROPOSALS"))
	if dir == "" {
		home, _ := os.UserHomeDir()
		dir = filepath.Join(home, ".vau", "proposals")
	}
	if real, err := filepath.EvalSymlinks(file); err == nil {
		file = real
	}
	return filepath.Join(dir, fmt.Sprintf("%x", sha256.Sum256([]byte(file)))[:16]+".vau")
}

func readProposal(file string) (p proposal, raw string) {
	b, err := os.ReadFile(proposalPath(file))
	if err != nil {
		return
	}
	attempt(func() { // a damaged record is no proposal
		if x := toSlice(readAll(string(b))[0]); len(x) >= 5 {
			p = proposal{state: str(x[1]), old: str(x[2]), new: str(x[3]), why: str(x[4])}
			if len(x) > 5 {
				p.who = str(x[5])
			}
		}
	})
	return p, string(b)
}

func (p proposal) write(file string) error {
	path := proposalPath(file)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	record := list(newStr(file), newStr(p.state), newStr(p.old), newStr(p.new), newStr(p.why), newStr(p.who))
	if err := os.WriteFile(path+".new", []byte(print(record)+"\n"), 0o600); err != nil {
		return err
	}
	return os.Rename(path+".new", path)
}

func proposeMain(args []string) {
	drop := len(args) == 2 && args[0] == "--drop"
	if drop {
		args = args[1:]
	}
	if n := len(args); n != 1 && n != 3 && n != 4 || strings.HasPrefix(args[0], "-") {
		exit(2, "usage: vau propose FILE OLD NEW [WHY] | FILE | --drop FILE")
	}
	file, err := filepath.Abs(args[0])
	text := ""
	if err == nil {
		text, err = readText(file)
	}
	if err != nil {
		exit(1, "vau propose:", err)
	}
	now, _ := readProposal(file)
	switch {
	case drop:
		if err := os.Remove(proposalPath(file)); err != nil && !os.IsNotExist(err) {
			exit(1, "vau propose:", err)
		}
		return
	case len(args) == 1:
		if now.state == "" {
			now.state = "none"
		}
		fmt.Println(now.state)
		return
	case now.state == "waiting":
		exit(1, "vau propose: a change is already waiting for an answer; vau propose --drop FILE takes it back")
	}
	p := proposal{state: "waiting", old: args[1], new: args[2], who: offeredBy()}
	if len(args) == 4 {
		p.why = args[3]
	}
	if n := strings.Count(text, p.old); p.old == "" || n != 1 {
		exit(1, fmt.Sprintf("vau propose: OLD must be in the file once; it is there %d times", n))
	}
	if p.old == p.new {
		exit(1, "vau propose: OLD and NEW are the same")
	}
	if e := attempt(func() { readAll(strings.Replace(text, p.old, p.new, 1)) }); e != nil && isProgram(file) {
		exit(1, "vau propose: the changed file would not read:", e.msg, e.detail())
	}
	if err := p.write(file); err != nil {
		exit(1, "vau propose:", err)
	}
	fmt.Println("waiting; apacheta shows it, and vau propose", shellWord(args[0]), "tells the answer")
}
