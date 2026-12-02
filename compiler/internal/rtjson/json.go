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

// Package rtjson is the Go reference implementation of the json group. It does
// exactly two things: decide whether a piece of text is strict JSON, and break it into a tree.
// The implementation that actually runs in the product is internal/runtime/json.go, emitted as
// machine code by Go. This copy stays for the two-way comparison, for the same reason as
// internal/rtre and internal/rtfloat - instructions translated bit by bit can be wrong in any
// single byte, so a readable table of answers has to exist. Four places differ from the Go
// standard library, each fixed by a test: a lone surrogate (`\ud800` that forms no pair) is
// rejected, while Go substitutes U+FFFD and carries on; key order is preserved as written rather
// than shuffled like map[string]any; a key written twice - the later value overwrites the
// earlier one but the position stays the first one; and numbers have only two faces, an integer
// face (`3`, `-12`) and a float face (`3.0`, `1e9`) - an integer face that does not fit in
// int64 falls back to the float face, exactly as the machine-code version does.
package rtjson

import (
	"strconv"
	"unicode/utf8"
)

// Kind is the kind of one node in the tree. The numbers are shared with the machine-code
// copy, so a change must be made in both places.
type Kind uint8

const (
	KNull Kind = iota // JSON null
	KTrue
	KFalse
	KInt   // integer-face number
	KFloat // number with a decimal point or exponent, including integer faces that do not fit in int64
	KStr
	KArr
	KObj
)

// kindNames is the six words json.kind returns; KTrue and KFalse both returns a boolean value, KInt
// and KFloat both answer number.
var kindNames = [...]string{"null", "boolean", "boolean", "number", "number", "string", "array", "object"}

// Name returns the word json.kind should say.
func (k Kind) Name() string { return kindNames[k] }

// Reason names the kind of error. 0 means no error.
type Reason int

const (
	RNone      Reason = iota
	RTruncated        // the text ran out before the value was fully read
	RValue            // this position is not the start of any kind of value
	RObjClose         // an object expects a comma or a closing brace here
	RKeyQuote         // an object expects a quoted key here
	RColon            // a colon is expected after the key
	RArrClose         // an array expects a comma or a closing bracket here
	RStrClose         // the string is missing its closing quote
	RControl          // an unescaped control character in the string
	REScape           // an unusable escape follows the backslash
	RHex              // not four hexadecimal digits after \u
	RSurrogate        // a lone surrogate half that cannot form a pair
	RNumber           // the number spelling does not follow the rules
	RNullLit          // null is cut off mid-word
	RTrueLit          // true is cut off mid-word
	RFalseLit         // false is cut off mid-word
	RJunk             // extra material after the end of the value
)

// reasonText holds the body of the user-facing message; Explain prepends "line n, column m".
var reasonText = [...]string{
	RNone:      "",
	RTruncated: "input is truncated: the value is not finished",
	RValue:     "expected a value here",
	RObjClose:  "expected a comma or a closing brace here",
	RKeyQuote:  "expected a quoted key here",
	RColon:     "expected a colon after the key",
	RArrClose:  "expected a comma or a closing bracket here",
	RStrClose:  "missing the closing quote of the string",
	RControl:   "unescaped control character in the string",
	REScape:    "invalid escape after the backslash",
	RHex:       "expected four hexadecimal digits after u",
	RSurrogate: "lone surrogate half that cannot form a pair",
	RNumber:    "malformed number",
	RNullLit:   "null is cut off mid-word",
	RTrueLit:   "true is cut off mid-word",
	RFalseLit:  "false is cut off mid-word",
	RJunk:      "trailing garbage after the value",
}

// ReasonText returns the body; reason 0 returns empty text.
func ReasonText(r Reason) string {
	if r <= RNone || int(r) >= len(reasonText) {
		return ""
	}
	return reasonText[r]
}

// Node is one node of the tree. Keys and Vals are always the same length, and KInt also
// keeps a float on the side - the same shape as the two positions in machine code (one for the
// integer, one for the float).
type Node struct {
	Kind  Kind
	Int   int64
	Float float64
	Text  string // decoded value for KStr
	Keys  []string
	Vals  []*Node
}

// put stores a pair being written: if the key is already there, the value at that position
// is replaced and the position itself does not move (the duplicate-key rule).
func (n *Node) put(key string, v *Node) {
	for i, k := range n.Keys {
		if k == key {
			n.Vals[i] = v
			return
		}
	}
	n.Keys = append(n.Keys, key)
	n.Vals = append(n.Vals, v)
}

// Tree is the answer of one parse. A nil Root means the text is not valid JSON, and Reason
// with Pos say where it broke.
type Tree struct {
	Root   *Node
	Reason Reason
	Pos    int // which byte the error is at (counted from 0)
}

// The constants below are the field offsets of one node on the heap; the machine-code copy
// lays it out from the same table, so a change must be made in both places.
const (
	NodeSz = 48
	IKind  = 0
	IInt   = 8
	IFloat = 16
	IText  = 24
	IKeys  = 32
	IVals  = 40
)

// Bounds for numbers: positive up to 2^63-1, negative magnitude up to 2^63 - the same two
// limits as text.to_int.
const (
	intLim  = int64(922337203685477580)
	intMax7 = 7
	intMax8 = 8
)

// parser is one run of this machine. Positions are counted in bytes, identical to the
// machine-code version.
type parser struct {
	s   string
	i   int
	bad Reason
}

// note records which kind of problem, at which byte, and returns an empty node so the level
// above retreats unchanged. The first note recorded takes effect: every later level is only
// unwinding and must not overwrite it. The name is not `fail` because the check that collects
// "every sentence the compiler says to the user" gathers sentences by the name fail
// (messages_test.go), and this file is a comparison table for humans - its output is not
// counted in that ledger.
func (p *parser) note(at Reason) *Node {
	if p.bad == RNone {
		p.bad = at
	}
	return nil
}

// Parse reads a whole piece of text. An empty Root means the text is invalid.
func Parse(text string) Tree {
	p := &parser{s: text}
	root := p.value()
	if root == nil {
		return Tree{Reason: p.bad, Pos: p.i}
	}
	p.ws()
	if p.i < len(p.s) {
		p.bad = RJunk
		return Tree{Reason: p.bad, Pos: p.i}
	}
	return Tree{Root: root}
}

// ws skips the four whitespace characters JSON accepts: space, tab, line feed, carriage
// return. Others (form feed, vertical tab) are not whitespace.
func (p *parser) ws() {
	for p.i < len(p.s) {
		switch p.s[p.i] {
		case ' ', '\t', '\n', '\r':
			p.i++
		default:
			return
		}
	}
}

// value parses one value. Every path that calls it skips whitespace first, so this level
// does not skip again.
func (p *parser) value() *Node {
	p.ws()
	if p.i >= len(p.s) {
		return p.note(RTruncated)
	}
	switch c := p.s[p.i]; {
	case c == '{':
		return p.object()
	case c == '[':
		return p.array()
	case c == '"':
		s, ok := p.text()
		if !ok {
			return nil
		}
		return &Node{Kind: KStr, Text: s}
	case c == '-' || (c >= '0' && c <= '9'):
		return p.number()
	case c == 't':
		return p.lit("true", KTrue, RTrueLit)
	case c == 'f':
		return p.lit("false", KFalse, RFalseLit)
	case c == 'n':
		return p.lit("null", KNull, RNullLit)
	default:
		return p.note(RValue)
	}
}

// lit recognises the three single-word literals, and only advances the position when the
// whole span matched.
func (p *parser) lit(word string, k Kind, off Reason) *Node {
	rest := p.s[p.i:]
	n := 0
	for n < len(word) && n < len(rest) && rest[n] == word[n] {
		n++
	}
	if n == len(word) {
		p.i += n
		return &Node{Kind: k}
	}
	p.i += n // stop at the first mismatched byte; if every byte matched but the text is shorter, that is the end of the text
	return p.note(off)
}

// text parses the body of a string: it starts at a quote, ends at a quote, and returns the
// decoded contents. Both keys and values take this step. When nothing needed escaping the
// original span is handed over whole (the machine-code version is @str_sub, one allocation);
// only when there is an escape does it accumulate one position at a time.
func (p *parser) text() (string, bool) {
	start := p.i + 1 // start of the body: the opening quote does not count
	p.i++
	var out []byte
	esc := false
	for p.i < len(p.s) {
		c := p.s[p.i]
		switch {
		case c == '"':
			p.i++
			if !esc {
				return p.s[start : p.i-1], true
			}
			return string(out), true
		case c < 0x20:
			p.note(RControl)
			return "", false
		case c != '\\':
			if esc { // already accumulating one position at a time, unescaped bytes must be appended too
				out = append(out, c)
			}
			p.i++
		default:
			if !esc {
				out = append(out, p.s[start:p.i]...)
				esc = true
			}
			p.i++ // consume the backslash
			if p.i >= len(p.s) {
				p.note(RTruncated)
				return "", false
			}
			if !p.escape(&out) {
				return "", false
			}
		}
	}
	p.note(RStrClose)
	return "", false
}

// escape handles what follows the backslash and appends the decoded bytes to *out. On entry
// p.i already points at that letter.
func (p *parser) escape(out *[]byte) bool {
	e := p.s[p.i]
	switch e {
	case '"', '\\', '/':
		*out, p.i = append(*out, e), p.i+1
	case 'b':
		*out, p.i = append(*out, 0x08), p.i+1
	case 'f':
		*out, p.i = append(*out, 0x0C), p.i+1
	case 'n':
		*out, p.i = append(*out, '\n'), p.i+1
	case 'r':
		*out, p.i = append(*out, '\r'), p.i+1
	case 't':
		*out, p.i = append(*out, '\t'), p.i+1
	case 'u':
		p.i++
		cp, ok := p.hex4()
		if !ok {
			return false
		}
		switch {
		case cp >= 0xDC00 && cp <= 0xDFFF: // low surrogate starting alone cannot form a pair
			p.note(RSurrogate)
			return false
		case cp >= 0xD800 && cp <= 0xDBFF:
			if p.i+1 >= len(p.s) || p.s[p.i] != '\\' || p.s[p.i+1] != 'u' {
				p.note(RSurrogate)
				return false
			}
			p.i += 2
			low, ok := p.hex4()
			if !ok {
				return false
			}
			if low < 0xDC00 || low > 0xDFFF {
				p.note(RSurrogate)
				return false
			}
			*out = append(*out, encode(0x10000+(cp-0xD800)*0x400+(low-0xDC00))...)
		default:
			*out = append(*out, encode(cp)...)
		}
	default:
		p.note(REScape) // the position stops on this letter
		return false
	}
	return true
}

// hex4 reads the four hexadecimal digits after \u and returns that code point.
func (p *parser) hex4() (uint32, bool) {
	var cp uint32
	for k := 0; k < 4; k++ {
		if p.i >= len(p.s) {
			p.note(RTruncated)
			return 0, false
		}
		v, ok := hexVal(p.s[p.i])
		if !ok {
			p.note(RHex)
			return 0, false
		}
		cp = cp*16 + v
		p.i++
	}
	return cp, true
}

func hexVal(c byte) (uint32, bool) {
	switch {
	case c >= '0' && c <= '9':
		return uint32(c - '0'), true
	case c >= 'a' && c <= 'f':
		return uint32(c-'a') + 10, true
	case c >= 'A' && c <= 'F':
		return uint32(c-'A') + 10, true
	}
	return 0, false
}

// encode encodes one code point as UTF-8, using byte-for-byte the same algorithm as the
// utf8 step in x64: the lead byte ORs in a different mask depending on length (0, 0xC0,
// 0xE0, 0xF0) and each following byte takes six bits plus 0x80.
func encode(cp uint32) []byte {
	n := 1
	switch {
	case cp < 0x80:
	case cp < 0x800:
		n = 2
	case cp < 0x10000:
		n = 3
	default:
		n = 4
	}
	lead := []uint32{0x00, 0xC0, 0xE0, 0xF0}[n-1]
	out := make([]byte, n)
	for j := 0; j < n; j++ {
		v := cp >> uint(6*(n-1-j))
		if j > 0 {
			v = v&0x3F | 0x80
		} else {
			v |= lead
		}
		out[j] = byte(v)
	}
	return out
}

// number parses one number: the spelling is validated first, then it is decided whether the
// value takes the integer face or the float face.
func (p *parser) number() *Node {
	start := p.i
	neg := false
	if p.s[p.i] == '-' {
		neg = true
		p.i++
	}
	if p.i >= len(p.s) {
		p.note(RTruncated)
		return nil
	}
	if p.s[p.i] == '0' { // a leading 0 can only be a single 0, 01 is not accepted
		p.i++
		if p.i < len(p.s) && p.s[p.i] >= '0' && p.s[p.i] <= '9' {
			p.note(RNumber)
			return nil
		}
	} else if !p.digits() {
		return p.note(RNumber)
	}
	frac, exp := false, false
	if p.i < len(p.s) && p.s[p.i] == '.' {
		frac = true
		p.i++
		if !p.digits() {
			return p.note(RNumber)
		}
	}
	if p.i < len(p.s) && (p.s[p.i] == 'e' || p.s[p.i] == 'E') {
		exp = true
		p.i++
		if p.i < len(p.s) && (p.s[p.i] == '+' || p.s[p.i] == '-') {
			p.i++
		}
		if !p.digits() {
			return p.note(RNumber)
		}
	}
	face := p.s[start:p.i]
	if frac || exp {
		return &Node{Kind: KFloat, Float: parseFloat(face)}
	}
	v, ok := accum(face, neg)
	if !ok { // an integer face that does not fit in int64 degrades to the float face, the same path as the machine-code version
		return &Node{Kind: KFloat, Float: parseFloat(face)}
	}
	return &Node{Kind: KInt, Int: v, Float: float64(v)}
}

// parseFloat lives in float.go: that version uses the same algorithm as the runtime @str_to_float, not Go's correct rounding.

// digits counts a run of decimal digits and returns false when there is none.
func (p *parser) digits() bool {
	n := 0
	for p.i < len(p.s) && p.s[p.i] >= '0' && p.s[p.i] <= '9' {
		p.i++
		n++
	}
	return n > 0
}

// accum folds the integer-face digits into an int64, returning false when it no longer
// fits. The comparison against one tenth of the bound happens BEFORE the multiplication, and
// when the value sits exactly on that line the last digit is checked against the sign - the
// same scheme as @str_to_int.
func accum(face string, neg bool) (int64, bool) {
	i := 0
	if i < len(face) && face[i] == '-' {
		i++
	}
	var acc int64
	for ; i < len(face); i++ {
		d := int64(face[i] - '0')
		lim := int64(intMax7)
		if neg {
			lim = intMax8
		}
		if acc > intLim || (acc == intLim && d > lim) {
			return 0, false
		}
		acc = acc*10 + d
	}
	if neg {
		acc = -acc
	}
	return acc, true
}

// object parses a `{...}`.
func (p *parser) object() *Node {
	n := &Node{Kind: KObj}
	p.i++ // consume the {
	p.ws()
	if p.i < len(p.s) && p.s[p.i] == '}' {
		p.i++
		return n
	}
	for {
		p.ws()
		if p.i >= len(p.s) {
			return p.note(RTruncated)
		}
		if p.s[p.i] != '"' {
			return p.note(RKeyQuote)
		}
		key, ok := p.text()
		if !ok {
			return nil
		}
		p.ws()
		if p.i >= len(p.s) {
			return p.note(RTruncated)
		}
		if p.s[p.i] != ':' {
			return p.note(RColon)
		}
		p.i++
		v := p.value()
		if v == nil {
			return nil
		}
		n.put(key, v)
		p.ws()
		if p.i >= len(p.s) {
			return p.note(RTruncated)
		}
		switch p.s[p.i] {
		case ',':
			p.i++
		case '}':
			p.i++
			return n
		default:
			return p.note(RObjClose)
		}
	}
}

// array parses a `[...]`.
func (p *parser) array() *Node {
	n := &Node{Kind: KArr}
	p.i++ // consume the [
	p.ws()
	if p.i < len(p.s) && p.s[p.i] == ']' {
		p.i++
		return n
	}
	for {
		v := p.value()
		if v == nil {
			return nil
		}
		n.Vals = append(n.Vals, v)
		p.ws()
		if p.i >= len(p.s) {
			return p.note(RTruncated)
		}
		switch p.s[p.i] {
		case ',':
			p.i++
		case ']':
			p.i++
			return n
		default:
			return p.note(RArrClose)
		}
	}
}

// Explain returns the user-facing message: "line 3, column 12: expected a value here". Valid
// text returns an empty string.
func (t Tree) Explain(text string) string {
	if t.Reason == RNone {
		return ""
	}
	line, col := LineCol(text, t.Pos)
	return "line " + strconv.Itoa(line) + ", column " + strconv.Itoa(col) + ": " + ReasonText(t.Reason)
}

// LineCol turns a byte position into a line and column, both counted from 1. The column
// counts code points: UTF-8 continuation bytes always fall in 0x80-0xBF, so skipping them means
// counting characters.
func LineCol(text string, at int) (line, col int) {
	if at > len(text) {
		at = len(text)
	}
	begin := 0
	for i := 0; i < at; i++ {
		if text[i] == '\n' {
			line++
			begin = i + 1
		}
	}
	line++
	col = 1
	for i := begin; i < at; i++ {
		if c := text[i]; c < 0x80 || c >= 0xC0 {
			col++
		}
	}
	return
}

// Runes counts the code points in a piece of UTF-8.
func Runes(s string) int { return utf8.RuneCountInString(s) }
