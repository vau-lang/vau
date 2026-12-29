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
)

// Both wires, with a server as strict as the real ones: what a model sent must come back
// as it was, and a tool's answers must follow its calls.
func TestModelWires(t *testing.T) {
	const (
		reasoning = `"reasoning_content":"a \u00e9 < b"`
		thinking  = `{"type": "thinking", "thinking": "", "signature": "Eq+/=="}`
		call      = `{"type": "tool_use", "id": "t1", "name": "look", "input": {"b": [], "a": null, "n": 1.50}}`
	)
	var bodies []string
	var saw http.Header
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		body := string(raw)
		saw = r.Header
		if r.Method == "GET" {
			io.WriteString(w, `{"data":[{"id":"one"},{"id":"two/b"}]}`)
			return
		}
		bodies = append(bodies, body)
		if !json.Valid(raw) {
			t.Errorf("not JSON: %s", raw)
		}
		second := strings.Contains(body, "seen")
		switch r.URL.Path {
		case "/v1/chat/completions":
			if second && !strings.Contains(body, reasoning) {
				http.Error(w, "reasoning_content must be passed back", 400)
			} else if second {
				io.WriteString(w, `{"choices":[{"message":{"role":"assistant","content":"done","refusal":null}}]}`)
			} else {
				io.WriteString(w, `{"choices":[{"message":{"role":"assistant","content":null,`+reasoning+`,"annotations":[],"tool_calls":[{"id":"t1","type":"function","function":{"name":"look","arguments":"{\"x\":1}"}}]}}]}`)
			}
		case "/v1/messages":
			if second && !strings.Contains(body, "["+thinking+", "+call+"]") {
				http.Error(w, "thinking blocks cannot be modified", 400)
			} else if second {
				io.WriteString(w, `{"stop_reason":"end_turn","content":[{"type":"text","text":"do"},{"type":"text","text":"ne"}]}`)
			} else {
				io.WriteString(w, `{"stop_reason":"tool_use","content":[`+thinking+", "+call+`]}`)
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "vau"), 0o700)
	os.WriteFile(filepath.Join(dir, "vau", "models.vau"), []byte(fmt.Sprintf(`
	  ; a server of each kind, a key from a command, and a model that is only vau
	  ($define! echo ($lambda (messages tools) (list (string-append "echo " (cadr (list-ref messages (- (length messages) 1)))) ())))
	  (list (list "a" ($quote chat) "%[1]s/v1" "TEST_KEY" "one")
	        (list "b" ($quote messages) "%[1]s" (list "printf" "from-command\n") "one")
	        (list "none" ($quote chat) "%[1]s/v1" "NOT_SET" "one")
	        (list "mine" echo))`, srv.URL)), 0o600)
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("TEST_KEY", "k-a")
	t.Setenv("VAU_LLM_URL", "")
	t.Setenv("DEEPSEEK_API_KEY", "")
	t.Setenv("VAU_ROOT", "../..")
	ask := func(model, source string) string {
		t.Helper()
		t.Setenv("VAU_MODEL", model)
		src := filepath.Join(t.TempDir(), "x.vau")
		os.WriteFile(src, []byte(source), 0o666)
		c := vau(nil, src)
		var said strings.Builder
		c.Stdout, c.Stderr = &said, &said
		err := c.Run()
		out := said.String()
		if err != nil && !strings.Contains(out, "problem") {
			t.Fatalf("%v: %s", err, out)
		}
		return strings.TrimSpace(out)
	}
	const turn = `(cadr (vau-actor-say (make-vau-actor "be brief") "go" (list (llm-tool "look" "look at it" "{\"type\":\"object\"}"))
	  (list (cons "look" ($lambda (args) "seen \"it\"")))))`
	for model, key := range map[string]string{"a/one": "Bearer k-a", "b": "from-command"} {
		bodies = nil
		if got := ask(model, turn); got != `"done"` {
			t.Errorf("%s answered %s", model, got)
		}
		if got := saw.Get("Authorization") + saw.Get("X-Api-Key"); got != key || len(bodies) != 2 {
			t.Errorf("%s: key %q, %d requests", model, got, len(bodies))
		}
	}
	if !strings.Contains(bodies[len(bodies)-1], `seen \"it\"`) {
		t.Errorf("the tool's answer: %s", bodies)
	}
	if got := ask("mine", turn); got != `"echo go"` {
		t.Errorf("a model in vau answered %s", got)
	}
	// A conversation may go on with another model, which gets no one else's reasoning.
	bodies = nil
	both := `($define! ms (list (llm-user "go") (append (llm-assistant-calls "" (list (list "t1" "look" "{\"x\":1}"))) (list (list "a/one" "SECRET"))) (llm-tool-result "t1" "ok")))
	  (llm-chat-response ms ())`
	ask("b/one", both)
	if len(bodies) != 1 || strings.Contains(bodies[0], "SECRET") || !strings.Contains(bodies[0], `"input":{"x":1}`) {
		t.Errorf("to another model: %s", bodies)
	}
	for model, want := range map[string]string{"none": "NOT_SET is not set", "nobody/x": "no model is called nobody", "a": ""} {
		if got := ask(model, `(llm-prompt "hi")`); !strings.Contains(got, want) {
			t.Errorf("%s: %s", model, got)
		}
	}
	list := ask("a", `(map car (filter ($lambda ((#ignore where)) (not? (equal? where "x"))) (model-list)))`)
	for _, want := range []string{`"a/one"`, `"a/two/b"`, `"mine"`} {
		if !strings.Contains(list, want) {
			t.Errorf("the list %s has no %s", list, want)
		}
	}
	if strings.Contains(list, "none/") {
		t.Errorf("listed with no key: %s", list)
	}
}

func TestKeyGoesOnlyWhereItIsSafe(t *testing.T) {
	key := []Value{list(constStr("Authorization"), constStr("Bearer k"))}
	if _, err := llmAsk("http://example.invalid/v1", key, "{}"); err == nil || !strings.Contains(err.Error(), "without https") {
		t.Error(err)
	}
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { t.Error("followed a redirect") }))
	defer other.Close()
	srv := httptest.NewServer(http.RedirectHandler(other.URL, 307))
	defer srv.Close()
	if _, err := llmAsk(srv.URL, key, "{}"); err == nil || strings.Contains(err.Error(), "Bearer") {
		t.Error(err)
	}
}
