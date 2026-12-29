package main

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// The right hand of the apacheta surface: what the picked row is.  For a
// Garden place it reads the document or block from the loopback; for an actor
// it shows the task and last acts; for the actor chat it shows the conversation.

func inspectLine(text string) deskRow {
	return deskRow{kind: "line", id: "", title: text, mark: "", detail: "", where: ""}
}

func inspectHeader(text string) deskRow {
	return deskRow{kind: "line", id: "", title: text, mark: "·", detail: "", where: ""}
}

func inspectWidth() int {
	cols, _ := screenSize()
	if cols < 48 {
		cols = 62
	}
	if cols < 72 {
		return max(14, cols-7)
	}
	lw := max(24, cols*45/100)
	return max(14, cols-lw-3-5)
}

func inspectWrap(out *[]deskRow, text string, wide int) {
	for _, raw := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		line := strings.TrimRight(raw, " \t")
		if strings.TrimSpace(line) == "" {
			*out = append(*out, inspectLine(""))
			continue
		}
		for _, part := range wrapWords(line, wide) {
			*out = append(*out, inspectLine(part))
		}
	}
}

func (d *deskSeat) inspectRows(r deskRow, words string) []deskRow {
	wide := inspectWidth()
	var out []deskRow
	switch r.kind {
	case "":
		if msg := emptyLens(d.lens()); msg != "" {
			out = []deskRow{inspectHeader(msg)}
		} else {
			out = d.inspectGuide(wide)
		}
	case "place":
		out = d.inspectPlace(r, wide)
	case "actor":
		out = d.inspectActor(r, wide)
	case "line":
		if len(d.talk) > 0 {
			out = d.inspectTalk(wide)
		} else {
			out = d.inspectGeneric(r, wide)
		}
	case "form":
		out = d.inspectForm(r, wide)
	case "door":
		if r.id == "garden:back" {
			out = []deskRow{inspectHeader("documents"), inspectLine("Enter closes this place and returns to the list.")}
		} else {
			out = d.inspectGeneric(r, wide)
		}
	case "command":
		out = []deskRow{inspectHeader("command"), inspectLine(r.title)}
		if r.where != "" {
			out = append(out, inspectLine("cwd  "+r.where))
		}
		out = append(out, inspectLine("Enter types it in a new pane; you still press Enter there."))
	case "pane":
		out = []deskRow{inspectHeader("pane  " + r.title)}
		if r.detail != "" {
			out = append(out, inspectLine(r.detail))
		}
		out = append(out, inspectLine("Enter goes to this pane."))
	case "answer":
		out = []deskRow{inspectHeader("answer"), inspectLine(r.title), inspectLine("Enter accepts it.")}
	case "why":
		out = []deskRow{inspectHeader(r.title)}
		out = append(out, inspectLine(r.detail))
	default:
		out = d.inspectGeneric(r, wide)
	}
	if len(out) > 320 {
		out = out[:320]
	}
	return out
}

// emptyLens is what the inspection shows when the lens has no rows.
func emptyLens(lens string) string {
	switch lens {
	case "garden":
		return "no Garden places"
	case "outline":
		return "nothing here yet"
	case "actors":
		return "no actors yet"
	case "flow":
		return "no flow yet"
	}
	return ""
}

func (d *deskSeat) inspectGuide(wide int) []deskRow {
	out := []deskRow{
		inspectHeader("apacheta"),
		inspectLine("Garden  Outline  Actors  Flow"),
		inspectLine(""),
		inspectLine("←/→   switch lens"),
		inspectLine("↑/↓   pick"),
		inspectLine("⏎     open"),
		inspectLine("tab   copy"),
		inspectLine("esc   back"),
		inspectLine("⌘⏎   ask actor"),
		inspectLine("(     vau form"),
	}
	if d.g != nil {
		out = append(out, inspectLine(""), inspectHeader("garden  graph "+d.g.graphID))
	} else {
		out = append(out, inspectLine(""), inspectLine("garden  no profile here"),
			inspectLine("set GARDEN_PROFILE_DIR or ~/sophia/loopback.json"))
	}
	return out
}

func (d *deskSeat) inspectGeneric(r deskRow, wide int) []deskRow {
	out := []deskRow{inspectHeader(r.kind + "  " + r.title)}
	if r.detail != "" {
		out = append(out, inspectLine(r.detail))
	}
	if r.id != "" && r.id != r.title {
		inspectWrap(&out, r.id, wide)
	}
	return out
}

func (d *deskSeat) inspectForm(r deskRow, wide int) []deskRow {
	return []deskRow{inspectHeader("vau form"), inspectLine(r.title),
		inspectLine("Enter runs it in the shared vau session.")}
}

func (d *deskSeat) inspectReceipts(wide int) []deskRow {
	recs := recentCrossings(8)
	if len(recs) == 0 {
		return nil
	}
	out := []deskRow{inspectLine(""), inspectHeader("receipts")}
	for _, c := range recs {
		at := c.At
		if t, err := time.Parse(time.RFC3339Nano, c.At); err == nil {
			at = t.Local().Format("15:04:05")
		}
		digest := c.ArgsDigest
		if len(digest) > 8 {
			digest = digest[:8]
		}
		inspectWrap(&out, fmt.Sprintf("%s  %s  %s  %s  %s", at, c.Kind, c.Target, c.Outcome, digest), wide)
	}
	return out
}

func (d *deskSeat) inspectTalk(wide int) []deskRow {
	out := []deskRow{inspectHeader("vau actor chat"),
		inspectLine("⌘⏎ asks the actor with the words on the line"),
		inspectLine("asks " + modelNow() + "; the word model chooses another")}
	if d.actor != nil && d.actor.waiting {
		out = append(out, inspectLine("waiting for the answer…"))
	}
	out = append(out, inspectLine(""))
	for _, row := range d.talk {
		mark := row.mark
		if mark == "" {
			mark = " "
		}
		for _, part := range wrapWords(row.title, wide-2) {
			line := inspectLine(part)
			line.mark = mark
			out = append(out, line)
		}
	}
	out = append(out, d.inspectReceipts(wide)...)
	return out
}

func (d *deskSeat) inspectActor(r deskRow, wide int) []deskRow {
	if r.id == "vau-actor" {
		return d.inspectTalk(wide)
	}
	out := []deskRow{inspectHeader("actor  " + r.title)}
	if r.detail != "" {
		out = append(out, inspectLine(r.detail))
	}
	if d.actor != nil && d.actor.waiting {
		out = append(out, inspectLine("waiting for an answer…"))
	}
	out = append(out, inspectLine(""))
	text := d.text(r)
	if strings.TrimSpace(text) != "" {
		inspectWrap(&out, text, wide)
	}
	out = append(out, inspectLine(""), inspectLine("⌘⏎ asks the actor with the words on the line"))
	out = append(out, d.inspectReceipts(wide)...)
	return out
}

func (d *deskSeat) inspectPlace(r deskRow, wide int) []deskRow {
	if d.inspectCache == nil {
		d.inspectCache = map[string][]deskRow{}
	}
	key := r.kind + "|" + r.id + "|" + r.where
	if rows, ok := d.inspectCache[key]; ok {
		return rows
	}
	g, err := d.ensureGarden()
	if err != nil {
		return []deskRow{inspectHeader("garden unavailable"), inspectLine(oneLine(err.Error()))}
	}
	graphID, docID, ok := splitPlace(r.where)
	if !ok {
		return []deskRow{inspectHeader("place"), inspectLine("bad place")}
	}
	var header, meta, content string
	if _, blockID, isBlock := splitBlock(r.id); isBlock {
		blocks, err := g.readBlocks(graphID, docID, blockID)
		if err != nil {
			return []deskRow{inspectHeader("garden unavailable"), inspectLine(oneLine(err.Error()))}
		}
		for _, b := range blocks {
			if b.BlockID == blockID {
				content = b.Content
				meta = b.BlockType
				break
			}
		}
		if content == "" && len(blocks) > 0 {
			content, meta = blocks[0].Content, blocks[0].BlockType
		}
		header = "block  " + blockID
		if r.detail != "" {
			meta = strings.TrimSpace(meta + " · " + r.detail)
		}
	} else {
		raw, err := g.readDocument(docID, "markdown")
		if err != nil {
			return []deskRow{inspectHeader("garden unavailable"), inspectLine(oneLine(err.Error()))}
		}
		var doc struct {
			Title      string `json:"title"`
			Content    string `json:"content"`
			BlockCount int    `json:"blockCount"`
			UpdatedAt  string `json:"updatedAt"`
		}
		if err := json.Unmarshal(raw, &doc); err != nil {
			return []deskRow{inspectHeader("garden unavailable"), inspectLine("bad read_document result")}
		}
		header = "document  " + first(strings.TrimSpace(doc.Title), docID)
		meta = graphID + "/" + docID
		if doc.BlockCount > 0 {
			meta += "  ·  " + itoa(doc.BlockCount) + " blocks"
		}
		if doc.UpdatedAt != "" {
			meta += "  ·  " + doc.UpdatedAt
		}
		content = doc.Content
	}
	out := []deskRow{inspectHeader(header)}
	if meta != "" {
		out = append(out, inspectLine(meta))
	}
	out = append(out, inspectLine(""))
	if strings.TrimSpace(content) == "" {
		out = append(out, inspectLine("(empty)"))
	} else {
		inspectWrap(&out, content, wide)
	}
	d.inspectCache[key] = out
	return out
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var b [24]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		b[i] = '-'
	}
	return string(b[i:])
}
