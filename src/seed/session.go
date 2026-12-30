package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

// A session is one resident vau shared by its clients.  A request
// and its answer are one line of JSON each: {id, source} evaluates
// forms in the session's environment and answers {id, ok, output, problem?,
// detail?}; json:true adds the value as JSON; {op:"reset"} starts again;
// {op:"ping"} reports the server.

// How long a request keeps running once its client has gone.
const abandonAfter = 2 * time.Second

// interrupted asks the running evaluation to stop; step looks at it now and then.
var interrupted atomic.Bool

type session struct {
	busy    sync.Mutex // held while vau runs
	root    string
	socket  string
	started time.Time
	w       *world
	top     *Encap
}

type sessionReply struct {
	ID       json.RawMessage `json:"id"`
	OK       bool            `json:"ok"`
	Output   string          `json:"output"`
	Problem  string          `json:"problem,omitempty"`
	Detail   string          `json:"detail,omitempty"`
	Read     bool            `json:"read,omitempty"`
	JSON     json.RawMessage `json:"json,omitempty"`
	Pid      int             `json:"pid,omitempty"`
	UptimeMs *int64          `json:"uptimeMs,omitempty"`
}

// attempt runs f and answers the problem that stopped it, if any.
func attempt(f func()) (p *Problem) {
	defer func() {
		if r := recover(); r != nil {
			var ok bool
			if p, ok = r.(*Problem); !ok {
				panic(r)
			}
			drop(0)
		}
	}()
	f()
	return nil
}

// detail is the printed problem, when it says more than the message.
func (p *Problem) detail() string {
	if s, ok := p.value.(*Str); p.value == nil || ok && s.text == p.msg {
		return ""
	}
	return print(p.value)
}

func newSession(root, socket string) *session {
	return &session{root: root, socket: socket, started: time.Now()}
}

// boot loads the manifest and an optional prelude.  If a file fails, the
// session keeps what it had.
func (s *session) boot() *Problem {
	old := map[*Sym]Value{}
	for _, sym := range symtab {
		old[sym], sym.ground = sym.ground, nil
	}
	oldWorld, oldTop := s.w, s.top
	p := attempt(func() {
		s.w = loadAll(s.root)
		s.top = s.w.eval(readAll("(make-kernel-standard-environment)")[0], s.w.ground).(*Encap)
		fact := func(k string, v Value) Value { return cons(constStr(k), v) }
		facts := list(
			fact("pid", integer(int64(os.Getpid()))),
			fact("root", constStr(s.root)),
			fact("socket", constStr(s.socket)),
			fact("started", constStr(s.started.UTC().Format("2006-01-02T15:04:05.000Z"))))
		s.w.eval(list(intern("$define!"), intern("session-facts"), list(intern("$quote"), facts)), s.top)
		prelude := filepath.Join(s.root, "src", "prelude.vau")
		if _, err := os.Stat(prelude); err == nil {
			s.w.load(prelude, s.top)
		}
	})
	if p != nil {
		for _, sym := range symtab {
			sym.ground = old[sym]
		}
		s.w, s.top = oldWorld, oldTop
	}
	return p
}

func (s *session) evaluate(source string, wantJSON bool) (r sessionReply) {
	var program []Value
	if p := attempt(func() { program = readAll(source) }); p != nil {
		return sessionReply{Problem: p.msg, Read: true}
	}
	var last Value
	p := attempt(func() {
		for _, f := range program {
			if v := s.w.eval(f, s.top); v != Value(Inert) {
				last = v
			}
		}
	})
	if p != nil {
		return sessionReply{Problem: p.msg, Detail: p.detail()}
	}
	r.OK = true
	if last != nil {
		r.Output = print(last)
	}
	if wantJSON {
		r.JSON = json.RawMessage("null")
		if last != nil {
			attempt(func() {
				var b strings.Builder
				writeJSON(&b, last, map[*Pair]bool{})
				r.JSON = json.RawMessage(b.String())
			})
		}
	}
	return r
}

// answer handles one line.  gone closes when the client has left.
func (s *session) answer(line []byte, gone <-chan struct{}) sessionReply {
	var q map[string]json.RawMessage
	if json.Unmarshal(line, &q) != nil {
		return sessionReply{ID: json.RawMessage("null"), Problem: "malformed request"}
	}
	id := q["id"]
	if id == nil {
		id = json.RawMessage("null")
	}
	field := func(name string) (text string) {
		json.Unmarshal(q[name], &text)
		return
	}
	flag := func(name string) (on bool) {
		json.Unmarshal(q[name], &on)
		return
	}
	if field("op") == "ping" {
		up := time.Since(s.started).Milliseconds()
		return sessionReply{ID: id, OK: true, Output: "pong", Pid: os.Getpid(), UptimeMs: &up}
	}

	s.busy.Lock()
	defer s.busy.Unlock()
	interrupted.Store(false)
	done := make(chan struct{})
	var watching sync.WaitGroup
	watching.Go(func() {
		select {
		case <-done:
			return
		case <-gone:
		}
		select {
		case <-done:
		case <-time.After(abandonAfter):
			interrupted.Store(true)
		}
	})
	defer watching.Wait()
	defer close(done)

	if field("op") == "reset" || flag("reset") {
		if p := s.boot(); p != nil {
			return sessionReply{ID: id, Problem: "reset: " + p.msg, Detail: p.detail()}
		}
		return sessionReply{ID: id, OK: true, Output: "reset"}
	}
	r := s.evaluate(field("source"), flag("json"))
	r.ID = id
	return r
}

// talk answers the lines of one client in order.
func (s *session) talk(in io.Reader, out io.Writer) {
	gone := make(chan struct{})
	lines := make(chan []byte, 64)
	go func() {
		r := bufio.NewReader(in)
		for {
			line, err := r.ReadBytes('\n')
			if len(strings.TrimSpace(string(line))) > 0 {
				lines <- line
			}
			if err != nil {
				close(gone)
				close(lines)
				return
			}
		}
	}()
	enc := json.NewEncoder(out)
	enc.SetEscapeHTML(false)
	for line := range lines {
		enc.Encode(s.answer(line, gone)) // a client may have left; the session goes on
	}
}

func defaultSocket() string {
	if p := strings.TrimSpace(os.Getenv("VAU_SESSION_SOCK")); p != "" {
		return p
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".vau", "session.sock")
}

func sessionFail(p *Problem) {
	exit(1, strings.TrimSpace("vau serve: "+p.msg+" "+p.detail()))
}

func sessionMain(args []string) {
	socket := defaultSocket()
	stdio := false
	for i := 0; i < len(args); i++ {
		switch {
		case args[i] == "--stdio":
			stdio = true
		case args[i] == "--socket" && i+1 < len(args):
			i++
			socket = args[i]
		default:
			exit(2, "usage: vau serve [--socket PATH | --stdio]")
		}
	}
	root := findRoot()
	if stdio {
		go endWithParent()
		s := newSession(root, "")
		if p := s.boot(); p != nil {
			sessionFail(p)
		}
		s.talk(os.Stdin, os.Stdout)
		return
	}

	os.MkdirAll(filepath.Dir(socket), 0o755)
	// One server at a time: apps that start together may each start one.
	lock, err := os.OpenFile(socket+".lock", os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		exit(1, "vau serve:", err)
	}
	taken := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil
	if c, err := net.DialTimeout("unix", socket, 400*time.Millisecond); err == nil {
		c.Close()
		taken = true
	}
	if taken {
		fmt.Printf("vau serve: already running at %s\n", socket)
		return
	}
	s := newSession(root, socket)
	if p := s.boot(); p != nil {
		sessionFail(p)
	}
	os.Remove(socket)
	server, err := net.Listen("unix", socket)
	if err != nil {
		exit(1, "vau serve:", err)
	}
	os.Chmod(socket, 0o600)
	fmt.Printf("vau serve: listening at %s\n", socket)
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)
	go func() {
		<-stop
		os.Remove(socket)
		os.Exit(0)
	}()
	for {
		c, err := server.Accept()
		if errors.Is(err, net.ErrClosed) {
			return
		}
		if err != nil {
			time.Sleep(50 * time.Millisecond)
			continue
		}
		go func() {
			defer c.Close()
			s.talk(c, c)
		}()
	}
}

// endWithParent stops this program when the one that started it is gone, even
// in the middle of an evaluation.
func endWithParent() {
	parent := os.Getppid()
	for os.Getppid() == parent {
		time.Sleep(time.Second)
	}
	os.Exit(0)
}

// writeJSON writes a value as JSON: a list of pairs that begin
// with names is an object, () is null, and what JSON cannot say is null.
func writeJSON(b *strings.Builder, v Value, open map[*Pair]bool) {
	word := func(s string) {
		var q strings.Builder
		e := json.NewEncoder(&q)
		e.SetEscapeHTML(false)
		e.Encode(s)
		b.WriteString(strings.TrimSuffix(q.String(), "\n"))
	}
	switch v := v.(type) {
	case *Str:
		word(v.text)
	case *Sym:
		word(v.name)
	case Char:
		word(string(rune(v)))
	case bool:
		fmt.Fprint(b, v)
	case Int, Flo, *big.Int, *big.Rat:
		if isInfinite(v) {
			b.WriteString("null")
		} else {
			b.WriteString(decimal(float(v)))
		}
	case *Pair:
		if open[v] {
			fail("json: cyclic list")
		}
		open[v] = true
		defer delete(open, v)
		var items []Value
		seen := map[*Pair]bool{}
		var x Value = v
		for {
			p, ok := x.(*Pair)
			if !ok {
				break
			}
			if seen[p] {
				fail("json: cyclic list")
			}
			seen[p] = true
			items = append(items, p.car)
			x = p.cdr
		}
		if x != Value(Nil) {
			items = []Value{v.car, v.cdr}
		} else if names, values, ok := record(items); ok {
			b.WriteByte('{')
			for i, name := range names {
				if i > 0 {
					b.WriteByte(',')
				}
				word(name)
				b.WriteByte(':')
				writeJSON(b, values[name], open)
			}
			b.WriteByte('}')
			return
		}
		b.WriteByte('[')
		for i, x := range items {
			if i > 0 {
				b.WriteByte(',')
			}
			writeJSON(b, x, open)
		}
		b.WriteByte(']')
	default:
		b.WriteString("null")
	}
}

// record reads items as (name . value) pairs; a later pair wins.
func record(items []Value) (names []string, values map[string]Value, ok bool) {
	values = map[string]Value{}
	for _, x := range items {
		p, isPair := x.(*Pair)
		if !isPair {
			return nil, nil, false
		}
		var name string
		switch k := p.car.(type) {
		case *Str:
			name = k.text
		case *Sym:
			name = k.name
		default:
			return nil, nil, false
		}
		if _, dup := values[name]; !dup {
			names = append(names, name)
		}
		values[name] = p.cdr
	}
	return names, values, true
}
