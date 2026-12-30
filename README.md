# vau

A small Kernel (R-1RK) core with a derived fast path, in the lineage of
Kernel/Vau and Kraken. One Go host (`bin/vau`) runs the vau evaluator
(`src/kernel/self.vau`) and the source it loads.

## Concept

- **Tiny core.** Kernel/Vau calculi: operatives and applicatives, lexical and
  dynamic environments, first-class continuations and dynamic extents, keyed
  variables, encapsulation, guards, `$let`/`$letrec`, cycle-safe lists.
  Written in Kernel itself; R-1RK conformance is a checked gate.
- **Partial evaluation into a derived fast path.** `guard`, `reads`, `open`,
  `fusion` and `peval` read `self.vau` / `core-self.vau` source; `specialize`
  and `$held` specialize open pure functions and call shapes; the derived pure
  terms are lowered to seed ops and run on the Go seed through a sealed door.
  Any unknown read, changed binding, effect, non-primary or error falls back to
  plain `self.vau` evaluation.
- **One evaluator with parts unknown.** `src/lib/query.vau` is the Shutt
  query: `(: world term)` with guards as unknowns, read sets and `still?`,
  residuals and loop joining. `peval`'s residual `(term env guard awaits)` and
  query's open-code are separate vocabularies with a documented boundary.
- **Layers stay ordinary vau.** Language layers and type systems are open
  fexprs over the core; partial evaluation erases or residualizes them. The
  typed-layer direction is open work.

The Go host supplies the reader/printer, numbers, strings, ports, GC, I/O and
the fast door. `src/kernel/self.vau` is the semantic authority; `--seed` is
kept as the bootstrap and measurement floor, not a second language.

## Run

```
make                 # build bin/vau
bin/vau eval '(+ 1 2)'
bin/vau FILE         # a program with the core manifest
bin/vau test         # core suites in test/
make test            # go vet + go test + bin/vau test
make conformance     # R-1RK records in test/conformance/
make bench           # derived-fast vs plain vs --seed
```

Current gates: **20/20** vau suites, Go tests, `make conformance` 210/210
bindings and klisp 2065/2441 checks (failures classified as klisp or optional
extensions outside R-1RK). Not a formally certified conformance suite.

Bench steps are deterministic: `fib 22` plain 14,328,322 / derived-fast 184,701
/ seed 114,626; lookup plain 4,314,601 / derived-fast 35,154 / seed 17,898.
The fast path is derived from source, checked by `test/derive.vau` and
`test/bench.vau`, with a sealed door (`test/sealed-ground.vau`).

## Query notes

`examples/self-query.vau` runs `self.vau` unchanged through a query world with
parts unknown (~650M steps; use `--steps=40000000000`, kept out of the default
suite). Core `test/query.vau` covers reads, `still?`, loops and branches.
Heavier research checks (`effects.vau`, `check.vau`, RAG `show.vau`) remain
outside core. RAG is optional behind an ext manifest.

## Next steps

- [x] Known-length lists in `specialize`; pure primitives and core helpers
      derived from source; sealed Go door; deterministic benchmark gates.
- [ ] Open pure islands of `self.vau` / `core-self.vau` at tower depth 2,
      with effectful CPS regions on fallback.
- [ ] Port the heavy query checks and settle cache/stillness edge cases for
      mutable terms and arguments.
- [ ] Type systems and DSLs as ordinary open vau fexprs over this core.

## Layout

- `src/kernel/` — evaluator, core forms, docs/prose.
- `src/lib/` — basics, reads, lists, vectors, ports, traces, cost, errors,
  strands, actors, guards/peval/fusion, query, tensor/autodiff/learning,
  modules.
- `src/modules/` — lists, text, changes/git-changes.
- `src/seed/` — Go host, conformance runner, merge driver, tests.
- `vau.vau` — core manifest.
- `test/` — suites; `test/conformance/` — R-1RK records and klisp corpus.
- `bench/`, `examples/` — runnable programs.

Apps live in sibling repos: `../apacheta` (desk/shell/agent/garden),
`../estela` (editor), `../brisa` (surface/span/render), `../press` (report).
Research prototypes live in `~/projects/vau/vau-research/prototypes/ext`.
No node, npm, or `package.json`.
