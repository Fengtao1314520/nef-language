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

// inflate.go implements @http_inflate: it unpacks a deflate-compressed response body
// (RFC 1951). Why this routine exists: winhttp's automatic decompression only recognises raw
// deflate without a wrapper, while most servers on the web send the zlib-wrapped kind (RFC
// 1950, a two-byte header and a four-byte checksum tail). Reading with the deflate flag on
// aborts mid-stream with 0x80004004. So http.go enables only the gzip flag, deflate responses
// arrive untouched, and this routine unpacks them - recognising both wrappers: if the first
// two bytes form a valid zlib header they are skipped, otherwise the stream is read as raw
// deflate from the start. gzip never comes through here: the system has already unpacked it.
// The method is the standard three parts: block header (last-block flag plus a two-bit type),
// Huffman tables (the fixed ones are filled in directly, the dynamic ones decode code lengths
// first and then build), and the symbol stream (literals go straight out, a length plus
// distance pair copies backwards). The tables use the count-by-length construction and
// reading: count[length] records how many codes have that length, symbol is sorted by length,
// and reading accumulates one bit at a time until the value falls in a length's range, then
// takes the matching symbol. The copy-back window is the output buffer itself: distances reach
// at most 32768 and the output is kept whole, so looking back suffices. Argument rcx = the
// compressed bytes block, return rax = a new unpacked bytes block; on failure it returns 0 and
// the caller (@http_body) closes the handles and throws 10110. The workspace and output buffer
// this routine allocates are freed before returning, on success and failure alike; the input
// block belongs to the caller and is only read. State lives in one heap workspace (only three
// frame slots: input block, workspace, result block); the subroutines (take bits, read symbol,
// build table, grow, emit one byte) pass values through the workspace. The bits subroutine
// leaves rsi/rdi alone, so the symbol reader can keep both table addresses in those two
// registers throughout. The failure path first resets rsp to the frame floor - subroutines
// were entered with call and their return addresses still sit on the stack, and without the
// reset the epilogue's ret would take the wrong one.
package runtime

import "neflang.org/nf/internal/x64"

// Offsets of the cells in the inflate workspace. The front holds input, output and the
// bit buffer; the middle holds the four code tables (count+symbol each for literal, distance
// and code-length, plus the dynamic block's length array and the offs used while building);
// the tail holds the scratch cells the subroutines pass values through. Every cell is eight
// bytes - symbols and counts too - a few KB extra buys every access being the same
// MovLoad/MovStore.
const (
	wIn     = 0    // start of the compressed bytes (input block + BytesBody)
	wInLen  = 8    // compressed byte count
	wInPos  = 16   // next byte to read
	wBitBuf = 24   // bit buffer (earlier-read bytes sit in the high bits)
	wBitCnt = 32   // bits currently in the buffer (less than 8 after any take)
	wOut    = 40   // output buffer
	wOutCap = 48   // its capacity
	wOutPos = 56   // bytes emitted so far
	wLitCnt = 64   // literal table count[16]
	wLitSym = 192  // literal table symbol[288]
	wDstCnt = 2496 // distance table count[16]
	wDstSym = 2624 // distance table symbol[30]
	wLens   = 2864 // dynamic block code-length array [318] (288 literals + 30 distances)
	wClCnt  = 5408 // code-length table count[16]
	wClSym  = 5536 // code-length table symbol[19]
	wOffs   = 5688 // offs[17] used while building
	wCode   = 5824 // read symbol: the accumulated code
	wFirst  = 5832 // read symbol: first code in this length's range
	wIndex  = 5840 // read symbol: cursor into symbol
	wLen    = 5848 // read symbol: current length
	wLensP  = 5856 // build table input: code-length array
	wN      = 5864 // build table input: symbol count
	wCntP   = 5872 // build table input: count
	wSymP   = 5880 // build table input: symbol
	wLeft   = 5904 // build table: remaining allowance for the integrity check
	wI      = 5912 // general-purpose cursor
	wTmp    = 5928 // scratch cell
	wTmp2   = 5936
	wTmp3   = 5944
	wLast   = 5952 // block header: last-block flag
	wType   = 5960 // block header: type
	wHlit   = 5968 // dynamic block: literal symbol count
	wHdist  = 5976 // dynamic block: distance symbol count
	wHclen  = 5984 // dynamic block: code-length symbol count
	wTotal  = 5992 // dynamic block: hlit + hdist
	wSym    = 6000 // the symbol just decoded
	wMLen   = 6008 // match length (stored blocks borrow it for LEN)
	wDist   = 6016 // match distance
	wRep    = 6024 // code-length repeat count
	wPrev   = 6032 // the previous code length to copy for repeat-16
	wBitsN  = 6040 // take-bits input: how many bits
	wSize   = 6048 // total workspace size
)

// inflate's three static tables plus one order table: the length codes' bases and extra
// bit counts, the distance codes' bases and extra bit counts, and the reading order of the
// dynamic block's code lengths. The numbers are the ones fixed in RFC 1951 section 3.2.5.
var (
	infLenBase  = []uint16{3, 4, 5, 6, 7, 8, 9, 10, 11, 13, 15, 17, 19, 23, 27, 31, 35, 43, 51, 59, 67, 83, 99, 115, 131, 163, 195, 227, 258}
	infLenExtra = []byte{0, 0, 0, 0, 0, 0, 0, 0, 1, 1, 1, 1, 2, 2, 2, 2, 3, 3, 3, 3, 4, 4, 4, 4, 5, 5, 5, 5, 0}
	infDstBase  = []uint16{1, 2, 3, 4, 5, 7, 9, 13, 17, 25, 33, 49, 65, 97, 129, 193, 257, 385, 513, 769, 1025, 1537, 2049, 3073, 4097, 6145, 8193, 12289, 16385, 24577}
	infDstExtra = []byte{0, 0, 0, 0, 1, 1, 2, 2, 3, 3, 4, 4, 5, 5, 6, 6, 7, 7, 8, 8, 9, 9, 10, 10, 11, 11, 12, 12, 13, 13}
	infClOrder  = []byte{16, 17, 18, 0, 8, 7, 9, 6, 10, 5, 11, 4, 12, 3, 13, 2, 14, 1, 15}
)

// inflateData writes the five arrays above into the data section: bases two bytes per
// cell (little-endian), extra bit counts and the order table one byte per cell.
func inflateData(put func(name string, bs []byte)) {
	u16 := func(vs []uint16) []byte {
		bs := make([]byte, 0, 2*len(vs))
		for _, v := range vs {
			bs = append(bs, byte(v), byte(v>>8))
		}
		return bs
	}
	put("infLenBase", u16(infLenBase))
	put("infLenExtra", infLenExtra)
	put("infDistBase", u16(infDstBase))
	put("infDistExtra", infDstExtra)
	put("infClOrder", infClOrder)
}

// httpInflate emits @http_inflate. Overall shape: three frame slots (input block,
// workspace, result block), all other state in the workspace; five subroutines are each a
// labelled block, entered with call and left with ret, and every failure jumps to the one
// shared tail at lFail.
func httpInflate(b *rt) {
	const (
		fIn  = 0 // input: the compressed bytes block
		fWs  = 1 // workspace
		fOut = 2 // result block
		fRbx = 3 // the caller's original rbx: this routine borrows rbx to hold the workspace pointer, returned at the tail
	)
	a := b.a

	// The workspace pointer lives in rbx: wl/ws use it directly as the base, no longer
	// fetching the address through rax, so reading/writing the workspace does not clobber
	// whatever rax is holding. rbx is in the callee-saved group; @alloc/@free/@bytes_new
	// and the system calls all leave it alone; on entry the caller's original rbx is
	// parked in a frame slot, and both tails (success and failure) restore it.
	wl := func(reg int, off int32) { a.MovLoad(reg, x64.RBX, off) }
	ws := func(off int32, reg int) { a.MovStore(x64.RBX, off, reg) }
	wl2 := func(r1 int, o1 int32, r2 int, o2 int32) {
		wl(r1, o1)
		wl(r2, o2)
	}
	wzero := func(off int32) {
		a.Xor(x64.RAX, x64.RAX)
		ws(off, x64.RAX)
	}

	lBits := b.label()      // rcx = how many bits -> rax = value; leaves rsi/rdi alone
	lDecode := b.label()    // rcx = count, rdx = symbol -> rax = symbol
	lConstruct := b.label() // rcx = code lengths, rdx = count, r8 = count, r9 = symbol
	lReserve := b.label()   // rcx = capacity needed: doubles and copies once if short
	lOutByte := b.label()   // rcx = one byte: append to output
	lFail := b.label()

	b.prologue()
	b.put(fRbx, x64.RBX)
	b.put(fIn, x64.RCX)
	a.MovImm(x64.RCX, wSize)
	a.Xor(x64.RDX, x64.RDX)
	b.call("@alloc")
	b.put(fWs, x64.RAX)
	a.Mov(x64.RBX, x64.RAX) // workspace pointer lives in rbx
	wzero(wOut)             // the failure tail checks whether this is 0 to decide whether to free

	// Input: the bytes after the block header.
	b.get(x64.RAX, fIn)
	a.LeaMem(x64.RDX, x64.RAX, BytesBody)
	ws(wIn, x64.RDX)
	b.get(x64.RAX, fIn)
	a.MovLoad(x64.RAX, x64.RAX, BytesLen)
	ws(wInLen, x64.RAX)
	wzero(wInPos)
	wzero(wBitBuf)
	wzero(wBitCnt)
	wzero(wOutPos)

	// zlib wrapper detection: the low four bits of the first byte are 8 (deflate method),
	// and the two-byte value is divisible by 31 (RFC 1950's check). On a match, skip those
	// two bytes; if bit 5 of FLG also carries the dictionary flag, skip four more bytes.
	// Otherwise treat it as raw deflate.
	hdrDone := b.label()
	posSet := b.label()
	wl(x64.RAX, wInLen)
	a.CmpImm(x64.RAX, 2)
	a.Jcc(x64.B, hdrDone)
	wl(x64.RDI, wIn)
	a.MovZX8(x64.RCX, x64.RDI, 0)
	a.MovZX8(x64.RDX, x64.RDI, 1)
	a.Mov(x64.RAX, x64.RCX)
	a.AndImm(x64.RAX, 15)
	a.CmpImm(x64.RAX, 8)
	a.Jcc(x64.NE, hdrDone)
	a.ShlImm(x64.RCX, 8)
	a.Or(x64.RCX, x64.RDX)
	a.Mov(x64.RAX, x64.RCX)
	a.Xor(x64.RDX, x64.RDX)
	a.MovImm(x64.R8, 31)
	a.Div1(x64.R8)
	a.Test(x64.RDX, x64.RDX)
	a.Jcc(x64.NE, hdrDone)
	wl(x64.RDI, wIn)
	a.MovZX8(x64.RDX, x64.RDI, 1)
	a.MovImm(x64.RAX, 2)
	a.AndImm(x64.RDX, 0x20)
	a.Jcc(x64.E, posSet)
	// A preset dictionary is not available here, and the stream cannot be decoded without
	// it; skipping the dictionary id and carrying on would return wrong bytes.
	a.Jmp(lFail)
	a.Mark(posSet)
	ws(wInPos, x64.RAX)
	a.Mark(hdrDone)

	// The output buffer starts at 8192 bytes and doubles when short (same path as @http_body).
	a.MovImm(x64.RCX, httpFirst)
	a.Xor(x64.RDX, x64.RDX)
	b.call("@alloc")
	ws(wOut, x64.RAX)
	a.MovImm(x64.RAX, httpFirst)
	ws(wOutCap, x64.RAX)

	blockTop := b.label()
	stored := b.label()
	fixed := b.label()
	dynamic := b.label()
	blockEnd := b.label()

	// Block header: one bit "is this the last block", two bits for the type.
	a.Mark(blockTop)
	a.MovImm(x64.RCX, 1)
	a.Call(lBits)
	ws(wLast, x64.RAX)
	a.MovImm(x64.RCX, 2)
	a.Call(lBits)
	ws(wType, x64.RAX)
	wl(x64.RAX, wType)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, stored)
	a.CmpImm(x64.RAX, 1)
	a.Jcc(x64.E, fixed)
	a.CmpImm(x64.RAX, 2)
	a.Jcc(x64.E, dynamic)
	a.Jmp(lFail) // type 3 is undefined

	// Type 0: stored. Zeroing the bit buffer aligns to a byte boundary (the bits routine
	// guarantees fewer than eight bits remain after any take, so what is cleared is the
	// leftover bits of the current byte); then LEN and NLEN are two 16-bit values that are
	// each other's complement, and LEN bytes are read one at a time.
	storedLoop := b.label()
	a.Mark(stored)
	wzero(wBitBuf)
	wzero(wBitCnt)
	a.MovImm(x64.RCX, 16)
	a.Call(lBits)
	ws(wMLen, x64.RAX)
	a.MovImm(x64.RCX, 16)
	a.Call(lBits)
	ws(wTmp, x64.RAX)
	wl2(x64.RAX, wMLen, x64.RCX, wTmp)
	a.Xor(x64.RAX, x64.RCX)
	a.MovImm(x64.RCX, 0xFFFF)
	a.Cmp(x64.RAX, x64.RCX)
	a.Jcc(x64.NE, lFail)
	a.Mark(storedLoop)
	wl(x64.RAX, wMLen)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, blockEnd)
	a.MovImm(x64.RCX, 8)
	a.Call(lBits)
	a.Mov(x64.RCX, x64.RAX)
	a.Call(lOutByte)
	wl(x64.RAX, wMLen)
	a.AddImm(x64.RAX, -1)
	ws(wMLen, x64.RAX)
	a.Jmp(storedLoop)

	// Type 1: fixed tables. The code lengths are four hardcoded runs, filled into the length
	// array and then built through the same path as the dynamic tables.
	fill := func(from, to, val int) {
		top := b.label()
		b.get(x64.RDI, fWs)
		a.AddImm(x64.RDI, wLens+int32(from*8))
		a.MovImm(x64.RCX, int64(to-from))
		a.MovImm(x64.RAX, int64(val))
		a.Mark(top)
		a.MovStore(x64.RDI, 0, x64.RAX)
		a.AddImm(x64.RDI, 8)
		a.AddImm(x64.RCX, -1)
		a.Test(x64.RCX, x64.RCX)
		a.Jcc(x64.NE, top)
	}
	constructBoth := b.label()
	constructDist := b.label()
	a.Mark(fixed)
	fill(0, 144, 8)
	fill(144, 256, 9)
	fill(256, 280, 7)
	fill(280, 288, 8)
	fill(288, 318, 5)
	// The fixed tables' symbol counts are hardcoded 288 and 30: written into the dynamic
	// block's two cells so the build-table code below is shared (both literal and distance).
	a.MovImm(x64.RAX, 288)
	ws(wHlit, x64.RAX)
	a.MovImm(x64.RAX, 30)
	ws(wHdist, x64.RAX)
	a.Jmp(constructBoth)

	// Type 2: dynamic tables. Read three counts, then read the code-lengths' code lengths in
	// order-table order, build the code-length table, use it to decode all code lengths
	// (16/17/18 are three kinds of repeat), and finally build the literal and distance tables.
	clTop, clDone := b.label(), b.label()
	lenTop, lenDone := b.label(), b.label()
	lenLiteral, len16, len17, lenFill, lenNext := b.label(), b.label(), b.label(), b.label(), b.label()
	fillLoop := b.label()
	a.Mark(dynamic)
	a.MovImm(x64.RCX, 5)
	a.Call(lBits)
	a.AddImm(x64.RAX, 257)
	ws(wHlit, x64.RAX)
	a.CmpImm(x64.RAX, 286)
	a.Jcc(x64.A, lFail)
	a.MovImm(x64.RCX, 5)
	a.Call(lBits)
	a.AddImm(x64.RAX, 1)
	ws(wHdist, x64.RAX)
	a.CmpImm(x64.RAX, 30)
	a.Jcc(x64.A, lFail)
	a.MovImm(x64.RCX, 4)
	a.Call(lBits)
	a.AddImm(x64.RAX, 4)
	ws(wHclen, x64.RAX)
	// Zero the length array (318 cells).
	b.get(x64.RDI, fWs)
	a.AddImm(x64.RDI, wLens)
	a.MovImm(x64.RCX, 318)
	a.Xor(x64.RAX, x64.RAX)
	zeroLens := b.label()
	a.Mark(zeroLens)
	a.MovStore(x64.RDI, 0, x64.RAX)
	a.AddImm(x64.RDI, 8)
	a.AddImm(x64.RCX, -1)
	a.Test(x64.RCX, x64.RCX)
	a.Jcc(x64.NE, zeroLens)
	wzero(wI)
	a.Mark(clTop)
	wl2(x64.RAX, wI, x64.RCX, wHclen)
	a.Cmp(x64.RAX, x64.RCX)
	a.Jcc(x64.AE, clDone)
	a.MovImm(x64.RCX, 3)
	a.Call(lBits)
	ws(wTmp, x64.RAX)
	b.leaCell(x64.RDI, "infClOrder")
	wl(x64.RAX, wI)
	a.Add(x64.RDI, x64.RAX)
	a.MovZX8(x64.RDX, x64.RDI, 0)
	b.get(x64.RDI, fWs)
	a.Mov(x64.RAX, x64.RDX)
	a.ShlImm(x64.RAX, 3)
	a.AddImm(x64.RAX, wLens)
	a.Add(x64.RDI, x64.RAX)
	wl(x64.RAX, wTmp)
	a.MovStore(x64.RDI, 0, x64.RAX)
	wl(x64.RAX, wI)
	a.AddImm(x64.RAX, 1)
	ws(wI, x64.RAX)
	a.Jmp(clTop)
	a.Mark(clDone)
	b.get(x64.RCX, fWs)
	a.AddImm(x64.RCX, wLens)
	a.MovImm(x64.RDX, 19)
	b.get(x64.R8, fWs)
	a.AddImm(x64.R8, wClCnt)
	b.get(x64.R9, fWs)
	a.AddImm(x64.R9, wClSym)
	a.Call(lConstruct)
	wl2(x64.RAX, wHlit, x64.RCX, wHdist)
	a.Add(x64.RAX, x64.RCX)
	ws(wTotal, x64.RAX)
	wzero(wI)
	a.Mark(lenTop)
	wl2(x64.RAX, wI, x64.RCX, wTotal)
	a.Cmp(x64.RAX, x64.RCX)
	a.Jcc(x64.AE, lenDone)
	b.get(x64.RCX, fWs)
	a.AddImm(x64.RCX, wClCnt)
	b.get(x64.RDX, fWs)
	a.AddImm(x64.RDX, wClSym)
	a.Call(lDecode)
	ws(wSym, x64.RAX)
	a.CmpImm(x64.RAX, 16)
	a.Jcc(x64.B, lenLiteral)
	a.Jcc(x64.E, len16)
	a.CmpImm(x64.RAX, 17)
	a.Jcc(x64.E, len17)
	// 18: repeat zero 11 to 138 times.
	a.MovImm(x64.RCX, 7)
	a.Call(lBits)
	a.AddImm(x64.RAX, 11)
	ws(wRep, x64.RAX)
	wzero(wPrev)
	a.Jmp(lenFill)
	a.Mark(len17)
	a.MovImm(x64.RCX, 3)
	a.Call(lBits)
	a.AddImm(x64.RAX, 3)
	ws(wRep, x64.RAX)
	wzero(wPrev)
	a.Jmp(lenFill)
	a.Mark(len16)
	wl(x64.RAX, wI)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, lFail) // the first symbol is repeat-16: there is no previous one to copy
	b.get(x64.RDI, fWs)
	a.AddImm(x64.RDI, wLens)
	wl(x64.RAX, wI)
	a.AddImm(x64.RAX, -1)
	a.ShlImm(x64.RAX, 3)
	a.Add(x64.RDI, x64.RAX)
	a.MovLoad(x64.RAX, x64.RDI, 0)
	ws(wPrev, x64.RAX)
	a.MovImm(x64.RCX, 2)
	a.Call(lBits)
	a.AddImm(x64.RAX, 3)
	ws(wRep, x64.RAX)
	a.Mark(lenFill)
	wl2(x64.RAX, wI, x64.RCX, wRep)
	a.Add(x64.RAX, x64.RCX)
	wl(x64.RDX, wTotal)
	a.Cmp(x64.RAX, x64.RDX)
	a.Jcc(x64.A, lFail) // the repeat runs past the total
	a.Mark(fillLoop)
	wl(x64.RAX, wRep)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, lenNext)
	b.get(x64.RDI, fWs)
	a.AddImm(x64.RDI, wLens)
	wl(x64.RAX, wI)
	a.ShlImm(x64.RAX, 3)
	a.Add(x64.RDI, x64.RAX)
	wl(x64.RAX, wPrev)
	a.MovStore(x64.RDI, 0, x64.RAX)
	wl(x64.RAX, wI)
	a.AddImm(x64.RAX, 1)
	ws(wI, x64.RAX)
	wl(x64.RAX, wRep)
	a.AddImm(x64.RAX, -1)
	ws(wRep, x64.RAX)
	a.Jmp(fillLoop)
	a.Mark(lenLiteral)
	b.get(x64.RDI, fWs)
	a.AddImm(x64.RDI, wLens)
	wl(x64.RAX, wI)
	a.ShlImm(x64.RAX, 3)
	a.Add(x64.RDI, x64.RAX)
	wl(x64.RAX, wSym)
	a.MovStore(x64.RDI, 0, x64.RAX)
	wl(x64.RAX, wI)
	a.AddImm(x64.RAX, 1)
	ws(wI, x64.RAX)
	a.Mark(lenNext)
	a.Jmp(lenTop)
	a.Mark(lenDone)
	// The end-of-block symbol (256) must have a code, otherwise this block can never terminate.
	b.get(x64.RDI, fWs)
	a.MovLoad(x64.RAX, x64.RDI, wLens+256*8)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, lFail)
	a.Mark(constructBoth)
	b.get(x64.RCX, fWs)
	a.AddImm(x64.RCX, wLens)
	wl(x64.RDX, wHlit)
	b.get(x64.R8, fWs)
	a.AddImm(x64.R8, wLitCnt)
	b.get(x64.R9, fWs)
	a.AddImm(x64.R9, wLitSym)
	a.Call(lConstruct)
	a.Mark(constructDist)
	b.get(x64.RCX, fWs)
	a.AddImm(x64.RCX, wLens)
	wl(x64.RAX, wHlit)
	a.ShlImm(x64.RAX, 3)
	a.Add(x64.RCX, x64.RAX)
	wl(x64.RDX, wHdist)
	b.get(x64.R8, fWs)
	a.AddImm(x64.R8, wDstCnt)
	b.get(x64.R9, fWs)
	a.AddImm(x64.R9, wDstSym)
	a.Call(lConstruct)

	// Symbol stream: below 256 is a literal, 256 is the block end, 257-285 are length codes
	// - look up the base plus extra bits to get the length, then read a distance code the
	// same way to get the distance, and copy that span backwards.
	codes := b.label()
	codeLit, codeNext := b.label(), b.label()
	copyLoop, matchDone := b.label(), b.label()
	a.Mark(codes)
	b.get(x64.RCX, fWs)
	a.AddImm(x64.RCX, wLitCnt)
	b.get(x64.RDX, fWs)
	a.AddImm(x64.RDX, wLitSym)
	a.Call(lDecode)
	ws(wSym, x64.RAX)
	a.CmpImm(x64.RAX, 256)
	a.Jcc(x64.B, codeLit)
	a.Jcc(x64.E, blockEnd)
	a.AddImm(x64.RAX, -257)
	a.CmpImm(x64.RAX, 29)
	a.Jcc(x64.AE, lFail)
	ws(wTmp, x64.RAX)
	b.leaCell(x64.RDI, "infLenExtra")
	wl(x64.RAX, wTmp)
	a.Add(x64.RDI, x64.RAX)
	a.MovZX8(x64.RCX, x64.RDI, 0)
	ws(wTmp2, x64.RCX)
	b.leaCell(x64.RDI, "infLenBase")
	wl(x64.RAX, wTmp)
	a.ShlImm(x64.RAX, 1)
	a.Add(x64.RDI, x64.RAX)
	a.MovZX16(x64.RDX, x64.RDI, 0)
	ws(wMLen, x64.RDX)
	wl(x64.RCX, wTmp2)
	a.Call(lBits)
	wl(x64.RCX, wMLen)
	a.Add(x64.RAX, x64.RCX)
	ws(wMLen, x64.RAX)
	b.get(x64.RCX, fWs)
	a.AddImm(x64.RCX, wDstCnt)
	b.get(x64.RDX, fWs)
	a.AddImm(x64.RDX, wDstSym)
	a.Call(lDecode)
	a.CmpImm(x64.RAX, 30)
	a.Jcc(x64.AE, lFail)
	ws(wTmp, x64.RAX)
	b.leaCell(x64.RDI, "infDistExtra")
	wl(x64.RAX, wTmp)
	a.Add(x64.RDI, x64.RAX)
	a.MovZX8(x64.RCX, x64.RDI, 0)
	ws(wTmp2, x64.RCX)
	b.leaCell(x64.RDI, "infDistBase")
	wl(x64.RAX, wTmp)
	a.ShlImm(x64.RAX, 1)
	a.Add(x64.RDI, x64.RAX)
	a.MovZX16(x64.RDX, x64.RDI, 0)
	ws(wDist, x64.RDX)
	wl(x64.RCX, wTmp2)
	a.Call(lBits)
	wl(x64.RCX, wDist)
	a.Add(x64.RAX, x64.RCX)
	ws(wDist, x64.RAX)
	wl2(x64.RAX, wDist, x64.RCX, wOutPos)
	a.Cmp(x64.RAX, x64.RCX)
	a.Jcc(x64.A, lFail) // the distance is farther than what has been emitted: nothing to copy
	wl2(x64.RCX, wOutPos, x64.RAX, wMLen)
	a.Add(x64.RCX, x64.RAX)
	a.Call(lReserve)
	wl(x64.RSI, wOut)
	wl(x64.RAX, wOutPos)
	a.Add(x64.RSI, x64.RAX)
	wl(x64.RAX, wDist)
	a.Sub(x64.RSI, x64.RAX)
	wl(x64.RDI, wOut)
	wl(x64.RAX, wOutPos)
	a.Add(x64.RDI, x64.RAX)
	wl(x64.RCX, wMLen)
	a.Mark(copyLoop)
	a.Test(x64.RCX, x64.RCX)
	a.Jcc(x64.E, matchDone)
	a.MovLoad8(x64.RAX, x64.RSI, 0)
	a.MovStore8(x64.RDI, 0, x64.RAX)
	a.AddImm(x64.RSI, 1)
	a.AddImm(x64.RDI, 1)
	a.AddImm(x64.RCX, -1)
	a.Jmp(copyLoop)
	a.Mark(matchDone)
	// The copied span also counts as emitted: advance the cursor by the match length.
	wl(x64.RAX, wOutPos)
	wl(x64.RCX, wMLen)
	a.Add(x64.RAX, x64.RCX)
	ws(wOutPos, x64.RAX)
	a.Jmp(codeNext)
	a.Mark(codeLit)
	wl(x64.RCX, wSym)
	a.Call(lOutByte)
	a.Mark(codeNext)
	a.Jmp(codes)

	// Block end: if not the last block, read the next one; if it is the last, pack the output into a bytes block.
	a.Mark(blockEnd)
	wl(x64.RAX, wLast)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, blockTop)
	wl(x64.RCX, wOutPos)
	b.call("@bytes_new")
	b.put(fOut, x64.RAX)
	a.Mov(x64.RDI, x64.RAX)
	a.AddImm(x64.RDI, BytesBody)
	wl(x64.RSI, wOut)
	wl(x64.RDX, wOutPos)
	copyBytes(b)
	wl(x64.RCX, wOut)
	b.call("@free")
	b.get(x64.RCX, fWs)
	b.call("@free")
	b.get(x64.RAX, fOut)
	b.get(x64.RBX, fRbx) // restore the caller's rbx
	b.epilogue()

	// ---- subroutines ----

	// Take bits: rcx = count (0-16), rax = value. If the buffer is short, top it up one
	// byte at a time until enough; if the input is exhausted and more is needed, fail.
	// After any take the buffer holds fewer than eight bits - stored blocks rely on this
	// to align to a byte boundary. Leaves rsi/rdi alone.
	bitsNeed, bitsHave, bitsZero := b.label(), b.label(), b.label()
	a.Mark(lBits)
	a.Test(x64.RCX, x64.RCX)
	a.Jcc(x64.E, bitsZero)
	ws(wBitsN, x64.RCX)
	a.Mark(bitsNeed)
	wl(x64.RDX, wBitCnt)
	wl(x64.RCX, wBitsN)
	a.Cmp(x64.RDX, x64.RCX)
	a.Jcc(x64.AE, bitsHave)
	wl(x64.RAX, wInPos)
	a.Mov(x64.R8, x64.RAX)
	wl(x64.RCX, wInLen)
	a.Cmp(x64.R8, x64.RCX)
	a.Jcc(x64.AE, lFail)
	wl(x64.R9, wIn)
	a.Add(x64.R9, x64.R8)
	a.MovZX8(x64.R10, x64.R9, 0)
	wl(x64.R11, wBitBuf)
	a.Mov(x64.RCX, x64.RDX)
	a.Shl(x64.R10)
	a.Or(x64.R11, x64.R10)
	ws(wBitBuf, x64.R11)
	a.AddImm(x64.RDX, 8)
	ws(wBitCnt, x64.RDX)
	a.Mov(x64.RAX, x64.R8)
	a.AddImm(x64.RAX, 1)
	ws(wInPos, x64.RAX)
	a.Jmp(bitsNeed)
	a.Mark(bitsHave)
	wl(x64.R8, wBitBuf)
	wl(x64.RCX, wBitsN)
	a.MovImm(x64.R9, 1)
	a.Shl(x64.R9)
	a.AddImm(x64.R9, -1)
	a.Mov(x64.R10, x64.R8)
	a.And(x64.R10, x64.R9)
	a.Shr(x64.R8)
	ws(wBitBuf, x64.R8)
	wl(x64.RDX, wBitCnt)
	wl(x64.RCX, wBitsN)
	a.Sub(x64.RDX, x64.RCX)
	ws(wBitCnt, x64.RDX)
	a.Mov(x64.RAX, x64.R10)
	a.Ret()
	a.Mark(bitsZero)
	a.Xor(x64.RAX, x64.RAX)
	a.Ret()

	// Read symbol: rcx = count, rdx = symbol. Accumulate the code one bit at a time;
	// when code-count < first it falls in the current length's range, and the symbol is
	// symbol[index + code - first]. If fifteen bits fall in no range, fail. The two table
	// addresses live in rsi/rdi - the bits routine leaves them alone.
	decLoop, decHit := b.label(), b.label()
	a.Mark(lDecode)
	a.Mov(x64.RSI, x64.RCX)
	a.Mov(x64.RDI, x64.RDX)
	wzero(wCode)
	wzero(wFirst)
	wzero(wIndex)
	a.MovImm(x64.RAX, 1)
	ws(wLen, x64.RAX)
	a.Mark(decLoop)
	wl(x64.RAX, wLen)
	a.CmpImm(x64.RAX, 15)
	a.Jcc(x64.A, lFail)
	a.MovImm(x64.RCX, 1)
	a.Call(lBits)
	wl(x64.RCX, wCode)
	a.Or(x64.RCX, x64.RAX)
	ws(wCode, x64.RCX)
	wl(x64.RAX, wLen)
	a.ShlImm(x64.RAX, 3)
	a.Add(x64.RAX, x64.RSI)
	a.MovLoad(x64.RDX, x64.RAX, 0) // count[length]
	wl(x64.RCX, wCode)
	a.Sub(x64.RCX, x64.RDX)
	wl(x64.R8, wFirst)
	a.Cmp(x64.RCX, x64.R8)
	a.Jcc(x64.L, decHit)
	wl(x64.RAX, wIndex)
	a.Add(x64.RAX, x64.RDX)
	ws(wIndex, x64.RAX)
	wl(x64.RAX, wFirst)
	a.Add(x64.RAX, x64.RDX)
	a.ShlImm(x64.RAX, 1)
	ws(wFirst, x64.RAX)
	wl(x64.RAX, wCode)
	a.ShlImm(x64.RAX, 1)
	ws(wCode, x64.RAX)
	wl(x64.RAX, wLen)
	a.AddImm(x64.RAX, 1)
	ws(wLen, x64.RAX)
	a.Jmp(decLoop)
	a.Mark(decHit)
	wl(x64.RCX, wCode)
	wl(x64.R8, wFirst)
	a.Sub(x64.RCX, x64.R8)
	wl(x64.RAX, wIndex)
	a.Add(x64.RAX, x64.RCX)
	a.ShlImm(x64.RAX, 3)
	a.Add(x64.RAX, x64.RDI)
	a.MovLoad(x64.RAX, x64.RAX, 0)
	a.Ret()

	// Build table: rcx = code-length array, rdx = symbol count, r8 = count, r9 = symbol.
	// First count how many codes have each length; all zeros means there is no table (allowed
	// for the distance table); the allowance check (left doubles each length step then
	// subtracts that length's count) going negative means over-subscribed, fail. A positive
	// remainder is an "incomplete" table, not rejected (the fixed distance table is born
	// that way); then sort symbol by length.
	zeroCnt, countLoop, countDone, countNext := b.label(), b.label(), b.label(), b.label()
	leftLoop, leftDone, offsInit := b.label(), b.label(), b.label()
	offsLoop, offsDone := b.label(), b.label()
	symLoop, symNext, constructRet := b.label(), b.label(), b.label()
	a.Mark(lConstruct)
	ws(wLensP, x64.RCX)
	ws(wN, x64.RDX)
	ws(wCntP, x64.R8)
	ws(wSymP, x64.R9)
	wl(x64.RDI, wCntP)
	a.Xor(x64.RAX, x64.RAX)
	a.MovImm(x64.RCX, 16)
	a.Mark(zeroCnt)
	a.MovStore(x64.RDI, 0, x64.RAX)
	a.AddImm(x64.RDI, 8)
	a.AddImm(x64.RCX, -1)
	a.Test(x64.RCX, x64.RCX)
	a.Jcc(x64.NE, zeroCnt)
	wzero(wI)
	a.Mark(countLoop)
	wl2(x64.RAX, wI, x64.RCX, wN)
	a.Cmp(x64.RAX, x64.RCX)
	a.Jcc(x64.AE, countDone)
	wl(x64.RDI, wLensP)
	wl(x64.RAX, wI)
	a.ShlImm(x64.RAX, 3)
	a.Add(x64.RDI, x64.RAX)
	a.MovLoad(x64.RDX, x64.RDI, 0) // this symbol's code length
	wl(x64.RDI, wCntP)
	a.Mov(x64.RAX, x64.RDX)
	a.ShlImm(x64.RAX, 3)
	a.Add(x64.RDI, x64.RAX)
	a.MovLoad(x64.RAX, x64.RDI, 0)
	a.AddImm(x64.RAX, 1)
	a.MovStore(x64.RDI, 0, x64.RAX)
	a.Mark(countNext)
	wl(x64.RAX, wI)
	a.AddImm(x64.RAX, 1)
	ws(wI, x64.RAX)
	a.Jmp(countLoop)
	a.Mark(countDone)
	wl(x64.RDI, wCntP)
	a.MovLoad(x64.RAX, x64.RDI, 0)
	wl(x64.RCX, wN)
	a.Cmp(x64.RAX, x64.RCX)
	a.Jcc(x64.E, constructRet) // all zeros: no table
	a.MovImm(x64.RAX, 1)
	ws(wLeft, x64.RAX)
	a.MovImm(x64.RAX, 1)
	ws(wI, x64.RAX)
	a.Mark(leftLoop)
	wl(x64.RAX, wI)
	a.CmpImm(x64.RAX, 15)
	a.Jcc(x64.A, leftDone)
	wl(x64.RAX, wLeft)
	a.ShlImm(x64.RAX, 1)
	ws(wLeft, x64.RAX)
	wl(x64.RDI, wCntP)
	wl(x64.RAX, wI)
	a.ShlImm(x64.RAX, 3)
	a.Add(x64.RDI, x64.RAX)
	a.MovLoad(x64.RDX, x64.RDI, 0)
	wl(x64.RAX, wLeft)
	a.Sub(x64.RAX, x64.RDX)
	ws(wLeft, x64.RAX)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.S, lFail) // over-subscribed
	wl(x64.RAX, wI)
	a.AddImm(x64.RAX, 1)
	ws(wI, x64.RAX)
	a.Jmp(leftLoop)
	a.Mark(leftDone)
	// left>0 is an "incomplete" code table: the fixed distance table (30 five-bit codes) is
	// born that way, and RFC 1951 allows it. Incomplete is not rejected - if a code in the
	// unused range is actually read, the symbol reader's fifteen bits will fall in no range
	// and fail on their own. Only "over-subscribed" (left<0) is blocked here, already caught
	// in the loop above.
	a.Mark(offsInit)
	b.get(x64.RDI, fWs)
	a.AddImm(x64.RDI, wOffs)
	a.Xor(x64.RAX, x64.RAX)
	a.MovStore(x64.RDI, 8, x64.RAX) // offs[1] = 0
	a.MovImm(x64.RCX, 1)
	a.Mark(offsLoop)
	a.CmpImm(x64.RCX, 14)
	a.Jcc(x64.A, offsDone)
	a.Mov(x64.RAX, x64.RCX)
	a.ShlImm(x64.RAX, 3)
	a.Mov(x64.R8, x64.RDI)
	a.Add(x64.R8, x64.RAX)
	a.MovLoad(x64.R9, x64.R8, 0) // offs[len]
	a.Mov(x64.R10, x64.RCX)
	a.ShlImm(x64.R10, 3)
	wl(x64.R11, wCntP)
	a.Add(x64.R11, x64.R10)
	a.MovLoad(x64.R10, x64.R11, 0) // count[len]
	a.Add(x64.R9, x64.R10)
	a.Mov(x64.RAX, x64.RCX)
	a.AddImm(x64.RAX, 1)
	a.ShlImm(x64.RAX, 3)
	a.Add(x64.RAX, x64.RDI)
	a.MovStore(x64.RAX, 0, x64.R9) // offs[len+1]
	a.AddImm(x64.RCX, 1)
	a.Jmp(offsLoop)
	a.Mark(offsDone)
	wzero(wI)
	a.Mark(symLoop)
	wl2(x64.RAX, wI, x64.RCX, wN)
	a.Cmp(x64.RAX, x64.RCX)
	a.Jcc(x64.AE, constructRet)
	wl(x64.RDI, wLensP)
	wl(x64.RAX, wI)
	a.ShlImm(x64.RAX, 3)
	a.Add(x64.RDI, x64.RAX)
	a.MovLoad(x64.RDX, x64.RDI, 0)
	a.Test(x64.RDX, x64.RDX)
	a.Jcc(x64.E, symNext)
	b.get(x64.RDI, fWs)
	a.AddImm(x64.RDI, wOffs)
	a.Mov(x64.RAX, x64.RDX)
	a.ShlImm(x64.RAX, 3)
	a.Add(x64.RDI, x64.RAX)
	a.MovLoad(x64.R8, x64.RDI, 0) // offs[code length]
	a.Mov(x64.R9, x64.R8)
	a.AddImm(x64.R9, 1)
	a.MovStore(x64.RDI, 0, x64.R9)
	wl(x64.RDI, wSymP)
	a.Mov(x64.RAX, x64.R8)
	a.ShlImm(x64.RAX, 3)
	a.Add(x64.RDI, x64.RAX)
	wl(x64.RAX, wI)
	a.MovStore(x64.RDI, 0, x64.RAX)
	a.Mark(symNext)
	wl(x64.RAX, wI)
	a.AddImm(x64.RAX, 1)
	ws(wI, x64.RAX)
	a.Jmp(symLoop)
	a.Mark(constructRet)
	a.Ret()

	// Growth: rcx = required total capacity. If it is enough, return at once; otherwise take the larger of "double" and the requested size,
	// allocate a new buffer, copy over the bytes already emitted, and free the old one.
	reserveCap, reserveRet := b.label(), b.label()
	a.Mark(lReserve)
	wl(x64.RAX, wOutCap)
	a.Cmp(x64.RAX, x64.RCX)
	a.Jcc(x64.AE, reserveRet)
	ws(wTmp3, x64.RCX)
	a.ShlImm(x64.RAX, 1)
	a.Cmp(x64.RAX, x64.RCX)
	a.Jcc(x64.AE, reserveCap)
	wl(x64.RAX, wTmp3)
	a.Mark(reserveCap)
	ws(wOutCap, x64.RAX)
	a.Mov(x64.RCX, x64.RAX)
	a.Xor(x64.RDX, x64.RDX)
	b.call("@alloc")
	ws(wTmp2, x64.RAX)
	wl(x64.RSI, wOut)
	wl(x64.RDI, wTmp2)
	wl(x64.RDX, wOutPos)
	copyBytes(b)
	wl(x64.RCX, wOut)
	b.call("@free")
	wl(x64.RAX, wTmp2)
	ws(wOut, x64.RAX)
	a.Mark(reserveRet)
	a.Ret()

	// Emit one byte: rcx = value. Ensure room first, then store it and advance the cursor.
	a.Mark(lOutByte)
	ws(wTmp, x64.RCX)
	wl(x64.RCX, wOutPos)
	a.AddImm(x64.RCX, 1)
	a.Call(lReserve)
	wl(x64.RDI, wOut)
	wl(x64.RAX, wOutPos)
	a.Add(x64.RDI, x64.RAX)
	wl(x64.RCX, wTmp)
	a.MovStore8(x64.RDI, 0, x64.RCX)
	wl(x64.RAX, wOutPos)
	a.AddImm(x64.RAX, 1)
	ws(wOutPos, x64.RAX)
	a.Ret()

	// Shared failure exit: the subroutine was entered by call, so a return address remains on the stack; first move rsp back
	// to the frame base; free the output buffer if allocated, free the workspace, and return 0.
	failNoOut := b.label()
	a.Mark(lFail)
	a.Mov(x64.RSP, x64.RBP)
	a.AddImm(x64.RSP, -frameSize)
	wl(x64.RAX, wOut)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, failNoOut)
	a.Mov(x64.RCX, x64.RAX)
	b.call("@free")
	a.Mark(failNoOut)
	b.get(x64.RCX, fWs)
	b.call("@free")
	a.Xor(x64.RAX, x64.RAX)
	b.get(x64.RBX, fRbx) // restore the caller's rbx
	b.epilogue()
}
