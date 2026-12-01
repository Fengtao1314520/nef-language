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

// bytes.go implements runtime routines for fixed-length contiguous byte buffers (`bytes`).
//
// Heap layout (handle points to offset +0, preceded by the 8-byte allocator header):
//
//	[-8] uint32 tagBytes | [-4] uint32 payloadSize | [+0] int64 byteLen | [+8] raw bytes...
//
// Unlike `list<byte>` (8 bytes per element), `bytes` stores 1 byte per element for direct
// Win32 file and socket I/O. Length is fixed at allocation time (`bytes.allocate`), so no
// capacity or mutation-version field is needed.
package runtime

import "neflang.org/nf/internal/x64"

// Object layout offsets and type tag (matching internal/lower type tag numbering).
const (
	BytesLen  = 0  // int64 byte length; matches CellLen and StrBytes at offset 0
	BytesBody = 8  // start of raw byte payload
	bytesHead = 8  // metadata bytes between handle and payload
	tagBytes  = 10 // heap header type tag at [-8]
)

// @bytes_new(RCX = byteLen) -> RAX = new zero-initialized `bytes` handle.
// Throws 10030 if RCX < 0 before calling @alloc so negative sizes do not wrap to huge unsigned requests.
func bytesNew(b *rt) {
	const (
		zN   = 0 // requested byte length
		zNew = 1
	)
	a := b.a
	b.prologue()
	b.put(zN, x64.RCX)
	neg := b.label()
	a.Test(x64.RCX, x64.RCX)
	a.Jcc(x64.S, neg)

	b.get(x64.RCX, zN)
	a.AddImm(x64.RCX, bytesHead)
	a.MovImm(x64.RDX, tagBytes)
	b.call("@alloc")
	b.put(zNew, x64.RAX)
	b.get(x64.RDI, zNew)
	b.get(x64.RAX, zN)
	a.MovStore(x64.RDI, BytesLen, x64.RAX)
	a.Mov(x64.RAX, x64.RDI)
	b.epilogue()

	a.Mark(neg)
	b.throwWith(codeCell, "sBytesSize")
}

// @bytes_at(RCX = handle, RDX = index) -> RAX = pointer to byte at [handle + 8 + index].
// Returns an element pointer for both load and store lowering; throws 10031 if index < 0 or index >= len.
func bytesAt(b *rt) {
	a := b.a
	b.prologue()
	b.put(0, x64.RCX)
	b.put(1, x64.RDX)

	b.get(x64.RAX, 1)
	bad := b.label()
	ok := b.label()
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.S, bad)
	b.get(x64.RDI, 0)
	a.MovLoad(x64.R8, x64.RDI, BytesLen)
	a.Cmp(x64.RAX, x64.R8)
	a.Jcc(x64.B, ok)
	a.Mark(bad)
	b.throwWith(codeIndex, "sIndex")
	a.Mark(ok)
	a.AddImm(x64.RAX, bytesHead)
	b.get(x64.RSI, 0)
	a.Add(x64.RSI, x64.RAX)
	a.Mov(x64.RAX, x64.RSI)
	b.epilogue()
}

// @bytes_slice(RCX = handle, RDX = from, R8 = to) -> RAX = new `bytes` copy of [from, to).
// Throws 10031 if from < 0, to > len, or from > to. Returns an empty `bytes` when from == to.
func bytesSlice(b *rt) {
	const (
		zSrc  = 0
		zFrom = 1
		zTo   = 2
		zOut  = 3
		zI    = 4
	)
	a := b.a
	b.prologue()
	b.put(zSrc, x64.RCX)
	b.put(zFrom, x64.RDX)
	b.put(zTo, x64.R8)

	bad := b.label()
	b.get(x64.RAX, zFrom)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.S, bad)
	b.get(x64.RDX, zTo)
	b.get(x64.RSI, zSrc)
	a.MovLoad(x64.R8, x64.RSI, BytesLen)
	a.Cmp(x64.RDX, x64.R8)
	a.Jcc(x64.A, bad) // to > len (unsigned covers negative to)
	b.get(x64.RAX, zFrom)
	a.Cmp(x64.RDX, x64.RAX) // to < from
	a.Jcc(x64.B, bad)

	a.Sub(x64.RDX, x64.RAX) // slice byte count
	b.put(zI, x64.RDX)
	b.get(x64.RCX, zI)
	b.call("@bytes_new")
	b.put(zOut, x64.RAX)
	b.get(x64.RAX, zI)
	a.Test(x64.RAX, x64.RAX)
	empty := b.label()
	a.Jcc(x64.E, empty)

	// Copy [zSrc + bytesHead + zFrom .. +zI) into [zOut + bytesHead ..).
	b.get(x64.RSI, zSrc)
	a.AddImm(x64.RSI, bytesHead)
	b.get(x64.RAX, zFrom)
	a.Add(x64.RSI, x64.RAX)
	b.get(x64.RDI, zOut)
	a.AddImm(x64.RDI, bytesHead)
	b.get(x64.RCX, zI)
	top := b.label()
	a.Mark(top)
	a.MovZX8(x64.RAX, x64.RSI, 0)
	a.MovStore8(x64.RDI, 0, x64.RAX)
	a.AddImm(x64.RSI, 1)
	a.AddImm(x64.RDI, 1)
	a.AddImm(x64.RCX, -1)
	a.Jcc(x64.NE, top)
	a.Mark(empty)

	b.get(x64.RAX, zOut)
	b.epilogue()

	a.Mark(bad)
	b.throwWith(codeIndex, "sIndex")
}

// @bytes_join(RCX = list<bytes> handle) -> RAX = concatenated `bytes` handle.
// Two passes: pass 1 sums total byte length and checks for null elements (throwing 10092);
// pass 2 allocates the output buffer and copies each chunk sequentially.
func bytesJoin(b *rt) {
	const (
		kLst   = 0 // list<bytes> handle
		kCnt   = 1 // element count
		kData  = 2 // list data array pointer
		kTotal = 3 // total byte count
		kI     = 4 // element index
		kNew   = 5 // output bytes handle
		kW     = 6 // write cursor
	)
	a := b.a
	b.prologue()
	b.put(kLst, x64.RCX)
	b.get(x64.RAX, kLst)
	a.MovLoad(x64.RAX, x64.RAX, CellLen)
	b.put(kCnt, x64.RAX)
	b.get(x64.RAX, kLst)
	a.MovLoad(x64.RAX, x64.RAX, CellData)
	b.put(kData, x64.RAX)

	// Pass 1: sum element byte lengths and reject null handles.
	nullOne := b.label()
	a.Xor(x64.RAX, x64.RAX)
	b.put(kTotal, x64.RAX)
	b.put(kI, x64.RAX)
	sum, sumEnd := b.label(), b.label()
	a.Mark(sum)
	b.get(x64.RAX, kI)
	b.get(x64.RDX, kCnt)
	a.Cmp(x64.RAX, x64.RDX)
	a.Jcc(x64.AE, sumEnd)
	b.get(x64.RSI, kData)
	b.get(x64.RDX, kI)
	a.ShlImm(x64.RDX, 3)
	a.Add(x64.RSI, x64.RDX)
	a.MovLoad(x64.RSI, x64.RSI, 0)
	a.Test(x64.RSI, x64.RSI)
	a.Jcc(x64.E, nullOne)
	a.MovLoad(x64.RDX, x64.RSI, BytesLen)
	b.get(x64.RAX, kTotal)
	a.Add(x64.RAX, x64.RDX)
	b.put(kTotal, x64.RAX)
	b.get(x64.RAX, kI)
	a.AddImm(x64.RAX, 1)
	b.put(kI, x64.RAX)
	a.Jmp(sum)
	a.Mark(sumEnd)

	// Pass 2: allocate output buffer and copy each element payload.
	b.get(x64.RCX, kTotal)
	b.call("@bytes_new")
	b.put(kNew, x64.RAX)
	b.get(x64.RDI, kNew)
	a.AddImm(x64.RDI, bytesHead)
	b.put(kW, x64.RDI)
	a.Xor(x64.RAX, x64.RAX)
	b.put(kI, x64.RAX)
	copyTop, copyEnd := b.label(), b.label()
	a.Mark(copyTop)
	b.get(x64.RAX, kI)
	b.get(x64.RDX, kCnt)
	a.Cmp(x64.RAX, x64.RDX)
	a.Jcc(x64.AE, copyEnd)
	b.get(x64.RSI, kData)
	b.get(x64.RDX, kI)
	a.ShlImm(x64.RDX, 3)
	a.Add(x64.RSI, x64.RDX)
	a.MovLoad(x64.RSI, x64.RSI, 0) // non-null verified in pass 1
	a.MovLoad(x64.RCX, x64.RSI, BytesLen)
	a.AddImm(x64.RSI, bytesHead)
	b.get(x64.RDI, kW)
	one, oneEnd := b.label(), b.label()
	a.Test(x64.RCX, x64.RCX)
	a.Jcc(x64.E, oneEnd)
	a.Mark(one)
	a.MovZX8(x64.RAX, x64.RSI, 0)
	a.MovStore8(x64.RDI, 0, x64.RAX)
	a.AddImm(x64.RSI, 1)
	a.AddImm(x64.RDI, 1)
	a.AddImm(x64.RCX, -1)
	a.Jcc(x64.NE, one)
	a.Mark(oneEnd)
	b.put(kW, x64.RDI)
	b.get(x64.RAX, kI)
	a.AddImm(x64.RAX, 1)
	b.put(kI, x64.RAX)
	a.Jmp(copyTop)
	a.Mark(copyEnd)

	b.get(x64.RAX, kNew)
	b.epilogue()

	a.Mark(nullOne)
	b.throwWith(codeNullRef, "sNullRef")
}
