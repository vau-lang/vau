# vau

vau is a self-hosted kernel (r-1rk) language. the evaluator is written in the
same kernel it evaluates. the go host boots it.

boot works like this: the go host reads forms and runs the evaluator on a small
seed evaluator, just enough to load the kernel. after that, the core library,
the other libraries and programs run on the vau evaluator. the go host supplies
primitives, io, the reader/printer, gc and the sealed fast door; it does not run
the evaluator in normal use.

`--seed` runs the go evaluator alone as the bootstrap check and measurement
oracle. core conformance runs through the vau evaluator.

the core has operatives, applicatives, lexical and dynamic environments,
continuations, dynamic extents, keyed variables, encapsulation, guards,
`$let`/`$letrec`, and cycle-safe lists. r-1rk conformance is part of the test
gate.

pure functions specialize from source and run through a sealed go door.
unknown reads, changed bindings, effects, mutable arguments, non-primary values
and errors fall back to plain eval.

partial evaluation leaves unknown guards open, tracks read sets, shares
stillness checks, and returns open code. types and language layers are ordinary
vau fexprs over the core.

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

core suites, go tests, conformance records and bench gates pass. bench steps
are deterministic; wall times are local. heavy research checks stay outside
the default suite. conformance is not formally certified.

## next steps

- [ ] type systems and dsls as open fexprs. types are set-valued guards;
      subtyping is `guard-within?`. a layer attaches, propagates and refines
      guards; partial evaluation erases settled checks and leaves open ones as
      runtime guards.
- [ ] consolidate tensor, autodiff and ml: shared ops, shape checks,
      host-backed storage, compiled training steps, benchmarks.
- [ ] lazy/on-demand pure primitive opening plus a one-time definition index.
      `open-pure-primitives!` opens every primitive up front; lazy opening
      should cut typical startup, then purity-proof caching.
- [ ] sweep stray and unloaded bits, unused helpers and old stage code.

## open notes

- guards have the sets and `guard-within?`; query has primitive types, narrowing
  and open-code answers. no small typed layer yet.
- the tensor layer has shared ops. diff and learn still duplicate some. host
  storage, compiled training steps and benchmarks are open.
- the fib fast benchmark is about 15s locally, mostly eager opening.
- the apps moved to their own repos.
