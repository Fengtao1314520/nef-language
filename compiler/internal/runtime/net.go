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

// net.go implements the `net` group: TCP client and server. Three facts decide this
// layer's shape. It can only go through the operating system: winsock lives in ws2_32.dll and
// the start-up step (@winsock_start) is already emitted as the first instruction of nef.main,
// so every routine here may use a socket directly. There are no threads: recv can only wait in
// place, so a timeout is a required part of this layer - connecting uses non-blocking plus
// select, receiving and sending use SO_RCVTIMEO/SO_SNDTIMEO. accept gets no timeout: that
// member is by definition "wait for a connection to arrive", and "wait a while then leave"
// would need its own rule. A handle is a new class of resource: it is not a heap block, so it
// enters neither the free list nor a container nor a box; when the name's scope ends,
// @net_close calls closesocket once (one more class in the resource-ownership ledger). Error
// answers take only six codes (10100-10105), with the system's own number always included in
// the message: winsock has over a thousand codes, giving each one a code would overflow the
// documentation and the site's lookup table, and giving none would leave the user guessing.
// The layer shares one register discipline: after every call assume rax/rcx/rdx/r8-r11 were
// clobbered, keep anything needed in frame slots (b.put/b.get) and reload it when used - the
// same reason stated at the top of file.go. The static buffers (netHints/netRes/netFd/...)
// are used only by this group and no user can name them: with no threads exactly one thing
// runs at a time, the same reasoning as wPath/aWide.
package runtime

import "neflang.org/nf/internal/x64"

// winsock's constants are hardcoded at Microsoft's published values; no header file is
// imported, so nothing depends on what is installed on this machine.
const (
	afInet      = 2 // used when laying out sockaddr_in by hand (listen binds only the IPv4 family)
	afUnspec    = 0 // hint to getaddrinfo: no family restriction, list both v4 and v6, try each in turn
	sockStream  = 1
	ipProtoTCP  = 6
	sockAnyType = 0 // protocol 0 in the hint means "decided by the socket type"; this version fills in TCP and does not use it

	invalidSocket = int64(-1) // socket()/accept() returning INVALID_SOCKET means failure
	solSocket     = 0xffff
	soError       = 0x1004 // getsockopt query "has this connection been established"
	soRcvTimeo    = 0x1006 // wait duration in the receive direction (one DWORD, milliseconds)
	soSndTimeo    = 0x1007 // wait duration in the send direction

	fionBio = int64(0x4004667e) // ioctlsocket: set/clear non-blocking

	wsaWouldblock   = int64(10035) // the "still connecting" state of a non-blocking connect, not an error
	wsaTimedOut     = int64(10060)
	wsaRefused      = int64(10061)
	wsaReset        = int64(10054)
	wsaAbort        = int64(10053)
	wsaNotConn      = int64(10057)
	wsaNotSock      = int64(10038)
	wsaHostDown     = int64(10064)
	wsaHostUnreach  = int64(10065)
	wsaNetDown      = int64(10066)
	wsaNetUnreach   = int64(10051)
	wsaAddrInUse    = int64(10048)
	wsaAddrNotAvail = int64(10049)
	wsaInvalidArg   = int64(10022)
	wsaNotInit      = int64(10093)
	wsaProtoType    = int64(10046)
	wsaAccess       = int64(10013)
	wsaNoHost       = int64(11001)
	wsaNoHost2      = int64(11004)
	wsaBadFlags     = int64(11010)

	addrInfoSize  = 48 // Win64 ADDRINFOW: four ints + size_t + three pointers
	aiFamilyOff   = 4
	aiTypeOff     = 8
	aiProtoOff    = 12
	aiAddrLenOff  = 16
	aiAddrOff     = 32
	aiNextOff     = 40
	sockAddrSize  = int64(16)         // sockaddr_in
	listenBacklog = int64(0x7fffffff) // SOMAXCONN: queue length decided by the system
)

// netData lays out this group's error sentences. The nine scratch cells are in each
// thread's state block (see stateCells).
func netData(put func(name string, bs []byte)) {
	put("sNetRefuse", strObject("cannot connect to this address"))
	put("sNetTimeout", strObject("timed out waiting for a reply"))
	put("sNetParse", strObject("cannot resolve "))
	put("sNetParseTail", strObject(" (this address)"))
	put("sNetAddr", strObject("this address or port is not usable"))
	put("sNetDead", strObject("this connection is no longer usable"))
	put("sNetAsk", strObject("network operation failed"))
	put("sNetNum", strObject(" (system code "))
	put("sNetClose", strObject(")"))
	put("sNetDot", strObject("."))
}

// netCodeOf is the error-number mapping table: input rcx = system number, returns rax = the code in the 10100 band,
// rdx = the address of the corresponding sentence, r8 = 1 means this entry needs the name spliced into the middle of the sentence (only the parse-failure entry needs it).
//
// This table is the same one as the code table in tools/ on the site; a change in one place must be synced to the other.
// The two systems each occupy a band: the nineteen winsock rows are what the `net` group meets (numbers from WSAGetLastError),
// the eight winhttp rows are what the `http` group meets (numbers from GetLastError); the two bands do not overlap,
// so one table covers both. When nothing matches, it falls to the default code 10100: no new code is added, but the system's original number is carried into the message as-is.
func netCodeOf(b *rt) {
	a := b.a
	type row struct {
		n    int64
		code int64
		msg  string
		tail int64
	}
	rows := []row{
		// The winsock (ws2_32.dll) section.
		{wsaRefused, 10101, "sNetRefuse", 0},
		{wsaHostUnreach, 10101, "sNetRefuse", 0},
		{wsaNetUnreach, 10101, "sNetRefuse", 0},
		{wsaHostDown, 10101, "sNetRefuse", 0},
		{wsaNetDown, 10101, "sNetRefuse", 0},
		{wsaTimedOut, 10102, "sNetTimeout", 0},
		{wsaNoHost, 10103, "sNetParse", 1},
		{wsaNoHost2, 10103, "sNetParse", 1},
		{wsaBadFlags, 10103, "sNetParse", 1},
		{wsaAddrInUse, 10104, "sNetAddr", 0},
		{wsaAddrNotAvail, 10104, "sNetAddr", 0},
		{wsaInvalidArg, 10104, "sNetAddr", 0},
		{wsaAccess, 10104, "sNetAddr", 0},
		{wsaProtoType, 10104, "sNetAddr", 0},
		{wsaNotInit, 10104, "sNetAddr", 0},
		{wsaReset, 10105, "sNetDead", 0},
		{wsaAbort, 10105, "sNetDead", 0},
		{wsaNotConn, 10105, "sNetDead", 0},
		{wsaNotSock, 10105, "sNetDead", 0},
		// winhttp (winhttp.dll) section: the block starting at 12000, folded here into eight lines.
		// The unfurled ones (family does not support 12006, out of memory 12001, and so on) fall back to default code 10100,
		// but the message still carries the original system number - this group itself only produces 12005 and numbers returned by GetLastError.
		{errHttpTimeout, 10102, "sNetTimeout", 0},
		{errHttpNoName, 10103, "sNetParse", 1},
		{errHttpInvalidU, 10104, "sNetAddr", 0},
		{errHttpCannotConnect, 10101, "sNetRefuse", 0},
		{errHttpSecure, 10101, "sNetRefuse", 0},
		{errHttpBadResponse, 10105, "sNetDead", 0},
		{errHttpConnError, 10105, "sNetDead", 0},
		{errHttpInternal, 10100, "sNetAsk", 0},
	}
	hits := make([]x64.Label, len(rows))
	for i, r := range rows {
		hits[i] = b.label()
		a.CmpImm(x64.RCX, int32(r.n))
		a.Jcc(x64.E, hits[i])
	}
	// No match after all comparisons: take the default sentence
	a.MovImm(x64.RAX, 10100)
	b.leaCell(x64.RDX, "sNetAsk")
	a.MovImm(x64.R8, 0)
	end := b.label()
	a.Jmp(end)
	for i, r := range rows {
		a.Mark(hits[i])
		a.MovImm(x64.RAX, r.code)
		b.leaCell(x64.RDX, r.msg)
		a.MovImm(x64.R8, r.tail)
		a.Jmp(end)
	}
	a.Mark(end)
}

// netThrow is the shared tail of every failure: rcx = the system number, rdx = the text to
// splice into the sentence (0 for none); it calls @net_fail and nothing comes back. It is one
// line because this code is reached several times along the connect path.
func netThrow(b *rt) {
	b.call("@net_fail")
}

// @net_fail (rcx = system number, 0 meaning "no number, just the sentence", rdx = text to
// splice in, else 0): assembles the sentence, calls @throw, and never returns. The message
// shape is "the sentence + (system number N)", and 10103 reads "cannot resolve that name as an
// address (system number N)". Assembly uses only @str_cat and @int_str: each join builds a new
// block and leaves both sides alone, so the older left half is @free'd immediately. Entries in
// the static pool carry size 0 in their header, making @free a no-op there, so "the left half
// is a hardcoded sentence" and "the left half is a freshly joined block" take the same tail
// with no special case.
func netFail(b *rt) {
	const (
		fN    = 0 // system number
		fMid  = 1 // text spliced into the sentence (may be empty); also borrowed to hold "the number as text" during the splice steps
		fCode = 2 // section number
		fTail = 3 // whether to splice in that text
		fText = 4 // part already assembled
		fPart = 5 // block newly assembled this time
	)
	a := b.a
	b.prologue()
	b.put(fN, x64.RCX)
	b.put(fMid, x64.RDX)

	b.get(x64.RCX, fN)
	netCodeOf(b) // rax=section number, rdx=that sentence, r8=whether to insert
	b.put(fCode, x64.RAX)
	b.put(fTail, x64.R8)
	b.put(fText, x64.RDX)

	// assembled part + piece -> replace with the newly assembled block and free the old one on the spot.
	// The static pool entries ("cannot resolve ", the two parentheses) have size 0 in the header, so @free is a no-op,
	// which lets "holding a fixed sentence" and "holding a freshly assembled block" share one cleanup.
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

	// "cannot resolve address <name>": only this entry splices the name into the middle of the sentence
	skipParse := b.label()
	b.get(x64.RAX, fTail)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, skipParse)
	b.get(x64.RAX, fMid)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, skipParse) // empty name: use the sentence as is, do not splice in empty text
	cat(func() { b.get(x64.RDX, fMid) })
	cat(from("sNetParseTail"))
	a.Mark(skipParse)

	// "(system number N)": when the number is 0 append nothing (0 means the number here did not come from the system)
	noNum := b.label()
	b.get(x64.RCX, fN)
	a.Test(x64.RCX, x64.RCX)
	a.Jcc(x64.E, noNum)
	cat(from("sNetNum"))
	b.get(x64.RCX, fN)
	b.call("@int_str")
	b.put(fMid, x64.RAX)
	cat(func() { b.get(x64.RDX, fMid) })
	b.get(x64.RCX, fMid) // the digit string is created by @int_str and freed once spliced into the sentence
	b.call("@free")
	cat(from("sNetClose"))
	a.Mark(noNum)

	b.get(x64.RCX, fCode)
	b.get(x64.RDX, fText)
	b.call("@throw")
	b.epilogue()
}

// portInto places the port number from frame slot `slot` into bytes 2 and 3 of the address
// at `dst` - both sockaddr_in and sockaddr_in6 keep the port there (in v6 the first two bytes
// are family and length, with the port right after). Network byte order is BIG ENDIAN: the high
// byte at the low address. This machine is little endian, so the number cannot be written as
// is; it is split into two bytes placed in reverse - equivalent to one htons.
func portInto(b *rt, dst int, slot int) {
	a := b.a
	b.get(x64.RAX, slot)
	a.Mov(x64.RDX, x64.RAX)
	a.ShrImm(x64.RDX, 8)
	a.MovStore8(dst, 2, x64.RDX)
	a.MovStore8(dst, 3, x64.RAX)
}

// signExt spreads the low 32-bit int in rax into a signed 64-bit value. The winsock
// routines that return int (send/recv/select/bind/...) only use the low 32 bits and leave the
// high half zero by convention: an unspread -1 becomes 4,294,967,295, and since `test` looks at
// bit 63, "something went wrong" is read as "nothing wrong", the printed answer is 4294967295
// and no error code is reported. Shifting left 32 and arithmetically right 32 moves the sign
// bit up.
func signExt(a *x64.Asm) {
	a.ShlImm(x64.RAX, 32)
	a.SarImm(x64.RAX, 32)
}

// @net_connect (rcx = address text, accepting both a name and an IP, rdx = port, r8 =
// timeout ms, 0 meaning unset): returns rax = the socket handle. getaddrinfo takes only four
// parameters and accepts no timeout, so that millisecond figure covers connecting and
// sending/receiving only - how long resolution takes is up to the system's resolver. This has
// to be in the user-facing documentation so nobody assumes one timeout governs three phases.
// The returned address table is tried entry by entry: each entry builds a socket of its own
// family, sets the port, and tries once; on failure that socket is closed, the system number
// recorded, and the next entry tried. The sentence is only said after the whole table ran, so
// this version never tries one entry and reports "cannot connect". The port goes into bytes 2
// and 3 of the address (v4 and v6 alike) in network order, reversed - see portInto.
func netConnect(b *rt) {
	const (
		cHost = 0
		cPort = 1
		cMs   = 2
		cCur  = 3 // which entry of the result table we are at
		cS    = 4 // handle of this candidate
		cAddr = 5
		cLen  = 6
		cLast = 7 // last system number recorded across the attempts
		cErr  = 8
	)
	a := b.a
	b.prologue()
	b.put(cHost, x64.RCX)
	b.put(cPort, x64.RDX)
	b.put(cMs, x64.R8)

	badPort := b.label()  // port outside 1-65535, or address text empty or over the buffer
	noParse := b.label()  // name resolution failed
	top := b.label()      // next entry in the table
	advance := b.label()  // this entry failed: close the handle and move to the next entry
	none := b.label()     // whole table exhausted
	good := b.label()     // connection succeeded
	blocking := b.label() // no timeout set: one blocking connect
	would := b.label()    // non-blocking branch: still connecting
	gotReady := b.label() // select reports writable
	timedOut := b.label() // select reports timeout
	selErr := b.label()   // select call failed

	// Validate the port in this layer first; no system call needed
	b.get(x64.RAX, cPort)
	a.CmpImm(x64.RAX, 0)
	a.Jcc(x64.LE, badPort)
	a.CmpImm(x64.RAX, 65535)
	a.Jcc(x64.A, badPort)

	// Convert the address text to wide characters: empty and over-capacity both mean "this address is no good" (the resolver has not been called yet)
	b.storageCell(x64.RDX, "wPath")
	b.get(x64.RCX, cHost)
	b.call("@to_wide")
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, badPort)

	// Hints: family unrestricted, stream socket, TCP. Of those 48 bytes this group fills only the first 16 (four ints),
	// leaving addrlen/canonname/addr/next all zero - the slot comes from the state block and starts zeroed,
	// and this group writes only the first four positions; the system reads the slot but does not write it.
	// Write eight bytes at a time in two passes so the windows do not overlap and the later write cannot overwrite the int just written by the first.
	b.leaCell(x64.RDI, "netHints")
	a.MovImmMem(x64.RDI, 0, 0) // ai_flags and ai_family: both unrestricted (AF_UNSPEC is 0)
	a.MovImm(x64.RAX, int64(ipProtoTCP)<<32|sockStream)
	a.MovStore(x64.RDI, 8, x64.RAX) // ai_socktype and ai_protocol
	b.leaCell(x64.RCX, "wPath")
	a.Xor(x64.RDX, x64.RDX)
	b.leaCell(x64.R8, "netHints")
	b.leaCell(x64.R9, "netRes")
	b.impCallFrom(ws2, "GetAddrInfoW")
	// getaddrinfo returns the result directly (not via WSAGetLastError): only 0 means success.
	// The "cannot resolve address <name>" sentence is used only for numbers 11001/11004/11010,
	// all others fall back to default code 10100, and the original system number is always carried into the message.
	a.Mov(x64.RCX, x64.RAX)
	b.put(cLast, x64.RCX)
	a.Test(x64.RCX, x64.RCX)
	a.Jcc(x64.NE, noParse)

	a.MovImm(x64.RAX, 0)
	b.put(cLast, x64.RAX)
	b.leaCell(x64.RAX, "netRes")
	a.MovLoad(x64.RAX, x64.RAX, 0)
	b.put(cCur, x64.RAX)

	a.Mark(top)
	b.get(x64.RAX, cCur)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, none)

	// cS must be 0 before creating a socket for an entry: the advance step unconditionally closes first,
	// and closing 0 is a no-op (see the note at the top of @net_close), so the previous entry's handle is not closed twice.
	a.Xor(x64.RCX, x64.RCX)
	b.put(cS, x64.RCX)

	// socket(entry's own family, entry's own type, entry's own protocol)
	b.get(x64.RSI, cCur)
	a.MovZX32(x64.RCX, x64.RSI, aiFamilyOff)
	a.MovZX32(x64.RDX, x64.RSI, aiTypeOff)
	a.MovZX32(x64.R8, x64.RSI, aiProtoOff)
	b.impCallFrom(ws2, "socket")
	a.MovImm(x64.R8, invalidSocket)
	a.Cmp(x64.RAX, x64.R8)
	haveSock := b.label()
	a.Jcc(x64.NE, haveSock)
	b.impCallFrom(ws2, "WSAGetLastError") // creation failed: record the number, discard this entry
	b.put(cLast, x64.RAX)
	a.Jmp(advance)
	a.Mark(haveSock)
	b.put(cS, x64.RAX)

	// Target for this entry: address, length, and write the port
	b.get(x64.RAX, cCur)
	a.MovLoad(x64.RAX, x64.RAX, aiAddrOff)
	b.put(cAddr, x64.RAX)
	b.get(x64.RAX, cCur)
	a.MovZX32(x64.RDX, x64.RAX, aiAddrLenOff)
	b.put(cLen, x64.RDX)
	b.get(x64.RSI, cAddr)
	portInto(b, x64.RSI, cPort)

	b.get(x64.RAX, cMs)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, blocking)

	// With a timeout set: make non-blocking, connect once, and if not connected check whether it is still connecting
	a.MovImm(x64.RAX, 1)
	b.leaCell(x64.RDX, "netOne")
	a.MovStore(x64.RDX, 0, x64.RAX)
	b.get(x64.RCX, cS)
	a.MovImm(x64.RDX, fionBio)
	b.leaCell(x64.R8, "netOne")
	b.impCallFrom(ws2, "ioctlsocket")
	b.get(x64.RCX, cS)
	b.get(x64.RDX, cAddr)
	b.get(x64.R8, cLen)
	b.impCallFrom(ws2, "connect")
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, good)
	b.impCallFrom(ws2, "WSAGetLastError")
	a.Mov(x64.RCX, x64.RAX)
	b.put(cLast, x64.RCX) // record the number returned now: if we reach "whole table exhausted" later, that is the number used
	a.MovImm(x64.RDX, wsaWouldblock)
	a.Cmp(x64.RCX, x64.RDX)
	a.Jcc(x64.NE, advance) // not "still connecting": discard this entry and move to the next one

	// Still connecting: select only watches "is this handle writable", with that many milliseconds as the limit
	a.Mark(would)
	b.get(x64.RAX, cMs)
	a.MovImm(x64.RCX, 1000)
	a.Xor(x64.RDX, x64.RDX)
	a.Div1(x64.RCX) // rax = seconds, rdx = remaining milliseconds
	b.leaCell(x64.RDI, "netTv")
	a.MovStore32(x64.RDI, 0, x64.RAX)
	a.MovImm(x64.RCX, 1000)
	a.Imul(x64.RDX, x64.RCX)
	a.MovStore32(x64.RDI, 4, x64.RDX)
	b.leaCell(x64.RDI, "netFd")
	a.MovImm(x64.RAX, 1)
	a.MovStore32(x64.RDI, 0, x64.RAX)
	b.get(x64.RAX, cS)
	a.MovStore(x64.RDI, 8, x64.RAX)
	a.Xor(x64.RCX, x64.RCX)
	a.Xor(x64.RDX, x64.RDX)
	b.leaCell(x64.R8, "netFd")
	a.Xor(x64.R9, x64.R9)
	b.leaCell(x64.RAX, "netTv")
	a.MovStore(x64.RBP, arg5, x64.RAX)
	b.impCallFrom(ws2, "select")
	signExt(a) // the int must be sign-extended to 64 bits to tell "writable", "timeout" and "select failed" apart
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.G, gotReady)
	a.Jcc(x64.E, timedOut) // timeout
	a.Jmp(selErr)          // negative: the select call failed

	// Timeout: this is it (the 10102 sentence); no need to try other families.
	// The resolver's result chain is system-allocated and must also be returned before throwing; the normal path returns it at both :609 and :630.
	a.Mark(timedOut)
	b.get(x64.RCX, cS)
	b.impCallFrom(ws2, "closesocket")
	b.leaCell(x64.RAX, "netRes")
	a.MovLoad(x64.RCX, x64.RAX, 0)
	b.impCallFrom(ws2, "FreeAddrInfoW")
	a.MovImm(x64.RCX, wsaTimedOut)
	a.Xor(x64.RDX, x64.RDX)
	netThrow(b)

	a.Mark(gotReady)
	// Writable does not mean connect succeeded: the value in SO_ERROR is the result of that connection
	b.leaCell(x64.RAX, "netLen4")
	a.MovImm(x64.RDX, 4)
	a.MovStore(x64.RAX, 0, x64.RDX)
	a.Xor(x64.RDX, x64.RDX)
	b.leaCell(x64.RAX, "netOpt")
	a.MovStore(x64.RAX, 0, x64.RDX)
	b.get(x64.RCX, cS)
	a.MovImm(x64.RDX, solSocket)
	a.MovImm(x64.R8, soError)
	b.leaCell(x64.R9, "netOpt")
	b.leaCell(x64.RAX, "netLen4")
	a.MovStore(x64.RBP, arg5, x64.RAX)
	b.impCallFrom(ws2, "getsockopt")
	a.Test(x64.RAX, x64.RAX)
	asked := b.label()
	a.Jcc(x64.E, asked)
	b.impCallFrom(ws2, "WSAGetLastError") // the query itself failed: that number is this entry's result
	b.put(cLast, x64.RAX)
	a.Jmp(advance)
	a.Mark(asked)
	// Query succeeded: the returned integer (0 = connected) is the actual result of that connection
	b.leaCell(x64.RAX, "netOpt")
	a.MovLoad(x64.RAX, x64.RAX, 0)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, good)
	b.put(cLast, x64.RAX) // non-zero: it explains why the connect failed; record it and move to the next entry
	a.Jmp(advance)

	// No timeout: one blocking connect; success goes straight to the tail
	a.Mark(blocking)
	b.get(x64.RCX, cS)
	b.get(x64.RDX, cAddr)
	b.get(x64.R8, cLen)
	b.impCallFrom(ws2, "connect")
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, good)
	b.impCallFrom(ws2, "WSAGetLastError")
	b.put(cLast, x64.RAX)
	a.Jmp(advance)

	// Connect succeeded: restore blocking mode (the select branch turned it off), then set both send and receive timeouts
	a.Mark(good)
	b.get(x64.RAX, cMs)
	a.Test(x64.RAX, x64.RAX)
	noTimeo := b.label()
	a.Jcc(x64.E, noTimeo)
	a.Xor(x64.RDX, x64.RDX)
	b.leaCell(x64.RAX, "netOne")
	a.MovStore(x64.RAX, 0, x64.RDX)
	b.get(x64.RCX, cS)
	a.MovImm(x64.RDX, fionBio)
	b.leaCell(x64.R8, "netOne")
	b.impCallFrom(ws2, "ioctlsocket")
	b.leaCell(x64.RAX, "netMs")
	b.get(x64.RDX, cMs)
	a.MovStore(x64.RAX, 0, x64.RDX)
	b.get(x64.RCX, cS)
	a.MovImm(x64.RDX, solSocket)
	a.MovImm(x64.R8, soRcvTimeo)
	b.leaCell(x64.R9, "netMs")
	a.MovImm(x64.RAX, 4)
	a.MovStore(x64.RBP, arg5, x64.RAX)
	b.impCallFrom(ws2, "setsockopt")
	b.get(x64.RCX, cS)
	a.MovImm(x64.RDX, solSocket)
	a.MovImm(x64.R8, soSndTimeo)
	b.leaCell(x64.R9, "netMs")
	a.MovImm(x64.RAX, 4)
	a.MovStore(x64.RBP, arg5, x64.RAX)
	b.impCallFrom(ws2, "setsockopt")
	a.Mark(noTimeo)
	b.leaCell(x64.RAX, "netRes")
	a.MovLoad(x64.RCX, x64.RAX, 0)
	b.impCallFrom(ws2, "FreeAddrInfoW")
	b.addActive("activeSockets", 1)
	b.get(x64.RAX, cS)
	b.epilogue()

	// This candidate failed: the number was already recorded in cLast (each failure point writes it),
	// here we only close the handle, advance the cursor one entry and return to the top of the table - after closesocket, WSAGetLastError no longer yields the reason.
	a.Mark(advance)
	b.get(x64.RAX, cCur)
	a.MovLoad(x64.RAX, x64.RAX, aiNextOff)
	b.put(cCur, x64.RAX)
	b.get(x64.RAX, cS)
	a.Mov(x64.RCX, x64.RAX)
	b.impCallFrom(ws2, "closesocket")
	a.Xor(x64.RCX, x64.RCX)
	b.put(cS, x64.RCX)
	a.Jmp(top)

	// Table exhausted: use the last recorded number (0 if no entry was tried, which takes the default sentence)
	a.Mark(none)
	b.leaCell(x64.RAX, "netRes")
	a.MovLoad(x64.RCX, x64.RAX, 0)
	b.impCallFrom(ws2, "FreeAddrInfoW")
	b.get(x64.RCX, cLast)
	a.Xor(x64.RDX, x64.RDX)
	netThrow(b)

	// select failed: its number is the result. The resolver's result chain must be returned here too.
	a.Mark(selErr)
	b.impCallFrom(ws2, "WSAGetLastError")
	b.put(cErr, x64.RAX)
	b.get(x64.RCX, cS)
	b.impCallFrom(ws2, "closesocket")
	b.leaCell(x64.RAX, "netRes")
	a.MovLoad(x64.RCX, x64.RAX, 0)
	b.impCallFrom(ws2, "FreeAddrInfoW")
	b.get(x64.RCX, cErr)
	a.Xor(x64.RDX, x64.RDX)
	netThrow(b)

	a.Mark(badPort)
	a.MovImm(x64.RCX, wsaInvalidArg)
	a.Xor(x64.RDX, x64.RDX)
	netThrow(b)

	// The resolution step's result is that number (already stored in cLast above); let netFail handle splicing the name into the sentence
	a.Mark(noParse)
	b.get(x64.RCX, cLast)
	b.get(x64.RDX, cHost)
	netThrow(b)
}

// @net_listen (rcx = port, rdx = address text or 0): returns rax = the listener handle.
// The address is IPv4 dotted-decimal; 0 means it was omitted and binds 0.0.0.0 (INADDR_ANY).
// The text goes through @to_wide then InetPtonW into the four address bytes of sockaddr_in; a
// bad address counts as invalid together with a bad port (WSAEINVAL, folded to 10104).
// The backlog is SOMAXCONN. SO_REUSEADDR is not set: a port already taken must be reportable.
func netListen(b *rt) {
	const (
		lPort = 0
		lAddr = 1
		lS    = 2
		lErr  = 3 // number of the failing step: record it before closing the handle, since closesocket overwrites "the last error"
	)
	a := b.a
	b.prologue()
	b.put(lPort, x64.RCX)
	b.put(lAddr, x64.RDX)

	badPort := b.label()
	bad := b.label()
	bound := b.label()
	ready := b.label()
	a.Xor(x64.RCX, x64.RCX)
	b.put(lS, x64.RCX) // jumping to bad before the handle exists does not close anything else by mistake (closing 0 is a no-op)

	b.get(x64.RAX, lPort)
	a.CmpImm(x64.RAX, 0)
	a.Jcc(x64.LE, badPort)
	a.CmpImm(x64.RAX, 65535)
	a.Jcc(x64.A, badPort)

	// Address: when 0 (omitted), netAddr leaves the four address bytes at 0; otherwise InetPtonW parses dotted decimal.
	// sockaddr_in sits in the netAddr slot; bytes 4-7 are the address (0-1 family, 2-3 port).
	b.leaCell(x64.RDI, "netAddr")
	a.MovImmMem(x64.RDI, 0, afInet) // low two bytes are the family, clear 2-7 as well (port and the first part of the address)
	a.MovImmMem(x64.RDI, 4, 0)      // the four sin_addr bytes and the padding after them: default 0.0.0.0
	b.get(x64.RCX, lAddr)
	a.Test(x64.RCX, x64.RCX)
	parsed := b.label()
	a.Jcc(x64.E, parsed) // address omitted: keep all zeros
	b.storageCell(x64.RDX, "wPath")
	b.call("@to_wide")
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, badPort) // text could not be converted: invalid address
	a.MovImm(x64.RCX, afInet)
	b.leaCell(x64.RDX, "wPath")
	b.leaCell(x64.R8, "netAddr")
	a.AddImm(x64.R8, 4) // write into sockaddr_in's sin_addr (from byte 4)
	b.impCallFrom(ws2, "InetPtonW")
	a.CmpImm(x64.RAX, 1)
	a.Jcc(x64.NE, badPort) // not a valid IPv4
	a.Mark(parsed)
	// The two calls above clobbered RDI; reload netAddr's address before writing the port.
	b.leaCell(x64.RDI, "netAddr")
	portInto(b, x64.RDI, lPort)

	a.MovImm(x64.RCX, afInet)
	a.MovImm(x64.RDX, sockStream)
	a.MovImm(x64.R8, ipProtoTCP)
	b.impCallFrom(ws2, "socket")
	a.MovImm(x64.R8, invalidSocket)
	a.Cmp(x64.RAX, x64.R8)
	have := b.label()
	a.Jcc(x64.NE, have)
	b.impCallFrom(ws2, "WSAGetLastError")
	b.put(lErr, x64.RAX)
	a.Jmp(bad)
	a.Mark(have)
	b.put(lS, x64.RAX)

	b.get(x64.RCX, lS)
	b.leaCell(x64.RDX, "netAddr")
	a.MovImm(x64.R8, sockAddrSize)
	b.impCallFrom(ws2, "bind")
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, bound)
	b.impCallFrom(ws2, "WSAGetLastError") // whether the port is in use or the machine forbids binding is told apart by the number
	b.put(lErr, x64.RAX)
	a.Jmp(bad)
	a.Mark(bound)
	b.get(x64.RCX, lS)
	a.MovImm(x64.RDX, listenBacklog)
	b.impCallFrom(ws2, "listen")
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, ready)
	b.impCallFrom(ws2, "WSAGetLastError")
	b.put(lErr, x64.RAX)
	a.Jmp(bad)
	a.Mark(ready)
	b.addActive("activeSockets", 1)
	b.get(x64.RAX, lS)
	b.epilogue()

	// close the handle created by this routine and throw the number recorded at the failing step
	a.Mark(bad)
	b.get(x64.RCX, lS)
	b.impCallFrom(ws2, "closesocket")
	b.get(x64.RCX, lErr)
	a.Xor(x64.RDX, x64.RDX)
	netThrow(b)

	// port outside 1-65535: no system call here, the number is assigned by this layer (the WSAEINVAL number)
	a.Mark(badPort)
	a.MovImm(x64.RCX, wsaInvalidArg)
	a.Xor(x64.RDX, x64.RDX)
	netThrow(b)
}

// @net_accept (rcx = listener): returns rax = the socket of the connection that just
// arrived. No timeout: this member means "wait for a connection". The peer's address is not
// returned: the language has no "an address" tier yet, and asking who connected is a topic for
// after 1.0.
func netAccept(b *rt) {
	a := b.a
	b.prologue()
	b.put(0, x64.RCX)
	bad := b.label()
	b.get(x64.RCX, 0)
	a.Xor(x64.RDX, x64.RDX)
	a.Xor(x64.R8, x64.R8)
	b.impCallFrom(ws2, "accept")
	a.MovImm(x64.R8, invalidSocket)
	a.Cmp(x64.RAX, x64.R8)
	a.Jcc(x64.E, bad)
	b.addActive("activeSockets", 1)
	b.epilogue()
	a.Mark(bad)
	b.impCallFrom(ws2, "WSAGetLastError")
	a.Mov(x64.RCX, x64.RAX)
	a.Xor(x64.RDX, x64.RDX)
	netThrow(b)
}

// netIO is the shared body of send and recv: the handle, the byte block, how many to move,
// and a fourth parameter for flags (passed 0). A return below 0 means this connection broke and
// takes @net_fail; recv returning 0 means "the peer closed", which is an answer rather than an
// error (separating "closed" from "nothing yet" would need its own rule, and this version does
// not set one).
func netIO(b *rt, fn string) {
	const (
		hS    = 0
		hB    = 1
		hN    = 2
		hBack = 3
	)
	a := b.a
	b.prologue()
	b.put(hS, x64.RCX)
	b.put(hB, x64.RDX)
	bad := b.label()
	b.get(x64.RAX, hB)
	a.MovLoad(x64.RAX, x64.RAX, BytesLen) // move as many bytes as the block's size
	b.put(hN, x64.RAX)
	b.get(x64.RCX, hS)
	b.get(x64.RDX, hB)
	a.AddImm(x64.RDX, BytesBody)
	b.get(x64.R8, hN)
	a.Xor(x64.R9, x64.R9)
	b.impCallFrom(ws2, fn)
	signExt(a) // send/recv return int: without sign extension that -1 reads as "4.2 billion bytes moved"
	b.put(hBack, x64.RAX)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.S, bad)
	b.get(x64.RAX, hBack)
	b.epilogue()
	a.Mark(bad)
	b.impCallFrom(ws2, "WSAGetLastError")
	a.Mov(x64.RCX, x64.RAX)
	a.Xor(x64.RDX, x64.RDX)
	netThrow(b)
}

// @net_send (rcx = socket, rdx = bytes): returns rax = how many bytes were written.
func netSend(b *rt) { netIO(b, "send") }

// @net_send_all (rcx = socket, rdx = bytes): keeps sending until the whole block is out and
// returns rax = the total byte count. One send only promises a part, so the loop subtracts what
// went out and advances the body until nothing is left; any failed send takes @net_fail. An
// empty block sends nothing and returns 0.
func netSendAll(b *rt) {
	const (
		sS   = 0
		sB   = 1
		sLen = 2 // total size of the block, also the byte count returned at the end
		sOff = 3 // bytes already sent; the body pointer advances past them
	)
	a := b.a
	b.prologue()
	b.put(sS, x64.RCX)
	b.put(sB, x64.RDX)
	b.get(x64.RAX, x64.RDX)
	a.MovLoad(x64.RAX, x64.RAX, BytesLen)
	b.put(sLen, x64.RAX)
	a.Xor(x64.RAX, x64.RAX)
	b.put(sOff, x64.RAX)

	top := b.label()
	done := b.label()
	bad := b.label()
	a.Mark(top)
	b.get(x64.RDX, sOff)
	b.get(x64.RCX, sLen)
	a.Cmp(x64.RDX, x64.RCX)
	a.Jcc(x64.AE, done) // everything sent

	// send(handle RCX, body+sent RDX, remaining R8, flags R9=0).
	// the sent byte count is read into R10 at the top of each round (from the callee-saved group); neither branches nor the call change it.
	b.get(x64.R10, sOff)
	b.get(x64.RCX, sS)
	b.get(x64.RDX, sB)
	a.AddImm(x64.RDX, BytesBody)
	a.Add(x64.RDX, x64.R10) // body + sent
	b.get(x64.R8, sB)
	a.MovLoad(x64.R8, x64.R8, BytesLen)
	a.Sub(x64.R8, x64.R10) // remaining = total - sent
	a.Xor(x64.R9, x64.R9)  // flags = 0
	b.impCallFrom(ws2, "send")
	signExt(a)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.S, bad)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, bad) // returns 0 while bytes remain: the peer stopped receiving, treat as an error to avoid an infinite loop
	b.get(x64.RDX, sOff)
	a.Add(x64.RDX, x64.RAX) // sent += bytes sent this round
	b.put(sOff, x64.RDX)
	a.Jmp(top)

	a.Mark(bad)
	b.impCallFrom(ws2, "WSAGetLastError")
	a.Mov(x64.RCX, x64.RAX)
	a.Xor(x64.RDX, x64.RDX)
	netThrow(b)
	a.Mark(done)
	b.get(x64.RAX, sLen)
	b.epilogue()
}

// @net_recv_into (rcx = socket, rdx = bytes, r8 = offset): fills what arrives in place into
// that block and returns rax = how many. Filling in place is one of the reasons that tier exists:
// how much arrives per read is not controllable. The offset counts from the body start (lowering
// passes 0 when omitted); the space left is the size minus the offset. A negative offset or one
// past the end is refused with code 10031: writing before the block header would corrupt the heap,
// and reporting "peer closed" would turn an out-of-range call into a network problem.
func netRecvInto(b *rt) {
	const (
		hS    = 0
		hB    = 1
		hOff  = 2
		hRoom = 3 // number of bytes that can be filled
	)
	a := b.a
	b.prologue()
	b.put(hS, x64.RCX)
	b.put(hB, x64.RDX)
	b.put(hOff, x64.R8)
	bad := b.label()
	badOff := b.label()
	a.Test(x64.R8, x64.R8)
	a.Jcc(x64.S, badOff) // a negative offset would write before the block header, reject as out of bounds
	b.get(x64.RAX, hB)
	a.MovLoad(x64.RAX, x64.RAX, BytesLen) // block size
	b.get(x64.RDX, hOff)
	a.Sub(x64.RAX, x64.RDX) // fillable = size - offset
	a.Test(x64.RAX, x64.RAX)
	fits := b.label()
	a.Jcc(x64.NS, fits) // fillable >= 0: use as is
	a.Jmp(badOff)       // offset beyond the block length: also reject as out of bounds, no longer falsely report connection closed
	a.Mark(fits)
	b.put(hRoom, x64.RAX)
	b.get(x64.RCX, hS)
	b.get(x64.RDX, hB)
	a.AddImm(x64.RDX, BytesBody)
	b.get(x64.R8, hOff)
	a.Add(x64.RDX, x64.R8) // body + offset
	b.get(x64.R8, hRoom)   // the third argument is the length
	a.Xor(x64.R9, x64.R9)  // flags = 0
	b.impCallFrom(ws2, "recv")
	signExt(a)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.S, bad)
	b.epilogue()
	a.Mark(bad)
	b.impCallFrom(ws2, "WSAGetLastError")
	a.Mov(x64.RCX, x64.RAX)
	a.Xor(x64.RDX, x64.RDX)
	netThrow(b)
	a.Mark(badOff)
	b.throwWith(codeIndex, "sIndex")
	b.epilogue()
}

// @net_peer_address (rcx = socket): returns rax = a text object with the peer's dotted-decimal
// address. getpeername fills netAddr with the peer's sockaddr_in, whose address bytes start at
// byte 8. The four bytes are split as unsigned decimals and joined with @str_cat and @int_str -
// the same pair netFail uses for its messages - rather than borrowing a system formatter. A
// closed or unavailable peer takes @net_fail (10105).
func netPeerAddress(b *rt) {
	const (
		pS    = 0
		pBuf  = 1 // handle of the assembled text
		pSeg  = 2 // the piece produced by this @int_str
		pJoin = 3 // result of @str_cat, saved here before @free clobbers rax
	)
	a := b.a
	b.prologue()
	b.put(pS, x64.RCX)

	// getpeername(handle RCX, sockaddr* RDX, socklen_t* R8). The length is written to netLen4;
	// that slot is only used by netConnect and cannot be live on the stack together with this routine, so borrowing is safe.
	b.leaCell(x64.RCX, "netLen4")
	a.MovImmMem(x64.RCX, 0, int32(sockAddrSize)) // int  sockaddr buffer length 16
	b.get(x64.RCX, pS)
	b.leaCell(x64.RDX, "netAddr")
	b.leaCell(x64.R8, "netLen4")
	b.impCallFrom(ws2, "getpeername")
	a.Test(x64.RAX, x64.RAX)
	bad := b.label()
	a.Jcc(x64.S, bad)

	// take four unsigned bytes from netAddr+4 and assemble a.b.c.d.
	// segment 0 starts directly with the @int_str result; the next three first splice sNetDot and then the number.
	// @int_str(rcx=integer) -> rax=text; @str_cat(rcx=left, rdx=right) -> rax=new text,
	// and the old left part is immediately @free'd (static pool entries have size 0, so free is a no-op, same cleanup).
	// cat appends a block to the text already held: the new block is stored in pSeg first (@free clobbers rax, so it cannot stay in a register),
	// then the old left part is freed. The static pool entries have size 0, so @free is a no-op and the same tail works.
	cat := func(piece func()) {
		b.get(x64.RCX, pBuf)
		piece()
		b.call("@str_cat")
		b.put(pJoin, x64.RAX)
		b.get(x64.RCX, pBuf)
		b.call("@free")
		b.get(x64.RAX, pJoin)
		b.put(pBuf, x64.RAX)
	}
	for i := int32(0); i < 4; i++ {
		b.leaCell(x64.RSI, "netAddr")
		a.MovZX8(x64.RCX, x64.RSI, 4+i) // take segment i unsigned
		b.call("@int_str")
		b.put(pSeg, x64.RAX) // text of this segment: kept across the two cat calls
		if i == 0 {
			b.put(pBuf, x64.RAX)
			continue
		}
		cat(func() { b.leaCell(x64.RDX, "sNetDot") })
		cat(func() { b.get(x64.RDX, pSeg) })
	}
	b.get(x64.RAX, pBuf)
	b.epilogue()
	a.Mark(bad)
	b.impCallFrom(ws2, "WSAGetLastError")
	a.Mov(x64.RCX, x64.RAX)
	a.Xor(x64.RDX, x64.RDX)
	netThrow(b)
}

// @net_close (rcx = handle): calls closesocket once. 0 means "no handle in hand" (that is
// what is emitted where a name is voided, and the slot may hold 0) and does nothing. The
// early-close path (`s.close()`) has lowering zero the slot after emitting this code, so one
// handle can never be closed twice.
func netClose(b *rt) {
	a := b.a
	b.prologue()
	b.put(0, x64.RCX)
	done := b.label()
	a.Test(x64.RCX, x64.RCX)
	a.Jcc(x64.E, done)
	b.impCallFrom(ws2, "closesocket")
	b.addActive("activeSockets", -1)
	a.Mark(done)
	b.epilogue()
}
