package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"syscall"
	"time"
)

// A change that was accepted is kept under refs/vau in the git repository of its
// file, by the actor that offered it and with its reason; see
// src/modules/git-changes.vau.  Cutting a large file takes a while, so the answer
// only leaves a note of what to keep, and vau record, which runs by itself, keeps it.

type toKeep struct {
	File, Old, New, Who, Why string
	At                       int64
}

func recordsDir() string { return filepath.Join(filepath.Dir(proposalPath("")), "records") }

var notPlain = regexp.MustCompile(`[^a-z0-9]+`)

// offeredBy names who offers a change: VAU_ACTOR, or a flow actor, or the kind of
// agent and its pane, so that two in two panes are two.
func offeredBy() string {
	name := first(os.Getenv("VAU_ACTOR"), os.Getenv("FLOW_ACTOR_ID"))
	if name == "" {
		name = "someone"
		if os.Getenv("CLAUDECODE") != "" {
			name = "claude"
		}
		if b := os.Getenv("REX_BLOCK"); b != "" {
			name += "-" + b[max(0, len(b)-6):]
		}
	}
	return first(strings.Trim(notPlain.ReplaceAllString(strings.ToLower(name), "-"), "-"), "someone")
}

// leave notes a change to keep.  Names sort by time, so they are kept in order.
func (k toKeep) leave() error {
	if err := os.MkdirAll(recordsDir(), 0o700); err != nil {
		return err
	}
	b, err := json.Marshal(k)
	if err != nil {
		return err
	}
	path := filepath.Join(recordsDir(), fmt.Sprintf("%020d", time.Now().UnixNano()))
	if err := os.WriteFile(path+".new", b, 0o600); err != nil {
		return err
	}
	return os.Rename(path+".new", path+".json")
}

// startRecord runs vau record apart from this program.
func startRecord() {
	self, err := selfPath()
	if err != nil {
		return
	}
	log, err := os.OpenFile(filepath.Join(recordsDir(), "log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer log.Close()
	c := exec.Command(self, "record")
	c.Stdout, c.Stderr = log, log
	c.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if c.Start() == nil {
		go c.Wait()
	}
}

// recordMain keeps all that was left, one program at a time.  What fails is set
// aside with the reason, and the rest goes on.
func recordMain(args []string) {
	if len(args) > 0 {
		exit(2, "usage: vau record")
	}
	if err := os.MkdirAll(recordsDir(), 0o700); err != nil {
		exit(1, "vau record:", err)
	}
	lock, err := os.OpenFile(filepath.Join(recordsDir(), "lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err == nil {
		defer lock.Close()
		err = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX)
	}
	if err != nil {
		exit(1, "vau record:", err)
	}
	var w *world
	failed := false
	for {
		left, _ := filepath.Glob(filepath.Join(recordsDir(), "*.json"))
		if len(left) == 0 {
			break
		}
		sort.Strings(left)
		if w == nil {
			root := findRoot()
			os.Chdir(root) // the modules name each other from here
			if e := attempt(func() { w = loadAll(root) }); e != nil {
				exit(1, "vau record:", e.msg, e.detail())
			}
		}
		var k toKeep
		b, err := os.ReadFile(left[0])
		if err == nil {
			err = json.Unmarshal(b, &k)
		}
		said := ""
		if err == nil {
			said, err = k.keep(w)
		}
		if err != nil {
			failed = true
			fmt.Printf("not kept: %s: %v (%s.failed)\n", k.File, err, left[0])
			err = os.Rename(left[0], left[0]+".failed")
		} else {
			fmt.Println(said)
			err = os.Remove(left[0])
		}
		if err != nil {
			exit(1, "vau record:", err)
		}
	}
	if failed {
		os.Exit(1)
	}
}

func git(dir, input string, args ...string) (string, error) {
	c := exec.Command("git", append([]string{"-C", dir}, args...)...)
	c.Stdin = strings.NewReader(input)
	var problem strings.Builder
	c.Stderr = &problem
	out, err := c.Output()
	if err != nil {
		return "", errors.New(first(oneLine(problem.String()), err.Error()))
	}
	return string(out), nil
}

// keep adds the change to the ones that git holds for the file.
func (k toKeep) keep(w *world) (string, error) {
	file := k.File
	if real, err := filepath.EvalSymlinks(file); err == nil {
		file = real
	}
	dir := filepath.Dir(file)
	top, err := git(dir, "", "rev-parse", "--show-toplevel")
	if err != nil {
		return k.File + " is in no git repository, so its change is not kept", nil
	}
	path, err := filepath.Rel(strings.TrimSpace(top), file)
	if err != nil {
		return "", err
	}
	path = filepath.ToSlash(path)
	ref := "refs/vau/" + path + "/main"
	var held []Value // (commit change), as git has them
	if _, err := git(dir, "", "rev-parse", "--verify", "--quiet", ref); err == nil {
		ids, err := git(dir, "", "rev-list", "--reverse", "--topo-order", ref)
		if err != nil {
			return "", err
		}
		for _, id := range strings.Fields(ids) {
			text, err := git(dir, "", "cat-file", "blob", id+":change")
			if err != nil {
				return "", err
			}
			if e := attempt(func() { held = append(held, list(newStr(id), readAll(text)[0])) }); e != nil {
				return "", errors.New("change in " + id + ": " + e.msg)
			}
		}
	}
	var stream string
	quoted := func(v Value) Value { return list(intern("$quote"), v) }
	if e := attempt(func() {
		env := w.child(w.ground)
		w.eval(readAll(`($import! (get-module "src/modules/git-changes.vau") answer->git)`)[0], env)
		stream = str(w.eval(list(intern("answer->git"), quoted(list(held...)), newStr(path), newStr(k.Old), newStr(k.New),
			newStr(k.Who), newStr(first(k.Why, "no reason given")), integer(k.At)), env))
	}); e != nil {
		return "", errors.New(e.msg + " " + e.detail())
	}
	if _, err := git(dir, stream, "fast-import", "--quiet", "--done"); err != nil {
		return "", err
	}
	id, err := git(dir, "", "rev-parse", "--short", ref)
	return fmt.Sprintf("kept %s %s: %s", strings.TrimSpace(id), path, oneLine(k.Why)), err
}
