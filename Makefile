# vau is one Go program and vau source.  There is no node, npm, or package.json.

build:
	go build -C src/seed -o ../../bin/vau .
	@ln -sf vau bin/apacheta
	@git config merge.vau.name "join by definition" 2>/dev/null && git config merge.vau.driver "$$MERGE" || true

# How git joins two versions of a .vau file.  It runs at the top of the work tree.
export MERGE = if [ -x bin/vau ]; then bin/vau merge %O %A %B %P; else git merge-file %A %O %B; fi

test: build
	cd src/seed && go vet . && go test .
	bin/vau test

conformance: build
	bin/vau conformance

# The preview shows the Kernel Report beside this one.  An open page loads itself
# again when stamp.js changes, so stamp.js is copied last.
PREVIEW ?= /tmp/vau-preview

report: build
	@mkdir -p build
	@awk -f r1rk/report/sources.awk core-lines=src/kernel/core-self.vau self-lines=src/kernel/self.vau > build/sources.vau
	@date '+($$define! report-date "%-d %B %Y")%n($$define! report-stamp "%s")' >> build/sources.vau
	bin/vau --steps=2000000000 r1rk/report/build-vau-report.vau
	@if [ -d $(PREVIEW) ]; then cp r1rk/VAU-REPORT.html $(PREVIEW)/index.html && \
	  sed -n 's/.*report-stamp \(".*"\)).*/vauStamp(\1)/p' build/sources.vau > $(PREVIEW)/stamp.js; fi

# Build again after each change to a source of the report.
report-watch:
	@while :; do $(MAKE) report || true; touch build/watched; \
	  until [ -n "$$(find r1rk src/kernel -newer build/watched \( -name '*.vau' -o -name '*.awk' \))" ]; do sleep 1; done; done

# The turns taken on the Kernel Report, as a page: build/turns.html.
turns: build
	@mkdir -p build
	bin/vau r1rk/turn-page.vau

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

.PHONY: build test conformance report report-watch turns changes
