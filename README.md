# vau

vau is a self-hosted implementation of R-1RK Kernel with a Go bootstrap for actor scheduling.

The bet is that extending a language should feel like refining a dictionary, not swapping out the grammar. A new rule enters through a guard: a set that names the cases it admits. On those cases the rule has to agree with the evaluator that is already there, and outside the guard evaluation stays as it was. A refused fast path costs speed and never meaning.

## explicit evaluation

As in Kernel, combiners are first-class. Operatives take unevaluated operands and the call environment; applicatives take evaluated operands. Around that are lexical and dynamic environments, continuations and dynamic extents, keyed dynamic variables, encapsulation, `$let`/`$letrec`, and cycle-safe lists. R-1RK conformance is part of the test gate.

The evaluator stays small. A new feature is a value or a fexpr over the core, not a new evaluator case or a new primitive. That is also where actors sit: a port is a name a run waits on, `send` binds it once, and `run-actor` opens the boundary. Direct `eval` stays strict and never suspends; the Go host handles the scheduling.

The Go host boots through a small seed evaluator, then supplies primitives, I/O, the reader/printer, GC, and the sealed fast door. `src/kernel/self.vau` is the semantic authority. `--seed` runs the Go evaluator alone as the bootstrap check and measurement oracle; core conformance goes through the vau evaluator.

## fast path, same meaning

Pure functions specialize from source and run through the sealed Go door. Unknown reads, changed bindings, effects, mutable arguments, non-primary values, and errors fall back to plain eval.

Partial evaluation runs on the same admission rule. It leaves unknown guards open, tracks the names an answer rests on (its read set), shares stillness checks, and returns open code instead of guessing. Guards are sets; `guard-within?` compares them. Types and language layers are ordinary vau fexprs over the core, not a separate checker: partial evaluation erases the checks that have settled and leaves the open ones as runtime guards.

## run

```
make
bin/vau eval '(+ 1 2)'
bin/vau FILE
bin/vau test
make test
make conformance
make bench
make self-query
```

No Node, npm, or `package.json`: one Go program and vau source. Core suites, Go tests, conformance records, and bench gates pass. Bench steps are deterministic; wall times are local and not gates. Heavy research checks stay outside the default suite, and conformance is not formally certified.

## layout and state

`src/kernel` holds the evaluator and core forms, `src/lib` the libraries (actors, guards, open/derive/peval, fusion, query, tensor, diff, learn), `src/modules` small standalone modules, and `src/seed` the Go host. The desk, editor, browser surface, and report typesetting live in sibling repos: `apacheta`, `estela`, `brisa`, and `press`.

Open work: a small typed layer over guards, lazy opening of pure primitives with a one-time definition index, consolidated tensor/autodiff/ML with host-backed storage and compiled training steps, and a sweep of stray helpers and old stage code.
