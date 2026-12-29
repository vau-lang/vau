package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"
)

// vau test runs each suite in test/ as its own program.  A suite answers rows
// of (name value); it fails when it stops with an error or a row is #f.  Only
// failures are printed.

const suiteTimeout = 5 * time.Minute

var falseRow = regexp.MustCompile(`\([^\s()"]+ #f\)`)

func testMain(names []string) {
	root := findRoot()
	files, _ := filepath.Glob(filepath.Join(root, "test", "*.vau"))
	if len(names) > 0 {
		files = nil
		for _, n := range names {
			f := filepath.Join(root, "test", strings.TrimSuffix(filepath.Base(n), ".vau")+".vau")
			if _, err := os.Stat(f); err != nil {
				exit(2, "vau test: no suite", n)
			}
			files = append(files, f)
		}
	}
	self, err := os.Executable()
	if err != nil {
		exit(1, "vau test:", err)
	}
	started := time.Now()
	problems := make([]string, len(files))
	slots := make(chan bool, max(1, runtime.NumCPU()/2))
	var all sync.WaitGroup
	for i, f := range files {
		all.Go(func() {
			slots <- true
			defer func() { <-slots }()
			ctx, cancel := context.WithTimeout(context.Background(), suiteTimeout)
			defer cancel()
			c := exec.CommandContext(ctx, self, f)
			c.Dir = root
			c.Env = append(os.Environ(), "VAU_ROOT="+root, "VAU_MANIFESTS="+filepath.Join(root, "apps.vau"))
			out, err := c.CombinedOutput()
			rows := falseRow.FindAllString(string(out), 8)
			switch {
			case ctx.Err() != nil:
				problems[i] = "no answer in " + suiteTimeout.String()
			case len(rows) > 0:
				problems[i] = strings.Join(rows, " ")
			case err != nil:
				tail := strings.TrimSpace(string(out))
				problems[i] = err.Error() + "\n    " + strings.ReplaceAll(tail[max(0, len(tail)-600):], "\n", "\n    ")
			}
		})
	}
	all.Wait()
	for i, p := range problems {
		if p != "" {
			fmt.Printf("FAIL %s: %s\n", strings.TrimSuffix(filepath.Base(files[i]), ".vau"), p)
		}
	}
	failed := len(slices.DeleteFunc(problems, func(p string) bool { return p == "" }))
	fmt.Printf("%d of %d suites pass (%.0fs)\n", len(files)-failed, len(files), time.Since(started).Seconds())
	if failed > 0 {
		os.Exit(1)
	}
}
