package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestVauActorUsesTool(t *testing.T) {
	calls := 0
	var first, second map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		if err := json.Unmarshal(raw, &body); err != nil {
			t.Errorf("body %q: %v", raw, err)
		}
		calls++
		w.Header().Set("Content-Type", "application/json")
		if calls == 1 {
			first = body
			io.WriteString(w, `{"choices":[{"message":{"role":"assistant","content":null,"tool_calls":[{"id":"c1","type":"function","function":{"name":"lookup","arguments":"{\"name\":\"x\"}"}}]}}]}`)
			return
		}
		second = body
		io.WriteString(w, `{"choices":[{"message":{"role":"assistant","content":"got value of x"}}]}`)
	}))
	defer srv.Close()

	src := filepath.Join(t.TempDir(), "actor.vau")
	script := `($let ()
  ($define! tools
    (list (llm-tool "lookup" "answer a value"
            "{\"type\":\"object\",\"properties\":{\"name\":{\"type\":\"string\"}}}")))
  ($define! handlers
    (list (cons "lookup"
            ($lambda (args)
              (string-append "value of " (cdr (assoc "name" args)))))))
  ($define! a0 (make-vau-actor "be brief" "test-model"))
  ($define! turned (vau-actor-say a0 "find x" tools handlers))
  (cadr turned))`
	if err := os.WriteFile(src, []byte(script), 0o666); err != nil {
		t.Fatal(err)
	}
	t.Setenv("VAU_LLM_URL", srv.URL)
	t.Setenv("DEEPSEEK_API_KEY", "test-key")
	out, err := vau(nil, "--raw", src).Output()
	if err != nil {
		t.Fatal(err)
	}
	if string(out) != "got value of x" {
		t.Errorf("reply %q", out)
	}
	if calls != 2 {
		t.Errorf("calls %d", calls)
	}
	if first["model"] != "test-model" {
		t.Errorf("model %v", first["model"])
	}
	tools, _ := first["tools"].([]any)
	if len(tools) != 1 {
		t.Errorf("tools %v", first["tools"])
	}
	messages, _ := second["messages"].([]any)
	if len(messages) != 4 {
		t.Errorf("second messages %v", messages)
	}
	if last, _ := messages[len(messages)-1].(map[string]any); last["role"] != "tool" ||
		last["content"] != "value of x" || last["tool_call_id"] != "c1" {
		t.Errorf("last message %v", messages[len(messages)-1])
	}
}

func TestDeskAskActor(t *testing.T) {
	sent := ""
	var counts []int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body struct {
			Messages []map[string]any `json:"messages"`
		}
		if err := json.Unmarshal(raw, &body); err != nil {
			t.Errorf("body %q: %v", raw, err)
		}
		sent += string(raw)
		counts = append(counts, len(body.Messages))
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"choices":[{"message":{"role":"assistant","content":"pong"}}]}`)
	}))
	defer srv.Close()
	t.Setenv("VAU_LLM_URL", srv.URL)
	t.Setenv("DEEPSEEK_API_KEY", "test-key")
	t.Setenv("VAU_ROOT", "../..")
	t.Setenv("VAU_AS_MAIN", "1") // the actor's vau is this program
	t.Setenv("VAU_RUNS", t.TempDir())
	h := &treesHost{}
	if e := attempt(func() { h.w = loadAll(findRoot()); h.env = h.w.child(h.w.ground) }); e != nil {
		t.Fatal(e.msg)
	}
	h.eval(`($define! view (desk-surface (make-desk "d" "copy")))`)
	d := &deskSeat{desk: &desk{dir: t.TempDir()}, h: h, get: "(surface-state view)"}
	d.set = func(change string) string {
		name, rest, _ := strings.Cut(change, " ")
		return "(desk-surface (" + name + " (surface-state view) " + rest + "))"
	}
	ask := func(q string) {
		if note := d.ask(q); note != "" {
			t.Fatal(note)
		}
		// The desk goes on, with a row that says it waits, and takes one question at a time.
		if len(d.talk) < 2 || d.talk[1].title != "…" || d.ask("too soon") == "" {
			t.Errorf("while waiting: %v", d.talk)
		}
		for end := time.Now().Add(30 * time.Second); d.actor != nil && d.actor.waiting && time.Now().Before(end); {
			time.Sleep(20 * time.Millisecond)
			d.hear()
		}
	}
	ask("hi")
	if len(d.talk) != 2 || d.talk[0].title != "hi" || d.talk[1].title != "pong" {
		t.Errorf("talk %v", d.talk)
	}
	ask("again")
	if fmt.Sprint(counts) != "[2 4]" || len(d.talk) != 4 || d.talk[0].title != "again" {
		t.Errorf("counts %v, talk %v", counts, d.talk)
	}
	// Nothing of where the person is goes with it.
	if home, _ := os.UserHomeDir(); strings.Contains(sent, home) || strings.Contains(sent, d.dir) {
		t.Errorf("sent %q", sent)
	}
	srv.Close()
	ask("anyone?")
	if d.actor != nil || !strings.HasPrefix(d.talk[1].title, "no answer") {
		t.Errorf("after a failure: %v", d.talk[:2])
	}
}
