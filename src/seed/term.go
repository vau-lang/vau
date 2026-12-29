package main

import (
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"
	"unsafe"
)

// The terminal: raw mode, size, keys, and fixed-width text.

func ioctl(f *os.File, request uintptr, p unsafe.Pointer) bool {
	_, _, e := syscall.Syscall(syscall.SYS_IOCTL, f.Fd(), request, uintptr(p))
	return e == 0
}

func isTerminal(f *os.File) bool {
	var t syscall.Termios
	return ioctl(f, getTermios, unsafe.Pointer(&t))
}

// rawMode turns off echo and line editing until the answer is called.
func rawMode() (restore func()) {
	var old syscall.Termios
	if !ioctl(os.Stdin, getTermios, unsafe.Pointer(&old)) {
		return func() {}
	}
	t := old
	t.Iflag &^= syscall.BRKINT | syscall.ICRNL | syscall.INPCK | syscall.ISTRIP | syscall.IXON
	t.Cflag |= syscall.CS8
	t.Lflag &^= syscall.ECHO | syscall.ICANON | syscall.IEXTEN | syscall.ISIG
	t.Cc[syscall.VMIN], t.Cc[syscall.VTIME] = 1, 0
	ioctl(os.Stdin, setTermios, unsafe.Pointer(&t))
	return func() { ioctl(os.Stdin, setTermios, unsafe.Pointer(&old)) }
}

func screenSize() (cols, rows int) {
	var size struct{ rows, cols, x, y uint16 }
	ioctl(os.Stdout, syscall.TIOCGWINSZ, unsafe.Pointer(&size))
	cols, rows = int(size.cols), int(size.rows)
	if cols == 0 {
		cols, _ = strconv.Atoi(os.Getenv("COLUMNS"))
	}
	if rows == 0 {
		rows, _ = strconv.Atoi(os.Getenv("LINES"))
	}
	if cols <= 0 {
		cols = 80
	}
	if rows <= 0 {
		rows = 30
	}
	return
}

// readKeys names each key pressed: a character itself, or up, down, left,
// right, enter, tab, shift-tab, esc, backspace, quit (ctrl-c or end of input).
// Other control characters come as ctrl-a and so on, and with more keys held as
// shift-left, alt-left, cmd-s, or shift-cmd-z.  A terminal that was asked to also
// sends paste:TEXT, and the mouse: click, drag, wheel-up, and wheel-down, with the
// cell after them.
func readKeys() <-chan string {
	bytes := make(chan byte, 256)
	go func() {
		buf := make([]byte, 256)
		for {
			n, err := os.Stdin.Read(buf)
			for _, b := range buf[:n] {
				bytes <- b
			}
			if err != nil {
				close(bytes)
				return
			}
		}
	}()
	keys := make(chan string, 64)
	go func() {
		defer func() { keys <- "quit" }()
		// soon answers the next byte if it comes at once, as in an escape sequence.
		soon := func() (byte, bool) {
			select {
			case b, ok := <-bytes:
				return b, ok
			case <-time.After(35 * time.Millisecond):
				return 0, false
			}
		}
		pending, held := byte(0), false
		for {
			b, ok := pending, held
			held = false
			if !ok {
				if b, ok = <-bytes; !ok {
					return
				}
			}
			switch {
			case b == 0x1b:
				if b, ok = soon(); !ok {
					keys <- "esc"
				} else if b == 0x7f {
					keys <- "alt-backspace"
				} else if b != '[' && b != 'O' {
					keys <- "esc"
					pending, held = b, true
				} else {
					seq := ""
					for b, ok = soon(); ok && b < 0x40; b, ok = soon() {
						seq += string(rune(b))
					}
					if !ok {
						continue
					}
					if seq == "200" && b == '~' {
						keys <- "paste:" + pasted(bytes)
					} else if name := keyName(seq, b); name != "" {
						keys <- name
					}
				}
			case b == '\r' || b == '\n':
				keys <- "enter"
			case b == '\t':
				keys <- "tab"
			case b == 0x7f || b == '\b':
				keys <- "backspace"
			case b == 3:
				keys <- "quit"
			case b < ' ':
				keys <- "ctrl-" + string(rune('a'+b-1))
			case b < utf8.RuneSelf:
				keys <- string(rune(b))
			default:
				char := []byte{b}
				for !utf8.FullRune(char) {
					if b, ok = soon(); !ok {
						break
					}
					char = append(char, b)
				}
				keys <- string(char)
			}
		}
	}()
	return keys
}

// pasted reads up to the end of a paste.
func pasted(bytes <-chan byte) string {
	const end = "\x1b[201~"
	var text []byte
	for b := range bytes {
		if text = append(text, b); strings.HasSuffix(string(text), end) {
			text = text[:len(text)-len(end)]
			break
		}
	}
	return strings.ReplaceAll(strings.ReplaceAll(string(text), "\r\n", "\n"), "\r", "\n")
}

// keyName names the key of an escape sequence, or answers "".
func keyName(seq string, last byte) string {
	if at, ok := strings.CutPrefix(seq, "<"); ok {
		f := strings.Split(at, ";")
		what := map[string]string{"0": "click", "32": "drag", "64": "wheel-up", "65": "wheel-down"}[f[0]]
		if what == "" || last != 'M' || len(f) < 3 {
			return ""
		}
		return what + " " + f[1] + " " + f[2]
	}
	f := strings.Split(seq+";", ";")
	name := map[byte]string{'A': "up", 'B': "down", 'C': "right", 'D': "left", 'H': "home", 'F': "end", 'Z': "shift-tab"}[last]
	switch last {
	case '~':
		name = map[string]string{"1": "home", "7": "home", "4": "end", "8": "end", "3": "delete", "5": "pageup", "6": "pagedown"}[f[0]]
	case 'u':
		code, _ := strconv.Atoi(strings.Split(f[0], ":")[0])
		if name = map[int]string{27: "esc", 13: "enter", 9: "tab", 127: "backspace"}[code]; name == "" && code > ' ' && code < 0xe000 {
			name = string(rune(code))
		}
	}
	held, _ := strconv.Atoi(strings.Split(f[1], ":")[0])
	if held--; name == "" || held <= 0 {
		return name
	}
	for _, m := range []struct {
		bit  int
		word string
	}{{8, "cmd-"}, {4, "ctrl-"}, {2, "alt-"}, {1, "shift-"}} {
		if held&m.bit != 0 {
			name = m.word + name
		}
	}
	if name == "ctrl-c" {
		return "quit"
	}
	return name
}

// screen is a full-window program's terminal.
type screen struct {
	keys    <-chan string
	resized chan os.Signal
	stop    chan os.Signal
	restore func()
	shown   string // what was painted last
	undo    string // turns off the modes asked for
}

func openScreen() *screen {
	s := &screen{resized: make(chan os.Signal, 1), stop: make(chan os.Signal, 1)}
	signal.Notify(s.resized, syscall.SIGWINCH)
	signal.Notify(s.stop, syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP)
	s.restore = rawMode()
	os.Stdout.WriteString("\x1b[?1049h\x1b[?25l")
	s.keys = readKeys()
	return s
}

// paint draws the whole screen at once, so that it does not flicker.
func (s *screen) paint(text string) {
	if text != s.shown {
		os.Stdout.WriteString("\x1b[?2026h\x1b[?25l\x1b[H\x1b[2J" + text + "\x1b[?2026l")
	}
	s.shown = text
}

// ask turns on terminal modes, and undoes them when the screen closes.
func (s *screen) ask(on, off string) {
	os.Stdout.WriteString(on)
	s.undo = off
}
func (s *screen) close() {
	os.Stdout.WriteString(s.undo + "\x1b[?25h\x1b[?1049l")
	s.restore()
}

func clipText(s string, cols int) string {
	if cols <= 0 {
		return ""
	}
	if r := []rune(s); len(r) > cols {
		return string(r[:cols])
	}
	return s
}
func fitText(s string, cols int) string {
	s = clipText(s, cols)
	return s + strings.Repeat(" ", max(0, cols-utf8.RuneCountInString(s)))
}
func ruleText(cols int) string { return strings.Repeat("─", max(0, cols)) }

// paneLines fits each line of text to cols.
func paneLines(text string, cols int) []string {
	lines := strings.Split(strings.TrimSuffix(text, "\n"), "\n")
	for i := range lines {
		lines[i] = fitText(lines[i], cols)
	}
	return lines
}
