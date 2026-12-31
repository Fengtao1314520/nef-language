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

// proc.go implements the `process` module via kernel32.dll (without invoking a shell):
//
//	@proc_start(cmdLine) -> 64-bit Process handle (throws 10111 on start failure, 10112 if full)
//	@proc_wait(handle)   -> child exit code (throws 10110 on wait/exit-code failure)
//	@proc_close(handle)  -> terminates child if running, closes OS process handle, zeroes table slot
//
// `Process` values are 64-bit generational handles: the low 32 bits are a 1-based flat index into
// a chunked `procTable`, the high 32 bits the generation stored in that entry. Chunks of 128
// entries are allocated with VirtualAlloc and never move, while the directory of chunk pointers
// grows on the heap under procLock. A zero OS handle marks a free slot; the generation persists
// after release and is incremented on the next claim, so a stale handle can neither close nor
// wait on a later child that reused the same slot. CreateProcessW returns both process and primary
// thread handles; the thread handle is closed immediately upon start, and `procTable` stores the
// OS process handle protected by `procLock`. Command lines are passed verbatim to CreateProcessW.

import "neflang.org/nf/internal/x64"

// Built-in error codes for `process` (appending "(OS error N)" when a Win32 error is present).
const (
	codeProcAsk     = 10110 // wait or exit-code query failed
	codeProcStart   = 10111 // CreateProcessW or command-line conversion failed
	codeProcFull    = 10112 // procTable could not grow to hold another child
	codeProcPipe    = 10116 // CreatePipe/SetHandleInformation failed
	codeProcThread  = 10117 // CreateThread failed for an output reader
	codeProcMem     = 10118 // an output reader could not grow its capture buffer
	codeProcTimeout = 10123 // child process exceeded timeout_ms in process.exec
	waitTimeoutCode = 0x102 // Win32 WAIT_TIMEOUT
)

const (
	procChunkSlots      = 128 // entries per stable VirtualAlloc chunk
	procEntryBytes      = 16  // OS process handle, generation
	procGen             = 8   // generation offset in an entry; survives slot release
	procStartupInfoSize = 104 // sizeof(STARTUPINFOW) on Win64

	// STARTUPINFOW offsets used by process.run (the rest of the structure stays zero).
	siFlags     = 60
	siStdInput  = 80
	siStdOutput = 88
	siStdError  = 96
	// STARTF_USESTDHANDLES: hStdInput/hStdOutput/hStdError are the three handles below.
	startFUseStdHandles = 0x00000100
	handleFlagInherit   = 0x00000001

	// One reader control block lives in the caller's thread state block: the helper thread
	// owns the read handle and the VirtualAlloc buffer, and the caller joins it before reading.
	ctlHandle  = 0
	ctlBase    = 8 // data pointer; its capacity is the eight bytes in front of it
	ctlLen     = 16
	ctlErr     = 24 // 0 = fine, 1 = buffer out of memory, 2 = ReadFile failed
	ctlScratch = 32 // discard buffer after a capture failure, so the child still cannot block
	ctlSize    = 96

	procReadChunk   = 4096 // bytes requested from ReadFile per round
	procDiscard     = 64   // read size once capture has failed
	errorBrokenPipe = 109  // ERROR_BROKEN_PIPE: the child closed its write end
)

// procData reserves `procTable` (the directory pointer) and built-in error message string objects.
// Per-thread STARTUPINFOW (`procSI`, 128 bytes with only `cb` set to 104), PROCESS_INFORMATION
// (`procPI`, 32 bytes), and `procExit` live in the thread-local state block (`stateCells`).
func procData(put func(name string, bs []byte)) {
	put("procTable", make([]byte, 8))
	put("sProcStart", strObject("failed to start process"))
	put("sProcWait", strObject("failed to wait for process"))
	put("sProcExit", strObject("failed to read process exit code"))
	put("sProcFull", strObject("too many running child processes"))
	put("sProcTimeout", strObject("process timed out"))
}

// procFailPlain throws without an operating-system number suffix. Reused by the argument and
// capture-buffer checks, which have no Win32 error to report.
func procFailPlain(b *rt, msgName string, code int64) {
	b.a.MovImm(x64.RCX, 0)
	b.leaCell(x64.RDX, msgName)
	b.a.MovImm(x64.R8, code)
	b.call("@proc_fail")
}

// procFailStored throws with the Win32 number previously parked in slot. Cleanup may call
// further Win32 routines, so the number must be saved before those calls.
func procFailStored(b *rt, slot int, msgName string, code int64) {
	b.get(x64.RAX, slot)
	procFailLastError(b, slot, msgName, code)
}

// procCloseSlot closes a handle kept in a frame slot when it is non-zero, then zeroes the slot.
func procCloseSlot(b *rt, slot int) {
	a := b.a
	done := b.label()
	b.get(x64.RCX, slot)
	a.Test(x64.RCX, x64.RCX)
	a.Jcc(x64.E, done)
	b.impCall("CloseHandle")
	a.Xor(x64.RCX, x64.RCX)
	b.put(slot, x64.RCX)
	a.Mark(done)
}

// procWaitCloseSlot is procCloseSlot for a handle another thread must finish using first.
func procWaitCloseSlot(b *rt, slot int) {
	a := b.a
	done := b.label()
	b.get(x64.RCX, slot)
	a.Test(x64.RCX, x64.RCX)
	a.Jcc(x64.E, done)
	a.MovImm(x64.RDX, infinite)
	b.impCall("WaitForSingleObject")
	b.get(x64.RCX, slot)
	b.impCall("CloseHandle")
	a.Xor(x64.RCX, x64.RCX)
	b.put(slot, x64.RCX)
	a.Mark(done)
}

// procFreeCtl returns the reader's VirtualAlloc buffer (if any) to the system. The caller has
// already joined that reader, so no other thread is touching the block.
func procFreeCtl(b *rt, cell string) {
	a := b.a
	b.leaCell(x64.R10, cell)
	done := b.label()
	a.MovLoad(x64.RCX, x64.R10, ctlBase)
	a.Test(x64.RCX, x64.RCX)
	a.Jcc(x64.E, done)
	a.AddImm(x64.RCX, -8) // VirtualAlloc returned base; the capacity sits in front of the data
	a.Xor(x64.RDX, x64.RDX)
	a.MovImm(x64.R8, memRelease)
	b.impCall("VirtualFree")
	b.leaCell(x64.R10, cell)
	a.Xor(x64.RCX, x64.RCX)
	a.MovStore(x64.R10, ctlBase, x64.RCX)
	a.Mark(done)
}

// @proc_fail(RCX = osErr, RDX = baseMsg, R8 = errCode) -> noreturn.
// Formats `<baseMsg>` or `<baseMsg> (OS error <osErr>)` (when RCX != 0, reusing `sNetNum` and
// `sNetClose`) and invokes @throw.
func procFail(b *rt) {
	const (
		fNum  = 0 // Win32 error code (0 = omit suffix)
		fText = 1 // accumulated message string handle
		fPart = 2 // newly concatenated string handle
		fCode = 3 // Nef error code
		fDig  = 4 // formatted decimal OS error string
	)
	a := b.a
	b.prologue()
	b.put(fNum, x64.RCX)
	b.put(fText, x64.RDX)
	b.put(fCode, x64.R8)

	// Concatenate piece onto fText and @free the previous intermediate handle
	// (static string objects have header size 0, so @free is a no-op on the initial message).
	cat := func(piece func()) {
		b.get(x64.RCX, fText)
		piece()
		b.call("@str_cat")
		b.put(fPart, x64.RAX)
		b.get(x64.RCX, fText)
		b.call("@free")
		b.get(x64.RAX, fPart)
		b.put(fText, x64.RAX)
	}
	from := func(name string) func() { return func() { b.leaCell(x64.RDX, name) } }

	noNum := b.label()
	b.get(x64.RAX, fNum)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, noNum)
	cat(from("sNetNum"))
	b.get(x64.RCX, fNum)
	b.call("@int_str")
	b.put(fDig, x64.RAX)
	cat(func() { b.get(x64.RDX, fDig) })
	b.get(x64.RCX, fDig)
	b.call("@free")
	cat(from("sNetClose"))
	a.Mark(noNum)

	b.get(x64.RCX, fCode)
	b.get(x64.RDX, fText)
	b.call("@throw")
	b.epilogue()
}

// procFailLastError zero-extends the 32-bit DWORD in RAX via frame slot `slot` and calls @proc_fail.
func procFailLastError(b *rt, slot int, msgName string, code int64) {
	a := b.a
	a.MovStore(x64.RBP, int32(-8*(slot+1)), x64.RAX)
	a.MovZX32(x64.RCX, x64.RBP, int32(-8*(slot+1)))
	b.leaCell(x64.RDX, msgName)
	a.MovImm(x64.R8, code)
	b.call("@proc_fail")
}

// procEnsureChunk (chunk number in frame slot `chunkSlot`) makes sure that chunk exists and
// leaves its address in RAX. The directory may move; chunks never do. A failure to allocate
// either one jumps to `fail`, whose caller still holds procLock.
func procEnsureChunk(b *rt, chunkSlot int, fail x64.Label) {
	a := b.a
	b.get(x64.RDX, chunkSlot)
	a.AddImm(x64.RDX, 1)
	a.ShlImm(x64.RDX, 3) // directory bytes needed for this chunk
	b.storageCell(x64.RCX, "procTable")
	b.call("@buf_ensure")
	b.loadPtrCell(x64.R10, "procTable")
	b.get(x64.RAX, chunkSlot)
	a.ShlImm(x64.RAX, 3)
	a.Add(x64.R10, x64.RAX)
	a.MovLoad(x64.RAX, x64.R10, 0) // an already allocated chunk is stable
	ok := b.label()
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.NE, ok)
	a.Xor(x64.RCX, x64.RCX)
	a.MovImm(x64.RDX, procChunkSlots*procEntryBytes)
	a.MovImm(x64.R8, allocCommitReserve)
	a.MovImm(x64.R9, pageReadWrite)
	b.impCall("VirtualAlloc")
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, fail)
	// R10 is caller-saved: VirtualAlloc wiped the directory-slot address. Rebuild it
	// from the chunk number and the (possibly updated) directory pointer before storing.
	b.get(x64.R11, chunkSlot)
	a.ShlImm(x64.R11, 3)
	b.loadPtrCell(x64.R9, "procTable")
	a.Add(x64.R11, x64.R9)
	a.MovStore(x64.R11, 0, x64.RAX)
	a.Mark(ok)
}

// procLookup decodes the generational handle in frame slot `hSlot` and leaves RSI pointing at
// its entry. procLock must be held; `bad` must release it before throwing or returning. A zero
// handle, an out-of-range index, or a generation mismatch all jump to `bad`.
func procLookup(b *rt, bad x64.Label, hSlot int) {
	a := b.a
	b.get(x64.RAX, hSlot)
	a.ShrImm(x64.RAX, 32) // generation
	a.Mov(x64.R8, x64.RAX)
	b.get(x64.RCX, hSlot)
	a.ShlImm(x64.RCX, 32)
	a.ShrImm(x64.RCX, 32) // 1-based flat index, zero-extended
	a.Test(x64.RCX, x64.RCX)
	a.Jcc(x64.E, bad)
	a.AddImm(x64.RCX, -1)
	a.Mov(x64.R9, x64.RCX)
	a.ShrImm(x64.R9, 7) // chunk number
	a.AndImm(x64.RCX, procChunkSlots-1)
	a.ShlImm(x64.RCX, 4) // byte offset in that chunk
	b.loadPtrCell(x64.R10, "procTable")
	a.Test(x64.R10, x64.R10)
	a.Jcc(x64.E, bad)
	// The directory's header records its byte size; divide by eight to get the chunk count.
	a.MovLoad(x64.R11, x64.R10, -8)
	a.ShrImm(x64.R11, 3)
	a.Cmp(x64.R11, x64.R9)
	a.Jcc(x64.BE, bad)
	a.ShlImm(x64.R9, 3)
	a.Add(x64.R10, x64.R9)
	a.MovLoad(x64.R10, x64.R10, 0)
	a.Test(x64.R10, x64.R10)
	a.Jcc(x64.E, bad)
	a.Add(x64.R10, x64.RCX)
	a.Mov(x64.RSI, x64.R10)
	a.MovLoad(x64.R9, x64.RSI, procGen)
	a.Cmp(x64.R9, x64.R8)
	a.Jcc(x64.NE, bad)
	// A zero hProcess marks a slot already reclaimed by @proc_wait or @proc_close.
	a.MovLoad(x64.R9, x64.RSI, 0)
	a.Test(x64.R9, x64.R9)
	a.Jcc(x64.E, bad)
}

// @proc_start(RCX = cmdLine string) -> RAX = 64-bit `Process` handle.
// Converts `cmdLine` into mutable UTF-16 buffer `wPath` and invokes CreateProcessW.
// Empty or overlong command lines throw 10111 without an OS error suffix.
func procStart(b *rt) {
	const (
		zCmd    = 0 // command line string handle
		zI      = 1 // flat scan index, 0 based
		zChunk  = 2
		zSlot   = 3
		zEntry  = 4
		zErr    = 5 // scratch slot for GetLastError DWORD
		zHandle = 6
	)
	a := b.a
	b.prologue()
	b.put(zCmd, x64.RCX)

	badCmd := b.label()
	b.storageCell(x64.RDX, "wPath")
	b.get(x64.RCX, zCmd)
	b.call("@to_wide")
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, badCmd)

	b.leaCell(x64.RAX, "procSI")
	a.MovImmMem(x64.RAX, 0, procStartupInfoSize) // STARTUPINFOW.cb = 104
	b.leaCell(x64.RAX, "procSI")
	a.MovStore(x64.RBP, arg9, x64.RAX)
	b.leaCell(x64.RAX, "procPI")
	a.MovStore(x64.RBP, arg10, x64.RAX)
	a.Xor(x64.RAX, x64.RAX)
	a.MovStore(x64.RBP, arg5, x64.RAX) // bInheritHandles = FALSE
	a.MovStore(x64.RBP, arg6, x64.RAX) // dwCreationFlags = 0
	a.MovStore(x64.RBP, arg7, x64.RAX) // lpEnvironment = NULL (inherit parent)
	a.MovStore(x64.RBP, arg8, x64.RAX) // lpCurrentDirectory = NULL (inherit parent)
	a.Xor(x64.RCX, x64.RCX)            // lpApplicationName = NULL
	b.leaCell(x64.RDX, "wPath")        // lpCommandLine (mutable UTF-16 buffer)
	a.Xor(x64.R8, x64.R8)              // lpProcessAttributes = NULL
	a.Xor(x64.R9, x64.R9)              // lpThreadAttributes = NULL
	b.impCall("CreateProcessW")
	startFail := b.label()
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, startFail)

	// Scan the chunked procTable and claim a free slot under procLock so concurrent
	// @proc_start calls cannot overwrite the same slot. A new chunk is never moved once
	// allocated, so handles handed out earlier stay valid while the directory grows.
	b.srwTake("procLock")
	a.Xor(x64.RAX, x64.RAX)
	b.put(zI, x64.RAX)
	top, free, full, wrap := b.label(), b.label(), b.label(), b.label()
	a.Mark(top)
	b.get(x64.RAX, zI)
	a.ShrImm(x64.RAX, 7)
	b.put(zChunk, x64.RAX)
	b.get(x64.RAX, zI)
	a.AndImm(x64.RAX, procChunkSlots-1)
	b.put(zSlot, x64.RAX)
	procEnsureChunk(b, zChunk, full)
	b.put(zEntry, x64.RAX)
	b.get(x64.RDX, zSlot)
	a.ShlImm(x64.RDX, 4)
	a.Add(x64.RAX, x64.RDX)
	b.put(zEntry, x64.RAX)
	a.MovLoad(x64.RDX, x64.RAX, 0)
	a.Test(x64.RDX, x64.RDX)
	a.Jcc(x64.E, free)
	b.get(x64.RAX, zI)
	a.AddImm(x64.RAX, 1)
	b.put(zI, x64.RAX)
	a.Jmp(top)

	a.Mark(free)
	b.get(x64.RSI, zEntry)
	b.leaCell(x64.RAX, "procPI")
	a.MovLoad(x64.RDX, x64.RAX, 0)
	a.MovStore(x64.RSI, 0, x64.RDX) // store hProcess in this entry
	a.MovLoad(x64.RDX, x64.RSI, procGen)
	a.AddImm(x64.RDX, 1)
	a.Test(x64.RDX, x64.RDX)
	a.Jcc(x64.NE, wrap)
	a.MovImm(x64.RDX, 2) // generation 0 is reserved for an unused entry
	a.Mark(wrap)
	a.MovStore(x64.RSI, procGen, x64.RDX)
	a.ShlImm(x64.RDX, 32)
	b.get(x64.RAX, zI)
	a.AddImm(x64.RAX, 1) // 1-based flat index in the low half
	a.Or(x64.RDX, x64.RAX)
	b.put(zHandle, x64.RDX)
	b.srwGive("procLock")
	b.addActive("activeProcs", 1)
	b.leaCell(x64.RAX, "procPI")   // reload after srwGive clobbers RAX
	a.MovLoad(x64.RCX, x64.RAX, 8) // close hThread immediately
	b.impCall("CloseHandle")
	b.get(x64.RAX, zHandle)
	b.epilogue()

	a.Mark(full)
	// Table full after CreateProcessW succeeded: terminate child and close both handles before throwing 10112.
	b.leaCell(x64.RAX, "procPI")
	a.MovLoad(x64.RCX, x64.RAX, 0)
	a.MovImm(x64.RDX, 1)
	b.impCall("TerminateProcess")
	b.leaCell(x64.RAX, "procPI")
	a.MovLoad(x64.RCX, x64.RAX, 0)
	b.impCall("CloseHandle")
	b.leaCell(x64.RAX, "procPI")
	a.MovLoad(x64.RCX, x64.RAX, 8)
	b.impCall("CloseHandle")
	b.srwGive("procLock")
	a.MovImm(x64.RCX, 0)
	b.leaCell(x64.RDX, "sProcFull")
	a.MovImm(x64.R8, codeProcFull)
	b.call("@proc_fail")

	a.Mark(startFail)
	b.impCall("GetLastError")
	procFailLastError(b, zErr, "sProcStart", codeProcStart)

	a.Mark(badCmd)
	a.MovImm(x64.RCX, 0)
	b.leaCell(x64.RDX, "sProcStart")
	a.MovImm(x64.R8, codeProcStart)
	b.call("@proc_fail")
	b.epilogue()
}

// @proc_wait(RCX = Process handle) -> RAX = child exit code.
// Waits indefinitely (`INFINITE`) on `hProcess` and queries `GetExitCodeProcess`. The table slot is
// released under `procLock` before the wait, so a later start can reuse it immediately; the OS
// handle is owned by this frame and closed on both success and failure. Invalid, stale, or null
// handles throw 10092 without touching a child that may now own the slot.
// `procLock` is not held while blocked in `WaitForSingleObject` (`Process` handles are not sendable across threads).
func procWait(b *rt) {
	const (
		wHp   = 1 // OS hProcess
		wCode = 2 // child exit code
		wErr  = 3 // scratch slot for DWORD return / GetLastError
	)
	a := b.a
	b.prologue()
	b.put(0, x64.RCX)

	bad := b.label() // invalid, stale, or null handle
	b.srwTake("procLock")
	procLookup(b, bad, 0)
	a.MovLoad(x64.RDX, x64.RSI, 0)
	a.Xor(x64.R8, x64.R8)
	a.MovStore(x64.RSI, 0, x64.R8) // zero hProcess marks the slot free for immediate reuse
	b.srwGive("procLock")
	b.addActive("activeProcs", -1)
	b.put(wHp, x64.RDX)

	b.get(x64.RCX, wHp)
	a.MovImm(x64.RDX, 0xFFFFFFFF) // INFINITE; WAIT_OBJECT_0 == 0
	b.impCall("WaitForSingleObject")
	a.MovStore(x64.RBP, int32(-8*(wErr+1)), x64.RAX)
	a.MovZX32(x64.RAX, x64.RBP, int32(-8*(wErr+1)))
	notWaited := b.label()
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.NE, notWaited)

	b.get(x64.RCX, wHp)
	b.leaCell(x64.RDX, "procExit")
	b.impCall("GetExitCodeProcess")
	a.Test(x64.RAX, x64.RAX)
	noCode := b.label()
	a.Jcc(x64.E, noCode)
	b.leaCell(x64.RAX, "procExit")
	a.MovLoad(x64.RAX, x64.RAX, 0) // upper 32 bits of procExit remain 0
	b.put(wCode, x64.RAX)
	b.get(x64.RCX, wHp)
	b.impCall("CloseHandle")
	b.get(x64.RAX, wCode)
	b.epilogue()

	a.Mark(notWaited)
	b.impCall("GetLastError")
	b.put(wErr, x64.RAX)
	b.get(x64.RCX, wHp)
	b.impCall("CloseHandle")
	b.get(x64.RAX, wErr)
	procFailLastError(b, wErr, "sProcWait", codeProcAsk)

	a.Mark(noCode)
	b.impCall("GetLastError")
	b.put(wErr, x64.RAX)
	b.get(x64.RCX, wHp)
	b.impCall("CloseHandle")
	b.get(x64.RAX, wErr)
	procFailLastError(b, wErr, "sProcExit", codeProcAsk)

	a.Mark(bad)
	b.srwGive("procLock")
	b.throwWith(codeNullRef, "sNullRef")
	b.epilogue()
}

// @proc_close(RCX = Process handle) -> void.
// Null and stale handles are no-ops (scope-exit cleanup after wait/close, including fields whose
// slot was reused). Otherwise acquires `procLock`, validates the generation, clears the entry and
// calls TerminateProcess + CloseHandle. Out-of-range handles are no-ops too; no new error code.
func procClose(b *rt) {
	const zHp = 1 // OS hProcess
	a := b.a
	b.prologue()
	b.put(0, x64.RCX)

	done := b.label()  // normal or no-op return
	stale := b.label() // release procLock, then return
	a.Test(x64.RCX, x64.RCX)
	a.Jcc(x64.E, done) // null handle: no-op
	b.srwTake("procLock")
	procLookup(b, stale, 0)
	a.MovLoad(x64.RDX, x64.RSI, 0)
	b.put(zHp, x64.RDX)
	a.Xor(x64.R8, x64.R8)
	a.MovStore(x64.RSI, 0, x64.R8) // zero hProcess marks the slot free
	b.srwGive("procLock")
	b.addActive("activeProcs", -1)

	b.get(x64.RCX, zHp)
	a.Xor(x64.RDX, x64.RDX) // exit code 0 on explicit close
	b.impCall("TerminateProcess")
	b.get(x64.RCX, zHp)
	b.impCall("CloseHandle")
	a.Jmp(done)

	a.Mark(stale)
	b.srwGive("procLock")
	a.Mark(done)
	b.epilogue()
}

// @proc_drain (RCX = address of a reader control block) is started as a raw Win32 thread by
// @proc_run. It uses no language runtime state: only Win32 calls, its own frame and the block
// handed to it. Bytes are accumulated in a VirtualAlloc buffer with its capacity immediately in
// front of the data, exactly like @buf_ensure, so an arbitrarily long stream can be captured
// without a fixed ceiling and without taking the language heap lock. If growth fails the reader
// keeps draining into a small discard buffer and marks the block, so the child still sees a live
// pipe and cannot deadlock; @proc_run reports code 10118 afterwards.
func procDrain(b *rt) {
	const (
		dCtl    = 0
		dH      = 1
		dBase   = 2
		dLen    = 3
		dCap    = 4
		dReq    = 5
		dNewCap = 6
		dNew    = 7
		dGot    = 8
		dTarget = 9
		dN      = 10
	)
	a := b.a
	b.prologue()
	b.put(dCtl, x64.RCX)
	b.get(x64.R10, dCtl)
	a.MovLoad(x64.RCX, x64.R10, ctlHandle)
	b.put(dH, x64.RCX)

	top, grow, haveRoom, doAlloc, read, discard, closeIt := b.label(), b.label(), b.label(),
		b.label(), b.label(), b.label(), b.label()
	a.Mark(top)
	// An error flag means the capture buffer is no longer usable; keep reading to give the
	// child EOF, but throw the bytes away instead of growing again.
	b.get(x64.R10, dCtl)
	a.MovLoad(x64.R11, x64.R10, ctlErr)
	a.Test(x64.R11, x64.R11)
	a.Jcc(x64.NE, discard)

	a.MovLoad(x64.R9, x64.R10, ctlBase)
	a.MovLoad(x64.R8, x64.R10, ctlLen)
	b.put(dBase, x64.R9)
	b.put(dLen, x64.R8)
	a.Xor(x64.RDX, x64.RDX)
	a.Test(x64.R9, x64.R9)
	a.Jcc(x64.E, grow)
	a.MovLoad(x64.RDX, x64.R9, -8)
	a.Jmp(grow)

	a.Mark(haveRoom)
	b.get(x64.R10, dCtl)
	a.MovLoad(x64.R9, x64.R10, ctlBase)
	a.MovLoad(x64.R8, x64.R10, ctlLen)
	a.Add(x64.R9, x64.R8)
	b.put(dTarget, x64.R9)
	a.MovImm(x64.R9, procReadChunk)
	b.put(dN, x64.R9)
	a.Jmp(read)

	a.Mark(grow)
	// Required size = bytes already captured plus one full read. An existing buffer is doubled
	// when that is bigger; both numbers are unsigned and never wrap in practice.
	b.get(x64.RCX, dLen)
	a.AddImm(x64.RCX, procReadChunk)
	b.put(dReq, x64.RCX)
	b.get(x64.RDX, dCap)
	a.Cmp(x64.RDX, x64.RCX)
	a.Jcc(x64.AE, haveRoom)
	b.get(x64.RCX, dCap)
	a.ShlImm(x64.RCX, 1)
	b.put(dNewCap, x64.RCX)
	b.get(x64.RDX, dNewCap)
	b.get(x64.R9, dReq)
	a.Cmp(x64.RDX, x64.R9)
	a.Jcc(x64.AE, doAlloc)
	b.put(dNewCap, x64.R9)

	a.Mark(doAlloc)
	a.Xor(x64.RCX, x64.RCX)
	b.get(x64.RDX, dNewCap)
	a.AddImm(x64.RDX, 8)
	a.MovImm(x64.R8, allocCommitReserve)
	a.MovImm(x64.R9, pageReadWrite)
	b.impCall("VirtualAlloc")
	a.Test(x64.RAX, x64.RAX)
	noMem := b.label()
	a.Jcc(x64.E, noMem)
	b.put(dNew, x64.RAX)
	b.get(x64.RDX, dNewCap)
	a.MovStore(x64.RAX, 0, x64.RDX) // store the new capacity in front of the data
	b.get(x64.RDI, dNew)
	a.AddImm(x64.RDI, 8)
	b.get(x64.RSI, dBase)
	b.get(x64.RDX, dLen)
	copyBytes(b)
	b.get(x64.RCX, dBase)
	a.Test(x64.RCX, x64.RCX)
	oldFreed := b.label()
	a.Jcc(x64.E, oldFreed)
	a.AddImm(x64.RCX, -8)
	a.Xor(x64.RDX, x64.RDX)
	a.MovImm(x64.R8, memRelease)
	b.impCall("VirtualFree")
	a.Mark(oldFreed)
	b.get(x64.RAX, dNew)
	a.AddImm(x64.RAX, 8)
	b.get(x64.R10, dCtl)
	a.MovStore(x64.R10, ctlBase, x64.RAX)
	a.Jmp(haveRoom)

	a.Mark(noMem)
	b.get(x64.R10, dCtl)
	a.MovImm(x64.R11, 1)
	a.MovStore(x64.R10, ctlErr, x64.R11)
	a.Jmp(discard)

	a.Mark(discard)
	b.get(x64.R10, dCtl)
	a.LeaMem(x64.RAX, x64.R10, ctlScratch)
	b.put(dTarget, x64.RAX)
	a.MovImm(x64.RAX, procDiscard)
	b.put(dN, x64.RAX)

	a.Mark(read)
	b.get(x64.RCX, dH)
	b.get(x64.RDX, dTarget)
	b.get(x64.R8, dN)
	a.LeaMem(x64.R9, x64.RBP, int32(-8*(dGot+1)))
	a.Xor(x64.RAX, x64.RAX)
	a.MovStore(x64.RBP, arg5, x64.RAX)
	b.impCall("ReadFile")
	a.Test(x64.RAX, x64.RAX)
	readFail := b.label()
	a.Jcc(x64.E, readFail)
	a.MovZX32(x64.RAX, x64.RBP, int32(-8*(dGot+1)))
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, closeIt)
	// Only the normal path adds to the captured length.
	b.get(x64.R10, dCtl)
	a.MovLoad(x64.R11, x64.R10, ctlErr)
	a.Test(x64.R11, x64.R11)
	a.Jcc(x64.NE, top)
	a.MovLoad(x64.RCX, x64.R10, ctlLen)
	a.MovZX32(x64.RDX, x64.RBP, int32(-8*(dGot+1)))
	a.Add(x64.RCX, x64.RDX)
	a.MovStore(x64.R10, ctlLen, x64.RCX)
	a.Jmp(top)

	a.Mark(readFail)
	// An anonymous pipe reports EOF as a failed ReadFile with ERROR_BROKEN_PIPE (109),
	// not as a successful read of zero bytes. Other failures are real capture errors.
	b.impCall("GetLastError")
	a.MovStore(x64.RBP, int32(-8*(dGot+1)), x64.RAX)
	a.MovZX32(x64.R11, x64.RBP, int32(-8*(dGot+1)))
	a.CmpImm(x64.R11, errorBrokenPipe)
	eof := b.label()
	a.Jcc(x64.E, eof)
	b.get(x64.R10, dCtl)
	a.MovImm(x64.R11, 2)
	a.MovStore(x64.R10, ctlErr, x64.R11)
	a.Mark(eof)

	a.Mark(closeIt)
	b.get(x64.RCX, dH)
	b.impCall("CloseHandle")
	a.Xor(x64.RAX, x64.RAX)
	b.epilogue()
}

// procRunCleanup is the single error exit for @proc_run: stop the child if it is still alive,
// join the reader threads that were started, close every handle still owned here and return the
// readers' VirtualAlloc buffers. Every slot starts as zero, so this is safe at any failure point.
func procRunCleanup(b *rt, hp int, joins, handles []int) {
	a := b.a
	skip := b.label()
	b.get(x64.RCX, hp)
	a.Test(x64.RCX, x64.RCX)
	a.Jcc(x64.E, skip)
	a.Xor(x64.RDX, x64.RDX) // terminate with exit code 0; the caller is throwing anyway
	b.impCall("TerminateProcess")
	a.Mark(skip)
	procWaitCloseSlot(b, hp)
	for _, s := range joins {
		procWaitCloseSlot(b, s)
	}
	for _, s := range handles {
		procCloseSlot(b, s)
	}
	procFreeCtl(b, "procOutCtl")
	procFreeCtl(b, "procErrCtl")
}

// @proc_run (RCX = command line, RDX = working directory, R8 = destination ProcessResult block)
// runs a child to completion and fills the three fields of the built-in struct. Three anonymous
// pipes give the child an EOF-only stdin and two output streams; only the child's three ends are
// marked inheritable. Two helper threads drain stdout and stderr concurrently, which is what keeps
// a child that fills one pipe while writing nothing to the other from deadlocking. The caller
// waits for the child, joins both readers, copies their buffers into `bytes` objects and releases
// every Win32 handle. Error paths use 10111 (bad command), 10116 (pipe), 10117 (reader thread),
// 10118 (capture memory) and the existing 10110 family (wait/exit code).
func procRun(b *rt) {
	const (
		zCmd  = 0
		zDir  = 1
		zDst  = 2
		zWCmd = 3
		zWDir = 4
		zOutR = 5
		zOutW = 6
		zErrR = 7
		zErrW = 8
		zInR  = 9
		zInW  = 10
		zHP   = 11
		zHT   = 12
		zR1   = 13
		zR2   = 14
		zExit = 15
		zErr  = 16
		zLen  = 17
		zObj  = 18
	)
	a := b.a
	b.prologue()
	b.put(zCmd, x64.RCX)
	b.put(zDir, x64.RDX)
	b.put(zDst, x64.R8)
	a.Xor(x64.RAX, x64.RAX)
	for s := zOutR; s <= zR2; s++ {
		b.put(s, x64.RAX)
	}

	badArg := b.label()
	b.get(x64.RAX, zCmd)
	a.MovLoad(x64.RAX, x64.RAX, 0)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.LE, badArg)
	b.storageCell(x64.RDX, "wPath")
	b.get(x64.RCX, zCmd)
	b.call("@to_wide")
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, badArg)
	// @to_wide returns the character count; the routines that call Win32 pass the address of
	// the grown buffer, not that count.
	b.leaCell(x64.RAX, "wPath")
	b.put(zWCmd, x64.RAX)

	noDir := b.label()
	dirDone := b.label()
	b.get(x64.RCX, zDir)
	a.Test(x64.RCX, x64.RCX)
	a.Jcc(x64.E, noDir)
	a.MovLoad(x64.RAX, x64.RCX, 0)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.LE, noDir)
	b.storageCell(x64.RDX, "procDir")
	b.call("@to_wide")
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, badArg)
	b.leaCell(x64.RAX, "procDir")
	b.put(zWDir, x64.RAX)
	a.Jmp(dirDone)
	a.Mark(noDir)
	a.Xor(x64.RAX, x64.RAX)
	b.put(zWDir, x64.RAX)
	a.Mark(dirDone)

	pipeFail := b.label()
	makePipe := func(r, w int) {
		a.LeaMem(x64.RCX, x64.RBP, int32(-8*(r+1)))
		a.LeaMem(x64.RDX, x64.RBP, int32(-8*(w+1)))
		a.Xor(x64.R8, x64.R8)
		a.Xor(x64.R9, x64.R9)
		b.impCall("CreatePipe")
		a.Test(x64.RAX, x64.RAX)
		a.Jcc(x64.E, pipeFail)
	}
	setInherit := func(slot int, flags int64) {
		b.get(x64.RCX, slot)
		a.MovImm(x64.RDX, handleFlagInherit)
		a.MovImm(x64.R8, flags)
		b.impCall("SetHandleInformation")
		a.Test(x64.RAX, x64.RAX)
		a.Jcc(x64.E, pipeFail)
	}
	makePipe(zOutR, zOutW)
	makePipe(zErrR, zErrW)
	makePipe(zInR, zInW)
	// The parent must not leak its ends into the child: otherwise the readers never see EOF.
	setInherit(zOutR, 0)
	setInherit(zErrR, 0)
	setInherit(zInW, 0)
	setInherit(zOutW, handleFlagInherit)
	setInherit(zErrW, handleFlagInherit)
	setInherit(zInR, handleFlagInherit)

	b.leaCell(x64.RAX, "procSI")
	a.MovImmMem(x64.RAX, 0, procStartupInfoSize)
	a.MovImmMem(x64.RAX, siFlags, startFUseStdHandles)
	b.get(x64.RDX, zInR)
	a.MovStore(x64.RAX, siStdInput, x64.RDX)
	b.get(x64.RDX, zOutW)
	a.MovStore(x64.RAX, siStdOutput, x64.RDX)
	b.get(x64.RDX, zErrW)
	a.MovStore(x64.RAX, siStdError, x64.RDX)

	startFail := b.label()
	b.leaCell(x64.RAX, "procSI")
	a.MovStore(x64.RBP, arg9, x64.RAX)
	b.leaCell(x64.RAX, "procPI")
	a.MovStore(x64.RBP, arg10, x64.RAX)
	a.MovImm(x64.RAX, 1)
	a.MovStore(x64.RBP, arg5, x64.RAX) // bInheritHandles = TRUE
	a.Xor(x64.RAX, x64.RAX)
	a.MovStore(x64.RBP, arg6, x64.RAX) // dwCreationFlags = 0
	a.MovStore(x64.RBP, arg7, x64.RAX) // lpEnvironment = NULL
	b.get(x64.RAX, zWDir)
	a.MovStore(x64.RBP, arg8, x64.RAX) // NULL means inherit the caller's directory
	a.Xor(x64.RCX, x64.RCX)
	b.get(x64.RDX, zWCmd)
	a.Xor(x64.R8, x64.R8)
	a.Xor(x64.R9, x64.R9)
	b.impCall("CreateProcessW")
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, startFail)
	b.leaCell(x64.RAX, "procPI")
	a.MovLoad(x64.RCX, x64.RAX, 0)
	b.put(zHP, x64.RCX)
	a.MovLoad(x64.RCX, x64.RAX, 8)
	b.put(zHT, x64.RCX)
	procCloseSlot(b, zHT)
	procCloseSlot(b, zOutW)
	procCloseSlot(b, zErrW)
	procCloseSlot(b, zInR)

	initCtl := func(cell string, hslot int) {
		b.leaCell(x64.R10, cell)
		b.get(x64.RAX, hslot)
		a.MovStore(x64.R10, ctlHandle, x64.RAX)
		a.Xor(x64.RAX, x64.RAX)
		a.MovStore(x64.R10, ctlBase, x64.RAX)
		a.MovStore(x64.R10, ctlLen, x64.RAX)
		a.MovStore(x64.R10, ctlErr, x64.RAX)
	}
	initCtl("procOutCtl", zOutR)
	initCtl("procErrCtl", zErrR)

	threadFail := b.label()
	startReader := func(cell string, hslot, tslot int) {
		a.Xor(x64.RCX, x64.RCX) // lpThreadAttributes
		a.Xor(x64.RDX, x64.RDX) // default stack
		b.leaRoutine(x64.R8, "@proc_drain")
		b.leaCell(x64.R9, cell)
		a.Xor(x64.RAX, x64.RAX)
		a.MovStore(x64.RBP, arg5, x64.RAX) // lpThreadId unused
		b.impCall("CreateThread")
		a.Test(x64.RAX, x64.RAX)
		a.Jcc(x64.E, threadFail)
		b.put(tslot, x64.RAX)
		a.Xor(x64.RAX, x64.RAX)
		b.put(hslot, x64.RAX) // the reader now owns this handle
	}
	startReader("procOutCtl", zOutR, zR1)
	startReader("procErrCtl", zErrR, zR2)
	procCloseSlot(b, zInW) // the child already has the read end; give it EOF

	waitFail := b.label()
	codeFail := b.label()
	b.get(x64.RCX, zHP)
	a.MovImm(x64.RDX, infinite)
	b.impCall("WaitForSingleObject")
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.NE, waitFail)
	b.get(x64.RCX, zHP)
	b.leaCell(x64.RDX, "procExit")
	b.impCall("GetExitCodeProcess")
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, codeFail)
	b.leaCell(x64.RAX, "procExit")
	a.MovLoad(x64.RAX, x64.RAX, 0)
	b.put(zExit, x64.RAX)
	// The readers finish once the child's write ends close on exit.
	procWaitCloseSlot(b, zR1)
	procWaitCloseSlot(b, zR2)
	procCloseSlot(b, zHP)

	memFail := b.label()
	for _, cell := range []string{"procOutCtl", "procErrCtl"} {
		b.leaCell(x64.R10, cell)
		a.MovLoad(x64.R9, x64.R10, ctlErr)
		a.Test(x64.R9, x64.R9)
		a.Jcc(x64.NE, memFail)
	}

	makeBytes := func(cell string, off int32) {
		b.leaCell(x64.R10, cell)
		a.MovLoad(x64.RCX, x64.R10, ctlLen)
		b.call("@bytes_new")
		b.put(zObj, x64.RAX)
		b.leaCell(x64.R10, cell)
		a.MovLoad(x64.RSI, x64.R10, ctlBase)
		b.get(x64.RDI, zObj)
		a.AddImm(x64.RDI, BytesBody)
		a.MovLoad(x64.RDX, x64.R10, ctlLen)
		copyBytes(b)
		b.get(x64.RAX, zObj)
		b.get(x64.RDI, zDst)
		a.MovStore(x64.RDI, off, x64.RAX)
		procFreeCtl(b, cell)
	}
	makeBytes("procOutCtl", 8)
	makeBytes("procErrCtl", 16)
	b.get(x64.RAX, zExit)
	b.get(x64.RDI, zDst)
	a.MovStore(x64.RDI, 0, x64.RAX)
	b.epilogue()

	cleanup := func() {
		procRunCleanup(b, zHP, []int{zR1, zR2}, []int{zHT, zOutR, zOutW, zErrR, zErrW, zInR, zInW})
	}
	a.Mark(badArg)
	procFailPlain(b, "sProcStart", codeProcStart)
	a.Mark(pipeFail)
	b.impCall("GetLastError")
	b.put(zErr, x64.RAX)
	cleanup()
	procFailStored(b, zErr, "sProcStart", codeProcPipe)
	a.Mark(startFail)
	b.impCall("GetLastError")
	b.put(zErr, x64.RAX)
	cleanup()
	procFailStored(b, zErr, "sProcStart", codeProcStart)
	a.Mark(threadFail)
	b.impCall("GetLastError")
	b.put(zErr, x64.RAX)
	cleanup()
	procFailStored(b, zErr, "sThreadStart", codeProcThread)
	a.Mark(waitFail)
	b.impCall("GetLastError")
	b.put(zErr, x64.RAX)
	cleanup()
	procFailStored(b, zErr, "sProcWait", codeProcAsk)
	a.Mark(codeFail)
	b.impCall("GetLastError")
	b.put(zErr, x64.RAX)
	cleanup()
	procFailStored(b, zErr, "sProcExit", codeProcAsk)
	a.Mark(memFail)
	cleanup()
	procFailPlain(b, "sOOM", codeProcMem)
}

// @proc_quote_cmd (RCX = path string, RDX = args list<string>) -> RAX = Windows-escaped command line string.
// Quotes path and each argument using Win32 CommandLineToArgvW rules (spaces, embedded quotes,
// empty strings, and trailing backslashes). Empty path throws 10111; null arg throws 10092.
func procQuoteCmd(b *rt) {
	const (
		qPath  = 0
		qArgs  = 1
		qTotal = 2
		qN     = 3
		qI     = 4
		qCur   = 5
		qBS    = 6
		qOut   = 7
		qDst   = 8
		qStr   = 9
		qLen   = 10
		qK     = 11
	)
	a := b.a
	b.prologue()
	b.put(qPath, x64.RCX)
	b.put(qArgs, x64.RDX)

	badPath := b.label()
	nullArg := b.label()
	a.Test(x64.RCX, x64.RCX)
	a.Jcc(x64.E, badPath)
	a.MovLoad(x64.RAX, x64.RCX, StrBytes)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.LE, badPath)

	// Helper: measure quoted byte count of string in qStr, adding result to qTotal.
	measureOne := func() {
		b.get(x64.RAX, qStr)
		a.MovLoad(x64.RAX, x64.RAX, StrBytes)
		b.put(qLen, x64.RAX)
		// +2 for opening and closing quotes
		b.get(x64.RAX, qTotal)
		a.AddImm(x64.RAX, 2)
		b.put(qTotal, x64.RAX)
		a.Xor(x64.RAX, x64.RAX)
		b.put(qK, x64.RAX)
		b.put(qBS, x64.RAX)
		mTop, mDone, mSlash, mQuote := b.label(), b.label(), b.label(), b.label()
		a.Mark(mTop)
		b.get(x64.RAX, qK)
		b.get(x64.RDX, qLen)
		a.Cmp(x64.RAX, x64.RDX)
		a.Jcc(x64.AE, mDone)
		b.get(x64.RSI, qStr)
		a.AddImm(x64.RSI, strHead)
		a.Add(x64.RSI, x64.RAX)
		a.MovZX8(x64.RCX, x64.RSI, 0)
		a.CmpImm(x64.RCX, '\\')
		a.Jcc(x64.E, mSlash)
		a.CmpImm(x64.RCX, '"')
		a.Jcc(x64.E, mQuote)
		// Normal char: flush bs + 1
		b.get(x64.RAX, qTotal)
		b.get(x64.RDX, qBS)
		a.Add(x64.RAX, x64.RDX)
		a.AddImm(x64.RAX, 1)
		b.put(qTotal, x64.RAX)
		a.Xor(x64.RAX, x64.RAX)
		b.put(qBS, x64.RAX)
		mStep := b.label()
		a.Jmp(mStep)

		a.Mark(mSlash)
		b.get(x64.RAX, qBS)
		a.AddImm(x64.RAX, 1)
		b.put(qBS, x64.RAX)
		a.Jmp(mStep)

		a.Mark(mQuote)
		// Quote: 2*bs + 2 (doubled backslashes + escaped backslash + quote)
		b.get(x64.RAX, qTotal)
		b.get(x64.RDX, qBS)
		a.Add(x64.RDX, x64.RDX)
		a.Add(x64.RAX, x64.RDX)
		a.AddImm(x64.RAX, 2)
		b.put(qTotal, x64.RAX)
		a.Xor(x64.RAX, x64.RAX)
		b.put(qBS, x64.RAX)

		a.Mark(mStep)
		b.get(x64.RAX, qK)
		a.AddImm(x64.RAX, 1)
		b.put(qK, x64.RAX)
		a.Jmp(mTop)

		a.Mark(mDone)
		// Trailing backslashes doubled before closing quote
		b.get(x64.RAX, qTotal)
		b.get(x64.RDX, qBS)
		a.Add(x64.RDX, x64.RDX)
		a.Add(x64.RAX, x64.RDX)
		b.put(qTotal, x64.RAX)
	}

	// Pass 1: measure total quoted command line length
	a.Xor(x64.RAX, x64.RAX)
	b.put(qTotal, x64.RAX)
	b.get(x64.RAX, qPath)
	b.put(qStr, x64.RAX)
	measureOne()

	b.get(x64.RAX, qArgs)
	a.Xor(x64.RDX, x64.RDX)
	a.Test(x64.RAX, x64.RAX)
	skipArgsP1 := b.label()
	a.Jcc(x64.E, skipArgsP1)
	a.MovLoad(x64.RDX, x64.RAX, cLen)
	a.Mark(skipArgsP1)
	b.put(qN, x64.RDX)
	a.Xor(x64.RAX, x64.RAX)
	b.put(qI, x64.RAX)
	p1Top, p1Done := b.label(), b.label()
	a.Mark(p1Top)
	b.get(x64.RAX, qI)
	b.get(x64.RDX, qN)
	a.Cmp(x64.RAX, x64.RDX)
	a.Jcc(x64.AE, p1Done)
	b.get(x64.RSI, qArgs)
	a.MovLoad(x64.RSI, x64.RSI, cData)
	a.ShlImm(x64.RAX, 3)
	a.Add(x64.RSI, x64.RAX)
	a.MovLoad(x64.RCX, x64.RSI, 0)
	a.Test(x64.RCX, x64.RCX)
	a.Jcc(x64.E, nullArg)
	b.put(qStr, x64.RCX)
	// +1 for space separator
	b.get(x64.RAX, qTotal)
	a.AddImm(x64.RAX, 1)
	b.put(qTotal, x64.RAX)
	measureOne()
	b.get(x64.RAX, qI)
	a.AddImm(x64.RAX, 1)
	b.put(qI, x64.RAX)
	a.Jmp(p1Top)
	a.Mark(p1Done)

	// Allocate string object: strHead + qTotal
	b.get(x64.RCX, qTotal)
	a.AddImm(x64.RCX, strHead)
	a.MovImm(x64.RDX, tagStringRC)
	b.call("@alloc")
	b.put(qOut, x64.RAX)
	a.AddImm(x64.RAX, strHead)
	b.put(qDst, x64.RAX)

	// Helper: write quoted string qStr into qDst, advancing qDst.
	writeOne := func() {
		b.get(x64.RAX, qStr)
		a.MovLoad(x64.RAX, x64.RAX, StrBytes)
		b.put(qLen, x64.RAX)
		b.get(x64.RDI, qDst)
		a.MovImm(x64.RAX, '"')
		a.MovStore8(x64.RDI, 0, x64.RAX)
		a.AddImm(x64.RDI, 1)
		b.put(qDst, x64.RDI)
		a.Xor(x64.RAX, x64.RAX)
		b.put(qK, x64.RAX)
		b.put(qBS, x64.RAX)

		emitBS := func(mult2 bool) {
			b.get(x64.RCX, qBS)
			if mult2 {
				a.Add(x64.RCX, x64.RCX)
			}
			bsTop, bsDone := b.label(), b.label()
			b.get(x64.RDI, qDst)
			a.MovImm(x64.RAX, '\\')
			a.Mark(bsTop)
			a.Test(x64.RCX, x64.RCX)
			a.Jcc(x64.E, bsDone)
			a.MovStore8(x64.RDI, 0, x64.RAX)
			a.AddImm(x64.RDI, 1)
			a.AddImm(x64.RCX, -1)
			a.Jmp(bsTop)
			a.Mark(bsDone)
			b.put(qDst, x64.RDI)
			a.Xor(x64.RAX, x64.RAX)
			b.put(qBS, x64.RAX)
		}

		wTop, wDone, wSlash, wQuote, wStep := b.label(), b.label(), b.label(), b.label(), b.label()
		a.Mark(wTop)
		b.get(x64.RAX, qK)
		b.get(x64.RDX, qLen)
		a.Cmp(x64.RAX, x64.RDX)
		a.Jcc(x64.AE, wDone)
		b.get(x64.RSI, qStr)
		a.AddImm(x64.RSI, strHead)
		a.Add(x64.RSI, x64.RAX)
		a.MovZX8(x64.RCX, x64.RSI, 0)
		a.CmpImm(x64.RCX, '\\')
		a.Jcc(x64.E, wSlash)
		a.CmpImm(x64.RCX, '"')
		a.Jcc(x64.E, wQuote)
		b.put(qCur, x64.RCX)
		emitBS(false)
		b.get(x64.RDI, qDst)
		b.get(x64.RAX, qCur)
		a.MovStore8(x64.RDI, 0, x64.RAX)
		a.AddImm(x64.RDI, 1)
		b.put(qDst, x64.RDI)
		a.Jmp(wStep)

		a.Mark(wSlash)
		b.get(x64.RAX, qBS)
		a.AddImm(x64.RAX, 1)
		b.put(qBS, x64.RAX)
		a.Jmp(wStep)

		a.Mark(wQuote)
		emitBS(true)
		b.get(x64.RDI, qDst)
		a.MovImm(x64.RAX, '\\')
		a.MovStore8(x64.RDI, 0, x64.RAX)
		a.MovImm(x64.RAX, '"')
		a.MovStore8(x64.RDI, 1, x64.RAX)
		a.AddImm(x64.RDI, 2)
		b.put(qDst, x64.RDI)

		a.Mark(wStep)
		b.get(x64.RAX, qK)
		a.AddImm(x64.RAX, 1)
		b.put(qK, x64.RAX)
		a.Jmp(wTop)

		a.Mark(wDone)
		emitBS(true)
		b.get(x64.RDI, qDst)
		a.MovImm(x64.RAX, '"')
		a.MovStore8(x64.RDI, 0, x64.RAX)
		a.AddImm(x64.RDI, 1)
		b.put(qDst, x64.RDI)
	}

	// Pass 2: write quoted path and space-separated quoted args
	b.get(x64.RAX, qPath)
	b.put(qStr, x64.RAX)
	writeOne()

	a.Xor(x64.RAX, x64.RAX)
	b.put(qI, x64.RAX)
	p2Top, p2Done := b.label(), b.label()
	a.Mark(p2Top)
	b.get(x64.RAX, qI)
	b.get(x64.RDX, qN)
	a.Cmp(x64.RAX, x64.RDX)
	a.Jcc(x64.AE, p2Done)
	b.get(x64.RDI, qDst)
	a.MovImm(x64.RCX, ' ')
	a.MovStore8(x64.RDI, 0, x64.RCX)
	a.AddImm(x64.RDI, 1)
	b.put(qDst, x64.RDI)
	b.get(x64.RSI, qArgs)
	a.MovLoad(x64.RSI, x64.RSI, cData)
	a.ShlImm(x64.RAX, 3)
	a.Add(x64.RSI, x64.RAX)
	a.MovLoad(x64.RCX, x64.RSI, 0)
	b.put(qStr, x64.RCX)
	writeOne()
	b.get(x64.RAX, qI)
	a.AddImm(x64.RAX, 1)
	b.put(qI, x64.RAX)
	a.Jmp(p2Top)
	a.Mark(p2Done)

	// Fill StrBytes and StrCount
	b.get(x64.RDI, qOut)
	b.get(x64.RAX, qTotal)
	a.MovStore(x64.RDI, StrBytes, x64.RAX)
	b.get(x64.RCX, qOut)
	a.AddImm(x64.RCX, strHead)
	b.get(x64.RDX, qTotal)
	b.call("@count_runes")
	b.get(x64.RDI, qOut)
	a.MovStore(x64.RDI, StrCount, x64.RAX)
	a.Mov(x64.RAX, x64.RDI)
	b.epilogue()

	a.Mark(nullArg)
	b.throwWith(codeNullRef, "sNullRef")
	a.Mark(badPath)
	procFailPlain(b, "sProcStart", codeProcStart)
	b.epilogue()
}

// @proc_exec (RCX = path, RDX = args list<string>, R8 = timeout_ms, R9 = ProcessResult tag) -> RAX = ProcessResult.
// Quotes path and args separately (cross-platform execve-style contract), captures stdout/stderr
// concurrently, enforces timeout_ms (>0) via WaitForSingleObject, and distinguishes start
// failure (10111), timeout (10123), and non-zero exit code (returned in ProcessResult.exit_code).
// Allocates ProcessResult only after execution succeeds so error paths never leak the struct block.
func procExec(b *rt) {
	const (
		ePath    = 0
		eArgs    = 1
		eTimeout = 2
		eTag     = 3
		eCmdStr  = 4
		eWCmd    = 5
		eOutR    = 6
		eOutW    = 7
		eErrR    = 8
		eErrW    = 9
		eInR     = 10
		eInW     = 11
		eHP      = 12
		eHT      = 13
		eR1      = 14
		eR2      = 15
		eExit    = 16
		eErr     = 17
		eObj     = 18
		eDwMs    = 19
		eOutObj  = 20
		eErrObj  = 21
	)
	a := b.a
	b.prologue()
	b.put(ePath, x64.RCX)
	b.put(eArgs, x64.RDX)
	b.put(eTimeout, x64.R8)
	b.put(eTag, x64.R9)
	a.Xor(x64.RAX, x64.RAX)
	b.put(eCmdStr, x64.RAX)
	for s := eOutR; s <= eR2; s++ {
		b.put(s, x64.RAX)
	}

	b.get(x64.RCX, ePath)
	b.get(x64.RDX, eArgs)
	b.call("@proc_quote_cmd")
	b.put(eCmdStr, x64.RAX)

	badCmd := b.label()
	b.storageCell(x64.RDX, "wPath")
	b.get(x64.RCX, eCmdStr)
	b.call("@to_wide")
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, badCmd)
	b.get(x64.RCX, eCmdStr)
	b.call("@free")
	a.Xor(x64.RAX, x64.RAX)
	b.put(eCmdStr, x64.RAX)
	b.leaCell(x64.RAX, "wPath")
	b.put(eWCmd, x64.RAX)

	pipeFail := b.label()
	makePipe := func(r, w int) {
		a.LeaMem(x64.RCX, x64.RBP, int32(-8*(r+1)))
		a.LeaMem(x64.RDX, x64.RBP, int32(-8*(w+1)))
		a.Xor(x64.R8, x64.R8)
		a.Xor(x64.R9, x64.R9)
		b.impCall("CreatePipe")
		a.Test(x64.RAX, x64.RAX)
		a.Jcc(x64.E, pipeFail)
	}
	setInherit := func(slot int, flags int64) {
		b.get(x64.RCX, slot)
		a.MovImm(x64.RDX, handleFlagInherit)
		a.MovImm(x64.R8, flags)
		b.impCall("SetHandleInformation")
		a.Test(x64.RAX, x64.RAX)
		a.Jcc(x64.E, pipeFail)
	}
	makePipe(eOutR, eOutW)
	makePipe(eErrR, eErrW)
	makePipe(eInR, eInW)
	setInherit(eOutR, 0)
	setInherit(eErrR, 0)
	setInherit(eInW, 0)
	setInherit(eOutW, handleFlagInherit)
	setInherit(eErrW, handleFlagInherit)
	setInherit(eInR, handleFlagInherit)

	b.leaCell(x64.RAX, "procSI")
	a.MovImmMem(x64.RAX, 0, procStartupInfoSize)
	a.MovImmMem(x64.RAX, siFlags, startFUseStdHandles)
	b.get(x64.RDX, eInR)
	a.MovStore(x64.RAX, siStdInput, x64.RDX)
	b.get(x64.RDX, eOutW)
	a.MovStore(x64.RAX, siStdOutput, x64.RDX)
	b.get(x64.RDX, eErrW)
	a.MovStore(x64.RAX, siStdError, x64.RDX)

	startFail := b.label()
	b.leaCell(x64.RAX, "procSI")
	a.MovStore(x64.RBP, arg9, x64.RAX)
	b.leaCell(x64.RAX, "procPI")
	a.MovStore(x64.RBP, arg10, x64.RAX)
	a.MovImm(x64.RAX, 1)
	a.MovStore(x64.RBP, arg5, x64.RAX) // bInheritHandles = TRUE
	a.Xor(x64.RAX, x64.RAX)
	a.MovStore(x64.RBP, arg6, x64.RAX)
	a.MovStore(x64.RBP, arg7, x64.RAX)
	a.MovStore(x64.RBP, arg8, x64.RAX) // inherit caller cwd
	a.Xor(x64.RCX, x64.RCX)
	b.get(x64.RDX, eWCmd)
	a.Xor(x64.R8, x64.R8)
	a.Xor(x64.R9, x64.R9)
	b.impCall("CreateProcessW")
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, startFail)
	b.leaCell(x64.RAX, "procPI")
	a.MovLoad(x64.RCX, x64.RAX, 0)
	b.put(eHP, x64.RCX)
	a.MovLoad(x64.RCX, x64.RAX, 8)
	b.put(eHT, x64.RCX)
	procCloseSlot(b, eHT)
	procCloseSlot(b, eOutW)
	procCloseSlot(b, eErrW)
	procCloseSlot(b, eInR)

	initCtl := func(cell string, hslot int) {
		b.leaCell(x64.R10, cell)
		b.get(x64.RAX, hslot)
		a.MovStore(x64.R10, ctlHandle, x64.RAX)
		a.Xor(x64.RAX, x64.RAX)
		a.MovStore(x64.R10, ctlBase, x64.RAX)
		a.MovStore(x64.R10, ctlLen, x64.RAX)
		a.MovStore(x64.R10, ctlErr, x64.RAX)
	}
	initCtl("procOutCtl", eOutR)
	initCtl("procErrCtl", eErrR)

	threadFail := b.label()
	startReader := func(cell string, hslot, tslot int) {
		a.Xor(x64.RCX, x64.RCX)
		a.Xor(x64.RDX, x64.RDX)
		b.leaRoutine(x64.R8, "@proc_drain")
		b.leaCell(x64.R9, cell)
		a.Xor(x64.RAX, x64.RAX)
		a.MovStore(x64.RBP, arg5, x64.RAX)
		b.impCall("CreateThread")
		a.Test(x64.RAX, x64.RAX)
		a.Jcc(x64.E, threadFail)
		b.put(tslot, x64.RAX)
		a.Xor(x64.RAX, x64.RAX)
		b.put(hslot, x64.RAX)
	}
	startReader("procOutCtl", eOutR, eR1)
	startReader("procErrCtl", eErrR, eR2)
	procCloseSlot(b, eInW)

	// Convert timeout_ms: <= 0 -> INFINITE, else clamp to 0x7FFFFFFF.
	b.get(x64.RAX, eTimeout)
	useInf := b.label()
	clampHi := b.label()
	msReady := b.label()
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.LE, useInf)
	a.MovImm(x64.RDX, 0x7FFFFFFF)
	a.Cmp(x64.RAX, x64.RDX)
	a.Jcc(x64.G, clampHi)
	b.put(eDwMs, x64.RAX)
	a.Jmp(msReady)
	a.Mark(clampHi)
	b.put(eDwMs, x64.RDX)
	a.Jmp(msReady)
	a.Mark(useInf)
	a.MovImm(x64.RAX, infinite)
	b.put(eDwMs, x64.RAX)
	a.Mark(msReady)

	timeoutFail := b.label()
	waitFail := b.label()
	codeFail := b.label()
	b.get(x64.RCX, eHP)
	b.get(x64.RDX, eDwMs)
	b.impCall("WaitForSingleObject")
	a.MovStore(x64.RBP, int32(-8*(eErr+1)), x64.RAX)
	a.MovZX32(x64.RAX, x64.RBP, int32(-8*(eErr+1)))
	a.CmpImm(x64.RAX, waitTimeoutCode)
	a.Jcc(x64.E, timeoutFail)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.NE, waitFail)

	b.get(x64.RCX, eHP)
	b.leaCell(x64.RDX, "procExit")
	b.impCall("GetExitCodeProcess")
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, codeFail)
	b.leaCell(x64.RAX, "procExit")
	a.MovLoad(x64.RAX, x64.RAX, 0)
	b.put(eExit, x64.RAX)
	procWaitCloseSlot(b, eR1)
	procWaitCloseSlot(b, eR2)
	procCloseSlot(b, eHP)

	memFail := b.label()
	for _, cell := range []string{"procOutCtl", "procErrCtl"} {
		b.leaCell(x64.R10, cell)
		a.MovLoad(x64.R9, x64.R10, ctlErr)
		a.Test(x64.R9, x64.R9)
		a.Jcc(x64.NE, memFail)
	}

	makeBytes := func(cell string, dstSlot int) {
		b.leaCell(x64.R10, cell)
		a.MovLoad(x64.RCX, x64.R10, ctlLen)
		b.call("@bytes_new")
		b.put(eObj, x64.RAX)
		b.leaCell(x64.R10, cell)
		a.MovLoad(x64.RSI, x64.R10, ctlBase)
		b.get(x64.RDI, eObj)
		a.AddImm(x64.RDI, BytesBody)
		a.MovLoad(x64.RDX, x64.R10, ctlLen)
		copyBytes(b)
		b.get(x64.RAX, eObj)
		b.put(dstSlot, x64.RAX)
		procFreeCtl(b, cell)
	}
	makeBytes("procOutCtl", eOutObj)
	makeBytes("procErrCtl", eErrObj)
	a.MovImm(x64.RCX, 24)
	b.get(x64.RDX, eTag)
	b.call("@alloc")
	a.Mov(x64.RDI, x64.RAX)
	b.get(x64.RAX, eExit)
	a.MovStore(x64.RDI, 0, x64.RAX)
	b.get(x64.RAX, eOutObj)
	a.MovStore(x64.RDI, 8, x64.RAX)
	b.get(x64.RAX, eErrObj)
	a.MovStore(x64.RDI, 16, x64.RAX)
	a.Mov(x64.RAX, x64.RDI)
	b.epilogue()

	cleanup := func() {
		procRunCleanup(b, eHP, []int{eR1, eR2}, []int{eHT, eOutR, eOutW, eErrR, eErrW, eInR, eInW})
	}
	a.Mark(badCmd)
	b.get(x64.RCX, eCmdStr)
	b.call("@free")
	procFailPlain(b, "sProcStart", codeProcStart)
	a.Mark(pipeFail)
	b.impCall("GetLastError")
	b.put(eErr, x64.RAX)
	cleanup()
	procFailStored(b, eErr, "sProcStart", codeProcPipe)
	a.Mark(startFail)
	b.impCall("GetLastError")
	b.put(eErr, x64.RAX)
	cleanup()
	procFailStored(b, eErr, "sProcStart", codeProcStart)
	a.Mark(threadFail)
	b.impCall("GetLastError")
	b.put(eErr, x64.RAX)
	cleanup()
	procFailStored(b, eErr, "sThreadStart", codeProcThread)
	a.Mark(timeoutFail)
	cleanup()
	procFailPlain(b, "sProcTimeout", codeProcTimeout)
	a.Mark(waitFail)
	b.impCall("GetLastError")
	b.put(eErr, x64.RAX)
	cleanup()
	procFailStored(b, eErr, "sProcWait", codeProcAsk)
	a.Mark(codeFail)
	b.impCall("GetLastError")
	b.put(eErr, x64.RAX)
	cleanup()
	procFailStored(b, eErr, "sProcExit", codeProcAsk)
	a.Mark(memFail)
	cleanup()
	procFailPlain(b, "sOOM", codeProcMem)
}
