package main

import (
	"fmt"
	"math"
	"os"
	"strings"
	"time"
)

// vau scene plays a vau timeline.  A frame is a pure function of time, and
// sections are addressable pages.  --print writes every frame once.

type scenePlayer struct {
	frames []string
	names  []string
	times  []float64
	total  float64
	cols   int
	at     int
}

func (p *scenePlayer) time() float64 {
	return float64(p.at) * p.total / float64(max(1, len(p.frames)-1))
}

func (p *scenePlayer) section() (now int) {
	for i, t := range p.times {
		if t <= p.time() {
			now = i
		}
	}
	return now
}
func (p *scenePlayer) address() string {
	return fmt.Sprintf("address (%s %s)", p.names[p.section()], decimal(p.time()))
}

func (p *scenePlayer) text() string {
	lines := strings.Split(p.frames[p.at], "\n")
	var bar []string
	for i, n := range p.names {
		if i == p.section() {
			n = "[" + n + "]"
		} else {
			n = " " + n + " "
		}
		bar = append(bar, n)
	}
	lines = append(lines, strings.Join(bar, " "), p.address(), "space pause  n/p section  r restart  q quit")
	for i := range lines {
		lines[i] = fitText(lines[i], p.cols)
	}
	return strings.Join(lines, "\n") + "\n"
}

func (p *scenePlayer) jump(by int) {
	to := min(len(p.times)-1, max(0, p.section()+by))
	p.at = min(len(p.frames)-1, int(math.Floor(p.times[to]/p.total*float64(len(p.frames)-1)+0.5)))
}

func loadScene() *scenePlayer {
	w := loadAll(findRoot())
	env := w.child(w.ground)
	run := func(source string) Value {
		o := w.try(readAll(source)[0], env, 0)
		if o.status != "ok" {
			fail("scene: " + o.text)
		}
		return o.value
	}
	cols, _ := screenSize()
	p := &scenePlayer{cols: max(24, cols-4)}
	run("($define! tl (scene-demo-timeline))")
	p.total = float(run("(timeline-total tl)"))
	for _, s := range toSlice(run("(timeline-sections tl)")) {
		pair := toSlice(s)
		p.names = append(p.names, print(pair[0]))
		p.times = append(p.times, float(pair[1]))
	}
	count := max(6, int(math.Floor(p.total*1.1+0.5)))
	for f := range strings.SplitSeq(str(run(fmt.Sprintf("(timeline-frames tl %d %d)", count, p.cols))), "\f") {
		if f != "" {
			p.frames = append(p.frames, f)
		}
	}
	return p
}

func sceneMain(args []string) {
	if len(args) > 1 || len(args) == 1 && args[0] != "--print" {
		exit(2, "usage: vau scene [--print]")
	}
	var p *scenePlayer
	if e := attempt(func() { p = loadScene() }); e != nil {
		exit(1, "vau:", e.msg, e.detail())
	}
	if len(args) == 1 || !isTerminal(os.Stdout) || !isTerminal(os.Stdin) {
		for p.at = range p.frames {
			fmt.Printf("%s\n%s\n\n", p.frames[p.at], p.address())
		}
		return
	}
	s := openScreen()
	defer s.close()
	tick := time.Tick(350 * time.Millisecond)
	playing := true
	s.paint(p.text())
	for {
		select {
		case <-s.stop:
			return
		case <-s.resized:
		case <-tick:
			if !playing {
				continue
			}
			if p.at++; p.at == len(p.frames) {
				p.at--
				playing = false
				continue
			}
		case key := <-s.keys:
			switch key {
			case "q", "quit":
				return
			case " ":
				playing = !playing
			case "n":
				p.jump(1)
			case "p":
				p.jump(-1)
			case "r":
				p.at, playing = 0, true
			}
		}
		s.paint(p.text())
	}
}
