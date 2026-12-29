# vau

A bootstrapped implementation of the R-1RK Kernel programming language: one Go
seed host (`bin/vau`) plus the vau source it loads. The evaluator itself is
written in Kernel (`src/kernel/self.vau`, CPS, with operatives, applicatives,
first-class continuations, dynamic-extent guards, keyed variables and
encapsulation) and runs on the Go seed for reading, printing, numbers, I/O and
garbage collection.

Core also includes partial evaluation and stream fusion (`src/lib/guard.vau`,
`reads.vau`, `open.vau`, `fusion.vau`, `peval.vau` — guards, read sets and
`still?`, guarded residuals, `$open`/`$held`, online `specialize` with
`unknown-arg`, and guarded list pipelines), exact tensors and automatic
differentiation (`src/lib/tensor.vau`, `diff.vau`, `learn.vau`, `ml.vau`), and
first-class actors (`src/lib/actors.vau` portable behaviors and
`src/lib/strands.vau` actor records with wait, send and versions).

`vau.vau` is the core manifest. `apps.vau` stages optional surface and
application modules in `src/ext/` (apacheta desk/shell/agent, editor, trees,
scene, plot, timeline); they are not loaded by plain `bin/vau FILE` runs.
Farther-reaching research prototypes live outside this repo, in
`~/projects/vau/vau-research/prototypes/ext` (aeon, conformal, cut, matroid,
rag).

## Run

```
make            # build bin/vau
bin/vau eval '(+ 1 2)'
bin/vau FILE    # a program, core manifest only
bin/vau test    # the suites in test/ (apps manifest for staged suites)
make test       # go vet + go test + bin/vau test
make conformance
VAU_MANIFESTS=apps.vau bin/vau FILE   # load the staged apps manifest too
```

`bin/vau conformance` checks the R-1RK records in `test/conformance/`:
the 210-binding behavioural smoke matrix (210/210 ok) and the klisp corpus
baseline (2065/2441 checks pass; the rest are classified as klisp or optional
extensions outside R-1RK). This is a checked smoke matrix and baseline, not a
formally certified conformance suite.

## Layout

- `src/kernel/` — self-hosted evaluator, core forms, docs/prose.
- `src/lib/` — basics, reads, lists, vectors, ports, traces, cost, errors,
  strands, actors, guards/peval/fusion, tensor/autodiff/learning, modules.
- `src/modules/` — lists, text.
- `src/ext/` — staged application and surface modules (`apps.vau`).
- `src/seed/` — Go host, conformance runner, staged apps, tests.
- `src/prelude.vau`, `vau.vau`, `apps.vau` — prelude, core manifest, staged apps.
- `test/` — vau suite files; `test/conformance/` — R-1RK inventory, probes,
  baselines and klisp corpus.
- `examples/` — small runnable programs.

No node, npm, or `package.json`: `make` builds the Go host and everything else
is vau source.

Siblings: `../press` typesets the report; `../apacheta`, `../estela` and
`../brisa` are where the desk/agent, editor and surface layers are landing.
