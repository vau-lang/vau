# vau

vau is a small Kernel (R-1RK) language: a tiny evaluator written in itself,
with a derived fast path. One Go host (`bin/vau`) runs the evaluator and the
source it loads. It follows Kernel/Vau and Kraken.

## What it is

- **Small core.** Operatives and applicatives, lexical and dynamic
  environments, continuations and dynamic extents, keyed variables,
  encapsulation, guards, `$let`/`$letrec`, and cycle-safe lists. The core is
  written in Kernel, and R-1RK conformance is a checked gate.
- **Derived fast path.** Pure functions are specialized from source and run
  through a sealed Go door. Unknown reads, changed bindings, effects, mutable
  arguments, non-primary values and errors fall back to plain evaluation.
- **Partial evaluation.** Guards can be left unknown, with read sets, shared
  stillness checks and open-code answers. Language layers and type systems are
  ordinary vau fexprs over the core.
- **One semantic authority.** The Go host supplies the primitive floor, I/O
  and the fast door. The Go evaluator is only a bootstrap and measurement
  oracle.

## Run

```
make                 # build bin/vau
bin/vau eval '(+ 1 2)'
bin/vau FILE         # a program with the core manifest
bin/vau test         # core suites in test/
make test            # go vet + go test + bin/vau test
make conformance     # R-1RK records
make bench           # deterministic steps + wall-clock report
make self-query      # heavy query example, outside the default suite
```

The core suites, Go tests, conformance records and benchmark gates pass.
Benchmark steps are deterministic; wall times are local and not gates. Heavy
research checks stay outside the default suite, and the conformance suite is
not formally certified.

## Next steps

- [ ] Type systems and DSLs as ordinary open vau fexprs over the core: types
      are set-valued guards, not a separate checker. Subtyping is guard
      containment (`guard-within?`); a layer attaches, propagates and refines
      its guards, and partial evaluation erases settled checks while leaving
      open ones as runtime guards.
- [ ] Consolidate tensor, autodiff and ML layers: shared operations, shape
      checks, host-backed storage, compiled training steps, and benchmarks.
- [ ] Lazy/on-demand pure primitive opening plus a one-time definition index:
      `open-pure-primitives!` eagerly guard-checks every primitive; lazy
      opening should cut typical startup, with purity-proof caching as the
      next lever.
- [ ] Sweep stray and unloaded bits, unused helpers and old stage code.
