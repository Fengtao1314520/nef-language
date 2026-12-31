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

// os.go is the three groups time, path and environment: ask the clock,
// arrange a path, read the environment. Same premise as file.go: the product depends only on
// kernel32, and the fifth and later arguments fall back to this frame's [rsp+0x20],
// i.e. [rbp-0xE0], one slot toward rbp at a time. Text comes in through one door only: @to_wide
// translates into wide characters in a static buffer (aWide/wPath, 4096 wide characters each).
// Text goes out through one door too: ask WideCharToMultiByte how many bytes, translate into
// aBuf's "placeholder header 16 + body", and hand it to @str_sub to build the object in place -
// exactly how @args does it. The code point count is made by @str_sub itself rather than
// counted again here (one rule in one place). System calls return a DWORD (four bytes) and the
// upper half of rax is unspecified leftover data: anything used for comparison, as a length, or
// as a success test is washed through zeroExtend32 first. @read_line once read `ReadFile`'s
// "how many" as eight bytes - the product worked and the host running the same image in memory
// failed; uniform zero-extension prevents this class of error. Both separators are read and
// written (\ and /)
// and the one this machine prefers, \, is added when missing. Both are ASCII and every UTF-8
// continuation byte is >= 0x80, so scanning bytes cannot land inside a multi-byte character -
// the same reason as @str_case.
package runtime

import "neflang.org/nf/internal/x64"

// The constants those three groups need.
const (
	unixEpoch  = 116444736000000000 // how many 100-nanosecond units between 1601 and 1970
	hundredNap = 10000000           // how many 100-nanosecond units in one second
	sepA       = '\\'               // the one added when missing
	sepB       = '/'                // both are recognised when reading
	dotByte    = '.'
	attrMiss   = int64(0xFFFFFFFF) // GetFileAttributesW returning this means "not present"
	codeNoEnv  = 10061             // no such environment variable
	codeEnvAsk = 10060             // the default error code for the environment group
	// Reserved slots for wideToText and the env/current_directory routines: the caller's slots
	// are always 0-9, and these two are fixed for them, never overlapping the caller's slots
	wBytes = 22
	wSrc   = 23
	wBuf   = 21
)

// osData lays out this group's static data: that one backslash and the two runtime sentences.
// Both the timing origin and the frequency live in each thread's state block (perfStart/perfFreq
// in stateCells). The frequency used to be static: a second thread saw it non-zero, skipped
// initialization, and reported uptime since boot using its own still-zero origin. Keeping both
// cells in the same scope makes the guard sound.
func osData(put func(name string, bs []byte)) {
	put("sSep", []byte{'\\'})
	put("sNoEnv", strObject("no such environment variable"))
	put("sEnvAsk", strObject("environment operation failed"))
}

// @env_names(): returns rax = a list<string> of every environment variable name in this
// process. GetEnvironmentStringsW yields a wide block of "NAME=VALUE\0...\0\0"; each entry's
// name (before the '=') is converted to UTF-8 and added to the list. Names only, no values;
// the block is returned with FreeEnvironmentStringsW when done.
func envNames(b *rt) {
	const (
		nOut  = 0 // the generated list
		nBlk  = 1 // start of the environment block
		nCur  = 2 // the current wide-character position being scanned
		nName = 3 // start of the name (current position in the block)
		nWide = 4 // how many wide characters the name has
	)
	a := b.a
	b.prologue()
	a.MovImm(x64.RCX, 0)
	a.MovImm(x64.RDX, tagString) // a text list: tagString also selects content comparison for its elements
	b.call("@list_new")
	b.put(nOut, x64.RAX)

	b.impCall("GetEnvironmentStringsW") // no arguments, returns rax = wide-character block
	b.put(nBlk, x64.RAX)
	b.get(x64.RAX, nBlk)
	b.put(nCur, x64.RAX)

	top := b.label()
	done := b.label()
	a.Mark(top)
	b.get(x64.RSI, nCur)
	a.MovZX16(x64.RDX, x64.RSI, 0) // the current wide character
	a.Test(x64.RDX, x64.RDX)
	a.Jcc(x64.E, done) // double-zero terminator

	// Record the name's start, scan to '=' or '\0', and count the wide characters.
	b.get(x64.RAX, nCur)
	b.put(nName, x64.RAX)
	nameScan := b.label()
	a.Mark(nameScan)
	b.get(x64.RSI, nCur)
	a.MovZX16(x64.RDX, x64.RSI, 0)
	a.CmpImm(x64.RDX, '=')
	endName := b.label()
	a.Jcc(x64.E, endName)
	a.Test(x64.RDX, x64.RDX)
	a.Jcc(x64.E, endName)
	b.get(x64.RAX, nCur)
	a.AddImm(x64.RAX, 2) // one wide character is two bytes
	b.put(nCur, x64.RAX)
	a.Jmp(nameScan)

	// The name's wide-character count = (current position - name start) / 2
	a.Mark(endName)
	b.get(x64.RAX, nCur)
	b.get(x64.RDX, nName)
	a.Sub(x64.RAX, x64.RDX)
	a.ShrImm(x64.RAX, 1)
	b.put(nWide, x64.RAX)

	// Convert the name to UTF-8: wideToText reads from the nName/nWide cells, result in rax.
	b.get(x64.RAX, nName)
	b.put(5, x64.RAX) // wide start
	b.get(x64.RAX, nWide)
	b.put(6, x64.RAX) // wide-character count
	b.get(x64.RAX, nWide)
	a.Test(x64.RAX, x64.RAX)
	skip := b.label()
	a.Jcc(x64.E, skip) // an empty name is not collected
	wideToText(b, 5, 6)
	b.get(x64.RCX, nOut)
	a.Mov(x64.RDX, x64.RAX)
	b.call("@list_add")
	a.Mark(skip)

	// Skip '=' and the value that follows, walk to this entry's trailing '\0', and the next
	// wide character is the start of the next entry.
	skipValue := b.label()
	a.Mark(skipValue)
	b.get(x64.RSI, nCur)
	a.MovZX16(x64.RDX, x64.RSI, 0)
	a.Test(x64.RDX, x64.RDX)
	nextEntry := b.label()
	a.Jcc(x64.E, nextEntry)
	b.get(x64.RAX, nCur)
	a.AddImm(x64.RAX, 2)
	b.put(nCur, x64.RAX)
	a.Jmp(skipValue)
	a.Mark(nextEntry)
	b.get(x64.RAX, nCur)
	a.AddImm(x64.RAX, 2) // step past the trailing NUL to the next entry (or the second of the double zero)
	b.put(nCur, x64.RAX)
	a.Jmp(top)

	a.Mark(done)
	b.get(x64.RCX, nBlk)
	b.impCall("FreeEnvironmentStringsW")
	b.get(x64.RAX, nOut)
	b.epilogue()
}

// @time_now(): returns rax = seconds from 1970-01-01 00:00 UTC to now. Windows
// reports 100-nanosecond units since 1601, so the 369 years in between are subtracted and the
// rest divided by ten million. Whole seconds only; there is no date type, and
// "how many days passed" is left to the caller's own division.
func timeNow(b *rt) {
	a := b.a
	b.prologue()
	a.LeaMem(x64.RCX, x64.RBP, -8)
	b.impCall("GetSystemTimeAsFileTime")
	b.get(x64.RAX, 0)
	a.MovImm(x64.RCX, unixEpoch)
	a.Sub(x64.RAX, x64.RCX)
	// This value is always non-negative (now is after 1970), so use unsigned division and avoid
	// idiv's sign handling
	a.Xor(x64.RDX, x64.RDX)
	a.MovImm(x64.RCX, hundredNap)
	a.Div1(x64.RCX)
	b.epilogue()
}

// @time_parts (rcx = seconds, rdx = that `Calendar` block): split seconds since 1970-01-01
// 00:00 UTC into year, month, day, hour, minute, second and weekday, writing each into the
// block. Returns nothing. Seconds may be negative (before 1970). Day number
// and weekday use FLOOR division: `-1` second is 1969-12-31 23:59:59, not 1970-01-01 minus one
// second. x86 division truncates toward zero and the remainder follows the dividend's sign, so
// those two places each correct once. The seven offsets are hardcoded below: 0 year, 8 month,
// 16 day, 24 hour, 32 minute, 40 second, 48 weekday (0 = Monday), matching check.calendarFields
// one for one - changing the field order means changing this too, and the other way round. The
// calendar arithmetic is Howard Hinnant's civil_from_days: the day count is shifted to a year
// starting March 1 so the leap day falls at the end of that run, leaving only divisions by
// 146097, 36524, 1460, 365, 153 and 5.
func timeParts(b *rt) {
	a := b.a
	b.prologue()
	// Slots laid out in order: 0 seconds, 1 block, 2 day count, 3 second-of-day, 4 z, 5 era,
	// 6 doe, 7 yoe, 8 y, 9 doy, 10 mp, 11 month, 12 accumulator, 13 term, 14/15 hands freed
	// by division
	b.put(0, x64.RCX)
	b.put(1, x64.RDX)
	b.get(x64.RDI, 1) // RDI holds the block address for the whole routine: division only touches RAX and RDX

	// Day count = seconds floor-divided by 86400; a negative remainder means the quotient
	// stepped back one position, so correct once
	b.get(x64.RAX, 0)
	a.Cqo()
	a.MovImm(x64.RCX, 86400)
	a.Idiv(x64.RCX)
	b.put(2, x64.RAX)
	a.Test(x64.RDX, x64.RDX)
	posDay := b.label()
	a.Jcc(x64.NS, posDay)
	b.get(x64.RAX, 2)
	a.AddImm(x64.RAX, -1)
	b.put(2, x64.RAX)
	a.Mark(posDay)
	// Second-of-day = seconds - day_count*86400, landing in 0-86399
	b.get(x64.RAX, 2)
	a.MovImm(x64.RCX, 86400)
	a.Imul(x64.RAX, x64.RCX)
	b.put(14, x64.RAX)
	b.get(x64.RAX, 0)
	b.get(x64.RCX, 14)
	a.Sub(x64.RAX, x64.RCX)
	b.put(3, x64.RAX)

	// Hour, minute, second
	b.get(x64.RAX, 3)
	a.Xor(x64.RDX, x64.RDX)
	a.MovImm(x64.RCX, 3600)
	a.Div1(x64.RCX)
	a.MovStore(x64.RDI, 24, x64.RAX)
	b.put(14, x64.RDX)
	b.get(x64.RAX, 14)
	a.Xor(x64.RDX, x64.RDX)
	a.MovImm(x64.RCX, 60)
	a.Div1(x64.RCX)
	a.MovStore(x64.RDI, 32, x64.RAX)
	a.MovStore(x64.RDI, 40, x64.RDX)

	// Weekday: 1970-01-01 was a Thursday, so add three to the day count and take mod 7; a
	// negative remainder gets one position added back
	b.get(x64.RAX, 2)
	a.AddImm(x64.RAX, 3)
	a.Cqo()
	a.MovImm(x64.RCX, 7)
	a.Idiv(x64.RCX)
	a.Test(x64.RDX, x64.RDX)
	posWeek := b.label()
	a.Jcc(x64.NS, posWeek)
	a.AddImm(x64.RDX, 7)
	a.Mark(posWeek)
	a.MovStore(x64.RDI, 48, x64.RDX)

	// z = day count + 719468 (shift to counting from 0000-03-01)
	b.get(x64.RAX, 2)
	a.AddImm(x64.RAX, 719468)
	b.put(4, x64.RAX)
	// era = z / 146097; the negative side also steps back one position first
	b.get(x64.RAX, 4)
	a.Test(x64.RAX, x64.RAX)
	posEra := b.label()
	a.Jcc(x64.NS, posEra)
	a.AddImm(x64.RAX, -146096)
	a.Mark(posEra)
	a.Cqo()
	a.MovImm(x64.RCX, 146097)
	a.Idiv(x64.RCX)
	b.put(5, x64.RAX)
	// doe = z - era*146097, in 0-146096
	b.get(x64.RAX, 5)
	a.MovImm(x64.RCX, 146097)
	a.Imul(x64.RAX, x64.RCX)
	b.put(14, x64.RAX)
	b.get(x64.RAX, 4)
	b.get(x64.RCX, 14)
	a.Sub(x64.RAX, x64.RCX)
	b.put(6, x64.RAX)
	// yoe = (doe - doe/1460 + doe/36524 - doe/146096) / 365
	b.get(x64.RAX, 6)
	b.put(12, x64.RAX)
	b.get(x64.RAX, 6)
	a.Xor(x64.RDX, x64.RDX)
	a.MovImm(x64.RCX, 1460)
	a.Div1(x64.RCX)
	b.get(x64.RCX, 12)
	a.Sub(x64.RCX, x64.RAX)
	b.put(12, x64.RCX)
	b.get(x64.RAX, 6)
	a.Xor(x64.RDX, x64.RDX)
	a.MovImm(x64.RCX, 36524)
	a.Div1(x64.RCX)
	b.get(x64.RCX, 12)
	a.Add(x64.RCX, x64.RAX)
	b.put(12, x64.RCX)
	b.get(x64.RAX, 6)
	a.Xor(x64.RDX, x64.RDX)
	a.MovImm(x64.RCX, 146096)
	a.Div1(x64.RCX)
	b.get(x64.RCX, 12)
	a.Sub(x64.RCX, x64.RAX)
	b.put(12, x64.RCX)
	b.get(x64.RAX, 12)
	a.Xor(x64.RDX, x64.RDX)
	a.MovImm(x64.RCX, 365)
	a.Div1(x64.RCX)
	b.put(7, x64.RAX)
	// y = yoe + era*400 (January and February need one more year added, that step is at the end)
	b.get(x64.RAX, 5)
	a.MovImm(x64.RCX, 400)
	a.Imul(x64.RAX, x64.RCX)
	b.get(x64.RCX, 7)
	a.Add(x64.RAX, x64.RCX)
	b.put(8, x64.RAX)
	// doy = doe - (365*yoe + yoe/4 - yoe/100)
	b.get(x64.RAX, 7)
	a.MovImm(x64.RCX, 365)
	a.Imul(x64.RAX, x64.RCX)
	b.put(13, x64.RAX)
	b.get(x64.RAX, 7)
	a.Xor(x64.RDX, x64.RDX)
	a.MovImm(x64.RCX, 4)
	a.Div1(x64.RCX)
	b.get(x64.RCX, 13)
	a.Add(x64.RCX, x64.RAX)
	b.put(13, x64.RCX)
	b.get(x64.RAX, 7)
	a.Xor(x64.RDX, x64.RDX)
	a.MovImm(x64.RCX, 100)
	a.Div1(x64.RCX)
	b.get(x64.RCX, 13)
	a.Sub(x64.RCX, x64.RAX)
	b.put(13, x64.RCX)
	b.get(x64.RAX, 6)
	b.get(x64.RCX, 13)
	a.Sub(x64.RAX, x64.RCX)
	b.put(9, x64.RAX)
	// mp = (5*doy + 2) / 153; in this run March is month 0
	b.get(x64.RAX, 9)
	a.MovImm(x64.RCX, 5)
	a.Imul(x64.RAX, x64.RCX)
	a.AddImm(x64.RAX, 2)
	a.Xor(x64.RDX, x64.RDX)
	a.MovImm(x64.RCX, 153)
	a.Div1(x64.RCX)
	b.put(10, x64.RAX)
	// day = doy - (153*mp + 2)/5 + 1
	b.get(x64.RAX, 10)
	a.MovImm(x64.RCX, 153)
	a.Imul(x64.RAX, x64.RCX)
	a.AddImm(x64.RAX, 2)
	a.Xor(x64.RDX, x64.RDX)
	a.MovImm(x64.RCX, 5)
	a.Div1(x64.RCX)
	b.put(14, x64.RAX)
	b.get(x64.RAX, 9)
	b.get(x64.RCX, 14)
	a.Sub(x64.RAX, x64.RCX)
	a.AddImm(x64.RAX, 1)
	a.MovStore(x64.RDI, 16, x64.RAX)
	// month = mp < 10 ? mp + 3 : mp - 9
	b.get(x64.RAX, 10)
	a.CmpImm(x64.RAX, 10)
	lateMonth := b.label()
	doneMonth := b.label()
	a.Jcc(x64.GE, lateMonth)
	a.AddImm(x64.RAX, 3)
	a.Jmp(doneMonth)
	a.Mark(lateMonth)
	a.AddImm(x64.RAX, -9)
	a.Mark(doneMonth)
	b.put(11, x64.RAX)
	a.MovStore(x64.RDI, 8, x64.RAX)
	// year = y + (month <= 2 ? 1 : 0)
	b.get(x64.RAX, 11)
	a.CmpImm(x64.RAX, 2)
	sameYear := b.label()
	gotYear := b.label()
	a.Jcc(x64.G, sameYear)
	b.get(x64.RAX, 8)
	a.AddImm(x64.RAX, 1)
	a.Jmp(gotYear)
	a.Mark(sameYear)
	b.get(x64.RAX, 8)
	a.Mark(gotYear)
	a.MovStore(x64.RDI, 0, x64.RAX)
	b.epilogue()
}

// @time_elapsed(): returns xmm0 = seconds this program has been running since start-up,
// including the fraction.
func timeElapsed(b *rt) {
	a := b.a
	b.prologue()
	b.loadCell(x64.RAX, "perfFreq")
	a.Test(x64.RAX, x64.RAX)
	got := b.label()
	a.Jcc(x64.NE, got)
	a.LeaMem(x64.RCX, x64.RBP, -8)
	b.impCall("QueryPerformanceFrequency")
	b.get(x64.RAX, 0)
	b.storeCell(x64.RAX, "perfFreq")
	a.LeaMem(x64.RCX, x64.RBP, -16)
	b.impCall("QueryPerformanceCounter")
	b.get(x64.RAX, 1)
	b.storeCell(x64.RAX, "perfStart")
	a.Mark(got)

	a.LeaMem(x64.RCX, x64.RBP, -16)
	b.impCall("QueryPerformanceCounter")
	b.get(x64.RDX, 1) // rdx = the tick count at this moment
	b.loadCell(x64.RAX, "perfStart")
	a.Sub(x64.RDX, x64.RAX)
	b.loadCell(x64.RAX, "perfFreq")
	a.CvtSI2SD(0, x64.RDX)
	a.CvtSI2SD(1, x64.RAX)
	a.Divsd(0, 1)
	b.epilogue()
}

// ---- shared helpers ----

// zeroExtend32 washes "the DWORD a system call just returned" into a clean 64-bit value and
// places it in slot `slot`. Store four bytes to the frame first, then zero-extend on the read
// back: there is no ready-made 32-to-64 widening between registers, and the upper half is
// unspecified leftover data that cannot be compared or used as a length unwashed. The final
// WHOLE-SLOT write must not be skipped: this position is later read as eight bytes by b.get (as
// a length, as a slot count), and storing four bytes leaves the upper half as whatever was
// there - @env_get's first version hit code 10091 exactly that way: the byte count asked was
// correct, but doubled it became an astronomical allocation request.
func zeroExtend32(b *rt, slot int) {
	off := int32(-8 * (slot + 1))
	b.a.MovStore32(x64.RBP, off, x64.RAX)
	b.a.MovZX32(x64.RAX, x64.RBP, off)
	b.a.MovStore(x64.RBP, off, x64.RAX)
}

// nameToWide translates the text in rcx into the static aWide and returns rax = how many
// wide characters (0 meaning it could not be translated or is too long). The text object is
// parked in slot srcSlot before translation, because @to_wide and the routines it calls all
// move registers.
func nameToWide(b *rt, srcSlot int) {
	b.put(srcSlot, x64.RCX)
	b.storageCell(x64.RDX, "aWide")
	b.get(x64.RCX, srcSlot)
	b.call("@to_wide")
}

// widen translates the text in slot srcSlot into the static wide buffer named bufName,
// returning the wide character count in rax. The difference from nameToWide is the EMPTY STRING
// position: translating one yields "just a terminating 0" with a count of 0, which is a legal
// input - `environment.set("K", "")` sets a variable to empty, and `environment.get("")` is
// simply the "no such variable" question, which should be answered by the API with code 10061
// rather than cut off in the translation layer. Only "it had content yet nothing came out" is a
// failure, meaning too long to pass, and jumps to bad (a Mark supplied by the caller).
func widen(b *rt, srcSlot, lenSlot int, bufName string, bad x64.Label) {
	a := b.a
	b.get(x64.RAX, srcSlot)
	a.MovLoad(x64.RAX, x64.RAX, StrBytes)
	b.put(lenSlot, x64.RAX)
	b.get(x64.RCX, srcSlot)
	b.storageCell(x64.RDX, bufName)
	b.call("@to_wide")
	a.Test(x64.RAX, x64.RAX)
	ok := b.label()
	a.Jcc(x64.NE, ok)
	b.get(x64.RAX, lenSlot)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.NE, bad)
	a.Mark(ok)
}

// wideToText translates the wide characters in slot wideSlot (countSlot of them, excluding
// the terminating zero) into UTF-8 and leaves a text object in rax. WideCharToMultiByte is
// called twice: first to ask how many bytes, then into aBuf's body side, and finally @str_sub
// builds the object in place. aBuf is grown to the queried size first, so a long directory
// entry or environment value is no longer truncated at lineCap. An empty run is still a normal
// result: @str_sub with zero length returns empty text.
// This function uses only slots wBytes/wSrc/wBuf while the caller's are numbered 0-9.
func wideToText(b *rt, wideSlot, countSlot int) {
	a := b.a
	// First call: query only the length (NULL for lpMultiByteStr, 0 for cbMultiByte)
	a.MovImm(x64.RCX, cpUTF8)
	a.Xor(x64.RDX, x64.RDX)
	b.get(x64.R8, wideSlot)
	b.get(x64.R9, countSlot)
	a.Xor(x64.RAX, x64.RAX)
	a.MovStore(x64.RBP, arg5, x64.RAX)
	a.MovStore(x64.RBP, arg6, x64.RAX)
	a.MovStore(x64.RBP, arg7, x64.RAX)
	a.MovStore(x64.RBP, arg8, x64.RAX)
	b.impCall("WideCharToMultiByte")
	zeroExtend32(b, wBytes)

	// Grow aBuf to fit the queried byte count plus the 16-byte text header. A zero-byte
	// conversion still needs a sane buffer, so ask for one byte in that case.
	b.get(x64.RDX, wBytes)
	a.Test(x64.RDX, x64.RDX)
	nonEmpty := b.label()
	a.Jcc(x64.NE, nonEmpty)
	a.AddImm(x64.RDX, 1)
	a.Mark(nonEmpty)
	a.AddImm(x64.RDX, strHead)
	b.storageCell(x64.RCX, "aBuf")
	b.call("@buf_ensure")
	b.put(wBuf, x64.RAX)

	// Second call: the real conversion into the freshly-sized buffer.
	a.MovImm(x64.RCX, cpUTF8)
	a.Xor(x64.RDX, x64.RDX)
	b.get(x64.R8, wideSlot)
	b.get(x64.R9, countSlot)
	b.get(x64.RAX, wBuf)
	a.AddImm(x64.RAX, strHead)
	a.MovStore(x64.RBP, arg5, x64.RAX)
	b.get(x64.RAX, wBuf)
	a.MovLoad(x64.RAX, x64.RAX, -8)
	a.AddImm(x64.RAX, -strHead)
	a.MovStore(x64.RBP, arg6, x64.RAX)
	a.Xor(x64.RAX, x64.RAX)
	a.MovStore(x64.RBP, arg7, x64.RAX)
	a.MovStore(x64.RBP, arg8, x64.RAX)
	b.impCall("WideCharToMultiByte")
	zeroExtend32(b, wBytes)
	b.get(x64.RAX, wBytes)
	b.get(x64.RDX, wBuf)
	a.MovLoad(x64.RDX, x64.RDX, -8)
	a.AddImm(x64.RDX, -strHead)
	a.Cmp(x64.RAX, x64.RDX)
	bad := b.label()
	a.Jcc(x64.A, bad)

	b.leaCell(x64.RCX, "aBuf")
	a.Xor(x64.RDX, x64.RDX)
	b.get(x64.R8, wBytes)
	b.call("@str_sub")
	done := b.label()
	a.Jmp(done)
	a.Mark(bad)
	b.throwWith(codeBadPath, "sBadPath")
	a.Mark(done)
}

// segmentBounds computes the byte bounds of the LAST segment of the text in slot srcSlot:
// hiSlot = the index of the final byte that is not a separator (-1 if the whole string is
// separators), startSlot = where that segment begins. Both are bytes, not code points. A run of
// separators at the tail is backed over one by one: the last segment of `docs\` is `docs`, not
// the empty thing after it. The start pass walks forward: each separator moves the start to the
// position right after it, ending at the segment's tail, which leaves "after the last
// separator".
func segmentBounds(b *rt, srcSlot, nSlot, hiSlot, startSlot, curSlot int) {
	a := b.a
	// Tail: hi starts at n-1 and steps back while the position holds a separator
	b.get(x64.RAX, nSlot)
	a.AddImm(x64.RAX, -1)
	b.put(hiSlot, x64.RAX)
	tTest := b.label()
	tHit := b.label()
	tDone := b.label()
	a.Mark(tTest)
	b.get(x64.RAX, hiSlot)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.S, tDone) // stepped past the start: the whole string is separators
	b.get(x64.RSI, srcSlot)
	a.AddImm(x64.RSI, strHead)
	b.get(x64.RDX, hiSlot)
	a.Add(x64.RSI, x64.RDX)
	a.MovZX8(x64.RAX, x64.RSI, 0)
	a.CmpImm(x64.RAX, sepA)
	a.Jcc(x64.E, tHit)
	a.CmpImm(x64.RAX, sepB)
	a.Jcc(x64.NE, tDone) // neither is a separator: this position is the tail of a segment
	a.Mark(tHit)
	b.get(x64.RAX, hiSlot)
	a.AddImm(x64.RAX, -1)
	b.put(hiSlot, x64.RAX)
	a.Jmp(tTest)
	a.Mark(tDone)

	// Start: begin at 0 and walk right; at every separator move the start to the position just after it.
	// Stop at the tail (cur >= hi), so the first character of a segment is always part of it.
	a.MovImm(x64.RAX, 0)
	b.put(startSlot, x64.RAX)
	b.put(curSlot, x64.RAX)
	sTest := b.label()
	sHit := b.label()
	sStep := b.label()
	sDone := b.label()
	a.Mark(sTest)
	b.get(x64.RAX, curSlot)
	b.get(x64.RDX, hiSlot)
	a.Cmp(x64.RAX, x64.RDX)
	a.Jcc(x64.GE, sDone)
	b.get(x64.RSI, srcSlot)
	a.AddImm(x64.RSI, strHead)
	b.get(x64.RDX, curSlot)
	a.Add(x64.RSI, x64.RDX)
	a.MovZX8(x64.RAX, x64.RSI, 0)
	a.CmpImm(x64.RAX, sepA)
	a.Jcc(x64.E, sHit)
	a.CmpImm(x64.RAX, sepB)
	a.Jcc(x64.NE, sStep)
	a.Mark(sHit)
	b.get(x64.RAX, curSlot)
	a.AddImm(x64.RAX, 1)
	b.put(startSlot, x64.RAX)
	a.Mark(sStep)
	b.get(x64.RAX, curSlot)
	a.AddImm(x64.RAX, 1)
	b.put(curSlot, x64.RAX)
	a.Jmp(sTest)
	a.Mark(sDone)
}

// ---- path ----

// @path_join (rcx = a, rdx = b): returns rax = the joined path with the separator added in
// this machine's style. No second separator when a already ends with one, and none when
// b is empty. If either side is empty, a COPY of the other is returned (not the same handle -
// returning one handle to two names would give it two holders). Nothing is normalised: no
// resolving `..`, no expanding `~`; only the separator is required.
func pathJoin(b *rt) {
	const (
		jA    = 0
		jB    = 1
		jNA   = 2 // number of bytes in A
		jNB   = 3
		jSep  = 4 // whether to append a separator
		jAll  = 5
		jRuns = 6
		jObj  = 7
	)
	a := b.a
	b.prologue()
	b.put(jA, x64.RCX)
	b.put(jB, x64.RDX)
	b.get(x64.RAX, jA)
	a.MovLoad(x64.RAX, x64.RAX, StrBytes)
	b.put(jNA, x64.RAX)
	b.get(x64.RAX, jB)
	a.MovLoad(x64.RAX, x64.RAX, StrBytes)
	b.put(jNB, x64.RAX)

	// A is empty: return a copy of B as is (B may be empty too, which is exactly empty text)
	b.get(x64.RAX, jNA)
	a.Test(x64.RAX, x64.RAX)
	nonEmpty := b.label()
	a.Jcc(x64.NE, nonEmpty)
	b.get(x64.RCX, jB)
	a.Xor(x64.RDX, x64.RDX)
	b.get(x64.R8, jNB)
	b.call("@str_sub")
	b.epilogue()
	a.Mark(nonEmpty)

	// Whether to append: no append when B is empty, when A already ends in a separator, or when B already starts with one -
	// "append a separator in the local style" means add one only when one is missing, not add one unconditionally.
	a.MovImm(x64.R8, 0)
	b.put(jSep, x64.R8)
	b.get(x64.RAX, jNB)
	a.Test(x64.RAX, x64.RAX)
	skip := b.label()
	a.Jcc(x64.E, skip)
	b.get(x64.RSI, jA)
	a.AddImm(x64.RSI, strHead)
	b.get(x64.RDX, jNA)
	a.AddImm(x64.RDX, -1)
	a.Add(x64.RSI, x64.RDX)
	a.MovZX8(x64.RAX, x64.RSI, 0)
	a.CmpImm(x64.RAX, sepA)
	a.Jcc(x64.E, skip)
	a.CmpImm(x64.RAX, sepB)
	a.Jcc(x64.E, skip)
	b.get(x64.RSI, jB)
	a.AddImm(x64.RSI, strHead)
	a.MovZX8(x64.RAX, x64.RSI, 0)
	a.CmpImm(x64.RAX, sepA)
	a.Jcc(x64.E, skip)
	a.CmpImm(x64.RAX, sepB)
	a.Jcc(x64.E, skip)
	a.MovImm(x64.R8, 1)
	b.put(jSep, x64.R8)
	a.Mark(skip)

	b.get(x64.RAX, jNA)
	b.get(x64.RDX, jNB)
	a.Add(x64.RAX, x64.RDX)
	b.get(x64.RDX, jSep)
	a.Add(x64.RAX, x64.RDX)
	b.put(jAll, x64.RAX)
	b.get(x64.RAX, jA)
	a.MovLoad(x64.RAX, x64.RAX, StrCount)
	b.get(x64.RDX, jB)
	a.MovLoad(x64.RDX, x64.RDX, StrCount)
	a.Add(x64.RAX, x64.RDX)
	b.get(x64.RDX, jSep)
	a.Add(x64.RAX, x64.RDX)
	b.put(jRuns, x64.RAX)

	b.get(x64.RCX, jAll)
	a.AddImm(x64.RCX, strHead)
	a.MovImm(x64.RDX, tagStringRC)
	b.call("@alloc")
	b.put(jObj, x64.RAX)
	b.get(x64.RDI, jObj)
	b.get(x64.RAX, jAll)
	a.MovStore(x64.RDI, StrBytes, x64.RAX)
	b.get(x64.RAX, jRuns)
	a.MovStore(x64.RDI, StrCount, x64.RAX)
	a.AddImm(x64.RDI, strHead)

	b.get(x64.RSI, jA)
	a.AddImm(x64.RSI, strHead)
	b.get(x64.RCX, jNA)
	copyRun(b, x64.RDI, x64.RSI, x64.RCX)
	b.get(x64.RAX, jSep)
	a.Test(x64.RAX, x64.RAX)
	noSep := b.label()
	a.Jcc(x64.E, noSep)
	b.leaCell(x64.RSI, "sSep")
	a.MovImm(x64.RCX, 1)
	copyRun(b, x64.RDI, x64.RSI, x64.RCX)
	a.Mark(noSep)
	b.get(x64.RSI, jB)
	a.AddImm(x64.RSI, strHead)
	b.get(x64.RCX, jNB)
	copyRun(b, x64.RDI, x64.RSI, x64.RCX)
	b.get(x64.RAX, jObj)
	b.epilogue()
}

// @path_file_name (rcx = path): returns rax = the last segment, extension included.
// Trailing separators are backed off first, so `docs\` gives `docs` rather than an empty
// string; a path that is only separators (or empty to begin with) returns empty text - the
// computed length is exactly 0 there, so no separate branch is needed.
func pathFileName(b *rt) {
	const (
		fSrc = 0
		fN   = 1
		fHi  = 2
		fSt  = 3
		fCur = 4 // cursor used by segmentBounds to find the start
	)
	a := b.a
	b.prologue()
	b.put(fSrc, x64.RCX)
	b.get(x64.RAX, fSrc)
	a.MovLoad(x64.RAX, x64.RAX, StrBytes)
	b.put(fN, x64.RAX)
	segmentBounds(b, fSrc, fN, fHi, fSt, fCur)

	b.get(x64.RCX, fSrc)
	b.get(x64.RDX, fSt)
	b.get(x64.R8, fHi)
	b.get(x64.RAX, fSt)
	a.Sub(x64.R8, x64.RAX)
	a.AddImm(x64.R8, 1)
	b.call("@str_sub")
	b.epilogue()
}

// @path_extension (rcx = path): returns rax = the run after the dot, or empty text when
// there is none. The dot must lie INSIDE the last segment to count: a name that starts
// with a dot, `.nf`, has no extension - that dot belongs to the name.
func pathExtension(b *rt) {
	const (
		eSrc = 0
		eN   = 1
		eHi  = 2
		eSt  = 3
		eDot = 4 // which position holds the dot; -1 means none
		eCur = 5 // cursor: segmentBounds is done, reuse it for the backward dot search below
	)
	a := b.a
	b.prologue()
	b.put(eSrc, x64.RCX)
	b.get(x64.RAX, eSrc)
	a.MovLoad(x64.RAX, x64.RAX, StrBytes)
	b.put(eN, x64.RAX)
	segmentBounds(b, eSrc, eN, eHi, eSt, eCur)

	// Search backward from the segment tail for the first dot, stopping at the segment's first character (cur > start),
	// so the dot that starts a name like .nf does not count.
	a.MovImm(x64.RAX, -1)
	b.put(eDot, x64.RAX)
	b.get(x64.RAX, eHi)
	b.put(eCur, x64.RAX)
	test := b.label()
	hit := b.label()
	step := b.label()
	done := b.label()
	a.Mark(test)
	b.get(x64.RAX, eCur)
	b.get(x64.RDX, eSt)
	a.Cmp(x64.RAX, x64.RDX)
	a.Jcc(x64.LE, done)
	b.get(x64.RSI, eSrc)
	a.AddImm(x64.RSI, strHead)
	b.get(x64.RDX, eCur)
	a.Add(x64.RSI, x64.RDX)
	a.MovZX8(x64.RAX, x64.RSI, 0)
	a.CmpImm(x64.RAX, dotByte)
	a.Jcc(x64.E, hit)
	a.Mark(step)
	b.get(x64.RAX, eCur)
	a.AddImm(x64.RAX, -1)
	b.put(eCur, x64.RAX)
	a.Jmp(test)
	a.Mark(hit)
	b.get(x64.RAX, eCur)
	b.put(eDot, x64.RAX)

	a.Mark(done)
	// No dot returns empty text; with a dot, start = dot+1 and length = hi-dot (hi is always after the dot, so length is at least 1)
	b.get(x64.RAX, eDot)
	a.Test(x64.RAX, x64.RAX)
	none := b.label()
	a.Jcc(x64.S, none)
	b.get(x64.RCX, eSrc)
	b.get(x64.RDX, eDot)
	a.AddImm(x64.RDX, 1)
	b.get(x64.R8, eHi)
	b.get(x64.RAX, eDot)
	a.Sub(x64.R8, x64.RAX)
	b.call("@str_sub")
	b.epilogue()

	a.Mark(none)
	b.get(x64.RCX, eSrc)
	a.Xor(x64.RDX, x64.RDX)
	a.Xor(x64.R8, x64.R8)
	b.call("@str_sub")
	b.epilogue()
}

// @path_exists (rcx = path): returns rax = 1 present / 0 absent - this one "asks a
// question, throws nothing". The no-throw rule covers the PRESENT/ABSENT question: as long
// as the path fits and the system says "no", 0 is returned rather than the 10041 family. But a
// path this machine cannot pass at all (too long, not translatable to wide characters) is not
// "absent" - it is "written wrongly", and takes the same code 10051 as the same failure in
// file.read, one rule on both sides (an empty string comes here too).
func pathExists(b *rt) {
	a := b.a
	b.prologue()
	nameToWide(b, 0)
	a.Test(x64.RAX, x64.RAX)
	bad := b.label()
	a.Jcc(x64.E, bad)
	b.leaCell(x64.RCX, "aWide")
	b.impCall("GetFileAttributesW")
	zeroExtend32(b, 1)
	b.get(x64.RAX, 1)
	a.MovImm(x64.RDX, attrMiss)
	a.Cmp(x64.RAX, x64.RDX)
	nope := b.label()
	a.Jcc(x64.E, nope)
	a.MovImm(x64.RAX, 1)
	b.epilogue()
	a.Mark(nope)
	a.Xor(x64.RAX, x64.RAX)
	b.epilogue()
	a.Mark(bad)
	b.throwWith(codeBadPath, "sBadPath")
	b.epilogue()
}

// ---- environment ----

// @env_get (rcx = name): returns rax = that environment variable's value. A missing
// variable throws code 10061 - the rule states plainly that neither an empty string nor a null
// handle is handed back, so this path always answers. GetEnvironmentVariableW is called twice:
// the first
// with an empty buffer to ask how many wide characters (the returned count includes the
// terminating zero), one block is @alloc'd at that size, and the second read is real; the
// second call's return excludes that zero and is exactly the count to translate into UTF-8. A
// name that cannot be translated (too long) takes the 10060 side: that is not "no such
// variable".
func envGet(b *rt) {
	const (
		gName = 0
		gLen  = 4 // name byte length, kept only for the "empty name is legal, too long is bad" rule
		gNeed = 1 // number of wide chars needed (including the terminating 0)
		gBuf  = 2 // wide-char block on the heap
		gGot  = 3 // characters actually written (excluding the 0, may be 0: that means it was set to empty)
	)
	a := b.a
	b.prologue()
	b.put(gName, x64.RCX)
	badName := b.label()
	widen(b, gName, gLen, "aWide", badName)

	b.leaCell(x64.RCX, "aWide")
	a.Xor(x64.RDX, x64.RDX)
	a.Xor(x64.R8, x64.R8)
	b.impCall("GetEnvironmentVariableW")
	zeroExtend32(b, gNeed)
	b.get(x64.RAX, gNeed)
	a.Test(x64.RAX, x64.RAX)
	missing := b.label()
	a.Jcc(x64.E, missing)

	b.get(x64.RCX, gNeed)
	a.ShlImm(x64.RCX, 1) // two bytes per wide char
	a.MovImm(x64.RDX, 0)
	b.call("@alloc")
	b.put(gBuf, x64.RAX)

	b.leaCell(x64.RCX, "aWide")
	b.get(x64.RDX, gBuf)
	b.get(x64.R8, gNeed)
	b.impCall("GetEnvironmentVariableW")
	zeroExtend32(b, gGot)
	// A zero return no longer means "no such variable": the size was already queried, and zero slots mean it was set to the empty string.
	// The rule needs "never set" and "set to empty" to stay distinct - reporting code 10061 here would merge them again.
	wideToText(b, gBuf, gGot)
	// wideToText returns the UTF-8 text object in RAX; release the temporary wide
	// character buffer before returning so environment.get leaves no heap residue.
	b.put(gNeed, x64.RAX)
	b.get(x64.RCX, gBuf)
	b.call("@free")
	b.get(x64.RAX, gNeed)
	b.epilogue()

	a.Mark(missing)
	b.throwWith(codeNoEnv, "sNoEnv")
	b.epilogue()
	a.Mark(badName)
	b.throwWith(codeEnvAsk, "sEnvAsk")
	b.epilogue()
}

// @env_set (rcx = name, rdx = value): set an environment variable, valid for this program
// only. Name and value are translated into the two static buffers aWide and wPath
// respectively. A null value handle is not checked here - lowering rejects it with code 10092
// before use, and this routine only deals with the operating-system side. Any failure is
// code 10060, this group's fallback: no separate code was opened for "could
// not set". SetEnvironmentVariableW returns a BOOL (DWORD), and without washing the upper half
// success cannot be judged.
func envSet(b *rt) {
	const (
		sName = 0
		sVal  = 1
		sOK   = 2
		sNLen = 3 // number of name bytes
		sVLen = 4 // number of value bytes
	)
	a := b.a
	b.prologue()
	done := b.label()
	b.put(sVal, x64.RDX) // converting the name clobbers rdx, so hold the value first
	b.put(sName, x64.RCX)
	bad := b.label()
	widen(b, sName, sNLen, "aWide", bad)
	// The value may be an empty string ("set it to empty" is a real operation); only too long is bad. The object is already in slot sVal,
	// and the intermediate widen touched rcx, so pass only the slot number here, not a register.
	widen(b, sVal, sVLen, "wPath", bad)

	b.leaCell(x64.RCX, "aWide")
	b.leaCell(x64.RDX, "wPath")
	b.impCall("SetEnvironmentVariableW")
	zeroExtend32(b, sOK)
	b.get(x64.RAX, sOK)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.NE, done)
	b.throwWith(codeEnvAsk, "sEnvAsk")
	a.Mark(done)
	b.epilogue()
	a.Mark(bad)
	b.throwWith(codeEnvAsk, "sEnvAsk")
	b.epilogue()
}

// @env_unset (rcx = name): delete an environment variable, valid for this program only.
// A name that will not fit into wide characters is code 10060, the same fallback as
// @env_set. The value side passes an empty handle: Windows reads "value is an empty handle" as
// "delete this variable". When the system call says failure, GetLastError is asked once more:
// 203 (ERROR_ENVVAR_NOT_FOUND) means the variable was never there and this ends as "nothing
// happened", not an error - the three remove members also do nothing when the thing is missing.
// Any other failure reason (a name containing `=`, for instance) still throws 10060: two places
// in the same group must not answer a bad name in opposite ways.
func envUnset(b *rt) {
	const (
		sName = 0
		sNLen = 1 // number of name bytes
		sOK   = 2
	)
	const errNoEnvVar = 203 // ERROR_ENVVAR_NOT_FOUND
	a := b.a
	b.prologue()
	b.put(sName, x64.RCX)
	bad := b.label()
	widen(b, sName, sNLen, "aWide", bad)
	b.leaCell(x64.RCX, "aWide")
	a.Xor(x64.RDX, x64.RDX)
	b.impCall("SetEnvironmentVariableW")
	zeroExtend32(b, sOK)
	gone := b.label()
	b.get(x64.RAX, sOK)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.NE, gone)
	b.impCall("GetLastError")
	zeroExtend32(b, sOK)
	b.get(x64.RAX, sOK)
	a.CmpImm(x64.RAX, errNoEnvVar)
	notThere := b.label()
	a.Jcc(x64.E, notThere)
	b.throwWith(codeEnvAsk, "sEnvAsk")
	b.epilogue()
	a.Mark(notThere)
	a.Mark(gone)
	b.epilogue()
	a.Mark(bad)
	b.throwWith(codeEnvAsk, "sEnvAsk")
	b.epilogue()
}

// @path_dir (rcx = path): returns rax = the part above (the parent-directory position), or
// empty text when there is none. The start point reuses the same
// segmentBounds as @path_file_name: it backs off trailing separators first, then returns the
// byte where the last segment begins. The upper part is therefore every byte before that
// position, which makes a/b/ give a, /x give /, and x give empty text - all three are landings
// of one algorithm, with no per-shape special case. Separators are recognised byte by byte (/
// and \ are both ASCII), the same reading as @path_join (text in memory IS UTF-8).
func pathDir(b *rt) {
	const (
		dSrc = 0
		dN   = 1
		dHi  = 2
		dSt  = 3
		dCur = 4
	)
	a := b.a
	b.prologue()
	b.put(dSrc, x64.RCX)
	b.get(x64.RAX, dSrc)
	a.MovLoad(x64.RAX, x64.RAX, StrBytes)
	b.put(dN, x64.RAX)
	segmentBounds(b, dSrc, dN, dHi, dSt, dCur)

	// dSt is the start of the last segment, that is, the byte right after a separator. Taking it would include that separator
	// as well; this routine strips trailing separators, so back the length off by one byte. With no separator at all dSt is 0,
	// which must not go to -1 (that would pick up the last byte); keep 0 and return empty text.
	b.get(x64.RAX, dSt)
	a.Test(x64.RAX, x64.RAX)
	noSep := b.label()
	a.Jcc(x64.E, noSep)
	a.AddImm(x64.RAX, -1)
	b.put(dSt, x64.RAX)
	a.Mark(noSep)

	b.get(x64.RCX, dSrc)
	a.Xor(x64.RDX, x64.RDX)
	b.get(x64.R8, dSt)
	b.call("@str_sub") // start 0, length = previous chunk (excluding its trailing separator)
	b.epilogue()
}

// @path_abs (rcx = path): returns rax = 1 when the path starts at a root, 0 otherwise.
// Three spellings count as rooted: one is a Windows drive letter (`C:`),
// two start with a separator (`/a/b`, `\\server\share`). There was no convention to follow -
// this is a newly set rule with one test per case. All
// comparisons are on bytes: the drive colon, the letter and the separators are all ASCII, and a
// UTF-8 lead byte is >= 0x80, so it cannot imitate them.
func pathAbs(b *rt) {
	const (
		pSrc = 0
		pN   = 1
	)
	a := b.a
	b.prologue()
	b.put(pSrc, x64.RCX)
	b.get(x64.RAX, pSrc)
	a.MovLoad(x64.RAX, x64.RAX, StrBytes)
	b.put(pN, x64.RAX)

	yes, no := b.label(), b.label()
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, no) // empty text is not a path from the root
	b.get(x64.RSI, pSrc)
	a.AddImm(x64.RSI, strHead)
	a.MovZX8(x64.RAX, x64.RSI, 0)
	// Byte 0 is a separator: /x or \x
	a.CmpImm(x64.RAX, '/')
	a.Jcc(x64.E, yes)
	a.CmpImm(x64.RAX, '\\')
	a.Jcc(x64.E, yes)
	// Byte 1 is a colon and byte 0 is a letter: the C: side (either case)
	b.get(x64.RAX, pN)
	a.CmpImm(x64.RAX, 2)
	a.Jcc(x64.B, no) // fewer than two bytes: no room for "letter plus colon"
	a.MovZX8(x64.RAX, x64.RSI, 1)
	a.CmpImm(x64.RAX, ':')
	a.Jcc(x64.NE, no)
	a.MovZX8(x64.RAX, x64.RSI, 0)
	a.OrImm(x64.RAX, 0x20) // this combine only lands in a-z when the byte really is a letter
	a.AddImm(x64.RAX, -'a')
	a.CmpImm(x64.RAX, 25)
	a.Jcc(x64.BE, yes)
	a.Mark(no)
	a.Xor(x64.RAX, x64.RAX)
	b.epilogue()
	a.Mark(yes)
	a.MovImm(x64.RAX, 1)
	b.epilogue()
}

// @env_chdir (rcx = path): change the current directory, returning rax = 1 changed / 0 not
// changed. The answer style matches file.ensure_directories: the question is
// "did this get done", and a nonexistent path or a file rather than a directory both answer 0
// without throwing - the OS error code would be meaningless here because the caller's next
// sentence asks whether the path exists (file.exists). SetCurrentDirectoryW returns a BOOL
// (DWORD), so the upper half must be washed before judging success, the same as env_set.
func envChdir(b *rt) {
	const (
		hName = 0
		hLen  = 1 // path byte length, kept only for the "too long is bad" rule
		hOK   = 2
	)
	a := b.a
	b.prologue()
	b.put(hName, x64.RCX)
	bad := b.label()
	widen(b, hName, hLen, "aWide", bad)

	b.leaCell(x64.RCX, "aWide")
	b.impCall("SetCurrentDirectoryW")
	zeroExtend32(b, hOK)
	b.get(x64.RAX, hOK)
	a.Test(x64.RAX, x64.RAX)
	done := b.label()
	a.Jcc(x64.NE, done)
	a.Xor(x64.RAX, x64.RAX)
	b.epilogue()
	a.Mark(done)
	a.MovImm(x64.RAX, 1)
	b.epilogue()
	// Path too long to widen: this reports the same answer as the file group (the code 10051 sentence),
	// not "cannot convert" - nothing was asked of the OS side, since it could not be placed there at all.
	a.Mark(bad)
	b.throwWith(codeBadPath, "sBadPath")
	b.epilogue()
}

// @tz_offset(): returns rax = how many minutes local time is ahead of UTC.
// GetTimeZoneInformation's Bias field records "local = UTC minus N minutes", so the sign
// is flipped on the way out and UTC+8 answers 480. When the daylight rung is answered,
// DaylightBias is added too so daylight saving comes along; unknown (this machine has no time
// zone set) leaves only Bias, still returned with the sign flipped. The structure needs 172
// bytes, more than frame slots can hold, so a temporary block is taken from the heap and
// returned after the question - the same approach as the doubling intermediate text in str_pad
// (the block goes back on the free chain and the next round takes it straight back). If
// the operating system answers FAILED, 0 is returned: no time zone
// information means no offset, and nothing is thrown.
func tzOffset(b *rt) {
	const (
		tBuf  = 0 // scratch area (TIME_ZONE_INFORMATION is 172 bytes, rounded up to a multiple of 8)
		tKind = 1 // the variant the OS answered with
	)
	a := b.a
	b.prologue()
	a.MovImm(x64.RCX, 184)
	a.MovImm(x64.RDX, 0)
	b.call("@alloc")
	b.put(tBuf, x64.RAX)

	b.get(x64.RCX, tBuf)
	b.impCall("GetTimeZoneInformation")
	zeroExtend32(b, tKind) // the return is a DWORD: treat it as unsigned to recognise the FAILED value

	// Bias is slot 0 of the struct and is signed 32-bit: after loading, sign-extend to 64 bits (shift left 32, arithmetic shift right 32)
	b.get(x64.RAX, tBuf)
	a.MovZX32(x64.RDX, x64.RAX, 0)
	a.ShlImm(x64.RDX, 32)
	a.SarImm(x64.RDX, 32)

	// for the daylight answer also add DaylightBias at slot 168; standard and unknown keep only Bias
	b.get(x64.RAX, tKind)
	a.CmpImm(x64.RAX, 2)
	notDay := b.label()
	a.Jcc(x64.NE, notDay)
	b.get(x64.RCX, tBuf)
	a.MovZX32(x64.R8, x64.RCX, 168)
	a.ShlImm(x64.R8, 32)
	a.SarImm(x64.R8, 32)
	a.Add(x64.RDX, x64.R8)
	a.Mark(notDay)

	b.get(x64.RCX, tBuf)
	b.call("@free") // query is done, nothing in this slot needs keeping

	// FAILED (0xFFFFFFFF): with no time-zone information treat the offset as absent and return 0, without throwing
	b.get(x64.RAX, tKind)
	a.MovImm(x64.RCX, int64(0xFFFFFFFF))
	a.Cmp(x64.RAX, x64.RCX)
	failed := b.label()
	a.Jcc(x64.E, failed)
	a.Mov(x64.RAX, x64.RDX)
	a.Neg(x64.RAX) // local = UTC minus Bias minutes, so negating it gives "how many minutes local is ahead"
	b.epilogue()

	a.Mark(failed)
	a.Xor(x64.RAX, x64.RAX)
	b.epilogue()
}

// @env_cwd(): returns rax = the directory this program is running in. The same
// two-step as env_get: first ask with an empty buffer how many wide characters are needed
// (including the terminating zero), then allocate that much and read for real.
func envCwd(b *rt) {
	const (
		cNeed = 0
		cBuf  = 1
		cGot  = 2
	)
	a := b.a
	b.prologue()
	a.Xor(x64.RCX, x64.RCX)
	a.Xor(x64.RDX, x64.RDX)
	b.impCall("GetCurrentDirectoryW")
	zeroExtend32(b, cNeed)
	b.get(x64.RAX, cNeed)
	a.Test(x64.RAX, x64.RAX)
	miss := b.label()
	a.Jcc(x64.E, miss)

	b.get(x64.RCX, cNeed)
	a.ShlImm(x64.RCX, 1)
	a.MovImm(x64.RDX, 0)
	b.call("@alloc")
	b.put(cBuf, x64.RAX)

	b.get(x64.RCX, cNeed)
	b.get(x64.RDX, cBuf)
	b.impCall("GetCurrentDirectoryW")
	zeroExtend32(b, cGot)

	wideToText(b, cBuf, cGot)
	b.epilogue()

	a.Mark(miss)
	b.throwWith(codeEnvAsk, "sEnvAsk")
	b.epilogue()
}

// @sleep (rcx = milliseconds): yield the current time slice's worth of wait. A negative is
// zeroed before handing to Sleep: that parameter is a four-byte unsigned number and a negative
// passed over becomes four billion milliseconds. 0 is still passed - "wait 0 ms" is precisely
// "yield this time slice", and that is the system's definition.
func sleepMs(b *rt) {
	a := b.a
	b.prologue()
	a.Test(x64.RCX, x64.RCX)
	negative := b.label()
	a.Jcc(x64.S, negative)
	b.impCall("Sleep")
	b.epilogue()
	a.Mark(negative)
	a.Xor(x64.RCX, x64.RCX)
	b.impCall("Sleep")
	b.epilogue()
}
