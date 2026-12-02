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

// thread.go starts threads, waits for them, and takes back the runtime state block a
// finished thread leaves behind. The language's name (a Thread<int> handle) holds an entry
// number in the table below, counting from 1, with 0 the empty handle, for the same reason the
// child-process tier has one: a running thread needs more than one number remembered (the system
// handle, the 64-bit value it hands back, where its own runtime state block begins) and one name
// cannot carry that. Each entry has six positions: handle, result, that thread's state block,
// the entry address of the function being started, its argument, and one spare. The table is
// static - a ledger counted across threads - and scanning, taking and releasing an entry happen
// under an exclusive lock; what lives inside one entry is touched only by that thread and by
// whoever started it.

package runtime

import (
	"neflang.org/nf/internal/pe"
	"neflang.org/nf/internal/x64"
)

const (
	// threadSlots is the number of slots in this table: that is the maximum number of threads that can be attached at once.
	// threadEntryBytes is the size of one slot (six positions, 48 bytes; the last position is currently unused).
	threadSlots      = 128
	threadEntryBytes = 48

	// The six positions in one slot.
	thHandle = 0  // OS thread handle; 0 means this slot is free
	thResult = 8  // the 64-bit value returned by the started function
	thBlock  = 16 // the start of that thread's own state block, returned by the waiting side after the join
	thEntry  = 24 // entry address of the started function
	thArg    = 32 // the single argument handed to it

	// Three codes: the joined thread ended in error, the table is full, or the thread could not be started.
	codeThreadErr   = 10094
	codeThreadFull  = 10095
	codeThreadStart = 10096

	// threadStackSlack uses the same value as StackSlack: the stack floor must be computed as the lowest point of the region the thread can actually use,
	// and that must use the same formula as the per-frame headroom checked at emission, so both places share one number.
	threadStackSlack = StackSlack

	memRelease = 0x00008000 // flag VirtualFree needs to release the whole reservation
	infinite   = 0xFFFFFFFF // WaitForSingleObject value for "wait forever"
)

// threadData lays out the table, the three sentences and that entry-address cell. The
// threadEntry cell holds where @thread_begin begins in the code section, written by the emit step
// at program start - the same arrangement as the default handler's landing, since only the emit
// step knows which offset each piece ends up at. @thread_start reads it and hands it to
// CreateThread, which starts the thread there. procLock guards the child-process table: a second
// thread is what makes scanning that table worth locking.
func threadData(put func(name string, bs []byte)) {
	put("threadTable", make([]byte, threadSlots*threadEntryBytes))
	put("threadEntry", make([]byte, 8))
	put("threadLock", make([]byte, 8))
	put("procLock", make([]byte, 8))
	put("sThreadErr", strObject("another thread exited with an error"))
	put("sThreadFull", strObject("too many concurrent threads for this process"))
	put("sThreadStart", strObject("cannot start this thread"))
}

// threadIndex is the shared opening of the two waiting routines: the handle sits in frame
// slot 0 and rsi comes back as the address of the table entry. A number beyond the entry count
// was never handed out by us (out of range jumps to bad); 0 and negatives are checked by the
// caller first.
func threadIndex(b *rt, bad x64.Label) {
	a := b.a
	b.get(x64.RSI, 0)
	b.get(x64.RAX, 0)
	a.CmpImm(x64.RAX, threadSlots)
	a.Jcc(x64.A, bad) // unsigned compare: a negative number here reads as "greater than the slot count"
	a.AddImm(x64.RSI, -1)
	a.MovImm(x64.RDX, threadEntryBytes)
	a.Imul(x64.RSI, x64.RDX)
	b.leaCell(x64.RAX, "threadTable")
	a.Add(x64.RSI, x64.RAX)
}

// @thread_begin (rcx = the address of this thread's table entry) is the first code the
// operating system runs on a new thread. Five steps: prepare this thread's state block (R12 is
// its start from then on), record where that block begins into its own entry, compute this
// thread's stack floor - the cell every frame compares against - attach this thread's default
// handler, then call the function being started. When it returns, the value handed back is
// written into that entry, the handler comes off, and @thread_exit ends this thread.
//
// An uncaught throw lands on the handler attached here: it prints this thread's error line and
// its call chain, then gives that throw's code to @thread_exit, which records it in the state
// block. It does NOT run the top-level release - that returns the top-level static positions,
// which belong to whoever started the thread; this thread's values are registered on its own
// frames, and the walk outward (@throw_walk) has already returned them frame by frame.
//
// This section never returns: all three exits (a normal end, an uncaught throw, the stack running
// out) end the thread inside @thread_exit or @die_stack, so the callee-saved registers (rbx, rsi,
// rdi and r12-r15) have nothing to give back. The system expects a thread start to return a
// number; this one never does, deliberately.
func threadBegin(b *rt) {
	const (
		bgEnt = 0 // address of this slot
	)
	a := b.a
	b.prologue()
	b.put(bgEnt, x64.RCX)
	b.call("@state_init")
	b.get(x64.RDX, bgEnt)
	a.MovStore(x64.RDX, thBlock, x64.R12) // record the block start in that slot: the waiting side returns it after the join
	// Keep a copy of this thread's own slot in its state block too: the @die_stack path does not go through the handler chain,
	// so this number is the only way to tell which thread it is running on. The program's main thread never writes its slot, so it reads as 0.
	b.get(x64.RCX, bgEnt)
	b.storeState(x64.RCX, StSelfEntry)
	// This thread's own stack floor: this section's stack base minus the promised stack, minus the headroom shared by every frame.
	a.MovFromTeb(x64.RAX, TebStackBase)
	a.AddImm(x64.RAX, -(pe.StackReserve - threadStackSlack))
	b.storeState(x64.RAX, StStackFloor)
	// This thread's default handler: an uncaught throw ends here.
	catch := b.label()
	a.LeaLabel(x64.RCX, catch)
	b.call("@push_handler")
	b.get(x64.R11, bgEnt)
	a.MovLoad(x64.R11, x64.R11, thEntry) // where the started function begins
	b.get(x64.RCX, bgEnt)
	a.MovLoad(x64.RCX, x64.RCX, thArg) // the single argument handed to it
	a.CallReg(x64.R11)
	b.get(x64.RDX, bgEnt)
	a.MovStore(x64.RDX, thResult, x64.RAX) // leave the returned value in the table
	b.call("@pop_handler")                 // normal exit: unlink it, leaving no residue on the chain
	a.MovImm(x64.RCX, 0)
	a.MovImm(x64.RDX, 0)
	b.call("@thread_exit") // normal end: leave the error code at 0

	// The uncaught path. When @throw_walk hits this one it has already unlinked it and returned it,
	// and the code and message remain in this thread's state block.
	a.Mark(catch)
	b.loadState(x64.RCX, StThrowCode)
	b.loadState(x64.RDX, StThrowMsg)
	b.call("@put_errline")
	b.call("@trace_print") // this thread's own call chain
	a.MovImm(x64.RCX, 1)
	b.loadState(x64.RDX, StThrowCode)
	b.call("@thread_exit") // the error code is recorded into the state block; that is the position the waiting side reads
	b.epilogue()
}

// @thread_start (rcx = entry address of the function to start, rdx = the argument handed to
// it) returns rax = the handle (a table entry from 1). Taking an entry and starting the thread
// happen under one lock: two threads starting threads at once must not pick the same entry.
// CreateThread's second parameter is 0, meaning "give it the stack the product header asks for" -
// exactly the 8 MiB the language promises, one per thread, the same number @thread_begin uses for
// its stack floor. The thread identifier is not taken: nothing here asks the system with it.
//
// A full table throws 10095 on the spot; when CreateThread hands back no handle the code is 10096
// with the system's number attached, the same answer as the child-process tier. Neither failure
// leaves a half-taken entry.
func threadStart(b *rt) {
	const (
		zFn    = 0 // entry address of the started function
		zArg   = 1 // the single argument handed to it
		zI     = 2 // which slot in the table was reached
		zEntry = 3 // address of that slot
		zHp    = 4 // handle returned by CreateThread
		zErr   = 5 // where the OS error number lands
	)
	a := b.a
	b.prologue()
	b.put(zFn, x64.RCX)
	b.put(zArg, x64.RDX)
	b.srwTake("threadLock")

	// Find the first free slot: a zero handle means nothing is attached.
	a.Xor(x64.RAX, x64.RAX)
	b.put(zI, x64.RAX)
	b.leaCell(x64.RSI, "threadTable")
	b.put(zEntry, x64.RSI)
	next := b.label()
	full := b.label()
	a.Mark(next)
	b.get(x64.RAX, zI)
	a.CmpImm(x64.RAX, threadSlots)
	a.Jcc(x64.AE, full)
	b.get(x64.RDX, zEntry)
	a.MovLoad(x64.RCX, x64.RDX, thHandle)
	a.Test(x64.RCX, x64.RCX)
	taken := b.label()
	a.Jcc(x64.E, taken)
	a.AddImm(x64.RDX, threadEntryBytes)
	b.put(zEntry, x64.RDX)
	b.get(x64.RAX, zI)
	a.AddImm(x64.RAX, 1)
	b.put(zI, x64.RAX)
	a.Jmp(next)

	a.Mark(taken)
	// Claim the slot: write the two values needed first, and fill the handle once CreateThread returns.
	b.get(x64.RAX, zEntry)
	b.get(x64.RCX, zFn)
	a.MovStore(x64.RAX, thEntry, x64.RCX)
	b.get(x64.RCX, zArg)
	a.MovStore(x64.RAX, thArg, x64.RCX)
	a.Xor(x64.RCX, x64.RCX)          // lpThreadAttributes: no security attributes
	a.Xor(x64.RDX, x64.RDX)          // dwStackSize = 0: use the number from the header
	b.leaCell(x64.R8, "threadEntry") // lpStartAddress: the first code the new thread enters
	a.MovLoad(x64.R8, x64.R8, 0)
	b.get(x64.R9, zEntry) // lpParameter: the address of this slot, so @thread_begin can find its own copy from it
	a.MovStore(x64.RBP, arg5, x64.RCX)
	a.MovStore(x64.RBP, arg6, x64.RCX) // lpThreadId: not needed
	b.impCall("CreateThread")
	a.MovStore(x64.RBP, int32(-8*(zHp+1)), x64.RAX)
	a.MovZX32(x64.RDX, x64.RBP, int32(-8*(zHp+1))) // only the low four bytes of the handle are used; clear the upper half
	a.Test(x64.RDX, x64.RDX)
	okHp := b.label()
	a.Jcc(x64.NE, okHp)

	// Start failed: wipe the whole slot and report the code 10096 sentence with the OS error number.
	b.get(x64.RAX, zEntry)
	a.Xor(x64.RCX, x64.RCX)
	a.MovStore(x64.RAX, thEntry, x64.RCX)
	a.MovStore(x64.RAX, thArg, x64.RCX)
	b.srwGive("threadLock")
	b.impCall("GetLastError")
	a.MovStore(x64.RBP, int32(-8*(zErr+1)), x64.RAX)
	a.MovZX32(x64.RCX, x64.RBP, int32(-8*(zErr+1)))
	b.leaCell(x64.RDX, "sThreadStart")
	a.MovImm(x64.R8, codeThreadStart)
	b.call("@proc_fail") // build "that sentence (OS number N)" and throw, never returning

	a.Mark(okHp)
	b.get(x64.RAX, zEntry)
	b.get(x64.RDX, zHp)
	a.MovStore(x64.RAX, thHandle, x64.RDX)
	b.srwGive("threadLock")
	b.get(x64.RAX, zI)
	a.AddImm(x64.RAX, 1) // handles start at 1, leaving 0 for the null handle
	b.epilogue()

	a.Mark(full)
	b.srwGive("threadLock") // release the lock before throwing: the throw step returns a block of memory, which takes the lock by a different path
	b.throwWith(codeThreadFull, "sThreadFull")
	b.epilogue()
}

// threadTail is the shared tail after waiting: give back that thread's state block, close the
// handle, wipe the entry. All three run under one lock, so one entry cannot be dismantled half by
// each of two waiters. After every system call the entry's address comes back from the frame:
// rcx, rdx and r8-r11 are caller-saved.
func threadTail(b *rt, zEntry int) {
	a := b.a
	b.srwTake("threadLock")
	b.get(x64.RCX, zEntry)
	a.MovLoad(x64.RCX, x64.RCX, thBlock)
	noBlock := b.label()
	a.Test(x64.RCX, x64.RCX)
	a.Jcc(x64.E, noBlock) // the thread is gone before it prepared its block: there was nothing to return anyway
	a.Xor(x64.RDX, x64.RDX)
	a.MovImm(x64.R8, memRelease)
	b.impCall("VirtualFree")
	a.Mark(noBlock)
	b.get(x64.RCX, zEntry)
	a.MovLoad(x64.RCX, x64.RCX, thHandle)
	b.impCall("CloseHandle")
	b.get(x64.RSI, zEntry)
	a.Xor(x64.RCX, x64.RCX)
	for off := 0; off <= thArg; off += 8 {
		a.MovStore(x64.RSI, int32(off), x64.RCX)
	}
	b.srwGive("threadLock")
}

// @thread_wait (rcx = handle) and @thread_join (rcx = handle) wait for that thread to finish
// and return the value it handed back. They do the same thing with one difference: wait() throws
// code 10094 when it reads that the thread ended with an error (that cell is not 0), while the
// automatic wait at the end of a name's scope does not - that thread already printed its own
// error line in its default handler, and throwing a second time in the middle of the main
// thread's clean-up would interrupt the clean-up.
//
// The wait uses the thread handle and waits until it finishes. Its answer is not examined: the
// handle in that entry came from us and only here closes it, so a failed wait could only be the
// program reaching this from somewhere wrong - the same treatment as closing an already closed
// handle, looking at whether the work got done rather than at the system's reply.
//
// The order is fixed: read the value and the error number, run the tail (give the block back,
// close the handle, wipe the entry), and only then throw. The entry is already clean before the
// throw, so when this name later reaches the end of its scope the automatic wait sees 0 and does
// nothing.
func threadWait(b *rt) { threadWaitBoth(b, true) }

// @thread_join is the non-throwing twin of @thread_wait, used where a name ends its scope.
func threadJoin(b *rt) { threadWaitBoth(b, false) }

func threadWaitBoth(b *rt, throwOnErr bool) {
	const (
		wHp  = 1 // OS handle of that thread
		wEnt = 2 // address of its slot in the table
		wRes = 3 // value returned by that thread
		wErr = 4 // error code left by that thread
	)
	a := b.a
	b.prologue()
	b.put(0, x64.RCX)

	bad := b.label() // that number is not one I handed out: same answer as "this slot was already collected"
	a.Test(x64.RCX, x64.RCX)
	a.Jcc(x64.LE, bad)
	threadIndex(b, bad)
	b.put(wEnt, x64.RSI)
	a.MovLoad(x64.RDX, x64.RSI, thHandle)
	gone := b.label() // this slot in the table was already collected
	a.Test(x64.RDX, x64.RDX)
	a.Jcc(x64.E, gone)
	b.put(wHp, x64.RDX)

	a.MovImm(x64.RDX, infinite)
	b.get(x64.RCX, wHp)
	b.impCall("WaitForSingleObject")

	// The value and the error code: the error code is in that thread's own block, which has not been returned yet, so it is still readable.
	b.get(x64.RAX, wEnt)
	a.MovLoad(x64.RDX, x64.RAX, thResult)
	b.put(wRes, x64.RDX)
	a.MovLoad(x64.RDX, x64.RAX, thBlock)
	a.Test(x64.RDX, x64.RDX)
	noBlock := b.label()
	gotErr := b.label()
	a.Jcc(x64.E, noBlock)
	a.MovLoad(x64.RDX, x64.RDX, StThreadError)
	b.put(wErr, x64.RDX)
	a.Jmp(gotErr)
	a.Mark(noBlock)
	a.Xor(x64.RDX, x64.RDX)
	b.put(wErr, x64.RDX)
	a.Mark(gotErr)

	threadTail(b, wEnt)
	b.get(x64.RAX, wRes)
	if throwOnErr {
		behind := b.label()
		b.get(x64.RDX, wErr)
		a.Test(x64.RDX, x64.RDX)
		a.Jcc(x64.E, behind)
		a.MovImm(x64.RCX, codeThreadErr)
		b.leaCell(x64.RDX, "sThreadErr")
		b.call("@throw")
		a.Mark(behind)
	}
	b.epilogue()

	a.Mark(gone)
	a.Mark(bad)
	if throwOnErr {
		// A null handle and "already joined once" produce the same answer: the family used when reading a member off a null handle.
		b.throwWith(codeNullRef, "sNullRef")
		b.epilogue()
	}
	a.Xor(x64.RAX, x64.RAX) // the automatic join: if that name no longer counts, do nothing
	b.epilogue()
}
