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

package runtime

import "neflang.org/nf/internal/x64"

// linereader.go implements streaming line-by-line file reading via the
// FileReader handle type. Handles are 64-bit generational indices into a
// chunked VirtualAlloc directory guarded by fileReaderLock. Each open entry
// owns a Win32 file handle and a growable VirtualAlloc read buffer so lines
// spanning 4 KiB ReadFile boundaries and multi-byte UTF-8 sequences split
// across chunks are assembled and validated cleanly.

const (
	codeReaderBad  = 10124 // null, stale or closed FileReader handle
	codeReaderFull = 10125 // FileReader table could not grow

	readerInitCap    = 4096
	readerChunkSlots = 128
	readerEntryBytes = 64 // hFile, buf, cap, pos, end, flags, generation, pad
)

func fileReaderData(put func(name string, bs []byte)) {
	put("fileReaderTable", make([]byte, 8))
	put("fileReaderLock", make([]byte, 8))
	put("fileReaderNextGen", make([]byte, 8))
	put("sReaderBad", strObject("this file reader is closed or no longer valid"))
	put("sReaderFull", strObject("too many open file readers"))
}

// readerEnsureChunk ensures the chunk directory holds chunkSlot and returns
// its VirtualAlloc block address in RAX. Caller holds fileReaderLock.
func readerEnsureChunk(b *rt, chunkSlot int, fail x64.Label) {
	a := b.a
	b.get(x64.RDX, chunkSlot)
	a.AddImm(x64.RDX, 1)
	a.ShlImm(x64.RDX, 3)
	b.storageCell(x64.RCX, "fileReaderTable")
	b.call("@buf_ensure")
	b.loadPtrCell(x64.R10, "fileReaderTable")
	b.get(x64.RAX, chunkSlot)
	a.ShlImm(x64.RAX, 3)
	a.Add(x64.R10, x64.RAX)
	a.MovLoad(x64.RAX, x64.R10, 0)
	ok := b.label()
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.NE, ok)
	a.Xor(x64.RCX, x64.RCX)
	a.MovImm(x64.RDX, readerChunkSlots*readerEntryBytes)
	a.MovImm(x64.R8, allocCommitReserve)
	a.MovImm(x64.R9, pageReadWrite)
	b.impCall("VirtualAlloc")
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, fail)
	b.get(x64.R11, chunkSlot)
	a.ShlImm(x64.R11, 3)
	b.loadPtrCell(x64.R9, "fileReaderTable")
	a.Add(x64.R11, x64.R9)
	a.MovStore(x64.R11, 0, x64.RAX)
	a.Mark(ok)
}

// readerLookup acquires fileReaderLock, validates handle in RAX, and leaves
// RSI pointing to the entry. Jumps to `bad` with lock held if invalid.
func readerLookup(b *rt, bad x64.Label) {
	const sH = 20
	a := b.a
	b.put(sH, x64.RAX)
	b.srwTake("fileReaderLock")
	b.get(x64.RCX, sH)
	a.Mov(x64.RAX, x64.RCX)
	a.ShrImm(x64.RAX, 32) // generation
	a.Mov(x64.R8, x64.RAX)
	a.Test(x64.R8, x64.R8)
	a.Jcc(x64.E, bad)
	a.ShlImm(x64.RCX, 32)
	a.ShrImm(x64.RCX, 32) // 1-based slot
	a.Test(x64.RCX, x64.RCX)
	a.Jcc(x64.E, bad)
	a.AddImm(x64.RCX, -1)
	a.Mov(x64.R9, x64.RCX)
	a.ShrImm(x64.R9, 7) // chunk number
	a.AndImm(x64.RCX, readerChunkSlots-1)
	a.ShlImm(x64.RCX, 6) // 64 bytes per entry
	b.loadPtrCell(x64.R10, "fileReaderTable")
	a.Test(x64.R10, x64.R10)
	a.Jcc(x64.E, bad)
	a.MovLoad(x64.R11, x64.R10, -8)
	a.ShrImm(x64.R11, 3)
	a.Cmp(x64.R9, x64.R11)
	a.Jcc(x64.AE, bad)
	a.ShlImm(x64.R9, 3)
	a.Add(x64.R10, x64.R9)
	a.MovLoad(x64.R10, x64.R10, 0)
	a.Test(x64.R10, x64.R10)
	a.Jcc(x64.E, bad)
	a.Add(x64.R10, x64.RCX)
	a.Mov(x64.RSI, x64.R10)
	a.MovLoad(x64.RAX, x64.RSI, 48) // generation
	a.Cmp(x64.RAX, x64.R8)
	a.Jcc(x64.NE, bad)
}

// @file_open_lines(RCX = path text) -> RAX = FileReader handle.
func fileOpenLines(b *rt) {
	const (
		rPath   = 0
		rHandle = 1
		rBuf    = 2
		rI      = 3
		rChunk  = 4
		rSlot   = 5
		rEntry  = 6
		rGen    = 7
	)
	a := b.a
	b.prologue()
	b.put(rPath, x64.RCX)

	badPath := b.label()
	a.Test(x64.RCX, x64.RCX)
	a.Jcc(x64.E, badPath)
	b.storageCell(x64.RDX, "wPath")
	b.get(x64.RCX, rPath)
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
	noFile := b.label()
	a.Jcc(x64.E, noFile)
	b.put(rHandle, x64.RAX)

	a.Xor(x64.RCX, x64.RCX)
	a.MovImm(x64.RDX, readerInitCap)
	a.MovImm(x64.R8, allocCommitReserve)
	a.MovImm(x64.R9, pageReadWrite)
	b.impCall("VirtualAlloc")
	oomFail := b.label()
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, oomFail)
	b.put(rBuf, x64.RAX)

	b.srwTake("fileReaderLock")
	a.Xor(x64.RAX, x64.RAX)
	b.put(rI, x64.RAX)
	full, top, claimed, genOk := b.label(), b.label(), b.label(), b.label()
	a.Mark(top)
	b.get(x64.RAX, rI)
	a.ShrImm(x64.RAX, 7)
	b.put(rChunk, x64.RAX)
	b.get(x64.RAX, rI)
	a.AndImm(x64.RAX, readerChunkSlots-1)
	b.put(rSlot, x64.RAX)
	readerEnsureChunk(b, rChunk, full)
	b.put(rEntry, x64.RAX)
	b.get(x64.RDX, rSlot)
	a.ShlImm(x64.RDX, 6)
	b.get(x64.RAX, rEntry)
	a.Add(x64.RAX, x64.RDX)
	b.put(rEntry, x64.RAX)
	a.MovLoad(x64.RAX, x64.RAX, 48)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, claimed)
	b.get(x64.RAX, rI)
	a.AddImm(x64.RAX, 1)
	b.put(rI, x64.RAX)
	a.Jmp(top)

	a.Mark(claimed)
	b.leaCell(x64.R10, "fileReaderNextGen")
	a.MovLoad(x64.RCX, x64.R10, 0)
	a.AddImm(x64.RCX, 1)
	a.ShlImm(x64.RCX, 32)
	a.ShrImm(x64.RCX, 32)
	a.Test(x64.RCX, x64.RCX)
	a.Jcc(x64.NE, genOk)
	a.MovImm(x64.RCX, 1)
	a.Mark(genOk)
	a.MovStore(x64.R10, 0, x64.RCX)
	b.put(rGen, x64.RCX)

	b.get(x64.RAX, rEntry)
	b.get(x64.RDX, rHandle)
	a.MovStore(x64.RAX, 0, x64.RDX)
	b.get(x64.RDX, rBuf)
	a.MovStore(x64.RAX, 8, x64.RDX)
	a.MovImm(x64.RDX, readerInitCap)
	a.MovStore(x64.RAX, 16, x64.RDX)
	a.Xor(x64.RDX, x64.RDX)
	a.MovStore(x64.RAX, 24, x64.RDX) // pos = 0
	a.MovStore(x64.RAX, 32, x64.RDX) // end = 0
	a.MovStore(x64.RAX, 40, x64.RDX) // flags = 0
	b.get(x64.RDX, rGen)
	a.MovStore(x64.RAX, 48, x64.RDX)
	b.srwGive("fileReaderLock")
	b.addActive("activeFileReaders", 1)

	b.get(x64.RCX, rGen)
	a.ShlImm(x64.RCX, 32)
	b.get(x64.RDX, rI)
	a.AddImm(x64.RDX, 1)
	a.Or(x64.RCX, x64.RDX)
	a.Mov(x64.RAX, x64.RCX)
	b.epilogue()

	a.Mark(full)
	b.srwGive("fileReaderLock")
	b.get(x64.RCX, rBuf)
	a.Xor(x64.RDX, x64.RDX)
	a.MovImm(x64.R8, memRelease)
	b.impCall("VirtualFree")
	b.get(x64.RCX, rHandle)
	b.impCall("CloseHandle")
	b.throwWith(codeReaderFull, "sReaderFull")
	b.epilogue()

	a.Mark(oomFail)
	b.get(x64.RCX, rHandle)
	b.impCall("CloseHandle")
	b.throwWith(codeNoRoom, "sOOM")
	b.epilogue()

	a.Mark(badPath)
	b.throwWith(codeBadPath, "sBadPath")
	b.epilogue()

	a.Mark(noFile)
	b.throwWith(codeNoFile, "sNoFile")
	b.epilogue()
}

// @file_reader_line(RCX = handle) -> RAX = line string or 0 at EOF.
// Handles empty lines, \n and \r\n, leading UTF-8 BOM, lines longer than the
// initial 4 KiB read buffer, multi-byte UTF-8 split across ReadFile calls, and
// a final line without a trailing newline.
func fileReaderLine(b *rt) {
	const (
		lH         = 0
		lEntry     = 1
		lBuf       = 2
		lCap       = 3
		lPos       = 4
		lEnd       = 5
		lFlags     = 6
		lFile      = 7
		lGot       = 8
		lLineLen   = 9
		lNewBuf    = 10
		lObj       = 11
		lLineStart = 12
		lRem       = 13
	)
	a := b.a
	b.prologue()
	b.put(lH, x64.RCX)

	badEarly, badLocked, readErr, notUTF, oomLocked := b.label(), b.label(), b.label(), b.label(), b.label()
	a.Test(x64.RCX, x64.RCX)
	a.Jcc(x64.LE, badEarly)
	a.Mov(x64.RAX, x64.RCX)
	readerLookup(b, badLocked)
	b.put(lEntry, x64.RSI)
	a.MovLoad(x64.RAX, x64.RSI, 0)
	b.put(lFile, x64.RAX)
	a.MovLoad(x64.RAX, x64.RSI, 8)
	b.put(lBuf, x64.RAX)
	a.MovLoad(x64.RAX, x64.RSI, 16)
	b.put(lCap, x64.RAX)
	a.MovLoad(x64.RAX, x64.RSI, 24)
	b.put(lPos, x64.RAX)
	a.MovLoad(x64.RAX, x64.RSI, 32)
	b.put(lEnd, x64.RAX)
	a.MovLoad(x64.RAX, x64.RSI, 40)
	b.put(lFlags, x64.RAX)

	// On first read, read until >= 3 bytes or EOF and strip optional UTF-8 BOM (EF BB BF).
	bomDone := b.label()
	a.MovImm(x64.RDX, 1)
	a.Test(x64.RAX, x64.RDX)
	a.Jcc(x64.NE, bomDone)
	bomLoop, bomCheck, bomSetEOF := b.label(), b.label(), b.label()
	a.Mark(bomLoop)
	b.get(x64.RAX, lEnd)
	b.get(x64.RDX, lPos)
	a.Sub(x64.RAX, x64.RDX)
	a.CmpImm(x64.RAX, 3)
	a.Jcc(x64.AE, bomCheck)
	b.get(x64.RAX, lFlags)
	a.MovImm(x64.RDX, 2)
	a.Test(x64.RAX, x64.RDX)
	a.Jcc(x64.NE, bomCheck)
	b.get(x64.RCX, lFile)
	b.get(x64.RDX, lBuf)
	b.get(x64.R8, lEnd)
	a.Add(x64.RDX, x64.R8)
	b.get(x64.R9, lCap)
	a.Sub(x64.R9, x64.R8)
	a.Mov(x64.R8, x64.R9)
	a.LeaMem(x64.R9, x64.RBP, -8*(lGot+1))
	a.Xor(x64.RAX, x64.RAX)
	a.MovStore(x64.RBP, arg5, x64.RAX)
	b.impCall("ReadFile")
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, readErr)
	a.MovZX32(x64.RAX, x64.RBP, -8*(lGot+1))
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, bomSetEOF)
	b.get(x64.RDX, lEnd)
	a.Add(x64.RDX, x64.RAX)
	b.put(lEnd, x64.RDX)
	a.Jmp(bomLoop)
	a.Mark(bomSetEOF)
	b.get(x64.RAX, lFlags)
	a.OrImm(x64.RAX, 2)
	b.put(lFlags, x64.RAX)

	a.Mark(bomCheck)
	b.get(x64.RAX, lFlags)
	a.OrImm(x64.RAX, 1)
	b.put(lFlags, x64.RAX)
	b.get(x64.RAX, lEnd)
	b.get(x64.RDX, lPos)
	a.Sub(x64.RAX, x64.RDX)
	a.CmpImm(x64.RAX, 3)
	a.Jcc(x64.B, bomDone)
	b.get(x64.RSI, lBuf)
	a.Add(x64.RSI, x64.RDX)
	a.MovZX8(x64.RAX, x64.RSI, 0)
	a.CmpImm(x64.RAX, 0xEF)
	a.Jcc(x64.NE, bomDone)
	a.MovZX8(x64.RAX, x64.RSI, 1)
	a.CmpImm(x64.RAX, 0xBB)
	a.Jcc(x64.NE, bomDone)
	a.MovZX8(x64.RAX, x64.RSI, 2)
	a.CmpImm(x64.RAX, 0xBF)
	a.Jcc(x64.NE, bomDone)
	a.AddImm(x64.RDX, 3)
	b.put(lPos, x64.RDX)
	a.Mark(bomDone)

	// Scan for '\n' in buf[pos..end]; refill or grow buffer when not found.
	scanTop, scanLoop, scanMiss, foundNL := b.label(), b.label(), b.label(), b.label()
	checkEOF, compactSkip, growSkip, readDone, setEOF := b.label(), b.label(), b.label(), b.label(), b.label()
	emitLine, noCR, retEOF := b.label(), b.label(), b.label()

	a.Mark(scanTop)
	b.get(x64.RCX, lPos)
	b.get(x64.RDX, lEnd)
	b.get(x64.RDI, lBuf)
	a.Mark(scanLoop)
	a.Cmp(x64.RCX, x64.RDX)
	a.Jcc(x64.AE, scanMiss)
	a.Mov(x64.RSI, x64.RDI)
	a.Add(x64.RSI, x64.RCX)
	a.MovZX8(x64.RAX, x64.RSI, 0)
	a.CmpImm(x64.RAX, '\n')
	a.Jcc(x64.E, foundNL)
	a.AddImm(x64.RCX, 1)
	a.Jmp(scanLoop)

	a.Mark(foundNL)
	// RCX = index of '\n'
	b.get(x64.R8, lPos)
	a.Mov(x64.R9, x64.RCX)
	a.Sub(x64.R9, x64.R8) // lineLen
	a.Test(x64.R9, x64.R9)
	a.Jcc(x64.E, noCR)
	a.Mov(x64.RSI, x64.RDI)
	a.Add(x64.RSI, x64.RCX)
	a.MovZX8(x64.RAX, x64.RSI, -1)
	a.CmpImm(x64.RAX, '\r')
	a.Jcc(x64.NE, noCR)
	a.AddImm(x64.R9, -1)
	a.Mark(noCR)
	a.Add(x64.RDI, x64.R8)
	b.put(lLineStart, x64.RDI)
	b.put(lLineLen, x64.R9)
	a.AddImm(x64.RCX, 1)
	b.put(lPos, x64.RCX)
	a.Jmp(emitLine)

	a.Mark(scanMiss)
	b.get(x64.RAX, lFlags)
	a.MovImm(x64.RDX, 2)
	a.Test(x64.RAX, x64.RDX)
	a.Jcc(x64.E, checkEOF)
	// EOF reached: return remaining bytes as final line, or null if empty.
	b.get(x64.RDX, lEnd)
	b.get(x64.R8, lPos)
	a.Sub(x64.RDX, x64.R8)
	a.Test(x64.RDX, x64.RDX)
	a.Jcc(x64.E, retEOF)
	b.get(x64.RDI, lBuf)
	a.Add(x64.RDI, x64.R8)
	b.put(lLineStart, x64.RDI)
	b.put(lLineLen, x64.RDX)
	b.get(x64.RDX, lEnd)
	b.put(lPos, x64.RDX)
	a.Jmp(emitLine)

	a.Mark(checkEOF)
	// Compact unread bytes to buf[0..] if pos > 0.
	b.get(x64.RCX, lPos)
	a.Test(x64.RCX, x64.RCX)
	a.Jcc(x64.E, compactSkip)
	b.get(x64.RDX, lEnd)
	a.Sub(x64.RDX, x64.RCX) // rem
	b.put(lRem, x64.RDX)
	b.get(x64.RDI, lBuf)
	a.Mov(x64.RSI, x64.RDI)
	a.Add(x64.RSI, x64.RCX)
	copyBytes(b)
	a.Xor(x64.RAX, x64.RAX)
	b.put(lPos, x64.RAX)
	b.get(x64.RDX, lRem)
	b.put(lEnd, x64.RDX)

	a.Mark(compactSkip)
	// Grow buffer if end == cap.
	b.get(x64.RAX, lEnd)
	b.get(x64.RDX, lCap)
	a.Cmp(x64.RAX, x64.RDX)
	a.Jcc(x64.B, growSkip)
	a.Add(x64.RDX, x64.RDX)
	b.put(lCap, x64.RDX)
	a.Xor(x64.RCX, x64.RCX)
	a.MovImm(x64.R8, allocCommitReserve)
	a.MovImm(x64.R9, pageReadWrite)
	b.impCall("VirtualAlloc")
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, oomLocked)
	b.put(lNewBuf, x64.RAX)
	b.get(x64.RSI, lBuf)
	a.Mov(x64.RDI, x64.RAX)
	b.get(x64.RDX, lEnd)
	copyBytes(b)
	b.get(x64.RCX, lBuf)
	a.Xor(x64.RDX, x64.RDX)
	a.MovImm(x64.R8, memRelease)
	b.impCall("VirtualFree")
	b.get(x64.RAX, lNewBuf)
	b.put(lBuf, x64.RAX)
	b.get(x64.RSI, lEntry)
	a.MovStore(x64.RSI, 8, x64.RAX)
	b.get(x64.RDX, lCap)
	a.MovStore(x64.RSI, 16, x64.RDX)

	a.Mark(growSkip)
	b.get(x64.RCX, lFile)
	b.get(x64.RDX, lBuf)
	b.get(x64.R8, lEnd)
	a.Add(x64.RDX, x64.R8)
	b.get(x64.R9, lCap)
	a.Sub(x64.R9, x64.R8)
	a.Mov(x64.R8, x64.R9)
	a.LeaMem(x64.R9, x64.RBP, -8*(lGot+1))
	a.Xor(x64.RAX, x64.RAX)
	a.MovStore(x64.RBP, arg5, x64.RAX)
	b.impCall("ReadFile")
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, readErr)
	a.MovZX32(x64.RAX, x64.RBP, -8*(lGot+1))
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, setEOF)
	b.get(x64.RDX, lEnd)
	a.Add(x64.RDX, x64.RAX)
	b.put(lEnd, x64.RDX)
	a.Jmp(readDone)
	a.Mark(setEOF)
	b.get(x64.RAX, lFlags)
	a.OrImm(x64.RAX, 2)
	b.put(lFlags, x64.RAX)
	a.Mark(readDone)
	a.Jmp(scanTop)

	a.Mark(emitLine)
	b.get(x64.RCX, lLineStart)
	b.get(x64.RDX, lLineLen)
	b.call("@utf8_ok")
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, notUTF)

	b.get(x64.RCX, lLineLen)
	a.AddImm(x64.RCX, strHead)
	a.MovImm(x64.RDX, tagStringRC)
	b.call("@alloc")
	b.put(lObj, x64.RAX)
	b.get(x64.RSI, lLineStart)
	a.Mov(x64.RDI, x64.RAX)
	a.AddImm(x64.RDI, strHead)
	b.get(x64.RDX, lLineLen)
	copyBytes(b)

	b.get(x64.RDI, lObj)
	b.get(x64.RAX, lLineLen)
	a.MovStore(x64.RDI, StrBytes, x64.RAX)
	a.Mov(x64.RCX, x64.RDI)
	a.AddImm(x64.RCX, strHead)
	a.Mov(x64.RDX, x64.RAX)
	b.call("@count_runes")
	b.get(x64.RDI, lObj)
	a.MovStore(x64.RDI, StrCount, x64.RAX)

	b.get(x64.RSI, lEntry)
	b.get(x64.RAX, lPos)
	a.MovStore(x64.RSI, 24, x64.RAX)
	b.get(x64.RAX, lEnd)
	a.MovStore(x64.RSI, 32, x64.RAX)
	b.get(x64.RAX, lFlags)
	a.MovStore(x64.RSI, 40, x64.RAX)
	b.srwGive("fileReaderLock")
	b.get(x64.RAX, lObj)
	b.epilogue()

	a.Mark(retEOF)
	b.get(x64.RSI, lEntry)
	b.get(x64.RAX, lPos)
	a.MovStore(x64.RSI, 24, x64.RAX)
	b.get(x64.RAX, lEnd)
	a.MovStore(x64.RSI, 32, x64.RAX)
	b.get(x64.RAX, lFlags)
	a.MovStore(x64.RSI, 40, x64.RAX)
	b.srwGive("fileReaderLock")
	a.Xor(x64.RAX, x64.RAX)
	b.epilogue()

	a.Mark(badLocked)
	b.srwGive("fileReaderLock")
	a.Mark(badEarly)
	b.throwWith(codeReaderBad, "sReaderBad")
	b.epilogue()

	a.Mark(readErr)
	b.get(x64.RSI, lEntry)
	b.get(x64.RAX, lPos)
	a.MovStore(x64.RSI, 24, x64.RAX)
	b.get(x64.RAX, lEnd)
	a.MovStore(x64.RSI, 32, x64.RAX)
	b.get(x64.RAX, lFlags)
	a.MovStore(x64.RSI, 40, x64.RAX)
	b.srwGive("fileReaderLock")
	b.throwWith(codeNoFile, "sNoFile")
	b.epilogue()

	a.Mark(notUTF)
	b.get(x64.RSI, lEntry)
	b.get(x64.RAX, lPos)
	a.MovStore(x64.RSI, 24, x64.RAX)
	b.get(x64.RAX, lEnd)
	a.MovStore(x64.RSI, 32, x64.RAX)
	b.get(x64.RAX, lFlags)
	a.MovStore(x64.RSI, 40, x64.RAX)
	b.srwGive("fileReaderLock")
	b.throwWith(codeNotUTF8, "sNotUTF8")
	b.epilogue()

	a.Mark(oomLocked)
	b.srwGive("fileReaderLock")
	b.throwWith(codeNoRoom, "sOOM")
	b.epilogue()
}

// @file_reader_close(RCX = handle) and @file_reader_close_quiet(RCX = handle):
// idempotent close that releases the OS file handle and VirtualAlloc buffer.
func fileReaderClose(b *rt) {
	const (
		cFile = 0
		cBuf  = 1
	)
	a := b.a
	b.prologue()
	done, bad, skipFile, skipBuf := b.label(), b.label(), b.label(), b.label()
	a.Test(x64.RCX, x64.RCX)
	a.Jcc(x64.LE, done)
	a.Mov(x64.RAX, x64.RCX)
	readerLookup(b, bad)
	a.MovLoad(x64.RCX, x64.RSI, 0)
	a.MovLoad(x64.RDX, x64.RSI, 8)
	b.put(cFile, x64.RCX)
	b.put(cBuf, x64.RDX)
	a.Xor(x64.R10, x64.R10)
	a.MovStore(x64.RSI, 0, x64.R10)
	a.MovStore(x64.RSI, 8, x64.R10)
	a.MovStore(x64.RSI, 16, x64.R10)
	a.MovStore(x64.RSI, 24, x64.R10)
	a.MovStore(x64.RSI, 32, x64.R10)
	a.MovStore(x64.RSI, 40, x64.R10)
	a.MovStore(x64.RSI, 48, x64.R10)
	b.srwGive("fileReaderLock")
	b.addActive("activeFileReaders", -1)

	b.get(x64.RCX, cFile)
	a.Test(x64.RCX, x64.RCX)
	a.Jcc(x64.E, skipFile)
	b.impCall("CloseHandle")
	a.Mark(skipFile)

	b.get(x64.RCX, cBuf)
	a.Test(x64.RCX, x64.RCX)
	a.Jcc(x64.E, skipBuf)
	a.Xor(x64.RDX, x64.RDX)
	a.MovImm(x64.R8, memRelease)
	b.impCall("VirtualFree")
	a.Mark(skipBuf)
	b.epilogue()

	a.Mark(bad)
	b.srwGive("fileReaderLock")
	a.Mark(done)
	b.epilogue()
}
