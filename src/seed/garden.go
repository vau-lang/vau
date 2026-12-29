package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// The local Garden loopback.  A Garden mode is implicit: when a profile's
// loopback.json is present ($GARDEN_PROFILE_DIR, else ~/sophia) the desk joins
// the graph's documents and blocks as `place` rows and the Garden actor reads
// through %garden-host.  Reads only.  The token is sent as a Bearer header and never logged, stored in
// a row, or put in an error.

type gardenProfile struct {
	Dir    string
	APIURL string `json:"apiUrl"`
	MCPURL string `json:"mcpUrl"`
	Token  string `json:"token"`
}

// gardenProfilePath answers where the loopback file is, and whether a Garden
// profile is configured at all.  An explicit GARDEN_PROFILE_DIR is always
// active, so a missing or broken manifest there is loud, not silent.
func gardenProfilePath() (path string, active bool) {
	if dir := strings.TrimSpace(os.Getenv("GARDEN_PROFILE_DIR")); dir != "" {
		return filepath.Join(dir, "loopback.json"), true
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", false
	}
	path = filepath.Join(home, "sophia", "loopback.json")
	if _, err := os.Stat(path); err == nil {
		return path, true
	}
	return path, false
}

func loadGardenProfile() (gardenProfile, bool, error) {
	path, active := gardenProfilePath()
	if !active {
		return gardenProfile{}, false, nil
	}
	b, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return gardenProfile{}, true, fmt.Errorf("garden: no loopback.json in %s", filepath.Dir(path))
		}
		return gardenProfile{}, true, fmt.Errorf("garden: cannot read %s", path)
	}
	var p gardenProfile
	if err := json.Unmarshal(b, &p); err != nil {
		return gardenProfile{}, true, fmt.Errorf("garden: loopback.json is not valid JSON")
	}
	p.Dir = filepath.Dir(path)
	if strings.TrimSpace(p.MCPURL) == "" || strings.TrimSpace(p.Token) == "" {
		return gardenProfile{}, true, fmt.Errorf("garden: loopback.json needs mcpUrl and token")
	}
	return p, true, nil
}

type gardenClient struct {
	profile    gardenProfile
	http       *http.Client
	nextID     int
	graphID    string
	graphTitle string
	protocol   string
	tools      map[string]bool
}

type gardenDoc struct {
	DocumentID string `json:"documentId"`
	Title      string `json:"title"`
	BlockCount int    `json:"blockCount"`
	UpdatedAt  string `json:"updatedAt"`
}

type gardenBlock struct {
	Index     int    `json:"index"`
	BlockID   string `json:"blockId"`
	BlockType string `json:"blockType"`
	Content   string `json:"content"`
}

type gardenGraph struct {
	GraphID string `json:"graphId"`
	Title   string `json:"title"`
}

// openGardenClient connects to the profile's loopback: initialize, tools/list,
// and the graph id (GARDEN_GRAPH_ID overrides discovery).  present is false
// when there is no Garden profile on this machine, which is not an error.
func openGardenClient() (g *gardenClient, present bool, err error) {
	p, active, err := loadGardenProfile()
	if !active {
		return nil, false, err
	}
	if err != nil {
		return nil, true, err
	}
	g = &gardenClient{profile: p, http: &http.Client{Timeout: 5 * time.Second}, tools: map[string]bool{}}
	var init struct {
		ProtocolVersion string `json:"protocolVersion"`
	}
	if err := g.rpc("initialize", map[string]any{}, &init); err != nil {
		return nil, true, err
	}
	g.protocol = init.ProtocolVersion
	var list struct {
		Tools []struct {
			Name string `json:"name"`
		} `json:"tools"`
	}
	if err := g.rpc("tools/list", map[string]any{}, &list); err != nil {
		return nil, true, err
	}
	for _, t := range list.Tools {
		g.tools[t.Name] = true
	}
	if id := strings.TrimSpace(os.Getenv("GARDEN_GRAPH_ID")); id != "" {
		g.graphID = id
		return g, true, nil
	}
	raw, err := g.callToolRaw("list_graphs", map[string]any{})
	if err != nil {
		return nil, true, err
	}
	var graphs struct {
		Graphs []gardenGraph `json:"graphs"`
	}
	if err := json.Unmarshal(raw, &graphs); err != nil {
		return nil, true, fmt.Errorf("garden: list_graphs result: %v", err)
	}
	for _, gr := range graphs.Graphs {
		if gr.GraphID == "local" {
			g.graphID, g.graphTitle = gr.GraphID, gr.Title
			break
		}
	}
	if g.graphID == "" && len(graphs.Graphs) > 0 {
		g.graphID, g.graphTitle = graphs.Graphs[0].GraphID, graphs.Graphs[0].Title
	}
	if g.graphID == "" {
		return nil, true, fmt.Errorf("garden: the profile has no graph")
	}
	return g, true, nil
}

// rpc sends one JSON-RPC 2.0 call to POST /mcp with the loopback Bearer token.
// Errors name the method and HTTP status, never the token or the request.
func (g *gardenClient) rpc(method string, params any, out any) error {
	g.nextID++
	payload, err := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      g.nextID,
		"method":  method,
		"params":  params,
	})
	if err != nil {
		return fmt.Errorf("garden: %s: %v", method, err)
	}
	req, err := http.NewRequest("POST", g.profile.MCPURL, bytes.NewReader(payload))
	if err != nil {
		return fmt.Errorf("garden: %s: %v", method, err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+g.profile.Token)
	resp, err := g.http.Do(req)
	if err != nil {
		return fmt.Errorf("garden: %s: %v", method, err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return fmt.Errorf("garden: %s: %v", method, err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("garden: %s: HTTP %d", method, resp.StatusCode)
	}
	var env struct {
		Result json.RawMessage `json:"result"`
		Error  *struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(body, &env); err != nil {
		return fmt.Errorf("garden: %s: bad JSON-RPC reply", method)
	}
	if env.Error != nil {
		return fmt.Errorf("garden: %s: %s (%d)", method, env.Error.Message, env.Error.Code)
	}
	if out != nil {
		if err := json.Unmarshal(env.Result, out); err != nil {
			return fmt.Errorf("garden: %s result: %v", method, err)
		}
	}
	return nil
}

// A crossing is one recorded pass through the door: a Garden tool read or a
// model call.  The journal is an append-only JSONL file outside the repo; it
// holds a digest of the arguments, never the token or full prompt text.
type crossing struct {
	At         string `json:"at"`
	Kind       string `json:"kind"`
	Target     string `json:"target"`
	ArgsDigest string `json:"argsDigest"`
	Outcome    string `json:"outcome"`
}

func journalPath() string {
	if p := strings.TrimSpace(os.Getenv("VAU_JOURNAL")); p != "" {
		return p
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".pi", "vau", "journal.jsonl")
}

func digestBytes(b []byte) string {
	sum := sha256.Sum256(b)
	return fmt.Sprintf("%x", sum)[:16]
}

func recordCrossing(kind, target string, args []byte, outcome string) {
	path := journalPath()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return
	}
	line, err := json.Marshal(crossing{
		At: time.Now().UTC().Format(time.RFC3339Nano), Kind: kind, Target: target,
		ArgsDigest: digestBytes(args), Outcome: oneLine(outcome),
	})
	if err != nil {
		return
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	f.Write(append(line, '\n'))
}

func recentCrossings(limit int) []crossing {
	b, err := os.ReadFile(journalPath())
	if err != nil {
		return nil
	}
	var all []crossing
	for _, line := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var c crossing
		if json.Unmarshal([]byte(line), &c) == nil && c.Kind != "" {
			all = append(all, c)
		}
	}
	if len(all) > limit {
		all = all[len(all)-limit:]
	}
	return all
}

// callToolRaw calls a tool and answers its shaped value as JSON.  Every call
// is one recorded crossing through the door.
func (g *gardenClient) callToolRaw(name string, args map[string]any) (raw json.RawMessage, err error) {
	argsJSON, _ := json.Marshal(args)
	defer func() {
		outcome := "ok"
		if err != nil {
			outcome = err.Error()
		}
		recordCrossing("garden", name, argsJSON, outcome)
	}()
	var res struct {
		StructuredContent json.RawMessage `json:"structuredContent"`
		Content           []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
	}
	if err = g.rpc("tools/call", map[string]any{"name": name, "arguments": args}, &res); err != nil {
		return nil, err
	}
	raw = res.StructuredContent
	if len(raw) == 0 || string(raw) == "null" {
		for _, c := range res.Content {
			if c.Type == "text" && strings.TrimSpace(c.Text) != "" {
				raw = json.RawMessage(c.Text)
				break
			}
		}
	}
	if len(raw) == 0 || string(raw) == "null" {
		return nil, fmt.Errorf("garden: %s returned no result", name)
	}
	return raw, nil
}

func (g *gardenClient) callTool(name string, args map[string]any, out any) error {
	raw, err := g.callToolRaw(name, args)
	if err != nil {
		return err
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return fmt.Errorf("garden: %s result: %v", name, err)
	}
	return nil
}

func (g *gardenClient) listDocuments(limit int) ([]gardenDoc, error) {
	var out struct {
		Documents []gardenDoc `json:"documents"`
	}
	err := g.callTool("list_documents", map[string]any{"graphId": g.graphID, "limit": limit}, &out)
	return out.Documents, err
}

func (g *gardenClient) readBlocks(graphID, docID, blockID string) ([]gardenBlock, error) {
	var out struct {
		Blocks []gardenBlock `json:"blocks"`
	}
	args := map[string]any{"graphId": graphID, "documentId": docID, "limit": 200}
	if blockID != "" {
		args["blockId"] = blockID
	}
	err := g.callTool("read_blocks", args, &out)
	return out.Blocks, err
}

// placeContext reads the current place from Garden and answers a short text
// excerpt: for a block, the around blocks; for a document, its markdown.  The
// reads are recorded crossings like any other Garden read.
func (g *gardenClient) placeContext(ref, title string, limit int) (string, error) {
	where, blockID := ref, ""
	if i := strings.IndexByte(ref, '#'); i >= 0 {
		where, blockID = ref[:i], ref[i+1:]
	}
	graphID, docID, ok := splitPlace(where)
	if !ok {
		return "", fmt.Errorf("garden: bad place")
	}
	var text string
	if blockID != "" {
		blocks, err := g.readBlocks(graphID, docID, "")
		if err != nil {
			return "", err
		}
		at := -1
		for i, b := range blocks {
			if b.BlockID == blockID {
				at = i
				break
			}
		}
		var lines []string
		for i := max(0, at-2); i <= min(len(blocks)-1, at+2); i++ {
			prefix := "  "
			if i == at {
				prefix = "> "
			}
			kind := blocks[i].BlockType
			if kind == "" {
				kind = "block"
			}
			lines = append(lines, fmt.Sprintf("%s[%s %s] %s", prefix, kind, blocks[i].BlockID, oneLine(blocks[i].Content)))
		}
		text = strings.Join(lines, "\n")
	} else {
		raw, err := g.readDocument(docID, "markdown")
		if err != nil {
			return "", err
		}
		var doc struct {
			Title   string `json:"title"`
			Content string `json:"content"`
		}
		if json.Unmarshal(raw, &doc) != nil {
			return "", fmt.Errorf("garden: bad read_document result")
		}
		text = strings.TrimSpace(doc.Content)
	}
	if title != "" {
		text = "place: " + ref + " (" + title + ")\n" + text
	}
	r := []rune(text)
	if len(r) > limit {
		text = string(r[:limit]) + "…"
	}
	return text, nil
}

func (g *gardenClient) searchDocuments(query string, limit int) (json.RawMessage, error) {
	return g.callToolRaw("search_documents", map[string]any{"graphId": g.graphID, "query": query, "limit": limit})
}

func (g *gardenClient) searchBlocks(query string, limit int) (json.RawMessage, error) {
	return g.callToolRaw("search_blocks", map[string]any{"graphId": g.graphID, "query": query, "limit": limit})
}

func (g *gardenClient) readDocument(docID string, format string) (json.RawMessage, error) {
	args := map[string]any{"graphId": g.graphID, "documentId": docID}
	if format != "" {
		args["format"] = format
	}
	return g.callToolRaw("read_document", args)
}

func (g *gardenClient) queryBlocks(docID, text string, limit int) (json.RawMessage, error) {
	args := map[string]any{"graphId": g.graphID, "documentId": docID, "limit": limit}
	if text != "" {
		args["textContains"] = text
	}
	return g.callToolRaw("query_blocks", args)
}

func (g *gardenClient) workspace(limit int) (json.RawMessage, error) {
	return g.callToolRaw("get_workspace", map[string]any{"graphId": g.graphID, "limit": limit})
}

func (g *gardenClient) history(docID string, limit int) (json.RawMessage, error) {
	return g.callToolRaw("get_document_history", map[string]any{"graphId": g.graphID, "documentId": docID, "limit": limit})
}

// place split helpers.  A place where is "graphId/documentId"; a block id is
// "documentId#blockId".  Document ids never contain a slash or #.

func splitPlace(where string) (graphID, docID string, ok bool) {
	graphID, docID, ok = strings.Cut(where, "/")
	return graphID, docID, ok && graphID != "" && docID != ""
}

func splitBlock(id string) (docID, blockID string, ok bool) {
	docID, blockID, ok = strings.Cut(id, "#")
	return docID, blockID, ok && docID != "" && blockID != ""
}

func previewText(s string, n int) string {
	flat := oneLine(strings.TrimSpace(s))
	r := []rune(flat)
	if len(r) > n {
		return string(r[:n]) + "…"
	}
	return flat
}

func placeDocRow(graphID string, d gardenDoc) deskRow {
	title := strings.TrimSpace(d.Title)
	if title == "" {
		title = d.DocumentID
	}
	detail := fmt.Sprintf("%d blocks", d.BlockCount)
	return deskRow{kind: "place", id: d.DocumentID, title: title, detail: detail, where: graphID + "/" + d.DocumentID}
}

func placeBlockRow(graphID, docID, docTitle string, b gardenBlock) deskRow {
	title := previewText(b.Content, 96)
	if title == "" {
		title = "(empty)"
	}
	kind := b.BlockType
	if kind == "" {
		kind = "block"
	}
	detail := kind
	if docTitle != "" {
		detail += " · " + docTitle
	}
	id := docID + "#" + b.BlockID
	return deskRow{kind: "place", id: id, title: title, detail: detail, where: graphID + "/" + docID}
}

// gardenRows joins Garden documents (or the blocks of an opened document) as
// `place` rows.  No profile means no rows and no noise; a broken profile
// answers a `why` row with the problem, loud and token-free.
func (d *desk) gardenRows(place, placeTitle string) (g *gardenClient, rows []deskRow, problem string) {
	var err error
	g, present, err := openGardenClient()
	if !present && err == nil {
		return nil, nil, ""
	}
	if err != nil {
		return nil, []deskRow{{kind: "why", id: "garden", title: "garden unavailable", detail: oneLine(err.Error())}}, oneLine(err.Error())
	}
	if place != "" {
		graphID, docID, ok := splitPlace(place)
		if !ok {
			return g, nil, "garden: bad place"
		}
		blocks, err := g.readBlocks(graphID, docID, "")
		if err != nil {
			return g, []deskRow{{kind: "why", id: "garden", title: "garden unavailable", detail: oneLine(err.Error())}}, oneLine(err.Error())
		}
		for _, b := range blocks {
			rows = append(rows, placeBlockRow(graphID, docID, placeTitle, b))
		}
		return g, rows, ""
	}
	// A short recent page keeps the desk readable; words search the whole graph.
	docs, err := g.listDocuments(12)
	if err != nil {
		return g, []deskRow{{kind: "why", id: "garden", title: "garden unavailable", detail: oneLine(err.Error())}}, oneLine(err.Error())
	}
	for _, doc := range docs {
		rows = append(rows, placeDocRow(g.graphID, doc))
	}
	return g, rows, ""
}

// searchPlaceRows asks the graph for documents and blocks that match the
// words, as `place` rows.  Used while the line is typed so all of the graph is
// reachable, not only the first page of documents.
func (g *gardenClient) searchPlaceRows(query string, limit int) ([]deskRow, error) {
	docsRaw, err := g.searchDocuments(query, limit)
	if err != nil {
		return nil, err
	}
	blocksRaw, err := g.searchBlocks(query, limit)
	if err != nil {
		return nil, err
	}
	var docs struct {
		Results []gardenDoc `json:"results"`
	}
	var blocks struct {
		Results []struct {
			DocumentID    string `json:"documentId"`
			DocumentTitle string `json:"documentTitle"`
			BlockID       string `json:"blockId"`
			BlockType     string `json:"blockType"`
			Content       string `json:"content"`
		} `json:"results"`
	}
	if err := json.Unmarshal(docsRaw, &docs); err != nil {
		return nil, fmt.Errorf("garden: search_documents result: %v", err)
	}
	if err := json.Unmarshal(blocksRaw, &blocks); err != nil {
		return nil, fmt.Errorf("garden: search_blocks result: %v", err)
	}
	var rows []deskRow
	for _, d := range docs.Results {
		rows = append(rows, placeDocRow(g.graphID, d))
	}
	for _, b := range blocks.Results {
		rows = append(rows, placeBlockRow(g.graphID, b.DocumentID, b.DocumentTitle, gardenBlock{
			BlockID: b.BlockID, BlockType: b.BlockType, Content: b.Content,
		}))
	}
	return rows, nil
}

// ensureGarden gives the desk a live client, connecting if it has none.
func (d *desk) ensureGarden() (*gardenClient, error) {
	if d.g != nil {
		return d.g, nil
	}
	g, present, err := openGardenClient()
	if err != nil {
		return nil, err
	}
	if !present {
		return nil, fmt.Errorf("garden: no profile")
	}
	d.g = g
	return g, nil
}

// openPlace opens a Garden row: a document lists its blocks in the desk; a
// block is remembered as the current place and its text is the note.
func (d *desk) openPlace(r deskRow) (note string, reload bool) {
	g, err := d.ensureGarden()
	if err != nil {
		return oneLine(err.Error()), false
	}
	graphID, docID, ok := splitPlace(r.where)
	if !ok {
		return "garden: bad place", false
	}
	if _, blockID, isBlock := splitBlock(r.id); isBlock {
		blocks, err := g.readBlocks(graphID, docID, blockID)
		if err != nil {
			return oneLine(err.Error()), false
		}
		text := ""
		for _, b := range blocks {
			if b.BlockID == blockID {
				text = b.Content
				break
			}
		}
		if text == "" && len(blocks) > 0 {
			text = blocks[0].Content
		}
		d.at = r.where + "#" + blockID
		return "at " + previewText(text, 100), false
	}
	blocks, err := g.readBlocks(graphID, docID, "")
	if err != nil {
		return oneLine(err.Error()), false
	}
	d.place = graphID + "/" + docID
	d.placeTitle = r.title
	d.at = d.place
	return fmt.Sprintf("opened %s — %d blocks", r.title, len(blocks)), true
}

// closePlace goes back from an opened document to the document list.
func (d *desk) closePlace() {
	d.place, d.placeTitle, d.at = "", "", ""
}

// defineGarden defines %garden-host for the Garden actor's read tools.  It
// exposes the read subset pinned for slice 1 and answers strings of JSON; the
// token stays in the host.
//
//	(%garden-host "blocks" DOCID)            -> read_blocks result JSON
//	(%garden-host "read" DOCID)              -> read_document (markdown) JSON
//	(%garden-host "query" DOCID TEXT)        -> query_blocks result JSON
//	(%garden-host "search" WORDS)            -> {"documents":...,"blocks":...}
func defineGarden() {
	arity(1, "%garden-host", "shape: %garden-host", func(args []Value) Value {
		a := toSlice(args[0])
		if len(a) == 0 {
			fail("shape: %garden-host")
		}
		op := text("%garden-host", a[0]).text
		arg := func(i int) string {
			if i >= len(a) {
				fail("shape: %garden-host " + op)
			}
			return text("%garden-host", a[i]).text
		}
		g, present, err := openGardenClient()
		if err != nil {
			fail(err.Error())
		}
		if !present {
			fail("garden: no profile")
		}
		var raw json.RawMessage
		switch op {
		case "blocks":
			raw, err = g.callToolRaw("read_blocks", map[string]any{"graphId": g.graphID, "documentId": arg(1), "limit": 200})
		case "read":
			raw, err = g.readDocument(arg(1), "markdown")
		case "query":
			raw, err = g.queryBlocks(arg(1), arg(2), 200)
		case "search":
			words := arg(1)
			docs, e1 := g.searchDocuments(words, 20)
			if e1 != nil {
				fail(e1.Error())
			}
			blocks, e2 := g.searchBlocks(words, 20)
			if e2 != nil {
				fail(e2.Error())
			}
			var d, b any
			if json.Unmarshal(docs, &d) != nil || json.Unmarshal(blocks, &b) != nil {
				fail("garden: search result is not JSON")
			}
			out, _ := json.Marshal(map[string]any{"documents": resultList(d), "blocks": resultList(b)})
			return constStr(string(out))
		default:
			fail("shape: %garden-host " + op)
		}
		if err != nil {
			fail(err.Error())
		}
		return constStr(string(raw))
	})
}

// resultList picks the results array out of a search answer, so the vau form
// reads one small object.
func resultList(v any) any {
	if m, ok := v.(map[string]any); ok {
		if r, ok := m["results"]; ok {
			return r
		}
	}
	return v
}
