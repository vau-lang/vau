package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"
)

// The host side of src/ext/nu.vau and form-actor.vau:
//
//	(%act-host "parse" LINE)      -> (#t (shape text) ...), or (#f why); nothing runs
//	(%act-host "run" LINE)        -> (#t value), or (#f what nu said)
//	(%act-host "data" JSON)       -> (#t value), or (#f why)
//	(%act-host "keep" FILE TEXT)  -> (#t), or (#f why); the file is whole at any time,
//	                                 and only its owner can read it

const nuTime, nuBytes = 2 * time.Minute, 4 << 20

// Both the parse for the rule and the one before a run are of this.  The line comes
// in the environment, so it is never a part of the script.
const nuParse = `let l = $env.VAU_NU_LINE
{error: ((ast $l --json).error | into string), tokens: (ast $l --flatten --json | from json | select shape content)} | to json --raw`

var secret = regexp.MustCompile(`(?i)KEY|TOKEN|SECRET|PASSW|CREDENTIAL|AUTH`)

func nuExec(script string, more ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), nuTime)
	defer cancel()
	c := exec.CommandContext(ctx, "nu", "--no-config-file", "-c", script)
	for _, v := range os.Environ() { // what a line answers may go to a model
		if name, _, _ := strings.Cut(v, "="); !secret.MatchString(name) {
			c.Env = append(c.Env, v)
		}
	}
	c.Env = append(c.Env, more...)
	c.SysProcAttr = &syscall.SysProcAttr{Setpgid: true} // so that what it started ends too
	c.Cancel = func() error { return syscall.Kill(-c.Process.Pid, syscall.SIGKILL) }
	c.WaitDelay = time.Second
	var out, said bytes.Buffer
	c.Stdout, c.Stderr = &out, &said
	err := c.Run()
	switch {
	case ctx.Err() != nil:
		return nil, errors.New("stopped after " + nuTime.String())
	case errors.Is(err, exec.ErrNotFound):
		return nil, errors.New("nu is not on the path")
	case err != nil:
		return nil, errors.New(first(strings.TrimSpace(said.String()+out.String()), err.Error()))
	case out.Len() > nuBytes:
		return nil, errors.New("the answer is too long; ask for less of it")
	}
	return out.Bytes(), nil
}

func nuTokens(line string) (Value, error) {
	out, err := nuExec(nuParse, "VAU_NU_LINE="+line)
	if err != nil {
		return nil, err
	}
	var got struct {
		Error  string
		Tokens []struct{ Shape, Content string }
	}
	if err := json.Unmarshal(out, &got); err != nil {
		return nil, err
	}
	if got.Error != "null" && got.Error != "" {
		return nil, errors.New("does not parse: " + oneLine(got.Error))
	}
	tokens := []Value{true}
	for _, t := range got.Tokens {
		tokens = append(tokens, list(constStr(strings.TrimPrefix(t.Shape, "shape_")), constStr(t.Content)))
	}
	return list(tokens...), nil
}

func nuRun(line string) (Value, error) {
	// A line that does not parse alone could end the block it is put in.
	if _, err := nuTokens(line); err != nil {
		return nil, err
	}
	out, err := nuExec("do {\n" + line + "\n} | to json --raw")
	if err != nil {
		return nil, err
	}
	v, err := jsonValue(out)
	if err != nil {
		return nil, err
	}
	return list(true, v), nil
}

// jsonValue is JSON as vau has it, like llm-parse-json: an object is a list of pairs.
func jsonValue(text []byte) (Value, error) {
	d := json.NewDecoder(bytes.NewReader(text))
	d.UseNumber()
	var value func() (Value, error)
	value = func() (Value, error) {
		t, err := d.Token()
		if err != nil {
			return nil, err
		}
		switch t := t.(type) {
		case string:
			return constStr(t), nil
		case bool:
			return t, nil
		case json.Number:
			return parseNumber(string(t), 10), nil
		case json.Delim:
			var all []Value
			for d.More() {
				var key Value
				if t == '{' {
					k, err := d.Token()
					if err != nil {
						return nil, err
					}
					key = constStr(k.(string))
				}
				v, err := value()
				if err != nil {
					return nil, err
				}
				if key != nil {
					v = cons(key, v)
				}
				all = append(all, v)
			}
			_, err := d.Token()
			return list(all...), err
		}
		return Nil, nil
	}
	return value()
}

func keepFile(path, text string) (Value, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	if err := os.WriteFile(path+".new", []byte(text), 0o600); err != nil {
		return nil, err
	}
	return list(true), os.Rename(path+".new", path)
}

func defineActs() {
	arity(1, "%act-host", "shape: %act-host", func(args []Value) Value {
		var a []string
		for _, x := range toSlice(args[0]) {
			a = append(a, text("%act-host", x).text)
		}
		var v Value
		var err error
		switch {
		case len(a) == 2 && a[0] == "parse":
			v, err = nuTokens(a[1])
		case len(a) == 2 && a[0] == "run":
			v, err = nuRun(a[1])
		case len(a) == 2 && a[0] == "data":
			if v, err = jsonValue([]byte(a[1])); err == nil {
				v = list(true, v)
			}
		case len(a) == 3 && a[0] == "keep":
			v, err = keepFile(a[1], a[2])
		default:
			fail("shape: %act-host")
		}
		if err != nil {
			return list(false, constStr(err.Error()))
		}
		return v
	})
}
