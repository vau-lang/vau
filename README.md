# vau

A small Kernel (R-1RK) core with a derived fast path, in the lineage of
Kernel/Vau and Kraken. One Go host (`bin/vau`) runs the vau evaluator
(`src/kernel/self.vau`) and the source it loads.

## Concept

- **Tiny core.** Kernel/Vau calculi: operatives and applicatives, lexical and
  dynamic environments, first-class continuations and dynamic extents, keyed
  variables, encapsulation, guards, `$let`/`$letrec`, cycle-safe lists.
  Written in Kernel itself; R-1RK conformance is a checked gate.
- **Partial evaluation and specialization derive a guarded fast path.**
  `guard`, `reads`, `open`, `fusion` and `peval` read `self.vau` /
  `core-self.vau` source; `specialize`, `$held` and automatic `$hot`/`hot!`
  specialize open pure functions and call shapes; the derived pure terms are
  lowered to seed ops and run on the Go seed through a sealed door. Any unknown
  read, changed binding, effect, mutable argument, non-primary or error falls
  back to plain `self.vau` evaluation.
- **One evaluator with parts unknown.** `src/lib/query.vau` is the Shutt
  query: `(: world term)` with guards as unknowns, read sets, shared `still?`
  rows, open-code answers and loop joining.
- **Layers stay ordinary vau.** Language layers and type systems are open
  fexprs over the core; partial evaluation erases or residualizes them. The
  typed-layer direction is open work.

The Go host supplies the primitive algebra/platform floor, reader/printer,
numbers, strings, ports, GC, I/O and the sealed fast door. `src/kernel/self.vau`
is the sole semantic authority. The Go evaluator in `src/seed/eval.go` is only
the bootstrap and the `--seed` measurement/test oracle; `--seed` is not an
implementation path, and core conformance runs through `self.vau`.

## Run

```
make                 # build bin/vau
bin/vau eval '(+ 1 2)'
bin/vau FILE         # a program with the core manifest
bin/vau test         # core suites in test/
make test            # go vet + go test + bin/vau test
make conformance     # R-1RK records in test/conformance/
make bench           # deterministic steps + REPS wall-clock table
make self-query      # gated heavy query example (~650M steps, 40B budget)
```

Current gates: **20/20** vau suites, Go tests, `make conformance` 210/210
bindings and klisp 2065/2441 checks (failures classified as klisp or optional
extensions outside R-1RK). Not a formally certified conformance suite.

Bench steps are deterministic: `fib 22` plain 14,328,322 / derived-fast 184,701
/ automatic `$hot` 190,941 / seed 114,626; lookup plain 4,314,601 /
derived-fast 35,154 / seed 17,898. The fast path is derived from source,
checked by `test/derive.vau` and `test/bench.vau`, with a sealed door
(`test/sealed-ground.vau`). The door state (environment, allowlist, cache) is
per world and locked; `src/lib/open.vau` holds open/held/specialize/naming and
`src/lib/derive.vau` holds the derived source/lowering/door pipeline.

`make bench REPS=5` also prints a report-only wall-clock table (last workload
form after one warmup, min/median seconds; plain excludes load/specialization,
derived's setup specializes before the timed form, seed is `--seed`):

| workload | mode | min_s | median_s | steps |
|---|---|---:|---:|---:|
| fib 22 | plain | 3.733 | 3.923 | 14,328,155 |
| fib 22 | derived | 0.0249 | 0.0262 | 127,279 |
| fib 22 | seed | 0.0159 | 0.0161 | 114,626 |
| lookup 47x200 | plain | 1.023 | 1.067 | 4,314,448 |
| lookup 47x200 | derived | 0.0092 | 0.0092 | 34,409 |
| lookup 47x200 | seed | 0.0031 | 0.0032 | 17,802 |
| editor key proxy | plain | 1.025 | 1.046 | 4,277,448 |
| editor key proxy | derived | 0.0089 | 0.0090 | 34,009 |
| editor key proxy | seed | 0.0032 | 0.0036 | 17,602 |

Wall numbers are local, machine/load dependent and not gates. The editor app
lives in sibling `../estela`; the proxy is a 200-key dispatch over 47 immutable
rows in `bench/editor.*.vau` exercising the same key-lookup shape.

## Tower depth 2

`TestTowerDepth2` loads `src/kernel/self.vau` into an isolated level-2
workspace with an explicit bridge of 54 host legs (the 47-name ledger in
`examples/legs.vau` plus the door/line/encapsulation internals recorded in
`towerLegs`; see `examples/legs.vau` note), then loads the full core manifest
at depth 2. On the local host the manifest load is 215,764,614 steps / ~79s,
and the gate runs the full `test/sealed-ground.vau` (34 rows), the 210/210
R-1RK binding inventory, and a budgeted 24/207 conformance smoke subset in
~150s total. The full 207 probes, `test/core-shapes.vau`, `derive` and `bench`
stay depth-1 because depth-2 evaluation is ~100x slower; those full checks
remain part of `make test` and `make conformance`.

## Query notes

`examples/self-query.vau` runs `self.vau` unchanged through a query world with
parts unknown (~650M steps; `make self-query` or
`bin/vau --steps=40000000000 examples/self-query.vau`, kept out of the default
suite). Core `test/query.vau` covers reads, `still?`, loops, branches and
effects; query-still? shares the read-row check from `reads.vau`. Vocabulary is
frozen: query answers with a value or sealed **open-code**, peval with a
**residual**; neither wraps the other.

Heavy research checks remain outside core scope with their step budgets:
`effects.vau` ~40B (`--steps=40000000000`), `check.vau` ~90B
(`--steps=90000000000`), and RAG `show.vau` behind the optional ext manifest.
They stay in the research prototypes directory, not the default suite. `peval`
memo keys and residual terms are frozen against caller mutation.

## Next steps

- [x] Known-length lists in `specialize`; pure primitives and core helpers
      derived from source; sealed Go door; deterministic benchmark gates.
- [x] Automatic bounded `$hot` call-shape specialization; wall-clock table;
      per-world door state/cache hardening; full core manifest at tower depth 2
      with sealed-ground, 210/210 bindings and budgeted conformance subset.
- [x] Query/peval vocabulary frozen (open-code vs residual); shared stillness
      rows; mutable term cache hardening; heavy checks budgeted out of core.
- [ ] Type systems and DSLs as ordinary open vau fexprs over this core.

## Layout

- `src/kernel/` — evaluator, core forms, docs/prose.
- `src/lib/` — basics, reads, lists, vectors, ports, traces, cost, errors,
  strands, actors, guards/fusion/peval, `open.vau` (open/held/specialize) and
  `derive.vau` (source/derivation/door pipeline), query,
  tensor/autodiff/learning, modules.
- `src/modules/` — lists, text, changes/git-changes.
- `src/seed/` — Go host/primitive floor, sealed door state, bootstrap/seed
  oracle, conformance runner, merge driver, tower tests.
- `vau.vau` — core manifest.
- `test/` — suites; `test/conformance/` — R-1RK records and klisp corpus.
- `bench/`, `examples/` — runnable programs and wall harness (`bench/wall.sh`,
  `bin/vau bench-wall`).

Apps live in sibling repos: `../apacheta` (desk/shell/agent/garden),
`../estela` (editor), `../brisa` (surface/span/render), `../press` (report).
Research prototypes live in `~/projects/vau/vau-research/prototypes/ext`.
No node, npm, or `package.json`.
