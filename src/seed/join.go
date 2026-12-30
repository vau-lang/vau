package main

import (
	"fmt"
	"path/filepath"
	"strings"
)

// Texts made from one are joined by definition; src/modules/changes.vau joins them.  This
// cuts the texts, which is work for every character, as pieces does there.

// treesHost is the minimal host the merge driver needs: a world and an
// environment.  The trees application host moved to apacheta.
const treesSteps = 50_000_000

type treesHost struct {
	w   *world
	env *Encap
}

func (h *treesHost) eval(source string) (Value, string) {
	o := h.w.try(readAll(source)[0], h.env, treesSteps)
	return o.value, o.problem()
}

func (o outcome) problem() string {
	if o.status == "ok" {
		return ""
	}
	return strings.TrimSpace(o.text)
}

func oneLine(s string) string {
	return clipText(strings.Join(strings.Fields(s), " "), 90)
}

func intOf(v Value) int { return int(float(v)) }

type piece struct{ id, text string }

// cutText is the pieces of a program, or false when it does not read, such as one in
// which the person is still typing a form.
func cutText(s string) (out []piece, ok bool) {
	n := len(s)
	lineEnd := func(i int) int {
		if at := strings.IndexByte(s[i:], '\n'); at >= 0 {
			return i + at
		}
		return n
	}
	spaceEnd := func(i int) int {
		for i < n && s[i] <= ' ' {
			i++
		}
		return i
	}
	gapEnd := func(i int) int {
		for i = spaceEnd(i); i < n && s[i] == ';'; {
			i = spaceEnd(lineEnd(i))
		}
		return i
	}
	formEnd := func(i int) int {
		r := &reader{src: s, i: i}
		r.datum()
		return r.i
	}
	wordEnd := func(i int) int {
		for i < n && s[i] > ' ' && strings.IndexByte(`"();`, s[i]) < 0 {
			i++
		}
		return i
	}
	note := func(i, end int) string { i = spaceEnd(i); return s[i:min(end, lineEnd(i))] }
	seen := map[string]int{}
	add := func(id, text string) {
		if seen[id]++; seen[id] > 1 {
			id = fmt.Sprintf("%s#%d", id, seen[id])
		}
		out = append(out, piece{id, text})
	}
	problem := attempt(func() {
		for i := 0; i < n; {
			at := gapEnd(i)
			if at == n {
				if len(out) > 0 && spaceEnd(i) == n {
					out[len(out)-1].text += s[i:]
				} else {
					add(note(i, n), s[i:])
				}
				return
			}
			// The comment that touches the form is after the last empty line.
			lead, blank := i, false
			for from := i; from < at; {
				switch {
				case s[from] == '\n':
					if from++; blank {
						lead = from
					}
					blank = true
				case s[from] <= ' ':
					from++
				default:
					from, blank = lineEnd(from), false
				}
			}
			if spaceEnd(i) >= lead {
				lead = i
			}
			end := formEnd(at)
			if line := lineEnd(end); gapEnd(end) >= line {
				end = min(n, line+1)
			}
			if lead > i {
				add(note(i, lead), s[i:lead])
			}
			name := s[at:wordEnd(at)]
			if s[at] == '(' {
				to := wordEnd(at + 1)
				if name = s[at+1 : to]; name == "$define!" {
					from := gapEnd(to)
					if from == n {
						fail("unfinished $define!")
					}
					if s[from] == '(' {
						name = s[from:formEnd(from)]
					} else {
						name = s[from:wordEnd(from)]
					}
				}
			}
			add(name, s[lead:end])
			i = end
		}
	})
	return out, problem == nil
}

func piecesValue(ps []piece) Value {
	var all []Value
	for _, p := range ps {
		all = append(all, list(constStr(p.id), constStr(p.text)))
	}
	return list(all...)
}

func changesModule() string {
	return print(newStr(filepath.Join(findRoot(), "src/modules/changes.vau")))
}

// inRuns makes one piece of the pieces that stand together in all three texts, so that
// the join is work for what changed and not for the whole file.
func inRuns(cuts [3][]piece) (out [3][]piece) {
	var at [3]map[string]int // where each text is, or -1 if it is there twice
	for i, ps := range cuts {
		at[i] = map[string]int{}
		for j, p := range ps {
			if _, twice := at[i][p.text]; twice {
				j = -1
			}
			at[i][p.text] = j
		}
	}
	last, run := [3]int{-2, -2, -2}, map[string]string{} // the run that a text is in
	id := ""
	for _, p := range cuts[0] {
		now, once := [3]int{}, true
		for i := range cuts {
			k, there := at[i][p.text]
			now[i], once = k, once && there && k >= 0
		}
		if !once {
			last = [3]int{-2, -2, -2}
			continue
		}
		if now != [3]int{last[0] + 1, last[1] + 1, last[2] + 1} {
			id = p.id + " " // which no name ends in
		}
		run[p.text], last = id, now
	}
	for i, ps := range cuts {
		for _, p := range ps {
			id, same := run[p.text]
			if n := len(out[i]); same && n > 0 && out[i][n-1].id == id {
				out[i][n-1].text += p.text
				continue
			}
			if same {
				p.id = id
			}
			out[i] = append(out[i], p)
		}
	}
	return out
}

// A clash is a piece that both wrote: "" when one took it out, and the same text when
// they put it in two places.
type clash struct{ id, yours, theirs string }

const unread = "a text does not read"

// join is what two texts made of base are together, for the editor and for git.
func (h *treesHost) join(base, yours, theirs string) (joined string, both []clash, problem string) {
	var cuts [3][]piece
	for i, text := range []string{base, yours, theirs} {
		var ok bool
		if cuts[i], ok = cutText(text); !ok {
			return "", nil, unread
		}
	}
	if base == yours || yours == theirs {
		return theirs, nil, ""
	}
	call := "((eval ($quote join-pieces) (get-module " + changesModule() + "))"
	for _, ps := range inRuns(cuts) {
		call += " ($quote " + print(piecesValue(ps)) + ")"
	}
	v, problem := h.eval(call + ")")
	if problem != "" {
		return "", nil, oneLine(problem)
	}
	all := toSlice(v)
	for _, c := range all[1:] {
		f := toSlice(c)
		both = append(both, clash{strings.TrimSpace(str(f[0])), str(f[1]), str(f[2])})
	}
	return str(all[0]), both, ""
}
