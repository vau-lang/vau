package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// The host side of src/ext/llm.vau and models.vau, which know what is said to whom:
//
//	(%llm-host "env" NAME)                -> string, or #f when unset
//	(%llm-host "model")                   -> the model that is chosen, as PROVIDER/ID
//	(%llm-host "ask" URL HEADERS BODY)    -> the response body; HEADERS is ((name value) ...),
//	                                         and with no BODY it is a GET
//	(%llm-host "part" JSON PATH)          -> the text of a part, such as "choices/0/message",
//	                                         exactly as it stands there, or #f
//	(%llm-host "run" WORD ...)            -> what a command prints, for a key kept elsewhere
//	(%llm-host "pi" PROMPT)               -> pi actor output string
func defineLLM() {
	arity(1, "%llm-host", "shape: %llm-host", func(args []Value) Value {
		a := toSlice(args[0])
		word := func(i int) string {
			if i >= len(a) {
				fail("shape: %llm-host")
			}
			return text("%llm-host", a[i]).text
		}
		switch word(0) {
		case "env":
			if s := os.Getenv(word(1)); s != "" {
				return constStr(s)
			}
			return false
		case "model":
			return constStr(modelNow())
		case "ask":
			if len(a) != 4 {
				fail("shape: %llm-host ask")
			}
			reply, err := llmAsk(word(1), toSlice(a[2]), word(3))
			if err != nil {
				fail("llm: " + err.Error())
			}
			return constStr(reply)
		case "part":
			if s, ok := jsonPart(word(1), word(2)); ok {
				return constStr(s)
			}
			return false
		case "run":
			var words []string
			for i := 1; i < len(a); i++ {
				words = append(words, word(i))
			}
			out, err := exec.Command(words[0], words[1:]...).Output()
			if err != nil {
				fail("llm: " + filepath.Base(words[0]) + " gave no key: " + err.Error())
			}
			return constStr(strings.TrimSpace(string(out)))
		case "pi":
			out, err := piPrompt(word(1))
			if err != nil {
				fail("pi: " + err.Error())
			}
			return constStr(out)
		}
		return fail("shape: %llm-host " + word(0))
	})
}

// modelFile is where the choice of a model is kept.
func modelFile() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(first(os.Getenv("XDG_CONFIG_HOME"), filepath.Join(home, ".config")), "vau", "model")
}

// modelNow is the chosen model.  $VAU_LLM_URL is an older way to name a server.
func modelNow() string {
	if m := strings.TrimSpace(os.Getenv("VAU_MODEL")); m != "" {
		return m
	}
	if os.Getenv("VAU_LLM_URL") != "" {
		return "env/" + first(os.Getenv("VAU_LLM_MODEL"), "deepseek-flash")
	}
	b, _ := os.ReadFile(modelFile())
	return first(strings.TrimSpace(string(b)), "deepseek/"+first(os.Getenv("VAU_LLM_MODEL"), "deepseek-flash"))
}

// jsonPart walks down by names and places, and leaves what it finds as it is written.
func jsonPart(text, path string) (string, bool) {
	now := json.RawMessage(text)
	for _, step := range strings.Split(path, "/") {
		var in map[string]json.RawMessage
		var at []json.RawMessage
		if i, err := strconv.Atoi(step); err == nil && json.Unmarshal(now, &at) == nil {
			if i < 0 || i >= len(at) {
				return "", false
			}
			now = at[i]
		} else if json.Unmarshal(now, &in) == nil && in[step] != nil {
			now = in[step]
		} else {
			return "", false
		}
	}
	return string(now), true
}

func isLocal(host string) bool {
	return host == "localhost" || net.ParseIP(host).IsLoopback()
}

// llmAsk sends one request.  A local model may take minutes to answer.
func llmAsk(to string, headers []Value, body string) (string, error) {
	method, patience := "POST", 10*time.Minute
	if body == "" {
		method, patience = "GET", 4*time.Second
	}
	req, err := http.NewRequest(method, to, strings.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	for _, h := range headers {
		x := toSlice(h)
		req.Header.Set(str(x[0]), str(x[1]))
	}
	if req.URL.Scheme != "https" && !isLocal(req.URL.Hostname()) && len(headers) > 0 {
		return "", errors.New("a key is not sent to " + req.URL.Host + " without https")
	}
	reply, code, err := "", 0, error(nil)
	c := &http.Client{Timeout: patience, CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse // a key is for one place
	}}
	if resp, e := c.Do(req); e != nil {
		err = e
	} else {
		defer resp.Body.Close()
		b, e := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
		if reply, code, err = string(b), resp.StatusCode, e; err == nil && (code < 200 || code >= 300) {
			err = fmt.Errorf("HTTP %d: %s", code, previewText(reply, 400))
		}
	}
	if os.Getenv("VAU_GARDEN_DOOR") != "" && body != "" {
		model, _ := jsonPart(body, "model")
		outcome := fmt.Sprintf("HTTP %d", code)
		if err != nil {
			outcome = "error: " + err.Error()
		}
		recordCrossing("model", first(strings.Trim(model, `"`), "chat"), []byte(body), outcome)
	}
	return reply, err
}

// piPrompt runs vau-pi headless.  VAU_PI_BIN may name another
// wrapper (the tests use a local script there).
func piPrompt(prompt string) (string, error) {
	bin := os.Getenv("VAU_PI_BIN")
	if bin == "" {
		bin = "vau-pi"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, "-p", prompt)
	var out, errb strings.Builder
	cmd.Stdout, cmd.Stderr = &out, &errb
	err := cmd.Run()
	if ctx.Err() == context.DeadlineExceeded {
		return "", fmt.Errorf("timed out")
	}
	if err != nil {
		if msg := strings.TrimSpace(errb.String()); msg != "" {
			return "", fmt.Errorf("%v: %s", err, msg)
		}
		return "", err
	}
	return strings.TrimRight(out.String(), "\r\n"), nil
}
