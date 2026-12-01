// Copyright 2026 Feng Tao (Nate)
//
// SPDX-License-Identifier: Apache-2.0
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

// Package rtre is the reference implementation of nef's regular_expression group (the
// "minimum usable" subset). Same route as @put_float: first
// write an implementation on the Go side that can be compared value by value, fixing the
// semantics once (which tokens are supported, how an empty match is handled, what a character
// class counts over), then port it to machine code. This copy never reaches the product - the
// product only depends on kernel32 and has no Go at runtime; it is the ANSWER key, not the
// implementation. Two rules run through the whole package. 1. Everything moves by code point. A
// literal character in the pattern, even three bytes wide, is one token, `.` is one code point,
// a class is a set of code point ranges. One "step" of the VM is one code point, so there is no
// such state as half a character, and the machine-code version follows the same model (one code
// point per comparison) without splitting bytes first. 2. The shape is Thompson's NFA plus a
// priority-ordered thread list (Pike's VM with captures removed): no recursive backtracking, at
// most as many threads as the pattern has states, linear time. Greediness comes free from the
// order of split's out edges - take "eat one more" first, and only if that fails "skip"; `|`
// tries the left branch first, which is the same leftmost, written-order-wins rule Perl and Go
// use.
package rtre

import (
	"fmt"
	"unicode/utf8"
)

// ErrBad means the pattern is written wrong: it is reported to the user as code 10071.
type ErrBad struct{ Msg string }

func (e *ErrBad) Error() string { return e.Msg }

func bad(format string, a ...any) error { return &ErrBad{Msg: fmt.Sprintf(format, a...)} }

// rule is one closed interval (by code point) inside a character class. Range counts stay
// in single digits, so a linear scan fits better than building a bitmap.
type rule struct{ lo, hi rune }

// class is a set of code point ranges; neg means the complement (`[^...]` and the uppercase
// forms such as `\D`).
type class struct {
	rules []rule
	neg   bool
}

func (cl *class) has(r rune) bool {
	for _, u := range cl.rules {
		if r >= u.lo && r <= u.hi {
			return !cl.neg
		}
	}
	if cl.neg {
		return true
	}
	return false
}

func (cl *class) add(lo, hi rune) { cl.rules = append(cl.rules, rule{lo, hi}) }

const (
	iRune  = iota + 1 // one code point, equal to arg
	iClass            // one code point, falls inside cl
	iAny              // any one code point
	iSplit            // out1 takes priority over out2
	iJmp
	iBol // ^ - matches only the start of the text, no multiline flag
	iEol // $ - matches only the end of the text
	iMatch
)

// inst is one instruction: a match one code point wide plus one or two out edges.
type inst struct {
	op         byte
	arg        rune
	out1, out2 int
	cl         *class
}

type program struct {
	prog  []inst
	start int // entry instruction index: the order of emission is not the order of execution, the split of `a|b` is emitted last
}

// emit writes one instruction and returns its index. out1/out2 are always set by the
// caller: -1 means "this end is still a hole", anything else means it is connected. Nothing is
// zeroed here - every place that emits a split comes in with its out edges already set, and
// clearing them would corrupt the pattern.
func (p *program) emit(in inst) int {
	p.prog = append(p.prog, in)
	return len(p.prog) - 1
}

// hole emits one instruction that matches a single code point and leaves both out edges
// open - it is the tail of a fragment.
func (c *compiler) hole(in inst) frag {
	in.out1, in.out2 = -1, -1
	return one(c.p.emit(in))
}

// patch connects the "exit" a fragment leaves behind to to. The exit convention is Pike's:
// a split exits through out2 (the "skip" edge), every other instruction exits through out1 (the
// "go on" edge).
func (p *program) patch(holes []int, to int) {
	for _, h := range holes {
		if p.prog[h].op == iSplit {
			p.prog[h].out2 = to
		} else {
			p.prog[h].out1 = to
		}
	}
}

type frag struct {
	start int
	holes []int
}

func one(at int) frag { return frag{start: at, holes: []int{at}} }

// compiler is a recursive descent: alt = concat ('|' concat)*, concat = piece*, piece =
// atom quantifier?.
type compiler struct {
	src []byte
	i   int
	p   *program
}

func (c *compiler) eof() bool { return c.i >= len(c.src) }

func (c *compiler) r() (rune, int) {
	r, n := utf8.DecodeRune(c.src[c.i:])
	if r == utf8.RuneError && n <= 1 {
		return -1, 0 // broken byte: let the caller report the error
	}
	return r, n
}

// Compile turns a pattern into a run of instructions.
func Compile(pat string) (*Regexp, error) {
	if pat == "" {
		return nil, bad("pattern is empty")
	}
	c := &compiler{src: []byte(pat), p: &program{}}
	f, err := c.alt()
	if err != nil {
		return nil, err
	}
	if !c.eof() {
		return nil, bad("unexpected %q in pattern (unmatched parenthesis?)", string(c.src[c.i]))
	}
	end := c.p.emit(inst{op: iMatch, out1: -1, out2: -1})
	c.p.patch(f.holes, end)
	c.p.start = f.start
	return &Regexp{pat: pat, p: c.p}, nil
}

func (c *compiler) alt() (frag, error) {
	left, err := c.concat()
	if err != nil {
		return frag{}, err
	}
	for !c.eof() && c.runeAt() == '|' {
		c.i++
		right, err := c.concat()
		if err != nil {
			return frag{}, err
		}
		sp := c.p.emit(inst{op: iSplit, out1: left.start, out2: right.start})
		left = frag{start: sp, holes: append(append([]int{}, left.holes...), right.holes...)}
	}
	return left, nil
}

func (c *compiler) runeAt() rune {
	r, _ := c.r()
	return r
}

func (c *compiler) concat() (frag, error) {
	var head *frag
	for !c.eof() {
		r := c.runeAt()
		if r == '|' || r == ')' {
			break
		}
		f, err := c.piece()
		if err != nil {
			return frag{}, err
		}
		if head == nil {
			cp := f
			head = &cp
			continue
		}
		c.p.patch(head.holes, f.start)
		head.holes = f.holes
	}
	if head == nil {
		// an empty branch like `a|`: a jmp that consumes no input. Allowed, but combined with a quantifier it would loop forever,
		// so the quantifier step rejects it on the spot (see piece).
		j := c.p.emit(inst{op: iJmp, out1: -1, out2: -1})
		return one(j), nil
	}
	return *head, nil
}

func (c *compiler) piece() (frag, error) {
	f, err := c.atom()
	if err != nil {
		return frag{}, err
	}
	if c.eof() {
		return f, nil
	}
	switch c.runeAt() {
	case '{':
		return frag{}, bad("{m,n} is not supported in this version (minimum usable subset)")
	case '*':
		c.i++
		sp := c.p.emit(inst{op: iSplit, out1: f.start, out2: -1})
		c.p.patch(f.holes, sp)
		return one(sp), nil
	case '+':
		c.i++
		sp := c.p.emit(inst{op: iSplit, out1: f.start, out2: -1})
		c.p.patch(f.holes, sp)
		return frag{start: f.start, holes: []int{sp}}, nil
	case '?':
		c.i++
		sp := c.p.emit(inst{op: iSplit, out1: f.start, out2: -1})
		return frag{start: sp, holes: append([]int{sp}, f.holes...)}, nil
	}
	return f, nil
}

func (c *compiler) atom() (frag, error) {
	r, n := c.r()
	if r < 0 {
		return frag{}, bad("broken UTF-8 byte in pattern")
	}
	c.i += n
	switch r {
	case '(':
		if !c.eof() && c.runeAt() == '?' {
			return frag{}, bad("(?...) is not supported in this version: no named groups, flags, or lookahead")
		}
		if !c.eof() && c.runeAt() == ')' {
			return frag{}, bad("empty () is meaningless: combined with a quantifier it would never terminate")
		}
		f, err := c.alt()
		if err != nil {
			return frag{}, err
		}
		if c.eof() || c.runeAt() != ')' {
			return frag{}, bad("unmatched parenthesis")
		}
		c.i++
		return f, nil
	case '[':
		return c.class()
	case '.':
		return c.hole(inst{op: iAny}), nil
	case '^':
		return c.hole(inst{op: iBol}), nil
	case '$':
		return c.hole(inst{op: iEol}), nil
	case '\\':
		return c.escape()
	case ')':
		return frag{}, bad(") has no matching (")
	case '|':
		return frag{}, bad("nothing before |")
	case '*', '+', '?':
		return frag{}, bad("nothing to quantify before %q", string(r))
	default:
		return c.hole(inst{op: iRune, arg: r}), nil
	}
}

// escape recognises the six classes and their uppercase negations; everything else is taken
// literally (`\\`, `\.`, `\*`, `\[`, `\日` ...).
func (c *compiler) escape() (frag, error) {
	r, n := c.r()
	if r < 0 || n == 0 {
		return frag{}, bad("pattern ends with a backslash")
	}
	c.i += n
	switch r {
	case 'd', 'D', 'w', 'W', 's', 'S':
		return c.hole(inst{op: iClass, cl: predef(r)}), nil
	case 'b', 'B':
		return frag{}, bad(`word boundary \%s is not supported in this version`, string(r))
	case '1', '2', '3', '4', '5', '6', '7', '8', '9':
		return frag{}, bad("backreference (\\%s) is not supported in this version", string(r))
	default:
		return c.hole(inst{op: iRune, arg: r}), nil
	}
}

// class handles `[...]`. A `-` at the start or end is literal; to use `]` as a character put
// it first; inside a class `\` recognises the same six classes.
func (c *compiler) class() (frag, error) {
	cl := &class{}
	if !c.eof() && c.runeAt() == '^' {
		c.i++
		cl.neg = true
	}
	first := true
	for {
		if c.eof() {
			return frag{}, bad("character class is missing its closing ]")
		}
		r, n := c.r()
		if r < 0 {
			return frag{}, bad("broken UTF-8 byte in character class")
		}
		c.i += n
		if r == ']' && !first {
			break
		}
		first = false
		if r == '\\' {
			e, en := c.r()
			if en == 0 {
				return frag{}, bad("character class ends with a backslash")
			}
			c.i += en
			switch e {
			case 'd', 'w', 's':
				for _, u := range predef(e).rules {
					cl.add(u.lo, u.hi)
				}
				continue
			case 'D', 'W', 'S':
				return frag{}, bad("negated predefined class (\\%s) has no consistent meaning inside a character class; use it outside the class", string(e))
			case 'b':
				r = '\b'
			default:
				r = e
			}
		}
		lo, hi := r, r
		if !c.eof() && c.runeAt() == '-' {
			// a trailing `-` followed by `]`: that is the literal dash, not a range
			save := c.i
			c.i++
			if c.eof() {
				c.i = save
			} else if c.runeAt() == ']' {
				c.i = save
			} else {
				h, hn := c.r()
				if h < 0 {
					return frag{}, bad("character class range has no upper bound")
				}
				c.i += hn
				if h == '\\' {
					h2, hn2 := c.r()
					if hn2 == 0 {
						return frag{}, bad("character class range ends with a backslash")
					}
					c.i += hn2
					h = h2
				}
				if h < lo {
					return frag{}, bad("character class range is reversed: %q comes before %q", string(h), string(lo))
				}
				hi = h
			}
		}
		cl.add(lo, hi)
	}
	return c.hole(inst{op: iClass, cl: cl}), nil
}

// predef is the six classes. `\d` `\w` `\s` cover only the ASCII range - a non-ASCII code
// point belongs to no predefined class, so match it by literal or with `.`.
func predef(kind rune) *class {
	cl := &class{}
	one := func(lo, hi rune) { cl.add(lo, hi) }
	switch kind | 0x20 {
	case 'd':
		one('0', '9')
	case 'w':
		one('0', '9')
		one('a', 'z')
		one('A', 'Z')
		one('_', '_')
	case 's':
		for _, b := range []rune{' ', '\t', '\n', '\v', '\f', '\r'} {
			one(b, b)
		}
	}
	if kind >= 'A' && kind <= 'Z' {
		cl.neg = true
	}
	return cl
}
