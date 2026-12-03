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

// httpstream.go implements the single-owner streaming HTTP handle. One table
// entry owns the WinHTTP session, connection and request of one open response;
// the handle handed to the language is a 64-bit generational index: low 32 bits
// are the 1-based slot, high 32 bits the generation written in the entry. A
// closed slot has generation 0, so a stale handle cannot be reused after its
// slot has been handed to another request.
//
// Opening reuses @http_begin, which already parses the URL, validates headers,
// sends the request and receives the response headers. Its three system handles
// are immediately moved out of the per-thread state cells into a table entry,
// so the next request can reuse those cells while this response's body stays
// unread on the wire.

const (
	codeStreamHandle = 10120 // null, stale or already closed HttpStream handle
	codeStreamRead   = 10121 // WinHttpReadData failed
	codeStreamFull   = 10122 // handle table could not grow
	codeStreamHdrs   = 10123 // the header query on this stream failed

	streamChunkSlots = 128 // entries per stable VirtualAlloc chunk
	streamEntryBytes = 32  // session, connection, request, generation
	streamHdrBlock   = 24  // scratch cell: status, headers, body
)

// httpStreamData registers the directory, its lock and the four English sentences.
func httpStreamData(put func(name string, bs []byte)) {
	put("httpStreamTable", make([]byte, 8))
	put("httpStreamLock", make([]byte, 8))
	put("sStreamBad", strObject("this HTTP stream is closed or no longer valid"))
	put("sStreamRead", strObject("cannot read the HTTP response body"))
	put("sStreamFull", strObject("too many open HTTP streams"))
	put("sStreamHdrs", strObject("cannot read the HTTP response headers"))
}

// streamCloseThree closes the three WinHTTP handles held in frame slots. Every
// slot is checked separately; closing leaves the slot zeroed so a failure path
// that runs twice cannot close the same handle twice.
func streamCloseThree(b *rt, sess, conn, req int) {
	a := b.a
	for _, slot := range []int{req, conn, sess} {
		skip := b.label()
		b.get(x64.RCX, slot)
		a.Test(x64.RCX, x64.RCX)
		a.Jcc(x64.E, skip)
		b.impCallFrom(winhttp, "WinHttpCloseHandle")
		a.Xor(x64.RCX, x64.RCX)
		b.put(slot, x64.RCX)
		a.Mark(skip)
	}
}

// streamEnsureChunk makes sure the chunk in frame slot `chunkSlot` exists and
// leaves its address in RAX. The directory may move; chunks never do. The
// caller holds httpStreamLock and jumps to `fail` when allocation fails.
func streamEnsureChunk(b *rt, chunkSlot int, fail x64.Label) {
	a := b.a
	b.get(x64.RDX, chunkSlot)
	a.AddImm(x64.RDX, 1)
	a.ShlImm(x64.RDX, 3)
	b.storageCell(x64.RCX, "httpStreamTable")
	b.call("@buf_ensure")
	b.loadPtrCell(x64.R10, "httpStreamTable")
	b.get(x64.RAX, chunkSlot)
	a.ShlImm(x64.RAX, 3)
	a.Add(x64.R10, x64.RAX)
	a.MovLoad(x64.RAX, x64.R10, 0)
	ok := b.label()
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.NE, ok)
	a.Xor(x64.RCX, x64.RCX)
	a.MovImm(x64.RDX, streamChunkSlots*streamEntryBytes)
	a.MovImm(x64.R8, allocCommitReserve)
	a.MovImm(x64.R9, pageReadWrite)
	b.impCall("VirtualAlloc")
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, fail)
	b.get(x64.R11, chunkSlot)
	a.ShlImm(x64.R11, 3)
	b.loadPtrCell(x64.R9, "httpStreamTable")
	a.Add(x64.R11, x64.R9)
	a.MovStore(x64.R11, 0, x64.RAX)
	a.Mark(ok)
}

// streamLookup decodes the handle in RAX and leaves RSI pointing at its entry.
// It takes httpStreamLock and does NOT release it: the caller copies what it
// needs while the lock is held, then releases it. `bad` must release the lock
// itself before throwing.
func streamLookup(b *rt, bad x64.Label) {
	const sH = 20 // a frame slot no caller uses; AcquireSRWLockExclusive clobbers RCX/RAX
	a := b.a
	b.put(sH, x64.RAX)
	b.srwTake("httpStreamLock")
	b.get(x64.RCX, sH)
	a.Mov(x64.RAX, x64.RCX) // the lock call clobbers rax; reload the handle
	a.ShrImm(x64.RAX, 32)   // generation
	a.Mov(x64.R8, x64.RAX)
	a.ShlImm(x64.RCX, 32)
	a.ShrImm(x64.RCX, 32) // 1-based slot, zero-extended
	a.Test(x64.RCX, x64.RCX)
	a.Jcc(x64.E, bad)
	a.AddImm(x64.RCX, -1)
	a.Mov(x64.R9, x64.RCX)
	a.ShrImm(x64.R9, 7) // chunk number
	a.AndImm(x64.RCX, streamChunkSlots-1)
	a.ShlImm(x64.RCX, 5) // byte offset in that chunk
	b.loadPtrCell(x64.R10, "httpStreamTable")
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
	a.MovLoad(x64.RAX, x64.RSI, 24)
	a.Cmp(x64.RAX, x64.R8)
	a.Jcc(x64.NE, bad)
}

// @http_stream_begin(rcx = url, rdx = headers or 0, r8 = timeout ms) -> RAX = handle.
// @http_begin's failure paths are left untouched: opening a bad URL or timing
// out still reports the ordinary HTTP codes (10100-10109) with the system number.
func httpStreamBegin(b *rt) {
	const (
		sURL   = 0
		sHdr   = 1
		sMS    = 2
		sSess  = 3
		sConn  = 4
		sReq   = 5
		sI     = 6
		sChunk = 7
		sSlot  = 8
		sEntry = 9
		sGen   = 10
	)
	a := b.a
	b.prologue()
	b.put(sURL, x64.RCX)
	b.put(sHdr, x64.RDX)
	b.put(sMS, x64.R8)

	// @http_begin(url, no body, timeout, default verb, headers, no cert override, no cap).
	b.get(x64.RCX, sURL)
	b.get(x64.RDX, sHdr)
	a.MovStore(x64.RBP, arg5, x64.RDX) // fifth argument: request headers
	a.Xor(x64.RDX, x64.RDX)            // second argument: no body
	b.get(x64.R8, sMS)
	a.Xor(x64.R9, x64.R9)
	a.MovStore(x64.RBP, arg6, x64.RDX)
	a.MovStore(x64.RBP, arg7, x64.RDX)
	b.call("@http_begin")

	// Transfer the three system handles out of the thread state cells before another
	// request can reach @http_begin (which closes any residue at its own entry).
	b.leaCell(x64.RAX, "httpSess")
	a.MovLoad(x64.RCX, x64.RAX, 0)
	b.put(sSess, x64.RCX)
	b.leaCell(x64.RAX, "httpConn")
	a.MovLoad(x64.RCX, x64.RAX, 0)
	b.put(sConn, x64.RCX)
	b.leaCell(x64.RAX, "httpReq")
	a.MovLoad(x64.RCX, x64.RAX, 0)
	b.put(sReq, x64.RCX)
	for _, name := range []string{"httpReq", "httpConn", "httpSess"} {
		b.leaCell(x64.RAX, name)
		a.Xor(x64.RCX, x64.RCX)
		a.MovStore(x64.RAX, 0, x64.RCX)
	}

	// Claim the first free slot under the table lock.
	b.srwTake("httpStreamLock")
	a.Xor(x64.RAX, x64.RAX)
	b.put(sI, x64.RAX)
	full, top, claimed, haveGen := b.label(), b.label(), b.label(), b.label()
	a.Mark(top)
	b.get(x64.RAX, sI)
	a.ShrImm(x64.RAX, 7)
	b.put(sChunk, x64.RAX)
	b.get(x64.RAX, sI)
	a.AndImm(x64.RAX, streamChunkSlots-1)
	b.put(sSlot, x64.RAX)
	streamEnsureChunk(b, sChunk, full)
	b.put(sEntry, x64.RAX)
	b.get(x64.RDX, sSlot)
	a.ShlImm(x64.RDX, 5)
	b.get(x64.RAX, sEntry)
	a.Add(x64.RAX, x64.RDX)
	b.put(sEntry, x64.RAX)
	a.MovLoad(x64.RAX, x64.RAX, 24)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, claimed) // a zero generation marks a free slot
	b.get(x64.RAX, sI)
	a.AddImm(x64.RAX, 1)
	b.put(sI, x64.RAX)
	a.Jmp(top)

	a.Mark(claimed)
	b.get(x64.RAX, sEntry)
	a.MovLoad(x64.RCX, x64.RAX, 24) // previous generation (0 on first use)
	a.AddImm(x64.RCX, 1)
	a.Test(x64.RCX, x64.RCX)
	a.Jcc(x64.NE, haveGen)
	a.MovImm(x64.RCX, 2)
	a.Mark(haveGen)
	b.put(sGen, x64.RCX)
	a.MovStore(x64.RAX, 24, x64.RCX)
	b.get(x64.RDX, sSess)
	a.MovStore(x64.RAX, 0, x64.RDX)
	b.get(x64.RDX, sConn)
	a.MovStore(x64.RAX, 8, x64.RDX)
	b.get(x64.RDX, sReq)
	a.MovStore(x64.RAX, 16, x64.RDX)
	b.srwGive("httpStreamLock")
	b.get(x64.RCX, sGen)
	a.ShlImm(x64.RCX, 32)
	b.get(x64.RDX, sI)
	a.AddImm(x64.RDX, 1)
	a.Or(x64.RCX, x64.RDX)
	a.Mov(x64.RAX, x64.RCX)
	b.epilogue()

	a.Mark(full)
	b.srwGive("httpStreamLock")
	b.get(x64.RCX, sReq)
	b.impCallFrom(winhttp, "WinHttpCloseHandle")
	b.get(x64.RCX, sConn)
	b.impCallFrom(winhttp, "WinHttpCloseHandle")
	b.get(x64.RCX, sSess)
	b.impCallFrom(winhttp, "WinHttpCloseHandle")
	b.throwWith(codeStreamFull, "sStreamFull")
	b.epilogue()
}

// @http_stream_close(rcx = handle): explicit close. Null/stale handles throw 10120.
// Unlike other handle types the name is NOT zeroed by lowering, so a second
// close on the same name is reported instead of silently doing nothing; scope
// teardown uses @http_stream_close_quiet, which tolerates the already-closed name.
func httpStreamClose(b *rt) {
	const sReq = 0
	b.prologue()
	b.put(sReq, x64.RCX)
	a := b.a
	a.Mov(x64.RAX, x64.RCX)
	bad := b.label()
	streamLookup(b, bad)
	a.MovLoad(x64.RCX, x64.RSI, 0)
	a.MovLoad(x64.RDX, x64.RSI, 8)
	a.MovLoad(x64.R8, x64.RSI, 16)
	b.put(1, x64.RCX) // session
	b.put(2, x64.RDX) // connection
	b.put(sReq, x64.R8)
	a.Xor(x64.R10, x64.R10)
	a.MovStore(x64.RSI, 24, x64.R10)
	a.MovStore(x64.RSI, 0, x64.R10)
	a.MovStore(x64.RSI, 8, x64.R10)
	a.MovStore(x64.RSI, 16, x64.R10)
	b.srwGive("httpStreamLock")
	streamCloseThree(b, 1, 2, sReq)
	b.epilogue()
	a.Mark(bad)
	b.srwGive("httpStreamLock")
	b.throwWith(codeStreamHandle, "sStreamBad")
	b.epilogue()
}

// @http_stream_close_quiet(rcx = handle): scope-exit form; zero and stale
// handles are a no-op because explicit close() leaves the name intact.
func httpStreamCloseQuiet(b *rt) {
	const sReq = 0
	b.prologue()
	a := b.a
	done, bad := b.label(), b.label()
	a.Test(x64.RCX, x64.RCX)
	a.Jcc(x64.LE, done)
	a.Mov(x64.RAX, x64.RCX)
	streamLookup(b, bad)
	a.MovLoad(x64.RCX, x64.RSI, 0)
	a.MovLoad(x64.RDX, x64.RSI, 8)
	a.MovLoad(x64.R8, x64.RSI, 16)
	b.put(1, x64.RCX)
	b.put(2, x64.RDX)
	b.put(sReq, x64.R8)
	a.Xor(x64.R10, x64.R10)
	a.MovStore(x64.RSI, 24, x64.R10)
	a.MovStore(x64.RSI, 0, x64.R10)
	a.MovStore(x64.RSI, 8, x64.R10)
	a.MovStore(x64.RSI, 16, x64.R10)
	b.srwGive("httpStreamLock")
	streamCloseThree(b, 1, 2, sReq)
	a.Mark(done)
	b.epilogue()
	a.Mark(bad)
	b.srwGive("httpStreamLock")
	b.epilogue()
}

// @http_stream_read(rcx = handle, rdx = max_bytes) -> RAX = new Bytes block.
// One WinHttpReadData call takes at most httpChunk bytes into the per-thread
// scratch buffer, then copies exactly what arrived into a fresh Bytes block;
// an empty block means the body is finished. max_bytes is clamped to 1..httpChunk.
func httpStreamRead(b *rt) {
	const (
		sMax = 0
		sReq = 1
		sBlk = 2
		sGot = 3
	)
	a := b.a
	b.prologue()
	b.put(sMax, x64.RDX)
	bad, readFail := b.label(), b.label()
	a.Mov(x64.RAX, x64.RCX)
	streamLookup(b, bad)
	a.MovLoad(x64.RCX, x64.RSI, 16)
	b.put(sReq, x64.RCX)
	b.srwGive("httpStreamLock")

	// Clamp the requested count to the scratch buffer's size.
	tooSmall, ready := b.label(), b.label()
	b.get(x64.RAX, sMax)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.LE, tooSmall)
	a.CmpImm(x64.RAX, httpChunk)
	a.Jcc(x64.BE, ready)
	a.MovImm(x64.RDX, httpChunk)
	b.put(sMax, x64.RDX)
	a.Jmp(ready)
	a.Mark(tooSmall)
	a.MovImm(x64.RDX, 1)
	b.put(sMax, x64.RDX)
	a.Mark(ready)

	// WinHttpReadData writes into this thread's scratch buffer and reports the
	// count in httpGot. A zero count is a normal end of stream.
	b.leaCell(x64.RAX, "httpGot")
	a.Xor(x64.RDX, x64.RDX)
	a.MovStore(x64.RAX, 0, x64.RDX)
	b.get(x64.RCX, sReq)
	b.leaCell(x64.RDX, "httpChunkBuf")
	b.get(x64.R8, sMax)
	b.leaCell(x64.R9, "httpGot")
	b.impCallFrom(winhttp, "WinHttpReadData")
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, readFail)
	b.leaCell(x64.RAX, "httpGot")
	a.MovLoad(x64.RAX, x64.RAX, 0)
	b.put(sGot, x64.RAX)

	b.get(x64.RCX, sGot)
	b.call("@bytes_new")
	b.put(sBlk, x64.RAX)
	a.Mov(x64.RDI, x64.RAX)
	a.AddImm(x64.RDI, BytesBody)
	b.leaCell(x64.RSI, "httpChunkBuf")
	b.get(x64.RDX, sGot)
	copyBytes(b)
	b.get(x64.RAX, sBlk)
	b.epilogue()

	a.Mark(readFail)
	b.throwWith(codeStreamRead, "sStreamRead")
	b.epilogue()

	a.Mark(bad)
	b.srwGive("httpStreamLock")
	b.throwWith(codeStreamHandle, "sStreamBad")
	b.epilogue()
}

// @http_stream_header(rcx = handle, rdx = name, r8 = all, r9 = scratch tag)
// -> RAX = string or list<string>. The three handles are temporarily moved
// back into the thread state cells so @http_headers can be reused unchanged;
// if that routine fails it closes them and the table entry stays empty, so the
// stream is invalid afterwards instead of holding a dangling WinHTTP handle.
func httpStreamHeader(b *rt) {
	const (
		sName  = 0
		sAll   = 1
		sEntry = 2
		sGen   = 3
		sScr   = 4
		sSess  = 5
		sConn  = 6
		sReq   = 7
		sList  = 8
		sValue = 9
	)
	a := b.a
	b.prologue()
	b.put(sName, x64.RDX)
	b.put(sAll, x64.R8)
	bad := b.label()
	a.Mov(x64.RAX, x64.RCX)
	streamLookup(b, bad)
	a.MovLoad(x64.RCX, x64.RSI, 0)
	b.put(sSess, x64.RCX)
	a.MovLoad(x64.RCX, x64.RSI, 8)
	b.put(sConn, x64.RCX)
	a.MovLoad(x64.RCX, x64.RSI, 16)
	b.put(sReq, x64.RCX)
	a.Mov(x64.R10, x64.RSI)
	b.put(sEntry, x64.R10)
	a.MovLoad(x64.R10, x64.RSI, 24)
	b.put(sGen, x64.R10)
	// Empty the entry before handing the handles to @http_headers: a failure
	// there closes them, and the empty entry keeps them from being closed twice.
	a.Xor(x64.R10, x64.R10)
	a.MovStore(x64.RSI, 0, x64.R10)
	a.MovStore(x64.RSI, 8, x64.R10)
	a.MovStore(x64.RSI, 16, x64.R10)
	a.MovStore(x64.RSI, 24, x64.R10)
	b.srwGive("httpStreamLock")
	b.leaCell(x64.R10, "httpSess")
	b.get(x64.RCX, sSess)
	a.MovStore(x64.R10, 0, x64.RCX)
	b.leaCell(x64.R10, "httpConn")
	b.get(x64.RCX, sConn)
	a.MovStore(x64.R10, 0, x64.RCX)
	b.leaCell(x64.R10, "httpReq")
	b.get(x64.RCX, sReq)
	a.MovStore(x64.R10, 0, x64.RCX)

	// A raw 24-byte scratch cell is enough: @http_headers writes status, headers
	// and body slots at offsets 0, 8 and 16; only the middle one is read here.
	a.MovImm(x64.RCX, streamHdrBlock)
	a.Mov(x64.RDX, x64.R9)
	b.call("@alloc")
	b.put(sScr, x64.RAX)
	b.get(x64.RCX, sScr)
	b.call("@http_headers")

	// Success: hand the handles back to the same stable table entry.
	b.get(x64.R10, sEntry)
	b.get(x64.RCX, sSess)
	a.MovStore(x64.R10, 0, x64.RCX)
	b.get(x64.RCX, sConn)
	a.MovStore(x64.R10, 8, x64.RCX)
	b.get(x64.RCX, sReq)
	a.MovStore(x64.R10, 16, x64.RCX)
	b.get(x64.RCX, sGen)
	a.MovStore(x64.R10, 24, x64.RCX)
	// The thread cells are cleared so @http_begin/@http_close never close these handles.
	b.leaCell(x64.R10, "httpReq")
	a.Xor(x64.RCX, x64.RCX)
	a.MovStore(x64.R10, 0, x64.RCX)
	b.leaCell(x64.R10, "httpConn")
	a.MovStore(x64.R10, 0, x64.RCX)
	b.leaCell(x64.R10, "httpSess")
	a.MovStore(x64.R10, 0, x64.RCX)

	b.get(x64.RAX, sScr)
	a.MovLoad(x64.RCX, x64.RAX, 8)
	b.put(sList, x64.RCX)
	b.get(x64.RCX, sList)
	b.get(x64.RDX, sName)
	b.get(x64.R8, sAll)
	b.call("@http_header_get")
	b.put(sValue, x64.RAX)
	b.get(x64.RCX, sList)
	b.call("@http_header_list_free")
	b.get(x64.RCX, sScr)
	b.call("@free_guarded")
	b.get(x64.RAX, sValue)
	b.epilogue()

	a.Mark(bad)
	b.srwGive("httpStreamLock")
	b.throwWith(codeStreamHandle, "sStreamBad")
	b.epilogue()
}

// @http_header_list_free(rcx = list<string>): frees every string in a header
// list, its backing array and the list header. Used only for the temporary
// list built by @http_stream_header; @http_header_get already copies the values
// it returns, so freeing here does not invalidate the answer.
func httpHeaderListFree(b *rt) {
	const (
		fList = 0
		fData = 1
		fN    = 2
		fI    = 3
	)
	a := b.a
	b.prologue()
	b.put(fList, x64.RCX)
	done, freeData, top, skip := b.label(), b.label(), b.label(), b.label()
	a.Test(x64.RCX, x64.RCX)
	a.Jcc(x64.E, done)
	a.MovLoad(x64.RAX, x64.RCX, CellLen)
	b.put(fN, x64.RAX)
	a.MovLoad(x64.RAX, x64.RCX, CellData)
	b.put(fData, x64.RAX)
	a.Xor(x64.RAX, x64.RAX)
	b.put(fI, x64.RAX)
	a.Mark(top)
	b.get(x64.RAX, fI)
	b.get(x64.RDX, fN)
	a.Cmp(x64.RAX, x64.RDX)
	a.Jcc(x64.AE, freeData)
	b.get(x64.RAX, fData)
	b.get(x64.RDX, fI)
	a.ShlImm(x64.RDX, 3)
	a.Add(x64.RAX, x64.RDX)
	a.MovLoad(x64.RCX, x64.RAX, 0)
	a.Test(x64.RCX, x64.RCX)
	a.Jcc(x64.E, skip)
	b.call("@free")
	a.Mark(skip)
	b.get(x64.RAX, fI)
	a.AddImm(x64.RAX, 1)
	b.put(fI, x64.RAX)
	a.Jmp(top)
	a.Mark(freeData)
	b.get(x64.RCX, fData)
	b.call("@free")
	b.get(x64.RCX, fList)
	b.call("@free")
	a.Mark(done)
	b.epilogue()
}
