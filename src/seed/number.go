package main

import (
	"math"
	"math/big"
	"math/bits"
	"slices"
	"strconv"
	"strings"
)

// Exact numbers are whole numbers or ratios in lowest terms, plus the two exact
// infinities.  Inexact numbers are float64, never NaN: a result with no primary
// value (R-1RK 12.2) is NoPrimary.

var smallInts [5120]Value

func init() {
	for i := range smallInts {
		smallInts[i] = Int(i - 1024)
	}
}

func integer(n int64) Value {
	if n >= -1024 && n < 4096 {
		return smallInts[n+1024]
	}
	return Int(n)
}
func bigInteger(n *big.Int) Value {
	if n.IsInt64() {
		return integer(n.Int64())
	}
	return n
}
func ratio(r *big.Rat) Value {
	if r.IsInt() {
		return bigInteger(new(big.Int).Set(r.Num()))
	}
	return r
}
func inexact(x float64) Value {
	if math.IsNaN(x) {
		return NoPrimary
	}
	return Flo(x)
}

// exactInf answers the sign of an exact infinity, or 0.
func exactInf(v Value) int {
	if v == Value(ExactPosInf) {
		return 1
	}
	if v == Value(ExactNegInf) {
		return -1
	}
	return 0
}
func infinity(sign int) Value {
	if sign > 0 {
		return ExactPosInf
	}
	return ExactNegInf
}

// rat answers the value of a finite exact number, or nil.
func rat(v Value) *big.Rat {
	switch v := v.(type) {
	case Int:
		return new(big.Rat).SetInt64(int64(v))
	case *big.Int:
		return new(big.Rat).SetInt(v)
	case *big.Rat:
		return v
	}
	return nil
}
func whole(v Value) *big.Int {
	switch v := v.(type) {
	case Int:
		return big.NewInt(int64(v))
	case *big.Int:
		return v
	case Flo:
		if x := float64(v); x == math.Trunc(x) && !math.IsInf(x, 0) {
			n, _ := new(big.Float).SetFloat64(x).Int(nil)
			return n
		}
	}
	return nil
}
func isExact(v Value) bool {
	switch v.(type) {
	case Int, *big.Int, *big.Rat:
		return true
	}
	return exactInf(v) != 0
}
func isInexact(v Value) bool {
	_, ok := v.(Flo)
	return ok || noPrimary(v)
}
func noPrimary(v Value) bool { return v == Value(Undefined) || v == Value(NoPrimary) }

func bigFloat(n *big.Int) float64 {
	x, _ := new(big.Float).SetInt(n).Float64()
	return x
}

// float is the nearest float64, or NaN when there is no primary value.
func float(v Value) float64 {
	switch v := v.(type) {
	case Int:
		return float64(v)
	case Flo:
		return float64(v)
	case *big.Int:
		return bigFloat(v)
	case *big.Rat:
		return bigFloat(v.Num()) / bigFloat(v.Denom())
	}
	if s := exactInf(v); s != 0 {
		return math.Inf(s)
	}
	return math.NaN()
}
func sign(v Value) int {
	switch v := v.(type) {
	case Int:
		return cmpInt(int64(v), 0)
	case *big.Int:
		return v.Sign()
	case *big.Rat:
		return v.Sign()
	}
	return exactInf(v)
}
func cmpInt(a, b int64) int {
	if a < b {
		return -1
	}
	if a > b {
		return 1
	}
	return 0
}
func isZero(v Value) bool {
	if x, ok := v.(Flo); ok {
		return x == 0
	}
	n, ok := v.(Int)
	return ok && n == 0
}

// unknown answers the shared result when an operand has no primary value.
func unknown(a, b Value) Value {
	if a == Value(Undefined) || b == Value(Undefined) {
		return Undefined
	}
	if a == Value(NoPrimary) || b == Value(NoPrimary) {
		return NoPrimary
	}
	return nil
}

func add(a, b Value) Value {
	if x, ok := a.(Int); ok {
		if y, ok := b.(Int); ok {
			if s := x + y; (s > x) == (y > 0) {
				return integer(int64(s))
			}
		}
	}
	if u := unknown(a, b); u != nil {
		return u
	}
	if !isExact(a) || !isExact(b) {
		return inexact(float(a) + float(b))
	}
	i, j := exactInf(a), exactInf(b)
	switch {
	case i != 0 && j != 0 && i != j:
		return NoPrimary
	case i != 0:
		return a
	case j != 0:
		return b
	}
	return ratio(new(big.Rat).Add(rat(a), rat(b)))
}

func negate(v Value) Value {
	if s := exactInf(v); s != 0 {
		return infinity(-s)
	}
	return ratio(new(big.Rat).Neg(rat(v)))
}

func sub(a, b Value) Value {
	if x, ok := a.(Int); ok {
		if y, ok := b.(Int); ok {
			if s := x - y; (s < x) == (y > 0) {
				return integer(int64(s))
			}
		}
	}
	if u := unknown(a, b); u != nil {
		return u
	}
	if !isExact(a) || !isExact(b) {
		return inexact(float(a) - float(b))
	}
	return add(a, negate(b))
}

func mul(a, b Value) Value {
	if x, ok := a.(Int); ok {
		if y, ok := b.(Int); ok {
			hi, lo := bits.Mul64(magnitude(x), magnitude(y))
			if hi == 0 && lo < 1<<63 {
				if (x < 0) != (y < 0) {
					return integer(-int64(lo))
				}
				return integer(int64(lo))
			}
		}
	}
	if u := unknown(a, b); u != nil {
		return u
	}
	if !isExact(a) || !isExact(b) {
		return inexact(float(a) * float(b))
	}
	if exactInf(a) != 0 || exactInf(b) != 0 {
		if s := sign(a) * sign(b); s != 0 {
			return infinity(s)
		}
		return NoPrimary
	}
	return ratio(new(big.Rat).Mul(rat(a), rat(b)))
}
func magnitude(n Int) uint64 {
	if n < 0 {
		return -uint64(n)
	}
	return uint64(n)
}

func div(a, b Value) Value {
	if u := unknown(a, b); u != nil {
		return u
	}
	if isZero(b) {
		fail("divide by zero")
	}
	if isInfinite(a) && isInfinite(b) {
		fail("divide by infinity")
	}
	if !isExact(a) || !isExact(b) {
		return inexact(float(a) / float(b))
	}
	if exactInf(a) != 0 {
		return infinity(sign(a) * sign(b))
	}
	if exactInf(b) != 0 {
		return integer(0)
	}
	return ratio(new(big.Rat).Quo(rat(a), rat(b)))
}
func isInfinite(v Value) bool {
	if x, ok := v.(Flo); ok {
		return math.IsInf(float64(x), 0)
	}
	return exactInf(v) != 0
}

func compare(a, b Value) int {
	if x, ok := a.(Int); ok {
		if y, ok := b.(Int); ok {
			return cmpInt(int64(x), int64(y))
		}
	}
	if !isNumber(a) || !isNumber(b) {
		fail("number required")
	}
	if noPrimary(a) || noPrimary(b) {
		fail("no primary value")
	}
	if isExact(a) && isExact(b) {
		if i, j := exactInf(a), exactInf(b); i != 0 || j != 0 {
			return cmpInt(int64(i), int64(j))
		}
		return rat(a).Cmp(rat(b))
	}
	x, y := float(a), float(b)
	if x < y {
		return -1
	}
	if x > y {
		return 1
	}
	return 0
}

// quoRem truncates toward zero.
func quoRem(name string, a, b Value) (Value, Value) {
	if isZero(b) {
		fail("divide by zero")
	}
	if !isExact(a) || !isExact(b) {
		x, y := float(a), float(b)
		return inexact(math.Trunc(x / y)), inexact(math.Mod(x, y))
	}
	if exactInf(a) != 0 || exactInf(b) != 0 {
		fail(name)
	}
	if x, ok := a.(Int); ok {
		if y, ok := b.(Int); ok && y != -1 {
			return integer(int64(x / y)), integer(int64(x % y))
		}
	}
	x, y := rat(a), rat(b)
	r := new(big.Rat).Quo(x, y)
	q := new(big.Rat).SetInt(new(big.Int).Quo(r.Num(), r.Denom()))
	return ratio(q), ratio(new(big.Rat).Sub(x, new(big.Rat).Mul(y, q)))
}

// ---- lists of numbers, which may be cyclic (R-1RK 12.5.4, 12.5.5) ----------

// numberList answers the numbers and the index where a cycle starts, or -1.
func numberList(xs Value) ([]Value, int) {
	var vals []Value
	var pairs []*Pair
	var seen map[*Pair]int
	for {
		p, ok := xs.(*Pair)
		if !ok {
			if xs != Value(Nil) {
				fail("list of numbers required")
			}
			return checkNumbers(vals), -1
		}
		if seen == nil {
			if i := slices.Index(pairs, p); i >= 0 {
				return checkNumbers(vals), i
			}
			if len(pairs) == 16 {
				seen = map[*Pair]int{}
				for i, q := range pairs {
					seen[q] = i
				}
			}
			pairs = append(pairs, p)
		} else if i, ok := seen[p]; ok {
			return checkNumbers(vals), i
		}
		if seen != nil {
			seen[p] = len(vals)
		}
		vals = append(vals, p.car)
		xs = p.cdr
	}
}
func checkNumbers(vals []Value) []Value {
	for _, v := range vals {
		if !isNumber(v) {
			fail("number required")
		}
	}
	return vals
}
func unknownIn(vals []Value) Value {
	var u Value
	for _, v := range vals {
		if v == Value(Undefined) {
			return Undefined
		}
		if v == Value(NoPrimary) {
			u = NoPrimary
		}
	}
	return u
}

func sumList(xs Value) Value {
	vals, cycle := numberList(xs)
	if u := unknownIn(vals); u != nil {
		return u
	}
	if cycle < 0 {
		cycle = len(vals)
	}
	sum := integer(0)
	for _, v := range vals[:cycle] {
		sum = add(sum, v)
	}
	if cycle == len(vals) {
		return sum
	}
	round, allZero := integer(0), true
	for _, v := range vals[cycle:] {
		round = add(round, v)
		allZero = allZero && isZero(v)
	}
	switch {
	case allZero:
		return add(sum, integer(0))
	case noPrimary(round) || compare(round, integer(0)) == 0:
		return add(sum, NoPrimary)
	}
	return add(sum, limitInfinity(round, compare(round, integer(0))))
}
func limitInfinity(like Value, sign int) Value {
	if _, ok := like.(Flo); ok {
		return Flo(math.Inf(sign))
	}
	return infinity(sign)
}

func productList(xs Value) Value {
	vals, cycle := numberList(xs)
	if u := unknownIn(vals); u != nil {
		return u
	}
	if cycle < 0 {
		cycle = len(vals)
	}
	one := integer(1)
	product := one
	for _, v := range vals[:cycle] {
		product = mul(product, v)
	}
	if cycle == len(vals) {
		return product
	}
	round, allOne := one, true
	for _, v := range vals[cycle:] {
		round = mul(round, v)
		allOne = allOne && compare(v, one) == 0
	}
	var limit Value = NoPrimary
	switch {
	case allOne:
		limit = one
	case noPrimary(round):
	case isInfinite(round):
		limit = round
	case compare(round, one) > 0:
		limit = limitInfinity(round, 1)
	case compare(round, one) < 0 && compare(round, integer(-1)) > 0:
		limit = integer(0)
		if _, ok := round.(Flo); ok {
			limit = Flo(0)
		}
	}
	return mul(product, limit)
}

func compareList(op string, xs Value) Value {
	vals, cycle := numberList(xs)
	if unknownIn(vals) != nil {
		fail("number required")
	}
	holds := func(a, b Value) bool {
		c := compare(a, b)
		switch op {
		case "=":
			return c == 0
		case "<":
			return c < 0
		case "<=":
			return c <= 0
		case ">":
			return c > 0
		case ">=":
			return c >= 0
		}
		fail("comparison")
		return false
	}
	for i := 0; i+1 < len(vals); i++ {
		if !holds(vals[i], vals[i+1]) {
			return false
		}
	}
	return cycle < 0 || holds(vals[len(vals)-1], vals[cycle])
}

// ---- rounding and rational approximation ----------------------------------

var bigOne = big.NewInt(1)

func floorRat(r *big.Rat) *big.Int { return new(big.Int).Div(r.Num(), r.Denom()) }
func ceilRat(r *big.Rat) *big.Int {
	n := floorRat(new(big.Rat).Neg(r))
	return n.Neg(n)
}
func truncRat(r *big.Rat) *big.Int { return new(big.Int).Quo(r.Num(), r.Denom()) }
func roundRat(r *big.Rat) *big.Int {
	n := floorRat(r)
	rest := new(big.Rat).Sub(r, new(big.Rat).SetInt(n))
	if c := rest.Cmp(big.NewRat(1, 2)); c > 0 || c == 0 && n.Bit(0) == 1 {
		n.Add(n, bigOne)
	}
	return n
}
func rounded(name string, v Value, exact func(*big.Rat) *big.Int, near func(float64) float64) Value {
	switch x := v.(type) {
	case Int:
		return x
	case *big.Int, *big.Rat:
		return bigInteger(exact(rat(x)))
	case Flo:
		if !math.IsInf(float64(x), 0) {
			return Flo(near(float64(x)))
		}
	}
	return fail(name)
}

// realRat reads an inexact number by its shortest decimal, as the printer does.
func realRat(name string, v Value) (r *big.Rat, exact bool) {
	if r := rat(v); r != nil {
		return r, true
	}
	if x, ok := v.(Flo); ok && !math.IsInf(float64(x), 0) {
		r, _ := new(big.Rat).SetString(decimal(float64(x)))
		return r, false
	}
	fail(name)
	return nil, false
}

// simplest answers the simplest rational in [lo, hi] (R-1RK 12.8.5).
func simplest(lo, hi *big.Rat) *big.Rat {
	c, f := ceilRat(lo), floorRat(hi)
	if c.Cmp(f) <= 0 {
		switch {
		case c.Sign() > 0:
			return new(big.Rat).SetInt(c)
		case f.Sign() < 0:
			return new(big.Rat).SetInt(f)
		}
		return new(big.Rat)
	}
	k := new(big.Rat).SetInt(floorRat(lo))
	below := new(big.Rat).Inv(new(big.Rat).Sub(hi, k))
	above := new(big.Rat).Inv(new(big.Rat).Sub(lo, k))
	return k.Add(k, new(big.Rat).Inv(simplest(below, above)))
}
func simplestNumber(lo, hi *big.Rat, exact bool) Value {
	v := ratio(simplest(lo, hi))
	if exact {
		return v
	}
	return Flo(float(v))
}
func rationalize(center, radius Value) Value {
	a, x := realRat("rationalize", center)
	b, y := realRat("rationalize", radius)
	b = new(big.Rat).Abs(b)
	return simplestNumber(new(big.Rat).Sub(a, b), new(big.Rat).Add(a, b), x && y)
}
func simplestRational(lo, hi Value) Value {
	a, x := realRat("simplest-rational", lo)
	b, y := realRat("simplest-rational", hi)
	if a.Cmp(b) > 0 {
		fail("simplest-rational")
	}
	return simplestNumber(a, b, x && y)
}

func toExact(name string, v Value) Value {
	if isExact(v) {
		return v
	}
	if x, ok := v.(Flo); ok && math.IsInf(float64(x), 0) {
		return infinity(cmpInt(int64(math.Copysign(1, float64(x))), 0))
	}
	r, _ := realRat(name, v)
	return ratio(new(big.Rat).Set(r))
}

func expt(a, b Value) Value {
	if noPrimary(a) || noPrimary(b) || !isNumber(a) || !isNumber(b) {
		fail("expt")
	}
	x, n := rat(a), whole(b)
	if _, isFloat := b.(Flo); x == nil || n == nil || isFloat {
		return inexact(power(float(a), float(b)))
	}
	if n.Sign() == 0 {
		return integer(1)
	}
	e := new(big.Int).Abs(n)
	if e.Cmp(big.NewInt(100000)) > 0 {
		fail("expt")
	}
	num := new(big.Int).Exp(x.Num(), e, nil)
	den := new(big.Int).Exp(x.Denom(), e, nil)
	if n.Sign() < 0 {
		if num.Sign() == 0 {
			fail("divide by zero")
		}
		num, den = den, num
	}
	return ratio(new(big.Rat).SetFrac(num, den))
}

// power is math.Pow, except that 1 to an unbounded power has no limit.
func power(x, y float64) float64 {
	if (x == 1 || x == -1) && math.IsInf(y, 0) {
		return math.NaN()
	}
	return math.Pow(x, y)
}

// ---- external representations (R-1RK 12.4) --------------------------------

// decimal writes x with the fewest digits that read back as x, laid out plainly
// between 1e-6 and 1e21.
func decimal(x float64) string {
	if x == 0 {
		return "0"
	}
	if a := math.Abs(x); a >= 1e-6 && a < 1e21 {
		return strconv.FormatFloat(x, 'f', -1, 64)
	}
	s := strconv.FormatFloat(x, 'e', -1, 64)
	if k := len(s) - 2; s[k] == '0' && s[k-2] == 'e' { // e-07 is written e-7
		s = s[:k] + s[k+1:]
	}
	return s
}

func numberText(v Value, base int) string {
	switch v := v.(type) {
	case Int:
		return strconv.FormatInt(int64(v), base)
	case *big.Int:
		return v.Text(base)
	case *big.Rat:
		return v.Num().Text(base) + "/" + v.Denom().Text(base)
	case *Special:
		return v.text
	case Flo:
		x := float64(v)
		if base != 10 {
			fail("number->string base")
		}
		if math.IsInf(x, 1) {
			return "#i+infinity"
		}
		if math.IsInf(x, -1) {
			return "#i-infinity"
		}
		// The reader needs a point, with a digit on each side (R-1RK 3.6).
		s := decimal(x)
		if strings.Contains(s, ".") {
			return s
		}
		top, exponent, ok := strings.Cut(s, "e")
		if ok {
			return top + ".0e" + exponent
		}
		return s + ".0"
	}
	fail("number->string")
	return ""
}

func digits(s string, base int) *big.Int {
	if s == "" {
		return nil
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		d := 99
		if isDigit(c) {
			d = int(c - '0')
		} else if isLetter(c) {
			d = int(c|0x20) - 'a' + 10
		}
		if d >= base {
			return nil
		}
	}
	if len(s) <= 15 {
		n, _ := strconv.ParseInt(s, base, 64)
		return big.NewInt(n)
	}
	n, _ := new(big.Int).SetString(s, base)
	return n
}

// parseDecimal checks digits "." digits [exponent] and puts an e in the exponent.
func parseDecimal(s string) (string, bool) {
	run := func(i int) int {
		for i < len(s) && isDigit(s[i]) {
			i++
		}
		return i
	}
	i := run(0)
	if i == 0 || i >= len(s) || s[i] != '.' {
		return "", false
	}
	j := run(i + 1)
	if j == i+1 {
		return "", false
	}
	if j == len(s) {
		return s, true
	}
	if strings.IndexByte("esfdlESFDL", s[j]) < 0 {
		return "", false
	}
	k := j + 1
	if k < len(s) && (s[k] == '+' || s[k] == '-') {
		k++
	}
	if end := run(k); end == k || end != len(s) {
		return "", false
	}
	return s[:j] + "e" + s[j+1:], true
}

// parseNumber answers nil when s is not a number.  A base other than 0 is the
// caller's, and then s may carry no prefix.
func parseNumber(s string, base int) Value {
	exactness, radix := byte(0), 0
	body := s
	if base == 0 {
		if strings.EqualFold(s, "#undefined") {
			return Undefined
		}
		for len(body) >= 2 && body[0] == '#' {
			switch c := body[1] | 0x20; c {
			case 'e', 'i':
				if exactness != 0 {
					return nil
				}
				exactness = c
			case 'b', 'o', 'd', 'x':
				if radix != 0 {
					return nil
				}
				radix = map[byte]int{'b': 2, 'o': 8, 'd': 10, 'x': 16}[c]
			default:
				return nil
			}
			body = body[2:]
		}
		if base = radix; base == 0 {
			base = 10
		}
	}
	if body == "" {
		return nil
	}
	signed, negative := body[0] == '+' || body[0] == '-', body[0] == '-'
	if signed {
		body = body[1:]
	}
	if body == "" {
		return nil
	}
	if strings.EqualFold(body, "infinity") {
		if exactness == 0 || !signed || radix != 0 {
			return nil
		}
		s := 1
		if negative {
			s = -1
		}
		if exactness == 'e' {
			return infinity(s)
		}
		return Flo(math.Inf(s))
	}
	var v Value
	if top, bottom, ok := strings.Cut(body, "/"); ok {
		n, d := digits(top, base), digits(bottom, base)
		if n == nil || d == nil {
			return nil
		}
		if d.Sign() == 0 {
			fail("divide by zero")
		}
		v = ratio(new(big.Rat).SetFrac(n, d))
	} else if n := digits(body, base); n != nil {
		v = bigInteger(n)
	} else if base == 10 {
		text, ok := parseDecimal(body)
		if !ok {
			return nil
		}
		if exactness != 'e' {
			x, _ := strconv.ParseFloat(text, 64)
			if negative {
				x = -x
			}
			return Flo(x)
		}
		r, _ := new(big.Rat).SetString(text)
		if r == nil {
			fail("bad decimal")
		}
		v = ratio(r)
	} else {
		return nil
	}
	if negative {
		v = negate(v)
	}
	if exactness == 'i' {
		return Flo(float(v))
	}
	return v
}
