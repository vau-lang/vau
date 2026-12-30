# vau is one Go program and vau source.  There is no node, npm, or package.json.

build:
	go build -C src/seed -o ../../bin/vau .
	@git config merge.vau.name "join by definition" 2>/dev/null && git config merge.vau.driver "$$MERGE" || true

# How git joins two versions of a .vau file.  It runs at the top of the work tree.
export MERGE = if [ -x bin/vau ]; then bin/vau merge %O %A %B %P; else git merge-file %A %O %B; fi

test: build
	cd src/seed && go vet . && go test .
	bin/vau test

conformance: build
	bin/vau conformance

REPS ?= 5

bench: build
	bin/vau test bench
	@echo "bench/fib.fast.vau (plain fast):"
	@bin/vau bench/fib.fast.vau
	@echo "bench/fib.auto.vau (automatic hot path):"
	@bin/vau bench/fib.auto.vau
	@echo "bench/fib.seed.vau (seed steps):"
	@bin/vau --seed --count bench/fib.seed.vau
	@echo "bench/lookup.fast.vau (plain fast):"
	@bin/vau bench/lookup.fast.vau
	@echo "bench/lookup.seed.vau (seed steps):"
	@bin/vau --seed --count bench/lookup.seed.vau
	@echo "wall clock (min/median seconds, REPS=$(REPS)):"
	@bin/vau bench-wall $(REPS)

PREFIX ?= $(HOME)/.local

install: build
	@mkdir -p $(PREFIX)/bin
	ln -sf $(CURDIR)/bin/vau $(PREFIX)/bin/vau

# The history of FILE on this branch as changes to its definitions, kept as commits
# under refs/vau/FILE.  It writes no other ref, and each run makes the same commits.
FILE ?= src/kernel/core-self.vau

changes: build
	@mkdir -p build/changes
	@git log --reverse --first-parent --format='%H %ct %s' -- $(FILE) | sed 's/[\\"]/\\&/g' | \
	  { n=0; echo '("$(FILE)"'; while read -r id at says; do n=$$((n+1)); \
	    git show "$$id:$(FILE)" > build/changes/$$n || exit 1; \
	    echo "(\"build/changes/$$n\" $$at \"$$says\")"; done; echo ')'; } > build/changes/list.vau
	bin/vau --steps=20000000000 --out build/changes/stream src/modules/history.vau
	git fast-import --quiet --done < build/changes/stream
	@git for-each-ref --format='%(objectname:short) %(refname)' refs/vau/$(FILE)

bench-wall: build
	bin/vau bench-wall $(REPS)

self-query: build
	bin/vau --steps=40000000000 examples/self-query.vau

.PHONY: build test conformance bench bench-wall self-query install changes
