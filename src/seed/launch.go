package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// vau with no words launches the whole desk: the editor, the desk, and the
// shell, as three full-height columns of one Rex window.  The editor surface
// holds the word book, the flow actors, shots, and clips; the desk lists what
// can be run or is running; the shell is a prompt on the shared session.  Rex
// owns the panes afterwards, so they stay when vau is closed or opened again.

const deskWindowLabel = "vau desk"

// deskLayout is the window layout: editor on the left, desk in the middle,
// shell on the right, each a third of the width.  self is the vau program and
// dir the folder the three start in.
func deskLayout(self, dir string) map[string]any {
	block := func(label string, args ...string) map[string]any {
		return map[string]any{"block": map[string]any{
			"flavor": "com.superlogical.terminal.shell",
			"label":  label,
			"options": map[string]any{
				"command": append([]string{self}, args...),
				"cwd":     dir,
			},
		}}
	}
	split := func(before, after map[string]any, ratio float64) map[string]any {
		return map[string]any{"split": map[string]any{
			"direction": "horizontal",
			"ratio":     ratio,
			"before":    before,
			"after":     after,
		}}
	}
	editor := block("vau editor", "editor", "--actors")
	desk := block("vau desk", "desk")
	shell := block("vau shell", "entry")
	return split(editor, split(desk, shell, 0.5), 1.0/3.0)
}

// rexRun runs rex and answers its stdout, or the message it wrote.
func rexRun(input string, args ...string) ([]byte, error) {
	c := exec.Command(rexCommand(), args...)
	if input != "" {
		c.Stdin = strings.NewReader(input)
	}
	var out, errb bytes.Buffer
	c.Stdout, c.Stderr = &out, &errb
	if err := c.Run(); err != nil {
		msg := strings.TrimSpace(errb.String())
		if msg == "" {
			msg = err.Error()
		}
		return nil, errors.New(strings.Join(strings.Fields(msg), " "))
	}
	return out.Bytes(), nil
}

// rexCall calls one server method, sending args as JSON.
func rexCall(session, method string, args map[string]any) ([]byte, error) {
	body, err := json.Marshal(args)
	if err != nil {
		return nil, err
	}
	call := []string{"api", "call"}
	if session != "" {
		call = append(call, "-s", session)
	}
	call = append(call, method, "-")
	return rexRun(string(body)+"\n", call...)
}

// currentSession is the Rex session this program stands in, or "".
func currentSession() string {
	if strings.TrimSpace(os.Getenv("REX_BLOCK")) == "" {
		return ""
	}
	b, err := rexRun("", "session", "inspect", "--json")
	if err != nil {
		return ""
	}
	var info struct {
		ID string `json:"session_id"`
	}
	if json.Unmarshal(b, &info) != nil {
		return ""
	}
	return info.ID
}

// openDesk opens the whole desk in Rex and answers the window it made.
func openDesk(self, dir string) (string, error) {
	layout := deskLayout(self, dir)
	session := currentSession()
	var created struct {
		SessionID string   `json:"session_id"`
		ID        string   `json:"window_id"`
		Blocks    []string `json:"block_ids"`
		Windows   []struct {
			ID     string   `json:"window_id"`
			Blocks []string `json:"block_ids"`
		} `json:"initial_windows"`
	}
	if session == "" {
		b, err := rexCall("", "session.create", map[string]any{
			"label": "vau",
			"initial_windows": []any{map[string]any{
				"window_label": deskWindowLabel,
				"layout":       layout,
			}},
		})
		if err != nil {
			return "", errors.New("the desk needs rex: " + err.Error())
		}
		if err := json.Unmarshal(b, &created); err != nil {
			return "", err
		}
		if len(created.Windows) > 0 {
			created.ID, created.Blocks = created.Windows[0].ID, created.Windows[0].Blocks
		}
		session = created.SessionID
	} else {
		b, err := rexCall(session, "session.new_window", map[string]any{
			"window_label": deskWindowLabel,
			"layout":       layout,
		})
		if err != nil {
			return "", errors.New("cannot open the desk: " + err.Error())
		}
		if err := json.Unmarshal(b, &created); err != nil {
			return "", err
		}
	}
	if created.ID == "" {
		return "", errors.New("rex made no window")
	}
	// The desk is the middle column; it starts picked.
	if len(created.Blocks) == 3 {
		_, _ = rexCall(session, "session.focus_block", map[string]any{
			"session_id": session,
			"block_id":   created.Blocks[1],
		})
	}
	return fmt.Sprintf("the desk is open: %s (editor, desk, shell)", created.ID), nil
}

func launchMain(args []string) {
	if len(args) > 0 {
		exit(2, "usage: vau")
	}
	if !isTerminal(os.Stdin) || !isTerminal(os.Stdout) {
		exit(1, "vau: the desk needs a terminal")
	}
	self, err := os.Executable()
	if err != nil {
		exit(1, "vau:", err)
	}
	if real, err := filepath.EvalSymlinks(self); err == nil {
		self = real
	}
	dir, err := os.Getwd()
	if err != nil {
		dir = "."
	}
	line, err := openDesk(self, dir)
	if err != nil {
		exit(1, "vau:", err)
	}
	fmt.Println(line)
}
