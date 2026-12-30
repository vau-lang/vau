# vau
Vau is a general-purpose Lisp focused on semantic extensibility in order to harness first-class actors in a better runtime than Unix. Programming and machine learning should feel more like refining a dictionary, and not like fighting your files or reinventing the wheel. In vau, new rules enter under old guards: a set with well defined admission cases. This enables an online partial scheme that can continuously refine our interpreter, allowing actors&operators to adapt and re-derive the language as needed.

## Explicit evaluation
As in Kernel, combiners are first-class. Operatives take unevaluated operands and the call environment; applicatives take evaluated operands. Around that are lexical and dynamic environments, continuations and dynamic extents, keyed dynamic variables, encapsulation, `$let`/`$letrec`, and cycle-safe lists. R-1RK conformance is mechanically validated & full, including some optional modules and extensions of my own (my zany pdf submission isn't that pretty yet though, so we remain conformal in spirit).

Explicit eval stays strict and never suspends. The Go host boots through a small seed evaluator, then supplies primitives, the actor layer, I/O, the reader/printer, & GC.

## Partial evaluation
Partial evaluation leaves unknown guards open, tracks read sets, shares stillness checks, and returns open code. Pure functions specialize from source and run through Go. Unknown reads, changed bindings, effects, mutable arguments, non-primary values, and errors fall back to plain eval.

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

## Todos
- consolidated tensor/autodiff/ML code, use host-backed storage and a compiled training step ~ ml is slow rn
- sweep of stray helpers and old staging or bootstrapping code
