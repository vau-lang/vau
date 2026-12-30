# vau
vau is a self-hosted implementation of R-1RK kernel with a Go bootstrap for actor-scheduling.

As in Kernel, vau has explicit evaluation: using operatives, applicatives, and combiners first-class. It has lexical and dynamic environments, dynamic extents, keyed dynamic variables, encapsulation, `$let`/`$letrec`, and cycle-safe lists.

Pure functions specialize from source while unknown reads, changed bindings, effects, mutable arguments, non-primary values and errors fall back to plain eval.

Partial evaluation is based on guarded set admission, and leaves unknown guards open, tracks read sets, shares stillness checks, and returns open code. Types or language layers are ordinary vau fexprs over the core.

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
