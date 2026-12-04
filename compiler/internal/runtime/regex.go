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

//
// The Nef Output Exception (see the LICENSE-EXCEPTION file at the repository
// root) applies to this file: code you write and the binaries you compile with
// it are not subject to the Apache License, and you have no obligation to
// open-source them.

// regex.go is the matcher for the regular_expression group (the "minimum usable" subset
// the language defines). Its shape aligns word for word with the internal/rtre reference
// implementation: Thompson's NFA plus a priority-ordered thread list (Pike's VM without
// captures), no recursive backtracking - at most as many threads as the pattern has states,
// linear time. Only two things were rewritten for machine code, semantics untouched: positions
// are byte offsets, and one step is one code point (its width decoded from the lead byte) -
// splitting the text into a code point array first would demand two extra tables as long as the
// text, while matching only ever needs "which code point is here and how many bytes does it
// take"; every token still consumes one code point, `.` is still one character (newline
// included), so any slice cut this way lands on a code point boundary. THE PROGRAM AND THREAD
// TABLES LIVE IN STATIC SLOTS AND ONLY GROW: an upper bound is computed per call from the
// pattern's code point count and, when it does not fit, the whole block is replaced (nothing
// needs moving, since at that instant there is no content). No second thread in the product
// touches these blocks and no user code can call back mid-match, so this static reuse is safe.
// One instruction occupies 56 bytes, seven slots: +0 opcode, +8 operand (a literal code point,
// or whether a class is negated), +16 out1, +24 out2, +32 the first range of a class, +40 how
// many ranges, +48 whether this position already entered the table. Out edges store THE ADDRESS
// of the target instruction, not an index, saving a multiply by 56 in every pass; 0 means "this
// side is not connected" - a heap address is never 0, so it is the cheapest null. A class's
// ranges are instructions with op=9 referenced only from +32, with no edges leading to them, so
// matching never walks into them. Greediness and "the branch written first wins" both come from
// the order of split's out edges: try eat-one-more/left first, and only if that fails
// skip/right. Reaching a finish instruction (op=8) closes the second half of this pass -
// everything behind it has lower priority and cannot change the result, while everything
// already in the table is more preferred and gets to finish. That is why no backtracking is
// needed. The routines in this file are two layers: @rx_ensure/@rx_compile/@rx_at/@rx_scan are
// internal routines, while @regex_* are the four public entry points.
package runtime

import "neflang.org/nf/internal/x64"

// The ten opcodes and the positions of the seven slots in an instruction. The numbering is
// shared with internal/rtre/compile.go.
const (
	rxRune  = 1 // one code point, equal to the +8 slot
	rxClass = 2 // one code point, falling in the ranges starting at +32 (+8 nonzero means negated)
	rxAny   = 3 // any one code point
	rxSplit = 4 // out1 takes priority over out2
	rxJmp   = 5
	rxBol   = 6 // ^ - matches only the start of the text, no multiline flag
	rxEol   = 7 // $ - matches only the end of the text
	rxMatch = 8
	rxRange = 9 // one closed interval in a character class: +8 lower bound, +16 upper bound

	rxISz  = 56
	rxOp   = 0
	rxArg  = 8
	rxOut1 = 16
	rxOut2 = 24
	rxClLo = 32
	rxClN  = 40
	rxSeen = 48

	codeRx = 10071 // the pattern is malformed
	tagRx  = 0x5258
)

// One nesting level holds seven slots: the accumulated run, the left branch waiting to be
// merged, and the atom just consumed.
const (
	fPendS = 0
	fPendH = 8
	fAltS  = 16
	fAltH  = 24
	fLastS = 32
	fLastH = 40
	fLastQ = 48
	fSz    = 56
)

// regexData lays out the sentences code 10071 needs. The six cells that hold a value across
// a call - the instruction block, how many instructions it holds, how many bytes this compile
// produced, the entry instruction's address, the match stack and the compile frame stack - now
// live in each thread's state block (see stateCells).
//
// They all start at zero: rxProgCap = 0 forces the very first call to take a new block, and the
// per-match slots are cleared at the start of each match.
func regexData(put func(name string, bs []byte)) {
	put("sRxEmpty", strObject("regular_expression pattern is empty"))
	put("sRxBrace", strObject("regular_expression does not support {m,n} in this version: quantifiers are only *, +, ?"))
	put("sRxGroup", strObject("regular_expression does not support (?...) or empty () in this version: no named groups, flags, or lookaheads"))
	put("sRxParen", strObject("regular_expression pattern has unbalanced parentheses"))
	put("sRxBracket", strObject("regular_expression character class is missing the closing ]"))
	put("sRxNegCls", strObject("regular_expression \\D \\W \\S have no consistent meaning inside a character class; they work outside one"))
	put("sRxRange", strObject("regular_expression character class range is reversed: the upper bound is before the lower bound"))
	put("sRxSlash", strObject("regular_expression pattern ends with a backslash"))
	put("sRxQuant", strObject("regular_expression quantifier has nothing to quantify, or the thing it quantifies already has a quantifier"))
	put("sRxBound", strObject(`regular_expression does not support word boundaries like \b \B in this version`))
	put("sRxRef", strObject(`regular_expression does not support backreferences (like \1) in this version`))
	put("sRxTooBig", strObject("regular_expression pattern is too large for this version"))
}

// rxIn says where an emit position operand comes from: a constant, or the value in a given
// frame slot.
type rxIn struct {
	imm   int64
	slot  int
	isImm bool
}

func rxi(v int64) rxIn { return rxIn{imm: v, isImm: true} }
func rxs(n int) rxIn   { return rxIn{slot: n} }

// The range tables of the six predefined classes. `\d \w \s` cover the ASCII band only - a
// non-ASCII code point falls into no predefined class, so match it by literal or `.`.
// The `\s` band uses 9-13 plus space, matching the six characters of the rtre copy.
var (
	rxD = [][2]int64{{'0', '9'}}
	rxW = [][2]int64{{'0', '9'}, {'a', 'z'}, {'A', 'Z'}, {'_', '_'}}
	rxS = [][2]int64{{9, 13}, {' ', ' '}}
)

// @rx_ensure (rcx = how many instructions must fit): replaces the whole block when the
// three shared areas are not big enough. Replacing moves nothing: every caller starts appending
// from the first position again, so the old block was not in use yet. It only grows and never
// shrinks - the same rule as container resizing and text concatenation.
func rxEnsure(b *rt) {
	const (
		eNeed = 0
		eProg = 1
		eScr  = 2
		ePar  = 3
	)
	a := b.a
	b.prologue()
	b.put(eNeed, x64.RCX)
	same := b.label()
	b.loadCell(x64.RAX, "rxProgCap")
	b.get(x64.RCX, eNeed)
	a.Cmp(x64.RAX, x64.RCX)
	a.Jcc(x64.AE, same)

	// Return the old three blocks before taking new ones; on the first call all three cells
	// hold empty handles, so @free is a no-op. Without this, swapping patterns in a loop would
	// leak three blocks that nobody would ever reclaim.
	b.loadCell(x64.RAX, "rxProg")
	b.put(eProg, x64.RAX)
	b.loadCell(x64.RAX, "rxScr")
	b.put(eScr, x64.RAX)
	b.loadCell(x64.RAX, "rxPar")
	b.put(ePar, x64.RAX)
	for _, slot := range []int{eProg, eScr, ePar} {
		b.get(x64.RCX, slot)
		b.call("@free")
	}
	// The old handles are dead now. Empty the cells and the recorded capacity before the
	// first @alloc: an allocation failure throws 10091, and a later pattern would otherwise
	// see the stale capacity, skip this routine, and write its instructions into the freed
	// blocks - corrupting the free list. With the cells empty, the next call allocates again.
	a.Xor(x64.RAX, x64.RAX)
	b.storeCell(x64.RAX, "rxProg")
	b.storeCell(x64.RAX, "rxScr")
	b.storeCell(x64.RAX, "rxPar")
	b.storeCell(x64.RAX, "rxProgCap")

	// Instruction block
	b.get(x64.RCX, eNeed)
	a.MovImm(x64.RDX, rxISz)
	a.Imul(x64.RCX, x64.RDX)
	a.MovImm(x64.RDX, tagRx)
	b.call("@alloc")
	b.storeCell(x64.RAX, "rxProg")

	// Thread table: dfs stack (2c+4) + cur (c+2) + next (c+2) = 3c+8 slots, requested as 4c+12
	// - the dfs side keeps a double margin: the same slot may be pushed twice (the "already
	// entered" check happens at the moment of popping, and that order cannot change, or it
	// would become "later branch wins")
	b.get(x64.RCX, eNeed)
	a.MovImm(x64.RDX, 4)
	a.Imul(x64.RCX, x64.RDX)
	a.AddImm(x64.RCX, 12)
	a.MovImm(x64.RDX, 8)
	a.Imul(x64.RCX, x64.RDX)
	a.MovImm(x64.RDX, tagRx)
	b.call("@alloc")
	b.storeCell(x64.RAX, "rxScr")

	// Compile frame stack: 56 bytes per level, upper bound on levels is need/4 - one `(` takes
	// at least one code point, and need = 6m+16 (m is the pattern's code point count), so this
	// bound is wider than m+2
	b.get(x64.RCX, eNeed)
	a.ShrImm(x64.RCX, 2)
	a.AddImm(x64.RCX, 8)
	a.MovImm(x64.RDX, fSz)
	a.Imul(x64.RCX, x64.RDX)
	a.MovImm(x64.RDX, tagRx)
	b.call("@alloc")
	b.storeCell(x64.RAX, "rxPar")

	b.get(x64.RCX, eNeed)
	b.storeCell(x64.RCX, "rxProgCap")
	a.Mark(same)
	b.epilogue()
}

// @rx_compile (rcx = pattern text): compiles into this thread's instruction block and sets
// rxEntry/rxLen on completion. An illegal pattern throws code 10071 on the spot; the wording
// is in regexData.
//
// Compilation does NOT recurse: one nesting level is one frame, and frames live in rxPar's
// stack area, so the CPU stack is not touched and there is no "pattern nested too deep blows
// the stack" problem. The grammar shape is the same as the rtre reference: alt = concat
// ('|' concat)*, concat = piece*, piece = atom quantifier?. Two implementation differences:
//
//   - A fragment keeps ONE EXIT (one hole), and where two exits must be merged (`|`, `?`, `+`)
//     a jmp is emitted as the join - one extra instruction in exchange for dropping the whole
//     "the hole is a table" bookkeeping.
//   - A quantifier attaches to "the atom just consumed" while an atom must look ahead to the
//     quantifier to be classified, so each level keeps a last slot: the previous atom is merged
//     into the accumulated run (lFlush) only when the next atom or structural token is read.
//
// Rule: the five subroutines (lEmit/lFlush/lEmpty/lMergeAlt/lAdd) may clobber registers freely,
// and every live value of the processor sits in a frame slot. The cmp chain in the main loop
// contains no call, so kCP may be fetched into RSI and used up.
func rxCompile(b *rt) {
	const (
		kPat   = iota
		kData  // start of the pattern bytes
		kN     // byte count
		kI     // cursor: byte index
		kCur   // address of the next instruction
		kEnd   // end of the instruction block
		kFrame // the frame of the current level
		kDepth // which level
		kCP    // the code point just decoded
		kFragS // scratch: start of a fragment
		kFragH // scratch: its exit
		kTmp1
		kTmp2
		kEOp // emit's six input slots, laid out consecutively
		kEArg
		kEOut1
		kEOut2
		kEClLo
		kEClN
		kClLo  // character class: where the first range is
		kClN   // character class: how many ranges accumulated
		kNeg   // character class: negated or not
		kFirst // character class: still at the first position (a ] here is part of the content)
	)
	a := b.a
	b.prologue()
	b.put(kPat, x64.RCX)

	lEmit := b.label() // the closures below all call it, so it needs a fixed label first

	// kon/inc: write a constant into a frame slot, add a constant to a frame slot. Heavily
	// used below.
	kon := func(slot int, v int64) {
		a.MovImm(x64.RAX, v)
		b.put(slot, x64.RAX)
	}
	inc := func(slot int, v int64) {
		b.get(x64.RAX, slot)
		a.AddImm(x64.RAX, int32(v))
		b.put(slot, x64.RAX)
	}
	// prep fills in emit's six input slots.
	prep := func(op int64, arg, out1, out2, clLo, clN rxIn) {
		for i, v := range [6]rxIn{{imm: op, isImm: true}, arg, out1, out2, clLo, clN} {
			if v.isImm {
				a.MovImm(x64.RAX, v.imm)
			} else {
				b.get(x64.RAX, v.slot)
			}
			b.put(kEOp+i, x64.RAX)
		}
	}
	// blank emits an instruction whose other inputs are all 0 (jmp/any/anchor/match): of the
	// six inputs only the opcode is nonzero. It must be used after kEOut1/kEOut2 are already
	// stored, otherwise it would clear those two slots.
	blank := func(op int64) {
		prep(op, rxi(0), rxi(0), rxi(0), rxi(0), rxi(0))
		a.Call(lEmit)
	}
	// clsOnly emits a character class: ranges in [kClLo, +kClN), negated or not per kNeg.
	clsOnly := func() {
		prep(rxClass, rxs(kNeg), rxi(0), rxi(0), rxs(kClLo), rxs(kClN))
		a.Call(lEmit)
	}
	// decode decodes one code point at the cursor and advances the cursor by one code point.
	// The code point goes into kCP.
	decode := func() {
		b.get(x64.RAX, kData)
		b.get(x64.RCX, kI)
		a.Add(x64.RAX, x64.RCX)
		decodeRune(b)
		b.put(kCP, x64.RSI)
		b.get(x64.RAX, kI)
		a.Add(x64.RAX, x64.RDI)
		b.put(kI, x64.RAX)
	}
	// peek puts the one **byte** at the cursor into RAX. Used only to recognise the ASCII
	// tokens `)`, `?`, `-`, `]`, `^`: their byte values never appear in any byte of a
	// multi-byte character (UTF-8 continuation bytes are all >= 0x80).
	peek := func() {
		b.get(x64.RAX, kData)
		b.get(x64.RCX, kI)
		a.Add(x64.RAX, x64.RCX)
		a.MovZX8(x64.RAX, x64.RAX, 0)
	}
	// rest checks whether there is content after the cursor: if not, jump to at.
	rest := func(at x64.Label) {
		b.get(x64.RAX, kI)
		b.get(x64.RCX, kN)
		a.Cmp(x64.RAX, x64.RCX)
		a.Jcc(x64.AE, at)
	}
	// setNeg sets kNeg to v (the branch that recognises the uppercase \D \W \S)
	setNeg := func(v int64) { kon(kNeg, v) }

	// Declare all labels up front: the handler branches have forward jumps.
	lTop := b.label()
	lFlush := b.label()
	lFlushRet := b.label()
	lFlushChain := b.label()
	lFlushClear := b.label()
	lEmpty := b.label()
	lMergeAlt := b.label()
	lMergeGo := b.label()
	lMergeRet := b.label()
	lLeafTail := b.label() // rax = the address of the instruction just emitted: hang it as last, then return to the main loop
	lSetLast := b.label()  // hang the kFragS/kFragH fragment as last
	lRune := b.label()
	lAny := b.label()
	lBol := b.label()
	lEol := b.label()
	lParen := b.label()
	lRParen := b.label()
	lPendOK := b.label()
	lBar := b.label()
	lAltOK := b.label()
	lStar := b.label()
	lPlus := b.label()
	lMay := b.label()
	lEsc := b.label()
	lEscRef := b.label()
	lCls := b.label()
	lClsCare := b.label()
	lClsTop := b.label()
	lClsNotClose := b.label()
	lClsLo := b.label()
	lClsOne := b.label()
	lClsRange := b.label()
	lClsAdd := b.label()
	lClsDone := b.label()
	lClsEmit := b.label()
	lClsBS := b.label()
	lEscD, lEscW, lEscS := b.label(), b.label(), b.label()
	lInD, lInW, lInS := b.label(), b.label(), b.label()
	lDone := b.label()
	lDoneGo := b.label()

	// bad leaves one landing point for "throw code 10071": those runs of instructions are
	// emitted after the main flow rather than wedged between the handlers.
	var badLbl []x64.Label
	var badMsg []string
	bad := func(name string) x64.Label {
		l := b.label()
		badLbl = append(badLbl, l)
		badMsg = append(badMsg, name)
		return l
	}

	// ---- setup: measure the pattern, take a new block, set up the cursor and level 0 ----
	b.get(x64.RAX, kPat)
	a.MovLoad(x64.RCX, x64.RAX, StrBytes)
	b.put(kN, x64.RCX)
	a.AddImm(x64.RAX, strHead)
	b.put(kData, x64.RAX)
	a.Test(x64.RCX, x64.RCX)
	a.Jcc(x64.E, bad("sRxEmpty"))
	// Upper bound: one pattern token contributes at most six instructions. The worst case is
	// `\s` (two code points need seven instructions: one class plus six ranges), so the factor
	// 6 is set to match it; if it is truly exceeded, lEmit's bounds check throws on the spot
	// and never writes out of bounds.
	b.get(x64.RAX, kPat)
	a.MovLoad(x64.RAX, x64.RAX, StrCount)
	a.MovImm(x64.RCX, 6)
	a.Imul(x64.RAX, x64.RCX)
	a.AddImm(x64.RAX, 16)
	a.Mov(x64.RCX, x64.RAX)
	b.call("@rx_ensure")
	b.loadCell(x64.RAX, "rxProg")
	b.put(kCur, x64.RAX)
	b.put(kTmp1, x64.RAX)
	b.loadCell(x64.RAX, "rxProgCap")
	a.MovImm(x64.RCX, rxISz)
	a.Imul(x64.RAX, x64.RCX)
	b.get(x64.RCX, kTmp1)
	a.Add(x64.RAX, x64.RCX)
	b.put(kEnd, x64.RAX)
	b.loadCell(x64.RAX, "rxPar")
	b.put(kFrame, x64.RAX)
	kon(kDepth, 0)
	kon(kI, 0)
	b.get(x64.RCX, kFrame)
	a.Xor(x64.RAX, x64.RAX)
	for _, off := range [7]int32{fPendS, fPendH, fAltS, fAltH, fLastS, fLastH, fLastQ} {
		a.MovStore(x64.RCX, off, x64.RAX)
	}

	// ---- main loop: recognise one token ----
	a.Mark(lTop)
	rest(lDone)
	decode()
	b.get(x64.RSI, kCP)
	for _, c := range []struct {
		ch rune
		l  x64.Label
	}{
		{'(', lParen}, {')', lRParen}, {'|', lBar}, {'*', lStar}, {'+', lPlus}, {'?', lMay},
		{'[', lCls}, {'\\', lEsc}, {'.', lAny}, {'^', lBol}, {'$', lEol},
	} {
		a.CmpImm(x64.RSI, int32(c.ch))
		a.Jcc(x64.E, c.l)
	}
	a.CmpImm(x64.RSI, '{')
	a.Jcc(x64.E, bad("sRxBrace"))
	a.Jmp(lRune)

	// ---- a literal code point: kCP is it ----
	a.Mark(lRune)
	a.Call(lFlush)
	prep(rxRune, rxs(kCP), rxi(0), rxi(0), rxi(0), rxi(0))
	a.Call(lEmit)
	a.Jmp(lLeafTail)

	// ---- `.`: any one code point, newline included ----
	a.Mark(lAny)
	a.Call(lFlush)
	blank(rxAny)
	a.Jmp(lLeafTail)

	// ---- anchors: match only the start and end of the whole text ----
	a.Mark(lBol)
	a.Call(lFlush)
	blank(rxBol)
	a.Jmp(lLeafTail)
	a.Mark(lEol)
	a.Call(lFlush)
	blank(rxEol)
	a.Jmp(lLeafTail)

	// ---- `(`: open a level. The new level is zeroed, the old one stays in place - closing a
	// level only moves the frame pointer back ----
	a.Mark(lParen)
	a.Call(lFlush)
	rest(bad("sRxParen"))
	peek()
	a.CmpImm(x64.RAX, ')')
	a.Jcc(x64.E, bad("sRxGroup"))
	a.CmpImm(x64.RAX, '?')
	a.Jcc(x64.E, bad("sRxGroup"))
	b.get(x64.RCX, kFrame)
	a.AddImm(x64.RCX, fSz)
	b.put(kFrame, x64.RCX)
	a.Xor(x64.RAX, x64.RAX)
	for _, off := range [7]int32{fPendS, fPendH, fAltS, fAltH, fLastS, fLastH, fLastQ} {
		a.MovStore(x64.RCX, off, x64.RAX)
	}
	inc(kDepth, 1)
	a.Jmp(lTop)

	// ---- `)`: this level is done; its fragment becomes the parent level's last ----
	a.Mark(lRParen)
	a.Call(lFlush)
	a.Call(lMergeAlt)
	b.get(x64.RCX, kFrame)
	a.MovLoad(x64.RAX, x64.RCX, fPendS)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.NE, lPendOK)
	a.Call(lEmpty) // the empty branch of `(|x)` or `(a|)`
	a.Mark(lPendOK)
	b.get(x64.RCX, kFrame)
	a.MovLoad(x64.RAX, x64.RCX, fPendS)
	b.put(kFragS, x64.RAX)
	a.MovLoad(x64.RAX, x64.RCX, fPendH)
	b.put(kFragH, x64.RAX)
	a.AddImm(x64.RCX, -fSz)
	b.put(kFrame, x64.RCX)
	inc(kDepth, -1)
	b.get(x64.RAX, kDepth)
	a.CmpImm(x64.RAX, 0)
	a.Jcc(x64.L, bad("sRxParen")) // an extra )
	a.Jmp(lSetLast)

	// ---- `|`: this segment ends; merge with the left branch, and the result waits for the
	// right branch ----
	a.Mark(lBar)
	a.Call(lFlush)
	a.Call(lMergeAlt)
	b.get(x64.RCX, kFrame)
	a.MovLoad(x64.RAX, x64.RCX, fPendS)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.NE, lAltOK)
	a.Call(lEmpty)
	a.Mark(lAltOK)
	b.get(x64.RCX, kFrame)
	a.MovLoad(x64.RDX, x64.RCX, fPendS)
	a.MovStore(x64.RCX, fAltS, x64.RDX)
	a.MovLoad(x64.RDX, x64.RCX, fPendH)
	a.MovStore(x64.RCX, fAltH, x64.RDX)
	a.Xor(x64.RDX, x64.RDX)
	a.MovStore(x64.RCX, fPendS, x64.RDX)
	a.MovStore(x64.RCX, fPendH, x64.RDX)
	a.Jmp(lTop)

	// ---- the three quantifiers. All first reject "nothing to quantify" and "two quantifiers
	// on the same atom" (a**, a*? are all caught here) ----
	quantHead := func() {
		b.get(x64.RCX, kFrame)
		a.MovLoad(x64.RAX, x64.RCX, fLastS)
		a.Test(x64.RAX, x64.RAX)
		a.Jcc(x64.E, bad("sRxQuant"))
		a.MovLoad(x64.RAX, x64.RCX, fLastQ)
		a.Test(x64.RAX, x64.RAX)
		a.Jcc(x64.NE, bad("sRxQuant"))
		a.MovImm(x64.RAX, 1)
		a.MovStore(x64.RCX, fLastQ, x64.RAX)
	}
	splitToLast := func() { // split's out1 = last's start, other inputs zeroed
		b.get(x64.RCX, kFrame)
		a.MovLoad(x64.RAX, x64.RCX, fLastS)
		b.put(kEOut1, x64.RAX)
		kon(kEOp, rxSplit)
		kon(kEArg, 0)
		kon(kEOut2, 0)
		kon(kEClLo, 0)
		kon(kEClN, 0)
		a.Call(lEmit)
	}
	a.Mark(lStar)
	quantHead()
	// sp = split(out1 = e's start); e's exit loops back to sp; this branch's hole becomes sp.out2
	splitToLast()
	b.put(kTmp1, x64.RAX)
	b.get(x64.RCX, kFrame)
	a.MovLoad(x64.RDX, x64.RCX, fLastH)
	b.get(x64.RAX, kTmp1)
	a.MovStore(x64.RDX, 0, x64.RAX)
	a.MovStore(x64.RCX, fLastS, x64.RAX)
	a.AddImm(x64.RAX, rxOut2)
	a.MovStore(x64.RCX, fLastH, x64.RAX)
	a.Jmp(lTop)

	a.Mark(lPlus)
	quantHead()
	// J = jmp; sp = split(out1 = e's start); J.out1 -> sp; e's exit -> J; hole = sp.out2
	blank(rxJmp)
	b.put(kTmp1, x64.RAX) // J
	splitToLast()
	b.put(kTmp2, x64.RAX) // sp
	b.get(x64.RAX, kTmp1)
	b.get(x64.RDX, kTmp2)
	a.MovStore(x64.RAX, rxOut1, x64.RDX)
	b.get(x64.RCX, kFrame)
	a.MovLoad(x64.R8, x64.RCX, fLastH)
	a.MovStore(x64.R8, 0, x64.RAX) // e's exit -> J
	b.get(x64.RDX, kTmp2)
	a.AddImm(x64.RDX, rxOut2)
	a.MovStore(x64.RCX, fLastH, x64.RDX)
	a.Jmp(lTop)

	a.Mark(lMay)
	quantHead()
	// sp = split(out1 = e's start); J = jmp; sp.out2 -> J; e's exit -> J; this branch = {sp, J.out1}
	splitToLast()
	b.put(kTmp1, x64.RAX) // sp
	blank(rxJmp)
	b.put(kTmp2, x64.RAX) // J
	b.get(x64.RAX, kTmp1)
	b.get(x64.RDX, kTmp2)
	a.MovStore(x64.RAX, rxOut2, x64.RDX)
	b.get(x64.RCX, kFrame)
	a.MovLoad(x64.R8, x64.RCX, fLastH)
	a.MovStore(x64.R8, 0, x64.RDX) // e's exit -> J
	a.MovStore(x64.RCX, fLastS, x64.RAX)
	a.AddImm(x64.RDX, rxOut1)
	a.MovStore(x64.RCX, fLastH, x64.RDX)
	a.Jmp(lTop)

	// ---- `\`: the six classes, two explicitly unsupported tokens, everything else is literal ----
	a.Mark(lEsc)
	rest(bad("sRxSlash"))
	decode()
	b.get(x64.RSI, kCP)
	for _, c := range []struct {
		ch  rune
		neg int64
		tgt x64.Label
	}{
		{'d', 0, lEscD}, {'w', 0, lEscW}, {'s', 0, lEscS},
		{'D', 1, lEscD}, {'W', 1, lEscW}, {'S', 1, lEscS},
	} {
		a.CmpImm(x64.RSI, int32(c.ch))
		yes := b.label()
		a.Jcc(x64.NE, yes)
		setNeg(c.neg)
		a.Jmp(c.tgt)
		a.Mark(yes)
	}
	for _, c := range []struct {
		ch rune
		l  x64.Label
	}{{'b', bad("sRxBound")}, {'B', bad("sRxBound")}} {
		a.CmpImm(x64.RSI, int32(c.ch))
		a.Jcc(x64.E, c.l)
	}
	a.CmpImm(x64.RSI, '1')
	a.Jcc(x64.B, lRune) // below '1': not a digit, treat as literal
	a.CmpImm(x64.RSI, '9')
	a.Jcc(x64.A, lRune)
	a.Jmp(lEscRef)
	a.Mark(lEscRef)
	b.throwWith(codeRx, "sRxRef")

	// ---- the three classes outside a group: ranges plus one character class ----
	wholeClass := func(l x64.Label, tabs [][2]int64) {
		a.Mark(l)
		a.Call(lFlush)
		b.get(x64.RAX, kCur)
		b.put(kClLo, x64.RAX)
		for _, t := range tabs {
			prep(rxRange, rxi(t[0]), rxi(t[1]), rxi(0), rxi(0), rxi(0))
			a.Call(lEmit)
		}
		kon(kClN, int64(len(tabs)))
		a.Jmp(lClsEmit)
	}
	wholeClass(lEscD, rxD)
	wholeClass(lEscW, rxW)
	wholeClass(lEscS, rxS)

	// ---- character class `[...]` ----
	a.Mark(lCls)
	a.Call(lFlush)
	kon(kNeg, 0)
	kon(kClN, 0)
	kon(kFirst, 1)
	b.get(x64.RAX, kCur)
	b.put(kClLo, x64.RAX) // the first range lands here
	rest(bad("sRxBracket"))
	peek()
	a.CmpImm(x64.RAX, '^')
	noNeg := b.label()
	a.Jcc(x64.NE, noNeg)
	inc(kI, 1)
	kon(kNeg, 1)
	a.Mark(noNeg)
	a.Jmp(lClsTop)

	a.Mark(lClsTop)
	rest(bad("sRxBracket"))
	decode()
	b.get(x64.RSI, kCP)
	a.CmpImm(x64.RSI, ']')
	a.Jcc(x64.NE, lClsNotClose)
	b.get(x64.RAX, kFirst)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, lClsDone) // a ] not at the first position: close the class
	a.Mark(lClsNotClose)
	kon(kFirst, 0)
	b.get(x64.RSI, kCP)
	a.CmpImm(x64.RSI, '\\')
	a.Jcc(x64.NE, lClsLo)

	// ---- backslash inside a class ----
	a.Mark(lClsCare)
	rest(bad("sRxSlash"))
	decode()
	b.get(x64.RSI, kCP)
	for _, c := range []struct {
		ch rune
		l  x64.Label
	}{{'d', lInD}, {'w', lInW}, {'s', lInS}} {
		a.CmpImm(x64.RSI, int32(c.ch))
		a.Jcc(x64.E, c.l)
	}
	for _, c := range []struct {
		ch rune
		l  x64.Label
	}{{'D', bad("sRxNegCls")}, {'W', bad("sRxNegCls")}, {'S', bad("sRxNegCls")},
		{'B', bad("sRxBound")}, {'b', lClsBS}} {
		a.CmpImm(x64.RSI, int32(c.ch))
		a.Jcc(x64.E, c.l)
	}
	a.Jmp(lClsLo) // the \\, \. , \] kind: the character after the backslash itself
	a.Mark(lClsBS)
	kon(kCP, 8) // \b inside a class means the backspace control character
	a.Jmp(lClsLo)

	// \d \w \s inside a class: only add ranges, do not emit a new character class (kClLo is
	// already set before the first range)
	inClass := func(l x64.Label, tabs [][2]int64) {
		a.Mark(l)
		for _, t := range tabs {
			prep(rxRange, rxi(t[0]), rxi(t[1]), rxi(0), rxi(0), rxi(0))
			a.Call(lEmit)
		}
		inc(kClN, int64(len(tabs)))
		a.Jmp(lClsTop)
	}
	inClass(lInD, rxD)
	inClass(lInW, rxW)
	inClass(lInS, rxS)

	// ---- kCP is the lower bound of this range; check whether what follows forms a range ----
	a.Mark(lClsLo)
	b.get(x64.RAX, kCP)
	b.put(kTmp1, x64.RAX) // save the lower bound: decoding the upper bound will clobber kCP
	rest(lClsOne)
	peek()
	a.CmpImm(x64.RAX, '-')
	a.Jcc(x64.NE, lClsOne)
	b.get(x64.RAX, kI)
	a.AddImm(x64.RAX, 1)
	b.get(x64.RCX, kN)
	a.Cmp(x64.RAX, x64.RCX)
	a.Jcc(x64.AE, lClsOne) // nothing after '-': it counts as a literal
	b.get(x64.RAX, kData)
	b.get(x64.RCX, kI)
	a.Add(x64.RAX, x64.RCX)
	a.AddImm(x64.RAX, 1)
	a.MovZX8(x64.RAX, x64.RAX, 0)
	a.CmpImm(x64.RAX, ']')
	a.Jcc(x64.E, lClsOne) // `[a-]`: a trailing '-' counts as a literal
	inc(kI, 1)
	rest(bad("sRxSlash"))
	decode()
	b.get(x64.RSI, kCP)
	a.CmpImm(x64.RSI, '\\')
	a.Jcc(x64.NE, lClsRange)
	rest(bad("sRxSlash"))
	decode() // `[a-\]]`: the upper bound can also be the character after a backslash
	a.Mark(lClsRange)
	b.get(x64.RSI, kCP)
	b.get(x64.RDX, kTmp1)
	a.Cmp(x64.RSI, x64.RDX)
	a.Jcc(x64.L, bad("sRxRange"))
	b.get(x64.RAX, kCP)
	b.put(kTmp2, x64.RAX)
	a.Jmp(lClsAdd)

	a.Mark(lClsOne)
	b.get(x64.RAX, kCP)
	b.put(kTmp2, x64.RAX)
	a.Mark(lClsAdd)
	prep(rxRange, rxs(kTmp1), rxs(kTmp2), rxi(0), rxi(0), rxi(0))
	a.Call(lEmit)
	inc(kClN, 1)
	a.Jmp(lClsTop)

	a.Mark(lClsDone)
	a.Mark(lClsEmit) // the closing character class: the ranges are already in [kClLo, +kClN)
	clsOnly()
	a.Jmp(lLeafTail)

	// ---- finish: merge the outermost fragment with the pending left branch, and connect the
	// exit to iMatch ----
	a.Mark(lDone)
	b.get(x64.RAX, kDepth)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.NE, bad("sRxParen")) // unclosed like `(abc`
	a.Call(lFlush)
	a.Call(lMergeAlt)
	b.get(x64.RCX, kFrame)
	a.MovLoad(x64.RAX, x64.RCX, fPendS)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.NE, lDoneGo)
	a.Call(lEmpty)
	a.Mark(lDoneGo)
	b.get(x64.RCX, kFrame)
	a.MovLoad(x64.RDX, x64.RCX, fPendS)
	b.put(kTmp1, x64.RDX)
	a.MovLoad(x64.RDX, x64.RCX, fPendH)
	b.put(kTmp2, x64.RDX)
	blank(rxMatch) // the finish instruction: the newest slot when emitted, positioned after the fragment's exit
	b.get(x64.RDX, kTmp2)
	a.MovStore(x64.RDX, 0, x64.RAX)
	b.get(x64.RAX, kTmp1)
	b.storeCell(x64.RAX, "rxEntry")
	b.get(x64.RAX, kCur)
	b.loadCell(x64.RCX, "rxProg")
	a.Sub(x64.RAX, x64.RCX)
	b.storeCell(x64.RAX, "rxLen")
	b.epilogue()

	// ---- the two last slots: written here when a leaf is just emitted or a group just closed ----
	a.Mark(lLeafTail)
	b.put(kFragS, x64.RAX)
	a.AddImm(x64.RAX, rxOut1)
	b.put(kFragH, x64.RAX)
	a.Mark(lSetLast)
	b.get(x64.RAX, kFragS)
	b.get(x64.RCX, kFrame)
	a.MovStore(x64.RCX, fLastS, x64.RAX)
	b.get(x64.RDX, kFragH)
	a.MovStore(x64.RCX, fLastH, x64.RDX)
	a.Xor(x64.RDX, x64.RDX)
	a.MovStore(x64.RCX, fLastQ, x64.RDX)
	a.Jmp(lTop)

	// ---- the five subroutines ----
	a.Mark(lEmit)
	// Emit one instruction at [kCur]: the six inputs come from the kEOp.. slots, and rax
	// returns the address of this instruction.
	b.get(x64.RAX, kCur)
	b.get(x64.RCX, kEnd)
	a.Mov(x64.RDX, x64.RAX)
	a.AddImm(x64.RDX, rxISz)
	a.Cmp(x64.RDX, x64.RCX)
	a.Jcc(x64.A, bad("sRxTooBig"))
	a.Xor(x64.RDX, x64.RDX)
	a.MovStore(x64.RAX, rxSeen, x64.RDX)
	for i, off := range [6]int32{rxOp, rxArg, rxOut1, rxOut2, rxClLo, rxClN} {
		b.get(x64.RCX, kEOp+i)
		a.MovStore(x64.RAX, off, x64.RCX)
	}
	// Advance the cursor by one position; RAX still holds this instruction's address - a mov
	// to memory does not change the register, so no separate save is needed
	a.Mov(x64.RCX, x64.RAX)
	a.AddImm(x64.RCX, rxISz)
	b.put(kCur, x64.RCX)
	a.Ret()

	a.Mark(lFlush)
	b.get(x64.RCX, kFrame)
	a.MovLoad(x64.RAX, x64.RCX, fLastS)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, lFlushRet)
	a.MovLoad(x64.RDX, x64.RCX, fPendS)
	a.Test(x64.RDX, x64.RDX)
	a.Jcc(x64.NE, lFlushChain)
	a.MovStore(x64.RCX, fPendS, x64.RAX)
	a.MovLoad(x64.RDX, x64.RCX, fLastH)
	a.MovStore(x64.RCX, fPendH, x64.RDX)
	a.Jmp(lFlushClear)
	a.Mark(lFlushChain)
	a.MovLoad(x64.RDX, x64.RCX, fPendH)
	a.MovStore(x64.RDX, 0, x64.RAX) // the previous exit is connected here
	a.MovLoad(x64.RDX, x64.RCX, fLastH)
	a.MovStore(x64.RCX, fPendH, x64.RDX)
	a.Mark(lFlushClear)
	a.Xor(x64.RDX, x64.RDX)
	a.MovStore(x64.RCX, fLastS, x64.RDX)
	a.MovStore(x64.RCX, fLastH, x64.RDX)
	a.Mark(lFlushRet)
	a.Ret()

	a.Mark(lEmpty)
	// A segment that consumes nothing: one jmp, whose out1 is this segment's exit.
	blank(rxJmp)
	b.get(x64.RCX, kFrame)
	a.MovStore(x64.RCX, fPendS, x64.RAX)
	a.AddImm(x64.RAX, rxOut1)
	a.MovStore(x64.RCX, fPendH, x64.RAX)
	a.Ret()

	a.Mark(lMergeAlt)
	// Merge the pending left branch with the accumulated segment: split(out1 = left, out2 =
	// right), both tails jump to a joining jmp, whose out1 is this branch's exit. It is a
	// no-op when no `|` has been seen.
	b.get(x64.RCX, kFrame)
	a.MovLoad(x64.RAX, x64.RCX, fAltS)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, lMergeRet)
	a.MovLoad(x64.RAX, x64.RCX, fPendS)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.NE, lMergeGo)
	a.Call(lEmpty)
	a.Mark(lMergeGo)
	b.get(x64.RCX, kFrame)
	a.MovLoad(x64.RAX, x64.RCX, fAltS)
	b.put(kEOut1, x64.RAX)
	a.MovLoad(x64.RAX, x64.RCX, fPendS)
	b.put(kEOut2, x64.RAX)
	kon(kEOp, rxSplit)
	kon(kEArg, 0)
	kon(kEClLo, 0)
	kon(kEClN, 0)
	a.Call(lEmit)
	b.put(kTmp1, x64.RAX)
	blank(rxJmp)
	b.put(kTmp2, x64.RAX)
	b.get(x64.R8, kTmp2)
	b.get(x64.RCX, kFrame)
	a.MovLoad(x64.RDX, x64.RCX, fAltH)
	a.MovStore(x64.RDX, 0, x64.R8)
	a.MovLoad(x64.RDX, x64.RCX, fPendH)
	a.MovStore(x64.RDX, 0, x64.R8)
	b.get(x64.RDX, kTmp1)
	a.MovStore(x64.RCX, fPendS, x64.RDX)
	a.AddImm(x64.R8, rxOut1)
	a.MovStore(x64.RCX, fPendH, x64.R8)
	a.Xor(x64.RDX, x64.RDX)
	a.MovStore(x64.RCX, fAltS, x64.RDX)
	a.MovStore(x64.RCX, fAltH, x64.RDX)
	a.Mark(lMergeRet)
	a.Ret()

	// ---- the twelve throw points for code 10071 ----
	for i, l := range badLbl {
		a.Mark(l)
		b.throwWith(codeRx, badMsg[i])
	}
}

// @rx_at (rcx = byte offset, rdx = text): try once from that position, returning rax =
// whether it matched and rdx = where it ended (an empty match counts: rdx = rcx). The pattern
// is read from the static slot rxEntry, so this must be called after @rx_compile. The thread
// list is re-laid one position at a time: cur/next alternate, and the dfs stack walks the edges
// that consume nothing (split, jmp, anchors) - a slot that already entered does not enter again
// (the +48 position in the instruction), cleared wholesale at the start of each match (the
// block is small, which is cheaper than multiplying by an id every pass and avoids
// id-wrap-around bookkeeping). Reaching a finish instruction closes the rest of this pass:
// everything already in the table is more preferred and gets to run, everything not yet walked
// may no longer enter.
func rxAt(b *rt) {
	const (
		aText = iota
		aData
		aN
		aPos  // the position currently being consumed
		aAPos // the position of this pass's closure (anchors look at this, not aPos)
		aDfs
		aTop
		aCur
		aCurN
		aNext
		aNextN
		aList // lAdd's target: which table to add to
		aListN
		aPC // lAdd's input
		aEnd
		aFound
		aSealed
		aRune // the code point decoded at this position
		aW    // how many bytes it takes
		aWalk
		aStop
		aProg
		aPEnd
	)
	a := b.a
	b.prologue()
	b.put(aPos, x64.RCX)
	b.put(aText, x64.RDX)

	kon := func(slot int, v int64) {
		a.MovImm(x64.RAX, v)
		b.put(slot, x64.RAX)
	}
	lAdd := b.label()
	lAddTop := b.label()
	lAddRet := b.label()
	lAddSealed := b.label()
	lSplit := b.label()
	lJmp := b.label()
	lBol := b.label()
	lEol := b.label()
	lMatch := b.label()
	lLeaf := b.label()
	lTop := b.label()
	lStep := b.label()
	lStepDone := b.label()
	lOk := b.label()
	lTryCls := b.label()
	lClsTop := b.label()
	lClsNext := b.label()
	lClsDone := b.label()
	lClsNeg := b.label()
	lOut := b.label()

	// push pushes along an out edge: 0 means "this side is not connected", skip it.
	push := func(base int, off int32) {
		if off == 0 {
			a.Mov(x64.RDX, base)
		} else {
			a.MovLoad(x64.RDX, base, off)
		}
		yes := b.label()
		a.Test(x64.RDX, x64.RDX)
		a.Jcc(x64.E, yes)
		b.get(x64.RAX, aTop)
		b.get(x64.R8, aDfs)
		a.MovImm(x64.R9, 8)
		a.Imul(x64.RAX, x64.R9)
		a.Add(x64.RAX, x64.R8)
		a.MovStore(x64.RAX, 0, x64.RDX)
		b.get(x64.RAX, aTop)
		a.AddImm(x64.RAX, 1)
		b.put(aTop, x64.RAX)
		a.Mark(yes)
	}

	// The two text slots
	b.get(x64.RAX, aText)
	a.MovLoad(x64.RCX, x64.RAX, StrBytes)
	b.put(aN, x64.RCX)
	a.AddImm(x64.RAX, strHead)
	b.put(aData, x64.RAX)

	// Clear "has this position been entered": must be cleared before every walk along an edge
	// that consumes nothing (same meaning as the rtre reference's per-cell id rotation).
	// Not clearing means "a+ cannot enter its second round" - the same slot must be able to
	// enter the table at two positions.
	lClear := b.label()
	a.Call(lClear)

	// The three thread-table blocks: dfs(2c+4) | cur(c+2) | next(c+2)
	b.loadCell(x64.RAX, "rxScr")
	b.put(aDfs, x64.RAX)
	b.loadCell(x64.RDX, "rxProgCap")
	a.MovImm(x64.R8, 2)
	a.Imul(x64.RDX, x64.R8)
	a.AddImm(x64.RDX, 4)
	a.MovImm(x64.R8, 8)
	a.Imul(x64.RDX, x64.R8)
	b.get(x64.RAX, aDfs)
	a.Add(x64.RAX, x64.RDX)
	b.put(aCur, x64.RAX)
	b.loadCell(x64.RDX, "rxProgCap")
	a.AddImm(x64.RDX, 2)
	a.MovImm(x64.R8, 8)
	a.Imul(x64.RDX, x64.R8)
	a.Add(x64.RAX, x64.RDX)
	b.put(aNext, x64.RAX)

	kon(aFound, 0)
	kon(aEnd, 0)
	kon(aSealed, 0)
	kon(aTop, 0)
	kon(aCurN, 0)
	b.get(x64.RAX, aPos)
	b.put(aAPos, x64.RAX)
	b.get(x64.RAX, aCur)
	b.put(aList, x64.RAX)
	kon(aListN, 0)
	b.loadCell(x64.RAX, "rxEntry")
	b.put(aPC, x64.RAX)
	a.Call(lAdd)
	b.get(x64.RAX, aListN) // however many the initial closure added, that is how many cur has
	b.put(aCurN, x64.RAX)
	a.Jmp(lTop)

	// ---- advance one position at a time ----
	a.Mark(lTop)
	b.get(x64.RAX, aCurN)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, lOut)
	b.get(x64.RAX, aPos)
	b.get(x64.RCX, aN)
	a.Cmp(x64.RAX, x64.RCX)
	a.Jcc(x64.AE, lOut)
	a.Call(lClear) // each slot starts a new closure round: the "entered" marks are void here
	b.get(x64.RAX, aData)
	b.get(x64.RCX, aPos)
	a.Add(x64.RAX, x64.RCX)
	decodeRune(b) // rsi = code point, rdi = byte count
	b.put(aRune, x64.RSI)
	b.put(aW, x64.RDI)
	kon(aNextN, 0)
	kon(aSealed, 0)
	b.get(x64.RAX, aCur)
	b.put(aWalk, x64.RAX)
	b.get(x64.RDX, aCurN)
	a.MovImm(x64.R8, 8)
	a.Imul(x64.RDX, x64.R8)
	a.Add(x64.RAX, x64.RDX)
	b.put(aStop, x64.RAX)
	b.get(x64.RAX, aPos)
	b.get(x64.RCX, aW)
	a.Add(x64.RAX, x64.RCX)
	b.put(aAPos, x64.RAX)

	a.Mark(lStep)
	b.get(x64.RAX, aWalk)
	b.get(x64.RCX, aStop)
	a.Cmp(x64.RAX, x64.RCX)
	a.Jcc(x64.AE, lStepDone)
	a.MovLoad(x64.RCX, x64.RAX, 0) // which instruction this thread is stopped at
	a.AddImm(x64.RAX, 8)
	b.put(aWalk, x64.RAX)
	a.MovLoad(x64.RAX, x64.RCX, rxOp)
	a.CmpImm(x64.RAX, rxAny)
	a.Jcc(x64.E, lOk)
	a.CmpImm(x64.RAX, rxRune)
	a.Jcc(x64.NE, lTryCls)
	a.MovLoad(x64.RDX, x64.RCX, rxArg)
	b.get(x64.RSI, aRune)
	a.Cmp(x64.RSI, x64.RDX)
	a.Jcc(x64.E, lOk)
	a.Jmp(lStep)
	a.Mark(lTryCls)
	a.CmpImm(x64.RAX, rxClass)
	a.Jcc(x64.NE, lStep)
	// Character class: linear scan of the ranges (the count is single-digit, cheaper than a
	// bitmap)
	b.get(x64.RSI, aRune)
	a.MovLoad(x64.RDX, x64.RCX, rxClLo)
	a.MovLoad(x64.R8, x64.RCX, rxClN)
	a.Xor(x64.R9, x64.R9)
	a.Mark(lClsTop)
	a.Test(x64.R8, x64.R8)
	a.Jcc(x64.E, lClsDone)
	a.MovLoad(x64.RAX, x64.RDX, rxArg)
	a.Cmp(x64.RSI, x64.RAX)
	a.Jcc(x64.B, lClsNext)
	a.MovLoad(x64.RAX, x64.RDX, rxOut1)
	a.Cmp(x64.RSI, x64.RAX)
	a.Jcc(x64.A, lClsNext)
	a.MovImm(x64.R9, 1)
	a.Jmp(lClsDone)
	a.Mark(lClsNext)
	a.AddImm(x64.RDX, rxISz)
	a.AddImm(x64.R8, -1)
	a.Jmp(lClsTop)
	a.Mark(lClsDone)
	a.MovLoad(x64.RAX, x64.RCX, rxArg)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.NE, lClsNeg)
	a.Test(x64.R9, x64.R9)
	a.Jcc(x64.NE, lOk)
	a.Jmp(lStep)
	a.Mark(lClsNeg)
	a.Test(x64.R9, x64.R9)
	a.Jcc(x64.E, lOk)
	a.Jmp(lStep)

	a.Mark(lOk)
	a.MovLoad(x64.RDX, x64.RCX, rxOut1)
	b.put(aPC, x64.RDX)
	b.get(x64.RAX, aNext)
	b.put(aList, x64.RAX)
	b.get(x64.RAX, aNextN)
	b.put(aListN, x64.RAX)
	a.Call(lAdd)
	b.get(x64.RAX, aListN)
	b.put(aNextN, x64.RAX)
	a.Jmp(lStep)

	a.Mark(lStepDone)
	b.get(x64.RAX, aPos)
	b.get(x64.RCX, aW)
	a.Add(x64.RAX, x64.RCX)
	b.put(aPos, x64.RAX)
	b.get(x64.RAX, aCur)
	b.get(x64.RCX, aNext)
	b.put(aCur, x64.RCX)
	b.put(aNext, x64.RAX)
	b.get(x64.RAX, aCurN)
	b.get(x64.RCX, aNextN)
	b.put(aCurN, x64.RCX)
	b.put(aNextN, x64.RAX)
	a.Jmp(lTop)

	a.Mark(lOut)
	b.get(x64.RAX, aFound)
	b.get(x64.RDX, aEnd)
	b.epilogue()

	// ---- clear the "entered" marks: uses only those two cells and registers, no frame slots ----
	a.Mark(lClear)
	cTop := b.label()
	cRet := b.label()
	b.loadCell(x64.RAX, "rxProg")
	b.loadCell(x64.RCX, "rxLen")
	a.Add(x64.RAX, x64.RCX) // one byte past the end
	a.Mov(x64.RCX, x64.RAX)
	b.loadCell(x64.RAX, "rxProg")
	a.Mark(cTop)
	a.Cmp(x64.RAX, x64.RCX)
	a.Jcc(x64.AE, cRet)
	a.Xor(x64.RDX, x64.RDX)
	a.MovStore(x64.RAX, rxSeen, x64.RDX)
	a.AddImm(x64.RAX, rxISz)
	a.Jmp(cTop)
	a.Mark(cRet)
	a.Ret()

	// ---- the closure round that walks edges consuming nothing: an explicit stack, no CPU
	// stack ----
	a.Mark(lAdd)
	b.get(x64.RDX, aPC)
	push(x64.RDX, 0) // the input edge; push skips 0 on its own ("this side is not connected")
	a.Mark(lAddTop)
	b.get(x64.RAX, aTop)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, lAddRet)
	a.AddImm(x64.RAX, -1)
	b.put(aTop, x64.RAX)
	b.get(x64.RDX, aTop)
	a.MovImm(x64.R8, 8)
	a.Imul(x64.RDX, x64.R8)
	b.get(x64.RCX, aDfs)
	a.Add(x64.RDX, x64.RCX)
	a.MovLoad(x64.RCX, x64.RDX, 0)
	b.get(x64.RAX, aSealed)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.NE, lAddSealed)
	a.MovLoad(x64.RAX, x64.RCX, rxSeen)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.NE, lAddTop)
	a.MovImm(x64.RAX, 1)
	a.MovStore(x64.RCX, rxSeen, x64.RAX)
	a.MovLoad(x64.RAX, x64.RCX, rxOp)
	a.CmpImm(x64.RAX, rxSplit)
	a.Jcc(x64.E, lSplit)
	a.CmpImm(x64.RAX, rxJmp)
	a.Jcc(x64.E, lJmp)
	a.CmpImm(x64.RAX, rxBol)
	a.Jcc(x64.E, lBol)
	a.CmpImm(x64.RAX, rxEol)
	a.Jcc(x64.E, lEol)
	a.CmpImm(x64.RAX, rxMatch)
	a.Jcc(x64.E, lMatch)
	a.Jmp(lLeaf)

	a.Mark(lSplit)
	push(x64.RCX, rxOut2) // push the "skip" side first; out1 is pushed later and popped first -
	// that is where the priority comes from
	push(x64.RCX, rxOut1)
	a.Jmp(lAddTop)
	a.Mark(lJmp)
	push(x64.RCX, rxOut1)
	a.Jmp(lAddTop)
	a.Mark(lBol)
	b.get(x64.RAX, aAPos)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.NE, lAddTop)
	push(x64.RCX, rxOut1)
	a.Jmp(lAddTop)
	a.Mark(lEol)
	b.get(x64.RAX, aAPos)
	b.get(x64.RDX, aN)
	a.Cmp(x64.RAX, x64.RDX)
	a.Jcc(x64.NE, lAddTop)
	push(x64.RCX, rxOut1)
	a.Jmp(lAddTop)
	a.Mark(lMatch)
	b.get(x64.RDX, aAPos)
	b.put(aEnd, x64.RDX)
	a.MovImm(x64.RAX, 1)
	b.put(aFound, x64.RAX)
	b.put(aSealed, x64.RAX)
	a.Xor(x64.RAX, x64.RAX)
	b.put(aTop, x64.RAX)
	a.Ret()
	a.Mark(lAddSealed)
	a.Xor(x64.RDX, x64.RDX)
	b.put(aTop, x64.RDX)
	a.Ret()
	a.Mark(lLeaf)
	b.get(x64.RAX, aList)
	b.get(x64.RDX, aListN)
	a.MovImm(x64.R8, 8)
	a.Imul(x64.RDX, x64.R8)
	a.Add(x64.RDX, x64.RAX)
	a.MovStore(x64.RDX, 0, x64.RCX)
	b.get(x64.RAX, aListN)
	a.AddImm(x64.RAX, 1)
	b.put(aListN, x64.RAX)
	a.Jmp(lAddTop)
	a.Mark(lAddRet)
	a.Ret()
}

// @rx_scan (rcx = byte offset, rdx = text, r9 = 1 to accept non-empty only): returns rax =
// the start of the match (-1 when there is none) and rdx = the end. It searches the way rtre
// does: try from the frontmost position, otherwise move forward ONE CODE POINT and try again.
// The non-empty-only rule says a pattern that can match empty does not take a slot at every
// code point; find/replace/split all come through this step, so the rule is enforced in exactly
// one place.
func rxScan(b *rt) {
	const (
		sFrom = iota
		sText
		sMode
		sN
		sEnd
	)
	a := b.a
	b.prologue()
	b.put(sFrom, x64.RCX)
	b.put(sText, x64.RDX)
	b.put(sMode, x64.R9)
	b.get(x64.RAX, sText)
	a.MovLoad(x64.RCX, x64.RAX, StrBytes)
	b.put(sN, x64.RCX)

	sTop := b.label()
	sTry := b.label()
	sAdv := b.label()
	sHit := b.label()
	sNone := b.label()

	a.Mark(sTop)
	b.get(x64.RAX, sFrom)
	b.get(x64.RCX, sN)
	a.Cmp(x64.RAX, x64.RCX)
	a.Jcc(x64.A, sNone) // past the end
	b.get(x64.RDX, sMode)
	a.Test(x64.RDX, x64.RDX)
	a.Jcc(x64.E, sTry) // empty matches allowed: the end position must also be tried (`$` lands there)
	a.Cmp(x64.RAX, x64.RCX)
	a.Jcc(x64.AE, sNone) // non-empty only: starting from the last cell, nothing can be consumed
	a.Mark(sTry)
	b.get(x64.RCX, sFrom)
	b.get(x64.RDX, sText)
	b.call("@rx_at")
	b.put(sEnd, x64.RDX)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, sAdv)
	b.get(x64.RDX, sMode)
	a.Test(x64.RDX, x64.RDX)
	a.Jcc(x64.E, sHit)
	b.get(x64.RAX, sFrom)
	b.get(x64.RDX, sEnd)
	a.Cmp(x64.RDX, x64.RAX)
	a.Jcc(x64.A, sHit) // accept only if non-empty
	a.Mark(sAdv)
	b.get(x64.RAX, sFrom)
	b.get(x64.RCX, sN)
	a.Cmp(x64.RAX, x64.RCX)
	a.Jcc(x64.AE, sNone)
	b.get(x64.RAX, sText)
	b.get(x64.RCX, sFrom)
	a.Add(x64.RAX, x64.RCX)
	a.AddImm(x64.RAX, strHead)
	decodeRune(b) // rdi = how many bytes this position takes
	b.get(x64.RAX, sFrom)
	a.Add(x64.RAX, x64.RDI)
	b.put(sFrom, x64.RAX)
	a.Jmp(sTop)

	a.Mark(sHit)
	b.get(x64.RAX, sFrom)
	b.get(x64.RDX, sEnd)
	b.epilogue()
	a.Mark(sNone)
	a.MovImm(x64.RAX, -1)
	a.Xor(x64.RDX, x64.RDX)
	b.epilogue()
}

// @regex_match (rcx = text, rdx = pattern): returns rax = 1 when it matches / 0 when it
// does not. Matching the whole string is not required - add `^` and `$` at the two ends when
// needed. An empty match counts as matching.
func regexMatch(b *rt) {
	const (
		mText = iota
		mPat
	)
	a := b.a
	b.prologue()
	b.put(mText, x64.RCX)
	b.put(mPat, x64.RDX)
	b.get(x64.RCX, mPat)
	b.call("@rx_compile")
	a.MovImm(x64.RCX, 0)
	b.get(x64.RDX, mText)
	a.Xor(x64.R9, x64.R9)
	b.call("@rx_scan")
	// -1 means no match; do not use xor to clear flags before setcc (that pitfall also bit the
	// emitter once)
	a.CmpImm(x64.RAX, -1)
	a.Setcc(x64.NE, x64.RAX)
	a.MovZX8Reg(x64.RAX)
	b.epilogue()
}

// @regex_find (rcx = text, rdx = pattern): returns rax = list<string>, non-overlapping and
// in order of appearance. Every element is a run @str_sub just created, so the original block
// cannot be modified (and text may not be modified anyway). A pattern that can only match empty
// returns an empty list here - the other face of the "an empty match does not occupy a place
// repeatedly" rule.
func regexFind(b *rt) {
	const (
		fText = iota
		fPat
		fFrom
		fOut
		fStart
		fEnd
	)
	a := b.a
	b.prologue()
	b.put(fText, x64.RCX)
	b.put(fPat, x64.RDX)
	b.get(x64.RCX, fPat)
	b.call("@rx_compile")
	a.MovImm(x64.RCX, 0)
	a.MovImm(x64.RDX, 7) // the list type tag (the numbering rule is on the lowering side)
	b.call("@list_new")
	b.put(fOut, x64.RAX)
	a.MovImm(x64.RAX, 0)
	b.put(fFrom, x64.RAX)
	loop := b.label()
	done := b.label()
	a.Mark(loop)
	b.get(x64.RCX, fFrom)
	b.get(x64.RDX, fText)
	a.MovImm(x64.R9, 1)
	b.call("@rx_scan")
	a.CmpImm(x64.RAX, -1)
	a.Jcc(x64.E, done)
	b.put(fStart, x64.RAX)
	b.put(fEnd, x64.RDX)
	b.get(x64.RCX, fText)
	b.get(x64.RDX, fStart)
	b.get(x64.R8, fEnd)
	a.Sub(x64.R8, x64.RDX)
	b.call("@str_sub")
	a.Mov(x64.RDX, x64.RAX)
	b.get(x64.RCX, fOut)
	b.call("@list_add")
	b.get(x64.RAX, fEnd)
	b.put(fFrom, x64.RAX)
	a.Jmp(loop)
	a.Mark(done)
	b.get(x64.RAX, fOut)
	b.epilogue()
}

// @regex_split (rcx = text, rdx = pattern): returns rax = list<string>. The cut point
// itself is dropped and adjacent pieces that should be empty stay empty (the same rule as
// s.split); after an EMPTY match the search moves one code point forward, so it does not split
// every code point the way `s.split("")` would.
func regexSplit(b *rt) {
	const (
		sText = iota
		sPat
		sFrom
		sOut
		sCut
		sStart
		sEnd
	)
	a := b.a
	b.prologue()
	b.put(sText, x64.RCX)
	b.put(sPat, x64.RDX)
	b.get(x64.RCX, sPat)
	b.call("@rx_compile")
	a.MovImm(x64.RCX, 0)
	a.MovImm(x64.RDX, 7) // the list type tag
	b.call("@list_new")
	b.put(sOut, x64.RAX)
	a.Xor(x64.RAX, x64.RAX)
	b.put(sFrom, x64.RAX)
	b.put(sCut, x64.RAX)

	// Each piece is created fresh by @str_sub, then a list_add appends it; the two paths (hit a
	// cut / the final piece) each have their own copy, so that after the final piece is appended
	// the routine exits and does not jump back into the loop.
	loop := b.label()
	tail := b.label()
	done := b.label()

	a.Mark(loop)
	b.get(x64.RCX, sFrom)
	b.get(x64.RDX, sText)
	a.MovImm(x64.R9, 1)
	b.call("@rx_scan")
	a.CmpImm(x64.RAX, -1)
	a.Jcc(x64.E, tail)
	b.put(sStart, x64.RAX)
	b.put(sEnd, x64.RDX)
	// The piece before the cut, copied whole (may be empty)
	b.get(x64.RCX, sText)
	b.get(x64.RDX, sCut)
	b.get(x64.R8, sStart)
	a.Sub(x64.R8, x64.RDX)
	b.call("@str_sub")
	a.Mov(x64.RDX, x64.RAX)
	b.get(x64.RCX, sOut)
	b.call("@list_add")
	b.get(x64.RAX, sEnd)
	b.put(sFrom, x64.RAX)
	b.put(sCut, x64.RAX)
	a.Jmp(loop)

	a.Mark(tail)
	// The final piece: from the last cut to the end of the text
	b.get(x64.RCX, sText)
	b.get(x64.RDX, sCut)
	b.get(x64.R8, sText)
	a.MovLoad(x64.R8, x64.R8, StrBytes)
	a.Sub(x64.R8, x64.RDX)
	b.call("@str_sub")
	a.Mov(x64.RDX, x64.RAX)
	b.get(x64.RCX, sOut)
	b.call("@list_add")
	a.Mark(done)
	b.get(x64.RAX, sOut)
	b.epilogue()
}

// @regex_replace (rcx = text, rdx = pattern, r8 = replacement): returns rax = new text with
// the replacements made. Every non-empty match is replaced, and the replacement has no `$1`
// references - captures are not implemented. A text object is one block of "byte count
// + code point count + the whole body" laid out together, so the size must be known
// before writing: two passes, the first counting only lengths (bytes and code points
// separately), the second copying in the same order. Both passes run the same matcher, same
// pattern, same "find the first from the front" rule, so they agree.
func regexReplace(b *rt) {
	const (
		xText = iota
		xPat
		xRep
		xTotal // result byte count
		xRunes // result code point count
		xFrom
		xCut // how far the copy has reached
		xStart
		xEnd
		xNew
		xDst
		xRepData
		xRepN
		xRepR
		xN
		xData
		xA // subroutine input: the first byte index of this segment
		xB // and the index one past the last byte
	)
	a := b.a
	b.prologue()
	b.put(xText, x64.RCX)
	b.put(xPat, x64.RDX)
	b.put(xRep, x64.R8)
	b.get(x64.RCX, xPat)
	b.call("@rx_compile")

	kon := func(slot int, v int64) {
		a.MovImm(x64.RAX, v)
		b.put(slot, x64.RAX)
	}
	// The two slots for the replacement and the text: byte count, code point count, byte start
	b.get(x64.RAX, xRep)
	a.MovLoad(x64.RCX, x64.RAX, StrBytes)
	b.put(xRepN, x64.RCX)
	a.MovLoad(x64.RCX, x64.RAX, StrCount)
	b.put(xRepR, x64.RCX)
	a.AddImm(x64.RAX, strHead)
	b.put(xRepData, x64.RAX)
	b.get(x64.RAX, xText)
	a.MovLoad(x64.RCX, x64.RAX, StrBytes)
	b.put(xN, x64.RCX)
	a.AddImm(x64.RAX, strHead)
	b.put(xData, x64.RAX)

	lCount := b.label()
	lStat := b.label()
	lCopy := b.label()
	lCopyRep := b.label()
	p1 := b.label()
	p1Tail := b.label()
	p2 := b.label()
	p2Tail := b.label()
	done := b.label()

	// ---- pass one: count lengths ----
	kon(xTotal, 0)
	kon(xRunes, 0)
	kon(xFrom, 0)
	kon(xCut, 0)
	a.Mark(p1)
	b.get(x64.RCX, xFrom)
	b.get(x64.RDX, xText)
	a.MovImm(x64.R9, 1)
	b.call("@rx_scan")
	a.CmpImm(x64.RAX, -1)
	a.Jcc(x64.E, p1Tail)
	b.put(xStart, x64.RAX)
	b.put(xEnd, x64.RDX)
	b.get(x64.RAX, xCut)
	b.put(xA, x64.RAX)
	b.get(x64.RAX, xStart)
	b.put(xB, x64.RAX)
	a.Call(lStat)
	b.get(x64.RAX, xTotal)
	b.get(x64.RCX, xRepN)
	a.Add(x64.RAX, x64.RCX)
	b.put(xTotal, x64.RAX)
	b.get(x64.RAX, xRunes)
	b.get(x64.RCX, xRepR)
	a.Add(x64.RAX, x64.RCX)
	b.put(xRunes, x64.RAX)
	b.get(x64.RAX, xEnd)
	b.put(xFrom, x64.RAX)
	b.put(xCut, x64.RAX)
	a.Jmp(p1)
	a.Mark(p1Tail)
	b.get(x64.RAX, xCut)
	b.put(xA, x64.RAX)
	b.get(x64.RAX, xN)
	b.put(xB, x64.RAX)
	a.Call(lStat)

	// Allocate it all at once: the two fake-header slots (byte count, code point count) + the body
	b.get(x64.RCX, xTotal)
	a.AddImm(x64.RCX, strHead)
	a.MovImm(x64.RDX, tagStringRC)
	b.call("@alloc")
	b.put(xNew, x64.RAX)
	a.AddImm(x64.RAX, strHead)
	b.put(xDst, x64.RAX)

	// ---- pass two: copy in the same order ----
	kon(xFrom, 0)
	kon(xCut, 0)
	a.Mark(p2)
	b.get(x64.RCX, xFrom)
	b.get(x64.RDX, xText)
	a.MovImm(x64.R9, 1)
	b.call("@rx_scan")
	a.CmpImm(x64.RAX, -1)
	a.Jcc(x64.E, p2Tail)
	b.put(xStart, x64.RAX)
	b.put(xEnd, x64.RDX)
	b.get(x64.RAX, xCut)
	b.put(xA, x64.RAX)
	b.get(x64.RAX, xStart)
	b.put(xB, x64.RAX)
	a.Call(lCopy)
	a.Call(lCopyRep)
	b.get(x64.RAX, xEnd)
	b.put(xFrom, x64.RAX)
	b.put(xCut, x64.RAX)
	a.Jmp(p2)
	a.Mark(p2Tail)
	b.get(x64.RAX, xCut)
	b.put(xA, x64.RAX)
	b.get(x64.RAX, xN)
	b.put(xB, x64.RAX)
	a.Call(lCopy)

	a.Mark(done)
	b.get(x64.RAX, xNew)
	b.get(x64.RCX, xTotal)
	a.MovStore(x64.RAX, 0, x64.RCX)
	b.get(x64.RCX, xRunes)
	a.MovStore(x64.RAX, 8, x64.RCX)
	b.epilogue()

	// ---- three subroutines: count code points, count a segment, copy a segment ----
	a.Mark(lCount)
	// Count the code points in [RCX, RDX) and add them to xRunes. Same rule as @str_sub:
	// anything that is not a continuation byte starts a code point.
	cTop := b.label()
	cSkip := b.label()
	cRet := b.label()
	a.Mark(cTop)
	a.Cmp(x64.RCX, x64.RDX)
	a.Jcc(x64.AE, cRet)
	a.MovZX8(x64.RSI, x64.RCX, 0)
	a.AndImm(x64.RSI, leadMask)
	a.CmpImm(x64.RSI, contByte)
	a.Jcc(x64.E, cSkip)
	b.get(x64.RAX, xRunes)
	a.AddImm(x64.RAX, 1)
	b.put(xRunes, x64.RAX)
	a.Mark(cSkip)
	a.AddImm(x64.RCX, 1)
	a.Jmp(cTop)
	a.Mark(cRet)
	a.Ret()

	a.Mark(lStat)
	// The segment [xA, xB): the byte count is a direct subtraction, the code point count goes
	// to lCount
	b.get(x64.RAX, xTotal)
	b.get(x64.RCX, xA)
	b.get(x64.RDX, xB)
	a.Sub(x64.RDX, x64.RCX)
	a.Add(x64.RAX, x64.RDX)
	b.put(xTotal, x64.RAX)
	b.get(x64.RCX, xData)
	b.get(x64.RAX, xA)
	a.Add(x64.RCX, x64.RAX)
	b.get(x64.RDX, xData)
	b.get(x64.RAX, xB)
	a.Add(x64.RDX, x64.RAX)
	a.Call(lCount)
	a.Ret()

	a.Mark(lCopy)
	// Copy the segment [xA, xB) to [xDst]; after copying, xDst advances on its own
	b.get(x64.RDI, xDst)
	b.get(x64.RSI, xData)
	b.get(x64.RAX, xA)
	a.Add(x64.RSI, x64.RAX)
	b.get(x64.RCX, xA)
	b.get(x64.RDX, xB)
	a.Sub(x64.RDX, x64.RCX)
	a.Mov(x64.RCX, x64.RDX)
	copyRun(b, x64.RDI, x64.RSI, x64.RCX)
	b.put(xDst, x64.RDI)
	a.Ret()

	a.Mark(lCopyRep)
	b.get(x64.RDI, xDst)
	b.get(x64.RSI, xRepData)
	b.get(x64.RCX, xRepN)
	copyRun(b, x64.RDI, x64.RSI, x64.RCX)
	b.put(xDst, x64.RDI)
	a.Ret()
}
