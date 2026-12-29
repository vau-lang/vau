package main

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"runtime/debug"
	"strconv"
	"strings"
)

const usage = `vau

usage: vau                    launch the whole desk in Rex (editor, desk, shell)
       vau [options] FILE...    run programs
       vau test [NAME...]       run the suites in test/, or the named ones
       vau conformance          check the R-1RK gates (--write renews the records)

the shared session, started when needed:
       vau eval SOURCE          evaluate in it
       vau entry                a prompt on it
       vau status | reset | serve [--socket PATH | --stdio]

on their own:
       vau scene [--print]      play the demo timeline
       vau trees [--print] [--fold] [--values] FILE
                                draw a program beside its run, move by move
       vau trees --calls FILE   list the run's calls, each with its number
       vau trees --card N FILE  one call: arguments, definition, answer, calls made
       vau trees --ask "" FILE  find a wrong call; it prints the line to run next
       vau propose FILE OLD NEW [WHY]
                                offer the person one change; FILE alone
                                tells how it was answered, --drop FILE takes it back
       vau keys [PLACE...]      what each key does, from src/ext/keys.vau
       vau apacheta [LINE]      the desk and the shell on one line: ( runs vau, words look for
                                panes, tasks, and changes; vau desk is its screen
       vau merge BASE OURS THEIRS [NAME]
                                join two versions of a .vau file by definition, into OURS;
                                git merges with it, once make has run
       vau model [NAME/ID]      the models that answer, on this machine or by an API; or
                                choose the one that the actor asks
       vau record               keep accepted changes under refs/vau; it runs by itself
       vau flow                 flow actors, what they did, shots, and the clipboard
       vau locus | editor       run vau-editor, the editor, which has its own repo

options:
  --no-core     run without the vau.vau manifest
  --steps=N     set the evaluator step budget (default 500000000; Infinity for none)
  --out FILE    write the last result string raw to FILE
  --raw         write the last result string raw to stdout
  --count       write the step count to stderr
  -h, --help    show this help

$VAU_ROOT names vau's own folder; without it, the folders above this program
are searched for vau.vau.  $VAU_MANIFESTS lists extra manifest files.

low level:
  --self        load the evaluator and only the files named here
  --load FILE   load a file into the private environment, then publish it
  --public FILE load a file into the ground environment
  --seed        evaluate the files on the seed alone, without self.vau`

func exit(code int, words ...any) {
	fmt.Fprintln(os.Stderr, words...)
	os.Exit(code)
}

// findRoot answers the folder that holds vau.vau.
func findRoot() string {
	if r := strings.TrimSpace(os.Getenv("VAU_ROOT")); r != "" {
		return r
	}
	if exe, err := os.Executable(); err == nil {
		if real, err := filepath.EvalSymlinks(exe); err == nil {
			exe = real
		}
		for dir := filepath.Dir(exe); ; dir = filepath.Dir(dir) {
			if _, err := os.Stat(filepath.Join(dir, "vau.vau")); err == nil {
				return dir
			}
			if dir == filepath.Dir(dir) {
				break
			}
		}
	}
	exit(2, "vau: cannot find vau.vau; set VAU_ROOT")
	return ""
}

func manifestFiles(files []string) []string {
	var out []string
	pattern := regexp.MustCompile(`"([^"]+\.vau)"`)
	for _, file := range files {
		s, err := readText(file)
		if err != nil {
			exit(1, "vau: "+err.Error())
		}
		dir := filepath.Dir(file)
		for _, m := range pattern.FindAllStringSubmatch(s, -1) {
			if m[1] == "src/kernel/self.vau" {
				continue
			}
			if filepath.IsAbs(m[1]) {
				out = append(out, filepath.Clean(m[1]))
			} else {
				out = append(out, filepath.Join(dir, m[1]))
			}
		}
	}
	return out
}

func manifest(root string) []string {
	files := []string{filepath.Join(root, "vau.vau")}
	if extra := strings.TrimSpace(os.Getenv("VAU_MANIFESTS")); extra != "" {
		for _, item := range filepath.SplitList(extra) {
			if item = strings.TrimSpace(item); item != "" {
				abs, err := filepath.Abs(item)
				if err != nil {
					exit(1, "vau: "+err.Error())
				}
				files = append(files, abs)
			}
		}
	}
	return manifestFiles(files)
}

// appsManifest lists optional surface and application modules staged in this
// repository.  Plain programs and the core conformance gate do not load it.
func appsManifest(root string) []string {
	path := filepath.Join(root, "apps.vau")
	if _, err := os.Stat(path); err != nil {
		return nil
	}
	return manifestFiles([]string{path})
}

// world is a loaded evaluator: ev, the public ground, and the private
// environment that the core and its libraries load into.
type world struct {
	env     *Env
	ev      *Comb
	ground  *Encap
	private *Encap
}

func (w *world) eval(form Value, env *Encap) Value { return apply(w.ev, list(form, env), w.env) }

func forms(path string) []Value {
	s, err := readText(path)
	if err != nil {
		panic(&Problem{msg: fileError(err, path)})
	}
	return readAll(s)
}

func newWorld(root string) *world {
	w := &world{env: makeGround()}
	for _, f := range forms(filepath.Join(root, "src/kernel/self.vau")) {
		eval(f, w.env)
	}
	w.ev = intern("ev").ground.(*Comb)
	w.ground = intern("%ground").ground.(*Encap)
	w.private = intern("%load-env").ground.(*Encap)
	// src/lib/modules.vau finds its files from here, whatever the working directory.
	w.eval(list(intern("$define!"), intern("%vau-root"), constStr(root)), w.private)
	return w
}

func (w *world) load(path string, env *Encap) {
	for _, f := range forms(path) {
		w.eval(f, env)
	}
	if env == w.private {
		w.publish()
	}
}

// publish copies the public names of the private environment to the ground.
// Names that begin with % stay private.
func (w *world) publish() {
	to := w.ground.frame
	for p, ok := w.private.frame.record.car.(*Pair); ok; p, ok = p.cdr.(*Pair) {
		if c, ok := p.car.(*Pair); ok {
			if s, ok := c.car.(*Sym); ok && !strings.HasPrefix(s.name, "%") {
				to.bind(s, c.cdr)
			}
		}
	}
}

func loadFiles(root string, files []string, w *world) *world {
	for _, f := range files {
		rel, _ := filepath.Rel(root, f)
		if rel == "src/kernel/core-self.vau" || strings.HasPrefix(rel, "src/lib/") {
			w.load(f, w.private)
		} else {
			w.load(f, w.ground)
		}
	}
	return w
}

// loadCore loads only the language manifest.
func loadCore(root string) *world {
	w := newWorld(root)
	return loadFiles(root, manifest(root), w)
}

// loadAll loads the language manifest and the optional staged applications.
func loadAll(root string) *world {
	w := newWorld(root)
	loadFiles(root, manifest(root), w)
	return loadFiles(root, appsManifest(root), w)
}

type options struct {
	self, seed, noCore, raw, count bool
	out                            string
	load, public, files            []string
}

func parseArgs(args []string) options {
	var o options
	stepsGiven := false
	for i := 0; i < len(args); i++ {
		name, val, inline := strings.Cut(args[i], "=")
		value := func() string {
			if !inline {
				if i++; i < len(args) {
					val = args[i]
				}
			}
			if val == "" {
				exit(2, "vau: "+name+" needs FILE")
			}
			return val
		}
		switch name {
		case "-h", "--help":
			fmt.Println(usage)
			os.Exit(0)
		case "--self":
			o.self = true
		case "--seed":
			o.seed = true
		case "--no-core":
			o.noCore = true
		case "--raw":
			o.raw = true
		case "--count":
			o.count = true
		case "--steps":
			stepsGiven = true
			n, err := strconv.ParseFloat(val, 64)
			if err != nil {
				exit(2, "vau: --steps needs a number")
			}
			if n < math.MaxInt64 {
				stepLimit = int64(n)
			}
		case "--out":
			o.out = value()
		case "--load":
			o.load = append(o.load, value())
		case "--public":
			o.public = append(o.public, value())
		default:
			o.files = append(o.files, args[i])
		}
	}
	// The largest suite takes about 110M steps.  Without a limit, a loop spins forever.
	if !o.self && !stepsGiven {
		stepLimit = 500_000_000
	}
	return o
}

func run(o options) (code int) {
	defer func() {
		if r := recover(); r != nil {
			p, ok := r.(*Problem)
			if !ok {
				panic(r)
			}
			fmt.Fprintln(os.Stderr, "vau: "+p.msg)
			if d := p.detail(); d != "" {
				fmt.Fprintln(os.Stderr, "  "+d)
			}
			if p.budget {
				fmt.Fprintln(os.Stderr, "vau: steps", steps)
			}
			code = 1
		}
		if o.count {
			fmt.Fprintln(os.Stderr, "STEPS", steps)
		}
	}()
	if o.seed {
		env := makeGround()
		for _, path := range o.files {
			for _, f := range forms(path) {
				if v := eval(f, env); v != Value(Inert) {
					fmt.Println(print(v))
				}
			}
		}
		return 0
	}
	root := findRoot()
	if !o.self && !o.noCore {
		o.load = append(manifest(root), o.load...)
	}
	w := newWorld(root)
	for _, f := range o.load {
		w.load(f, w.private)
	}
	for _, f := range o.public {
		w.load(f, w.ground)
	}
	// Programs run in a child of the ground, never in the ground itself
	// (R-1RK 3.2, 3.3): their definitions cannot change vau's own names.
	top := w.eval(readAll("(make-environment (($vau () e e)))")[0], w.ground).(*Encap)
	quiet := o.raw || o.out != ""
	var last Value
	for _, path := range o.files {
		for _, f := range forms(path) {
			if v := w.eval(f, top); v != Value(Inert) {
				last = v
				if !quiet {
					fmt.Println(print(v))
				}
			}
		}
	}
	if !quiet {
		return 0
	}
	if last == nil {
		fmt.Fprintln(os.Stderr, "vau: no string result to write")
		return 1
	}
	s, ok := last.(*Str)
	if !ok {
		fmt.Fprintln(os.Stderr, "vau: last result is not a string")
		return 1
	}
	if o.raw {
		os.Stdout.WriteString(s.text)
	} else if err := os.WriteFile(o.out, []byte(s.text), 0o666); err != nil {
		fmt.Fprintln(os.Stderr, "vau: "+fileError(err, o.out))
		return 1
	}
	return 0
}

func main() {
	if len(os.Args) == 1 && filepath.Base(os.Args[0]) != "apacheta" {
		launchMain(nil)
		return
	}
	debug.SetGCPercent(400)
	debug.SetMaxStack(8 << 30)
	commands := map[string]func([]string){
		"root": func([]string) { fmt.Println(findRoot()) },
		"serve": sessionMain, "eval": evalMain,
		"entry":  func([]string) { entryMain() },
		"status": func([]string) { statusMain() },
		"reset":  func([]string) { resetMain() },
		"editor": editorMain, "locus": locusMain, "scene": sceneMain, "trees": treesMain, "desk": deskMain,
		"launch":   launchMain,
		"apacheta": apachetaMain, "record": recordMain, "merge": mergeMain, "model": modelMain, "propose": proposeMain, "keys": keysMain,
		"flow": func([]string) { editorMain([]string{"--actors"}) },
		"test": testMain, "conformance": conformanceMain,
	}
	if filepath.Base(os.Args[0]) == "apacheta" { // a link to this program
		apachetaMain(os.Args[1:])
		return
	}
	if len(os.Args) > 1 && commands[os.Args[1]] != nil {
		commands[os.Args[1]](os.Args[2:])
		return
	}
	o := parseArgs(os.Args[1:])
	if len(o.files) == 0 && len(o.load) == 0 {
		exit(2, usage)
	}
	os.Exit(run(o))
}
