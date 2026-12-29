# vau

A bootstrapped implementation of the R-1RK Kernel programming language: one Go
seed host (`bin/vau`) plus the vau source it loads. The evaluator itself is
written in Kernel (`src/kernel/self.vau`, CPS, with operatives, applicatives,
first-class continuations, dynamic-extent guards, keyed variables and
encapsulation) and runs on the Go seed for reading, printing, numbers, I/O and
garbage collection.

Core includes partial evaluation and stream fusion (`src/lib/guard.vau`,
`reads.vau`, `open.vau`, `fusion.vau`, `peval.vau` — guards, read sets and
`still?`, guarded residuals, `$open`/`$held`, online `specialize` with
`unknown-arg`, and guarded list pipelines), exact tensors and automatic
differentiation (`src/lib/tensor.vau`, `diff.vau`, `learn.vau`, `ml.vau`), and
first-class actors (`src/lib/actors.vau` portable behaviors and
`src/lib/strands.vau` actor records with wait, send and versions).

The applications are out of core: apacheta (desk/shell/agent/garden) lives in
`../apacheta`, the editor in `../estela`, the surface/span/render layer in
`../brisa`, and the report typesetter in `../press`. Research prototypes live
in `~/projects/vau/vau-research/prototypes/ext` (aeon, conformal, cut, matroid,
rag).

## Run

```
make            # build bin/vau
bin/vau eval '(+ 1 2)'
bin/vau FILE    # a program, core manifest only
bin/vau test    # the core suites in test/
make test       # go vet + go test + bin/vau test
make conformance
VAU_MANIFESTS=../apacheta/apps.vau bin/vau FILE   # extra modules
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
- `src/modules/` — lists, text, changes/git-changes.
- `src/seed/` — Go host, conformance runner, merge driver, tests.
- `vau.vau` — core manifest.
- `test/` — vau suite files; `test/conformance/` — R-1RK inventory, probes,
  baselines and klisp corpus.
- `examples/` — small runnable programs.

No node, npm, or `package.json`: `make` builds the Go host and everything else
is vau source.
