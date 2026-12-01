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

// listops.go implements list operations: reverse, insert, shift-out removal,
// add_all, slice, and deduplication into a hashset (`to_set`).

import (
	"neflang.org/nf/internal/x64"
)

// bumpVer increments the container mutation counter (`cVer`) in place.
func bumpVer(b *rt, tabSlot int) {
	a := b.a
	b.get(x64.RDI, tabSlot)
	a.MovLoad(x64.RAX, x64.RDI, cVer)
	a.AddImm(x64.RAX, 1)
	a.MovStore(x64.RDI, cVer, x64.RAX)
}

// @list_reverse(RCX = list handle) -> void.
// Swaps elements from both ends toward the center and increments `cVer` (even for len <= 1).
func listReverse(b *rt) {
	const (
		vTab = 0
		vLo  = 1
		vHi  = 2
	)
	a := b.a
	b.prologue()
	b.put(vTab, x64.RCX)
	a.Xor(x64.RAX, x64.RAX)
	b.put(vLo, x64.RAX)
	b.get(x64.RAX, vTab)
	a.MovLoad(x64.RAX, x64.RAX, cLen)
	a.AddImm(x64.RAX, -1)
	b.put(vHi, x64.RAX)

	top, done := b.label(), b.label()
	a.Mark(top)
	b.get(x64.RAX, vLo)
	b.get(x64.RDX, vHi)
	a.Cmp(x64.RAX, x64.RDX)
	a.Jcc(x64.GE, done) // signed compare: vHi is -1 when list is empty
	// Swap data[vLo] and data[vHi].
	b.get(x64.RSI, vTab)
	a.MovLoad(x64.RSI, x64.RSI, cData)
	b.get(x64.RDX, vLo)
	a.ShlImm(x64.RDX, 3)
	a.Add(x64.RSI, x64.RDX)
	b.get(x64.RDI, vTab)
	a.MovLoad(x64.RDI, x64.RDI, cData)
	b.get(x64.R9, vHi)
	a.ShlImm(x64.R9, 3)
	a.Add(x64.RDI, x64.R9)
	a.MovLoad(x64.RAX, x64.RSI, 0)
	a.MovLoad(x64.R8, x64.RDI, 0)
	a.MovStore(x64.RSI, 0, x64.R8)
	a.MovStore(x64.RDI, 0, x64.RAX)
	b.get(x64.RAX, vLo)
	a.AddImm(x64.RAX, 1)
	b.put(vLo, x64.RAX)
	b.get(x64.RAX, vHi)
	a.AddImm(x64.RAX, -1)
	b.put(vHi, x64.RAX)
	a.Jmp(top)

	a.Mark(done)
	bumpVer(b, vTab)
	b.epilogue()
}

// @list_insert(RCX = list handle, RDX = index, R8 = element) -> void.
// Inserts `element` before `index` (index == len appends). Throws 10031 if index < 0 or index > len.
// Appends via @list_add (handling growth and `cVer` increment) and bubbles the element left to `index`.
func listInsert(b *rt) {
	const (
		iTab = 0
		iAt  = 1
		iVal = 2
		iCur = 3
	)
	a := b.a
	b.prologue()
	b.put(iTab, x64.RCX)
	b.put(iAt, x64.RDX)
	b.put(iVal, x64.R8)

	bad := b.label()
	b.get(x64.RDX, iAt)
	a.Test(x64.RDX, x64.RDX)
	a.Jcc(x64.S, bad)
	b.get(x64.RAX, iTab)
	a.MovLoad(x64.RAX, x64.RAX, cLen)
	a.Cmp(x64.RDX, x64.RAX)
	a.Jcc(x64.A, bad)

	b.get(x64.RCX, iTab)
	b.get(x64.RDX, iVal)
	b.call("@list_add")

	b.get(x64.RAX, iTab)
	a.MovLoad(x64.RAX, x64.RAX, cLen)
	a.AddImm(x64.RAX, -1)
	b.put(iCur, x64.RAX)
	roll, done := b.label(), b.label()
	a.Mark(roll)
	b.get(x64.RAX, iCur)
	b.get(x64.RDX, iAt)
	a.Cmp(x64.RAX, x64.RDX)
	a.Jcc(x64.BE, done)
	b.get(x64.RSI, iTab)
	a.MovLoad(x64.RSI, x64.RSI, cData)
	b.get(x64.RDX, iCur)
	a.ShlImm(x64.RDX, 3)
	a.Add(x64.RSI, x64.RDX)
	a.MovLoad(x64.RAX, x64.RSI, 0)
	a.MovLoad(x64.RDX, x64.RSI, -8)
	a.MovStore(x64.RSI, 0, x64.RDX)
	a.MovStore(x64.RSI, -8, x64.RAX)
	b.get(x64.RAX, iCur)
	a.AddImm(x64.RAX, -1)
	b.put(iCur, x64.RAX)
	a.Jmp(roll)

	a.Mark(done)
	b.epilogue()

	a.Mark(bad)
	b.throwWith(codeIndex, "sIndex")
	b.epilogue()
}

// @list_shift_out(RCX = list handle, RDX = index) -> void.
// Shifts elements after `index` left by one slot, zeroes the vacated tail slot, decrements `cLen`,
// and increments `cVer`. Bounds are already validated by @list_at at the call site (`remove_at`).
func listShiftOut(b *rt) {
	const (
		oTab = 0
		oAt  = 1
		oCur = 2
	)
	a := b.a
	b.prologue()
	b.put(oTab, x64.RCX)
	b.put(oAt, x64.RDX)

	b.get(x64.RAX, oAt)
	b.put(oCur, x64.RAX)
	roll, done := b.label(), b.label()
	a.Mark(roll)
	b.get(x64.RAX, oCur)
	b.get(x64.RDX, oTab)
	a.MovLoad(x64.RDX, x64.RDX, cLen)
	a.AddImm(x64.RDX, -1)
	a.Cmp(x64.RAX, x64.RDX)
	a.Jcc(x64.AE, done)
	b.get(x64.RSI, oTab)
	a.MovLoad(x64.RSI, x64.RSI, cData)
	b.get(x64.RDX, oCur)
	a.ShlImm(x64.RDX, 3)
	a.Add(x64.RSI, x64.RDX)
	a.MovLoad(x64.RAX, x64.RSI, 8)
	a.MovStore(x64.RSI, 0, x64.RAX)
	b.get(x64.RAX, oCur)
	a.AddImm(x64.RAX, 1)
	b.put(oCur, x64.RAX)
	a.Jmp(roll)

	a.Mark(done)
	b.get(x64.RDI, oTab)
	// Clear the vacated last slot so no duplicate handle lingers past cLen.
	a.MovLoad(x64.RAX, x64.RDI, cLen)
	a.AddImm(x64.RAX, -1)
	b.get(x64.RSI, oTab)
	a.MovLoad(x64.RSI, x64.RSI, cData)
	a.ShlImm(x64.RAX, 3)
	a.Add(x64.RSI, x64.RAX)
	a.Xor(x64.RCX, x64.RCX)
	a.MovStore(x64.RSI, 0, x64.RCX)

	b.get(x64.RDI, oTab)
	a.MovLoad(x64.RAX, x64.RDI, cLen)
	a.AddImm(x64.RAX, -1)
	a.MovStore(x64.RDI, cLen, x64.RAX)
	bumpVer(b, oTab)
	b.epilogue()
}

// @list_add_all(RCX = dst list, RDX = src list, R8 = copyStringFlag) -> void.
// Appends all elements from `src` to `dst`. Only value types and strings are permitted by type checking;
// when R8 != 0, each string element is cloned via @str_sub so `dst` owns independent handles.
func listAddAll(b *rt) {
	const (
		nDst   = 0
		nSrc   = 1
		nWay   = 2
		nI     = 3
		nCount = 4
		nOne   = 5
	)
	a := b.a
	b.prologue()
	b.put(nDst, x64.RCX)
	b.put(nSrc, x64.RDX)
	b.put(nWay, x64.R8)

	b.get(x64.RAX, nSrc)
	a.MovLoad(x64.RAX, x64.RAX, cLen)
	b.put(nCount, x64.RAX)
	a.Xor(x64.RAX, x64.RAX)
	b.put(nI, x64.RAX)

	top, done, raw := b.label(), b.label(), b.label()
	a.Mark(top)
	b.get(x64.RAX, nI)
	b.get(x64.RDX, nCount)
	a.Cmp(x64.RAX, x64.RDX)
	a.Jcc(x64.AE, done)
	b.get(x64.RSI, nSrc)
	a.MovLoad(x64.RSI, x64.RSI, cData)
	b.get(x64.RDX, nI)
	a.ShlImm(x64.RDX, 3)
	a.Add(x64.RSI, x64.RDX)
	a.MovLoad(x64.RAX, x64.RSI, 0)
	b.put(nOne, x64.RAX)

	b.get(x64.RDX, nWay)
	a.Test(x64.RDX, x64.RDX)
	a.Jcc(x64.E, raw)
	// Clone string element via @str_sub(elem, 0, elem.StrBytes).
	b.get(x64.RCX, nOne)
	a.Xor(x64.RDX, x64.RDX)
	b.get(x64.R8, nOne)
	a.MovLoad(x64.R8, x64.R8, StrBytes)
	b.call("@str_sub")
	b.put(nOne, x64.RAX)
	a.Mark(raw)
	b.get(x64.RCX, nDst)
	b.get(x64.RDX, nOne)
	b.call("@list_add")
	b.get(x64.RAX, nI)
	a.AddImm(x64.RAX, 1)
	b.put(nI, x64.RAX)
	a.Jmp(top)

	a.Mark(done)
	b.epilogue()
}

// @list_slice(RCX = list, RDX = from, R8 = to, R9 = copyStringFlag, [RBP+arg5] = typeTag) -> RAX = new list.
// Note: caller stores the 5th argument at [RBP+arg5] on its frame or passes via stack slot read here.
// Copies [from, to) into a new list; throws 10031 if from < 0, to < 0, to > len, or from > to.
func listSlice(b *rt) {
	const (
		zTab   = 0
		zFrom  = 1
		zTo    = 2
		zWay   = 3
		zTag   = 4
		zOut   = 5
		zI     = 6
		zOne   = 7
		zCount = 8 // slice element count = to - from
	)
	a := b.a
	b.prologue()
	b.put(zTab, x64.RCX)
	b.put(zFrom, x64.RDX)
	b.put(zTo, x64.R8)
	b.put(zWay, x64.R9)
	a.MovLoad(x64.RAX, x64.RBP, arg5)
	b.put(zTag, x64.RAX)

	bad := b.label()
	b.get(x64.RDX, zFrom)
	a.Test(x64.RDX, x64.RDX)
	a.Jcc(x64.S, bad)
	b.get(x64.RAX, zTo)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.S, bad)
	b.get(x64.RDX, zTab)
	a.MovLoad(x64.RDX, x64.RDX, cLen)
	a.Cmp(x64.RAX, x64.RDX)
	a.Jcc(x64.A, bad) // to > len
	b.get(x64.RDX, zTo)
	b.get(x64.R8, zFrom)
	a.Cmp(x64.RDX, x64.R8)
	a.Jcc(x64.B, bad) // from > to

	a.Xor(x64.RCX, x64.RCX)
	b.get(x64.RDX, zTag)
	b.call("@list_new")
	b.put(zOut, x64.RAX)
	a.Xor(x64.RAX, x64.RAX)
	b.put(zI, x64.RAX)
	b.get(x64.RAX, zTo)
	b.get(x64.RDX, zFrom)
	a.Sub(x64.RAX, x64.RDX)
	b.put(zCount, x64.RAX) // [from, to); empty when from == to

	top, done, raw := b.label(), b.label(), b.label()
	a.Mark(top)
	b.get(x64.RAX, zI)
	b.get(x64.RDX, zCount)
	a.Cmp(x64.RAX, x64.RDX)
	a.Jcc(x64.AE, done)
	b.get(x64.RSI, zTab)
	a.MovLoad(x64.RSI, x64.RSI, cData)
	b.get(x64.RDX, zFrom)
	a.Add(x64.RDX, x64.RAX) // source index = from + zI
	a.ShlImm(x64.RDX, 3)
	a.Add(x64.RSI, x64.RDX)
	a.MovLoad(x64.RAX, x64.RSI, 0)
	b.put(zOne, x64.RAX)

	b.get(x64.RDX, zWay)
	a.Test(x64.RDX, x64.RDX)
	a.Jcc(x64.E, raw)
	b.get(x64.RCX, zOne)
	a.Xor(x64.RDX, x64.RDX)
	b.get(x64.R8, zOne)
	a.MovLoad(x64.R8, x64.R8, StrBytes)
	b.call("@str_sub")
	b.put(zOne, x64.RAX)
	a.Mark(raw)
	b.get(x64.RCX, zOut)
	b.get(x64.RDX, zOne)
	b.call("@list_add")
	b.get(x64.RAX, zI)
	a.AddImm(x64.RAX, 1)
	b.put(zI, x64.RAX)
	a.Jmp(top)

	a.Mark(done)
	b.get(x64.RAX, zOut)
	b.epilogue()

	a.Mark(bad)
	b.throwWith(codeIndex, "sIndex")
	b.epilogue()
}

// @list_to_set(RCX = list, RDX = copyStringFlag, R8 = keyMode, R9 = setTypeTag) -> RAX = new hashset.
// Checks @map_contains before cloning string keys so duplicate entries never allocate a redundant copy.
func listToSet(b *rt) {
	const (
		wTab  = 0
		wWay  = 1
		wMode = 2
		wTag  = 3
		wOut  = 4
		wI    = 5
		wOne  = 6
	)
	a := b.a
	b.prologue()
	b.put(wTab, x64.RCX)
	b.put(wWay, x64.RDX)
	b.put(wMode, x64.R8)
	b.put(wTag, x64.R9)

	a.Xor(x64.RCX, x64.RCX)
	b.get(x64.RDX, wTag)
	b.get(x64.R8, wMode)
	b.call("@map_new")
	b.put(wOut, x64.RAX)

	a.Xor(x64.RAX, x64.RAX)
	b.put(wI, x64.RAX)
	top, done, take := b.label(), b.label(), b.label()
	a.Mark(top)
	b.get(x64.RAX, wI)
	b.get(x64.RDX, wTab)
	a.MovLoad(x64.RDX, x64.RDX, cLen)
	a.Cmp(x64.RAX, x64.RDX)
	a.Jcc(x64.AE, done)
	b.get(x64.RSI, wTab)
	a.MovLoad(x64.RSI, x64.RSI, cData)
	b.get(x64.RDX, wI)
	a.ShlImm(x64.RDX, 3)
	a.Add(x64.RSI, x64.RDX)
	a.MovLoad(x64.RAX, x64.RSI, 0)
	b.put(wOne, x64.RAX)

	b.get(x64.RCX, wOut)
	b.get(x64.RDX, wOne)
	b.call("@map_contains")
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.NE, take) // already present: skip string clone and overwrite existing slot
	b.get(x64.RDX, wWay)
	a.Test(x64.RDX, x64.RDX)
	a.Jcc(x64.E, take)
	b.get(x64.RCX, wOne)
	a.Xor(x64.RDX, x64.RDX)
	b.get(x64.R8, wOne)
	a.MovLoad(x64.R8, x64.R8, StrBytes)
	b.call("@str_sub")
	b.put(wOne, x64.RAX)
	a.Mark(take)
	b.get(x64.RCX, wOut)
	b.get(x64.RDX, wOne)
	a.Xor(x64.R8, x64.R8)
	b.call("@map_put")
	b.get(x64.RAX, wI)
	a.AddImm(x64.RAX, 1)
	b.put(wI, x64.RAX)
	a.Jmp(top)

	a.Mark(done)
	b.get(x64.RAX, wOut)
	b.epilogue()
}
