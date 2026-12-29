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

func TestLLMChatMockServer(t *testing.T) {
	var sawModel string
	var sawMessages [][2]string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.URL.Path != "/chat/completions" {
			t.Errorf("%s %s", r.Method, r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer test-key" {
			t.Errorf("authorization %q", got)
		}
		if got := r.Header.Get("Content-Type"); got != "application/json" {
			t.Errorf("content-type %q", got)
		}
		raw, _ := io.ReadAll(r.Body)
		var body struct {
			Model    string `json:"model"`
			Messages []struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"messages"`
		}
		if err := json.Unmarshal(raw, &body); err != nil {
			t.Errorf("body %q: %v", raw, err)
		}
		sawModel = body.Model
		for _, m := range body.Messages {
			sawMessages = append(sawMessages, [2]string{m.Role, m.Content})
		}
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"choices":[{"message":{"role":"assistant","content":"pong"}}]}`)
	}))
	defer srv.Close()

	src := filepath.Join(t.TempDir(), "ask.vau")
	if err := os.WriteFile(src, []byte(`($let ()
  ($define! reply (llm-chat (list (llm-system "be brief") (llm-user "hi"))))
  reply)`), 0o666); err != nil {
		t.Fatal(err)
	}
	t.Setenv("VAU_LLM_URL", srv.URL)
	t.Setenv("VAU_LLM_MODEL", "")
	t.Setenv("DEEPSEEK_API_KEY", "test-key")
	out, err := vau(nil, "--raw", src).Output()
	if err != nil {
		t.Fatal(err)
	}
	if string(out) != "pong" {
		t.Errorf("reply %q", out)
	}
	if sawModel != "deepseek-flash" {
		t.Errorf("default model %q", sawModel)
	}
	if fmt.Sprint(sawMessages) != "[[system be brief] [user hi]]" {
		t.Errorf("messages %v", sawMessages)
	}

	// VAU_LLM_MODEL overrides the default.
	sawModel, sawMessages = "", nil
	t.Setenv("VAU_LLM_MODEL", "custom-model")
	if out, err = vau(nil, "--raw", src).Output(); err != nil {
		t.Fatal(err)
	}
	if sawModel != "custom-model" || string(out) != "pong" {
		t.Errorf("override model %q reply %q", sawModel, out)
	}
}

func TestLLMPiPrimitive(t *testing.T) {
	dir := t.TempDir()
	argsFile := filepath.Join(dir, "args")
	fake := filepath.Join(dir, "vau")
	script := "#!/bin/sh\nprintf '%s\\n' \"$@\" > \"$VAU_PI_ARGS_FILE\"\nprintf 'pong\\n'\n"
	if err := os.WriteFile(fake, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(dir, "pi.vau")
	if err := os.WriteFile(src, []byte(`(pi-prompt "hello actor")`), 0o666); err != nil {
		t.Fatal(err)
	}
	t.Setenv("VAU_PI_BIN", fake)
	t.Setenv("VAU_PI_ARGS_FILE", argsFile)
	out, err := vau(nil, "--raw", src).Output()
	if err != nil {
		t.Fatal(err)
	}
	if string(out) != "pong" {
		t.Errorf("pi reply %q", out)
	}
	args, err := os.ReadFile(argsFile)
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(string(args)) != "-p\nhello actor" {
		t.Errorf("args %q", args)
	}
}
