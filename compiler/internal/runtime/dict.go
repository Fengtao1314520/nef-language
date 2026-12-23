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

// dict.go implements open-addressed hash tables shared by `dict` and `hashset`.
//
// Each bucket is 24 bytes: `[+0] state | [+8] key | [+16] val` (`hashset` leaves `val` zero).
// Collisions resolve via linear probing modulo `cCap` (always a power of two >= 8);
// deletions write tombstones (`stateTomb`) so probe chains stay intact.
// Key comparison/hash mode (`cMode`: 0 = 64-bit word/identity, 1 = UTF-8 string content)
// is stored in the container header at creation time for rehashing without static type metadata.
package runtime

import "neflang.org/nf/internal/x64"

// Bucket state values, slot offsets, and load-factor thresholds.
const (
	stateEmpty = 0 // never occupied; terminates linear probe
	stateUsed  = 1 // holds a live entry
	stateTomb  = 2 // deleted entry; reusable for insertion, continues probe

	stride = 24
	bState = 0
	bKey   = 8
	bVal   = 16

	// Bucket capacity is a power of two >= 8; table rehashes when (len + tomb + 1) * 4 > cap * 3.
	minBuckets = 8
	growNum    = 3
	growDen    = 4
)

// Hash constants converted from uint64 bit patterns into signed int64 for MovImm.
var (
	fnvBase  = bits(0xcbf29ce484222325) // FNV-1a 64-bit offset basis
	fnvPrime = bits(0x100000001b3)      // FNV-1a 64-bit prime
	mix1     = bits(0xff51afd7ed558ccd) // splitmix64 finalizer multiplier 1
	mix2     = bits(0xc4ceb9fe1a85ec53) // splitmix64 finalizer multiplier 2
	nullKey  = bits(0x5A5A5A5A)
)

func bits(v uint64) int64 { return int64(v) }

// @hash(RCX = key, RDX = mode) -> RAX = 64-bit hash.
// Mode 0 (integers, enums, identity handles): splitmix64 3-round finalizer.
// Mode 1 (strings): byte-wise FNV-1a; null string handles hash to fixed constant 0x5A5A5A5A.
func hashKey(b *rt) {
	a := b.a
	b.prologue()
	b.put(0, x64.RCX)
	b.put(1, x64.RDX)

	num := b.label()
	out := b.label()
	a.Test(x64.RDX, x64.RDX)
	a.Jcc(x64.E, num) // mode 0: word/identity mix

	// Mode 1: FNV-1a over UTF-8 payload bytes.
	a.MovImm(x64.RAX, fnvBase)
	b.put(2, x64.RAX)
	b.get(x64.RSI, 0)
	null := b.label()
	a.Test(x64.RSI, x64.RSI)
	a.Jcc(x64.E, null)
	a.MovLoad(x64.R9, x64.RSI, StrBytes)
	a.LeaMem(x64.RSI, x64.RSI, strHead)
	b.put(3, x64.RSI)
	a.MovImm(x64.R8, fnvPrime)
	b.put(4, x64.R8)
	loop := b.label()
	done := b.label()
	a.Mark(loop)
	a.Test(x64.R9, x64.R9)
	a.Jcc(x64.E, done)
	b.get(x64.RSI, 3)
	a.MovZX8(x64.RDX, x64.RSI, 0)
	b.get(x64.RAX, 2)
	a.Xor(x64.RAX, x64.RDX)
	b.get(x64.R8, 4)
	a.Imul(x64.RAX, x64.R8)
	b.put(2, x64.RAX)
	b.get(x64.RSI, 3)
	a.AddImm(x64.RSI, 1)
	b.put(3, x64.RSI)
	a.AddImm(x64.R9, -1)
	a.Jmp(loop)
	a.Mark(done)
	b.get(x64.RAX, 2)
	a.Jmp(out)
	a.Mark(null)
	a.MovImm(x64.RAX, 0x5A5A5A5A)
	a.Jmp(out)

	// Mode 0: splitmix64 finalizer.
	a.Mark(num)
	a.Mov(x64.RAX, x64.RCX)
	a.Mov(x64.RSI, x64.RAX)
	a.ShrImm(x64.RSI, 33)
	a.Xor(x64.RAX, x64.RSI)
	a.MovImm(x64.R8, mix1)
	a.Imul(x64.RAX, x64.R8)
	a.Mov(x64.RSI, x64.RAX)
	a.ShrImm(x64.RSI, 33)
	a.Xor(x64.RAX, x64.RSI)
	a.MovImm(x64.R8, mix2)
	a.Imul(x64.RAX, x64.R8)
	a.Mov(x64.RSI, x64.RAX)
	a.ShrImm(x64.RSI, 33)
	a.Xor(x64.RAX, x64.RSI)

	a.Mark(out)
	b.epilogue()
}

// @key_eq(RCX = keyA, RDX = keyB, R8 = mode) -> RAX = 1 if equal, 0 otherwise.
// Mode 0 compares raw 64-bit values; mode 1 delegates to @str_eq.
func keyEq(b *rt) {
	a := b.a
	b.prologue()
	b.put(0, x64.RCX)
	b.put(1, x64.RDX)
	b.put(2, x64.R8)

	num := b.label()
	a.Test(x64.R8, x64.R8)
	a.Jcc(x64.E, num) // mode 0: 64-bit equality; mode 1: @str_eq
	b.get(x64.RCX, 0)
	b.get(x64.RDX, 1)
	b.call("@str_eq")
	b.epilogue()

	a.Mark(num)
	b.get(x64.RAX, 0)
	b.get(x64.RDX, 1)
	a.Cmp(x64.RAX, x64.RDX)
	a.Setcc(x64.E, x64.RAX)
	a.MovZX8Reg(x64.RAX)
	b.epilogue()
}

// @map_find(RCX = table, RDX = key) -> RAX = bucket ptr, RCX = 1 on hit / 0 on miss.
// On a miss, RAX points to an available bucket slot; probes at most `cCap` slots so tables
// saturated with tombstones still terminate cleanly.
func mapFind(b *rt) {
	a := b.a
	b.prologue()
	b.put(0, x64.RCX) // table handle
	b.put(1, x64.RDX) // target key

	// Start bucket = (hash & (cap - 1)) * stride.
	b.get(x64.RDI, 0)
	b.get(x64.RCX, 1)
	a.MovLoad(x64.RDX, x64.RDI, cMode)
	b.call("@hash")
	b.get(x64.RDI, 0)
	a.MovLoad(x64.R8, x64.RDI, cCap)
	a.AddImm(x64.R8, -1)
	a.And(x64.RAX, x64.R8)
	a.MovImm(x64.R8, stride)
	a.Imul(x64.RAX, x64.R8)
	a.MovLoad(x64.RSI, x64.RDI, cData) // bucket array start
	b.put(7, x64.RSI)
	a.Add(x64.RSI, x64.RAX)
	b.put(2, x64.RSI) // current bucket cursor
	b.put(3, x64.RSI) // initial bucket fallback
	// End pointer = data + cap * stride.
	a.MovLoad(x64.R9, x64.RDI, cCap)
	a.MovImm(x64.R8, stride)
	a.Imul(x64.R9, x64.R8)
	b.get(x64.RSI, 7)
	a.Add(x64.RSI, x64.R9)
	b.put(4, x64.RSI)
	b.get(x64.RDI, 0)
	a.MovLoad(x64.R11, x64.RDI, cCap)
	b.put(5, x64.R11) // remaining probe steps
	a.MovImm(x64.RAX, 0)
	b.put(6, x64.RAX) // first reusable (empty or tombstone) slot seen; 0 = none yet

	top := b.label()
	keep := b.label()
	next := b.label()
	nowrap := b.label()
	dead := b.label()
	none := b.label()
	out := b.label()
	hit := b.label()

	a.Mark(top)
	b.get(x64.RSI, 2)
	a.MovLoad(x64.RAX, x64.RSI, bState)

	// Record the first non-used slot (empty or tombstone) as candidate insertion point.
	b.get(x64.RDX, 6)
	a.Test(x64.RDX, x64.RDX)
	a.Jcc(x64.NE, keep)
	a.CmpImm(x64.RAX, stateUsed)
	a.Jcc(x64.E, keep)
	b.put(6, x64.RSI)
	a.Mark(keep)

	a.CmpImm(x64.RAX, stateEmpty)
	a.Jcc(x64.E, dead) // empty slot terminates probe chain
	a.CmpImm(x64.RAX, stateUsed)
	a.Jcc(x64.NE, next) // tombstone: continue probing
	b.get(x64.RCX, 2)
	a.MovLoad(x64.RCX, x64.RCX, bKey)
	b.get(x64.RDX, 1)
	b.get(x64.RDI, 0)
	a.MovLoad(x64.R8, x64.RDI, cMode)
	b.call("@key_eq")
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.NE, hit)

	a.Mark(next)
	b.get(x64.RSI, 2)
	a.AddImm(x64.RSI, stride)
	b.get(x64.RDX, 4)
	a.Cmp(x64.RSI, x64.RDX)
	a.Jcc(x64.B, nowrap)
	b.get(x64.RSI, 7) // wrap around to bucket 0
	a.Mark(nowrap)
	b.put(2, x64.RSI)
	b.get(x64.R11, 5)
	a.AddImm(x64.R11, -1)
	b.put(5, x64.R11)
	a.Jcc(x64.NE, top)

	// Full table scan completed without a hit.
	b.get(x64.RDX, 6)
	a.Test(x64.RDX, x64.RDX)
	a.Jcc(x64.NE, out)
	b.get(x64.RDX, 3)
	a.Jmp(out)

	a.Mark(dead)
	b.get(x64.RDX, 6)
	a.Test(x64.RDX, x64.RDX)
	a.Jcc(x64.E, none)
	b.get(x64.RDX, 2) // select insertion slot
	a.Jmp(out)
	a.Mark(none)
	b.get(x64.RDX, 2)

	a.Mark(out)
	a.Mov(x64.RAX, x64.RDX)
	a.Xor(x64.RCX, x64.RCX)
	b.epilogue()

	a.Mark(hit)
	b.get(x64.RAX, 2)
	a.MovImm(x64.RCX, 1)
	b.epilogue()
}

// @map_new(RCX = initialCount, RDX = typeTag, R8 = keyMode) -> RAX = new dict/hashset handle.
// Allocates a bucket array sized to the smallest power of two >= max(8, initialCount * 2);
// elements are inserted afterward by the caller via @map_put.
func mapNew(b *rt) {
	a := b.a
	b.prologue()
	// Win64 calling convention: arguments 1..3 arrive in RCX, RDX, R8.
	b.put(0, x64.RCX) // expected element count
	b.put(1, x64.RDX) // container type tag
	b.put(2, x64.R8)  // key hash/equality mode

	a.MovImm(x64.RAX, minBuckets)
	b.put(3, x64.RAX) // bucket capacity
	b.get(x64.RAX, 0)
	a.Add(x64.RAX, x64.RAX) // target >= 2 * initialCount
	b.put(4, x64.RAX)
	grow := b.label()
	big := b.label()
	a.Mark(grow)
	b.get(x64.RAX, 3)
	b.get(x64.RDX, 4)
	a.Cmp(x64.RAX, x64.RDX)
	a.Jcc(x64.AE, big)
	b.get(x64.RAX, 3)
	a.Add(x64.RAX, x64.RAX)
	b.put(3, x64.RAX)
	a.Jmp(grow)
	a.Mark(big)

	// Allocate raw bucket array (typeTag = 0).
	b.get(x64.RAX, 3)
	a.MovImm(x64.R8, stride)
	a.Imul(x64.RAX, x64.R8)
	a.Mov(x64.RCX, x64.RAX)
	a.MovImm(x64.RDX, 0) // raw backing buffer
	b.call("@alloc")
	b.put(5, x64.RAX)

	// Allocate container header object.
	a.MovImm(x64.RCX, cObjSz)
	b.get(x64.RDX, 1)
	b.call("@alloc")
	b.put(6, x64.RAX)
	b.get(x64.RDI, 6)
	a.MovImm(x64.RAX, 0)
	a.MovStore(x64.RDI, cLen, x64.RAX)
	b.get(x64.RAX, 3)
	a.MovStore(x64.RDI, cCap, x64.RAX)
	b.get(x64.RAX, 5)
	a.MovStore(x64.RDI, cData, x64.RAX)
	a.MovImm(x64.RAX, 0)
	a.MovStore(x64.RDI, cVer, x64.RAX)
	b.get(x64.RAX, 2)
	a.MovStore(x64.RDI, cMode, x64.RAX)
	a.Mov(x64.RAX, x64.RDI)
	b.epilogue()
}

// @map_grow(RCX = table) -> void.
// Rehashes live entries into a new bucket array sized to the smallest power of two >= max(minCap, (cLen + 1) * 2).
// Doubles capacity when load-triggered and compacts/shrinks tombstone-heavy tables, resetting `cTomb` to 0
// without touching `cVer` (the triggering insert increments `cVer`).
func mapGrow(b *rt) {
	a := b.a
	b.prologue()
	b.put(0, x64.RCX)

	b.get(x64.RDI, 0)
	a.MovLoad(x64.RAX, x64.RDI, cData)
	b.put(1, x64.RAX) // old bucket cursor
	b.put(4, x64.RAX) // old bucket array base (freed after rehash)
	a.MovLoad(x64.RAX, x64.RDI, cCap)
	b.put(2, x64.RAX) // old bucket count

	// Compute new capacity based on live entry count: smallest power of two >= max(minCap, (cLen + 1) * 2).
	a.MovLoad(x64.RAX, x64.RDI, cLen)
	a.AddImm(x64.RAX, 1)
	a.Add(x64.RAX, x64.RAX)
	a.MovImm(x64.R8, minCap)
	capLoop := b.label()
	capDone := b.label()
	a.Mark(capLoop)
	a.Cmp(x64.R8, x64.RAX)
	a.Jcc(x64.AE, capDone)
	a.Add(x64.R8, x64.R8)
	a.Jmp(capLoop)
	a.Mark(capDone)
	b.put(3, x64.R8) // new bucket count

	b.get(x64.RAX, 3)
	a.MovImm(x64.R8, stride)
	a.Imul(x64.RAX, x64.R8)
	a.Mov(x64.RCX, x64.RAX)
	a.MovImm(x64.RDX, 0)
	b.call("@alloc")
	b.get(x64.RDI, 0)
	b.get(x64.R8, 3)
	a.MovStore(x64.RDI, cCap, x64.R8)
	a.MovStore(x64.RDI, cData, x64.RAX)
	a.MovImm(x64.R8, 0)
	a.MovStore(x64.RDI, cLen, x64.R8)
	// Reset tombstone count on the freshly zeroed bucket array.
	a.MovStore(x64.RDI, cTomb, x64.R8)

	walk := b.label()
	moved := b.label()
	skip := b.label()

	// Reinsert all stateUsed entries from the old bucket array.
	a.Mark(walk)
	b.get(x64.R9, 2)
	a.Test(x64.R9, x64.R9)
	a.Jcc(x64.E, moved)
	b.get(x64.RSI, 1)
	a.MovLoad(x64.RAX, x64.RSI, bState)
	a.CmpImm(x64.RAX, stateUsed)
	a.Jcc(x64.NE, skip)
	b.get(x64.RCX, 0)
	b.get(x64.RSI, 1)
	a.MovLoad(x64.RDX, x64.RSI, bKey)
	b.call("@map_find") // RAX = target bucket in new array
	a.MovImm(x64.R8, stateUsed)
	a.MovStore(x64.RAX, bState, x64.R8)
	b.get(x64.RSI, 1)
	a.MovLoad(x64.R8, x64.RSI, bKey)
	a.MovStore(x64.RAX, bKey, x64.R8)
	a.MovLoad(x64.R8, x64.RSI, bVal)
	a.MovStore(x64.RAX, bVal, x64.R8)
	b.get(x64.RDI, 0)
	a.MovLoad(x64.R8, x64.RDI, cLen)
	a.AddImm(x64.R8, 1)
	a.MovStore(x64.RDI, cLen, x64.R8)
	a.Mark(skip)
	b.get(x64.RSI, 1)
	a.AddImm(x64.RSI, stride)
	b.put(1, x64.RSI)
	b.get(x64.R9, 2)
	a.AddImm(x64.R9, -1)
	b.put(2, x64.R9)
	a.Jmp(walk)

	a.Mark(moved)
	// Free the old bucket array; any active iterator will fail its cVer check on the next step.
	b.get(x64.RCX, 4)
	b.call("@free")
	b.epilogue()
}

// @map_put(RCX = table, RDX = key, R8 = val) -> void.
// Updates `val` in place if `key` exists (leaving `cVer` unchanged), or inserts a new entry
// (rehashing first when `(cLen + cTomb + 1) * 4 > cCap * 3` and atomically incrementing `cVer`).
func mapPut(b *rt) {
	a := b.a
	b.prologue()
	b.put(0, x64.RCX)
	b.put(1, x64.RDX)
	b.put(2, x64.R8)

	b.get(x64.RDI, 0)
	a.MovLoad(x64.RAX, x64.RDI, cLen)
	// Include tombstones in load-factor check so deleted-then-refilled tables do not degrade.
	a.MovLoad(x64.R8, x64.RDI, cTomb)
	a.Add(x64.RAX, x64.R8)
	a.AddImm(x64.RAX, 1)
	a.MovImm(x64.R8, growDen)
	a.Imul(x64.RAX, x64.R8)
	a.MovLoad(x64.R9, x64.RDI, cCap)
	a.MovImm(x64.R10, growNum)
	a.Imul(x64.R9, x64.R10)
	a.Cmp(x64.RAX, x64.R9)
	full := b.label()
	same := b.label()
	place := b.label()
	a.Jcc(x64.BE, full)
	b.get(x64.RCX, 0)
	b.call("@map_grow")

	a.Mark(full)
	b.get(x64.RCX, 0)
	b.get(x64.RDX, 1)
	b.call("@map_find") // RAX = bucket, RCX = 1 on hit
	a.Test(x64.RCX, x64.RCX)
	a.Jcc(x64.NE, same)
	// Decrement cTomb if non-zero (reload table pointer since @map_find clobbers RDI).
	b.get(x64.RDI, 0)
	a.MovLoad(x64.R9, x64.RDI, cTomb)
	a.Test(x64.R9, x64.R9)
	notTomb := b.label()
	a.Jcc(x64.E, notTomb)
	a.AddImm(x64.R9, -1)
	a.MovStore(x64.RDI, cTomb, x64.R9)
	a.Mark(notTomb)
	// Populate new bucket entry.
	a.MovImm(x64.R9, stateUsed)
	a.MovStore(x64.RAX, bState, x64.R9)
	b.get(x64.R9, 1)
	a.MovStore(x64.RAX, bKey, x64.R9)
	b.get(x64.R9, 2)
	a.MovStore(x64.RAX, bVal, x64.R9)
	b.get(x64.RDI, 0)
	a.MovLoad(x64.R9, x64.RDI, cLen)
	a.AddImm(x64.R9, 1)
	a.MovStore(x64.RDI, cLen, x64.R9)
	a.MovImm(x64.R9, 1)
	a.LockXadd(x64.RDI, cVer, x64.R9)
	a.Jmp(place)

	a.Mark(same)
	b.get(x64.R9, 2)
	a.MovStore(x64.RAX, bVal, x64.R9)
	a.Mark(place)
	b.epilogue()
}

// @map_at(RCX = table, RDX = key) -> RAX = pointer to bucket `bVal` slot; throws 10032 if absent.
func mapAt(b *rt) {
	a := b.a
	b.prologue()
	b.put(0, x64.RCX)
	b.put(1, x64.RDX)
	b.get(x64.RCX, 0)
	b.get(x64.RDX, 1)
	b.call("@map_find")
	has := b.label()
	a.Test(x64.RCX, x64.RCX)
	a.Jcc(x64.NE, has)
	b.throwWith(codeNoKey, "sNoKey")
	a.Mark(has)
	a.AddImm(x64.RAX, bVal)
	b.epilogue()
}

// @map_contains(RCX = table, RDX = key) -> RAX = 1 if present, 0 if absent.
func mapContains(b *rt) {
	a := b.a
	b.prologue()
	b.put(0, x64.RCX)
	b.put(1, x64.RDX)
	b.get(x64.RCX, 0)
	b.get(x64.RDX, 1)
	b.call("@map_find")
	a.Test(x64.RCX, x64.RCX)
	a.Setcc(x64.NE, x64.RAX)
	a.MovZX8Reg(x64.RAX)
	b.epilogue()
}

// @map_remove(RCX = table, RDX = key) -> RAX = removed value handle (0 if absent).
// Marks the bucket `stateTomb`, frees owned string keys (`cMode != 0`), zeroes `bVal`, updates
// `cLen`/`cTomb`/`cVer`, and returns the former `bVal` so lowering can run shape-based destruction.
func mapRemove(b *rt) {
	mapRemoveCore(b, false)
}

// @map_remove_flag(RCX = table, RDX = key) -> RAX = 1 if removed, 0 if absent.
// Used for value-typed dicts (where a stored value of 0 is ambiguous) and hashsets.
func mapRemoveFlag(b *rt) {
	mapRemoveCore(b, true)
}

func mapRemoveCore(b *rt, wantFlag bool) {
	const kValue = 4 // removed value handle returned to caller
	a := b.a
	b.prologue()
	b.put(0, x64.RCX)
	b.put(1, x64.RDX)
	b.get(x64.RCX, 0)
	b.get(x64.RDX, 1)
	b.call("@map_find")
	gone := b.label()
	a.Test(x64.RCX, x64.RCX)
	a.Jcc(x64.E, gone)
	// Free the owned string key when cMode != 0; non-string keys are either value types or identity handles.
	b.put(2, x64.RAX) // matched bucket pointer
	a.MovLoad(x64.RDX, x64.RAX, bKey)
	b.put(3, x64.RDX) // key handle
	a.MovLoad(x64.RDX, x64.RAX, bVal)
	b.put(kValue, x64.RDX) // value handle saved before zeroing bVal
	b.get(x64.RAX, 0)      // reload table pointer (@map_find clobbers RDI)
	a.MovLoad(x64.R9, x64.RAX, cMode)
	a.Test(x64.R9, x64.R9)
	noFree := b.label()
	a.Jcc(x64.E, noFree)
	b.get(x64.RCX, 3)
	b.call("@free")
	a.Mark(noFree)
	b.get(x64.RSI, 2)
	a.MovImm(x64.R9, stateTomb)
	a.MovStore(x64.RSI, bState, x64.R9)
	a.Xor(x64.R9, x64.R9)
	a.MovStore(x64.RSI, bVal, x64.R9)
	b.get(x64.RDI, 0)
	a.MovLoad(x64.R9, x64.RDI, cLen)
	a.AddImm(x64.R9, -1)
	a.MovStore(x64.RDI, cLen, x64.R9)
	a.MovLoad(x64.R9, x64.RDI, cTomb)
	a.AddImm(x64.R9, 1)
	a.MovStore(x64.RDI, cTomb, x64.R9)
	a.MovImm(x64.R9, 1)
	a.LockXadd(x64.RDI, cVer, x64.R9)
	if wantFlag {
		a.MovImm(x64.RAX, 1)
	} else {
		b.get(x64.RAX, kValue)
	}
	b.epilogue()
	a.Mark(gone)
	a.Xor(x64.RAX, x64.RAX)
	b.epilogue()
}

// @map_next(RCX = table, RDX = startBucketPtr) -> RAX = next `stateUsed` bucket ptr, or 0 at end.
// Recomputes `cData + cCap * stride` from the table header on each step.
func mapNext(b *rt) {
	a := b.a
	b.prologue()
	b.put(0, x64.RCX)
	b.put(1, x64.RDX)

	// End pointer = cData + cCap * stride.
	b.get(x64.RDI, 0)
	a.MovLoad(x64.R9, x64.RDI, cData)
	a.MovLoad(x64.R10, x64.RDI, cCap)
	a.MovImm(x64.R8, stride)
	a.Imul(x64.R10, x64.R8)
	a.Add(x64.R10, x64.R9)
	b.get(x64.RSI, 1)

	top := b.label()
	got := b.label()
	none := b.label()
	done := b.label()
	a.Mark(top)
	a.Cmp(x64.RSI, x64.R10)
	a.Jcc(x64.AE, none)
	a.MovLoad(x64.RAX, x64.RSI, bState)
	a.CmpImm(x64.RAX, stateUsed)
	a.Jcc(x64.E, got) // return live bucket
	a.AddImm(x64.RSI, stride)
	a.Jmp(top)

	a.Mark(got)
	a.Mov(x64.RAX, x64.RSI)
	a.Jmp(done)
	a.Mark(none)
	a.Xor(x64.RAX, x64.RAX)
	a.Mark(done)
	b.epilogue()
}

// @map_clear(RCX = table) -> void.
// Resets all bucket slots to stateEmpty (0), clears cLen and cTomb, and increments cVer
// so active iterators detect concurrent modification. Owned entries must be released before calling.
func mapClear(b *rt) {
	a := b.a
	b.prologue()
	a.MovLoad(x64.RDI, x64.RCX, cData)
	a.MovLoad(x64.RDX, x64.RCX, cCap)
	a.MovImm(x64.R8, stride)
	a.Imul(x64.RDX, x64.R8)
	a.Add(x64.RDX, x64.RDI) // end pointer
	a.Xor(x64.RAX, x64.RAX)
	loop := b.label()
	done := b.label()
	a.Mark(loop)
	a.Cmp(x64.RDI, x64.RDX)
	a.Jcc(x64.AE, done)
	a.MovStore(x64.RDI, bState, x64.RAX)
	a.MovStore(x64.RDI, bKey, x64.RAX)
	a.MovStore(x64.RDI, bVal, x64.RAX)
	a.AddImm(x64.RDI, stride)
	a.Jmp(loop)
	a.Mark(done)
	a.MovStore(x64.RCX, cLen, x64.RAX)
	a.MovStore(x64.RCX, cTomb, x64.RAX)
	a.MovImm(x64.R9, 1)
	a.LockXadd(x64.RCX, cVer, x64.R9)
	b.epilogue()
}
