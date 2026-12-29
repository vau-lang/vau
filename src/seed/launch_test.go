package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDeskLayout(t *testing.T) {
	b, err := json.Marshal(deskLayout("/x/vau", "/work"))
	if err != nil {
		t.Fatal(err)
	}
	var root struct {
		Split struct {
			Direction string         `json:"direction"`
			Ratio     float64        `json:"ratio"`
			Before    map[string]any `json:"before"`
			After     struct {
				Split struct {
					Direction string         `json:"direction"`
					Ratio     float64        `json:"ratio"`
					Before    map[string]any `json:"before"`
					After     map[string]any `json:"after"`
				} `json:"split"`
			} `json:"after"`
		} `json:"split"`
	}
	if err := json.Unmarshal(b, &root); err != nil {
		t.Fatal(err)
	}
	block := func(node map[string]any) [3]string {
		blk := node["block"].(map[string]any)
		opts := blk["options"].(map[string]any)
		cmd := opts["command"].([]any)
		parts := make([]string, len(cmd))
		for i, x := range cmd {
			parts[i], _ = x.(string)
		}
		return [3]string{blk["label"].(string), strings.Join(parts, " "), opts["cwd"].(string)}
	}
	want := [][3]string{
		{"vau editor", "/x/vau editor --actors", "/work"},
		{"vau desk", "/x/vau desk", "/work"},
		{"vau shell", "/x/vau entry", "/work"},
	}
	got := [][3]string{
		block(root.Split.Before),
		block(root.Split.After.Split.Before),
		block(root.Split.After.Split.After),
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("column %d: got %q, want %q", i, got[i], want[i])
		}
	}
	if root.Split.Direction != "horizontal" || root.Split.After.Split.Direction != "horizontal" {
		t.Errorf("columns are not horizontal: %+v", root.Split)
	}
	if root.Split.Ratio != 1.0/3.0 || root.Split.After.Split.Ratio != 0.5 {
		t.Errorf("ratios: %v %v", root.Split.Ratio, root.Split.After.Split.Ratio)
	}
}

func TestOpenDesk(t *testing.T) {
	dir := t.TempDir()
	log := filepath.Join(dir, "rex.log")
	script := filepath.Join(dir, "rex")
	body := `#!/bin/sh
echo "$*" >> "$LOG"
if [ "$1" = "session" ] && [ "$2" = "inspect" ]; then
  printf '{"session_id":"session:s1"}'
  exit 0
fi
if [ "$1" = "api" ] && [ "$5" = "session.new_window" ]; then
  cat > "$LOG.body"
  printf '{"window_id":"window:w1","block_ids":["block:e","block:d","block:s"],"revision":1}'
  exit 0
fi
if [ "$1" = "api" ] && [ "$5" = "session.focus_block" ]; then
  cat > "$LOG.focus"
  printf '{}'
  exit 0
fi
echo "unexpected rex call: $*" >&2
exit 1
`
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("REX_BIN", script)
	t.Setenv("REX_BLOCK", "block:b1")
	t.Setenv("LOG", log)
	line, err := openDesk("/x/vau", "/work")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(line, "window:w1") {
		t.Errorf("line: %q", line)
	}
	calls, _ := os.ReadFile(log)
	if !strings.Contains(string(calls), "api call -s session:s1 session.new_window -") {
		t.Errorf("calls: %q", string(calls))
	}
	win, _ := os.ReadFile(log + ".body")
	var sent struct {
		Label  string         `json:"window_label"`
		Layout map[string]any `json:"layout"`
	}
	if err := json.Unmarshal(win, &sent); err != nil {
		t.Fatalf("body %q: %v", string(win), err)
	}
	if sent.Label != deskWindowLabel || sent.Layout["split"] == nil {
		t.Errorf("sent: %+v", sent)
	}
	focus, _ := os.ReadFile(log + ".focus")
	if !strings.Contains(string(focus), `"block:d"`) {
		t.Errorf("focus: %q", string(focus))
	}
}
