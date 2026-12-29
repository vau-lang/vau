package main

import (
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

func inspected(rows []deskRow) string {
	var parts []string
	for _, r := range rows {
		parts = append(parts, r.mark+r.title)
	}
	return strings.Join(parts, "\n")
}

func TestInspectShowsGuidePlaceAndChat(t *testing.T) {
	const token = "inspect-token"
	f := newFixtureGarden(token)
	srv := httptest.NewServer(f)
	defer srv.Close()
	profile := writeFixtureProfile(t, srv.URL+"/mcp", token)
	t.Setenv("GARDEN_PROFILE_DIR", profile)
	t.Setenv("GARDEN_GRAPH_ID", "")
	t.Setenv("HOME", t.TempDir())
	t.Setenv("VAU_JOURNAL", filepath.Join(t.TempDir(), "journal.jsonl"))
	g, present, err := openGardenClient()
	if err != nil || !present {
		t.Fatalf("open: %v", err)
	}

	d := &deskSeat{desk: &desk{session: "s1", g: g}}
	guide := inspected(d.inspectRows(deskRow{}, ""))
	for _, want := range []string{"apacheta", "switch lens", "graph fixture"} {
		if !strings.Contains(guide, want) {
			t.Errorf("guide missing %q:\n%s", want, guide)
		}
	}

	doc := placeDocRow("fixture", gardenDoc{DocumentID: "doc-a", Title: "Alpha note", BlockCount: 2})
	shown := inspected(d.inspectRows(doc, ""))
	for _, want := range []string{"document", "Alpha note", "Alpha heading", "alpha paragraph text"} {
		if !strings.Contains(shown, want) {
			t.Errorf("document inspect missing %q:\n%s", want, shown)
		}
	}

	block := placeBlockRow("fixture", "doc-a", "Alpha note", gardenBlock{BlockID: "blk-a2", BlockType: "paragraph", Content: "alpha paragraph text"})
	shown = inspected(d.inspectRows(block, ""))
	for _, want := range []string{"block", "blk-a2", "alpha paragraph text"} {
		if !strings.Contains(shown, want) {
			t.Errorf("block inspect missing %q:\n%s", want, shown)
		}
	}

	// The actor chat stands beside the list when a talk row is picked.
	d.talk = talkRows("what now", "answer here")
	shown = inspected(d.inspectRows(deskRow{kind: "line", title: "what now"}, ""))
	for _, want := range []string{"vau actor chat", "what now", "answer here"} {
		if !strings.Contains(shown, want) {
			t.Errorf("chat inspect missing %q:\n%s", want, shown)
		}
	}
}
