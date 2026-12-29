# vau

A self-hosted implementation of the R-1RK Kernel programming language: one Go
host (`bin/vau`) plus the vau source it loads. R-1RK conformance is a checked
gate; extensions (tensor/autodiff, matroid, partial evaluation, fusion, aeon,
cut, actors, learning, conformal attention, recursive adaptive grammars) live as
ordinary vau modules loaded from `vau.vau`.

## Three rungs

Each stands on the one before, and none needs the one after.

1. **vau 1.0**, the language: `src/kernel`, `src/lib`, `src/modules`, and the seed. Its gate
   is `make conformance`.
2. **The machine learning library**: `src/ext/diff.vau`, `learn.vau`, `matroid.vau`, and what
   they use. Its gate is the `ml`, `matroid`, and `placeholder-ml` suites.
3. **apacheta**, a place to work in vau: the desk and the shell on one line. Its gate is the
   `desk` and `changes` suites and `make test`.

The editor is on none of them. It is where most is still to be added, so for now it has a
repo of its own, `vau-editor`, which carries the vau it stands on.

## Layout

- `src/kernel/` — self-hosted evaluator, core forms, docs/prose.
- `src/lib/` — basics, lists, vectors, ports, traces, cost, errors, strands, modules.
- `src/modules/` — lists, text.
- `src/ext/` — extension modules (tensor, matroid, peval, fusion, aeon, cut, diff,
  learn, guard, conformal, and the surface/scene/flow modules).
- `src/seed/` — Go host, conformance runner, apps, tests.
- `src/prelude.vau`, `vau.vau` — prelude and module manifest.
- `test/` — vau tests.
- `r1rk/` — R-1RK evidence: `KERNEL-REPORT.vau`, `conformance/` (inventory,
  probes, baselines, klisp corpus), `kernel-conformance.txt` (generated),
  `kernel-parse.nu` (report-example parser).
- `r1rk/report/` — pure-vau report typesetting: `layout.vau`,
  `font-measure.vau`, `hyphen.vau`, `hyphenate.vau`, `pdf-write.vau`,
  `html-write.vau`, `fonts/metrics.vau`, `vau-report.vau`; `make report`
  builds `r1rk/VAU-REPORT.pdf` and the side-by-side `r1rk/VAU-REPORT.html`.
- `examples/` — small runnable programs.

No node, npm, or `package.json`: `make` builds the Go host and everything else
is vau source.

## Run

```
make            # build bin/vau
bin/vau eval '(+ 1 2)'
bin/vau test    # all test/*.vau
make test       # go vet + go test + bin/vau test
make conformance
make report    # typeset r1rk/report/vau-report.vau as r1rk/VAU-REPORT.pdf
```

`bin/vau` with no words launches the whole desk in Rex: the editor, the desk, and the
shell as three full-height columns of one window. Rex owns the panes after that.

Apps: `bin/apacheta`, and `bin/vau scene`, `flow`, `entry`. `bin/vau locus FILE` runs
`vau-editor` if it is on the path.

`bin/vau keys` prints what each key does, from the table the apps read (`src/ext/keys.vau`).

`bin/vau trees FILE` draws a program beside its run, and again when the file is saved. Try
`examples/trees.vau`, folding on `examples/search.vau`, and the hunt for a wrong call on
`examples/bug.vau`. An agent, or a pipe, has the same run as text: `--calls FILE` numbers the
calls, `--card N FILE` prints one, and `--ask "" FILE` hunts, printing the line to run next.

`bin/vau propose FILE OLD NEW WHY` offers a change, which apacheta shows and the person answers.

`bin/apacheta` is one line to type on. A line that begins with `(` is a program, and runs in
the shared session; other words look through the desk, below. It is the same as a command:
`apacheta '(+ 1 2)'` answers `3`, and `apacheta make` prints what is here with that word.
Past commands and copied text show only on the screen, and only there is a change answered.
A change accepted there is kept in git, under `refs/vau`, by the actor that offered it and
with its reason. `bin/vau desk` opens the same screen.

Once `make` has run, git joins `.vau` files by definition and not by line, in a merge, a
rebase, or a cherry-pick: edits to two definitions are not a conflict, wherever they stand.
Two edits to one definition are, and are marked as always. The editor joins the same way.

The desk is one list of what can be run in this folder, is running, or ran: tasks from
mise, panes from Rex, history from atuin, agents from flow. Type, and it narrows; a command is
typed in a new pane and never run for you. What was copied shows only under `clip`.

The vau actor (⌘⏎ asks it) answers by writing vau. There is no list of tools: it has an
environment with what computes and what it was given, such as `nu`, and can define its own words
from those. `harness` puts a rule on any combiner: go, hold for the person, or refuse
(`src/ext/harness.vau`). A Nushell line that only reads in this folder runs; any other waits as a
row that starts with `?`, or under the word `hold`, for you to allow or refuse. A conversation is a
file in `~/.vau/runs`, so one that waits still waits after apacheta is closed. Your question, what
came before, and all that the actor reads to answer go to the model that is chosen. The rule keeps it from hidden files and other folders, not from a secret in a
plain file here.

`bin/vau model` lists the models that answer now, on this machine (Ollama, llama-server, LM Studio,
MLX) or by an API whose key is set (DeepSeek, Claude, OpenAI, OpenRouter), and where each one sends
your words. `bin/vau model ollama/qwen2.5:0.5b`, or the word `model` in apacheta, chooses. More go in
`~/.config/vau/models.vau`, a program that answers a list:

```
(list (list "work" ($quote chat) "https://host/v1" "WORK_KEY" "some-model")   ; a server, a key by name
      (list "home" ($quote messages) "https://host" (list "my-secrets" "get" "k") "id") ; a key by a command
      (list "mine" my-chat))                                 ; any vau combiner of messages and tools
```

DeepSeek is asked until you choose. See `src/ext/models.vau`.

Where there is a Garden profile (`GARDEN_PROFILE_DIR`, or else `~/sophia`), apacheta opens on its
documents. ← and → change what is listed: Garden, what is here, actors, clips. Words search all
of the graph, enter opens a document or a block, and the text is shown beside the list. It only
reads. Asking the actor then sends the open place too, and what the actor reads in Garden to
answer. Each read, and each call to the model, is a line in `$VAU_JOURNAL`.

## Running ahead of time

`$open`, `$held`, and `specialize` run what is known early and keep the answer; `open-why` says
why a function is turned away. `test/open.vau` shows each one at work.

## Siblings

- `~/projects/vau/vau-reports` — pure-vau report layout, PDF writer, fonts, `VAU-REPORT.pdf`.
- `~/projects/vau/vau-research` — notes, literature, prototypes, archive and the parked wasm floor.
- `~/projects/shelf/crdt` — parked CRDT / binding-map prototype (JS reference).
