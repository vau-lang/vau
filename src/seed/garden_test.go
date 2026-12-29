package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// fixtureGarden is a small loopback MCP server over synthetic documents and
// blocks.  It speaks the contract the slice 1 read client uses and never
// touches a real Garden profile.
type fixtureGarden struct {
	token string
	docs  []gardenDoc
	// blocks by document id
	blocks map[string][]gardenBlock
	calls  []string
}

func newFixtureGarden(token string) *fixtureGarden {
	return &fixtureGarden{
		token: token,
		docs: []gardenDoc{
			{DocumentID: "doc-a", Title: "Alpha note", BlockCount: 2, UpdatedAt: "2026-01-01T00:00:00.000Z"},
			{DocumentID: "doc-b", Title: "Beta ledger", BlockCount: 1, UpdatedAt: "2026-01-01T00:00:00.000Z"},
		},
		blocks: map[string][]gardenBlock{
			"doc-a": {
				{Index: 0, BlockID: "blk-a1", BlockType: "heading", Content: "Alpha heading"},
				{Index: 1, BlockID: "blk-a2", BlockType: "paragraph", Content: "alpha paragraph text"},
			},
			"doc-b": {
				{Index: 0, BlockID: "blk-b1", BlockType: "paragraph", Content: "beta text"},
			},
		},
	}
}

func (f *fixtureGarden) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/mcp" || r.Method != http.MethodPost {
		http.Error(w, `{"ok":false,"error":"no such route"}`, http.StatusNotFound)
		return
	}
	if r.Header.Get("Authorization") != "Bearer "+f.token {
		http.Error(w, `{"ok":false,"error":"unauthorized"}`, http.StatusUnauthorized)
		return
	}
	var req struct {
		JSONRPC string          `json:"jsonrpc"`
		ID      json.RawMessage `json:"id"`
		Method  string          `json:"method"`
		Params  struct {
			Name      string         `json:"name"`
			Arguments map[string]any `json:"arguments"`
		} `json:"params"`
	}
	raw, _ := io.ReadAll(r.Body)
	if err := json.Unmarshal(raw, &req); err != nil || req.JSONRPC != "2.0" {
		io.WriteString(w, `{"jsonrpc":"2.0","id":null,"error":{"code":-32600,"message":"bad request"}}`)
		return
	}
	var result any
	var rpcErr *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	}
	switch req.Method {
	case "initialize":
		result = map[string]any{
			"protocolVersion": "2025-03-26",
			"serverInfo":      map[string]any{"name": "fixture-garden", "version": "0.0.1"},
			"capabilities":    map[string]any{"tools": map[string]any{}},
		}
	case "tools/list":
		names := []string{"get_workspace", "list_documents", "search_documents", "search_blocks",
			"query_blocks", "read_document", "read_blocks", "get_document_history", "list_graphs"}
		tools := make([]map[string]any, len(names))
		for i, n := range names {
			tools[i] = map[string]any{"name": n, "description": "fixture " + n, "inputSchema": map[string]any{"type": "object"}}
		}
		result = map[string]any{"tools": tools}
	case "tools/call":
		name := req.Params.Name
		f.calls = append(f.calls, name)
		args := req.Params.Arguments
		arg := func(k string) string {
			if v, ok := args[k].(string); ok {
				return v
			}
			return ""
		}
		switch name {
		case "list_graphs":
			result = map[string]any{"graphs": []map[string]any{{"graphId": "fixture", "title": "Fixture graph"}}}
		case "list_documents":
			result = map[string]any{"documents": f.docs, "count": len(f.docs), "total": len(f.docs), "nextCursor": nil}
		case "read_blocks":
			doc := arg("documentId")
			blocks := f.blocks[doc]
			if blockID := arg("blockId"); blockID != "" {
				var one []gardenBlock
				for _, b := range blocks {
					if b.BlockID == blockID {
						one = append(one, b)
					}
				}
				blocks = one
			}
			result = map[string]any{"graphId": "fixture", "documentId": doc, "blocks": blocks, "total": len(blocks), "count": len(blocks), "nextCursor": nil}
		case "search_documents":
			q := strings.ToLower(arg("query"))
			var hits []map[string]any
			for _, d := range f.docs {
				if strings.Contains(strings.ToLower(d.Title), q) {
					hits = append(hits, map[string]any{
						"documentId": d.DocumentID, "title": d.Title,
						"blockCount": d.BlockCount, "updatedAt": d.UpdatedAt,
					})
				}
			}
			result = map[string]any{"graphId": "fixture", "query": q, "results": hits, "total": len(hits)}
		case "search_blocks":
			q := strings.ToLower(arg("query"))
			var hits []map[string]any
			for _, d := range f.docs {
				for _, b := range f.blocks[d.DocumentID] {
					if strings.Contains(strings.ToLower(b.Content), q) {
						hits = append(hits, map[string]any{
							"documentId": d.DocumentID, "documentTitle": d.Title,
							"blockId": b.BlockID, "blockType": b.BlockType, "content": b.Content,
						})
					}
				}
			}
			result = map[string]any{"graphId": "fixture", "query": q, "results": hits, "total": len(hits)}
		case "read_document":
			doc := arg("documentId")
			var body []string
			title := ""
			for _, d := range f.docs {
				if d.DocumentID == doc {
					title = d.Title
				}
			}
			for _, b := range f.blocks[doc] {
				body = append(body, b.Content)
			}
			result = map[string]any{"graphId": "fixture", "documentId": doc, "title": title, "format": "markdown",
				"content": strings.Join(body, "\n\n"), "blockCount": len(body), "complete": true}
		case "query_blocks":
			doc := arg("documentId")
			text := strings.ToLower(arg("textContains"))
			var blocks []gardenBlock
			for _, b := range f.blocks[doc] {
				if text == "" || strings.Contains(strings.ToLower(b.Content), text) {
					blocks = append(blocks, b)
				}
			}
			result = map[string]any{"graphId": "fixture", "documentId": doc, "results": []map[string]any{
				{"queryIndex": 0, "count": len(blocks), "total": len(blocks), "blocks": blocks},
			}, "total": len(blocks)}
		case "get_workspace":
			result = map[string]any{"graphId": "fixture", "folders": []any{}, "documents": f.docs, "artifacts": []any{},
				"total": len(f.docs), "count": len(f.docs), "nextCursor": nil}
		case "get_document_history":
			result = map[string]any{"graphId": "fixture", "documentId": arg("documentId"), "snapshotCount": 0, "snapshots": []any{}}
		default:
			rpcErr = &struct {
				Code    int    `json:"code"`
				Message string `json:"message"`
			}{-32000, "unknown fixture tool " + name}
		}
	default:
		rpcErr = &struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		}{-32601, "method not found"}
	}
	reply := map[string]any{"jsonrpc": "2.0", "id": req.ID}
	if rpcErr != nil {
		reply["error"] = rpcErr
	} else if req.Method == "tools/call" {
		text, _ := json.Marshal(result)
		reply["result"] = map[string]any{
			"content":           []map[string]any{{"type": "text", "text": string(text)}},
			"structuredContent": result,
		}
	} else {
		reply["result"] = result
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(reply)
}

func writeFixtureProfile(t *testing.T, url, token string) string {
	t.Helper()
	dir := t.TempDir()
	manifest := map[string]string{"mcpUrl": url, "apiUrl": url, "token": token}
	b, _ := json.Marshal(manifest)
	if err := os.WriteFile(filepath.Join(dir, "loopback.json"), b, 0o600); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestGardenProfileMissingAndBroken(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("GARDEN_PROFILE_DIR", "")
	t.Setenv("GARDEN_GRAPH_ID", "")
	t.Setenv("VAU_JOURNAL", filepath.Join(home, "journal.jsonl"))
	// No profile on this machine is not a Garden mode: no rows, no error.
	if _, rows, problem := (&desk{}).gardenRows("", ""); len(rows) != 0 || problem != "" {
		t.Errorf("missing profile: %v %q", rows, problem)
	}
	// An explicit profile whose loopback is missing is loud.
	dir := t.TempDir()
	t.Setenv("GARDEN_PROFILE_DIR", dir)
	if _, rows, problem := (&desk{}).gardenRows("", ""); problem == "" || len(rows) == 0 || rows[0].kind != "why" {
		t.Errorf("missing loopback in explicit profile: %v %q", rows, problem)
	}
	// A token-less manifest names the file, never a token.
	if err := os.WriteFile(filepath.Join(dir, "loopback.json"), []byte(`{"mcpUrl":"http://127.0.0.1:1/mcp"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := loadGardenProfile(); err == nil || !strings.Contains(err.Error(), "needs mcpUrl and token") {
		t.Errorf("tokenless profile: %v", err)
	}
	if _, _, problem := (&desk{}).gardenRows("", ""); !strings.Contains(problem, "needs mcpUrl and token") {
		t.Errorf("tokenless profile rows: %q", problem)
	}
}

func TestGardenClientAndDeskRows(t *testing.T) {
	const token = "fixture-token-never-logged"
	f := newFixtureGarden(token)
	srv := httptest.NewServer(f)
	defer srv.Close()
	profile := writeFixtureProfile(t, srv.URL+"/mcp", token)
	t.Setenv("GARDEN_PROFILE_DIR", profile)
	t.Setenv("GARDEN_GRAPH_ID", "")
	t.Setenv("HOME", t.TempDir())
	t.Setenv("VAU_JOURNAL", filepath.Join(t.TempDir(), "journal.jsonl"))
	t.Setenv("PATH", t.TempDir()) // keep the desk's external sources quiet

	g, present, err := openGardenClient()
	if err != nil || !present {
		t.Fatalf("open: %v present=%v", err, present)
	}
	if g.graphID != "fixture" || g.protocol != "2025-03-26" {
		t.Errorf("graph %q protocol %q", g.graphID, g.protocol)
	}
	for _, name := range []string{"get_workspace", "list_documents", "search_documents", "search_blocks",
		"query_blocks", "read_document", "read_blocks", "get_document_history"} {
		if !g.tools[name] {
			t.Errorf("tools/list is missing %s", name)
		}
	}

	// The desk joins documents as place rows, six strings kept.
	d := &desk{session: "s1"}
	_, rows, problem := d.gardenRows("", "")
	if problem != "" || len(rows) != 2 {
		t.Fatalf("rows %v problem %q", rows, problem)
	}
	r0 := rows[0]
	if r0.kind != "place" || r0.id != "doc-a" || r0.title != "Alpha note" || r0.where != "fixture/doc-a" || r0.detail != "2 blocks" {
		t.Errorf("doc row %+v", r0)
	}
	if got := r0.value(); len(toSlice(got)) != 6 {
		t.Errorf("row value is not six strings: %v", got)
	}

	// Words narrow the lines, and the graph search reaches documents and blocks.
	d.g = g
	d.all = rows
	found := toSlice(d.fits("alpha"))
	if len(found) < 3 {
		t.Fatalf("fits alpha: %v", found)
	}
	first := rowOf(found[0])
	if first.kind != "place" || first.title != "Alpha note" {
		t.Errorf("first fit %+v", first)
	}
	sawBlock := false
	for _, v := range found {
		r := rowOf(v)
		if r.kind == "place" && r.id == "doc-a#blk-a2" && strings.Contains(r.title, "alpha paragraph") {
			sawBlock = true
		}
	}
	if !sawBlock {
		t.Errorf("search did not bring in block place rows: %v", found)
	}

	// The screen does not wait: nothing yet, then what the search found, once.
	lazy := &desk{session: "s1", g: g, searches: make(chan placesFound, 1)}
	if got := toSlice(lazy.fits("alpha")); len(got) != 1 {
		t.Errorf("before the search: %v", got)
	}
	lazy.seek()
	news := false
	for i := 0; i < 200 && !news; i++ {
		time.Sleep(10 * time.Millisecond)
		news = lazy.seek()
	}
	if got := toSlice(lazy.fits("alpha")); !news || len(got) < 3 || lazy.seek() || lazy.seeking {
		t.Errorf("after the search: news %v, %v", news, got)
	}

	// Enter opens a document: the desk lists its blocks as place rows.
	note, reload := d.openPlace(r0)
	if !strings.HasPrefix(note, "opened Alpha note — 2 blocks") || !reload {
		t.Errorf("open doc note %q reload %v", note, reload)
	}
	if d.place != "fixture/doc-a" || d.at != "fixture/doc-a" {
		t.Errorf("place %q at %q", d.place, d.at)
	}
	_, blockRows, problem := d.gardenRows(d.place, d.placeTitle)
	if problem != "" || len(blockRows) != 2 {
		t.Fatalf("block rows %v problem %q", blockRows, problem)
	}
	if blockRows[0].id != "doc-a#blk-a1" || blockRows[0].kind != "place" || blockRows[0].title != "Alpha heading" {
		t.Errorf("block row %+v", blockRows[0])
	}
	d.all = blockRows
	heading := toSlice(d.fits("heading"))
	if len(heading) == 0 || rowOf(heading[0]).title != "Alpha heading" {
		t.Errorf("block filter: %v", heading)
	}

	// Enter on a block remembers it as the current place and notes its text.
	note, reload = d.openPlace(blockRows[1])
	if reload || !strings.Contains(note, "alpha paragraph text") {
		t.Errorf("open block note %q reload %v", note, reload)
	}
	if d.at != "fixture/doc-a#blk-a2" {
		t.Errorf("at %q", d.at)
	}

	// read() joins the Garden rows for the desk without any live profile.
	d2 := &desk{session: "s1"}
	d2.read()
	sawPlace := false
	for _, r := range d2.all {
		if r.kind == "why" {
			t.Errorf("unexpected why row: %+v", r)
		}
		if r.kind == "place" && r.id == "doc-a" {
			sawPlace = true
		}
	}
	if !sawPlace {
		t.Errorf("read() did not join place rows: %v", d2.all)
	}

	// Errors never carry the token.
	badProfile := writeFixtureProfile(t, srv.URL+"/mcp", "wrong-token-secret")
	t.Setenv("GARDEN_PROFILE_DIR", badProfile)
	_, present, err = openGardenClient()
	if !present || err == nil {
		t.Fatalf("wrong token: present=%v err=%v", present, err)
	}
	if strings.Contains(err.Error(), "wrong-token-secret") {
		t.Errorf("error leaked token: %v", err)
	}
}

// TestGardenHeadlessGardend runs the live read handshake against a real
// headless gardend when one is built.  It is skipped otherwise, since the
// Rust engine is not built with vau.  Read-only: no graph or document writes.
func TestGardenHeadlessGardend(t *testing.T) {
	bin := os.Getenv("GARDEND_BIN")
	if bin == "" {
		bin = "/Users/v/archive/forks/gardend/src-tauri/target/release/examples/gardend"
	}
	if _, err := os.Stat(bin); err != nil {
		t.Skip("set GARDEND_BIN to a built headless gardend to run this")
	}
	dir := t.TempDir()
	const token = "headless-fixture-token"
	cmd := exec.Command(bin)
	cmd.Env = append(os.Environ(),
		"GARDEN_PROFILE_DIR="+dir,
		"GARDEN_LOOPBACK_HOST=127.0.0.1",
		"GARDEN_LOOPBACK_PORT=0",
		"GARDEN_LOOPBACK_TOKEN="+token,
		"RUST_LOG=error",
	)
	var out strings.Builder
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		cmd.Process.Kill()
		cmd.Wait()
	}()
	var profile gardenProfile
	deadline := time.Now().Add(45 * time.Second)
	for {
		b, err := os.ReadFile(filepath.Join(dir, "loopback.json"))
		if err == nil && json.Unmarshal(b, &profile) == nil && profile.MCPURL != "" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("gardend did not write loopback.json: %s", oneLine(out.String()))
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Setenv("GARDEN_PROFILE_DIR", dir)
	g, present, err := loadGardenProfile()
	if err != nil || !present {
		t.Fatalf("profile: %v present=%v", err, present)
	}
	client := &gardenClient{profile: g, http: &http.Client{Timeout: 5 * time.Second}, tools: map[string]bool{}}
	var init struct {
		ProtocolVersion string `json:"protocolVersion"`
	}
	if err := client.rpc("initialize", map[string]any{}, &init); err != nil {
		t.Fatal(err)
	}
	var list struct {
		Tools []struct {
			Name string `json:"name"`
		} `json:"tools"`
	}
	if err := client.rpc("tools/list", map[string]any{}, &list); err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	for _, tool := range list.Tools {
		names[tool.Name] = true
	}
	for _, name := range []string{"get_workspace", "list_documents", "search_documents", "search_blocks",
		"query_blocks", "read_document", "read_blocks", "get_document_history"} {
		if !names[name] {
			t.Errorf("headless gardend tools/list is missing %s (version %s)", name, init.ProtocolVersion)
		}
	}
}
