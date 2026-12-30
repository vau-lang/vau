package main

import (
	"os"
	"testing"
)

// The cut here and the one in src/modules/changes.vau are the same.
func TestCutIsPieces(t *testing.T) {
	t.Setenv("VAU_ROOT", "../..")
	h := &treesHost{}
	if e := attempt(func() { h.w = loadAll(findRoot()); h.env = h.w.child(h.w.ground) }); e != nil {
		t.Fatal(e.msg)
	}
	_, problem := h.eval(`($define! pieces (eval ($quote pieces) (get-module ` + changesModule() + `)))`)
	if problem != "" {
		t.Fatal(problem)
	}
	texts := []string{"", "\n\n", "; only", "; h\n\n; k\n($define! (x y) \"(;\\\"\") ; t\n(f #\\()(f)\n", " a \"b\" (f)\n\n\n; end",
		"\n\n; a\n;b\n\n\n($define! ; why\n q 1)  \n\n(q)(q) ; x\n  ; y\n(r)", "($define! e \"ü\") ; ö\nx"}
	for _, name := range []string{"bug", "search", "trees"} {
		b, _ := os.ReadFile("../../examples/" + name + ".vau")
		texts = append(texts, string(b))
	}
	for _, text := range texts {
		cut, ok := cutText(text)
		want, problem := h.eval("(pieces " + print(newStr(text)) + ")")
		if !ok || problem != "" || print(piecesValue(cut)) != print(want) {
			t.Errorf("%q\n got %s\nwant %s %s", text, print(piecesValue(cut)), print(want), problem)
		}
	}
	if _, ok := cutText("($define! a (foo\n($define! b 2)\n"); ok {
		t.Error("cut a form that is not closed")
	}
	if _, ok := cutText("($define!"); ok {
		t.Error("cut an unfinished $define!")
	}
}

// Forms of one name keep apart when the count of them moves.
func TestMergeTexts(t *testing.T) {
	t.Setenv("VAU_ROOT", "../..")
	const base = "(f 1)\n(f 2)\n(f 3)\n"
	for _, c := range []struct{ ours, theirs, text, why string }{
		{"(f 2)\n(f 3)\n", "(f 1)\n(f 2)\n(f 30)\n", "(f 2)\n(f 30)\n", ""},
		{"(f 1)\n(f 20)\n(f 3)\n", "(f 1)\n(f 21)\n(f 3)\n", "", "both sides changed f#2"},
		{"(f 1)\n(f 3)\n", "(f 1)\n(f 21)\n(f 3)\n", "", "both sides changed f#2"},
		{"(f 2)\n(f 3)\n(f 1)\n", "(f 2)\n(f 1)\n(f 3)\n", "", "both sides changed f"},
		{base + "(", "(g)\n" + base, "", "cannot join: " + unread},
	} {
		text, why := mergeTexts(base, c.ours, c.theirs)
		if why != c.why || why == "" && text != c.text {
			t.Errorf("%q and %q: %q %q", c.ours, c.theirs, text, why)
		}
	}
}
