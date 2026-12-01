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

// winsock.go implements WinSock initialization and teardown via ws2_32.dll.
//
// Win32 requires WSAStartup before any WinSock call and WSACleanup on process
// exit. Lowering emits a call to @winsock_start at the entry of nef.main, and
// @exit invokes WSACleanup once when the last thread terminates.

package runtime

import (
	"neflang.org/nf/internal/x64"
)

const (
	// Request WinSock 2.2 (MAKEWORD(2, 2)).
	wantVer = 0x0202
	// Size of Win64 WSADATA in bytes. The returned fields are unused once
	// WSAStartup succeeds.
	wsaDataSize = 400
)

// winsockData reserves the static 400-byte WSADATA buffer written by @winsock_start.
func winsockData(put func(name string, bs []byte)) {
	put("wsadata", make([]byte, wsaDataSize))
}

// @winsock_start() -> void
// Calls WSAStartup(0x0202, &wsadata) at most once, guarded by the static wsaOnce flag.
// Return value is ignored; if initialization fails, subsequent socket calls fail
// and surface an OS error code in the 10100..10105 range.
func winsockStart(b *rt) {
	a := b.a
	b.prologue()
	b.loadCell(x64.RAX, "wsaOnce")
	again := b.label()
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.NE, again)
	a.MovImm(x64.RAX, 1)
	b.storeCell(x64.RAX, "wsaOnce")
	a.MovImm(x64.RCX, wantVer)
	b.leaCell(x64.RDX, "wsadata")
	b.impCallFrom(ws2, "WSAStartup")
	a.Mark(again)
	b.epilogue()
}
