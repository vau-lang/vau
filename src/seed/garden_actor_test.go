package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestGardenActorTurnThroughDoor runs one local Garden actor turn with a mock
// model: the actor reads its place context, calls a Garden read tool through
// %garden-host, answers, and the door journal records both Garden and model
// crossings.  Nothing is written to the graph.
func TestGardenActorTurnThroughDoor(t *testing.T) {
	const token = "actor-fixture-token"
	f := newFixtureGarden(token)
	gardenSrv := httptest.NewServer(f)
	defer gardenSrv.Close()
	profile := writeFixtureProfile(t, gardenSrv.URL+"/mcp", token)
	journal := filepath.Join(t.TempDir(), "journal.jsonl")
	t.Setenv("GARDEN_PROFILE_DIR", profile)
	t.Setenv("GARDEN_GRAPH_ID", "fixture")
	t.Setenv("VAU_JOURNAL", journal)
	t.Setenv("VAU_RUNS", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	t.Setenv("VAU_ROOT", "../..")
	t.Setenv("VAU_AS_MAIN", "1")

	calls := 0
	var requests []string
	modelSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		requests = append(requests, string(raw))
		calls++
		w.Header().Set("Content-Type", "application/json")
		if calls == 1 {
			io.WriteString(w, `{"choices":[{"message":{"role":"assistant","content":null,"tool_calls":[{"id":"g1","type":"function","function":{"name":"vau","arguments":"{\"source\":\"(garden-read \\\"doc-a\\\")\"}"}}]}}]}`)
			return
		}
		io.WriteString(w, `{"choices":[{"message":{"role":"assistant","content":"Alpha note read ok"}}]}`)
	}))
	defer modelSrv.Close()
	t.Setenv("VAU_LLM_URL", modelSrv.URL)
	t.Setenv("DEEPSEEK_API_KEY", "test-key")
	t.Setenv("VAU_LLM_MODEL", "test-model")

	h := &treesHost{}
	if e := attempt(func() { h.w = loadAll(findRoot()); h.env = h.w.child(h.w.ground) }); e != nil {
		t.Fatal(e.msg)
	}
	h.eval(`($define! view (desk-surface (make-desk "d" "copy")))`)
	d := &deskSeat{
		desk: &desk{dir: t.TempDir(), at: "fixture/doc-a", place: "fixture/doc-a", placeTitle: "Alpha note"},
		h:    h, get: "(surface-state view)",
	}
	d.set = func(change string) string {
		name, rest, _ := strings.Cut(change, " ")
		return "(desk-surface (" + name + " (surface-state view) " + rest + "))"
	}
	if note := d.ask("what is here?"); note != "" {
		t.Fatal(note)
	}
	for end := time.Now().Add(30 * time.Second); d.actor != nil && d.actor.waiting && time.Now().Before(end); {
		time.Sleep(20 * time.Millisecond)
		d.hear()
	}
	if d.actorWaiting {
		t.Fatalf("actor never answered; talk %v", d.talk)
	}
	if len(d.talk) < 2 || d.talk[0].title != "what is here?" || d.talk[1].title != "Alpha note read ok" {
		t.Fatalf("talk %v", d.talk)
	}

	if calls != 2 || len(requests) != 2 {
		t.Fatalf("model calls %d", calls)
	}
	first := requests[0]
	for _, want := range []string{"The current place is fixture/doc-a", "Alpha heading", "alpha paragraph text",
		"garden-read", "garden-search", "garden-blocks", "garden-query"} {
		if !strings.Contains(first, want) {
			t.Errorf("first model request missing %q: %s", want, first)
		}
	}
	second := requests[1]
	if !strings.Contains(second, `"role":"tool"`) || !strings.Contains(second, "Alpha heading") {
		t.Errorf("second model request missing tool result: %s", second)
	}

	// The journal records the Garden tool reads and the two model calls.
	recs := recentCrossings(50)
	sawGarden, sawModel := false, 0
	for _, c := range recs {
		switch c.Kind {
		case "garden":
			if c.Target == "read_document" {
				sawGarden = true
			}
			if strings.Contains(c.Outcome, token) {
				t.Errorf("receipt leaked token: %+v", c)
			}
		case "model":
			sawModel++
			if c.Target != "test-model" {
				t.Errorf("model receipt target %q", c.Target)
			}
		}
	}
	if !sawGarden || sawModel != 2 {
		t.Errorf("receipts garden=%v model=%d: %v", sawGarden, sawModel, recs)
	}
	if b, err := os.ReadFile(journal); err != nil || strings.Contains(string(b), token) {
		t.Errorf("journal %v token-free", err)
	}

	// The actor row and the inspection chat show the conversation and receipts.
	rows := toSlice(d.fits(""))
	foundActor := false
	for _, v := range rows {
		r := rowOf(v)
		if r.kind == "actor" && r.id == "vau-actor" {
			foundActor = true
			if r.title != "vau actor" || !strings.Contains(r.detail, "what is here") {
				t.Errorf("actor row %+v", r)
			}
		}
	}
	if !foundActor {
		t.Errorf("fits has no vau actor row: %v", rows)
	}
	shown := inspected(d.inspectRows(deskRow{kind: "actor", id: "vau-actor", title: "vau actor"}, ""))
	for _, want := range []string{"vau actor chat", "what is here?", "Alpha note read ok", "receipts", "read_document", "model"} {
		if !strings.Contains(shown, want) {
			t.Errorf("chat inspection missing %q:\n%s", want, shown)
		}
	}
}
