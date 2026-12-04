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

// deflate.go implements the four bytes compression actions.
//
// The compressor is a real RFC 1951 encoder, not a stored-block passthrough:
// a 32 KiB hash-chain LZ77 matcher feeds a canonical fixed-Huffman bit writer,
// so ordinary text and repetitive data both shrink and every standard deflate
// reader accepts the result. The gzip side adds the RFC 1952 wrapper with a
// table-driven CRC32 and the input size; the decompress side reuses the
// existing full RFC 1951 decoder (@http_inflate) and checks the gzip trailer.
//
// All scratch space lives in one heap workspace (hashes, chain links, bit
// state) plus one growable output buffer. Both are freed on success and on
// failure; the input block is only read. A malformed stream or a checksum
// mismatch throws code 10119.
package runtime

import (
	"encoding/binary"

	"neflang.org/nf/internal/x64"
)

const (
	// Workspace cells. Every cell is eight bytes so one addressing rule covers
	// all of them. The hash heads and chain links follow the fixed prefix.
	zBitBuf = 0
	zBitCnt = 8
	zOut    = 16
	zOutCap = 24
	zOutPos = 32
	zSrc    = 40
	zLen    = 48

	zV0  = 56 // lPut value
	zV1  = 64 // lPut bit count
	zV2  = 72 // lByte value
	zV3  = 80 // lReserve required size
	zV4  = 88 // lReserve chosen size
	zV5  = 96 // crc scratch (frame-side version below instead)
	zV6  = 104
	zV7  = 112
	zV8  = 120 // code-table scan index
	zV9  = 128 // code-table base
	zV10 = 136 // extra-bit count
	zV11 = 144 // extra-bit value
	zV12 = 152 // current hash
	zV13 = 160 // chain candidate
	zV14 = 168 // chain steps used
	zV15 = 176 // best match length
	zV16 = 184 // best match distance
	zV17 = 192 // maximum length for this position
	zV18 = 200 // symbol
	zV19 = 208 // huffman code
	zV20 = 216 // huffman bit count
	zV21 = 224 // interior hash insertion cursor
	zV22 = 232 // scratch
	zV23 = 240 // scratch
	zV24 = 248 // candidate distance
	zV26 = 264 // gzip trailer CRC scratch
	zV27 = 272 // gzip trailer ISIZE scratch

	zHead = 320             // 32768 int32 chain heads, 0 means "empty"
	zPrev = zHead + 32768*4 // one int32 link per input byte, stored as pos+1
)

// deflateData writes the CRC32 table and the ten-byte gzip header into the
// runtime data section. The length/distance base and extra tables are the
// ones inflate.go already puts there ("infLenBase", "infLenExtra",
// "infDistBase", "infDistExtra"), so the encoder and decoder share one
// definition of the RFC tables.
func deflateData(put func(name string, bs []byte)) {
	var tab [1024]byte
	for i := range 256 {
		c := uint32(i)
		for range 8 {
			if c&1 != 0 {
				c = (c >> 1) ^ 0xEDB88320
			} else {
				c >>= 1
			}
		}
		binary.LittleEndian.PutUint32(tab[i*4:], c)
	}
	put("crc32Tab", tab[:])
	put("gzipHead", []byte{0x1F, 0x8B, 8, 0, 0, 0, 0, 0, 0, 0xFF})
}

// emitCrcCalc emits a local subroutine: rcx = byte address, rdx = byte count,
// rax = CRC32 of those bytes (the RFC 1952 polynomial, initial/final xor).
// Scratch lives in the caller's frame slots so the same emitter works in both
// the compressor and the gzip reader without a workspace of its own.
func emitCrcCalc(b *rt, sPtr, sLen, sCrc, sIdx int) x64.Label {
	a := b.a
	l := b.label()
	loop, done := b.label(), b.label()
	a.Mark(l)
	b.put(sPtr, x64.RCX)
	b.put(sLen, x64.RDX)
	a.MovImm(x64.R10, -1)
	// Keep the running checksum strictly 32-bit: a 64-bit all-ones start
	// would shift high bits down into the low word over the first rounds.
	a.ShlImm(x64.R10, 32)
	a.ShrImm(x64.R10, 32)
	b.put(sCrc, x64.R10)
	a.Xor(x64.R10, x64.R10)
	b.put(sIdx, x64.R10)
	a.Mark(loop)
	b.get(x64.RAX, sIdx)
	b.get(x64.RDX, sLen)
	a.Cmp(x64.RAX, x64.RDX)
	a.Jcc(x64.AE, done)
	b.get(x64.RSI, sPtr)
	b.get(x64.R9, sIdx)
	a.Add(x64.RSI, x64.R9)
	a.MovZX8(x64.R8, x64.RSI, 0)
	b.get(x64.R10, sCrc)
	a.Mov(x64.R9, x64.R10) // crc, not the index: (crc ^ byte) & 0xFF
	a.Xor(x64.R9, x64.R8)
	a.AndImm(x64.R9, 0xFF)
	b.leaCell(x64.RDI, "crc32Tab")
	a.ShlImm(x64.R9, 2)
	a.Add(x64.RDI, x64.R9)
	a.MovZX32(x64.R9, x64.RDI, 0)
	b.get(x64.R10, sCrc)
	a.ShrImm(x64.R10, 8)
	a.Xor(x64.R9, x64.R10)
	b.put(sCrc, x64.R9)
	b.get(x64.RAX, sIdx)
	a.AddImm(x64.RAX, 1)
	b.put(sIdx, x64.RAX)
	a.Jmp(loop)
	a.Mark(done)
	b.get(x64.RAX, sCrc)
	a.MovImm(x64.RDX, -1)
	a.Xor(x64.RAX, x64.RDX)
	a.ShlImm(x64.RAX, 32)
	a.ShrImm(x64.RAX, 32)
	a.Ret()
	return l
}

// emitDeflate writes one of the two compression routines. The Go-side bool
// decides at code-generation time whether the gzip header and trailer are
// emitted, so there is no per-call flag to keep alive across the calls.
func emitDeflate(b *rt, gzip bool) {
	const (
		fIn  = 0
		fWs  = 1
		fOut = 2
		fRbx = 3
		fN   = 4
		fPos = 5
		// CRC scratch for the gzip trailer
		fPtr = 6
		fLen = 7
		fSum = 8
		fIdx = 9
	)
	a := b.a
	// b.routine marks the entry at the start of this builder call. Skip the
	// local subroutines, which are laid out first, and land on the prologue.
	entry := b.label()
	a.Jmp(entry)

	// ---- local subroutines ----
	lFail := b.label()
	lReserve, lByte, lPut := b.label(), b.label(), b.label()
	lLit, lLenCode, lDistCode, lHash, lInsert, lRev := b.label(), b.label(), b.label(), b.label(), b.label(), b.label()
	lCrc := emitCrcCalc(b, fPtr, fLen, fSum, fIdx)
	wsSizeOk, maxOk := b.label(), b.label()

	wl := func(reg int, off int32) { a.MovLoad(reg, x64.RBX, off) }
	ws := func(off int32, reg int) { a.MovStore(x64.RBX, off, reg) }
	wzero := func(off int32) { a.Xor(x64.RAX, x64.RAX); ws(off, x64.RAX) }
	// putHuff writes the code word just returned in rax/rdx, reversing it
	// first as RFC 1951 requires. Scratch cells keep the bit count across
	// the reversal call.
	putHuff := func() {
		ws(zV19, x64.RAX)
		ws(zV20, x64.RDX)
		a.Mov(x64.RCX, x64.RAX)
		a.Call(lRev)
		a.Mov(x64.RCX, x64.RAX)
		wl(x64.RDX, zV20)
		a.Call(lPut)
	}
	// head[h] / prev[pos] both store position+1, with 0 meaning "none".
	insertAt := func() {
		a.Mark(lInsert) // rcx = pos, rdx = hash
		ws(zV22, x64.RCX)
		ws(zV23, x64.RDX)
		a.Mov(x64.RDI, x64.RBX)
		a.AddImm(x64.RDI, zHead)
		wl(x64.RAX, zV23)
		a.ShlImm(x64.RAX, 2)
		a.Add(x64.RDI, x64.RAX)
		a.MovZX32(x64.RDX, x64.RDI, 0) // old chain head
		a.Mov(x64.RSI, x64.RBX)
		a.AddImm(x64.RSI, zPrev)
		wl(x64.RAX, zV22)
		a.ShlImm(x64.RAX, 2)
		a.Add(x64.RSI, x64.RAX)
		a.MovStore32(x64.RSI, 0, x64.RDX)
		wl(x64.RAX, zV22)
		a.AddImm(x64.RAX, 1)
		a.MovStore32(x64.RDI, 0, x64.RAX)
		a.Ret()
	}

	// Growth: rcx = required capacity. Doubles when possible, copies the
	// emitted prefix, and swaps the new buffer into the workspace.
	resDone, resAlloc := b.label(), b.label()
	a.Mark(lReserve)
	ws(zV3, x64.RCX)
	wl(x64.RAX, zOutCap)
	a.Cmp(x64.RAX, x64.RCX)
	a.Jcc(x64.AE, resDone)
	a.ShlImm(x64.RAX, 1)
	wl(x64.RDX, zV3)
	a.Cmp(x64.RAX, x64.RDX)
	a.Jcc(x64.AE, resAlloc)
	wl(x64.RAX, zV3)
	a.Mark(resAlloc)
	ws(zOutCap, x64.RAX)
	a.Mov(x64.RCX, x64.RAX)
	a.Xor(x64.RDX, x64.RDX)
	b.call("@alloc")
	ws(zV4, x64.RAX)
	wl(x64.RSI, zOut)
	wl(x64.RDI, zV4)
	wl(x64.RDX, zOutPos)
	copyBytes(b)
	wl(x64.RCX, zOut)
	b.call("@free")
	wl(x64.RAX, zV4)
	ws(zOut, x64.RAX)
	a.Mark(resDone)
	a.Ret()

	// Append one byte, rcx = value.
	a.Mark(lByte)
	ws(zV2, x64.RCX)
	wl(x64.RAX, zOutPos)
	a.AddImm(x64.RAX, 1)
	a.Mov(x64.RCX, x64.RAX)
	a.Call(lReserve)
	wl(x64.RDI, zOut)
	wl(x64.RAX, zOutPos)
	a.Add(x64.RDI, x64.RAX)
	wl(x64.RCX, zV2)
	a.MovStore8(x64.RDI, 0, x64.RCX)
	wl(x64.RAX, zOutPos)
	a.AddImm(x64.RAX, 1)
	ws(zOutPos, x64.RAX)
	a.Ret()

	// Write bits LSB-first: rcx = value, rdx = how many (0-16).
	putLoop, putDone := b.label(), b.label()
	a.Mark(lPut)
	ws(zV0, x64.RCX)
	ws(zV1, x64.RDX)
	// Place the NEW bits at bitCnt, keeping the pending low bits in place.
	wl(x64.RAX, zV0)
	wl(x64.RCX, zBitCnt)
	a.Shl(x64.RAX)
	wl(x64.RDX, zBitBuf)
	a.Or(x64.RAX, x64.RDX)
	ws(zBitBuf, x64.RAX)
	wl(x64.RAX, zBitCnt)
	wl(x64.RDX, zV1)
	a.Add(x64.RAX, x64.RDX)
	ws(zBitCnt, x64.RAX)
	a.Mark(putLoop)
	wl(x64.RAX, zBitCnt)
	a.CmpImm(x64.RAX, 8)
	a.Jcc(x64.B, putDone)
	wl(x64.RCX, zBitBuf)
	a.Mov(x64.RDX, x64.RCX)
	a.AndImm(x64.RDX, 0xFF)
	a.Mov(x64.RCX, x64.RDX)
	a.Call(lByte)
	wl(x64.RAX, zBitBuf)
	a.ShrImm(x64.RAX, 8)
	ws(zBitBuf, x64.RAX)
	wl(x64.RAX, zBitCnt)
	a.AddImm(x64.RAX, -8)
	ws(zBitCnt, x64.RAX)
	a.Jmp(putLoop)
	a.Mark(putDone)
	a.Ret()

	// Canonical fixed-Huffman codes, RFC 1951 section 3.2.6:
	// 0-143: 8 bits 0x30+s; 144-255: 9 bits 0x190+s-144;
	// 256-279: 7 bits s-256; 280-287: 8 bits 0xC0+s-280.
	lit8, lit9, lit7 := b.label(), b.label(), b.label()
	a.Mark(lLit)
	a.CmpImm(x64.RCX, 144)
	a.Jcc(x64.B, lit8)
	a.CmpImm(x64.RCX, 256)
	a.Jcc(x64.B, lit9)
	a.CmpImm(x64.RCX, 280)
	a.Jcc(x64.B, lit7)
	a.AddImm(x64.RCX, -280)
	a.AddImm(x64.RCX, 0xC0)
	a.Mov(x64.RAX, x64.RCX)
	a.MovImm(x64.RDX, 8)
	a.Ret()
	a.Mark(lit8)
	a.AddImm(x64.RCX, 0x30)
	a.Mov(x64.RAX, x64.RCX)
	a.MovImm(x64.RDX, 8)
	a.Ret()
	a.Mark(lit9)
	a.AddImm(x64.RCX, -144)
	a.AddImm(x64.RCX, 0x190)
	a.Mov(x64.RAX, x64.RCX)
	a.MovImm(x64.RDX, 9)
	a.Ret()
	a.Mark(lit7)
	a.AddImm(x64.RCX, -256)
	a.Mov(x64.RAX, x64.RCX)
	a.MovImm(x64.RDX, 7)
	a.Ret()

	// Length/distance code lookup: walk the shared RFC tables from the top
	// down, returning symbol (length code is 257+index), extra-bit count and
	// extra-bit value.
	lenLoop, lenFound, dstLoop, dstFound := b.label(), b.label(), b.label(), b.label()
	a.Mark(lLenCode)
	ws(zV8, x64.RCX)
	a.MovImm(x64.R9, 28)
	a.Mark(lenLoop)
	b.leaCell(x64.RDI, "infLenBase")
	a.Mov(x64.RAX, x64.R9)
	a.ShlImm(x64.RAX, 1)
	a.Add(x64.RDI, x64.RAX)
	a.MovZX16(x64.R10, x64.RDI, 0)
	wl(x64.RAX, zV8)
	a.Cmp(x64.RAX, x64.R10)
	a.Jcc(x64.AE, lenFound)
	a.AddImm(x64.R9, -1)
	a.Jmp(lenLoop)
	a.Mark(lenFound)
	b.leaCell(x64.RDI, "infLenExtra")
	a.Mov(x64.RAX, x64.R9)
	a.Add(x64.RDI, x64.RAX)
	a.MovZX8(x64.RDX, x64.RDI, 0)
	ws(zV10, x64.RDX)
	wl(x64.RAX, zV8)
	a.Sub(x64.RAX, x64.R10)
	ws(zV11, x64.RAX)
	a.AddImm(x64.R9, 257)
	a.Mov(x64.RAX, x64.R9)
	wl(x64.RDX, zV10)
	wl(x64.R8, zV11)
	a.Ret()

	a.Mark(lDistCode)
	ws(zV8, x64.RCX)
	a.MovImm(x64.R9, 29)
	a.Mark(dstLoop)
	b.leaCell(x64.RDI, "infDistBase")
	a.Mov(x64.RAX, x64.R9)
	a.ShlImm(x64.RAX, 1)
	a.Add(x64.RDI, x64.RAX)
	a.MovZX16(x64.R10, x64.RDI, 0)
	wl(x64.RAX, zV8)
	a.Cmp(x64.RAX, x64.R10)
	a.Jcc(x64.AE, dstFound)
	a.AddImm(x64.R9, -1)
	a.Jmp(dstLoop)
	a.Mark(dstFound)
	b.leaCell(x64.RDI, "infDistExtra")
	a.Mov(x64.RAX, x64.R9)
	a.Add(x64.RDI, x64.RAX)
	a.MovZX8(x64.RDX, x64.RDI, 0)
	ws(zV10, x64.RDX)
	wl(x64.RAX, zV8)
	a.Sub(x64.RAX, x64.R10)
	ws(zV11, x64.RAX)
	a.Mov(x64.RAX, x64.R9)
	wl(x64.RDX, zV10)
	wl(x64.R8, zV11)
	a.Ret()

	// Huffman code words enter the bit stream most-significant bit first,
	// while the stream itself is filled from the low end of each byte. Extra
	// bits and the block header are plain integers and go in as they are.
	revLoop, revDone := b.label(), b.label()
	a.Mark(lRev) // rcx = code, rdx = bit count -> rax = reversed code
	a.Xor(x64.RAX, x64.RAX)
	a.Mark(revLoop)
	a.Test(x64.RDX, x64.RDX)
	a.Jcc(x64.E, revDone)
	a.ShlImm(x64.RAX, 1)
	a.Mov(x64.R9, x64.RCX)
	a.AndImm(x64.R9, 1)
	a.Or(x64.RAX, x64.R9)
	a.ShrImm(x64.RCX, 1)
	a.AddImm(x64.RDX, -1)
	a.Jmp(revLoop)
	a.Mark(revDone)
	a.Ret()

	// A cheap three-byte rolling hash. Only the low 15 bits are used, which
	// is exactly the number of chain heads the window has.
	a.Mark(lHash)
	a.MovZX8(x64.RAX, x64.RCX, 0)
	a.ShlImm(x64.RAX, 8)
	a.MovZX8(x64.RDX, x64.RCX, 1)
	a.Or(x64.RAX, x64.RDX)
	a.ShlImm(x64.RAX, 8)
	a.MovZX8(x64.RDX, x64.RCX, 2)
	a.Or(x64.RAX, x64.RDX)
	a.AndImm(x64.RAX, 0x7FFF)
	a.Ret()

	insertAt()

	// ---- entry ----
	a.Mark(entry)
	b.prologue()
	b.put(fRbx, x64.RBX)
	b.put(fIn, x64.RCX)
	b.get(x64.RAX, fIn)
	a.MovLoad(x64.RAX, x64.RAX, BytesLen)
	b.put(fN, x64.RAX)

	// Workspace = fixed prefix + 32768 chain heads + one link per input byte.
	a.Mov(x64.RCX, x64.RAX)
	a.ShlImm(x64.RCX, 2)
	a.CmpImm(x64.RCX, 8)
	a.Jcc(x64.AE, wsSizeOk)
	a.MovImm(x64.RCX, 8)
	a.Mark(wsSizeOk)
	a.AddImm(x64.RCX, zPrev)
	a.Xor(x64.RDX, x64.RDX)
	b.call("@alloc")
	b.put(fWs, x64.RAX)
	a.Mov(x64.RBX, x64.RAX)
	wzero(zBitBuf)
	wzero(zBitCnt)
	wzero(zOutPos)
	b.get(x64.RDX, fN)
	ws(zLen, x64.RDX)
	b.get(x64.RSI, fIn)
	a.AddImm(x64.RSI, BytesBody)
	ws(zSrc, x64.RSI)

	// Clear the chain heads. Links need no clearing: a link is only ever
	// reached through a head that was previously written.
	a.Mov(x64.RDI, x64.RBX)
	a.AddImm(x64.RDI, zHead)
	a.MovImm(x64.RCX, 32768)
	a.Xor(x64.RAX, x64.RAX)
	headZero := b.label()
	a.Mark(headZero)
	a.MovStore32(x64.RDI, 0, x64.RAX)
	a.AddImm(x64.RDI, 4)
	a.AddImm(x64.RCX, -1)
	a.Jcc(x64.NE, headZero)

	// Output buffer: 1.25x the input plus slack is enough for fixed Huffman
	// even on incompressible data; lReserve still handles any surprise.
	b.get(x64.RCX, fN)
	a.Mov(x64.RDX, x64.RCX)
	a.ShrImm(x64.RDX, 2)
	a.Add(x64.RCX, x64.RDX)
	a.AddImm(x64.RCX, 64)
	ws(zOutCap, x64.RCX)
	a.Xor(x64.RDX, x64.RDX)
	b.call("@alloc")
	ws(zOut, x64.RAX)

	if gzip {
		// RFC 1952 header: magic, deflate method, no flags, no time,
		// XFL 0, OS 255 (unknown).
		for _, v := range []int64{0x1F, 0x8B, 8, 0, 0, 0, 0, 0, 0, 0xFF} {
			a.MovImm(x64.RCX, v)
			a.Call(lByte)
		}
	}

	// One final block, BTYPE=01 (fixed Huffman). Both values are written
	// LSB-first, so BTYPE's value is 1 in two bits.
	a.MovImm(x64.RCX, 1)
	a.MovImm(x64.RDX, 1)
	a.Call(lPut)
	a.MovImm(x64.RCX, 1)
	a.MovImm(x64.RDX, 2)
	a.Call(lPut)

	a.Xor(x64.RAX, x64.RAX)
	b.put(fPos, x64.RAX)

	// ---- LZ77 main loop ----
	mainTop, mainDone := b.label(), b.label()
	searchTop, searchDone, nextCand := b.label(), b.label(), b.label()
	cmpLoop, cmpDone := b.label(), b.label()
	insertHash, matchFound, emitLiteral := b.label(), b.label(), b.label()
	emitMatch, interiorTop, interiorDone, interiorNext := b.label(), b.label(), b.label(), b.label()
	a.Mark(mainTop)
	b.get(x64.RAX, fPos)
	b.get(x64.RDX, fN)
	a.Cmp(x64.RAX, x64.RDX)
	a.Jcc(x64.AE, mainDone)
	wzero(zV15) // best length
	wzero(zV16) // best distance
	a.Mov(x64.R8, x64.RDX)
	a.Sub(x64.R8, x64.RAX)
	a.CmpImm(x64.R8, 3)
	a.Jcc(x64.B, emitLiteral)

	wl(x64.RSI, zSrc)
	b.get(x64.R10, fPos)
	a.Add(x64.RSI, x64.R10)
	a.Mov(x64.RCX, x64.RSI)
	a.Call(lHash)
	ws(zV12, x64.RAX)

	// Follow the chain, capped at 128 candidates so adversarial input
	// cannot turn the encoder into a quadratic crawl.
	a.Mov(x64.RDI, x64.RBX)
	a.AddImm(x64.RDI, zHead)
	wl(x64.RAX, zV12)
	a.ShlImm(x64.RAX, 2)
	a.Add(x64.RDI, x64.RAX)
	a.MovZX32(x64.RAX, x64.RDI, 0)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, insertHash)
	a.AddImm(x64.RAX, -1)
	ws(zV13, x64.RAX)
	wzero(zV14)
	a.Mark(searchTop)
	wl(x64.RAX, zV13)
	b.get(x64.RDX, fPos)
	a.Cmp(x64.RAX, x64.RDX)
	a.Jcc(x64.AE, searchDone)
	wl(x64.RAX, zV14)
	a.CmpImm(x64.RAX, 128)
	a.Jcc(x64.AE, searchDone)
	b.get(x64.RAX, fPos)
	wl(x64.RDX, zV13)
	a.Sub(x64.RAX, x64.RDX)
	a.CmpImm(x64.RAX, 32768)
	a.Jcc(x64.A, nextCand)
	ws(zV24, x64.RAX) // distance for this candidate
	b.get(x64.RAX, fN)
	b.get(x64.RDX, fPos)
	a.Sub(x64.RAX, x64.RDX)
	a.CmpImm(x64.RAX, 258)
	a.Jcc(x64.BE, maxOk)
	a.MovImm(x64.RAX, 258)
	a.Mark(maxOk)
	ws(zV17, x64.RAX)

	wl(x64.RSI, zSrc)
	b.get(x64.RAX, fPos)
	a.Add(x64.RSI, x64.RAX)
	wl(x64.R8, zSrc)
	wl(x64.R9, zV13)
	a.Add(x64.R8, x64.R9)
	a.Xor(x64.R10, x64.R10)
	a.Mark(cmpLoop)
	wl(x64.RAX, zV17)
	a.Cmp(x64.R10, x64.RAX)
	a.Jcc(x64.AE, cmpDone)
	a.MovZX8(x64.R11, x64.RSI, 0)
	a.MovZX8(x64.R9, x64.R8, 0)
	a.Cmp(x64.R11, x64.R9)
	a.Jcc(x64.NE, cmpDone)
	a.AddImm(x64.RSI, 1)
	a.AddImm(x64.R8, 1)
	a.AddImm(x64.R10, 1)
	a.Jmp(cmpLoop)
	a.Mark(cmpDone)
	wl(x64.RAX, zV15)
	a.Cmp(x64.R10, x64.RAX)
	a.Jcc(x64.BE, nextCand)
	ws(zV15, x64.R10)
	wl(x64.RAX, zV24)
	ws(zV16, x64.RAX)
	wl(x64.RAX, zV15)
	wl(x64.RDX, zV17)
	a.Cmp(x64.RAX, x64.RDX)
	a.Jcc(x64.AE, searchDone)

	a.Mark(nextCand)
	a.Mov(x64.RDI, x64.RBX)
	a.AddImm(x64.RDI, zPrev)
	wl(x64.RAX, zV13)
	a.ShlImm(x64.RAX, 2)
	a.Add(x64.RDI, x64.RAX)
	a.MovZX32(x64.RAX, x64.RDI, 0)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, searchDone)
	a.AddImm(x64.RAX, -1)
	ws(zV13, x64.RAX)
	wl(x64.RAX, zV14)
	a.AddImm(x64.RAX, 1)
	ws(zV14, x64.RAX)
	a.Jmp(searchTop)

	a.Mark(searchDone)
	a.Mark(insertHash)
	// rdx and rcx were used by the search loop; reload both inputs.
	b.get(x64.RCX, fPos)
	wl(x64.RDX, zV12)
	a.Call(lInsert)

	wl(x64.RAX, zV15)
	a.CmpImm(x64.RAX, 3)
	a.Jcc(x64.B, emitLiteral)
	a.Jmp(matchFound)

	a.Mark(emitLiteral)
	b.get(x64.RAX, fPos)
	wl(x64.RSI, zSrc)
	a.Add(x64.RSI, x64.RAX)
	a.MovZX8(x64.RCX, x64.RSI, 0)
	a.Call(lLit)
	putHuff()
	b.get(x64.RAX, fPos)
	a.AddImm(x64.RAX, 1)
	b.put(fPos, x64.RAX)
	a.Jmp(mainTop)

	a.Mark(matchFound)
	a.Mark(emitMatch)
	wl(x64.RCX, zV15)
	a.Call(lLenCode) // rax = length symbol, rdx = extra bits, r8 = extra value
	ws(zV18, x64.RAX)
	ws(zV10, x64.RDX)
	ws(zV11, x64.R8)
	a.Mov(x64.RCX, x64.RAX)
	a.Call(lLit)
	putHuff()
	wl(x64.RCX, zV11)
	wl(x64.RDX, zV10)
	a.Call(lPut)
	wl(x64.RCX, zV16)
	a.Call(lDistCode) // rax = 5-bit distance code
	ws(zV10, x64.RDX)
	ws(zV11, x64.R8)
	a.MovImm(x64.RDX, 5)
	putHuff()
	wl(x64.RCX, zV11)
	wl(x64.RDX, zV10)
	a.Call(lPut)

	// Every position covered by the match becomes a future chain link.
	b.get(x64.RAX, fPos)
	a.AddImm(x64.RAX, 1)
	ws(zV21, x64.RAX)
	a.Mark(interiorTop)
	wl(x64.RAX, zV21)
	b.get(x64.RCX, fPos)
	wl(x64.RDX, zV15)
	a.Add(x64.RCX, x64.RDX)
	a.Cmp(x64.RAX, x64.RCX)
	a.Jcc(x64.AE, interiorDone)
	wl(x64.RAX, zV21)
	a.AddImm(x64.RAX, 3)
	b.get(x64.RDX, fN)
	a.Cmp(x64.RAX, x64.RDX)
	a.Jcc(x64.A, interiorNext)
	wl(x64.RSI, zSrc)
	wl(x64.RAX, zV21)
	a.Add(x64.RSI, x64.RAX)
	a.Mov(x64.RCX, x64.RSI)
	a.Call(lHash)
	ws(zV12, x64.RAX)
	wl(x64.RCX, zV21)
	wl(x64.RDX, zV12)
	a.Call(lInsert)
	a.Mark(interiorNext)
	wl(x64.RAX, zV21)
	a.AddImm(x64.RAX, 1)
	ws(zV21, x64.RAX)
	a.Jmp(interiorTop)
	a.Mark(interiorDone)
	b.get(x64.RAX, fPos)
	wl(x64.RDX, zV15)
	a.Add(x64.RAX, x64.RDX)
	b.put(fPos, x64.RAX)
	a.Jmp(mainTop)

	// ---- finish the stream ----
	a.Mark(mainDone)
	a.MovImm(x64.RCX, 256) // end of block
	a.Call(lLit)
	putHuff()
	// lPut always leaves fewer than eight bits pending, so one byte pads
	// the final partial byte. Zeroing both cells makes a second flush harmless.
	flushDone := b.label()
	wl(x64.RAX, zBitCnt)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, flushDone)
	wl(x64.RCX, zBitBuf)
	a.AndImm(x64.RCX, 0xFF)
	a.Call(lByte)
	wzero(zBitBuf)
	wzero(zBitCnt)
	a.Mark(flushDone)

	if gzip {
		wl(x64.RCX, zSrc)
		b.get(x64.RDX, fN)
		a.Call(lCrc)
		ws(zV26, x64.RAX)
		for range 4 {
			wl(x64.RAX, zV26)
			a.AndImm(x64.RAX, 0xFF)
			a.Mov(x64.RCX, x64.RAX)
			a.Call(lByte)
			wl(x64.RAX, zV26)
			a.ShrImm(x64.RAX, 8)
			ws(zV26, x64.RAX)
		}
		b.get(x64.RAX, fN)
		a.ShlImm(x64.RAX, 32)
		a.ShrImm(x64.RAX, 32)
		ws(zV27, x64.RAX)
		for range 4 {
			wl(x64.RAX, zV27)
			a.AndImm(x64.RAX, 0xFF)
			a.Mov(x64.RCX, x64.RAX)
			a.Call(lByte)
			wl(x64.RAX, zV27)
			a.ShrImm(x64.RAX, 8)
			ws(zV27, x64.RAX)
		}
	}

	wl(x64.RCX, zOutPos)
	b.call("@bytes_new")
	b.put(fOut, x64.RAX)
	a.Mov(x64.RDI, x64.RAX)
	a.AddImm(x64.RDI, BytesBody)
	wl(x64.RSI, zOut)
	wl(x64.RDX, zOutPos)
	copyBytes(b)
	wl(x64.RCX, zOut)
	b.call("@free")
	b.get(x64.RCX, fWs)
	b.call("@free")
	b.get(x64.RAX, fOut)
	b.get(x64.RBX, fRbx)
	b.epilogue()

	// Shared failure exit: a subroutine may still have a return address on
	// the stack, so reset rsp before releasing the two heap blocks.
	failNoOut := b.label()
	a.Mark(lFail)
	a.Mov(x64.RSP, x64.RBP)
	a.AddImm(x64.RSP, -frameSize)
	wl(x64.RAX, zOut)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, failNoOut)
	a.Mov(x64.RCX, x64.RAX)
	b.call("@free")
	a.Mark(failNoOut)
	b.get(x64.RCX, fWs)
	b.call("@free")
	b.throwWith(codeCompress, "sBadCompress")
}

// bytesDeflateCompress emits @bytes_deflate_compress: rcx = input bytes,
// rax = raw RFC 1951 stream.
func bytesDeflateCompress(b *rt) { emitDeflate(b, false) }

// bytesGzipCompress emits @bytes_gzip_compress: rcx = input bytes,
// rax = RFC 1952 gzip container.
func bytesGzipCompress(b *rt) { emitDeflate(b, true) }

// bytesDeflateDecompress emits @bytes_deflate_decompress. The existing
// @http_inflate is a complete RFC 1951 decoder that also recognises the zlib
// wrapper; a zero return means the stream was bad, which this API reports as
// code 10119 instead of a null handle.
func bytesDeflateDecompress(b *rt) {
	const fIn = 0
	a := b.a
	b.prologue()
	b.put(fIn, x64.RCX)
	b.get(x64.RAX, fIn)
	a.Test(x64.RAX, x64.RAX)
	fail := b.label()
	a.Jcc(x64.E, fail)
	b.call("@http_inflate")
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, fail)
	b.epilogue()
	a.Mark(fail)
	b.throwWith(codeCompress, "sBadCompress")
}

// bytesGzipDecompress emits @bytes_gzip_decompress: check the container,
// skip optional header fields, hand the raw deflate span to @http_inflate,
// and verify CRC32 plus ISIZE against the trailer.
func bytesGzipDecompress(b *rt) {
	const (
		fIn     = 0
		fMid    = 1
		fOut    = 2
		fP      = 3
		fN      = 4
		fSum    = 5
		fPtr    = 6
		fLen    = 7
		fIdx    = 8
		fSrc    = 10 // CRC input: unpacked bytes (fPtr stays on the container)
		fOutLen = 13 // ISIZE is the unpacked payload length, not the container length
	)
	a := b.a
	// Same layout rule as the compressor: the routine label is the first
	// byte this builder emits, so jump over the CRC subroutine below.
	entry := b.label()
	a.Jmp(entry)
	fail := b.label()
	lCrc := emitCrcCalc(b, fSrc, fLen, fSum, fIdx)
	extraDone, nameCheck, commentCheck, hcrcCheck, headerDone := b.label(), b.label(), b.label(), b.label(), b.label()
	nextNameByte, nextCommentByte, failOut, noOut, noMid := b.label(), b.label(), b.label(), b.label(), b.label()

	a.Mark(entry)
	b.prologue()
	b.put(fIn, x64.RCX)
	// Both slice slots start empty: the failure exits free whatever was built, and a slot
	// that was never written would hand @free a stale value from the previous call.
	a.Xor(x64.RAX, x64.RAX)
	b.put(fMid, x64.RAX)
	b.put(fOut, x64.RAX)
	b.get(x64.RAX, fIn)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, fail)
	a.MovLoad(x64.RDX, x64.RAX, BytesLen)
	b.put(fN, x64.RDX)
	// 10-byte header plus a 2-byte empty deflate block plus 8-byte trailer.
	a.CmpImm(x64.RDX, 20)
	a.Jcc(x64.B, fail)
	a.AddImm(x64.RAX, BytesBody)
	b.put(fPtr, x64.RAX) // fPtr temporarily holds the raw byte pointer

	// Magic, method and reserved flag bits.
	b.get(x64.RSI, fPtr)
	a.MovZX8(x64.RAX, x64.RSI, 0)
	a.CmpImm(x64.RAX, 0x1F)
	a.Jcc(x64.NE, fail)
	a.MovZX8(x64.RAX, x64.RSI, 1)
	a.CmpImm(x64.RAX, 0x8B)
	a.Jcc(x64.NE, fail)
	a.MovZX8(x64.RAX, x64.RSI, 2)
	a.CmpImm(x64.RAX, 8)
	a.Jcc(x64.NE, fail)
	a.MovZX8(x64.RAX, x64.RSI, 3)
	a.AndImm(x64.RAX, 0xE0)
	a.Jcc(x64.NE, fail)
	a.MovZX8(x64.R10, x64.RSI, 3) // FLG
	a.MovImm(x64.R9, 10)
	b.put(fP, x64.R9)

	// FEXTRA: two-byte length followed by that many bytes.
	// bit 2 is FEXTRA; test it with a shifted mask through a register
	a.Mov(x64.R9, x64.R10)
	a.AndImm(x64.R9, 4)
	a.Jcc(x64.E, nameCheck)
	b.get(x64.RDX, fP)
	a.AddImm(x64.RDX, 2)
	b.get(x64.RAX, fN)
	a.Cmp(x64.RDX, x64.RAX)
	a.Jcc(x64.A, fail)
	b.get(x64.RSI, fPtr)
	b.get(x64.RAX, fP)
	a.Add(x64.RSI, x64.RAX)
	a.MovZX8(x64.RAX, x64.RSI, 0)
	b.get(x64.R9, fP)
	a.AddImm(x64.R9, 1)
	a.MovZX8(x64.RDX, x64.RSI, 1)
	a.ShlImm(x64.RDX, 8)
	a.Or(x64.RAX, x64.RDX)
	b.get(x64.RDX, fP)
	a.AddImm(x64.RDX, 2)
	a.Add(x64.RDX, x64.RAX)
	b.put(fP, x64.RDX)
	b.get(x64.RAX, fN)
	a.Cmp(x64.RDX, x64.RAX)
	a.Jcc(x64.A, fail)
	a.Mark(extraDone)
	a.Jmp(nameCheck)

	// FNAME / FCOMMENT: both are zero-terminated.
	a.Mark(nameCheck)
	a.Mov(x64.R9, x64.R10)
	a.AndImm(x64.R9, 8)
	a.Jcc(x64.E, commentCheck)
	nameLoop := b.label()
	a.Mark(nameLoop)
	b.get(x64.RDX, fP)
	b.get(x64.RAX, fN)
	a.Cmp(x64.RDX, x64.RAX)
	a.Jcc(x64.AE, fail)
	b.get(x64.RSI, fPtr)
	b.get(x64.RAX, fP)
	a.Add(x64.RSI, x64.RAX)
	a.MovZX8(x64.RAX, x64.RSI, 0)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.NE, nextNameByte)
	b.get(x64.RDX, fP)
	a.AddImm(x64.RDX, 1)
	b.put(fP, x64.RDX)
	a.Jmp(commentCheck)
	a.Mark(nextNameByte)
	b.get(x64.RDX, fP)
	a.AddImm(x64.RDX, 1)
	b.put(fP, x64.RDX)
	a.Jmp(nameLoop)

	a.Mark(commentCheck)
	a.Mov(x64.R9, x64.R10)
	a.AndImm(x64.R9, 16)
	a.Jcc(x64.E, hcrcCheck)
	commentLoop := b.label()
	a.Mark(commentLoop)
	b.get(x64.RDX, fP)
	b.get(x64.RAX, fN)
	a.Cmp(x64.RDX, x64.RAX)
	a.Jcc(x64.AE, fail)
	b.get(x64.RSI, fPtr)
	b.get(x64.RAX, fP)
	a.Add(x64.RSI, x64.RAX)
	a.MovZX8(x64.RAX, x64.RSI, 0)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.NE, nextCommentByte)
	b.get(x64.RDX, fP)
	a.AddImm(x64.RDX, 1)
	b.put(fP, x64.RDX)
	a.Jmp(hcrcCheck)
	a.Mark(nextCommentByte)
	b.get(x64.RDX, fP)
	a.AddImm(x64.RDX, 1)
	b.put(fP, x64.RDX)
	a.Jmp(commentLoop)

	// FHCRC: two bytes, skipped (the header CRC is advisory).
	a.Mark(hcrcCheck)
	a.Mov(x64.R9, x64.R10)
	a.AndImm(x64.R9, 2)
	a.Jcc(x64.E, headerDone)
	b.get(x64.RDX, fP)
	a.AddImm(x64.RDX, 2)
	b.put(fP, x64.RDX)
	a.Mark(headerDone)
	b.get(x64.RDX, fP)
	a.AddImm(x64.RDX, 8)
	b.get(x64.RAX, fN)
	a.Cmp(x64.RDX, x64.RAX)
	a.Jcc(x64.A, fail)

	// Slice out the deflate span [p, n-8) and decode it.
	b.get(x64.RCX, fIn)
	b.get(x64.RDX, fP)
	b.get(x64.R8, fN)
	a.AddImm(x64.R8, -8)
	b.call("@bytes_slice")
	b.put(fMid, x64.RAX)
	b.get(x64.RCX, fMid)
	b.call("@http_inflate")
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, failOut)
	b.put(fOut, x64.RAX)

	// CRC32 and ISIZE both describe the unpacked payload.
	b.get(x64.RCX, fOut)
	a.MovLoad(x64.RDX, x64.RCX, BytesLen)
	b.put(fLen, x64.RDX)
	b.put(fOutLen, x64.RDX)
	a.AddImm(x64.RCX, BytesBody)
	b.put(fSrc, x64.RCX) // CRC covers the unpacked bytes, not the container
	a.Call(lCrc)
	b.put(fSum, x64.RAX)

	// Compare the four little-endian trailer bytes one at a time. fIdx is
	// free again now that the CRC subroutine has returned.
	a.Xor(x64.RAX, x64.RAX)
	b.put(fIdx, x64.RAX)
	crcCmpLoop := b.label()
	a.Mark(crcCmpLoop)
	b.get(x64.RSI, fPtr)
	b.get(x64.RAX, fN)
	a.AddImm(x64.RAX, -8)
	b.get(x64.RDX, fIdx)
	a.Add(x64.RAX, x64.RDX)
	a.Add(x64.RSI, x64.RAX)
	a.MovZX8(x64.RAX, x64.RSI, 0)
	b.get(x64.RDX, fSum)
	b.get(x64.RCX, fIdx)
	a.ShlImm(x64.RCX, 3) // byte i lives at bits 8*i
	a.Shr(x64.RDX)
	a.AndImm(x64.RDX, 0xFF)
	a.Cmp(x64.RAX, x64.RDX)
	a.Jcc(x64.NE, failOut)
	b.get(x64.RAX, fIdx)
	a.AddImm(x64.RAX, 1)
	b.put(fIdx, x64.RAX)
	a.CmpImm(x64.RAX, 4)
	a.Jcc(x64.B, crcCmpLoop)

	// ISIZE is the unpacked length modulo 2^32, stored little-endian.
	b.get(x64.RAX, fOutLen)
	a.ShlImm(x64.RAX, 32)
	a.ShrImm(x64.RAX, 32)
	b.put(fSum, x64.RAX)
	a.Xor(x64.RAX, x64.RAX)
	b.put(fIdx, x64.RAX)
	sizeCmpLoop := b.label()
	a.Mark(sizeCmpLoop)
	b.get(x64.RSI, fPtr)
	b.get(x64.RAX, fN)
	a.AddImm(x64.RAX, -4)
	b.get(x64.RDX, fIdx)
	a.Add(x64.RAX, x64.RDX)
	a.Add(x64.RSI, x64.RAX)
	a.MovZX8(x64.RAX, x64.RSI, 0)
	b.get(x64.RDX, fSum)
	b.get(x64.RCX, fIdx)
	a.ShlImm(x64.RCX, 3) // byte i lives at bits 8*i
	a.Shr(x64.RDX)
	a.AndImm(x64.RDX, 0xFF)
	a.Cmp(x64.RAX, x64.RDX)
	a.Jcc(x64.NE, failOut)
	b.get(x64.RAX, fIdx)
	a.AddImm(x64.RAX, 1)
	b.put(fIdx, x64.RAX)
	a.CmpImm(x64.RAX, 4)
	a.Jcc(x64.B, sizeCmpLoop)

	b.get(x64.RCX, fMid)
	b.call("@free")
	b.get(x64.RAX, fOut)
	b.epilogue()

	a.Mark(failOut)
	b.get(x64.RAX, fOut)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, noOut)
	a.Mov(x64.RCX, x64.RAX)
	b.call("@free")
	a.Mark(noOut)
	b.get(x64.RAX, fMid)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, noMid)
	a.Mov(x64.RCX, x64.RAX)
	b.call("@free")
	a.Mark(noMid)
	a.Mark(fail)
	b.throwWith(codeCompress, "sBadCompress")
}
