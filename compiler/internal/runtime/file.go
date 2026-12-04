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

// file.go holds the routines that touch the operating system: translate a path into the
// local spelling, read a whole file (as text, as bytes), and wait for one line of input. The
// product depends only on kernel32, so wide-character translation uses the
// MultiByteToWideChar/WideCharToMultiByte pair - also in kernel32; `CreateFileW` takes UTF-16
// while nef text is always UTF-8, so something must convert in between. The fifth and
// later arguments fall back into this frame at [rbp-0xE0] and onwards, one position at a time,
// the same table as @write.
package runtime

import "neflang.org/nf/internal/x64"

// The constants and flags the system calls need, all written directly into the
// instructions.
const (
	cpUTF8        = 65001
	genericRead   = int64(0x80000000)
	shareAll      = 7 // read, write, and delete all allow sharing: reading a file should not lock out other users
	openExisting  = 3
	attrNormal    = 0x80
	stdInHandle   = -10
	invalidHandle = -1
	wideCap       = 4096 // the buffer holds 4096 wide characters
	lineCap       = 65536

	codeNoFile  = 10041
	codeNotUTF8 = 10044
	codeBadPath = 10051
)

// The static data of the text-and-file branch: only the standard-input handle is left. The
// four buffers - path, wide characters and the two line buffers - now sit in each thread's own
// state block (see stateCells). The line buffer is fronted by a placeholder 16-byte header so
// that @read_line, once a line is complete, can call @str_sub to build the object directly
// instead of writing the copy again.
func fileData(put func(name string, bs []byte)) {
	put("hstdin", make([]byte, 8))
}

// @to_wide (rcx = text object, rdx = address of a pointer cell): converts UTF-8 into wide
// characters in the heap block behind that cell, appends a zero, and returns rax = how many
// wide characters; 0 means it could not be converted. The cell is grown before the system call,
// so an arbitrarily long path or argument no longer stops at wideCap. Callers that need the
// buffer itself use leaCell(name), which now reads the pointer out of the same cell.
func toWide(b *rt) {
	const (
		xCell = 0 // address of the pointer cell, then the grown block itself
		xText = 1
		xLen  = 2
		xDst  = 3
	)
	a := b.a
	b.prologue()
	b.put(xCell, x64.RDX)
	b.put(xText, x64.RCX)
	a.MovLoad(x64.R9, x64.RCX, 0) // byte count
	b.put(xLen, x64.R9)
	a.Mov(x64.RDX, x64.R9) // required bytes are based on the text length, not the cell address
	// Worst case is two UTF-16 code units per UTF-8 byte (a four-byte UTF-8 sequence becomes
	// a surrogate pair), plus two bytes for the terminator and a 4 KiB-wide-character spare
	// for callers that append a separator and a file name after the conversion.
	a.ShlImm(x64.RDX, 2)
	a.AddImm(x64.RDX, 2+8192)
	b.get(x64.RCX, xCell)
	b.call("@buf_ensure")
	b.put(xDst, x64.RAX)

	b.get(x64.RCX, xText)
	a.LeaMem(x64.R8, x64.RCX, strHead)
	b.get(x64.R9, xLen)
	a.MovImm(x64.RCX, cpUTF8)
	a.Xor(x64.RDX, x64.RDX)
	b.get(x64.R10, xDst)
	a.MovStore(x64.RBP, arg5, x64.R10)
	a.MovLoad(x64.R10, x64.R10, -8) // capacity recorded by @buf_ensure just before the data
	a.ShrImm(x64.R10, 1)
	a.MovStore(x64.RBP, arg6, x64.R10)
	b.impCall("MultiByteToWideChar")
	// Windows caps a path or command line at 32767 wide characters including the terminator.
	// Returning 0 makes every caller report the path as unusable (10051 / this group's code)
	// instead of handing the system a string it silently rejects.
	a.CmpImm(x64.RAX, 32767)
	tooLong := b.label()
	a.Jcc(x64.AE, tooLong)
	// The trailing 0: a wide character is two bytes, written one at a time to avoid crossing the buffer bound
	b.get(x64.RDI, xDst)
	a.ShlImm(x64.RAX, 1)
	a.Add(x64.RDI, x64.RAX)
	a.Xor(x64.RDX, x64.RDX)
	a.MovStore8(x64.RDI, 0, x64.RDX)
	a.MovStore8(x64.RDI, 1, x64.RDX)
	b.epilogue()

	a.Mark(tooLong)
	a.Xor(x64.RAX, x64.RAX)
	b.epilogue()
}

// @count_runes (rcx = byte address, rdx = byte count): returns rax = how many code points.
// One rule only: anything that is not a continuation byte (`(b & 0xC0) != 0x80`) starts a code
// point.
func countRunes(b *rt) {
	a := b.a
	b.prologue()
	a.Mov(x64.RSI, x64.RCX)
	a.Mov(x64.R9, x64.RDX)
	a.MovImm(x64.R8, leadMask)
	a.MovImm(x64.R10, contByte)
	a.Xor(x64.R11, x64.R11)
	top := b.label()
	done := b.label()
	skip := b.label()
	a.Mark(top)
	a.Test(x64.R9, x64.R9)
	a.Jcc(x64.E, done)
	a.MovZX8(x64.RAX, x64.RSI, 0)
	a.And(x64.RAX, x64.R8)
	a.Cmp(x64.RAX, x64.R10)
	a.Jcc(x64.E, skip)
	a.AddImm(x64.R11, 1)
	a.Mark(skip)
	a.AddImm(x64.RSI, 1)
	a.AddImm(x64.R9, -1)
	a.Jmp(top)
	a.Mark(done)
	a.Mov(x64.RAX, x64.R11)
	b.epilogue()
}

// @utf8_ok (rcx = byte address, rdx = byte count): returns rax = 1 for valid UTF-8, 0 for
// not. file.read must throw code 10044 on an invalid byte, so this checks by the
// Unicode rules rather than loosely: no overlong two-byte forms (0xC0/0xC1), no surrogate range
// (in three bytes, an 0xED may only be followed by 0x80-0x9F), nothing above U+10FFFF (in four
// bytes, 0xF4 may only be followed by 0x80-0x8F), and no missing continuation bytes at the end.
func utf8Ok(b *rt) {
	a := b.a
	b.prologue()
	a.Mov(x64.RSI, x64.RCX) // cursor
	a.Mov(x64.R10, x64.RDX) // bytes remaining
	a.MovImm(x64.R11, 1)    // 1 while the whole sequence is valid
	a.MovImm(x64.R8, leadMask)
	a.MovImm(x64.R9, contByte)
	top := b.label()
	done := b.label()
	bad := b.label()
	ascii := b.label()
	two := b.label()
	three := b.label()
	four := b.label()
	n1 := b.label()
	n2 := b.label()
	n3 := b.label()
	up4 := b.label()
	a.Mark(top)
	a.Test(x64.R10, x64.R10)
	a.Jcc(x64.E, done)
	a.MovZX8(x64.RAX, x64.RSI, 0)
	a.CmpImm(x64.RAX, 0x80)
	a.Jcc(x64.B, ascii)
	a.Mov(x64.RDI, x64.RAX) // keep the lead byte; needed below for the lower bound
	a.CmpImm(x64.RAX, 0xC2)
	a.Jcc(x64.B, bad) // a continuation byte, or an overlong form such as 0xC0/0xC1
	a.CmpImm(x64.RAX, 0xE0)
	a.Jcc(x64.B, two)
	a.CmpImm(x64.RAX, 0xF0)
	a.Jcc(x64.B, three)
	a.CmpImm(x64.RAX, 0xF5)
	a.Jcc(x64.B, four)
	a.Jmp(bad)

	// One ASCII byte: advance one position
	a.Mark(ascii)
	a.AddImm(x64.RSI, 1)
	a.AddImm(x64.R10, -1)
	a.Jmp(top)

	// Two bytes: the second must be a continuation byte
	a.Mark(two)
	a.CmpImm(x64.R10, 2)
	a.Jcc(x64.B, bad)
	a.MovZX8(x64.RAX, x64.RSI, 1)
	a.And(x64.RAX, x64.R8)
	a.Cmp(x64.RAX, x64.R9)
	a.Jcc(x64.NE, bad)
	a.AddImm(x64.RSI, 2)
	a.AddImm(x64.R10, -2)
	a.Jmp(top)

	// Three bytes: the bounds of the first continuation byte depend on the lead byte (0xE0 and 0xED each shift one end), the second is checked normally
	a.Mark(three)
	a.CmpImm(x64.R10, 3)
	a.Jcc(x64.B, bad)
	a.MovImm(x64.RAX, 0x80)
	a.MovImm(x64.RDX, 0xBF) // normal upper bound; the 0xED/0xF4 branch lowers it further
	a.CmpImm(x64.RDI, 0xE0)
	a.Jcc(x64.NE, n1)
	a.MovImm(x64.RAX, 0xA0)
	a.Mark(n1)
	a.CmpImm(x64.RDI, 0xED)
	a.Jcc(x64.NE, n2)
	a.MovImm(x64.RDX, 0x9F)
	a.Mark(n2)
	a.MovZX8(x64.RCX, x64.RSI, 1)
	a.Cmp(x64.RCX, x64.RAX)
	a.Jcc(x64.B, bad)
	a.Cmp(x64.RCX, x64.RDX)
	a.Jcc(x64.A, bad)
	a.MovZX8(x64.RCX, x64.RSI, 2)
	a.And(x64.RCX, x64.R8)
	a.Cmp(x64.RCX, x64.R9)
	a.Jcc(x64.NE, bad)
	a.AddImm(x64.RSI, 3)
	a.AddImm(x64.R10, -3)
	a.Jmp(top)

	// Four bytes: raise the lower bound for 0xF0, lower the upper bound for 0xF4, check the last two normally
	a.Mark(four)
	a.CmpImm(x64.R10, 4)
	a.Jcc(x64.B, bad)
	a.MovImm(x64.RAX, 0x80)
	a.MovImm(x64.RDX, 0xBF) // normal upper bound; the 0xED/0xF4 branch lowers it further
	a.CmpImm(x64.RDI, 0xF0)
	a.Jcc(x64.NE, n3)
	a.MovImm(x64.RAX, 0x90)
	a.Mark(n3)
	a.CmpImm(x64.RDI, 0xF4)
	a.Jcc(x64.NE, up4)
	a.MovImm(x64.RDX, 0x8F)
	a.Mark(up4)
	a.MovZX8(x64.RCX, x64.RSI, 1)
	a.Cmp(x64.RCX, x64.RAX)
	a.Jcc(x64.B, bad)
	a.Cmp(x64.RCX, x64.RDX)
	a.Jcc(x64.A, bad)
	a.MovZX8(x64.RCX, x64.RSI, 2)
	a.And(x64.RCX, x64.R8)
	a.Cmp(x64.RCX, x64.R9)
	a.Jcc(x64.NE, bad)
	a.MovZX8(x64.RCX, x64.RSI, 3)
	a.And(x64.RCX, x64.R8)
	a.Cmp(x64.RCX, x64.R9)
	a.Jcc(x64.NE, bad)
	a.AddImm(x64.RSI, 4)
	a.AddImm(x64.R10, -4)
	a.Jmp(top)

	a.Mark(bad)
	a.Xor(x64.R11, x64.R11)
	a.Mark(done)
	a.Mov(x64.RAX, x64.R11)
	b.epilogue()
}

// @file_read (rcx = path text): reads the whole file and returns rax = its content as a
// text object. Not opening and reading short are both code 10041; after reading, UTF-8 is
// validated and an illegal encoding is code 10044. One read takes everything:
// allocate the file's size, and if the read comes up short report it there and then rather than
// handing the program a truncated body.
func fileRead(b *rt) {
	const (
		xHandle = 0
		xSize   = 1
		xGot    = 2
		xObj    = 3
	)
	a := b.a
	b.prologue()
	b.put(4, x64.RCX)
	// Failures after the open also reach this exit; set the block still awaiting return to a null handle first.
	a.Xor(x64.RAX, x64.RAX)
	b.put(xObj, x64.RAX)
	b.storageCell(x64.RDX, "wPath")
	b.get(x64.RCX, 4)
	b.call("@to_wide")
	a.Test(x64.RAX, x64.RAX)
	badPath := b.label()
	a.Jcc(x64.E, badPath)

	// CreateFileW(path, read-only, full sharing, no security attributes, open existing only, normal attributes, no template)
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
	noFile := b.label()
	a.Jcc(x64.E, noFile)
	openFail := b.label()
	tooBig := b.label()
	b.put(xHandle, x64.RAX)

	// GetFileSizeEx(handle, &destination) must return true: the destination is undefined on
	// failure, and reading it as a size would allocate and read a garbage length.
	b.get(x64.RCX, xHandle)
	a.LeaMem(x64.RDX, x64.RBP, -8*(xSize+1))
	b.impCall("GetFileSizeEx")
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, openFail)

	// Refuse a file whose block the header size field cannot record before allocating. @alloc
	// would throw 10091 here anyway, but this exit still holds an open handle and must close it.
	b.get(x64.RAX, xSize)
	// @alloc rounds the data size up to 8, so leave that margin as well.
	a.MovImm(x64.R8, headerDataMax-strHead-8)
	a.Cmp(x64.RAX, x64.R8)
	a.Jcc(x64.A, tooBig)

	// object = 16-byte header + whole content, tagged as text
	a.AddImm(x64.RAX, strHead)
	a.Mov(x64.RCX, x64.RAX)
	a.MovImm(x64.RDX, tagStringRC)
	b.call("@alloc")
	b.put(xObj, x64.RAX)

	// ReadFile(handle, content start, bytes requested, &bytes read, non-overlapped): one call to the end.
	// "bytes read" is a DWORD and must be loaded as four bytes - the upper half would be stale stack data,
	// zero by accident in the standalone build but residual host data when run in memory from the host.
	b.get(x64.RCX, xHandle)
	b.get(x64.RDX, xObj)
	a.AddImm(x64.RDX, strHead)
	b.get(x64.R8, xSize)
	a.LeaMem(x64.R9, x64.RBP, -8*(xGot+1))
	a.Xor(x64.RAX, x64.RAX)
	a.MovStore(x64.RBP, arg5, x64.RAX)
	b.impCall("ReadFile")
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, openFail)
	a.MovZX32(x64.RAX, x64.RBP, -8*(xGot+1))
	b.get(x64.RDX, xSize)
	a.Cmp(x64.RAX, x64.RDX)
	a.Jcc(x64.NE, openFail)

	b.get(x64.RCX, xHandle)
	b.impCall("CloseHandle")

	// Validate the encoding
	b.get(x64.RCX, xObj)
	a.AddImm(x64.RCX, strHead)
	b.get(x64.RDX, xSize)
	b.call("@utf8_ok")
	a.Test(x64.RAX, x64.RAX)
	notUTF := b.label()
	a.Jcc(x64.E, notUTF)

	// Drop a leading BOM (U+FEFF): shift the whole run three bytes forward and reduce the length accordingly.
	// Only act when it really starts with EF BB BF; missing any of the three bytes does not count.
	b.get(x64.RDX, xSize)
	a.CmpImm(x64.RDX, 3)
	noBOM := b.label()
	a.Jcc(x64.B, noBOM)
	b.get(x64.RSI, xObj)
	a.AddImm(x64.RSI, strHead)
	a.MovZX8(x64.RAX, x64.RSI, 0)
	a.CmpImm(x64.RAX, 0xEF)
	a.Jcc(x64.NE, noBOM)
	a.MovZX8(x64.RAX, x64.RSI, 1)
	a.CmpImm(x64.RAX, 0xBB)
	a.Jcc(x64.NE, noBOM)
	a.MovZX8(x64.RAX, x64.RSI, 2)
	a.CmpImm(x64.RAX, 0xBF)
	a.Jcc(x64.NE, noBOM)
	a.Mov(x64.R10, x64.RSI) // read position = start + 3
	a.AddImm(x64.R10, 3)
	a.Mov(x64.R11, x64.RDX)
	a.AddImm(x64.R11, -3) // bytes still to move
	bom := b.label()
	bomd := b.label()
	a.Mark(bom)
	a.Test(x64.R11, x64.R11)
	a.Jcc(x64.E, bomd)
	a.MovZX8(x64.RAX, x64.R10, 0)
	a.MovStore8(x64.RSI, 0, x64.RAX)
	a.AddImm(x64.RSI, 1)
	a.AddImm(x64.R10, 1)
	a.AddImm(x64.R11, -1)
	a.Jmp(bom)
	a.Mark(bomd)
	b.get(x64.RAX, xSize)
	a.AddImm(x64.RAX, -3)
	b.put(xSize, x64.RAX)
	a.Mark(noBOM)

	// first two slots: byte count and code-point count
	b.get(x64.RDI, xObj)
	b.get(x64.RAX, xSize)
	a.MovStore(x64.RDI, 0, x64.RAX)
	b.get(x64.RCX, xObj)
	a.AddImm(x64.RCX, strHead)
	b.get(x64.RDX, xSize)
	b.call("@count_runes")
	b.get(x64.RDI, xObj)
	a.MovStore(x64.RDI, 8, x64.RAX)
	b.get(x64.RAX, xObj)
	b.epilogue()

	a.Mark(tooBig)
	// The size is past what a block header can record: close the handle before the same
	// out-of-memory code @alloc would have thrown.
	b.get(x64.RCX, xHandle)
	b.impCall("CloseHandle")
	b.get(x64.RCX, xObj)
	b.call("@free")
	b.throwWith(codeNoRoom, "sOOM")

	a.Mark(openFail)
	// Reached only after the handle is open: both the system handle and the block already allocated must be returned on this path.
	b.get(x64.RCX, xHandle)
	b.impCall("CloseHandle")
	b.get(x64.RCX, xObj)
	b.call("@free")
	a.Jmp(noFile)
	a.Mark(noFile)
	b.throwWith(codeNoFile, "sNoFile")
	a.Mark(badPath)
	b.throwWith(codeBadPath, "sBadPath")
	a.Mark(notUTF)
	b.throwWith(codeNotUTF8, "sNotUTF8")
}

// @file_read_bytes (rcx = path text): reads the whole file as bytes and returns rax =
// `bytes`. The only difference from @file_read is the last step: no encoding check, no BOM
// stripped, no code point count - the bytes are returned as they are, so reading binary
// (including the product itself) cannot hit code 10044, while not opening and reading short
// still give the 10041 sentence. An empty file returns an empty block; no separate code.
// This routine previously returned `list<byte>`: bytes were read
// into a data block first, then each position was widened to 8 bytes from the end backwards
// (a container slot is always 8 bytes). With `bytes`, the body is one byte per position laid
// out contiguously and ReadFile reads straight into that part of the block with no copy at
// all - reading the 5,607,424-byte file went from 98,205,840 accumulated bytes down to the
// 5,607,456 band. The short-read path now returns this
// block to the heap before throwing: the block was made by this routine, and after the throw
// nobody holds it.
func fileReadBytes(b *rt) {
	const (
		xPath   = 0 // the text for the path
		xHandle = 1
		xSize   = 2 // file size in bytes
		xGot    = 3 // the "bytes read" value returned by ReadFile
		xObj    = 4 // the bytes block built
	)
	var (
		badPath = b.label()
		noFile  = b.label()
		noRead  = b.label()
		tooBig  = b.label()
	)
	a := b.a
	b.prologue()
	b.put(xPath, x64.RCX)
	// Failures after opening also go to noRead, where the block to return is first set to a null handle.
	a.Xor(x64.RAX, x64.RAX)
	b.put(xObj, x64.RAX)
	b.storageCell(x64.RDX, "wPath")
	b.get(x64.RCX, xPath)
	b.call("@to_wide")
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, badPath)

	// CreateFileW(path, read-only, full sharing, no security attributes, open existing only, normal attributes, no template)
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
	a.LeaMem(x64.RDX, x64.RBP, -8*(xSize+1))
	b.impCall("GetFileSizeEx")
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, noRead)

	// @bytes_new asks for size + bytesHead; refuse a size the header cannot record while the
	// handle is still in hand, and close it before throwing 10091.
	b.get(x64.RAX, xSize)
	// @bytes_new adds its header and @alloc rounds the data size up to 8; leave both margins.
	a.MovImm(x64.R8, headerDataMax-bytesHead-8)
	a.Cmp(x64.RAX, x64.R8)
	a.Jcc(x64.A, tooBig)

	// One block exactly fits the file's bytes: @bytes_new sets the "byte count" position, and the body follows it.
	b.get(x64.RCX, xSize)
	b.call("@bytes_new")
	b.put(xObj, x64.RAX)

	b.get(x64.RAX, xSize)
	a.Test(x64.RAX, x64.RAX)
	noBytes := b.label()
	a.Jcc(x64.E, noBytes)

	// ReadFile(handle, body start, bytes requested, &bytes read, non-overlapped): one call to the end; a short read is an error.
	b.get(x64.RCX, xHandle)
	b.get(x64.RDX, xObj)
	a.AddImm(x64.RDX, BytesBody)
	b.get(x64.R8, xSize)
	a.LeaMem(x64.R9, x64.RBP, -8*(xGot+1))
	a.Xor(x64.RAX, x64.RAX)
	a.MovStore(x64.RBP, arg5, x64.RAX)
	b.impCall("ReadFile")
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, noRead)
	a.MovZX32(x64.RAX, x64.RBP, -8*(xGot+1))
	b.get(x64.RDX, xSize)
	a.Cmp(x64.RAX, x64.RDX)
	a.Jcc(x64.NE, noRead)

	a.Mark(noBytes)
	b.get(x64.RCX, xHandle)
	b.impCall("CloseHandle")
	b.get(x64.RAX, xObj)
	b.epilogue()

	a.Mark(tooBig)
	b.get(x64.RCX, xHandle)
	b.impCall("CloseHandle")
	b.get(x64.RCX, xObj)
	b.call("@free")
	b.throwWith(codeNoRoom, "sOOM")

	a.Mark(noRead)
	// The handle is already open: whichever branch fails, both the system handle and the block built here are returned here.
	b.get(x64.RCX, xHandle)
	b.impCall("CloseHandle")
	b.get(x64.RCX, xObj)
	b.call("@free") // this block was allocated here; once thrown nobody holds it
	a.Mark(noFile)
	b.throwWith(codeNoFile, "sNoFile")
	a.Mark(badPath)
	b.throwWith(codeBadPath, "sBadPath")
}

// @read_line(): waits for one line and returns rax = a text object (without the line
// ending). Input is read in 4 KiB chunks and scanned for a newline; bytes after the newline
// wait in rdPending for the next call. Reading one byte at a time made a redirected file or a
// pipe one system call per byte, and the line buffer grew by one byte per read, so a 100 KB
// line took seconds. When there is nothing further to read and not one byte was received, it
// returns null; an empty line returns a zero-length text instead, so the two are distinct.
// The line buffer grows on demand (doubling), so a line is not cut at lineCap.
func readLine(b *rt) {
	const (
		xN        = 0
		xGot      = 1
		xScan     = 2
		xK        = 3
		xRest     = 4
		xI        = 5
		xOut      = 6
		readChunk = 4096
	)
	a := b.a
	b.prologue()
	a.Xor(x64.RAX, x64.RAX)
	b.put(xN, x64.RAX)
	b.put(xScan, x64.RAX)
	// Bytes left over from the previous chunk are already at the front of rdBuf.
	b.loadCell(x64.RAX, "rdPending")
	b.put(xN, x64.RAX)
	a.Xor(x64.RDX, x64.RDX)
	b.storeCell(x64.RDX, "rdPending")

	// fetch and cache the standard input handle once
	b.loadCell(x64.RAX, "hstdin")
	have := b.label()
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.NE, have)
	a.MovImm(x64.RCX, stdInHandle)
	b.impCall("GetStdHandle")
	b.storeCell(x64.RAX, "hstdin")
	a.Mark(have)

	top := b.label()
	scan := b.label()
	found := b.label()
	scanDone := b.label()
	move := b.label()
	moveDone := b.label()
	eof := b.label()
	finish := b.label()
	retBuild := b.label()
	ret := b.label()
	a.Mark(top)
	// Scan what the buffer already holds (the leftovers of the previous chunk, or bytes
	// appended by an earlier round of this call).
	b.get(x64.RDX, xScan)
	b.get(x64.RCX, xN)
	a.Mark(scan)
	a.Cmp(x64.RDX, x64.RCX)
	a.Jcc(x64.AE, scanDone)
	b.leaCell(x64.RAX, "rdBuf")
	a.AddImm(x64.RAX, strHead)
	a.Add(x64.RAX, x64.RDX)
	a.MovZX8(x64.R8, x64.RAX, 0)
	a.CmpImm(x64.R8, '\n')
	a.Jcc(x64.E, found)
	a.AddImm(x64.RDX, 1)
	a.Jmp(scan)

	a.Mark(found)
	b.put(xK, x64.RDX)
	// Line length is k, minus one when a carriage return sits before the newline.
	b.put(xRest, x64.RDX)
	noCR := b.label()
	a.Test(x64.RDX, x64.RDX)
	a.Jcc(x64.E, noCR)
	b.leaCell(x64.RCX, "rdBuf")
	a.AddImm(x64.RCX, strHead)
	a.Add(x64.RCX, x64.RDX)
	a.AddImm(x64.RCX, -1)
	a.MovZX8(x64.R8, x64.RCX, 0)
	a.CmpImm(x64.R8, '\r')
	a.Jcc(x64.NE, noCR)
	b.get(x64.RAX, xRest)
	a.AddImm(x64.RAX, -1)
	b.put(xRest, x64.RAX)
	a.Mark(noCR)
	// Build the line before moving the leftover down: the move overwrites the front of rdBuf.
	b.leaCell(x64.RCX, "rdBuf")
	a.Xor(x64.RDX, x64.RDX)
	b.get(x64.R8, xRest)
	b.call("@str_sub")
	b.put(xOut, x64.RAX)
	// Keep everything after the newline for the next call. The destination starts at 0,
	// so a forward copy cannot overwrite a byte it has not read yet.
	b.get(x64.RDX, xK)
	b.get(x64.RAX, xN)
	a.Sub(x64.RAX, x64.RDX)
	a.AddImm(x64.RAX, -1)
	b.put(xRest, x64.RAX)
	b.storeCell(x64.RAX, "rdPending")
	a.Xor(x64.RCX, x64.RCX)
	b.put(xI, x64.RCX)
	a.Mark(move)
	b.get(x64.RCX, xI)
	b.get(x64.RDX, xRest)
	a.Cmp(x64.RCX, x64.RDX)
	a.Jcc(x64.AE, moveDone)
	b.leaCell(x64.RAX, "rdBuf")
	a.AddImm(x64.RAX, strHead)
	b.get(x64.RDX, xK)
	a.Add(x64.RDX, x64.RCX)
	a.AddImm(x64.RDX, 1)
	a.Add(x64.RAX, x64.RDX)
	a.MovLoad8(x64.R8, x64.RAX, 0)
	b.leaCell(x64.RDX, "rdBuf")
	a.AddImm(x64.RDX, strHead)
	a.Add(x64.RDX, x64.RCX)
	a.MovStore8(x64.RDX, 0, x64.R8)
	a.AddImm(x64.RCX, 1)
	b.put(xI, x64.RCX)
	a.Jmp(move)
	a.Mark(moveDone)
	b.get(x64.RAX, xOut)
	a.Jmp(ret)

	a.Mark(scanDone)
	b.put(xScan, x64.RCX) // no newline in what we have; append after it
	// Make room for one more chunk. Capacity is the eight bytes in front of the data;
	// doubling keeps a long line linear instead of one reallocation per byte.
	b.get(x64.RDX, xN)
	a.AddImm(x64.RDX, readChunk)
	b.leaCell(x64.RAX, "rdBuf")
	enough := b.label()
	grow := b.label()
	req := b.label()
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, grow)
	a.MovLoad(x64.RCX, x64.RAX, -8)
	a.Cmp(x64.RCX, x64.RDX)
	a.Jcc(x64.AE, enough)
	a.Mov(x64.R8, x64.RCX)
	a.Add(x64.R8, x64.R8)
	a.Cmp(x64.R8, x64.RDX)
	a.Jcc(x64.AE, req)
	a.Mov(x64.R8, x64.RDX)
	a.Mark(req)
	a.Mov(x64.RDX, x64.R8)
	a.Mark(grow)
	b.storageCell(x64.RCX, "rdBuf")
	b.call("@buf_ensure")
	a.Mark(enough)

	b.leaCell(x64.RCX, "hstdin")
	a.MovLoad(x64.RCX, x64.RCX, 0)
	b.leaCell(x64.RDX, "rdBuf")
	a.AddImm(x64.RDX, strHead)
	b.get(x64.R8, xN)
	a.Add(x64.RDX, x64.R8)
	a.MovImm(x64.R8, readChunk)
	a.LeaMem(x64.R9, x64.RBP, -8*(xGot+1))
	a.Xor(x64.RAX, x64.RAX)
	a.MovStore(x64.RBP, arg5, x64.RAX)
	b.impCall("ReadFile")
	a.MovZX32(x64.RAX, x64.RBP, -8*(xGot+1)) // bytes read: DWORD, the other half is stale stack data
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, eof)
	b.get(x64.RCX, xN)
	a.Add(x64.RCX, x64.RAX)
	b.put(xN, x64.RCX)
	a.Jmp(top)

	a.Mark(eof)
	// Nothing more to read. A partial line (no newline at the end) is still a line;
	// no bytes at all means the input ended, which is null and not an empty line.
	b.get(x64.RAX, xN)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.NE, finish)
	a.Xor(x64.RAX, x64.RAX)
	a.Jmp(ret)

	a.Mark(finish)
	// Drop a carriage return before the newline (or before the end of the input).
	b.get(x64.RAX, xN)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, retBuild)
	b.leaCell(x64.RCX, "rdBuf")
	a.AddImm(x64.RCX, strHead)
	a.Add(x64.RCX, x64.RAX)
	a.AddImm(x64.RCX, -1)
	a.MovZX8(x64.RDX, x64.RCX, 0)
	a.CmpImm(x64.RDX, '\r')
	a.Jcc(x64.NE, retBuild)
	b.get(x64.RAX, xN)
	a.AddImm(x64.RAX, -1)
	b.put(xN, x64.RAX)
	a.Mark(retBuild)
	b.leaCell(x64.RCX, "rdBuf")
	a.Xor(x64.RDX, x64.RDX)
	b.get(x64.R8, xN)
	b.call("@str_sub")
	a.Mark(ret)
	b.epilogue()
}

// @args(): returns rax = list<string>, the script's own name not counted. Splitting
// follows the Windows rules: two backslashes yield one backslash and a quote right after still
// only opens or closes quoting; an odd run of backslashes followed by a quote yields a LITERAL
// quote and that quote does not toggle. A space separates only outside quotes. The wide
// characters are cleaned into aWide by those rules first, then the whole run is handed to
// WideCharToMultiByte for UTF-8 - backslash and quote handling happens on wide characters and
// translation is left to the system, so the two do not tangle.
func args(b *rt) {
	const (
		xOut   = 0  // list handle
		xP     = 1  // main cursor: where the previous token ended
		xQ     = 2  // cursor for the current token
		xWL    = 3  // how many wide characters were produced
		xQuo   = 4  // inside quotes?
		xN     = 5  // count of consecutive backslashes
		xK     = 6  // how many more to add
		xSeen  = 7  // have we seen the first token? that one is the script name itself and does not enter args
		xChar  = 8  // the wide character across @buf_ensure
		xCell  = 9  // the grown scratch block across @buf_ensure
		xQuery = 10 // queried UTF-8 byte count
		xBytes = 11 // bytes actually converted
	)
	a := b.a
	b.prologue()
	a.MovImm(x64.RCX, 0)
	a.MovImm(x64.RDX, tagString) // a text list: tagString also selects content comparison for its elements
	b.call("@list_new")
	b.put(xOut, x64.RAX)
	// When run directly in memory the host has already placed the arguments as wide characters in the cmdW slot:
	// that is "this program's command line"; the real machine command line carries `run file.nf` and must not be used.
	b.loadCell(x64.RAX, "cmdW")
	a.Test(x64.RAX, x64.RAX)
	fromHost := b.label()
	a.Jcc(x64.NE, fromHost)
	b.impCall("GetCommandLineW")
	a.Mark(fromHost)
	b.put(xP, x64.RAX)
	a.MovImm(x64.RAX, 0)
	b.put(xSeen, x64.RAX)

	// putWide appends the wide character in R8 to aWide, growing the heap block first. The
	// old fixed buffer had no bounds check here and a long command line wrote past its end.
	putWide := func() {
		b.put(xChar, x64.R8)
		b.get(x64.RAX, xWL)
		a.ShlImm(x64.RAX, 1)
		a.AddImm(x64.RAX, 2)
		b.storageCell(x64.RCX, "aWide")
		a.Mov(x64.RDX, x64.RAX)
		b.call("@buf_ensure")
		b.put(xCell, x64.RAX)
		b.get(x64.RDI, xWL)
		a.ShlImm(x64.RDI, 1)
		b.get(x64.RAX, xCell)
		a.Add(x64.RDI, x64.RAX)
		b.get(x64.R8, xChar)
		a.MovStore8(x64.RDI, 0, x64.R8)
		a.Mov(x64.RAX, x64.R8)
		a.ShrImm(x64.RAX, 8)
		a.MovStore8(x64.RDI, 1, x64.RAX)
		b.get(x64.RAX, xWL)
		a.AddImm(x64.RAX, 1)
		b.put(xWL, x64.RAX)
	}

	loop := b.label()
	spc := b.label()
	quit := b.label()
	body := b.label()
	start := b.label()
	notSpace := b.label()
	notQuote := b.label()
	bsCnt := b.label()
	bsPeek := b.label()
	bsPlain := b.label()
	plainLoop := b.label()
	plainDone := b.label()
	halfLoop := b.label()
	halfDone := b.label()
	evenRun := b.label()
	lit := b.label()
	tail := b.label()

	a.Mark(loop)
	b.get(x64.RSI, xP)
	a.Mark(spc)
	a.MovZX16(x64.RAX, x64.RSI, 0)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, quit)
	a.CmpImm(x64.RAX, ' ')
	a.Jcc(x64.NE, start)
	a.AddImm(x64.RSI, 2)
	a.Jmp(spc)

	// A token starts here: clear the staging buffer and turn off the quote state
	a.Mark(start)
	b.put(xQ, x64.RSI)
	a.MovImm(x64.RAX, 0)
	b.put(xWL, x64.RAX)
	b.put(xQuo, x64.RAX)

	a.Mark(body)
	b.get(x64.RSI, xQ)
	a.MovZX16(x64.R8, x64.RSI, 0)
	a.Test(x64.R8, x64.R8)
	a.Jcc(x64.E, tail)
	a.CmpImm(x64.R8, ' ')
	a.Jcc(x64.NE, notSpace)
	b.get(x64.RAX, xQuo)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, tail) // a space outside quotes is a separator
	a.Jmp(lit)

	a.Mark(notSpace)
	a.CmpImm(x64.R8, '"')
	a.Jcc(x64.NE, notQuote)
	b.get(x64.RAX, xQuo)
	a.MovImm(x64.R9, 1)
	a.Xor(x64.RAX, x64.R9)
	b.put(xQuo, x64.RAX)
	b.get(x64.RSI, xQ)
	a.AddImm(x64.RSI, 2)
	b.put(xQ, x64.RSI)
	a.Jmp(body)

	a.Mark(notQuote)
	a.CmpImm(x64.R8, '\\')
	a.Jcc(x64.NE, lit)
	// count a run of backslashes and leave the following character in RAX
	a.MovImm(x64.RAX, 0)
	b.put(xN, x64.RAX)
	b.get(x64.RDI, xQ)
	a.Mark(bsCnt)
	a.MovZX16(x64.RAX, x64.RDI, 0)
	a.CmpImm(x64.RAX, '\\')
	a.Jcc(x64.NE, bsPeek)
	b.get(x64.RCX, xN)
	a.AddImm(x64.RCX, 1)
	b.put(xN, x64.RCX)
	a.AddImm(x64.RDI, 2)
	a.Jmp(bsCnt)

	a.Mark(bsPeek)
	a.CmpImm(x64.RAX, '"')
	a.Jcc(x64.NE, bsPlain)
	// a quote really follows: halve the backslash run
	b.get(x64.RAX, xN)
	a.MovImm(x64.R9, 2)
	a.Xor(x64.RDX, x64.RDX)
	a.Div1(x64.R9)
	b.put(xK, x64.RAX)
	a.MovImm(x64.R8, '\\')
	a.Mark(halfLoop)
	b.get(x64.RAX, xK)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, halfDone)
	putWide()
	b.get(x64.RAX, xK)
	a.AddImm(x64.RAX, -1)
	b.put(xK, x64.RAX)
	a.Jmp(halfLoop)
	a.Mark(halfDone)
	// odd count: that quote is a literal one, consume it; even count: leave it to the next round to toggle the quote state
	b.get(x64.RAX, xN)
	a.AndImm(x64.RAX, 1)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, evenRun)
	a.MovImm(x64.R8, '"')
	putWide()
	b.get(x64.RSI, xQ)
	b.get(x64.RAX, xN)
	a.ShlImm(x64.RAX, 1)
	a.Add(x64.RSI, x64.RAX)
	a.AddImm(x64.RSI, 2)
	b.put(xQ, x64.RSI)
	a.Jmp(body)
	a.Mark(evenRun)
	b.get(x64.RSI, xQ)
	b.get(x64.RAX, xN)
	a.ShlImm(x64.RAX, 1)
	a.Add(x64.RSI, x64.RAX)
	b.put(xQ, x64.RSI)
	a.Jmp(body)

	// no quote follows: the whole backslash run is literal
	a.Mark(bsPlain)
	b.get(x64.RAX, xN)
	b.put(xK, x64.RAX)
	a.MovImm(x64.R8, '\\')
	a.Mark(plainLoop)
	b.get(x64.RAX, xK)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, plainDone)
	putWide()
	b.get(x64.RAX, xK)
	a.AddImm(x64.RAX, -1)
	b.put(xK, x64.RAX)
	a.Jmp(plainLoop)
	a.Mark(plainDone)
	b.get(x64.RSI, xQ)
	b.get(x64.RAX, xN)
	a.ShlImm(x64.RAX, 1)
	a.Add(x64.RSI, x64.RAX)
	b.put(xQ, x64.RSI)
	a.Jmp(body)

	a.Mark(lit)
	putWide()
	b.get(x64.RSI, xQ)
	a.AddImm(x64.RSI, 2)
	b.put(xQ, x64.RSI)
	a.Jmp(body)

	// token complete: convert the whole run to UTF-8, build text, append to the list, and advance the main cursor to the separator
	a.Mark(tail)
	b.get(x64.RSI, xQ)
	b.put(xP, x64.RSI)
	skip := b.label()
	b.get(x64.RAX, xSeen)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, skip) // the first token is the script name itself, not collected into the list
	// Query the exact byte count, grow aBuf, then convert once. A conversion failure is an
	// explicit 10051 rather than a truncated argument. Even the script-name token has zero
	// wide characters, so make sure the aWide block exists before asking the system about it.
	b.storageCell(x64.RCX, "aWide")
	a.MovImm(x64.RDX, 2)
	b.call("@buf_ensure")
	b.put(xCell, x64.RAX)
	a.MovImm(x64.RCX, cpUTF8)
	a.Xor(x64.RDX, x64.RDX)
	b.get(x64.R8, xCell)
	b.get(x64.R9, xWL)
	a.Xor(x64.RAX, x64.RAX)
	a.MovStore(x64.RBP, arg5, x64.RAX)
	a.MovStore(x64.RBP, arg6, x64.RAX)
	a.MovStore(x64.RBP, arg7, x64.RAX)
	a.MovStore(x64.RBP, arg8, x64.RAX)
	b.impCall("WideCharToMultiByte")
	zeroExtend32(b, xQuery)

	b.get(x64.RDX, xQuery)
	a.Test(x64.RDX, x64.RDX)
	nonEmpty := b.label()
	a.Jcc(x64.NE, nonEmpty)
	a.AddImm(x64.RDX, 1)
	a.Mark(nonEmpty)
	a.AddImm(x64.RDX, strHead)
	b.storageCell(x64.RCX, "aBuf")
	b.call("@buf_ensure")
	b.put(xCell, x64.RAX)

	a.MovImm(x64.RCX, cpUTF8)
	a.Xor(x64.RDX, x64.RDX)
	b.leaCell(x64.R8, "aWide")
	b.get(x64.R9, xWL)
	b.get(x64.RAX, xCell)
	a.AddImm(x64.RAX, strHead)
	a.MovStore(x64.RBP, arg5, x64.RAX)
	b.get(x64.RAX, xQuery)
	a.MovStore(x64.RBP, arg6, x64.RAX)
	a.Xor(x64.RAX, x64.RAX)
	a.MovStore(x64.RBP, arg7, x64.RAX)
	a.MovStore(x64.RBP, arg8, x64.RAX)
	b.impCall("WideCharToMultiByte")
	zeroExtend32(b, xBytes)
	b.get(x64.RAX, xBytes)
	b.get(x64.RDX, xQuery)
	a.Cmp(x64.RAX, x64.RDX)
	badArg := b.label()
	a.Jcc(x64.NE, badArg)

	b.leaCell(x64.RCX, "aBuf")
	a.Xor(x64.RDX, x64.RDX)
	b.get(x64.R8, xBytes)
	b.call("@str_sub")
	b.get(x64.RCX, xOut)
	a.Mov(x64.RDX, x64.RAX)
	b.call("@list_add")
	a.Jmp(skip)
	a.Mark(badArg)
	b.throwWith(codeBadPath, "sBadPath")
	a.Mark(skip)
	a.MovImm(x64.RAX, 1)
	b.put(xSeen, x64.RAX)
	a.Jmp(loop)

	a.Mark(quit)
	b.get(x64.RAX, xOut)
	b.epilogue()
}
