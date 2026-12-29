package main

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

// A view may give panes, not lines, and this draws and joins them.  vau says what is
// shown; see src/ext/desk.vau.

func spanOf(text, style string) Value { return list(constStr(text), &Sym{name: style}) }

func intOf(v Value) int { return int(float(v)) }

// layPanes puts panes side by side, or each under the last, as lines of spans.
func layPanes(panes []Value, beside bool) (out []Value) {
	for i, x := range panes {
		p := toSlice(x)
		wide, rows := intOf(p[1]), intOf(p[2])
		var lines []Value
		switch print(p[0]) {
		case "rows":
			lines = rowsPane(p, wide, rows)
		default:
			lines = toSlice(p[3])
		}
		lines = lines[:min(rows, len(lines))]
		for len(lines) < rows {
			lines = append(lines, Nil)
		}
		switch {
		case i == 0:
			out = append(out, lines...)
		case beside:
			before := intOf(toSlice(panes[i-1])[1])
			for j := range min(len(out), len(lines)) {
				left := toSlice(out[j])
				short := before
				for _, item := range left {
					short -= cellsOf(spanText(item))
				}
				left = append(left, constStr(strings.Repeat(" ", max(0, short))), spanOf(" │ ", "rule"))
				out[j] = list(append(left, toSlice(lines[j])...)...)
			}
		default:
			out = append(append(out, list(spanOf(strings.Repeat("─", wide), "rule"))), lines...)
		}
	}
	return out
}

// cells is how many cells of the screen a character takes.
func cells(r rune) int {
	switch {
	case r == '\t':
		return 4
	case unicode.Is(unicode.Mn, r) || r == 0x200d || r >= 0xfe00 && r <= 0xfe0f:
		return 0
	case r >= 0x1100 && r <= 0x115f, r >= 0x2e80 && r <= 0xa4cf, r >= 0xac00 && r <= 0xd7a3,
		r >= 0xf900 && r <= 0xfaff, r >= 0xfe30 && r <= 0xfe6f, r >= 0xff00 && r <= 0xff60, r >= 0x1f300 && r <= 0x1faff:
		return 2
	}
	return 1
}

func cellsOf(text string) (n int) {
	for _, r := range text {
		n += cells(r)
	}
	return
}

func spanText(item Value) string {
	if p, ok := item.(*Pair); ok {
		item = p.car
	}
	return str(item)
}

// rowTag is the short kind a person reads at the left of a desk row.
func rowTag(f []Value) string {
	kind := str(f[0])
	switch kind {
	case "place":
		if strings.Contains(str(f[1]), "#") {
			return "blk"
		}
		return "doc"
	case "command":
		return "cmd"
	case "answer":
		return "reply"
	case "why":
		return "note"
	}
	return kind
}

// rowsPane shows the desk's rows around the picked one: a mark, the kind, the
// title, and the detail at the right.  A title is shown whole before any of its
// detail.
func rowsPane(p []Value, wide, rows int) (out []Value) {
	items, index, here := toSlice(p[3]), intOf(p[4]), p[5] == true
	prefix := 4 // pick (2), mark (2)
	if here {
		prefix = 10 // pick (2), mark (2), kind (5), space (1)
	}
	items, index = wholeRows(items, index, max(1, wide-prefix))
	from := max(0, min(index-rows/2, len(items)-rows))
	for i := from; i < min(len(items), from+rows); i++ {
		f := toSlice(items[i])
		title := str(f[2])
		if str(f[0]) != "line" { // a line of a file keeps its indent
			title = strings.Join(strings.Fields(strings.ReplaceAll(title, "\n", " ↵ ")), " ")
		}
		avail := max(1, wide-prefix)
		title = clipText(title, max(1, avail-1))
		room := avail - utf8.RuneCountInString(title)
		detail := ""
		if room >= 4 {
			detail = clipText(str(f[4]), room-2)
		}
		gap := max(0, avail-utf8.RuneCountInString(title)-utf8.RuneCountInString(detail))
		point, shown := "  ", Value(constStr(title))
		if i == index {
			if point = "▸ "; here {
				shown = spanOf(title, "now")
			}
		}
		mark := str(f[3])
		markSpan := spanOf(fmt.Sprintf("%-2s", mark), map[bool]string{true: "bad", false: "good"}[mark == "✗" || mark == "-"])
		line := []Value{spanOf(point, "now"), markSpan}
		if here {
			line = append(line, spanOf(fmt.Sprintf("%-5s", clipText(rowTag(f), 5)), "rule"), constStr(" "))
		}
		line = append(line, shown, constStr(strings.Repeat(" ", gap)), spanOf(detail, "rule"))
		out = append(out, list(line...))
	}
	return
}
