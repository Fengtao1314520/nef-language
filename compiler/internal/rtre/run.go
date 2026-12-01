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

// run.go is how this VM runs: a priority-ordered thread list, advancing one position (one
// code point) at a time. Positions are always byte offsets, and "one step" means one code point
// (decode its width from the lead byte). Doing it this way keeps this copy and the machine-code
// copy identical down to the last detail: in machine code the text is a block of UTF-8 bytes,
// and splitting it into a code point array first would demand two extra tables as long as the
// text, while matching itself only ever needs "which code point is at this position and how
// many bytes does it take". The semantics are unchanged - every token still consumes one code
// point, `.` is still one character, and any slice cut this way necessarily lands on a code
// point boundary.
package rtre

import "unicode/utf8"

// Regexp is a compiled pattern: it can be reused, and running never modifies it.
type Regexp struct {
	pat string
	p   *program
}

// width returns how many bytes the code point at pos inside s occupies. A broken byte
// counts as one - this layer does not validate encoding; the file-reading path already did,
// so the bytes in patterns and text are clean.
func width(s string, pos int) int {
	_, n := utf8.DecodeRuneInString(s[pos:])
	if n == 0 {
		return 1
	}
	return n
}

// nextCP moves pos forward by one code point.
func nextCP(s string, pos int) int {
	if pos >= len(s) {
		return len(s)
	}
	return pos + width(s, pos)
}

// matchAt tries from byte start and returns "how many bytes the match reached", which may
// be start - that is an empty match. The thread list is swapped one slot at a time. The add
// pass walks the edges that consume nothing (split/jmp/anchors), and a slot enters only once
// (the seen mark). Reaching iMatch does two things: it records where this position landed, and
// it CLOSES the second half of this pass - the threads behind it all have lower priority and
// cannot overturn it, while threads already in the table are more preferred, so let them keep
// going; if one of them hits iMatch at some later position, that attempt is the one that counts
// (it is the more preferred branch). That is the entire mechanism behind greediness and "the
// branch written first wins", with no backtracking.
func (p *program) matchAt(s string, start int) (int, bool) {
	prog := p.prog
	n := len(s)
		// mark is "has this position already been entered"; each slot gets a new code (epoch): a thread enters the same position only once.
		// The array is not reset, only the code is bumped - the same trick as the machine-code version.
	mark := make([]int, len(prog))
	epoch := 0
	sealed := false
	var end, found = 0, false

	var add func(pc int, pos int, list *[]int)
	add = func(pc int, pos int, list *[]int) {
		if sealed || pc < 0 || mark[pc] == epoch {
			return
		}
		mark[pc] = epoch
		switch in := prog[pc]; in.op {
		case iSplit:
			add(in.out1, pos, list)
			add(in.out2, pos, list)
		case iJmp:
			add(in.out1, pos, list)
		case iBol:
			if pos == 0 {
				add(in.out1, pos, list)
			}
		case iEol:
			if pos == n {
				add(in.out1, pos, list)
			}
		case iMatch:
			end, found = pos, true
			sealed = true
		default:
			*list = append(*list, pc)
		}
	}

	cur, next := make([]int, 0, len(prog)), make([]int, 0, len(prog))
	epoch++
	add(p.start, start, &cur)
	for pos := start; len(cur) > 0; {
		if pos >= n {
			break // the text has run out: the remaining threads in the table have no input to consume, no more results
		}
		r, _ := utf8.DecodeRuneInString(s[pos:])
		w := width(s, pos)
		next = next[:0]
		epoch++
		sealed = false
		for _, pc := range cur {
			in := prog[pc]
			ok := false
			switch in.op {
			case iAny:
				ok = true
			case iRune:
				ok = r == in.arg
			case iClass:
				ok = in.cl.has(r)
			}
			if ok {
				add(in.out1, pos+w, &next)
			}
		}
		pos += w
		cur, next = next, cur
	}
	return end, found
}

// Match checks whether the pattern matches somewhere inside s (the whole string is not
// required). An empty match counts. The position past the end is tried too: that is
// where `$` and a pattern that can only match empty land.
func (r *Regexp) Match(s string) bool {
	for start := 0; ; {
		if _, ok := r.p.matchAt(s, start); ok {
			return true
		}
		if start >= len(s) {
			return false
		}
		start = nextCP(s, start)
	}
}

// scan returns the position of the first match at or after byte from. When modeNonEmpty is
// set, empty matches are skipped - this is where the rule "an empty match does not cut and
// does not occupy a place" gets enforced.
func (r *Regexp) scan(s string, from int, modeNonEmpty bool) (int, int, bool) {
	for start := from; ; {
		if !modeNonEmpty || start < len(s) {
			if end, ok := r.p.matchAt(s, start); ok && (!modeNonEmpty || end > start) {
				return start, end, true
			}
		}
		if start >= len(s) {
			return -1, -1, false
		}
		start = nextCP(s, start)
	}
}

// FindAll returns every non-overlapping non-empty match, in order of appearance.
func (r *Regexp) FindAll(s string) []string {
	var out []string
	for from := 0; ; {
		a, b, ok := r.scan(s, from, true)
		if !ok {
			return out
		}
		out = append(out, s[a:b])
		from = b
	}
}

// ReplaceAll swaps every non-empty match for the replacement. The replacement has no `$1`
// style references: captures are not implemented.
func (r *Regexp) ReplaceAll(s, rep string) string {
	var out []byte
	from, cut := 0, 0
	for {
		a, b, ok := r.scan(s, from, true)
		if !ok {
			out = append(out, s[cut:]...)
			return string(out)
		}
		out = append(out, s[cut:a]...)
		out = append(out, rep...)
		from, cut = b, b
	}
}

// Split cuts on the pattern: the cut point itself is dropped, and two adjacent pieces that
// should be empty stay empty - the same rule as s.split.
func (r *Regexp) Split(s string) []string {
	var out []string
	from, cut := 0, 0
	for {
		a, b, ok := r.scan(s, from, true)
		if !ok {
			out = append(out, s[cut:])
			return out
		}
		out = append(out, s[cut:a])
		from, cut = b, b
	}
}

// FindStringIndex returns the byte range of the first non-empty match, or [-1,-1] when
// there is none. Used by the value-by-value comparison and by callers who want the detail.
func (r *Regexp) FindStringIndex(s string) [2]int {
	if a, b, ok := r.scan(s, 0, true); ok {
		return [2]int{a, b}
	}
	return [2]int{-1, -1}
}
