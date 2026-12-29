package main

import (
	"fmt"
	"math/big"
	"strings"
)

func print(v Value) string {
	var b strings.Builder
	write(&b, v, map[*Pair]bool{})
	return b.String()
}

func write(b *strings.Builder, v Value, open map[*Pair]bool) {
	switch v := v.(type) {
	case *Pair:
		if open[v] {
			b.WriteString("#<cycle>")
			return
		}
		b.WriteByte('(')
		var added []*Pair
		var x Value = v
		for {
			p, ok := x.(*Pair)
			if !ok {
				if x != Value(Nil) {
					b.WriteString(" . ")
					write(b, x, open)
				}
				break
			}
			if open[p] {
				b.WriteString(" . #<cycle>")
				break
			}
			if p != v {
				b.WriteByte(' ')
			}
			open[p] = true
			added = append(added, p)
			write(b, p.car, open)
			x = p.cdr
		}
		b.WriteByte(')')
		for _, p := range added {
			delete(open, p)
		}
	case bool:
		if v {
			b.WriteString("#t")
		} else {
			b.WriteString("#f")
		}
	case Int, Flo, *big.Int, *big.Rat:
		b.WriteString(numberText(v, 10))
	case *Special:
		b.WriteString(v.text)
	case *Str:
		writeString(b, v.text)
	case Char:
		switch v {
		case '\n':
			b.WriteString(`#\newline`)
		case ' ':
			b.WriteString(`#\space`)
		case '\t':
			b.WriteString(`#\tab`)
		case '\r':
			b.WriteString(`#\return`)
		default:
			b.WriteString(`#\` + string(rune(v)))
		}
	case *Sym:
		if isIdentifier(v.name) {
			b.WriteString(v.name)
		} else {
			b.WriteString("#<symbol>")
		}
	case *Env:
		b.WriteString("#<environment>")
	case *Comb:
		switch v.kind {
		case kOp:
			b.WriteString("#<combiner:op>")
		case kAp:
			b.WriteString("#<combiner:ap>")
		case kPrim, kEval:
			b.WriteString("#<combiner:prim>")
		default:
			b.WriteString("#<combiner:primop>")
		}
	case *Encap:
		b.WriteString("#<encapsulation>")
	default:
		fmt.Fprintf(b, "#<%T>", v)
	}
}

func writeString(b *strings.Builder, s string) {
	b.WriteByte('"')
	for _, c := range s {
		switch c {
		case '"':
			b.WriteString(`\"`)
		case '\\':
			b.WriteString(`\\`)
		case '\n':
			b.WriteString(`\n`)
		case '\t':
			b.WriteString(`\t`)
		case '\r':
			b.WriteString(`\r`)
		case '\b':
			b.WriteString(`\b`)
		case '\f':
			b.WriteString(`\f`)
		default:
			if c < ' ' {
				fmt.Fprintf(b, `\u%04x`, c)
			} else {
				b.WriteRune(c)
			}
		}
	}
	b.WriteByte('"')
}
