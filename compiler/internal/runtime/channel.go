// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.
//
// The NEF Output Exception (see LICENSE-EXCEPTION at the repository root) applies
// to this file.

package runtime

import "neflang.org/nf/internal/x64"

// channel.go implements bounded Channel<T> handles as generational indices into a
// chunked VirtualAlloc directory guarded by channelLock, with one SRWLOCK and two
// CONDITION_VARIABLEs per entry. Each entry is 104 bytes, 8-byte aligned.
// Lock order is strict: channelLock is released before acquiring entry.srw or
// sleeping on a condition variable; a handle's refCount keeps its entry alive
// while channelLock is not held.

const (
	codeChanCap    = codeCell // 10030: channel capacity must be positive
	codeChanClosed = 10126    // send on closed channel, or recv on closed and empty channel
	codeChanFull   = 10127    // channel handle directory is full
	codeChanBad    = 10128    // null, stale or released channel handle
	codeChanOOM    = 10129    // channel ring buffer allocation failed
	chanEntryBytes = 104      // 13 eight-byte fields
	chanChunkSlots = 128
	chanSlotLimit  = 1 << 20 // maximum number of live handles ever allocated

	chGen        = 0
	chRef        = 8
	chCap        = 16
	chHead       = 24
	chTail       = 32
	chCount      = 40
	chClosed     = 48
	chBuf        = 56
	chSRW        = 64
	chCVNotFull  = 72
	chCVNotEmpty = 80
	chElemDesc   = 88
	chDestroyFn  = 96

	chanLookupSlot = 20 // frame slot reserved by chanLookup, kept clear of callers' slots
)

func channelData(put func(name string, bs []byte)) {
	put("channelTable", make([]byte, 8))
	put("channelLock", make([]byte, 8))
	put("channelNextGen", make([]byte, 8))
	put("activeChannels", make([]byte, 8))
	put("sChanBad", strObject("this channel is closed or no longer valid"))
	put("sChanFull", strObject("too many open channels"))
	put("sChanCap", strObject("channel capacity must be positive"))
	put("sChanClosed", strObject("cannot use a closed channel"))
	put("sChanOOM", strObject("channel ring buffer allocation failed"))
}

// chanEnsureChunk ensures the chunk directory holds chunkSlot (in RAX on entry)
// and returns its VirtualAlloc block address in RAX. Caller holds channelLock.
func chanEnsureChunk(b *rt, chunkSlot int, fail x64.Label) {
	a := b.a
	b.get(x64.RDX, chunkSlot)
	a.AddImm(x64.RDX, 1)
	a.ShlImm(x64.RDX, 3)
	b.storageCell(x64.RCX, "channelTable")
	b.call("@buf_ensure")
	b.loadPtrCell(x64.R10, "channelTable")
	b.get(x64.RAX, chunkSlot)
	a.ShlImm(x64.RAX, 3)
	a.Add(x64.R10, x64.RAX)
	a.MovLoad(x64.RAX, x64.R10, 0)
	ok := b.label()
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.NE, ok)
	a.Xor(x64.RCX, x64.RCX)
	a.MovImm(x64.RDX, chanChunkSlots*chanEntryBytes)
	a.MovImm(x64.R8, allocCommitReserve)
	a.MovImm(x64.R9, pageReadWrite)
	b.impCall("VirtualAlloc")
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, fail)
	b.get(x64.R11, chunkSlot)
	a.ShlImm(x64.R11, 3)
	b.loadPtrCell(x64.R9, "channelTable")
	a.Add(x64.R11, x64.R9)
	a.MovStore(x64.R11, 0, x64.RAX)
	a.Mark(ok)
}

// chanLookup validates the first-argument handle in RCX under channelLock, releases
// the lock, and leaves RSI pointing at the 104-byte entry and RAX = handle.
// On failure it releases channelLock and jumps to bad.
func chanLookup(b *rt, bad x64.Label) {
	a := b.a
	b.put(chanLookupSlot, x64.RCX)
	b.srwTake("channelLock")
	badLocked := b.label()
	b.get(x64.RCX, chanLookupSlot)
	a.Mov(x64.RAX, x64.RCX)
	a.ShrImm(x64.RAX, 32) // generation
	a.Mov(x64.R8, x64.RAX)
	a.Test(x64.R8, x64.R8)
	a.Jcc(x64.E, badLocked)
	a.ShlImm(x64.RCX, 32)
	a.ShrImm(x64.RCX, 32) // 1-based flat slot
	a.Test(x64.RCX, x64.RCX)
	a.Jcc(x64.E, badLocked)
	a.AddImm(x64.RCX, -1)
	a.Mov(x64.R9, x64.RCX)
	a.ShrImm(x64.R9, 7) // chunk number
	a.AndImm(x64.RCX, chanChunkSlots-1)
	a.MovImm(x64.R10, chanEntryBytes)
	a.Imul(x64.RCX, x64.R10) // entry offset is 104 bytes, not a power of two
	b.loadPtrCell(x64.R10, "channelTable")
	a.Test(x64.R10, x64.R10)
	a.Jcc(x64.E, badLocked)
	a.MovLoad(x64.R11, x64.R10, -8)
	a.ShrImm(x64.R11, 3)
	a.Cmp(x64.R11, x64.R9)
	a.Jcc(x64.BE, badLocked)
	a.ShlImm(x64.R9, 3)
	a.Add(x64.R10, x64.R9)
	a.MovLoad(x64.R10, x64.R10, 0)
	a.Test(x64.R10, x64.R10)
	a.Jcc(x64.E, badLocked)
	a.Add(x64.R10, x64.RCX)
	a.Mov(x64.RSI, x64.R10)
	a.MovLoad(x64.R9, x64.RSI, chGen)
	a.Cmp(x64.R9, x64.R8)
	a.Jcc(x64.NE, badLocked)
	b.srwGive("channelLock")
	b.get(x64.RAX, chanLookupSlot)
	okExit := b.label()
	a.Jmp(okExit)
	a.Mark(badLocked)
	b.srwGive("channelLock")
	a.Jmp(bad)
	a.Mark(okExit)
}

// chanLockEntry / chanUnlockEntry acquire and release entry.srw (RSI = entry).
// Win64 keeps RSI across system calls; only volatile registers are clobbered.
func chanLockEntry(b *rt) {
	b.a.LeaMem(x64.RCX, x64.RSI, chSRW)
	b.impCall("AcquireSRWLockExclusive")
}

func chanUnlockEntry(b *rt) {
	b.a.LeaMem(x64.RCX, x64.RSI, chSRW)
	b.impCall("ReleaseSRWLockExclusive")
}

// chanSleep waits on entry's condition variable while holding entry.srw, then
// reacquires entry.srw exclusively (R9 = 0) before returning.
func chanSleep(b *rt, cvOff int32) {
	a := b.a
	a.LeaMem(x64.RCX, x64.RSI, cvOff)
	a.LeaMem(x64.RDX, x64.RSI, chSRW)
	a.MovImm(x64.R8, -1) // INFINITE
	a.Xor(x64.R9, x64.R9)
	b.impCall("SleepConditionVariableSRW")
}

func chanWake(b *rt, cvOff int32, all bool) {
	b.a.LeaMem(x64.RCX, x64.RSI, cvOff)
	if all {
		b.impCall("WakeAllConditionVariable")
	} else {
		b.impCall("WakeConditionVariable")
	}
}

func chanWakeAll(b *rt, cvOff int32) { chanWake(b, cvOff, true) }

// chanDestroyVal calls destroyFn(val, elemDesc) when destroyFn is present.
// RSI points at the entry; val is the register holding the element value.
func chanDestroyVal(b *rt, val int) {
	const (
		sVal   = 19
		sEntry = 18
	)
	a := b.a
	b.put(sEntry, x64.RSI)
	b.put(sVal, val)
	a.MovLoad(x64.RAX, x64.RSI, chDestroyFn)
	skip := b.label()
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, skip)
	a.Mov(x64.R11, x64.RAX)
	b.get(x64.RCX, sVal)
	a.MovLoad(x64.RDX, x64.RSI, chElemDesc)
	a.CallReg(x64.R11)
	a.Mark(skip)
	// nef.destroy is compiler-generated code and may use RSI; restore the entry pointer.
	b.get(x64.RSI, sEntry)
}

// @chan_new(rcx = cap, rdx = elemDesc, r8 = destroyFn) -> rax = handle.
func channelNew(b *rt) {
	const (
		sCap = iota
		sDesc
		sDestroy
		sI
		sChunk
	)
	a := b.a
	b.prologue()
	capOK, full, oom, tableFail, scan, found, zeroLoop := b.label(), b.label(), b.label(), b.label(), b.label(), b.label(), b.label()
	b.put(sCap, x64.RCX)
	b.put(sDesc, x64.RDX)
	b.put(sDestroy, x64.R8)
	a.Test(x64.RCX, x64.RCX)
	a.Jcc(x64.G, capOK)
	b.throwWith(codeChanCap, "sChanCap")
	b.epilogue()

	a.Mark(capOK)
	b.srwTake("channelLock")
	a.Xor(x64.RAX, x64.RAX)
	b.put(sI, x64.RAX)
	a.Mark(scan)
	b.get(x64.RAX, sI)
	a.CmpImm(x64.RAX, chanSlotLimit)
	a.Jcc(x64.AE, full)
	a.ShrImm(x64.RAX, 7)
	b.put(sChunk, x64.RAX)
	chanEnsureChunk(b, sChunk, tableFail)
	b.loadPtrCell(x64.R10, "channelTable")
	b.get(x64.R9, sChunk)
	a.ShlImm(x64.R9, 3)
	a.Add(x64.R10, x64.R9)
	a.MovLoad(x64.R10, x64.R10, 0) // chunk base
	b.get(x64.R9, sI)
	a.AndImm(x64.R9, chanChunkSlots-1)
	a.MovImm(x64.R11, chanEntryBytes)
	a.Imul(x64.R9, x64.R11)
	a.Add(x64.R10, x64.R9)
	a.Mov(x64.RSI, x64.R10) // RSI = candidate entry
	a.MovLoad(x64.R9, x64.RSI, chGen)
	a.Test(x64.R9, x64.R9)
	a.Jcc(x64.E, found)
	b.get(x64.R9, sI)
	a.AddImm(x64.R9, 1)
	b.put(sI, x64.R9)
	a.Jmp(scan)

	a.Mark(found)
	// Zero all 13 eight-byte fields (a reused slot may hold stale fields).
	a.Mov(x64.RDI, x64.RSI)
	a.MovImm(x64.RCX, chanEntryBytes/8)
	a.Xor(x64.RAX, x64.RAX)
	a.Mark(zeroLoop)
	a.MovStore(x64.RDI, 0, x64.RAX)
	a.AddImm(x64.RDI, 8)
	a.AddImm(x64.RCX, -1)
	a.Test(x64.RCX, x64.RCX)
	a.Jcc(x64.NE, zeroLoop)

	// Allocate the ring buffer (cap * 8 bytes) before publishing the entry.
	a.MovImm(x64.R8, allocCommitReserve)
	a.MovImm(x64.R9, pageReadWrite)
	a.Xor(x64.RCX, x64.RCX)
	b.get(x64.RDX, sCap)
	a.ShlImm(x64.RDX, 3)
	b.impCall("VirtualAlloc")
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, oom)
	a.MovStore(x64.RSI, chBuf, x64.RAX)

	b.loadCell(x64.R9, "channelNextGen")
	a.AddImm(x64.R9, 1)
	b.storeCell(x64.R9, "channelNextGen")
	a.MovStore(x64.RSI, chGen, x64.R9) // generation starts at 1
	b.put(sChunk, x64.R9)              // keep gen across the Win32 calls below
	a.MovImm(x64.R10, 1)
	a.MovStore(x64.RSI, chRef, x64.R10)
	b.get(x64.R10, sCap)
	a.MovStore(x64.RSI, chCap, x64.R10)
	b.get(x64.R10, sDesc)
	a.MovStore(x64.RSI, chElemDesc, x64.R10)
	b.get(x64.R10, sDestroy)
	a.MovStore(x64.RSI, chDestroyFn, x64.R10)

	// All-zero SRWLOCK is statically initialized on Win32; initialize both CVs.
	a.LeaMem(x64.RCX, x64.RSI, chCVNotFull)
	b.impCall("InitializeConditionVariable")
	a.LeaMem(x64.RCX, x64.RSI, chCVNotEmpty)
	b.impCall("InitializeConditionVariable")

	b.loadCell(x64.RCX, "activeChannels")
	a.AddImm(x64.RCX, 1)
	b.storeCell(x64.RCX, "activeChannels")

	// handle = (gen << 32) | (flat index + 1).
	b.get(x64.R9, sChunk)
	a.ShlImm(x64.R9, 32)
	b.get(x64.R10, sI)
	a.AddImm(x64.R10, 1)
	a.Or(x64.R9, x64.R10)
	// srwGive clobbers volatile registers, so park the handle across it.
	b.put(sI, x64.R9)
	b.srwGive("channelLock")
	b.get(x64.RAX, sI)
	b.epilogue()

	a.Mark(full)
	b.srwGive("channelLock")
	b.throwWith(codeChanFull, "sChanFull")
	b.epilogue()

	a.Mark(oom)
	b.srwGive("channelLock")
	b.throwWith(codeChanOOM, "sChanOOM")
	b.epilogue()

	a.Mark(tableFail)
	b.srwGive("channelLock")
	b.throwWith(codeChanFull, "sChanFull")
	b.epilogue()
}

// @chan_clone(rcx = handle) -> rax = same handle with refCount + 1.
func channelClone(b *rt) {
	a := b.a
	b.prologue()
	bad := b.label()
	chanLookup(b, bad)
	a.MovImm(x64.RCX, 1)
	a.LockXadd(x64.RSI, chRef, x64.RCX)
	b.epilogue()
	a.Mark(bad)
	b.throwWith(codeChanBad, "sChanBad")
	b.epilogue()
}

// @chan_send(rcx = handle, rdx = val).
func channelSend(b *rt) {
	const sVal = 0
	a := b.a
	b.prologue()
	bad, wait, closedFail, storeVal, tailOK := b.label(), b.label(), b.label(), b.label(), b.label()
	b.put(sVal, x64.RDX)
	chanLookup(b, bad)
	chanLockEntry(b)

	a.Mark(wait)
	a.MovLoad(x64.R8, x64.RSI, chCount)
	a.MovLoad(x64.R9, x64.RSI, chCap)
	a.MovLoad(x64.R10, x64.RSI, chClosed)
	a.Test(x64.R10, x64.R10)
	a.Jcc(x64.NE, closedFail)
	a.Cmp(x64.R8, x64.R9)
	a.Jcc(x64.B, storeVal)
	chanSleep(b, chCVNotFull)
	a.Jmp(wait)

	a.Mark(closedFail)
	// The caller's take guard owns val on this throwing path and destroys it once
	// during unwind; destroying it here as well would double-free.
	chanUnlockEntry(b)
	b.throwWith(codeChanClosed, "sChanClosed")
	b.epilogue()

	a.Mark(storeVal)
	a.MovLoad(x64.R8, x64.RSI, chTail)
	a.MovLoad(x64.R9, x64.RSI, chBuf)
	a.ShlImm(x64.R8, 3)
	a.Add(x64.R9, x64.R8)
	b.get(x64.R10, sVal)
	a.MovStore(x64.R9, 0, x64.R10)

	a.MovLoad(x64.R8, x64.RSI, chTail)
	a.AddImm(x64.R8, 1)
	a.MovLoad(x64.R9, x64.RSI, chCap)
	a.Cmp(x64.R8, x64.R9)
	a.Jcc(x64.B, tailOK)
	a.Xor(x64.R8, x64.R8)
	a.Mark(tailOK)
	a.MovStore(x64.RSI, chTail, x64.R8)

	a.MovLoad(x64.R8, x64.RSI, chCount)
	a.AddImm(x64.R8, 1)
	a.MovStore(x64.RSI, chCount, x64.R8)
	chanWake(b, chCVNotEmpty, false)
	chanUnlockEntry(b)
	b.epilogue()

	a.Mark(bad)
	b.throwWith(codeChanBad, "sChanBad")
	b.epilogue()
}

// @chan_recv(rcx = handle) -> rax = val.
func channelRecv(b *rt) {
	const sVal = 0
	a := b.a
	b.prologue()
	bad, wait, closedEmpty, takeVal, headOK := b.label(), b.label(), b.label(), b.label(), b.label()
	chanLookup(b, bad)
	chanLockEntry(b)

	a.Mark(wait)
	a.MovLoad(x64.R8, x64.RSI, chCount)
	a.Test(x64.R8, x64.R8)
	a.Jcc(x64.NE, takeVal)
	a.MovLoad(x64.R9, x64.RSI, chClosed)
	a.Test(x64.R9, x64.R9)
	a.Jcc(x64.NE, closedEmpty)
	chanSleep(b, chCVNotEmpty)
	a.Jmp(wait)

	a.Mark(closedEmpty)
	chanUnlockEntry(b)
	b.throwWith(codeChanClosed, "sChanClosed")
	b.epilogue()

	a.Mark(takeVal)
	a.MovLoad(x64.R8, x64.RSI, chHead)
	a.MovLoad(x64.R9, x64.RSI, chBuf)
	a.ShlImm(x64.R8, 3)
	a.Add(x64.R9, x64.R8)
	a.MovLoad(x64.R10, x64.R9, 0)
	b.put(sVal, x64.R10)

	a.MovLoad(x64.R8, x64.RSI, chHead)
	a.AddImm(x64.R8, 1)
	a.MovLoad(x64.R9, x64.RSI, chCap)
	a.Cmp(x64.R8, x64.R9)
	a.Jcc(x64.B, headOK)
	a.Xor(x64.R8, x64.R8)
	a.Mark(headOK)
	a.MovStore(x64.RSI, chHead, x64.R8)

	a.MovLoad(x64.R8, x64.RSI, chCount)
	a.AddImm(x64.R8, -1)
	a.MovStore(x64.RSI, chCount, x64.R8)
	chanWake(b, chCVNotFull, false)
	chanUnlockEntry(b)
	b.get(x64.RAX, sVal)
	b.epilogue()

	a.Mark(bad)
	b.throwWith(codeChanBad, "sChanBad")
	b.epilogue()
}

// @chan_close(rcx = handle): idempotent; wakes all waiting senders and receivers.
func channelClose(b *rt) {
	a := b.a
	b.prologue()
	bad := b.label()
	chanLookup(b, bad)
	chanLockEntry(b)
	a.MovImm(x64.R8, 1)
	a.MovStore(x64.RSI, chClosed, x64.R8)
	chanWakeAll(b, chCVNotFull)
	chanWakeAll(b, chCVNotEmpty)
	chanUnlockEntry(b)
	b.epilogue()
	a.Mark(bad)
	b.throwWith(codeChanBad, "sChanBad")
	b.epilogue()
}

// @chan_release(rcx = handle): atomic refCount - 1; only the last holder
// destroys leftover elements, frees the ring buffer and clears the slot.
func channelRelease(b *rt) {
	const sI = 0
	a := b.a
	b.prologue()
	bad, done, drain, drained, mod, modOK := b.label(), b.label(), b.label(), b.label(), b.label(), b.label()
	// Scope-exit teardown may pass a null handle (e.g. after a failed channel.new).
	a.Test(x64.RCX, x64.RCX)
	a.Jcc(x64.E, done)
	chanLookup(b, bad)
	a.MovImm(x64.RCX, -1)
	a.LockXadd(x64.RSI, chRef, x64.RCX)
	a.CmpImm(x64.RCX, 1)
	a.Jcc(x64.NE, done)

	a.Xor(x64.R8, x64.R8)
	b.put(sI, x64.R8)
	a.Mark(drain)
	a.MovLoad(x64.R8, x64.RSI, chCount)
	b.get(x64.R9, sI)
	a.Cmp(x64.R9, x64.R8)
	a.Jcc(x64.AE, drained)
	// index = (head + i) % cap
	a.MovLoad(x64.R10, x64.RSI, chHead)
	a.Add(x64.R10, x64.R9)
	a.MovLoad(x64.R8, x64.RSI, chCap)
	a.Mark(mod)
	a.Cmp(x64.R10, x64.R8)
	a.Jcc(x64.B, modOK)
	a.Sub(x64.R10, x64.R8)
	a.Jmp(mod)
	a.Mark(modOK)
	a.ShlImm(x64.R10, 3)
	a.MovLoad(x64.R9, x64.RSI, chBuf)
	a.Add(x64.R9, x64.R10)
	a.MovLoad(x64.R10, x64.R9, 0)
	b.get(x64.R8, sI)
	a.AddImm(x64.R8, 1)
	b.put(sI, x64.R8)
	chanDestroyVal(b, x64.R10)
	a.Jmp(drain)

	a.Mark(drained)
	a.MovLoad(x64.RCX, x64.RSI, chBuf)
	a.Xor(x64.RDX, x64.RDX)
	a.MovImm(x64.R8, 0x8000) // MEM_RELEASE
	b.impCall("VirtualFree")
	b.srwTake("channelLock")
	a.Xor(x64.RAX, x64.RAX)
	a.MovStore(x64.RSI, chGen, x64.RAX)
	b.loadCell(x64.RCX, "activeChannels")
	a.AddImm(x64.RCX, -1)
	b.storeCell(x64.RCX, "activeChannels")
	b.srwGive("channelLock")
	a.Jmp(done)

	a.Mark(bad)
	b.throwWith(codeChanBad, "sChanBad")
	b.epilogue()

	a.Mark(done)
	b.epilogue()
}
