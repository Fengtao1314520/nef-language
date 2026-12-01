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

// fileops.go is the runtime half of M2b's seven file capabilities: three attribute members,
// two directory members, two ranged reads. The premise: the product asks only
// kernel32, so every name called here must first be written into runtime.go's imports. Two
// rules: positions are always counted in BYTES, but a slice read must not cut a code point in
// half at its end; "attribute
// unavailable" and "that is a directory" take 10045 and 10043 separately.
package runtime

import "neflang.org/nf/internal/x64"

const (
	// Offsets in the WIN32_FIND_DATAW block that FindFirstFileW fills (592 bytes total).
	ffdAttr    = 0  // attributes (four bytes)
	ffdWriteLo = 20 // last write time: FILETIME is 8 bytes, the low four come first
	ffdWriteHi = 24
	ffdSizeHi  = 28 // size: high four bytes first, low four after
	ffdSizeLo  = 32
	ffdName    = 44 // the name, 260 wide characters

	attrDir      = 0x10
	attrReadOnly = 1

	// FILETIME counts from 1601-01-01, `time.now()` from 1970-01-01:
	// the gap is 114 years of 100-nanosecond units; dividing back gives seconds on the same
	// time base.
	epochShift = int64(116444736000000000)
	hundredNS  = int64(10000000)

	moveBegin = 0 // SetFilePointerEx's "count from the start"

	// Upper bound on bytes one translation can move: a path too long to fit is treated as
	// unusable on this machine (the 10051 sentence).
	cvCap = 16384

	codeNoAttrs = 10045 // attributes unavailable: that path is not there
	codeIsDir   = 10043 // a directory cannot be opened, or a directory was used to ask for file attributes
)

// This section's cells that hold a value across a call, and its two temporary texts, all
// live in each thread's state block (see stateCells): the block a search brings back, the
// pattern string for enumeration, the landing slots of the three attributes, the temporary text
// of one translation, and the handle that was looked up.

// @file_attrs (rcx = path text): places size, last write time (seconds) and the read-only
// flag into the three static slots. All three attribute members go through this one, so the
// "not there" and "that is a directory" answers are written once: missing is code 10045, a
// directory is 10043, and a path too long to fit is 10051. The three slots are single
// use: take them immediately after this call, because calling again replaces them - all three
// entry points are "call then take".
func fileAttrs(b *rt) {
	const xPath = 0
	var (
		badPath = b.label()
		noAttrs = b.label()
		isDir   = b.label()
	)
	a := b.a
	b.prologue()
	b.put(xPath, x64.RCX)
	b.leaCell(x64.RDX, "wPath")
	b.get(x64.RCX, xPath)
	b.call("@to_wide")
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, badPath)

	b.leaCell(x64.RCX, "wPath")
	b.leaCell(x64.RDX, "findBuf")
	b.impCall("FindFirstFileW")
	a.MovImm(x64.R8, invalidHandle)
	a.Cmp(x64.RAX, x64.R8)
	a.Jcc(x64.E, noAttrs)
	b.storeCell(x64.RAX, "findH")

	b.leaCell(x64.RSI, "findBuf")
	a.MovZX32(x64.RAX, x64.RSI, ffdAttr)
	a.AndImm(x64.RAX, attrDir)
	a.Jcc(x64.NE, isDir)

	a.MovZX32(x64.RDX, x64.RSI, ffdSizeHi)
	a.MovZX32(x64.RAX, x64.RSI, ffdSizeLo)
	a.ShlImm(x64.RDX, 32)
	a.Or(x64.RAX, x64.RDX)
	b.storeCell(x64.RAX, "gSize")

	// The time step uses signed division: files from before 1970 really exist, and the
	// quotient must go toward the negative side. The divisor cannot sit in RDX - CQO uses RDX
	// as the high half of the dividend, so the divisor moves to RCX.
	a.MovZX32(x64.RDX, x64.RSI, ffdWriteHi)
	a.MovZX32(x64.RAX, x64.RSI, ffdWriteLo)
	a.ShlImm(x64.RDX, 32)
	a.Or(x64.RAX, x64.RDX)
	a.MovImm(x64.RDX, epochShift)
	a.Sub(x64.RAX, x64.RDX)
	a.MovImm(x64.RCX, hundredNS)
	a.Cqo()
	a.Idiv(x64.RCX)
	b.storeCell(x64.RAX, "gTime")

	b.leaCell(x64.RSI, "findBuf")
	a.MovZX32(x64.RAX, x64.RSI, ffdAttr)
	a.AndImm(x64.RAX, attrReadOnly)
	b.storeCell(x64.RAX, "gRo")

	b.loadCell(x64.RCX, "findH")
	b.impCall("FindClose")
	b.epilogue()

	a.Mark(noAttrs)
	b.throwWith(codeNoAttrs, "sNoAttrs")
	a.Mark(isDir)
	b.loadCell(x64.RCX, "findH")
	b.impCall("FindClose")
	b.throwWith(codeIsDir, "sIsDir")
	a.Mark(badPath)
	b.throwWith(codeBadPath, "sBadPath")
}

// attrOnce is the shared shape of the three attribute members: hand the path to
// @file_attrs, then take the one slot each wants out of the three.
func attrOnce(b *rt, slot string) {
	b.prologue()
	b.put(0, x64.RCX)
	b.get(x64.RCX, 0)
	b.call("@file_attrs")
	b.loadCell(x64.RAX, slot)
	b.epilogue()
}

// @file_size (rcx = path text): returns rax = that file's byte count.
func fileSize(b *rt) { attrOnce(b, "gSize") }

// @file_modified (rcx = path text): returns rax = the last write time in seconds since
// 1970-01-01 (the same ruler as time.now()).
func fileModified(b *rt) { attrOnce(b, "gTime") }

// @file_readonly (rcx = path text): returns rax = 1 when read-only, 0 when not.
func fileReadonly(b *rt) { attrOnce(b, "gRo") }

// @file_list (rcx = directory text, rdx = 1 full paths / 0 names only): returns rax =
// list<string>. The dot entries (`.` and `..`) are left out, and the order is whatever the
// system returns. A directory that will not open is code 10043. The pattern is
// "directory + separator + `*`", and no separator is added when the directory already ends with
// one (the same "add one only if missing" rule as path.join). When full paths are wanted, the
// name is copied after that separator over the `*` and the whole string is translated together.
func fileList(b *rt) {
	const (
		xDir   = 0 // the directory text
		xFlag  = 1 // full paths wanted
		xOut   = 2 // the generated list
		xDLen  = 3 // how many wide characters the directory becomes
		xSep   = 4 // where the name starts in wide characters (`*` sits in the same cell)
		xSrc   = 5 // where the wide-character string to translate for this entry is
		xBytes = 6 // how many bytes the translation produces
	)
	var (
		badPath   = b.label()
		backCheck = b.label()
		slashEnd  = b.label()
		keepSep   = b.label()
		putSep    = b.label()
		gotSep    = b.label()
		noDir     = b.label()
		entry     = b.label()
		body      = b.label()
		full      = b.label()
		cp        = b.label()
		cpd       = b.label()
		translate = b.label()
		nxt       = b.label()
	)
	a := b.a
	b.prologue()
	b.put(xDir, x64.RCX)
	b.put(xFlag, x64.RDX)

	a.MovImm(x64.RCX, 0)
	a.MovImm(x64.RDX, tagString)
	b.call("@list_new")
	b.put(xOut, x64.RAX)

	b.leaCell(x64.RDX, "enumPat")
	b.get(x64.RCX, xDir)
	b.call("@to_wide")
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, badPath)
	// @to_wide returns a **byte** count (the two trailing 0s are positioned in bytes); what is
	// needed here is the wide-character count: halve it.
	a.ShrImm(x64.RAX, 1)
	b.put(xDLen, x64.RAX)

	// RDI sits one position after the directory segment. If the tail already ends with `\` or
	// `/`, that position is the separator and the name goes right where RDI is; if neither, add
	// a `\` at this position, move RDI forward one position, then place the name. xSep records
	// "the name starts at which wide character"; the `*` in the pattern sits in the same cell.
	b.leaCell(x64.RDI, "enumPat")
	b.get(x64.RAX, xDLen)
	a.ShlImm(x64.RAX, 1)
	a.Add(x64.RDI, x64.RAX)
	a.MovZX16(x64.RCX, x64.RDI, -2)
	a.CmpImm(x64.RCX, '\\')
	a.Jcc(x64.NE, backCheck)
	b.get(x64.RAX, xDLen)
	a.Jmp(keepSep)
	a.Mark(backCheck)
	a.CmpImm(x64.RCX, '/')
	a.Jcc(x64.E, slashEnd)
	// Add the separator: `\` + one 0, move RDI forward one position, and the name starts from
	// the position after the move.
	a.MovImm(x64.RCX, '\\')
	a.MovStore8(x64.RDI, 0, x64.RCX)
	a.Xor(x64.RCX, x64.RCX)
	a.MovStore8(x64.RDI, 1, x64.RCX)
	a.AddImm(x64.RDI, 2)
	b.get(x64.RAX, xDLen)
	a.AddImm(x64.RAX, 1)
	a.Jmp(putSep)
	a.Mark(slashEnd)
	b.get(x64.RAX, xDLen)
	a.Mark(keepSep)
	b.put(xSep, x64.RAX)
	a.Jmp(gotSep)
	a.Mark(putSep)
	b.put(xSep, x64.RAX)
	a.Mark(gotSep)

	// Place a `*` at the last position of the pattern: the first search enumerates by it, and
	// the full-path branch overwrites it with the name later. The 0 right after the `*` must
	// also be written: this buffer was used by a long name in the previous round, and without
	// the terminator it becomes "directory + `*` + the tail of the previous name", making the
	// enumerated strings correct only by accident.
	a.MovImm(x64.RCX, '*')
	a.MovStore8(x64.RDI, 0, x64.RCX)
	a.Xor(x64.RCX, x64.RCX)
	a.MovStore8(x64.RDI, 1, x64.RCX)
	a.MovStore8(x64.RDI, 2, x64.RCX)
	a.MovStore8(x64.RDI, 3, x64.RCX)

	b.leaCell(x64.RCX, "enumPat")
	b.leaCell(x64.RDX, "findBuf")
	b.impCall("FindFirstFileW")
	a.MovImm(x64.R8, invalidHandle)
	a.Cmp(x64.RAX, x64.R8)
	a.Jcc(x64.E, noDir)
	b.storeCell(x64.RAX, "findH")

	a.Mark(entry)
	b.leaCell(x64.RSI, "findBuf")
	a.AddImm(x64.RSI, ffdName)
	a.MovZX16(x64.RAX, x64.RSI, 0)
	a.CmpImm(x64.RAX, '.')
	a.Jcc(x64.NE, body)
	a.MovZX16(x64.RAX, x64.RSI, 2)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, nxt) // 就是 "."
	a.CmpImm(x64.RAX, '.')
	a.Jcc(x64.NE, body)
	a.MovZX16(x64.RAX, x64.RSI, 4)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, nxt) // 就是 ".."
	a.Mark(body)

	// Names only: translate the string in findBuf directly; full paths: first copy the name
	// after the separator in enumPat. The name side is taken only when flag is 0, so "jump if
	// not equal" - Test sets exactly the "equal to zero" flag.
	b.get(x64.RAX, xFlag)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.NE, full)
	b.leaCell(x64.RAX, "findBuf")
	a.AddImm(x64.RAX, ffdName)
	b.put(xSrc, x64.RAX)
	a.Jmp(translate)
	a.Mark(full)

	// Copy the name after the separator (overwriting the `*`), and append a 0 at the end: the
	// whole string is "directory + name".
	b.get(x64.RAX, xSep)
	a.ShlImm(x64.RAX, 1)
	b.leaCell(x64.RDI, "enumPat")
	a.Add(x64.RDI, x64.RAX)
	b.leaCell(x64.RSI, "findBuf")
	a.AddImm(x64.RSI, ffdName)
	a.Mark(cp)
	a.MovZX16(x64.RAX, x64.RSI, 0)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, cpd)
	a.MovStore8(x64.RDI, 0, x64.RAX)
	a.Mov(x64.RCX, x64.RAX)
	a.ShrImm(x64.RCX, 8)
	a.MovStore8(x64.RDI, 1, x64.RCX)
	a.AddImm(x64.RDI, 2)
	a.AddImm(x64.RSI, 2)
	a.Jmp(cp)
	a.Mark(cpd)
	a.Xor(x64.RAX, x64.RAX)
	a.MovStore8(x64.RDI, 0, x64.RAX)
	a.MovStore8(x64.RDI, 1, x64.RAX)
	b.leaCell(x64.RAX, "enumPat")
	b.put(xSrc, x64.RAX)

	// Translate wide characters to UTF-8 into cvBuf: -1 means "up to the first 0"; the
	// returned byte count includes that 0, so subtract it. If it does not fit, skip this entry
	// rather than treating the whole directory as unopenable.
	a.Mark(translate)
	a.MovImm(x64.RCX, cpUTF8)
	a.Xor(x64.RDX, x64.RDX)
	b.get(x64.R8, xSrc)
	a.MovImm(x64.R9, -1)
	b.leaCell(x64.RAX, "cvBuf")
	a.AddImm(x64.RAX, strHead)
	a.MovStore(x64.RBP, arg5, x64.RAX)
	a.MovImm(x64.RAX, cvCap)
	a.MovStore(x64.RBP, arg6, x64.RAX)
	a.Xor(x64.RAX, x64.RAX)
	a.MovStore(x64.RBP, arg7, x64.RAX)
	a.MovStore(x64.RBP, arg8, x64.RAX)
	b.impCall("WideCharToMultiByte")
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, nxt)
	a.AddImm(x64.RAX, -1)
	b.put(xBytes, x64.RAX)

	b.leaCell(x64.RCX, "cvBuf")
	a.Xor(x64.RDX, x64.RDX)
	b.get(x64.R8, xBytes)
	b.call("@str_sub")
	b.get(x64.RCX, xOut)
	a.Mov(x64.RDX, x64.RAX)
	b.call("@list_add")

	a.Mark(nxt)
	b.loadCell(x64.RCX, "findH")
	b.leaCell(x64.RDX, "findBuf")
	b.impCall("FindNextFileW")
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.NE, entry)

	b.loadCell(x64.RCX, "findH")
	b.impCall("FindClose")
	b.get(x64.RAX, xOut)
	b.epilogue()

	a.Mark(noDir)
	b.throwWith(codeIsDir, "sNoDir")
	a.Mark(badPath)
	b.throwWith(codeBadPath, "sBadPath")
}

// @file_read_from (rcx = path text, rdx = byte offset, r8 = byte count): returns rax = that
// slice as text. Positions are counted in bytes, but the end of what comes back may
// not cut a code point in half - step back at most three byte positions from the tail, and
// when a lead byte is hit compare against the continuation count it demands, backing off past
// that position too if they are missing. Past the end of the file is empty text with no new
// code; asking for 0 bytes, or passing a negative, is empty text too and does not even open
// the file.
func fileReadFrom(b *rt) {
	const (
		xPath   = 0
		xStart  = 1
		xCount  = 2
		xObj    = 3 // the block read in, slightly larger than what is handed out (the handed-out copy is exact size)
		xGot    = 4 // how many bytes have been read
		xKeep   = 5 // the length after backing off; ReadFile's "how many" also lands here
		xHandle = 6
		xRes    = 7 // the freshly created copy returned to the caller; must be kept - @free uses RAX
	)
	var (
		none     = b.label()
		badPath  = b.label()
		noFile   = b.label()
		openFail = b.label()
		top      = b.label()
		readDone = b.label()
		scan     = b.label()
		lead     = b.label()
		need1    = b.label()
		need2    = b.label()
		need3    = b.label()
		need4    = b.label()
		check    = b.label()
		trim     = b.label()
		fin      = b.label()
		empty    = b.label()
		pick     = b.label()
	)
	a := b.a
	b.prologue()
	b.put(xPath, x64.RCX)
	b.put(xStart, x64.RDX)
	b.put(xCount, x64.R8)
	// The block that the failure path after opening must return is pre-set to an empty handle.
	a.Xor(x64.RAX, x64.RAX)
	b.put(xObj, x64.RAX)

	b.get(x64.RAX, xCount)
	a.CmpImm(x64.RAX, 1)
	a.Jcc(x64.L, none)

	b.leaCell(x64.RDX, "wPath")
	b.get(x64.RCX, xPath)
	b.call("@to_wide")
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, badPath)

	b.leaCell(x64.RCX, "wPath")
	a.MovImm(x64.RDX, genericRead)
	a.MovImm(x64.R8, shareAll)
	a.Xor(x64.R9, x64.R9)
	a.MovImm(x64.RAX, openExisting)
	a.MovStore(x64.RBP, arg5, x64.RAX)
	a.MovImm(x64.RAX, attrNormal)
	a.MovStore(x64.RBP, arg6, x64.RAX)
	a.Xor(x64.RAX, x64.RAX)
	a.MovStore(x64.RBP, arg7, x64.RAX)
	b.impCall("CreateFileW")
	a.MovImm(x64.R8, invalidHandle)
	a.Cmp(x64.RAX, x64.R8)
	a.Jcc(x64.E, noFile)
	b.put(xHandle, x64.RAX)

	b.get(x64.RCX, xHandle)
	b.get(x64.RDX, xStart)
	a.Xor(x64.R8, x64.R8)
	a.MovImm(x64.R9, moveBegin)
	b.impCall("SetFilePointerEx")
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, openFail)

	b.get(x64.RCX, xCount)
	a.AddImm(x64.RCX, strHead)
	a.MovImm(x64.RDX, tagString)
	b.call("@alloc")
	b.put(xObj, x64.RAX)
	a.MovImm(x64.RAX, 0)
	b.put(xGot, x64.RAX)

	// Read round by round: ReadFile only reports "how many this time"; for files it usually
	// goes to the end in one shot, but that is not guaranteed.
	a.Mark(top)
	b.get(x64.RCX, xHandle)
	b.get(x64.RDX, xObj)
	a.AddImm(x64.RDX, strHead)
	b.get(x64.RAX, xGot)
	a.Add(x64.RDX, x64.RAX)
	b.get(x64.R8, xCount)
	a.Sub(x64.R8, x64.RAX)
	a.Jcc(x64.E, readDone) // already read the full amount
	a.LeaMem(x64.R9, x64.RBP, -8*(xKeep+1))
	a.Xor(x64.RAX, x64.RAX)
	a.MovStore(x64.RBP, arg5, x64.RAX)
	b.impCall("ReadFile")
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, readDone)
	a.MovZX32(x64.RAX, x64.RBP, -8*(xKeep+1))
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, readDone) // nothing read: reached the end of the file
	b.get(x64.RDX, xGot)
	a.Add(x64.RDX, x64.RAX)
	b.put(xGot, x64.RDX)
	a.Jmp(top)
	a.Mark(readDone)

	b.get(x64.RCX, xHandle)
	b.impCall("CloseHandle")

	// Back off from the tail: R10 is the segment end (fixed), RDI is the cursor "after the
	// position currently being looked at" (walking back one position at a time to find a lead
	// byte), RSI is the content start, R11 is at most four cells. Once a lead byte is found,
	// compare the cell count it demands against "how many cells it actually has to the segment
	// end": if short, back off the whole run from that lead byte; if enough, keep the whole
	// segment.
	b.get(x64.RSI, xObj)
	a.AddImm(x64.RSI, strHead)
	b.get(x64.RDI, xGot)
	a.Add(x64.RDI, x64.RSI)
	a.Mov(x64.R10, x64.RDI)
	a.MovImm(x64.R11, 4)
	a.Mark(scan)
	a.Cmp(x64.RDI, x64.RSI)
	a.Jcc(x64.BE, empty)
	a.MovZX8(x64.RAX, x64.RDI, -1)
	a.Mov(x64.RCX, x64.RAX)
	a.AndImm(x64.RCX, 0xC0)
	a.CmpImm(x64.RCX, 0x80)
	a.Jcc(x64.NE, lead)
	a.AddImm(x64.RDI, -1) // continuation byte: look one more cell forward
	a.AddImm(x64.R11, -1)
	a.Jcc(x64.NE, scan)
	a.Jmp(fin)

	// Lead byte: how many cells it needs after itself to form a complete code point; encodings
	// beyond four bytes are let through as "enough".
	a.Mark(lead)
	a.CmpImm(x64.RAX, 0x80)
	a.Jcc(x64.B, need1)
	a.Mov(x64.RCX, x64.RAX)
	a.AndImm(x64.RCX, 0xE0)
	a.CmpImm(x64.RCX, 0xC0)
	a.Jcc(x64.E, need2)
	a.Mov(x64.RCX, x64.RAX)
	a.AndImm(x64.RCX, 0xF0)
	a.CmpImm(x64.RCX, 0xE0)
	a.Jcc(x64.E, need3)
	a.Mov(x64.RCX, x64.RAX)
	a.AndImm(x64.RCX, 0xF8)
	a.CmpImm(x64.RCX, 0xF0)
	a.Jcc(x64.E, need4)
	a.Jmp(need1)
	a.Mark(need4)
	a.MovImm(x64.RCX, 4)
	a.Jmp(check)
	a.Mark(need3)
	a.MovImm(x64.RCX, 3)
	a.Jmp(check)
	a.Mark(need2)
	a.MovImm(x64.RCX, 2)
	a.Jmp(check)
	a.Mark(need1)
	a.MovImm(x64.RCX, 1)
	a.Mark(check)
	// How many cells actually: the distance from this lead byte (at RDI-1) to the segment end
	// R10.
	a.Mov(x64.RAX, x64.R10)
	a.Sub(x64.RAX, x64.RDI)
	a.AddImm(x64.RAX, 1)
	a.Cmp(x64.RAX, x64.RCX)
	a.Jcc(x64.B, trim) // not enough to form a code point: back off the whole run from this lead byte
	a.Jmp(fin)
	a.Mark(trim)
	a.Mov(x64.R10, x64.RDI) // the segment end is pulled back to before this lead byte
	a.AddImm(x64.R10, -1)
	a.Mark(fin)
	a.Mov(x64.RAX, x64.R10)
	a.Sub(x64.RAX, x64.RSI)
	b.put(xKeep, x64.RAX)
	a.Jmp(pick)
	a.Mark(empty)
	a.MovImm(x64.RAX, 0)
	b.put(xKeep, x64.RAX)

	// The copy handed out is created fresh at the backed-off length (exact size). Keep it
	// before returning the original block - @free uses RAX to compute the size, and the copy
	// returned to the caller must not be clobbered by it.
	a.Mark(pick)
	b.get(x64.RCX, xObj)
	a.Xor(x64.RDX, x64.RDX)
	b.get(x64.R8, xKeep)
	b.call("@str_sub")
	b.put(xRes, x64.RAX)
	b.get(x64.RCX, xObj)
	b.call("@free")
	b.get(x64.RAX, xRes)
	b.epilogue()

	a.Mark(none)
	b.leaCell(x64.RCX, "cvBuf")
	a.Xor(x64.RDX, x64.RDX)
	a.Xor(x64.R8, x64.R8)
	b.call("@str_sub")
	b.epilogue()

	a.Mark(openFail)
	// The handle is already open: on failure, both the system handle and the block this call
	// created are returned.
	b.get(x64.RCX, xHandle)
	b.impCall("CloseHandle")
	b.get(x64.RCX, xObj)
	b.call("@free")
	a.Jmp(noFile)
	a.Mark(noFile)
	b.throwWith(codeNoFile, "sNoFile")
	a.Mark(badPath)
	b.throwWith(codeBadPath, "sBadPath")
}

// @file_write_at (rcx = path text, rdx = byte offset, r8 = the slice to write): returns
// nothing. The other side of the same rule: only an existing file is opened, counted to that
// byte from the start, and this slice is laid over it - the content behind is untouched and
// the file is not truncated. Not opening, an offset too far to store, and a short write all
// give the 10042 sentence (the same code as file.write).
func fileWriteAt(b *rt) {
	const (
		xPath   = 0
		xStart  = 1
		xText   = 2
		xGot    = 3 // WriteFile's "how many were written"
		xHandle = 4
	)
	var (
		badPath  = b.label()
		noFile   = b.label()
		openFail = b.label()
	)
	a := b.a
	b.prologue()
	b.put(xPath, x64.RCX)
	b.put(xStart, x64.RDX)
	b.put(xText, x64.R8)

	b.leaCell(x64.RDX, "wPath")
	b.get(x64.RCX, xPath)
	b.call("@to_wide")
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, badPath)

	b.leaCell(x64.RCX, "wPath")
	a.MovImm(x64.RDX, genericWrite)
	a.MovImm(x64.R8, shareAll)
	a.Xor(x64.R9, x64.R9)
	a.MovImm(x64.RAX, openExisting)
	a.MovStore(x64.RBP, arg5, x64.RAX)
	a.MovImm(x64.RAX, attrNormal)
	a.MovStore(x64.RBP, arg6, x64.RAX)
	a.Xor(x64.RAX, x64.RAX)
	a.MovStore(x64.RBP, arg7, x64.RAX)
	b.impCall("CreateFileW")
	a.MovImm(x64.R8, invalidHandle)
	a.Cmp(x64.RAX, x64.R8)
	a.Jcc(x64.E, noFile)
	b.put(xHandle, x64.RAX)

	b.get(x64.RCX, xHandle)
	b.get(x64.RDX, xStart)
	a.Xor(x64.R8, x64.R8)
	a.MovImm(x64.R9, moveBegin)
	b.impCall("SetFilePointerEx")
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, openFail)

	b.get(x64.RCX, xHandle)
	b.get(x64.RDX, xText)
	a.AddImm(x64.RDX, strHead)
	b.get(x64.R8, xText)
	a.MovLoad(x64.R8, x64.R8, 0) // the first cell of a text is the byte count
	a.LeaMem(x64.R9, x64.RBP, -8*(xGot+1))
	a.Xor(x64.RAX, x64.RAX)
	a.MovStore(x64.RBP, arg5, x64.RAX)
	b.impCall("WriteFile")
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, openFail)
	a.MovZX32(x64.RAX, x64.RBP, -8*(xGot+1))
	b.get(x64.RDX, xText)
	a.MovLoad(x64.RDX, x64.RDX, 0)
	a.Cmp(x64.RAX, x64.RDX)
	a.Jcc(x64.NE, openFail)

	b.get(x64.RCX, xHandle)
	b.impCall("CloseHandle")
	b.epilogue()

	a.Mark(openFail)
	b.get(x64.RCX, xHandle)
	b.impCall("CloseHandle")
	a.Jmp(noFile)
	a.Mark(noFile)
	b.throwWith(codeWriteFail, "sNoWrite")
	a.Mark(badPath)
	b.throwWith(codeBadPath, "sBadPath")
}

// The codes the four directory members need. Failing to create and failing to
// rename each get a new code, while removing a non-empty directory returns to the 10041 band
// with only the sentence changed to talk about a directory - the same approach as file.remove,
// "the code stays fixed, the wording follows the situation".
const (
	codeMkDir  = 10046 // this level of directory cannot be created
	codeRename = 10047 // this name cannot be changed
	// ERROR_ALREADY_EXISTS: after CreateDirectoryW says "no", ask whether it already exists
	errAlreadyExists = 183
)

// @file_mkdir (rcx = path text): returns rax = 1 when this call created it, 0 when it was
// already there. Only one level is created: a missing parent throws code 10046 rather
// than guessing "maybe you meant to build the parents too". An existing file of the same name
// also counts as a clash and throws 10046 - this routine does not overwrite an existing name.
func fileMkdir(b *rt) {
	const kPath = 0
	a := b.a
	b.prologue()
	b.put(kPath, x64.RCX)
	b.leaCell(x64.RDX, "wPath")
	b.get(x64.RCX, kPath)
	b.call("@to_wide")
	a.Test(x64.RAX, x64.RAX)
	badPath := b.label()
	cant := b.label()
	a.Jcc(x64.E, badPath)

	b.leaCell(x64.RCX, "wPath")
	a.Xor(x64.RDX, x64.RDX) // security attributes left empty: this version has no "give the directory permissions" question
	b.impCall("CreateDirectoryW")
	a.Test(x64.RAX, x64.RAX)
	made := b.label()
	a.Jcc(x64.NE, made)
	b.impCall("GetLastError")
	a.CmpImm(x64.RAX, errAlreadyExists)
	there := b.label()
	a.Jcc(x64.E, there)
	a.Jmp(cant)
	a.Mark(made)
	a.MovImm(x64.RAX, 1)
	b.epilogue()
	a.Mark(there)
	a.Xor(x64.RAX, x64.RAX)
	b.epilogue()

	a.Mark(cant)
	b.throwWith(codeMkDir, "sMkDir")
	a.Mark(badPath)
	b.throwWith(codeBadPath, "sBadPath")
}

// @file_is_dir (rcx = path text): returns rax = 1 for a directory, 0 otherwise (a path that
// does not exist is also 0, and nothing is thrown). One FindFirstFileW is enough: bit 4
// set in the attribute field means a directory. FindClose follows immediately and leaves no
// handle - this is a yes-or-no query, the same shape as file.exists.
func fileIsDir(b *rt) {
	const jPath = 0
	a := b.a
	b.prologue()
	b.put(jPath, x64.RCX)
	b.leaCell(x64.RDX, "wPath")
	b.get(x64.RCX, jPath)
	b.call("@to_wide")
	a.Test(x64.RAX, x64.RAX)
	badPath := b.label()
	a.Jcc(x64.E, badPath)

	b.leaCell(x64.RCX, "wPath")
	b.leaCell(x64.RDX, "findBuf")
	b.impCall("FindFirstFileW")
	a.MovImm(x64.R8, invalidHandle)
	a.Cmp(x64.RAX, x64.R8)
	notThere := b.label()
	a.Jcc(x64.E, notThere)
	b.storeCell(x64.RAX, "findH")

	b.leaCell(x64.RSI, "findBuf")
	a.MovZX32(x64.RAX, x64.RSI, ffdAttr)
	a.AndImm(x64.RAX, attrDir)
	b.put(1, x64.RAX)
	b.loadCell(x64.RCX, "findH")
	b.impCall("FindClose")
	b.get(x64.RAX, 1)
	a.Test(x64.RAX, x64.RAX)
	yes := b.label()
	a.Jcc(x64.NE, yes)
	a.Xor(x64.RAX, x64.RAX)
	a.Mark(yes)
	b.epilogue()

	a.Mark(notThere)
	a.Xor(x64.RAX, x64.RAX)
	b.epilogue()
	a.Mark(badPath)
	b.throwWith(codeBadPath, "sBadPath")
}

// @file_rename (rcx = old path, rdx = new path): rename, or move elsewhere on the same
// machine. Both paths are translated to the local spelling first: the old into wPath,
// the new into aWide, and MoveFileW takes those two static buffers. Failure throws code 10047:
// the new name is taken, the old path is missing, or the move crosses a volume - all of them
// this one code.
func fileRename(b *rt) {
	const (
		oOld = 0
		oNew = 1
	)
	a := b.a
	b.prologue()
	b.put(oOld, x64.RCX)
	b.put(oNew, x64.RDX)
	b.leaCell(x64.RDX, "wPath")
	b.get(x64.RCX, oOld)
	b.call("@to_wide")
	a.Test(x64.RAX, x64.RAX)
	badPath := b.label()
	a.Jcc(x64.E, badPath)
	b.leaCell(x64.RDX, "aWide")
	b.get(x64.RCX, oNew)
	b.call("@to_wide")
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, badPath)

	b.leaCell(x64.RCX, "wPath")
	b.leaCell(x64.RDX, "aWide")
	b.impCall("MoveFileW")
	a.Test(x64.RAX, x64.RAX)
	cant := b.label()
	a.Jcc(x64.E, cant)
	b.epilogue()

	a.Mark(cant)
	b.throwWith(codeRename, "sNoRename")
	a.Mark(badPath)
	b.throwWith(codeBadPath, "sBadPath")
}

// @file_rmdir (rcx = path text): deletes an empty directory. Anything left inside
// throws the sentence "cannot delete this directory", code 10041 - this version does not
// descend, so there is no "and everything below it".
func fileRemoveDir(b *rt) {
	const rPath = 0
	a := b.a
	b.prologue()
	b.put(rPath, x64.RCX)
	b.leaCell(x64.RDX, "wPath")
	b.get(x64.RCX, rPath)
	b.call("@to_wide")
	a.Test(x64.RAX, x64.RAX)
	badPath := b.label()
	a.Jcc(x64.E, badPath)
	b.leaCell(x64.RCX, "wPath")
	b.impCall("RemoveDirectoryW")
	a.Test(x64.RAX, x64.RAX)
	cant := b.label()
	a.Jcc(x64.E, cant)
	b.epilogue()

	a.Mark(cant)
	b.throwWith(codeNoFile, "sNoRmDir")
	a.Mark(badPath)
	b.throwWith(codeBadPath, "sBadPath")
}

// @file_copy (rcx = source, rdx = destination): copy the whole file. An
// existing destination is overwritten, the same treatment as `file.write`; no "already exists"
// question is thrown. The answer splits in two: the source path that cannot be opened is 10041,
// the destination that cannot be written is 10042, and a path that cannot be translated to wide
// characters is 10051, like the other members. The attributes are consulted again after a
// failure because CopyFileW only reports failure, not which end broke, and the message must
// say exactly whether it was unreadable or unwritable.
func fileCopy(b *rt) {
	const (
		cFrom = 0
		cTo   = 1
	)
	a := b.a
	b.prologue()
	b.put(cFrom, x64.RCX)
	b.put(cTo, x64.RDX)
	b.leaCell(x64.RDX, "wPath")
	b.get(x64.RCX, cFrom)
	b.call("@to_wide")
	a.Test(x64.RAX, x64.RAX)
	badPath := b.label()
	a.Jcc(x64.E, badPath)
	b.leaCell(x64.RDX, "aWide")
	b.get(x64.RCX, cTo)
	b.call("@to_wide")
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, badPath)

	b.leaCell(x64.RCX, "wPath")
	b.leaCell(x64.RDX, "aWide")
	a.Xor(x64.R8, x64.R8) // bFailIfExists = 0: overwrite if the destination exists
	b.impCall("CopyFileW")
	a.Test(x64.RAX, x64.RAX)
	cant := b.label()
	noSrc := b.label()
	a.Jcc(x64.E, cant)
	b.epilogue()

	a.Mark(cant)
	// If the source path cannot be read, report "cannot read"; otherwise treat it as
	// "cannot write". Collect as 32 bits first before comparing: GetFileAttributesW returns a
	// DWORD, and INVALID_HANDLE_VALUE on that side is 0xFFFFFFFF, so comparing directly against
	// the 64-bit -1 would not match.
	b.leaCell(x64.RCX, "wPath")
	b.impCall("GetFileAttributesW")
	a.MovStore32(x64.RBP, -24, x64.RAX)
	a.MovZX32(x64.RAX, x64.RBP, -24)
	a.MovImm(x64.RCX, 0xFFFFFFFF)
	a.Cmp(x64.RAX, x64.RCX)
	a.Jcc(x64.E, noSrc)
	b.throwWith(codeWriteFail, "sNoWrite")
	a.Mark(noSrc)
	b.throwWith(codeNoFile, "sNoFile")
	a.Mark(badPath)
	b.throwWith(codeBadPath, "sBadPath")
}

// @file_mkdirs (rcx = path text): create level by level downward, returning rax = 1 when
// this path is now a directory, 0 when it could not be built. The difference
// from the single-level routine is the question it answers: that one asks "did I just create a
// level" (already present counts as false), this one asks "are the directories along this path
// all in place" (already in place counts as true).
//
// Done in kernel32 only: the shell32 routine that builds everything at once would link in
// another component, and the product asks only kernel32. The method is to cut the wide-character
// path into segments by separator and create each one; "already exists" is treated as a pass,
// any other error (the previous segment is a file, insufficient permissions) returns 0 without
// throwing - the same shape as `file.make_directory`: return true/false and let the file-write
// step report its own code.
//
// Consecutive separators and the leading one are all skipped: the empty segment in `a//b` and
// the leading segment of `/tmp` are not levels to create.
//
// en: @file_mkdirs (rcx = path text): create level by level downward, returning rax = 1 when
// this path is now a directory, 0 when it could not be built. The difference
// from the single-level routine is the question it answers: that one asks "did I just create a
// level" (already present counts as false), this one asks "are the directories along this path
// in place now" (already complete counts as true). It is done inside kernel32 only: shell32's
// build-everything routine would mean linking another component, and the product asks kernel32
// only. The method is to cut the wide-character path at separators one segment at a
// time and create each, treating "already exists" as passed and returning 0 - not throwing - on
// any other error (a segment that is a file, insufficient permission): this member has the same
// shape as file.make_directory, returning true/false and letting the write step report its
// own code. Runs of separators and a leading one are skipped: the empty segment in `a//b` and
// the one before `/tmp` are not levels to create.
func fileMkdirs(b *rt) {
	const (
		mI    = 0 // which byte of the whole path has been reached
		mPrev = 1 // whether the previous cell was a separator (recorded as "yes" at the start so the leading one does not build an empty segment)
		mCur  = 2 // the cursor while copying this segment
	)
	a := b.a
	b.prologue()
	b.put(mI, x64.RCX) // the path text is kept here first; the wide-character conversion needs it
	b.leaCell(x64.RDX, "wPath")
	b.get(x64.RCX, mI)
	b.call("@to_wide")
	a.Test(x64.RAX, x64.RAX)
	badPath := b.label()
	a.Jcc(x64.E, badPath)

	loop := b.label()
	sep := b.label()
	notSep := b.label()
	buildSeg := b.label()
	copyTop := b.label()
	copyDone := b.label()
	segOk := b.label()
	advance := b.label()
	tail := b.label()
	yes := b.label()
	noWay := b.label()

	a.Xor(x64.RAX, x64.RAX)
	b.put(mI, x64.RAX)
	a.MovImm(x64.RAX, 1)
	b.put(mPrev, x64.RAX)

	a.Mark(loop)
	b.leaCell(x64.RSI, "wPath")
	b.get(x64.RAX, mI)
	a.Add(x64.RSI, x64.RAX)
	a.MovZX16(x64.RAX, x64.RSI, 0)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, tail) // the whole path is walked: the last segment (the full path) is created once on its own
	a.CmpImm(x64.RAX, '\\')
	a.Jcc(x64.E, sep)
	a.CmpImm(x64.RAX, '/')
	a.Jcc(x64.NE, notSep)
	a.Mark(sep)
	b.get(x64.RAX, mPrev)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.NE, advance) // two separators in a row, or the leading one: there is no level to create before it
	// if the previous position is a colon, this is the drive-letter segment ("C:"), which is not a directory to create
	b.get(x64.RAX, mI)
	a.AddImm(x64.RAX, -2)
	b.leaCell(x64.RSI, "wPath")
	a.Add(x64.RSI, x64.RAX)
	a.MovZX16(x64.RAX, x64.RSI, 0)
	a.CmpImm(x64.RAX, ':')
	a.Jcc(x64.E, advance)
	a.Jmp(buildSeg)

	a.Mark(notSep)
	a.Xor(x64.RAX, x64.RAX)
	b.put(mPrev, x64.RAX)
	a.Jmp(advance)

	// Copy the segment [0, mI) into aWide, append a terminator at the tail, then create it
	a.Mark(buildSeg)
	a.Xor(x64.RAX, x64.RAX)
	b.put(mCur, x64.RAX)
	a.Mark(copyTop)
	b.get(x64.RDX, mCur)
	b.get(x64.RAX, mI)
	a.Cmp(x64.RDX, x64.RAX)
	a.Jcc(x64.AE, copyDone)
	b.leaCell(x64.RSI, "wPath")
	a.Add(x64.RSI, x64.RDX)
	a.MovZX16(x64.R9, x64.RSI, 0)
	b.leaCell(x64.RDI, "aWide")
	a.Add(x64.RDI, x64.RDX)
	a.MovStore32(x64.RDI, 0, x64.R9) // the low two cells are this character, the high two cells happen to be the terminator (the next round either overwrites them or they are exactly the tail)
	b.get(x64.RDX, mCur)
	a.AddImm(x64.RDX, 2)
	b.put(mCur, x64.RDX)
	a.Jmp(copyTop)

	a.Mark(copyDone)
	b.leaCell(x64.RDI, "aWide")
	b.get(x64.RAX, mI)
	a.Add(x64.RDI, x64.RAX)
	a.Xor(x64.RAX, x64.RAX)
	a.MovStore32(x64.RDI, 0, x64.RAX)
	b.leaCell(x64.RCX, "aWide")
	a.Xor(x64.RDX, x64.RDX)
	b.impCall("CreateDirectoryW")
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.NE, segOk)
	b.impCall("GetLastError")
	a.CmpImm(x64.RAX, errAlreadyExists)
	a.Jcc(x64.NE, noWay) // already exists counts as a pass; any other reason (the previous segment is a file, insufficient permissions) means it cannot be created
	a.Mark(segOk)
	a.MovImm(x64.RAX, 1)
	b.put(mPrev, x64.RAX)

	a.Mark(advance)
	b.get(x64.RAX, mI)
	a.AddImm(x64.RAX, 2)
	b.put(mI, x64.RAX)
	a.Jmp(loop)

	a.Mark(tail)
	b.leaCell(x64.RCX, "wPath")
	a.Xor(x64.RDX, x64.RDX)
	b.impCall("CreateDirectoryW")
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.NE, yes)
	b.impCall("GetLastError")
	a.CmpImm(x64.RAX, errAlreadyExists)
	a.Jcc(x64.NE, noWay)
	a.Mark(yes)
	a.MovImm(x64.RAX, 1)
	b.epilogue()

	a.Mark(noWay)
	a.Xor(x64.RAX, x64.RAX)
	b.epilogue()

	a.Mark(badPath)
	b.throwWith(codeBadPath, "sBadPath")
}

// @file_walk (rcx = root): returns rax = the full paths of a whole directory tree in one
// list. It descends level by level, recording every path reached,
// directories included - the caller wants "what is under this path", and excluding directories
// would force it to ask all over again which entries are directories. Every element in the list
// is a fresh copy of the text, and the list is its only owner. The answers match
// file.list_names_paths' two: a directory that will not open is the 10043 sentence, a path too long
// for the wide buffer is the 10051 sentence. Descent stops at level 64: symbolic links and
// mount points can build a tree that never ends, so capping the depth trades a few missing
// levels for not blocking the program. The stack is a linked list held by the wTop slot on
// the frame, each node 24 bytes: [next position][the text of that path][which level].
// The text pushed is always a copied copy; when popped and used it is @free'd, independent of
// the element in the list.
//
// en: @file_walk (rcx = root): returns rax = the full paths of a whole directory tree in one
// list. It descends level by level, recording every path reached,
// directories included - the caller wants "what is under this path", and excluding directories
// would force it to ask all over again which entries are directories. Every element in the list
// is a fresh copy of the text, and the list is its only owner. The answers match
// file.list_names_paths' two: a directory that will not open is the 10043 sentence, a path too long
// for the wide buffer is the 10051 sentence. Descent stops at level 64: symbolic links and
// mount points can build a tree that never ends, so capping the depth trades a few missing
// levels for not blocking the program. The stack is a linked list held by the wTop slot on
// the frame, 24 bytes per node:
// [next][this path's text][which level]. The text pushed is always a copy, freed after popping,
// and unrelated to the element stored in the list.
func fileWalk(b *rt) {
	const (
		wRoot = 0  // the handle passed in, left untouched: a copy is pushed onto the stack first
		wOut  = 1  // the generated list
		wTop  = 2  // the stack top, 0 means empty
		wText = 3  // the directory being descended in this round (its own copy)
		wDep  = 4  // which level it is at
		wNode = 5  // the node and temporary block
		wDLen = 6  // how many wide characters the directory becomes
		wSep  = 7  // where the name starts in wide characters
		wSrc  = 8  // where the wide-character string to translate for this entry is
		wByte = 9  // how many bytes the translation produces
		wAttr = 10 // the "is a directory" bit in this entry's attributes
		wOne  = 11 // the text just translated
		wTmp  = 12
	)
	var (
		badPath   = b.label()
		noDir     = b.label()
		loop      = b.label()
		done      = b.label()
		entry     = b.label()
		body      = b.label()
		cp        = b.label()
		cpd       = b.label()
		translate = b.label()
		nxt       = b.label()
		backCheck = b.label()
		slashEnd  = b.label()
		keepSep   = b.label()
		putSep    = b.label()
		gotSep    = b.label()
		deep      = b.label()
	)
	a := b.a
	b.prologue()
	b.put(wRoot, x64.RCX)

	a.MovImm(x64.RCX, 0)
	a.MovImm(x64.RDX, tagString)
	b.call("@list_new")
	b.put(wOut, x64.RAX)
	a.Xor(x64.RAX, x64.RAX)
	b.put(wTop, x64.RAX)

	// Push the text in wPut together with its level onto the stack: the handle passed in belongs
	// to the caller, and everything pushed is a copied copy
	push := func(textSlot int, fromDep bool, dep int64) {
		a.MovImm(x64.RCX, 24)
		a.MovImm(x64.RDX, 0)
		b.call("@alloc")
		b.put(wNode, x64.RAX)
		b.get(x64.RDI, wNode)
		b.get(x64.RAX, wTop)
		a.MovStore(x64.RDI, 0, x64.RAX)
		b.get(x64.RAX, textSlot)
		a.MovStore(x64.RDI, 8, x64.RAX)
		if fromDep {
			b.get(x64.RAX, wDep)
			a.AddImm(x64.RAX, 1)
		} else {
			a.MovImm(x64.RAX, dep)
		}
		a.MovStore(x64.RDI, 16, x64.RAX)
		b.get(x64.RAX, wNode)
		b.put(wTop, x64.RAX)
	}

	// Root: copy it and push onto the stack at level 0
	b.get(x64.RCX, wRoot)
	a.Xor(x64.RDX, x64.RDX)
	b.get(x64.R8, wRoot)
	a.MovLoad(x64.R8, x64.R8, StrBytes)
	b.call("@str_sub")
	b.put(wOne, x64.RAX)
	push(wOne, false, 0)

	a.Mark(loop)
	b.get(x64.RAX, wTop)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, done)
	// Pop the stack top: all three cells land in the frame, and the node itself is returned to
	// the heap
	b.get(x64.RSI, wTop)
	a.MovLoad(x64.RAX, x64.RSI, 0)
	b.put(wTop, x64.RAX)
	a.MovLoad(x64.RAX, x64.RSI, 8)
	b.put(wText, x64.RAX)
	a.MovLoad(x64.RAX, x64.RSI, 16)
	b.put(wDep, x64.RAX)
	a.Mov(x64.RCX, x64.RSI)
	b.call("@free") // this 24-byte node is returned as soon as it is used

	b.leaCell(x64.RDX, "enumPat")
	b.get(x64.RCX, wText)
	b.call("@to_wide")
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, badPath)
	a.ShrImm(x64.RAX, 1) // @to_wide returns a byte count; what is needed here is the wide-character count
	b.put(wDLen, x64.RAX)

	// The trailing separator: if it is already there, the name goes right after that position;
	// if not, add one first (the same segment as @file_list)
	b.leaCell(x64.RDI, "enumPat")
	b.get(x64.RAX, wDLen)
	a.ShlImm(x64.RAX, 1)
	a.Add(x64.RDI, x64.RAX)
	a.MovZX16(x64.RCX, x64.RDI, -2)
	a.CmpImm(x64.RCX, '\\')
	a.Jcc(x64.NE, backCheck)
	b.get(x64.RAX, wDLen)
	a.Jmp(keepSep)
	a.Mark(backCheck)
	a.CmpImm(x64.RCX, '/')
	a.Jcc(x64.E, slashEnd)
	a.MovImm(x64.RCX, '\\')
	a.MovStore8(x64.RDI, 0, x64.RCX)
	a.Xor(x64.RCX, x64.RCX)
	a.MovStore8(x64.RDI, 1, x64.RCX)
	a.AddImm(x64.RDI, 2)
	b.get(x64.RAX, wDLen)
	a.AddImm(x64.RAX, 1)
	a.Jmp(putSep)
	a.Mark(slashEnd)
	b.get(x64.RAX, wDLen)
	a.Mark(keepSep)
	b.put(wSep, x64.RAX)
	a.Jmp(gotSep)
	a.Mark(putSep)
	b.put(wSep, x64.RAX)
	a.Mark(gotSep)

	a.MovImm(x64.RCX, '*')
	a.MovStore8(x64.RDI, 0, x64.RCX)
	a.Xor(x64.RCX, x64.RCX)
	a.MovStore8(x64.RDI, 1, x64.RCX)
	a.MovStore8(x64.RDI, 2, x64.RCX) // same as above: append a 0 after the `*` so the previous round's name tail does not follow
	a.MovStore8(x64.RDI, 3, x64.RCX)

	b.leaCell(x64.RCX, "enumPat")
	b.leaCell(x64.RDX, "findBuf")
	b.impCall("FindFirstFileW")
	a.MovImm(x64.R8, invalidHandle)
	a.Cmp(x64.RAX, x64.R8)
	a.Jcc(x64.E, noDir)
	b.storeCell(x64.RAX, "findH")

	a.Mark(entry)
	b.leaCell(x64.RSI, "findBuf")
	a.AddImm(x64.RSI, ffdName)
	a.MovZX16(x64.RAX, x64.RSI, 0)
	a.CmpImm(x64.RAX, '.')
	a.Jcc(x64.NE, body)
	a.MovZX16(x64.RAX, x64.RSI, 2)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, nxt) // it is "."
	a.CmpImm(x64.RAX, '.')
	a.Jcc(x64.NE, body)
	a.MovZX16(x64.RAX, x64.RSI, 4)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, nxt) // it is ".."
	a.Mark(body)

	// Record the "is a directory" bit in the attributes first: it decides whether this entry
	// gets descended into
	b.leaCell(x64.RAX, "findBuf")
	a.MovZX32(x64.RCX, x64.RAX, ffdAttr)
	a.AndImm(x64.RCX, attrDir)
	b.put(wAttr, x64.RCX)

	// Copy the name after the separator (overwriting the `*`); the whole string is
	// "directory + name"
	b.get(x64.RAX, wSep)
	a.ShlImm(x64.RAX, 1)
	b.leaCell(x64.RDI, "enumPat")
	a.Add(x64.RDI, x64.RAX)
	b.leaCell(x64.RSI, "findBuf")
	a.AddImm(x64.RSI, ffdName)
	a.Mark(cp)
	a.MovZX16(x64.RAX, x64.RSI, 0)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, cpd)
	a.MovStore8(x64.RDI, 0, x64.RAX)
	a.Mov(x64.RCX, x64.RAX)
	a.ShrImm(x64.RCX, 8)
	a.MovStore8(x64.RDI, 1, x64.RCX)
	a.AddImm(x64.RDI, 2)
	a.AddImm(x64.RSI, 2)
	a.Jmp(cp)
	a.Mark(cpd)
	a.Xor(x64.RAX, x64.RAX)
	a.MovStore8(x64.RDI, 0, x64.RAX)
	a.MovStore8(x64.RDI, 1, x64.RAX)
	b.leaCell(x64.RAX, "enumPat")
	b.put(wSrc, x64.RAX)

	// Translate wide characters to UTF-8 into cvBuf; an entry too long to translate is skipped,
	// and this directory is descended into as usual
	a.Mark(translate)
	a.MovImm(x64.RCX, cpUTF8)
	a.Xor(x64.RDX, x64.RDX)
	b.get(x64.R8, wSrc)
	a.MovImm(x64.R9, -1)
	b.leaCell(x64.RAX, "cvBuf")
	a.AddImm(x64.RAX, strHead)
	a.MovStore(x64.RBP, arg5, x64.RAX)
	a.MovImm(x64.RAX, cvCap)
	a.MovStore(x64.RBP, arg6, x64.RAX)
	a.Xor(x64.RAX, x64.RAX)
	a.MovStore(x64.RBP, arg7, x64.RAX)
	a.MovStore(x64.RBP, arg8, x64.RAX)
	b.impCall("WideCharToMultiByte")
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, nxt)
	a.AddImm(x64.RAX, -1)
	b.put(wByte, x64.RAX)

	b.leaCell(x64.RCX, "cvBuf")
	a.Xor(x64.RDX, x64.RDX)
	b.get(x64.R8, wByte)
	b.call("@str_sub")
	b.put(wOne, x64.RAX)
	b.get(x64.RCX, wOut)
	b.get(x64.RDX, wOne)
	b.call("@list_add") // that list is the sole owner of this copy of the text

	b.get(x64.RAX, wAttr)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, nxt) // not a directory: this entry is done here
	b.get(x64.RAX, wDep)
	a.CmpImm(x64.RAX, 64) // at this level, stop descending
	a.Jcc(x64.B, deep)
	a.Jmp(nxt) // at the depth limit: this branch is not descended into
	a.Mark(deep)
	b.get(x64.RCX, wOne)
	a.Xor(x64.RDX, x64.RDX)
	b.get(x64.R8, wOne)
	a.MovLoad(x64.R8, x64.R8, StrBytes)
	b.call("@str_sub") // copy again and push onto the stack: the element in the list belongs to the list
	b.put(wTmp, x64.RAX)
	push(wTmp, true, 0)

	a.Mark(nxt)
	b.loadCell(x64.RCX, "findH")
	b.leaCell(x64.RDX, "findBuf")
	b.impCall("FindNextFileW")
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.NE, entry)

	b.loadCell(x64.RCX, "findH")
	b.impCall("FindClose")
	b.get(x64.RCX, wText)
	b.call("@free") // this directory's text is this routine's own copy
	a.Jmp(loop)

	a.Mark(done)
	b.get(x64.RAX, wOut)
	b.epilogue()

	a.Mark(noDir)
	b.throwWith(codeIsDir, "sNoDir")
	a.Mark(badPath)
	b.throwWith(codeBadPath, "sBadPath")
}

// itemAt takes the handle at index n of a list into a frame slot. @file_remove_tree needs
// that read in three places, so it is factored to the Go side and emitted as a short run - the
// same kind of arrangement as copyRun and widen (no separate runtime routine).
func itemAt(b *rt, listSlot, iSlot, outSlot int) {
	a := b.a
	b.get(x64.RSI, listSlot)
	a.MovLoad(x64.RSI, x64.RSI, cData)
	b.get(x64.RDX, iSlot)
	a.ShlImm(x64.RDX, 3)
	a.Add(x64.RSI, x64.RDX)
	a.MovLoad(x64.RAX, x64.RSI, 0)
	b.put(outSlot, x64.RAX)
}

// @file_remove_tree(rcx=根)：把这个目录连里面的东西一起删掉。
//
// 顺序是先删文件、再按发现的反序删目录：@file_walk 返回的那个 list 里父目录排在子目录前面，
// 倒着走一遍就是子目录先删，轮到父目录时它里面已经空了。根自己不在那份 list 里，
// 所以在两遍走完之后单独删它——那一条答复与 file.remove_directory 同一条。
// 删不成用的是现成那两条句子：文件删不掉是"删不掉这个文件"、目录删不掉是"删不掉这个目录"，
// 都是 10041 号，与 file.remove、file.remove_directory 同两条，不开新号。
// 根不在是 @file_walk 那一侧报的 10043 号那一句，与 file.list_names_paths 同一条答复。
//
// en: @file_remove_tree (rcx = root): delete this directory together with everything inside.
// The order is files first, then directories in the reverse of discovery:
// @file_walk's list puts a parent before its children, so walking it backwards dismantles
// children first and the parent is empty by the time it is reached. The root itself is not in
// that list, so it is deleted once the two passes finish - with the same answer as
// file.remove_directory. Failures reuse the two existing sentences: an undeletable file is
// "cannot delete this file", an undeletable directory is "cannot delete this directory", both
// code 10041, the same two as file.remove and file.remove_directory, with no new code. A
// missing root is the 10043 sentence reported by the @file_walk side, the same answer as
// file.list_names_paths.
func fileRemoveTree(b *rt) {
	const (
		rRoot = 0
		rList = 1
		rLen  = 2
		rI    = 3
		rOne  = 4
	)
	var (
		top1, done1, dirWay, back1, top2, done2, fileWay, freeTop, freeDone = b.label(), b.label(), b.label(), b.label(), b.label(), b.label(), b.label(), b.label(), b.label()
	)
	a := b.a
	b.prologue()
	b.put(rRoot, x64.RCX)

	b.get(x64.RCX, rRoot)
	b.call("@file_walk")
	b.put(rList, x64.RAX)
	b.get(x64.RAX, rList)
	a.MovLoad(x64.RAX, x64.RAX, cLen)
	b.put(rLen, x64.RAX)

	// 第一遍顺着走：是目录的先放着，其余交给 @file_remove
	a.Xor(x64.RAX, x64.RAX)
	b.put(rI, x64.RAX)
	a.Mark(top1)
	b.get(x64.RAX, rI)
	b.get(x64.RDX, rLen)
	a.Cmp(x64.RAX, x64.RDX)
	a.Jcc(x64.AE, done1)
	itemAt(b, rList, rI, rOne)
	b.get(x64.RCX, rOne)
	b.call("@file_is_dir")
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.NE, dirWay)
	b.get(x64.RCX, rOne)
	b.call("@file_remove")
	a.Jmp(back1)
	a.Mark(dirWay)
	a.Mark(back1)
	b.get(x64.RAX, rI)
	a.AddImm(x64.RAX, 1)
	b.put(rI, x64.RAX)
	a.Jmp(top1)
	a.Mark(done1)

	// 第二遍倒着走：子目录先删完，父目录后面删，轮到父目录时里面已经空了
	b.get(x64.RAX, rLen)
	a.AddImm(x64.RAX, -1)
	b.put(rI, x64.RAX)
	a.Mark(top2)
	b.get(x64.RAX, rI)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.L, done2)
	itemAt(b, rList, rI, rOne)
	b.get(x64.RCX, rOne)
	b.call("@file_is_dir")
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, fileWay) // 文件在第一遍已经删过了
	b.get(x64.RCX, rOne)
	b.call("@file_rmdir")
	a.Mark(fileWay)
	b.get(x64.RAX, rI)
	a.AddImm(x64.RAX, -1)
	b.put(rI, x64.RAX)
	a.Jmp(top2)
	a.Mark(done2)

	// 根自己不在那一份 list 里（@file_walk 只交它下面的东西），子目录都删完后单独删它
	b.get(x64.RCX, rRoot)
	b.call("@file_rmdir")

	// 那个 list 与里面每一个位置都是这一条自己造的：先归还每个位置的文本，再归还数据块与容器对象
	a.Xor(x64.RAX, x64.RAX)
	b.put(rI, x64.RAX)
	a.Mark(freeTop)
	b.get(x64.RAX, rI)
	b.get(x64.RDX, rLen)
	a.Cmp(x64.RAX, x64.RDX)
	a.Jcc(x64.AE, freeDone)
	itemAt(b, rList, rI, rOne)
	b.get(x64.RCX, rOne)
	b.call("@free")
	b.get(x64.RAX, rI)
	a.AddImm(x64.RAX, 1)
	b.put(rI, x64.RAX)
	a.Jmp(freeTop)
	a.Mark(freeDone)
	b.get(x64.RAX, rList)
	a.MovLoad(x64.RCX, x64.RAX, cData)
	b.call("@free")
	b.get(x64.RCX, rList)
	b.call("@free")
	b.epilogue()
}
