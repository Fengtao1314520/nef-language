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

// base64.go implements RFC 4648 standard Base64 encoding and decoding for `text` and `bytes`.
// Static lookup tables (`b64Table` for 6-bit encoding and `b64Value` for 256-entry/128-ASCII
// reverse lookup with 255 as invalid) avoid OS API dependencies.

import (
	"neflang.org/nf/internal/x64"
)

// codeNotB64 is thrown when the input length is not a multiple of 4, '=' padding appears
// outside the final two positions, or a byte is not in the RFC 4648 alphabet.
// Valid Base64 whose decoded bytes are invalid UTF-8 throws 10044 in `text.from_base64`.
const codeNotB64 = 10014

// base64Data emits the 64-byte forward table and 128-byte reverse lookup table (255 = invalid;
// bytes >= 0x80 are >= 128 or rejected via b64Value / unsigned checks).
func base64Data(put func(name string, bs []byte)) {
	const alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/"
	table := []byte(alphabet)
	value := make([]byte, 128)
	for i := range value {
		value[i] = 255
	}
	for i, c := range table {
		value[c] = byte(i)
	}
	put("b64Table", table)
	put("b64Value", value)
}

// b64EncodeFrom emits Base64 encoding for either `string` (StrBytes, strHead) or `bytes`
// (BytesLen, BytesBody). Input: RCX = source handle; output: RAX = newly allocated string handle.
// Packs 3-byte groups into 24-bit words, emits 4 Base64 characters per group, and pads short
// trailing groups with '='. Output byte and rune length is ((n + 2) / 3) * 4.
func b64EncodeFrom(b *rt, lenOff, bodyOff int) {
	const (
		eSrc = 0
		eN   = 1 // input byte count
		eOut = 2 // output string handle
		eIn  = 3 // input byte cursor
		eOp  = 4 // output character cursor
		eAcc = 5 // 24-bit group accumulator
		eGot = 6 // bytes read in current group (1..3)
		eSiz = 7 // total allocation size
		eTab = 8 // pointer to static b64Table
	)
	a := b.a
	b.prologue()
	b.put(eSrc, x64.RCX)
	b.get(x64.RAX, eSrc)
	a.MovLoad(x64.RAX, x64.RAX, int32(lenOff))
	b.put(eN, x64.RAX)

	b.get(x64.RAX, eN)
	a.AddImm(x64.RAX, 2)
	a.Xor(x64.RDX, x64.RDX)
	a.MovImm(x64.RCX, 3)
	a.Div1(x64.RCX) // unsigned divide: RDX = 0, quotient in RAX
	a.MovImm(x64.RCX, 4)
	a.Imul(x64.RAX, x64.RCX)
	a.AddImm(x64.RAX, strHead)
	b.put(eSiz, x64.RAX)
	b.get(x64.RCX, eSiz)
	a.MovImm(x64.RDX, tagStringRC)
	b.call("@alloc")
	b.put(eOut, x64.RAX)
	b.get(x64.RDI, eOut)
	b.get(x64.RAX, eSiz)
	a.AddImm(x64.RAX, -strHead)
	a.MovStore(x64.RDI, 0, x64.RAX) // StrBytes
	a.MovStore(x64.RDI, 8, x64.RAX) // StrCount (ASCII output: rune count == byte count)
	b.leaCell(x64.RAX, "b64Table")
	b.put(eTab, x64.RAX)
	b.get(x64.RDI, eOut)
	a.AddImm(x64.RDI, strHead)

	a.Xor(x64.RAX, x64.RAX)
	b.put(eIn, x64.RAX)
	b.put(eOp, x64.RAX)

	// Load byte k of the 3-byte group into eAcc if within bounds.
	takeByte := func(k int, shift byte) {
		skip := b.label()
		b.get(x64.RAX, eIn)
		a.AddImm(x64.RAX, int32(k))
		b.get(x64.RCX, eN)
		a.Cmp(x64.RAX, x64.RCX)
		a.Jcc(x64.AE, skip)
		b.get(x64.RSI, eSrc)
		a.AddImm(x64.RSI, int32(bodyOff))
		a.Add(x64.RSI, x64.RAX) // RAX == eIn + k
		a.MovZX8(x64.R9, x64.RSI, 0)
		if shift > 0 {
			a.ShlImm(x64.R9, shift)
		}
		b.get(x64.RCX, eAcc)
		a.Add(x64.RCX, x64.R9)
		b.put(eAcc, x64.RCX)
		b.get(x64.RAX, eGot)
		a.AddImm(x64.RAX, 1)
		b.put(eGot, x64.RAX)
		a.Mark(skip)
	}

	top, done := b.label(), b.label()
	a.Mark(top)
	b.get(x64.RAX, eIn)
	b.get(x64.RDX, eN)
	a.Cmp(x64.RAX, x64.RDX)
	a.Jcc(x64.AE, done)

	a.Xor(x64.RAX, x64.RAX)
	b.put(eAcc, x64.RAX)
	b.put(eGot, x64.RAX)
	takeByte(0, 16)
	takeByte(1, 8)
	takeByte(2, 0)

	// Pre-fill slots 2 and 3 with '=' and overwrite when eGot >= 2 / >= 3.
	b.get(x64.RDI, eOut)
	a.AddImm(x64.RDI, strHead)
	b.get(x64.RAX, eOp)
	a.Add(x64.RDI, x64.RAX)
	a.MovImm(x64.R9, '=')
	a.MovStore8(x64.RDI, 2, x64.R9)
	a.MovImm(x64.R9, '=')
	a.MovStore8(x64.RDI, 3, x64.R9)

	b.get(x64.R8, eAcc)
	charAt := func(shift byte, pos int32) {
		a.Mov(x64.RAX, x64.R8)
		if shift > 0 {
			a.ShrImm(x64.RAX, shift)
		}
		a.AndImm(x64.RAX, 63)
		b.get(x64.RSI, eTab)
		a.Add(x64.RSI, x64.RAX)
		a.MovZX8(x64.R9, x64.RSI, 0)
		a.MovStore8(x64.RDI, pos, x64.R9)
	}
	charAt(18, 0)
	charAt(12, 1)
	b.get(x64.RAX, eGot)
	a.CmpImm(x64.RAX, 2)
	low2 := b.label()
	a.Jcc(x64.L, low2)
	charAt(6, 2)
	a.Mark(low2)
	b.get(x64.RAX, eGot)
	a.CmpImm(x64.RAX, 3)
	low3 := b.label()
	a.Jcc(x64.L, low3)
	charAt(0, 3)
	a.Mark(low3)

	b.get(x64.RAX, eIn)
	a.AddImm(x64.RAX, 3)
	b.put(eIn, x64.RAX)
	b.get(x64.RAX, eOp)
	a.AddImm(x64.RAX, 4)
	b.put(eOp, x64.RAX)
	a.Jmp(top)

	a.Mark(done)
	b.get(x64.RAX, eOut)
	b.epilogue()
}

// @b64_encode(RCX = string handle) -> RAX = Base64 string handle (`text.to_base64`).
func b64Encode(b *rt) { b64EncodeFrom(b, StrBytes, strHead) }

// @bytes_b64_encode(RCX = bytes handle) -> RAX = Base64 string handle (`bytes.to_base64`).
func b64BytesEncode(b *rt) { b64EncodeFrom(b, BytesLen, BytesBody) }

// b64DecodeTo emits Base64 decoding into either a `string` (asString == true, validating UTF-8
// and counting runes) or a `bytes` object (asString == false, raw binary).
// Throws 10014 on malformed Base64 and 10044 on invalid UTF-8 when asString == true.
func b64DecodeTo(b *rt, asString bool) {
	const (
		dSrc = 0
		dN   = 1 // input byte count
		dOut = 2 // allocated output handle
		dI   = 3 // input byte cursor
		dAcc = 5 // 24-bit group accumulator
		dPad = 6 // count of trailing '=' characters
		dTab = 7 // pointer to static b64Value
		dSiz = 8 // allocation byte size
		dLen = 9 // decoded byte count
	)
	dstHead, dstLenField, dstTag := bytesHead, BytesLen, tagBytes
	if asString {
		dstHead, dstLenField, dstTag = strHead, StrBytes, tagStringRC
	}
	a := b.a
	b.prologue()
	b.put(dSrc, x64.RCX)
	b.get(x64.RAX, dSrc)
	a.MovLoad(x64.RAX, x64.RAX, StrBytes)
	b.put(dN, x64.RAX)
	// Initialize dOut to 0 so the shared error path can safely call @free(dOut) before @alloc.
	a.Xor(x64.RAX, x64.RAX)
	b.put(dOut, x64.RAX)

	bad, okLen := b.label(), b.label()
	b.get(x64.RAX, dN)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, okLen) // empty input yields empty output
	b.get(x64.RAX, dN)
	a.AndImm(x64.RAX, 3)
	a.Jcc(x64.NE, bad) // length not a multiple of 4
	a.Mark(okLen)

	b.get(x64.RAX, dN)
	a.Xor(x64.RDX, x64.RDX)
	a.MovImm(x64.RCX, 4)
	a.Div1(x64.RCX)
	a.MovImm(x64.RCX, 3)
	a.Imul(x64.RAX, x64.RCX)
	a.AddImm(x64.RAX, int32(dstHead))
	b.put(dSiz, x64.RAX)
	b.get(x64.RCX, dSiz)
	a.MovImm(x64.RDX, int64(dstTag))
	b.call("@alloc")
	b.put(dOut, x64.RAX)
	b.leaCell(x64.RAX, "b64Value")
	b.put(dTab, x64.RAX)

	a.Xor(x64.RAX, x64.RAX)
	b.put(dI, x64.RAX)
	b.put(dPad, x64.RAX)

	top, done := b.label(), b.label()
	a.Mark(top)
	b.get(x64.RAX, dI)
	b.get(x64.RDX, dN)
	a.Cmp(x64.RAX, x64.RDX)
	a.Jcc(x64.AE, done)

	a.Xor(x64.RAX, x64.RAX)
	b.put(dAcc, x64.RAX)
	for k := 0; k < 4; k++ {
		isChar, accum := b.label(), b.label()
		b.get(x64.RSI, dSrc)
		a.AddImm(x64.RSI, strHead)
		b.get(x64.RAX, dI)
		a.AddImm(x64.RAX, int32(k))
		a.Add(x64.RSI, x64.RAX) // RSI = char ptr, RAX = char index
		a.MovZX8(x64.R9, x64.RSI, 0)
		a.CmpImm(x64.R9, '=')
		a.Jcc(x64.NE, isChar)
		// '=' is permitted only in the last 2 bytes of the input.
		b.get(x64.RCX, dN)
		a.AddImm(x64.RCX, -2)
		a.Cmp(x64.RAX, x64.RCX)
		a.Jcc(x64.B, bad)
		b.get(x64.RAX, dPad)
		a.AddImm(x64.RAX, 1)
		b.put(dPad, x64.RAX)
		a.MovImm(x64.R9, 0) // shift in 6 zero bits for padding
		a.Jmp(accum)
		a.Mark(isChar)
		// Non-padding character after '=' is invalid.
		b.get(x64.RCX, dPad)
		a.Test(x64.RCX, x64.RCX)
		a.Jcc(x64.NE, bad)
		b.get(x64.RSI, dTab)
		a.Add(x64.RSI, x64.R9)
		a.MovZX8(x64.R9, x64.RSI, 0)
		a.CmpImm(x64.R9, 255)
		a.Jcc(x64.E, bad) // character not in Base64 alphabet
		a.Mark(accum)
		b.get(x64.RAX, dAcc)
		if k > 0 {
			a.ShlImm(x64.RAX, 6)
		}
		a.Or(x64.RAX, x64.R9)
		b.put(dAcc, x64.RAX)
	}

	// Write all 3 decoded bytes for the group; dPad is subtracted from final byte length.
	b.get(x64.R8, dAcc)
	b.get(x64.RDI, dOut)
	a.AddImm(x64.RDI, int32(dstHead))
	b.get(x64.RAX, dI)
	a.ShrImm(x64.RAX, 2) // group index = dI / 4, output offset = (dI / 4) * 3
	a.MovImm(x64.RCX, 3)
	a.Imul(x64.RAX, x64.RCX)
	a.Add(x64.RDI, x64.RAX)
	a.Mov(x64.R9, x64.R8)
	a.ShrImm(x64.R9, 16)
	a.MovStore8(x64.RDI, 0, x64.R9)
	a.Mov(x64.R9, x64.R8)
	a.ShrImm(x64.R9, 8)
	a.MovStore8(x64.RDI, 1, x64.R9)
	a.Mov(x64.R9, x64.R8)
	a.MovStore8(x64.RDI, 2, x64.R9)

	b.get(x64.RAX, dI)
	a.AddImm(x64.RAX, 4)
	b.put(dI, x64.RAX)
	a.Jmp(top)

	a.Mark(done)
	b.get(x64.RAX, dN)
	a.Xor(x64.RDX, x64.RDX)
	a.MovImm(x64.RCX, 4)
	a.Div1(x64.RCX)
	a.MovImm(x64.RCX, 3)
	a.Imul(x64.RAX, x64.RCX)
	b.get(x64.RDX, dPad)
	a.Sub(x64.RAX, x64.RDX)
	b.put(dLen, x64.RAX)
	b.get(x64.RDI, dOut)
	b.get(x64.RAX, dLen)
	a.MovStore(x64.RDI, int32(dstLenField), x64.RAX)

	if asString {
		bad8 := b.label()
		b.get(x64.RCX, dOut)
		a.AddImm(x64.RCX, strHead)
		b.get(x64.RDX, dLen)
		b.call("@utf8_ok")
		a.Test(x64.RAX, x64.RAX)
		a.Jcc(x64.E, bad8)

		// Count UTF-8 code points (bytes where (b & 0xC0) != 0x80).
		b.get(x64.RSI, dOut)
		a.AddImm(x64.RSI, strHead)
		b.get(x64.R11, dLen)
		a.MovImm(x64.R8, leadMask)
		a.MovImm(x64.R9, contByte)
		a.Xor(x64.R10, x64.R10)
		a.Xor(x64.RAX, x64.RAX)
		cnt, skip, cdone := b.label(), b.label(), b.label()
		a.Mark(cnt)
		a.Test(x64.R11, x64.R11)
		a.Jcc(x64.E, cdone)
		a.MovZX8(x64.RAX, x64.RSI, 0)
		a.And(x64.RAX, x64.R8)
		a.Cmp(x64.RAX, x64.R9)
		a.Jcc(x64.E, skip)
		a.AddImm(x64.R10, 1)
		a.Mark(skip)
		a.AddImm(x64.RSI, 1)
		a.AddImm(x64.R11, -1)
		a.Jmp(cnt)
		a.Mark(cdone)
		b.get(x64.RDI, dOut)
		a.MovStore(x64.RDI, 8, x64.R10)
		b.get(x64.RAX, dOut)
		b.epilogue()

		a.Mark(bad8)
		b.get(x64.RCX, dOut)
		b.call("@free")
		b.throwWith(codeNotUTF8, "sNotUTF8")
		b.epilogue()
	} else {
		b.get(x64.RAX, dOut)
		b.epilogue()
	}

	a.Mark(bad)
	b.get(x64.RCX, dOut)
	b.call("@free")
	b.throwWith(codeNotB64, "sNotB64")
	b.epilogue()
}

// @b64_decode(RCX = string handle) -> RAX = UTF-8 string handle (`text.from_base64`).
func b64Decode(b *rt) { b64DecodeTo(b, true) }

// @bytes_b64_decode(RCX = string handle) -> RAX = `bytes` handle (`bytes.from_base64`).
func b64BytesDecode(b *rt) { b64DecodeTo(b, false) }
