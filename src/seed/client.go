package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

// Clients of the shared session: vau eval, vau entry, vau status, and the
// editor and locus apps.

const requestTimeout = 2 * time.Minute

func reachable(socket string) bool {
	c, err := net.DialTimeout("unix", socket, 400*time.Millisecond)
	if err == nil {
		c.Close()
	}
	return err == nil
}

// request sends one line and waits for its answer.
func request(socket string, q map[string]any) (r sessionReply, err error) {
	c, err := net.Dial("unix", socket)
	if err != nil {
		return r, fmt.Errorf("vau session: %w", err)
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(requestTimeout))
	q["id"] = 1
	line, _ := json.Marshal(q)
	c.Write(append(line, '\n'))
	answer, err := bufio.NewReader(c).ReadBytes('\n')
	if errors.Is(err, os.ErrDeadlineExceeded) {
		return r, errors.New("vau session: no answer")
	}
	if err != nil {
		return r, errors.New("vau session closed")
	}
	return r, json.Unmarshal(answer, &r)
}

func (r sessionReply) err() error {
	if r.OK {
		return nil
	}
	if r.Detail != "" {
		return errors.New(r.Problem + " " + r.Detail)
	}
	return errors.New(r.Problem)
}

// selfPath is this program itself, and not the link apacheta to it, which would take
// the words of another command as its own.
func selfPath() (string, error) {
	self, err := os.Executable()
	if err != nil {
		return "", err
	}
	if real, err := filepath.EvalSymlinks(self); err == nil {
		self = real
	}
	return self, nil
}

// ensureSession starts a session when none is running.
func ensureSession(socket string) error {
	if reachable(socket) {
		return nil
	}
	self, err := selfPath()
	if err != nil {
		return err
	}
	os.MkdirAll(filepath.Dir(socket), 0o755)
	logPath := filepath.Join(filepath.Dir(socket), "session.log")
	log, err := os.OpenFile(logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	defer log.Close()
	server := exec.Command(self, "serve", "--socket", socket)
	server.Dir = findRoot()
	server.Env = append(os.Environ(), "VAU_ROOT="+server.Dir)
	server.Stdout, server.Stderr = log, log
	server.SysProcAttr = &syscall.SysProcAttr{Setsid: true} // it outlives this program
	if err := server.Start(); err != nil {
		return err
	}
	ended := make(chan error, 1)
	go func() { ended <- server.Wait() }()
	for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); {
		if reachable(socket) {
			return nil
		}
		select {
		case err := <-ended:
			if err != nil {
				return errors.New("vau session did not start; see " + logPath)
			}
		case <-time.After(50 * time.Millisecond):
		}
	}
	return errors.New("vau session did not start; see " + logPath)
}

// plainOutput shows a string result as its text.
func plainOutput(s string) string {
	if strings.HasPrefix(s, `"`) {
		var v Value
		if attempt(func() { v = readAll(s)[0] }) == nil {
			return v.(*Str).text
		}
	}
	return s
}

func report(r sessionReply) bool {
	if err := r.err(); err != nil {
		fmt.Println("!", err)
		return false
	}
	if r.Output != "" {
		fmt.Println(plainOutput(r.Output))
	}
	return true
}

func mustSession() string {
	socket := defaultSocket()
	if err := ensureSession(socket); err != nil {
		exit(1, "vau:", err)
	}
	return socket
}

func evalMain(args []string) {
	source := strings.Join(args, " ")
	if source == "" && !isTerminal(os.Stdin) {
		b, _ := io.ReadAll(os.Stdin)
		source = string(b)
	}
	if strings.TrimSpace(source) == "" {
		exit(2, "usage: vau eval SOURCE")
	}
	r, err := request(mustSession(), map[string]any{"source": source})
	if err != nil {
		exit(1, "!", err)
	}
	if !report(r) {
		os.Exit(1)
	}
}

func statusMain() {
	socket := defaultSocket()
	r, err := request(socket, map[string]any{"op": "ping"})
	if err != nil || r.UptimeMs == nil {
		exit(1, "no session at", socket)
	}
	fmt.Printf("session %d up %ds (%s)\n", r.Pid, *r.UptimeMs/1000, socket)
}

func resetMain() {
	r, err := request(defaultSocket(), map[string]any{"op": "reset"})
	if err != nil {
		exit(1, "!", err)
	}
	if !report(r) {
		os.Exit(1)
	}
}

// entryMain is a prompt on the shared session.
func entryMain() {
	socket := mustSession()
	ask := func(line string) {
		if strings.TrimSpace(line) == "" {
			return
		}
		r, err := request(socket, map[string]any{"source": line})
		if err != nil {
			fmt.Println("!", err)
			return
		}
		report(r)
	}
	if !isTerminal(os.Stdin) {
		in := bufio.NewScanner(os.Stdin)
		in.Buffer(nil, 1<<24)
		for in.Scan() {
			ask(in.Text())
		}
		return
	}
	restore := rawMode()
	keys := readKeys()
	var history []string
	for {
		line, ok := editLine("vau> ", keys, history)
		os.Stdout.WriteString("\r\n")
		if !ok {
			restore()
			return
		}
		if strings.TrimSpace(line) != "" {
			history = append(history, line)
		}
		restore()
		ask(line)
		restore = rawMode()
	}
}

// editLine reads one line, with arrows, history, and the usual control keys.
func editLine(prompt string, keys <-chan string, history []string) (string, bool) {
	var line []rune
	at, past := 0, len(history)
	recall := func(to int) {
		if to < 0 || to > len(history) {
			return
		}
		past, line = to, nil
		if to < len(history) {
			line = []rune(history[to])
		}
		at = len(line)
	}
	for {
		cols, _ := screenSize()
		// Show the part of a long line around the cursor.
		room := max(8, cols-len(prompt)-1)
		from := max(0, at-room)
		shown := line[from:min(len(line), from+room)]
		fmt.Printf("\r\x1b[K%s%s\x1b[%dG", prompt, string(shown), len(prompt)+at-from+1)
		switch key := <-keys; key {
		case "enter":
			return string(line), true
		case "quit":
			return "", false
		case "ctrl-d":
			if len(line) == 0 {
				return "", false
			}
			if at < len(line) {
				line = append(line[:at], line[at+1:]...)
			}
		case "backspace":
			if at > 0 {
				line = append(line[:at-1], line[at:]...)
				at--
			}
		case "left":
			at = max(0, at-1)
		case "right":
			at = min(len(line), at+1)
		case "home", "ctrl-a":
			at = 0
		case "end", "ctrl-e":
			at = len(line)
		case "ctrl-u":
			line, at = line[at:], 0
		case "ctrl-k":
			line = line[:at]
		case "up":
			recall(past - 1)
		case "down":
			recall(past + 1)
		default:
			if r := []rune(key); len(r) == 1 {
				line = append(line[:at:at], append(r, line[at:]...)...)
				at++
			}
		}
	}
}
