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

// httpheader.go implements the two query members of the built-in Response
// struct. The headers list is the one built by @http_headers: every entry is a
// UTF-8 "name: value" line. Lookup folds ASCII letters only (header field names
// are ASCII by definition) and trims spaces and tabs around both sides of the
// colon. Values are copied with @str_sub, so the caller owns them independently
// of the Response being dismantled.

// @http_header_get(rcx = list<string>, rdx = name text, r8 = 0 first / 1 all)
// returns a new string (or null when absent) for first, and a new list<string>
// of values (possibly empty) for all.
func httpHeaderGet(b *rt) {
	const (
		hList   = 0
		hName   = 1
		hAll    = 2
		hN      = 3
		hData   = 4
		hI      = 5
		hLine   = 6
		hLen    = 7
		hColon  = 8
		hNBeg   = 9
		hNLen   = 10
		hOut    = 11
		hValue  = 12
		hCursor = 13
		hEnd    = 14
	)
	a := b.a
	b.prologue()
	// Labels spanning the whole scan are declared here: assembly forward jumps
	// refer to the label value before its Mark.
	empty, scanTop, scanEnd, nextLine, allDone, firstDone := b.label(), b.label(), b.label(), b.label(), b.label(), b.label()
	colonTop, gotColon, matched, valueReady, trimEnd, haveOut := b.label(), b.label(), b.label(), b.label(), b.label(), b.label()
	b.put(hList, x64.RCX)
	b.put(hName, x64.RDX)
	b.put(hAll, x64.R8)
	a.Xor(x64.RAX, x64.RAX)
	b.put(hOut, x64.RAX)
	b.put(hValue, x64.RAX)

	// An empty (or null) list needs no scan: null for first, a fresh empty list for all.
	b.get(x64.RAX, hList)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, empty)
	b.get(x64.RAX, hList)
	a.MovLoad(x64.R10, x64.RAX, CellLen)
	b.put(hN, x64.R10)
	a.Test(x64.R10, x64.R10)
	a.Jcc(x64.E, empty)
	b.get(x64.RAX, hList)
	a.MovLoad(x64.RAX, x64.RAX, CellData)
	b.put(hData, x64.RAX)
	a.Xor(x64.RAX, x64.RAX)
	b.put(hI, x64.RAX)
	a.Jmp(scanTop)

	a.Mark(empty)
	a.Xor(x64.RAX, x64.RAX)
	b.put(hN, x64.RAX)
	b.put(hOut, x64.RAX)
	b.get(x64.RAX, hAll)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, allDone)

	// The output list is created only when a value is actually appended, unless
	// the scan reaches the end without a hit; endAll builds it then.
	a.Xor(x64.RAX, x64.RAX)
	b.put(hOut, x64.RAX)

	// One list entry per line. Find the colon first (skipping indentation before
	// the name), then compare the two ASCII names case-insensitively.
	a.Mark(scanTop)
	b.get(x64.RAX, hI)
	b.get(x64.RDX, hN)
	a.Cmp(x64.RAX, x64.RDX)
	a.Jcc(x64.AE, scanEnd)
	b.get(x64.RAX, hData)
	b.get(x64.RDX, hI)
	a.ShlImm(x64.RDX, 3)
	a.Add(x64.RAX, x64.RDX)
	a.MovLoad(x64.RAX, x64.RAX, 0)
	b.put(hLine, x64.RAX)
	// A null slot cannot come from @http_headers, but skipping it keeps a
	// malformed list from becoming a null dereference.
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, nextLine)
	a.MovLoad(x64.R10, x64.RAX, StrBytes)
	b.put(hLen, x64.R10)

	// Skip leading spaces and tabs to find the start of the field name.
	a.Xor(x64.R10, x64.R10)
	b.put(hNBeg, x64.R10)
	nameSpaceTop := b.label()
	nameSpaceNext := b.label()
	a.Mark(nameSpaceTop)
	b.get(x64.RAX, hNBeg)
	b.get(x64.RDX, hLen)
	a.Cmp(x64.RAX, x64.RDX)
	a.Jcc(x64.AE, colonTop)
	b.get(x64.RSI, hLine)
	a.AddImm(x64.RSI, strHead)
	b.get(x64.RDX, hNBeg)
	a.Add(x64.RSI, x64.RDX)
	a.MovZX8(x64.RCX, x64.RSI, 0)
	a.CmpImm(x64.RCX, ' ')
	a.Jcc(x64.E, nameSpaceNext)
	a.CmpImm(x64.RCX, '\t')
	a.Jcc(x64.NE, colonTop)
	a.Mark(nameSpaceNext)
	b.get(x64.RAX, hNBeg)
	a.AddImm(x64.RAX, 1)
	b.put(hNBeg, x64.RAX)
	a.Jmp(nameSpaceTop)

	// Scan from the name start to the first colon.
	a.Mark(colonTop)
	b.get(x64.RAX, hNBeg)
	b.put(hColon, x64.RAX)
	colonNext := b.label()
	a.Mark(colonNext)
	b.get(x64.RAX, hColon)
	b.get(x64.RDX, hLen)
	a.Cmp(x64.RAX, x64.RDX)
	a.Jcc(x64.AE, nextLine)
	b.get(x64.RSI, hLine)
	a.AddImm(x64.RSI, strHead)
	b.get(x64.RDX, hColon)
	a.Add(x64.RSI, x64.RDX)
	a.MovZX8(x64.RCX, x64.RSI, 0)
	a.CmpImm(x64.RCX, ':')
	a.Jcc(x64.E, gotColon)
	b.get(x64.RAX, hColon)
	a.AddImm(x64.RAX, 1)
	b.put(hColon, x64.RAX)
	a.Jmp(colonNext)

	a.Mark(gotColon)
	b.get(x64.RSI, hName)
	a.MovLoad(x64.RCX, x64.RSI, StrBytes)
	b.put(hNLen, x64.RCX)
	b.get(x64.RAX, hColon)
	b.get(x64.RDX, hNBeg)
	a.Sub(x64.RAX, x64.RDX)
	a.Cmp(x64.RAX, x64.RCX)
	a.Jcc(x64.NE, nextLine)

	// ASCII-only case folding: OR-ing 0x20 maps A-Z onto a-z and leaves other
	// bytes (digits, hyphens, UTF-8 continuation bytes) alone.
	a.Xor(x64.RAX, x64.RAX)
	b.put(hCursor, x64.RAX)
	cmpTop := b.label()
	cmpNext := b.label()
	a.Mark(cmpTop)
	b.get(x64.RAX, hCursor)
	b.get(x64.RDX, hNLen)
	a.Cmp(x64.RAX, x64.RDX)
	a.Jcc(x64.AE, matched)
	b.get(x64.RSI, hLine)
	a.AddImm(x64.RSI, strHead)
	b.get(x64.RDX, hNBeg)
	a.Add(x64.RSI, x64.RDX)
	b.get(x64.R10, hCursor)
	a.Add(x64.RSI, x64.R10)
	a.MovZX8(x64.RCX, x64.RSI, 0)
	b.get(x64.RSI, hName)
	a.AddImm(x64.RSI, strHead)
	b.get(x64.R10, hCursor)
	a.Add(x64.RSI, x64.R10)
	a.MovZX8(x64.RDX, x64.RSI, 0)
	a.OrImm(x64.RCX, 0x20)
	a.OrImm(x64.RDX, 0x20)
	a.Cmp(x64.RCX, x64.RDX)
	a.Jcc(x64.NE, nextLine)
	b.get(x64.RAX, hCursor)
	a.AddImm(x64.RAX, 1)
	b.put(hCursor, x64.RAX)
	a.Jmp(cmpTop)
	a.Mark(cmpNext)
	a.Jmp(nextLine)

	// Trim the value: skip leading spaces and tabs, then trailing ones.
	a.Mark(matched)
	b.get(x64.RAX, hColon)
	a.AddImm(x64.RAX, 1)
	b.put(hCursor, x64.RAX)
	leadTop := b.label()
	leadNext := b.label()
	a.Mark(leadTop)
	b.get(x64.RAX, hCursor)
	b.get(x64.RDX, hLen)
	a.Cmp(x64.RAX, x64.RDX)
	a.Jcc(x64.AE, trimEnd)
	b.get(x64.RSI, hLine)
	a.AddImm(x64.RSI, strHead)
	b.get(x64.RDX, hCursor)
	a.Add(x64.RSI, x64.RDX)
	a.MovZX8(x64.RCX, x64.RSI, 0)
	a.CmpImm(x64.RCX, ' ')
	a.Jcc(x64.E, leadNext)
	a.CmpImm(x64.RCX, '\t')
	a.Jcc(x64.NE, trimEnd)
	a.Mark(leadNext)
	b.get(x64.RAX, hCursor)
	a.AddImm(x64.RAX, 1)
	b.put(hCursor, x64.RAX)
	a.Jmp(leadTop)

	a.Mark(trimEnd)
	b.get(x64.RAX, hLen)
	b.put(hEnd, x64.RAX)
	backTop := b.label()
	backNext := b.label()
	a.Mark(backTop)
	b.get(x64.RAX, hEnd)
	b.get(x64.RDX, hCursor)
	a.Cmp(x64.RAX, x64.RDX)
	a.Jcc(x64.BE, valueReady)
	b.get(x64.RSI, hLine)
	a.AddImm(x64.RSI, strHead)
	b.get(x64.RDX, hEnd)
	a.Add(x64.RSI, x64.RDX)
	a.MovZX8(x64.RCX, x64.RSI, -1)
	a.CmpImm(x64.RCX, ' ')
	a.Jcc(x64.E, backNext)
	a.CmpImm(x64.RCX, '\t')
	a.Jcc(x64.NE, valueReady)
	a.Mark(backNext)
	b.get(x64.RAX, hEnd)
	a.AddImm(x64.RAX, -1)
	b.put(hEnd, x64.RAX)
	a.Jmp(backTop)

	a.Mark(valueReady)
	b.get(x64.RCX, hLine)
	b.get(x64.RDX, hCursor)
	b.get(x64.R8, hEnd)
	a.Sub(x64.R8, x64.RDX)
	b.call("@str_sub")
	b.put(hValue, x64.RAX)
	b.get(x64.RAX, hAll)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, firstDone)
	b.get(x64.RAX, hOut)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.NE, haveOut)
	a.Xor(x64.RCX, x64.RCX)
	a.MovImm(x64.RDX, tagString) // a text list: tagString also selects content comparison for its elements
	b.call("@list_new")
	b.put(hOut, x64.RAX)
	a.Mark(haveOut)
	b.get(x64.RCX, hOut)
	b.get(x64.RDX, hValue)
	b.call("@list_add")
	a.Jmp(nextLine)

	a.Mark(nextLine)
	b.get(x64.RAX, hI)
	a.AddImm(x64.RAX, 1)
	b.put(hI, x64.RAX)
	a.Jmp(scanTop)

	a.Mark(scanEnd)
	b.get(x64.RAX, hAll)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, allDone)
	b.get(x64.RAX, hOut)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.NE, allDone)
	a.Xor(x64.RCX, x64.RCX)
	a.MovImm(x64.RDX, tagString) // a text list: tagString also selects content comparison for its elements
	b.call("@list_new")
	b.put(hOut, x64.RAX)
	a.Mark(allDone)
	b.get(x64.RAX, hOut)
	b.epilogue()

	a.Mark(firstDone)
	b.get(x64.RAX, hValue)
	b.epilogue()
}
