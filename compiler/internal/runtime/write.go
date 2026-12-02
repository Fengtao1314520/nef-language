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

// write.go implements file write and delete routines: file.write, file.append,
// file.write_bytes, and file.remove (`file.exists` lowers directly to @path_exists).
//
// Paths are converted to UTF-16 first via `nameToWide`; empty or overlong paths throw 10051.
// OS-level write failures throw 10042, and delete failures throw 10041.
// `file.append` opens with `FILE_APPEND_DATA` so Win32 appends atomically without a separate seek.
package runtime

import "neflang.org/nf/internal/x64"

// Win32 CreateFileW access masks and creation dispositions.
const (
	genericWrite   = int64(0x40000000) // GENERIC_WRITE
	fileAppendData = int64(0x0004)     // FILE_APPEND_DATA
	createAlways   = int64(2)          // CREATE_ALWAYS
	openAlways     = int64(4)          // OPEN_ALWAYS
	codeWriteFail  = 10042
)

// fileWriteAppend emits the shared body for @file_write and @file_append.
// Performs a single synchronous WriteFile and zero-extends the returned DWORD byte count;
// short writes or I/O errors close the handle and throw 10042.
func fileWriteAppend(b *rt, access, disposition int64) {
	const (
		wPath = 0
		wText = 1
		wH    = 2
		wGot  = 3
	)
	a := b.a
	b.prologue()
	b.put(wText, x64.RDX)
	nameToWide(b, wPath) // saves RCX path handle into slot wPath
	a.Test(x64.RAX, x64.RAX)
	badPath := b.label()
	a.Jcc(x64.E, badPath)

	b.leaCell(x64.RCX, "aWide")
	a.MovImm(x64.RDX, access)
	a.MovImm(x64.R8, shareAll)
	a.Xor(x64.R9, x64.R9)
	a.MovImm(x64.RAX, disposition)
	a.MovStore(x64.RBP, arg5, x64.RAX)
	a.MovImm(x64.RAX, attrNormal)
	a.MovStore(x64.RBP, arg6, x64.RAX)
	a.Xor(x64.RAX, x64.RAX)
	a.MovStore(x64.RBP, arg7, x64.RAX)
	b.impCall("CreateFileW")
	a.MovImm(x64.R8, invalidHandle)
	a.Cmp(x64.RAX, x64.R8)
	fail := b.label()
	a.Jcc(x64.E, fail)
	openFail := b.label()
	b.put(wH, x64.RAX)

	b.get(x64.RCX, wH)
	b.get(x64.RDX, wText)
	a.AddImm(x64.RDX, strHead) // UTF-8 payload starts after 16-byte string header
	b.get(x64.RAX, wText)
	a.MovLoad(x64.R8, x64.RAX, StrBytes)
	a.LeaMem(x64.R9, x64.RBP, -8*(wGot+1))
	a.Xor(x64.RAX, x64.RAX)
	a.MovStore(x64.RBP, arg5, x64.RAX) // lpOverlapped = NULL (synchronous handle)
	b.impCall("WriteFile")
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, openFail)
	a.MovZX32(x64.RAX, x64.RBP, -8*(wGot+1))
	b.get(x64.RDX, wText)
	a.MovLoad(x64.RDX, x64.RDX, StrBytes)
	a.Cmp(x64.RAX, x64.RDX)
	a.Jcc(x64.NE, openFail)

	b.get(x64.RCX, wH)
	b.impCall("CloseHandle")
	b.epilogue()

	a.Mark(openFail)
	b.get(x64.RCX, wH)
	b.impCall("CloseHandle")
	a.Jmp(fail)
	a.Mark(fail)
	b.throwWith(codeWriteFail, "sNoWrite")
	b.epilogue()
	a.Mark(badPath)
	b.throwWith(codeBadPath, "sBadPath")
	b.epilogue()
}

// @file_write(RCX = path, RDX = text) -> void. Truncates or creates the file; throws 10042 on write failure.
func fileWrite(b *rt) { fileWriteAppend(b, genericWrite, createAlways) }

// @file_append(RCX = path, RDX = text) -> void. Appends to the file (creating if absent); throws 10042 on failure.
func fileAppend(b *rt) { fileWriteAppend(b, fileAppendData, openAlways) }

// @file_write_bytes(RCX = path, RDX = bytes handle) -> void.
// Truncates or creates the file and writes the contiguous `bytes` payload directly via WriteFile.
// Throws 10051 on invalid path and 10042 on open or short-write failure.
func fileWriteBytes(b *rt) {
	const (
		wPath = 0 // path string handle
		wData = 1 // bytes handle
		wH    = 2 // Win32 file handle
		wGot  = 3 // DWORD bytes written by WriteFile
		wN    = 4 // payload byte length
	)
	var (
		badPath  = b.label()
		fail     = b.label()
		openFail = b.label()
	)
	a := b.a
	b.prologue()
	b.put(wData, x64.RDX)
	nameToWide(b, wPath) // saves RCX path handle into slot wPath
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, badPath)

	b.leaCell(x64.RCX, "aWide")
	a.MovImm(x64.RDX, genericWrite)
	a.MovImm(x64.R8, shareAll)
	a.Xor(x64.R9, x64.R9)
	a.MovImm(x64.RAX, createAlways)
	a.MovStore(x64.RBP, arg5, x64.RAX)
	a.MovImm(x64.RAX, attrNormal)
	a.MovStore(x64.RBP, arg6, x64.RAX)
	a.Xor(x64.RAX, x64.RAX)
	a.MovStore(x64.RBP, arg7, x64.RAX)
	b.impCall("CreateFileW")
	a.MovImm(x64.R8, invalidHandle)
	a.Cmp(x64.RAX, x64.R8)
	a.Jcc(x64.E, fail)
	b.put(wH, x64.RAX)

	b.get(x64.RCX, wData)
	a.MovLoad(x64.RAX, x64.RCX, BytesLen)
	b.put(wN, x64.RAX)           // payload byte length
	a.Mov(x64.RDX, x64.RCX)      // contiguous payload pointer
	a.AddImm(x64.RDX, BytesBody) // [handle + BytesBody]
	b.get(x64.RCX, wH)
	b.get(x64.R8, wN)
	a.LeaMem(x64.R9, x64.RBP, -8*(wGot+1))
	a.Xor(x64.RAX, x64.RAX)
	a.MovStore(x64.RBP, arg5, x64.RAX) // lpOverlapped = NULL (synchronous handle)
	b.impCall("WriteFile")
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, openFail)
	a.MovZX32(x64.RAX, x64.RBP, -8*(wGot+1))
	b.get(x64.RDX, wN)
	a.Cmp(x64.RAX, x64.RDX)
	a.Jcc(x64.NE, openFail)

	b.get(x64.RCX, wH)
	b.impCall("CloseHandle")
	b.epilogue()

	a.Mark(openFail)
	b.get(x64.RCX, wH)
	b.impCall("CloseHandle")
	a.Jmp(fail)
	a.Mark(fail)
	b.throwWith(codeWriteFail, "sNoWrite")
	a.Mark(badPath)
	b.throwWith(codeBadPath, "sBadPath")
}

// @file_remove(RCX = path) -> void.
// Deletes a file via DeleteFileW. Throws 10051 on invalid path and 10041 if deletion fails
// (including when the path refers to a directory).
func fileRemove(b *rt) {
	a := b.a
	b.prologue()
	gone := b.label()
	nameToWide(b, 0)
	a.Test(x64.RAX, x64.RAX)
	badPath := b.label()
	a.Jcc(x64.E, badPath)
	b.leaCell(x64.RCX, "aWide")
	b.impCall("DeleteFileW")
	zeroExtend32(b, 1) // BOOL is a 32-bit DWORD; ignore upper 32 bits of RAX
	b.get(x64.RAX, 1)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.NE, gone)
	b.throwWith(codeNoFile, "sNoRemove")
	b.epilogue()
	a.Mark(gone)
	b.epilogue()
	a.Mark(badPath)
	b.throwWith(codeBadPath, "sBadPath")
	b.epilogue()
}
