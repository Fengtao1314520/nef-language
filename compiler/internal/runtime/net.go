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
//
// en: netCodeOf is the error-number table: rcx in = the system number, rax out = the code in
// the 10100 band, rdx = the address of the message sentence, r8 = 1 meaning this one splices
// "that name" into the middle of the sentence (only the unresolvable-address case does). This
// table and the site's tools/ code table are the same document, so a change here must be made
// in the other one as well. The two systems each get a run of rows: winsock's nineteen are
// what the net group meets (numbers asked of WSAGetLastError), winhttp's eight are what the
// http group meets (asked of GetLastError); the two bands' codes do not overlap, so one table
// walks both. Nothing matching falls back to 10100: no new code is invented, but the system's
// number is carried in the message.
func netCodeOf(b *rt) {
	a := b.a
	type row struct {
		n    int64
		code int64
		msg  string
		tail int64
	}
	rows := []row{
		// winsock（ws2_32.dll）那一段。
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
		// winhttp（winhttp.dll）段：12000 起的那一串，这里折算八行。
		// 未折算的（家族不支持 12006、内存不足 12001 那一类）落到默认码 10100 上，
		// 消息里照样带系统原号码——本组自身只产生 12005 与 GetLastError 返回的号码。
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
	// 一路比下来都没中：走默认那一句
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

// netThrow 是各处失败共同的收尾：rcx＝系统号码、rdx＝要拼进句子的文本（无则 0），
// 调用 @net_fail 后不返回任何值。写成一行是因为该收尾在 connect 路径上会出现多次。
//
// en: netThrow is the shared tail of every failure: rcx = the system number, rdx = the text to
// splice into the sentence (0 for none); it calls @net_fail and nothing comes back. It is one
// line because this code is reached several times along the connect path.
func netThrow(b *rt) {
	b.call("@net_fail")
}

// @net_fail(rcx=系统号码（0＝没有系统号码，只有那一句）, rdx=要拼进句子的文本，没有就传 0)：
// 拼出那句话、@throw，从不返回。
//
// 消息的形状是「那一句 ＋（系统的号码 N）」，10103 那一条是「解析不到 那个名字 这个地址（系统的号码 N）」。
// 拼串只用 @str_cat 与 @int_str：每拼一次构造新的一块、不改动两侧，所以旧的左半随即 @free。
// 静态池那几条块头上尺寸是 0，@free 走到即空操作，因此"左半是写死的那一句"与
// "左半是刚拼出来的一块"走同一条收尾，不必分两种情况。
//
// en: @net_fail (rcx = system number, 0 meaning "no number, just the sentence", rdx = text to
// splice in, else 0): assembles the sentence, calls @throw, and never returns. The message
// shape is "the sentence + (system number N)", and 10103 reads "cannot resolve that name as an
// address (system number N)". Assembly uses only @str_cat and @int_str: each join builds a new
// block and leaves both sides alone, so the older left half is @free'd immediately. Entries in
// the static pool carry size 0 in their header, making @free a no-op there, so "the left half
// is a hardcoded sentence" and "the left half is a freshly joined block" take the same tail
// with no special case.
func netFail(b *rt) {
	const (
		fN    = 0 // 系统号码
		fMid  = 1 // 拼在句中的文本（可为空）；拼接号码的几步借用它存放"号码写成的文本"
		fCode = 2 // 段号
		fTail = 3 // 是否拼入那个文本
		fText = 4 // 已拼接的部分
		fPart = 5 // 本次新拼出的块
	)
	a := b.a
	b.prologue()
	b.put(fN, x64.RCX)
	b.put(fMid, x64.RDX)

	b.get(x64.RCX, fN)
	netCodeOf(b) // rax=段号, rdx=那一句, r8=要不要夹
	b.put(fCode, x64.RAX)
	b.put(fTail, x64.R8)
	b.put(fText, x64.RDX)

	// 已拼部分 ＋ piece → 换成新拼的那一块，旧的当场释放。
	// 静态池那几条（「解析不到 」、两个括号）块头上尺寸是 0，@free 走到即空操作，
	// 所以"手里是写死的那一句"与"手里是刚拼出来的一块"走同一条收尾。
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

	// 「解析不到 <名字> 这个地址」：只有该条把名字拼在句子中间
	skipParse := b.label()
	b.get(x64.RAX, fTail)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, skipParse)
	b.get(x64.RAX, fMid)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, skipParse) // 名字为空：句子按原样使用，不拼接空文本
	cat(func() { b.get(x64.RDX, fMid) })
	cat(from("sNetParseTail"))
	a.Mark(skipParse)

	// 「（系统的号码 N）」：号码为 0 就不追加任何内容（0＝该处不是系统返回的号码）
	noNum := b.label()
	b.get(x64.RCX, fN)
	a.Test(x64.RCX, x64.RCX)
	a.Jcc(x64.E, noNum)
	cat(from("sNetNum"))
	b.get(x64.RCX, fN)
	b.call("@int_str")
	b.put(fMid, x64.RAX)
	cat(func() { b.get(x64.RDX, fMid) })
	b.get(x64.RCX, fMid) // 数字串由 @int_str 新建，拼进句子后即释放
	b.call("@free")
	cat(from("sNetClose"))
	a.Mark(noNum)

	b.get(x64.RCX, fCode)
	b.get(x64.RDX, fText)
	b.call("@throw")
	b.epilogue()
}

// portInto 把帧槽 `slot` 里的端口号写入 `dst` 所指地址的第 2、3 个字节——
// `sockaddr_in` 与 `sockaddr_in6` 的端口都在那个位置（v6 的头两字节是家族与长度，端口紧随其后）。
//
// 网络字节顺序是**大端**：高字节位于低地址。本机是小端，所以不能把该数值原样写入，
// 须先拆成两个字节按逆序摆放（等价于一次 htons）。
//
// en: portInto places the port number from frame slot `slot` into bytes 2 and 3 of the address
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

// signExt 把 rax 低 32 位的 int 扩展成 64 位带符号的数。
//
// winsock 返回 int 的那几条（send／recv／select／bind／…）只用得到低 32 位，高 32 位按约定为 0：
// −1 不扩展就成了 4,294,967,295，而 `test` 检查的是第 63 位——"失败"会被读成"正常"，
// 打印出来的结果是 `4294967295`，错误号一个也不报。左移 32 再算术右移 32，
// 就是把符号位扩展到高 32 位。
//
// en: signExt spreads the low 32-bit int in rax into a signed 64-bit value. The winsock
// routines that return int (send/recv/select/bind/...) only use the low 32 bits and leave the
// high half zero by convention: an unspread -1 becomes 4,294,967,295, and since `test` looks at
// bit 63, "something went wrong" is read as "nothing wrong", the printed answer is 4294967295
// and no error code is reported. Shifting left 32 and arithmetically right 32 moves the sign
// bit up.
func signExt(a *x64.Asm) {
	a.ShlImm(x64.RAX, 32)
	a.SarImm(x64.RAX, 32)
}

// @net_connect(rcx=地址文本（名字与 IP 的写法都接受）, rdx=端口, r8=超时毫秒（0＝不设）)：
// 返回 rax=套接字句柄。
//
// `getaddrinfo` 只有四个参数、不接受超时，所以那个毫秒数只覆盖连接与收发，
// 解析耗时由系统的解析器决定——这一点要写进面向用户的文档，避免误以为超时管三个阶段。
//
// 结果表逐条目尝试：每个条目按其自身家族创建套接字、写入端口、连接一次；失败就关闭
// 该套接字、记录系统号码、移到表的下一个条目。整张表走完才报错：本版不会只试第一个
// 条目就报"连不上"。
//
// 端口写入地址的第 2、3 个字节（v4 与 v6 位置相同），按网络字节序逆序写入：见 `portInto`。
//
// en: @net_connect (rcx = address text, accepting both a name and an IP, rdx = port, r8 =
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
		cCur  = 3 // 当前走到结果表的哪一个条目
		cS    = 4 // 本候选的句柄
		cAddr = 5
		cLen  = 6
		cLast = 7 // 一路试下来最后记录的系统号码
		cErr  = 8
	)
	a := b.a
	b.prologue()
	b.put(cHost, x64.RCX)
	b.put(cPort, x64.RDX)
	b.put(cMs, x64.R8)

	badPort := b.label()  // 端口不在 1～65535，或地址文本为空／超出缓冲
	noParse := b.label()  // 该名字解析失败
	top := b.label()      // 表的下一个条目
	advance := b.label()  // 本条目失败：关闭句柄、移到下一个条目
	none := b.label()     // 整张表走完
	good := b.label()     // 连接成功
	blocking := b.label() // 未设超时：阻塞连接一次
	would := b.label()    // 非阻塞分支：仍在连接
	gotReady := b.label() // select 报告可写
	timedOut := b.label() // select 报告超时
	selErr := b.label()   // select 调用失败

	// 端口先在本层校验，无需调用系统
	b.get(x64.RAX, cPort)
	a.CmpImm(x64.RAX, 0)
	a.Jcc(x64.LE, badPort)
	a.CmpImm(x64.RAX, 65535)
	a.Jcc(x64.A, badPort)

	// 地址文本转成宽字符：为空与超出容量都算"这个地址不行"（尚未调用解析器）
	b.leaCell(x64.RDX, "wPath")
	b.get(x64.RCX, cHost)
	b.call("@to_wide")
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, badPort)

	// 提示：家族不限、流式、TCP。那 48 个字节里本组只填头 16 个（四个 int），
	// 后面 addrlen／canonname／addr／next 一律留 0——这个位置从状态块里来，开局就是 0，
	// 而本组只写前面那四个位置，系统读它但不写它。
	// 两次各写 8 个字节，窗口不重叠，免得后一笔覆盖前一笔刚写入的那个 int。
	b.leaCell(x64.RDI, "netHints")
	a.MovImmMem(x64.RDI, 0, 0) // ai_flags 与 ai_family：都不限（AF_UNSPEC 就是 0）
	a.MovImm(x64.RAX, int64(ipProtoTCP)<<32|sockStream)
	a.MovStore(x64.RDI, 8, x64.RAX) // ai_socktype 与 ai_protocol
	b.leaCell(x64.RCX, "wPath")
	a.Xor(x64.RDX, x64.RDX)
	b.leaCell(x64.R8, "netHints")
	b.leaCell(x64.R9, "netRes")
	b.impCallFrom(ws2, "GetAddrInfoW")
	// `getaddrinfo` 把结果直接放在返回值里（不走 WSAGetLastError）：0 才是成功。
	// 那一句「解析不到 <名字> 这个地址」只在 11001／11004／11010 三个号码上说，
	// 其余号码落到默认码 10100 上，系统原号码一律带进消息。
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

	// 在该条目创建套接字之前 cS 必须为 0：`advance` 步骤无条件先关闭，
	// 关闭 0 是空操作（见 @net_close 开头的说明），不会把上一个条目的句柄关闭第二次。
	a.Xor(x64.RCX, x64.RCX)
	b.put(cS, x64.RCX)

	// socket(该条目自身的家族, 该条目自身的类型, 该条目自身的协议)
	b.get(x64.RSI, cCur)
	a.MovZX32(x64.RCX, x64.RSI, aiFamilyOff)
	a.MovZX32(x64.RDX, x64.RSI, aiTypeOff)
	a.MovZX32(x64.R8, x64.RSI, aiProtoOff)
	b.impCallFrom(ws2, "socket")
	a.MovImm(x64.R8, invalidSocket)
	a.Cmp(x64.RAX, x64.R8)
	haveSock := b.label()
	a.Jcc(x64.NE, haveSock)
	b.impCallFrom(ws2, "WSAGetLastError") // 创建失败：记录号码，本条目作废
	b.put(cLast, x64.RAX)
	a.Jmp(advance)
	a.Mark(haveSock)
	b.put(cS, x64.RAX)

	// 本条目要连接的目标：地址、长度，并写入端口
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

	// 设置了超时：先置非阻塞，连接一次，未连上再判断是否仍在连接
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
	b.put(cLast, x64.RCX) // 先记录当前返回的号码：若之后走到"整张表走完"，依据的就是它
	a.MovImm(x64.RDX, wsaWouldblock)
	a.Cmp(x64.RCX, x64.RDX)
	a.Jcc(x64.NE, advance) // 不是"仍在连接"：本条目作废，移到下一个条目

	// 仍在连接：select 只监视"该句柄是否可写"，时限就是那个毫秒数
	a.Mark(would)
	b.get(x64.RAX, cMs)
	a.MovImm(x64.RCX, 1000)
	a.Xor(x64.RDX, x64.RDX)
	a.Div1(x64.RCX) // rax＝秒，rdx＝剩余的毫秒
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
	signExt(a) // int 扩展成 64 位后才能区分"可写"／"超时"／"select 调用失败"
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.G, gotReady)
	a.Jcc(x64.E, timedOut) // 超时
	a.Jmp(selErr)          // 负数：select 调用失败

	// 超时：这就是超时（10102 那一句），不必再尝试其他家族。
	// 解析器的结果链是系统分配的，抛出前也要还；正常路径在 :609 与 :630 都还了。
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
	// 可写不等于连接成功：SO_ERROR 中的值才是该连接的结果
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
	b.impCallFrom(ws2, "WSAGetLastError") // 查询本身失败：该号码就是本条目的结果
	b.put(cLast, x64.RAX)
	a.Jmp(advance)
	a.Mark(asked)
	// 查询成功：返回的整数（0＝已连接）才是该连接的实际结果
	b.leaCell(x64.RAX, "netOpt")
	a.MovLoad(x64.RAX, x64.RAX, 0)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, good)
	b.put(cLast, x64.RAX) // 非零：它说明连接失败的原因，记录后移到下一个条目
	a.Jmp(advance)

	// 未设超时：阻塞连接一次，成功即走收尾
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

	// 连接成功：恢复阻塞模式（select 分支曾将其关闭），再设置收发两个超时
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
	b.get(x64.RAX, cS)
	b.epilogue()

	// 本候选失败：号码已记入 cLast（每个失败点各自写入），
	// 这里只关闭句柄、把游标前进一个条目、回到表顶——closesocket 调用之后再问 WSAGetLastError 就得不到原因了。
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

	// 表走完：以最后一个记录的号码为准（一个条目都没试过时为 0，走默认那一句）
	a.Mark(none)
	b.leaCell(x64.RAX, "netRes")
	a.MovLoad(x64.RCX, x64.RAX, 0)
	b.impCallFrom(ws2, "FreeAddrInfoW")
	b.get(x64.RCX, cLast)
	a.Xor(x64.RDX, x64.RDX)
	netThrow(b)

	// select 失败：其号码即结果。同样要把解析器的结果链还回去。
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

	// 解析步骤的结果就是那个号码（上面已存入 cLast）；把名字拼进句子的处理交给 netFail
	a.Mark(noParse)
	b.get(x64.RCX, cLast)
	b.get(x64.RDX, cHost)
	netThrow(b)
}

// @net_listen(rcx=端口, rdx=地址文本或 0)：返回 rax=监听句柄。
//
// 地址是 IPv4 点分十进制；0 表示省掉，绑定 0.0.0.0（INADDR_ANY，接收本机所有网卡的连接）。
// 文本经 @to_wide 变成宽字符，再用 InetPtonW 写进 sockaddr_in 的地址四字节；解析不了（不是
// 合法 IPv4）算地址不合法，与端口越界同一条 WSAEINVAL，折算到 10104。
// backlog 取 SOMAXCONN，队列长度由系统决定。不设置 SO_REUSEADDR：端口被占用时必须能报出来
// （系统号码 10048 折算到 10104）。
//
// en: @net_listen (rcx = port, rdx = address text or 0): returns rax = the listener handle.
// The address is IPv4 dotted-decimal; 0 means it was omitted and binds 0.0.0.0 (INADDR_ANY).
// The text goes through @to_wide then InetPtonW into the four address bytes of sockaddr_in; a
// bad address counts as invalid together with a bad port (WSAEINVAL, folded to 10104).
// The backlog is SOMAXCONN. SO_REUSEADDR is not set: a port already taken must be reportable.
func netListen(b *rt) {
	const (
		lPort = 0
		lAddr = 1
		lS    = 2
		lErr  = 3 // 失败步骤的号码：关闭句柄前先记录，closesocket 会覆盖"上一个错误"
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
	b.put(lS, x64.RCX) // 句柄尚未创建时跳到 bad 也不会误关其他资源（关闭 0 是空操作）

	b.get(x64.RAX, lPort)
	a.CmpImm(x64.RAX, 0)
	a.Jcc(x64.LE, badPort)
	a.CmpImm(x64.RAX, 65535)
	a.Jcc(x64.A, badPort)

	// 地址：0（省略）时 netAddr 的地址四字节留 0；否则 InetPtonW 解析点分十进制。
	// sockaddr_in 在 netAddr 那个位置里，第 4～7 字节是地址（0～1 家族、2～3 端口）。
	b.leaCell(x64.RDI, "netAddr")
	a.MovImmMem(x64.RDI, 0, afInet) // 低两字节是家族，2～7 一并清 0（端口与地址的前一段）
	a.MovImmMem(x64.RDI, 4, 0)      // sin_addr 四字节与后面的填充：默认 0.0.0.0
	b.get(x64.RCX, lAddr)
	a.Test(x64.RCX, x64.RCX)
	parsed := b.label()
	a.Jcc(x64.E, parsed) // 省略了地址：保持全 0
	b.leaCell(x64.RDX, "wPath")
	b.call("@to_wide")
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, badPort) // 文本转不开：地址不合法
	a.MovImm(x64.RCX, afInet)
	b.leaCell(x64.RDX, "wPath")
	b.leaCell(x64.R8, "netAddr")
	a.AddImm(x64.R8, 4) // 写进 sockaddr_in 的 sin_addr（第 4 字节起）
	b.impCallFrom(ws2, "InetPtonW")
	a.CmpImm(x64.RAX, 1)
	a.Jcc(x64.NE, badPort) // 不是合法的 IPv4
	a.Mark(parsed)
	// 上面两次调用洗掉了 RDI，写端口之前重新取 netAddr 的地址。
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
	b.impCallFrom(ws2, "WSAGetLastError") // 端口被占用还是本机禁止绑定，由号码区分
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
	b.get(x64.RAX, lS)
	b.epilogue()

	// 关闭本例程创建的句柄，然后把失败步骤记录的号码抛出
	a.Mark(bad)
	b.get(x64.RCX, lS)
	b.impCallFrom(ws2, "closesocket")
	b.get(x64.RCX, lErr)
	a.Xor(x64.RDX, x64.RDX)
	netThrow(b)

	// 端口不在 1～65535：此处未经系统调用，号码由本层给定（WSAEINVAL 那个号码）
	a.Mark(badPort)
	a.MovImm(x64.RCX, wsaInvalidArg)
	a.Xor(x64.RDX, x64.RDX)
	netThrow(b)
}

// @net_accept(rcx=监听句柄)：返回 rax=新进入那一条连接的套接字。
//
// 不带超时：该成员的定义就是"等待一个连接"。不返回对端地址：语言里还没有
// "一个地址"这一档，查询是谁连进来是 `1.0` 之后再谈的一条。
//
// en: @net_accept (rcx = listener): returns rax = the socket of the connection that just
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
	b.epilogue()
	a.Mark(bad)
	b.impCallFrom(ws2, "WSAGetLastError")
	a.Mov(x64.RCX, x64.RAX)
	a.Xor(x64.RDX, x64.RDX)
	netThrow(b)
}

// netIO 是 send 与 recv 共用的部分：句柄、字节块、要搬运的个数，第四个参数是标志（传 0）。
//
// 返回值小于 0 表示该连接出了问题，走 @net_fail；recv 返回 0 是"对端已关闭"，
// 那是结果不是错误（要区分"已关闭"与"暂无数据"需要另行定义一条规则，本版不定义）。
//
// en: netIO is the shared body of send and recv: the handle, the byte block, how many to move,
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
	a.MovLoad(x64.RAX, x64.RAX, BytesLen) // 块有多大就搬运多少个
	b.put(hN, x64.RAX)
	b.get(x64.RCX, hS)
	b.get(x64.RDX, hB)
	a.AddImm(x64.RDX, BytesBody)
	b.get(x64.R8, hN)
	a.Xor(x64.R9, x64.R9)
	b.impCallFrom(ws2, fn)
	signExt(a) // send／recv 返回 int：那个 −1 不扩展就成了"搬运了 42 亿个字节"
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

// @net_send(rcx=套接字, rdx=bytes)：返回 rax=写出去的字节数。
//
// en: @net_send (rcx = socket, rdx = bytes): returns rax = how many bytes were written.
func netSend(b *rt) { netIO(b, "send") }

// @net_send_all(rcx=套接字, rdx=bytes)：一直补发到整块都发出去，返回 rax=字节总数。
//
// send 一次只保证发走一部分，剩下要接着发：循环里每次把已经发出去的字节数从总量里扣掉、
// 正文指针往前挪，直到为 0。返回的是那一块的大小（全部发完），中途任一次 send 报错走
// @net_fail。块大小为 0 时一次也不发，直接返回 0。
//
// en: @net_send_all (rcx = socket, rdx = bytes): keeps sending until the whole block is out and
// returns rax = the total byte count. One send only promises a part, so the loop subtracts what
// went out and advances the body until nothing is left; any failed send takes @net_fail. An
// empty block sends nothing and returns 0.
func netSendAll(b *rt) {
	const (
		sS   = 0
		sB   = 1
		sLen = 2 // 整块的大小，也是最后返回的字节总数
		sOff = 3 // 已经发出去的字节数，正文指针从它往前挪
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
	a.Jcc(x64.AE, done) // 全发完了

	// send(句柄 RCX, 正文+已发 RDX, 还剩多少 R8, 标志 R9=0)。
	// 已发字节数在这一轮开头读到 R10（被调方保存的那一组），分支与调用都不改它。
	b.get(x64.R10, sOff)
	b.get(x64.RCX, sS)
	b.get(x64.RDX, sB)
	a.AddImm(x64.RDX, BytesBody)
	a.Add(x64.RDX, x64.R10) // 正文 + 已发
	b.get(x64.R8, sB)
	a.MovLoad(x64.R8, x64.R8, BytesLen)
	a.Sub(x64.R8, x64.R10) // 余量 = 总量 - 已发
	a.Xor(x64.R9, x64.R9)  // flags = 0
	b.impCallFrom(ws2, "send")
	signExt(a)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.S, bad)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, bad) // 返回 0 而还有余量：对方不再收，按出错处理，免得死循环
	b.get(x64.RDX, sOff)
	a.Add(x64.RDX, x64.RAX) // 已发 += 本次发出去的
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

// @net_recv_into(rcx=套接字, rdx=bytes, r8=偏移)：把收到的字节就地填入该块，返回 rax=个数。
//
// 就地填充是该档存在的理由之一：单次接收的字节数不可控，
// 每收一片都要重建一个八倍大的容器就没法用。偏移是从块正文起点算起的位置，省掉时降级侧传 0；
// 可填的个数是块大小减偏移；偏移是负数或超出块大小时按 10031 号下标越界拒绝。
// 写进块头之前会破坏堆，而报"对方已关闭"会把越界说成网络问题，两者都不能悄悄过去。
//
// en: @net_recv_into (rcx = socket, rdx = bytes, r8 = offset): fills what arrives in place into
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
		hRoom = 3 // 可填的字节数
	)
	a := b.a
	b.prologue()
	b.put(hS, x64.RCX)
	b.put(hB, x64.RDX)
	b.put(hOff, x64.R8)
	bad := b.label()
	badOff := b.label()
	a.Test(x64.R8, x64.R8)
	a.Jcc(x64.S, badOff) // 负偏移会写到块头之前，按越界拒绝
	b.get(x64.RAX, hB)
	a.MovLoad(x64.RAX, x64.RAX, BytesLen) // 块大小
	b.get(x64.RDX, hOff)
	a.Sub(x64.RAX, x64.RDX) // 可填 = 大小 - 偏移
	a.Test(x64.RAX, x64.RAX)
	fits := b.label()
	a.Jcc(x64.NS, fits) // 可填 ≥ 0：照用
	a.Jmp(badOff)       // 偏移超过块长：也按越界拒绝，不再谎报连接关闭
	a.Mark(fits)
	b.put(hRoom, x64.RAX)
	b.get(x64.RCX, hS)
	b.get(x64.RDX, hB)
	a.AddImm(x64.RDX, BytesBody)
	b.get(x64.R8, hOff)
	a.Add(x64.RDX, x64.R8) // 正文 + 偏移
	b.get(x64.R8, hRoom)   // 第三个参数才是长度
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

// @net_peer_address(rcx=套接字)：返回 rax=对端地址文本（点分十进制）的对象句柄。
//
// getpeername 把对端的 sockaddr_in 填进 netAddr，地址四字节在第 4 字节起。把四段按无符号
// 十进制拆开，用 @str_cat 与 @int_str 拼成 "a.b.c.d"——与 netFail 拼消息同一套，只读那四段，
// 不借系统的地址格式化例程。对方已关闭或拿不到时走 @net_fail（10105）。
//
// en: @net_peer_address (rcx = socket): returns rax = a text object with the peer's dotted-decimal
// address. getpeername fills netAddr with the peer's sockaddr_in, whose address bytes start at
// byte 8. The four bytes are split as unsigned decimals and joined with @str_cat and @int_str -
// the same pair netFail uses for its messages - rather than borrowing a system formatter. A
// closed or unavailable peer takes @net_fail (10105).
func netPeerAddress(b *rt) {
	const (
		pS    = 0
		pBuf  = 1 // 已拼好的文本句柄
		pSeg  = 2 // 本次 @int_str 拼出的那一段
		pJoin = 3 // @str_cat 的结果，@free 洗掉 rax 之前先存在这里
	)
	a := b.a
	b.prologue()
	b.put(pS, x64.RCX)

	// getpeername(句柄 RCX, sockaddr* RDX, socklen_t* R8)。长度写在 netLen4，
	// 那个位置只被 netConnect 用，与本例程不会同时在栈上，借用无妨。
	b.leaCell(x64.RCX, "netLen4")
	a.MovImmMem(x64.RCX, 0, int32(sockAddrSize)) // int  sockaddr 缓冲长度 16
	b.get(x64.RCX, pS)
	b.leaCell(x64.RDX, "netAddr")
	b.leaCell(x64.R8, "netLen4")
	b.impCallFrom(ws2, "getpeername")
	a.Test(x64.RAX, x64.RAX)
	bad := b.label()
	a.Jcc(x64.S, bad)

	// 从 netAddr+4 起取四个无符号字节，拼成 a.b.c.d。
	// 第 0 段直接以 @int_str 的结果起头；后面三段先拼 sNetDot 再拼数字。
	// @int_str(rcx=整数) → rax=文本；@str_cat(rcx=左, rdx=右) → rax=新文本，
	// 旧左半随即 @free（静态池那一段的尺寸是 0，free 是空操作，同一条收尾）。
	// cat 把已有的文本接上一块：新块先存进 pSeg（@free 会洗掉 rax，不能留在寄存器里），
	// 再把旧左半释放。静态池那几段的尺寸是 0，@free 是空操作，同一条收尾即可。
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
		a.MovZX8(x64.RCX, x64.RSI, 4+i) // 无符号取第 i 段
		b.call("@int_str")
		b.put(pSeg, x64.RAX) // 本段的文本：跨过 cat 的两次调用留住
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

// @net_close(rcx=句柄)：调用一次 closesocket。
//
// 0 表示"手上没有句柄"（名字作废处发出的就是这一号，槽里可能存着 0），不做处理。
// 提前关闭那条路（`s.close()`）由降级侧在发出这一号之后把槽抹成 0，所以同一句柄不会被关两次。
//
// en: @net_close (rcx = handle): calls closesocket once. 0 means "no handle in hand" (that is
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
	a.Mark(done)
	b.epilogue()
}
