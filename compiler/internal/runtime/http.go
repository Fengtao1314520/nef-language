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

// http.go implements the runtime entries of the `http` group: an HTTP client. This layer
// neither builds a request line nor counts framing: all of it is handed to the system's
// `winhttp.dll`. TLS, redirects and certificates would take until after 1.0 to do oneself, and
// those three are exactly what a copy-and-run script needs. winhttp is synchronous, which fits
// the no-threads design; WinHttpSetTimeouts takes the same millisecond figure for all four
// phases (resolve, connect, send, receive), one phase more than net.connect's - that side's
// getaddrinfo accepts no timeout, this one does. One request is split into five routines,
// arranged in a fixed order by the lowering side (httpAction in internal/lower/lower.go):
// @http_begin(url, block to send or 0, timeout ms) cracks the URL, opens the session, sets
// timeouts, connects, opens the request, sends and receives the response; @http_status(that
// Response) writes the status code into the first slot; @http_headers(that Response) splits the
// raw header block into a list<string> in the second slot; @http_body(that Response) reads a
// chunk per round, builds a bytes block and writes it into the third slot; @http_close() closes
// the three handles. Why this split: one request calls the system nine times and additionally
// splits headers and loops the body - stuffed into one routine that needs twenty-plus frame
// slots, every register reloaded after each call, and one mistake overwrites somebody else's
// memory. Split, each part lives only in its own few slots; the handles and URL live in static
// slots (no threads, so exactly one thing runs at a time - the same reasoning as wPath/aBuf).
// Five parts also puts ownership straight: all three values are written directly into the block
// by the runtime, so the lowering side registers no intermediate, and at the end of the
// sentence the block itself is what the shape-table recursion dismantles. Error answers reuse
// net's six codes (10100-10105): winhttp's number comes from GetLastError and its conversion
// table joins winsock's twenty rows in netCodeOf, with the message always carrying the
// system's original number. Register discipline is net.go's rule: after every call assume
// rax/rcx/rdx/r8-r11 were clobbered and keep anything worth having in frame slots.
package runtime

import "neflang.org/nf/internal/x64"

// winhttp's constants are written as Microsoft's published values; no header file is
// imported.
const (
	portHTTP  = 80  // default port used by http when the URL omits the port
	portHTTPS = 443 // same, for https

	accessDefaultProxy = 0          // use the machine's WinHTTP proxy settings, do not configure one
	flagSecure         = 0x00800000 // WinHttpOpenRequest: this request goes over TLS
	crByte             = 13         // the line separator in the header area is CR followed by LF

	queryStatusCode     = 0x13       // WINHTTP_QUERY_STATUS_CODE
	queryFlagNumber     = 0x20000000 // the return value is a number, not the three characters "200"
	queryRawHeadersCRLF = 0x16       // the whole raw header block, lines separated by CRLF

	// winhttp error numbers (ERROR_WINHTTP_* in winhttp.h). The first three are produced by
	// this group's own code; the rest appear only in net.go's conversion table - they are
	// numbers the system may return. Unconverted ones fall to the default code 10100: no new
	// code is added, but the system's original number is always carried in the message.
	errHttpTimeout       = 12002 // timed out waiting for a response
	errHttpInternal      = 12004 // winhttp internal error
	errHttpInvalidU      = 12005 // the URL cannot be parsed (no host, illegal port, or buffer overflow all map here)
	errHttpNoName        = 12007 // host name resolution failed
	errHttpCannotConnect = 12029 // cannot establish a connection
	errHttpBadResponse   = 12030 // the server response is malformed
	errHttpConnError     = 12031 // this connection has been dropped
	errHttpSecure        = 12175 // TLS and certificate negotiation failed

	httpHostCap = 256  // host name buffer: wide character count (including the trailing 0)
	httpPathCap = 2048 // path buffer: same (the query string sits at the end of the path and is taken along)
	httpChunk   = 4096 // maximum bytes read by a single WinHttpReadData call
	httpFirst   = 8192 // initial bin for the body accumulation buffer
	// The header area, once converted to UTF-8, is written into this thread's aBuf (the body side uses lineCap = 65536 bytes).
	// One code point takes at most three bytes, so at most 65536/3 wide characters are converted - headers longer than that are truncated to the first part.
	httpHdrChars = 21845

	// The three switches - automatic decompression, ignoring certificate errors, no redirect following - plus one action for appending a header. Values taken from the Windows SDK's winhttp.h
	// (consistent between 10.0.10240.0 and 10.0.14393.0); the weak-signature one is not in that header,
	// its value comes from mingw-w64's wininet.h:597; it matches the five names Microsoft lists
	// under WINHTTP_OPTION_SECURITY_FLAGS.
	optSecurityFlags  = 31         // WINHTTP_OPTION_SECURITY_FLAGS
	optRedirectPolicy = 88         // WINHTTP_OPTION_REDIRECT_POLICY
	optDecompression  = 118        // WINHTTP_OPTION_DECOMPRESSION (since Windows 8.1)
	redirectNever     = 0          // WINHTTP_OPTION_REDIRECT_POLICY_NEVER
	decompressGzip    = 1          // WINHTTP_DECOMPRESSION_FLAG_GZIP: deflate is off, see @http_inflate
	addReqAdd         = 0x20000000 // WINHTTP_ADDREQ_FLAG_ADD
	// Five SECURITY_FLAG_IGNORE_* values ORed together: unknown CA 0x100, wrong usage 0x200,
	// wrong name 0x1000, expired 0x2000, weak signature 0x10000.
	ignoreCertAll = 0x13300

	// Five codes assigned by this layer (not passed through netCodeOf's system-number table).
	codeHttpOverBody = 10106 // response body exceeds the given limit
	codeHttpNegLimit = 10107 // given limit is negative
	codeHttpBadVerb  = 10108 // method is not one of the seven words
	codeHttpBadHdr   = 10109 // a header line is not name: value
	codeHttpBadZip   = 10113 // deflate response cannot be decompressed (10110-10112 belong to the process section)

	queryContentEncoding = 29 // WINHTTP_QUERY_CONTENT_ENCODING
)

// httpVerbs are the seven methods: the wide-character copy goes to the system and the
// lowercase copy is what the comparison reads (case-insensitively). The data section and the
// comparison share this one table, so the word length has a single source.
var httpVerbs = []struct{ wide, data, upper, lower string }{
	{"httpGet", "httpVerbGet", "GET", "get"},
	{"httpPost", "httpVerbPost", "POST", "post"},
	{"httpPut", "httpVerbPut", "PUT", "put"},
	{"httpDelete", "httpVerbDelete", "DELETE", "delete"},
	{"httpPatch", "httpVerbPatch", "PATCH", "patch"},
	{"httpHead", "httpVerbHead", "HEAD", "head"},
	{"httpOptions", "httpVerbOptions", "OPTIONS", "options"},
}

// httpCredNames are the three credential header names: supplying any one of them turns off
// automatic redirects for that request.
var httpCredNames = []struct{ data, lower string }{
	{"httpNameAuth", "authorization"},
	{"httpNameCookie", "cookie"},
	{"httpNameProxy", "proxy-authorization"},
}

// httpData lays out this group's static data: the User-Agent sent with a request, the seven
// method names (one wide-character copy and one lowercase byte copy for comparison), the three
// credential header names, the DWORDs the three switches need, and the wording of the five
// sentences this layer raises itself. The three handles, the url text, the two buffers and the
// four landing slots live in each thread's state block (see stateCells).
func httpData(put func(name string, bs []byte)) {
	put("httpAgent", []byte{'n', 0, 'e', 0, 'f', 0, 0, 0}) // User-Agent sent with the request
	put("httpDeflateWord", wideText("deflate"))            // the word compared against Content-Encoding
	for _, v := range httpVerbs {
		put(v.wide, wideText(v.upper))
		put(v.data, []byte(v.lower))
	}
	// The three credential names: if any one is given, redirects are not followed automatically for this request.
	for _, v := range httpCredNames {
		put(v.data, []byte(v.lower))
	}
	// Values for the three switches: WinHttpSetOption takes a pointer to a DWORD, four bytes long.
	put("httpSecFlags", []byte{0x00, 0x33, 0x01, 0x00})     // ignoreCertAll, little-endian
	put("httpSecFlagsFour", []byte{0x00, 0x33, 0x00, 0x00}) // drop the weak-signature bit: fall back to this when the system does not recognise it
	put("httpDecomp", []byte{decompressGzip, 0, 0, 0})
	put("httpNoRedirect", []byte{redirectNever, 0, 0, 0})
	// The five error sentences of this layer. Numbers and method names are spliced piece by piece; static pool entries are no-ops for @free,
	// so "holding a fixed sentence" and "holding a freshly assembled block" share one cleanup (same reasoning as netFail).
	put("sHttpLimitNeg", strObject("the response size limit cannot be negative"))
	put("sHttpOver", strObject("response exceeds the size limit (limit "))
	put("sHttpOverMid", strObject(", received "))
	put("sHttpVerb", strObject("method "))
	put("sHttpVerbTail", strObject(" is not supported"))
	put("sHttpHdr", strObject("line "))
	put("sHttpHdrTail", strObject(": expected header as name: value"))
	put("sHttpColon", strObject(": "))
	put("sHttpInflate", strObject("cannot decompress the response body"))
}

// wideText writes an ASCII string as wide characters plus the terminating zero. Method names
// and the User-Agent are ASCII, so one byte paired with one zero is its two-byte form.
func wideText(s string) []byte {
	bs := make([]byte, 0, 2*len(s)+2)
	for i := 0; i < len(s); i++ {
		bs = append(bs, s[i], 0)
	}
	return append(bs, 0, 0)
}

// copyBytes emits a copy: rsi = source, rdi = destination, rdx = byte count. Only rax is
// used as the cursor and rcx as scratch. Eight bytes per batch, then the leftover under eight
// one byte at a time. Running eights first would write up to seven bytes too many, and those
// seven positions are the next block's header - the tail handling is not polish, it is the
// precondition for this routine being usable at all.
func copyBytes(b *rt) {
	a := b.a
	w8, w8done, w1, w1done := b.label(), b.label(), b.label(), b.label()
	a.Xor(x64.RAX, x64.RAX)
	a.Mark(w8)
	a.Mov(x64.RCX, x64.RAX)
	a.AddImm(x64.RCX, 8)
	a.Cmp(x64.RCX, x64.RDX)
	a.Jcc(x64.A, w8done)
	a.MovLoad(x64.RCX, x64.RSI, 0)
	a.MovStore(x64.RDI, 0, x64.RCX)
	a.AddImm(x64.RSI, 8)
	a.AddImm(x64.RDI, 8)
	a.AddImm(x64.RAX, 8)
	a.Jmp(w8)
	a.Mark(w8done)
	a.Mark(w1)
	a.Cmp(x64.RAX, x64.RDX)
	a.Jcc(x64.AE, w1done)
	a.MovLoad8(x64.RCX, x64.RSI, 0)
	a.MovStore8(x64.RDI, 0, x64.RCX)
	a.AddImm(x64.RSI, 1)
	a.AddImm(x64.RDI, 1)
	a.AddImm(x64.RAX, 1)
	a.Jmp(w1)
	a.Mark(w1done)
}

// httpFail is the shared tail of this section: close whatever handles are still open, then
// throw the number sitting in rax. Each of the three is tested against 0 separately, because
// the place that reached this code differs - some paths opened none, others had opened the
// third. After closing, the slot is written back to 0: a static slot holding an already-closed
// handle would make the next request close it twice. The number must be stored in its static
// slot BEFORE closing handles: WinHttpCloseHandle returns a BOOL and clobbers rax - handing rax
// to @net_fail directly threw "1", which reads as if the system said "wrong function", while
// the real 12002/12007 had already been lost in the close step (pinned by TestHttpCodes and
// TestHttpTimeout). Not one frame slot is touched here: this runs in the caller's frame, and
// writing another's slot overwrites live data.
func httpFail(b *rt) {
	a := b.a
	b.leaCell(x64.RDX, "httpErr")
	a.MovStore(x64.RDX, 0, x64.RAX)
	httpCloseHandles(b)
	b.leaCell(x64.RDX, "httpU")
	a.MovLoad(x64.RDX, x64.RDX, 0) // URL text: only the 10103 sentence splices it into the message
	b.leaCell(x64.RCX, "httpErr")
	a.MovLoad(x64.RCX, x64.RCX, 0)
	b.call("@net_fail")
}

// httpCloseHandles emits the three "test each handle against 0, close only a real one"
// blocks. The reply is ignored: whether closing succeeds takes the same tail path either way.
func httpCloseHandles(b *rt) {
	a := b.a
	for _, name := range []string{"httpReq", "httpConn", "httpSess"} {
		skip := b.label()
		b.leaCell(x64.RCX, name)
		a.MovLoad(x64.RCX, x64.RCX, 0)
		a.Test(x64.RCX, x64.RCX)
		a.Jcc(x64.E, skip)
		b.impCallFrom(winhttp, "WinHttpCloseHandle")
		b.leaCell(x64.RDX, name)
		a.Xor(x64.RCX, x64.RCX)
		a.MovStore(x64.RDX, 0, x64.RCX)
		a.Mark(skip)
	}
}

// httpTextIs emits one comparison: whether the text in frame slot `slot` is the same word as
// the n bytes at static data `data`. Case-insensitive and ASCII-only: each byte is ORed with 0x20
// before comparing, which folds letters to lowercase while '-' (0x2D) already carries that bit
// and stays unchanged. Equal jumps to hit, otherwise control falls through to the next block.
// The word length is passed separately: `data` is the name of those bytes in the data section,
// and the length of that name has nothing to do with the length of the word.
// Clobbers rax/rcx/rdx/rsi/rdi/r8, so the caller must not keep anything live in those.
func httpTextIs(b *rt, slot int, data string, n int, hit x64.Label) {
	a := b.a
	no, top := b.label(), b.label()
	b.get(x64.RAX, slot)
	a.MovLoad(x64.RCX, x64.RAX, 0) // the first slot of the text is the byte count
	a.CmpImm(x64.RCX, int32(n))
	a.Jcc(x64.NE, no)
	a.LeaMem(x64.RSI, x64.RAX, strHead)
	b.leaCell(x64.RDI, data)
	a.Xor(x64.RDX, x64.RDX)
	a.Mark(top)
	a.CmpImm(x64.RDX, int32(n))
	a.Jcc(x64.AE, hit)
	a.MovZX8(x64.RCX, x64.RSI, 0)
	a.OrImm(x64.RCX, 0x20)
	a.MovZX8(x64.R8, x64.RDI, 0)
	a.Cmp(x64.RCX, x64.R8)
	a.Jcc(x64.NE, no)
	a.AddImm(x64.RSI, 1)
	a.AddImm(x64.RDI, 1)
	a.AddImm(x64.RDX, 1)
	a.Jmp(top)
	a.Mark(no)
}

// httpOwnFail is the tail for the five codes this layer raises itself: rcx = the code,
// rdx = the sentence already assembled (handed to @throw). Unlike httpFail the number does not
// go through netCodeOf's system-number table. Both are stored in state cells before closing
// handles: WinHttpCloseHandle clobbers rcx and rdx, for the same reason as in httpFail.
func httpOwnFail(b *rt) {
	a := b.a
	b.leaCell(x64.RAX, "httpErr")
	a.MovStore(x64.RAX, 0, x64.RCX)
	b.leaCell(x64.RAX, "httpMsg")
	a.MovStore(x64.RAX, 0, x64.RDX)
	httpCloseHandles(b)
	b.leaCell(x64.RCX, "httpErr")
	a.MovLoad(x64.RCX, x64.RCX, 0)
	b.leaCell(x64.RDX, "httpMsg")
	a.MovLoad(x64.RDX, x64.RDX, 0)
	b.call("@throw")
}

// @http_begin (rcx = url text, rdx = the byte block to send (0 when there is none), r8 =
// timeout ms (0 meaning unset), r9 = method text (0 means pick GET/POST by whether there is a
// body, which is what the two wrappers pass), fifth argument = the header list (0 adds none),
// sixth = ignore certificate errors, seventh = the byte cap on the response body): runs one
// request up to "response received" and returns nothing. The three handles stay in three cells
// of this thread's state block for the later stages. The steps are: recognise the scheme, crack
// three segments, open the session, set timeouts, connect, open the request, append headers, set
// the three switches, send, receive. The method is compared against seven hard-written words
// (case-insensitively); a match uses that wide-character copy and no match raises 10108. Each
// header line is validated before being appended; a line that is not name: value raises 10109
// naming the line number. The cap goes into the state cell httpMax because the routine that
// reads the body is a different one and takes it from there. The three loops live in this
// routine's header-list section, in @http_headers and in @http_body, each with its own slots.
func httpBegin(b *rt) {
	const (
		sURL   = 0 // URL text
		sSend  = 1 // byte block to send (GET = 0)
		sMS    = 2 // timeout in milliseconds
		sFlags = 3 // TLS flag (0 or flagSecure)
		sPort  = 4 // target port for the connection
		sSkip  = 5 // number of wide characters in the prefix ("http://" is 7, "https://" is 8)
		sHost  = 6 // start of the host segment
		sEnd   = 7 // end of the host segment (where a colon, slash or the end stops the scan)
		sPathP = 8 // start of the path segment (0 = URL had no path, add one '/')

		// The next four inputs and the slots used by the header-list section. The frame is 0x100 bytes in total,
		// and the output area arg5-arg10 occupies slots 22-27, so local slots stop at 21.
		sMethod  = 9  // method text (0 = the two wrappers, chosen by whether there is a body)
		sHdrList = 10 // header list (0 = none appended)
		sIgnore  = 11 // ignore certificate errors
		sMax     = 12 // byte limit for the response body (0 = unlimited)
		sCred    = 13 // whether any of the three credential names appeared in headers
		sLine    = 14 // which header line (1-based, so the error can name it)
		sIdx     = 15 // which entry of the header list
		sElem    = 16 // the current header text
		sLen     = 17 // its byte count
		sColon   = 18 // byte offset of the first colon
		sNameA   = 19 // byte where the name starts
		sNameB   = 20 // byte where the name ends (exclusive)
		sValA    = 21 // byte where the value starts

		// Once the request is open, the URL slots and the TLS flag are no longer read; the header section borrows them for temporary handles.
		// The two sections run in sequence and do not overlap, so the same slot has two names referring to the same cell.
		hName  = sSkip  // the sliced-out name text
		hValue = sHost  // the sliced-out value text
		hNorm  = sEnd   // the assembled line (name: value)
		hTmp   = sPathP // accumulator for the assembly
		hTmp2  = sPort  // block newly created during assembly
		hScan  = sFlags // scan cursor
	)
	a := b.a
	b.prologue()
	b.put(sURL, x64.RCX)
	b.put(sSend, x64.RDX)
	b.put(sMS, x64.R8)
	b.put(sMethod, x64.R9)
	// Set the path start to 0 first: when the URL has a port but no path, the URL-splitting section goes straight from atColon to cut
	// and never passes the two branches that assign it. Without this initial 0, we would read leftover stack data -
	// and a non-zero leftover would make us scan wide characters through a wild pointer (pinned by TestHttpRequestUrlPortWithoutPath).
	a.Xor(x64.RAX, x64.RAX)
	b.put(sPathP, x64.RAX)
	// From the fifth argument on, use positive offsets: the caller places them at its own [rsp+0x20], and call plus push rbp move down 0x10 in total.
	// They must all be read before any call out, since those slots then become this frame's output area.
	a.MovLoad(x64.RAX, x64.RBP, inArg5)
	b.put(sHdrList, x64.RAX)
	a.MovLoad(x64.RAX, x64.RBP, inArg6)
	b.put(sIgnore, x64.RAX)
	a.MovLoad(x64.RAX, x64.RBP, inArg7)
	b.put(sMax, x64.RAX)
	b.leaCell(x64.RDX, "httpMax")
	a.MovStore(x64.RDX, 0, x64.RAX) // the routine that reads the body takes this number from the state slot
	b.leaCell(x64.RDX, "httpU")
	a.MovStore(x64.RDX, 0, x64.RCX) // the failure sentence needs the URL spliced into "cannot resolve ..."
	// First clear anything left from the previous request: if it left by throwing, @http_close was never reached,
	// and these three slots still hold handles nobody needs. Each is checked against 0, so with no residue this is idle.
	httpCloseHandles(b)

	// A negative limit is a caller mistake: throw on the spot, no need to connect first. 0 means unlimited, the same as the 0 passed by the two wrappers.
	negLimit := b.label()
	b.get(x64.RAX, sMax)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.S, negLimit)

	badURL := b.label()   // the URL itself is invalid: empty, no host can be split out, bad port, or over the buffer
	lastFail := b.label() // a failure from the system: number taken from GetLastError
	isHTTP := b.label()   // fifth wide character is not 's': the "http:" branch
	isSet := b.label()    // family and prefix identification complete
	scan := b.label()     // scan the host segment
	atColon := b.label()
	atSlash := b.label()
	atEnd := b.label()
	dig, digStop, digBad := b.label(), b.label(), b.label() // the digits of the port
	cut := b.label()
	portSet := b.label()
	hCut := b.label()                                   // host segment copied, next write the terminating 0
	pTop, pEnd, pGot := b.label(), b.label(), b.label() // measure the path segment length
	pathDone := b.label()
	sessFail := b.label()
	timeout := b.label()
	connect := b.label()
	verbWrap := b.label()  // the method slot is 0: the two wrappers, chosen by whether there is a body
	verbReady := b.label() // rdx already holds the method's wide-character string
	badVerb := b.label()   // none of the seven words matched
	sendIt := b.label()

	// The header-list section and the three switches
	hdrTop, hdrDone, hdrNext := b.label(), b.label(), b.label()
	nullElem := b.label() // that entry in the list is a null handle
	scanTop, scanDone, scanNext := b.label(), b.label(), b.label()
	badLine := b.label() // this line is not name: value
	nameTop, nameDone, nameStep := b.label(), b.label(), b.label()
	backTop, backDone, backStep := b.label(), b.label(), b.label()
	valTop, valDone, valStep := b.label(), b.label(), b.label()
	credHit, credDone := b.label(), b.label()
	tooLong := b.label() // the assembled line does not fit in the wide-character buffer
	hdrFail := b.label() // the system call to append the header failed
	skipCert := b.label()
	certSet := b.label()
	skipRedirect := b.label()

	// cat appends a piece to the accumulator: piece puts that piece into rdx. The old block is freed on the spot -
	// static pool entries have header size 0, so @free is a no-op and a fixed sentence and a freshly assembled block take the same path.
	cat := func(acc int, piece func()) {
		b.get(x64.RCX, acc)
		piece()
		b.call("@str_cat")
		b.put(hTmp2, x64.RAX)
		b.get(x64.RCX, acc)
		b.call("@free")
		b.get(x64.RAX, hTmp2)
		b.put(acc, x64.RAX)
	}

	// 1) Convert the URL to wide characters. Empty and over-wPath-capacity both mean "this address is no good", no system call needed.
	b.storageCell(x64.RDX, "wPath")
	b.get(x64.RCX, sURL)
	b.call("@to_wide")
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, badURL)

	// 2) Family and prefix: inspect the wide characters at the start of wPath - only "http:" and "https:" are accepted,
	//    everything else is refused (ftp/gopher are not implemented in this version).
	//    Both cases are recognised: OR-ing 0x20 only sets the letter bit and does not touch the wide character's high byte or the colon.
	b.leaCell(x64.RAX, "wPath")
	a.MovZX32(x64.RCX, x64.RAX, 0) // read the first two wide characters as one number: 'h' 0 't' 0
	a.OrImm(x64.RCX, 0x00200020)
	a.CmpImm(x64.RCX, 0x00740068)
	a.Jcc(x64.NE, badURL)
	a.MovZX32(x64.RCX, x64.RAX, 4) // third and fourth: 't' 0 'p' 0
	a.OrImm(x64.RCX, 0x00200020)
	a.CmpImm(x64.RCX, 0x00700074)
	a.Jcc(x64.NE, badURL)
	a.MovZX16(x64.RDX, x64.RAX, 8) // fifth: a colon means http, 's' followed by a colon means https
	a.OrImm(x64.RDX, 0x20)
	a.CmpImm(x64.RDX, 0x73)
	a.Jcc(x64.NE, isHTTP)
	a.MovZX16(x64.RCX, x64.RAX, 10)
	a.CmpImm(x64.RCX, 0x3A)
	a.Jcc(x64.NE, badURL)
	a.MovImm(x64.RCX, flagSecure)
	b.put(sFlags, x64.RCX)
	a.MovImm(x64.RDX, 8) // "https://" is eight wide characters: the host starts at that position
	b.put(sSkip, x64.RDX)
	a.Jmp(isSet)
	a.Mark(isHTTP)
	a.CmpImm(x64.RDX, 0x3A) // if not 's' it must be a colon
	a.Jcc(x64.NE, badURL)
	a.Xor(x64.RCX, x64.RCX)
	b.put(sFlags, x64.RCX)
	a.MovImm(x64.RDX, 7) // "http://" is seven wide characters: the host starts at that position
	b.put(sSkip, x64.RDX)
	a.Mark(isSet)

	// 3) Split the URL: host, port and path, scanning the wide-character string above.
	//    Do not call WinHttpCrackUrl: it requires the byte layout of the whole URL_COMPONENTS structure,
	//    and laying that out from the C header by hand risks writing into somebody else's slot if one field is wrong. We only trust offsets we compute ourselves.
	//    The only accepted spelling is scheme://host[:port][/path[?query]] - percent escapes and user/password are not supported in this version.
	b.leaCell(x64.RAX, "wPath")
	b.get(x64.RSI, sSkip)
	a.ShlImm(x64.RSI, 1) // one wide character is two bytes
	a.Add(x64.RSI, x64.RAX)
	b.put(sHost, x64.RSI) // the host segment starts here
	a.Mark(scan)
	a.MovZX16(x64.RCX, x64.RSI, 0)
	a.Test(x64.RCX, x64.RCX)
	a.Jcc(x64.E, atEnd) // end: no port and no path
	a.CmpImm(x64.RCX, 0x3A)
	a.Jcc(x64.E, atColon)
	a.CmpImm(x64.RCX, 0x2F) // '/'
	a.Jcc(x64.E, atSlash)
	a.AddImm(x64.RSI, 2)
	a.Jmp(scan)
	a.Mark(atSlash)
	b.put(sEnd, x64.RSI) // host runs up to that slash; the path also starts at that slash (the slash itself counts as part of the path)
	b.put(sPathP, x64.RSI)
	a.Xor(x64.RAX, x64.RAX)
	b.put(sPort, x64.RAX)
	a.Jmp(cut)
	a.Mark(atEnd)
	b.put(sEnd, x64.RSI)
	a.Xor(x64.RAX, x64.RAX)
	b.put(sPort, x64.RAX)
	b.put(sPathP, x64.RAX) // 0 = URL had no path, add one '/' below
	a.Jmp(cut)
	a.Mark(atColon)
	b.put(sEnd, x64.RSI) // host runs up to the colon
	a.AddImm(x64.RSI, 2)
	a.Mov(x64.RDI, x64.RSI) // start of the digits: no digit at all makes the URL invalid
	a.Xor(x64.RAX, x64.RAX) // port number accumulated
	a.MovImm(x64.R8, 10)
	a.Mark(dig)
	a.MovZX16(x64.RCX, x64.RSI, 0)
	a.AddImm(x64.RCX, -0x30) // '0': subtract it to get the numeric value
	a.CmpImm(x64.RCX, 9)
	a.Jcc(x64.A, digStop) // not a digit (the terminating 0 counts too): this segment is over
	// The port bound is 65535; after accumulating 6553, one more multiply by ten is already out of range; block it first,
	// or a long run of digits would wrap around in 64 bits into a valid port and silently connect somewhere else.
	a.CmpImm(x64.RAX, 6553)
	a.Jcc(x64.A, digBad)
	a.Imul(x64.RAX, x64.R8)
	a.Add(x64.RAX, x64.RCX)
	a.AddImm(x64.RSI, 2)
	a.Jmp(dig)
	a.Mark(digStop)
	a.Cmp(x64.RSI, x64.RDI)
	a.Jcc(x64.E, digBad) // no digits after the colon
	a.CmpImm(x64.RAX, 65535)
	a.Jcc(x64.A, digBad)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, digBad) // port 0 is not a connectable number
	b.put(sPort, x64.RAX)
	a.MovZX16(x64.RCX, x64.RSI, 0)
	a.Test(x64.RCX, x64.RCX)
	a.Jcc(x64.E, cut) // end right after the port: empty path, add '/' below
	a.CmpImm(x64.RCX, 0x2F)
	a.Jcc(x64.NE, digBad) // after the port there is neither a slash nor the end
	b.put(sPathP, x64.RSI)
	a.Jmp(cut)
	a.Mark(digBad)
	a.Jmp(badURL)

	a.Mark(cut)
	// When the port is omitted, fill in the default for the family
	b.get(x64.RAX, sPort)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.NE, portSet)
	b.get(x64.RAX, sFlags)
	a.Test(x64.RAX, x64.RAX)
	a.MovImm(x64.RAX, portHTTP)
	a.Jcc(x64.E, portSet)
	a.MovImm(x64.RAX, portHTTPS)
	a.Mark(portSet)
	b.put(sPort, x64.RAX)

	// Move the host segment into httpHost: compute the length first; empty or too long reports that sentence.
	// The length must be computed twice (once before the move, once before writing the terminating 0): copyBytes clobbers both rdx and rcx.
	b.get(x64.RAX, sEnd)
	b.get(x64.RCX, sHost)
	a.Mov(x64.RDX, x64.RAX)
	a.Sub(x64.RDX, x64.RCX)
	a.CmpImm(x64.RDX, 2)
	a.Jcc(x64.B, badURL) // host is empty
	a.CmpImm(x64.RDX, 2*(httpHostCap-1))
	a.Jcc(x64.A, badURL)
	b.get(x64.RSI, sHost)
	b.leaCell(x64.RDI, "httpHost")
	copyBytes(b)
	a.Jmp(hCut)
	a.Mark(hCut)
	b.get(x64.RAX, sEnd)
	b.get(x64.RCX, sHost)
	a.Sub(x64.RAX, x64.RCX) // number of bytes moved
	b.leaCell(x64.RCX, "httpHost")
	a.Add(x64.RAX, x64.RCX)
	a.Xor(x64.RCX, x64.RCX)
	a.MovStore8(x64.RAX, 0, x64.RCX) // terminating 0: wide characters are two bytes, clear byte by byte
	a.MovStore8(x64.RAX, 1, x64.RCX)

	// Move the path segment into httpPath; if the URL had no path, add a '/' (some servers reject an empty object name).
	b.get(x64.RSI, sPathP)
	a.Test(x64.RSI, x64.RSI)
	a.Jcc(x64.NE, pTop)
	b.leaCell(x64.RAX, "httpPath")
	a.MovImm(x64.RCX, 0x2F) // '/'
	a.MovStore8(x64.RAX, 0, x64.RCX)
	a.Xor(x64.RCX, x64.RCX)
	a.MovStore8(x64.RAX, 1, x64.RCX)
	a.Jmp(pathDone)
	a.Mark(pTop)
	a.Mov(x64.RCX, x64.RSI) // walk all the way to the terminating 0
	a.Mark(pEnd)
	a.MovZX16(x64.RAX, x64.RCX, 0)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, pGot)
	a.AddImm(x64.RCX, 2)
	a.Jmp(pEnd)
	a.Mark(pGot)
	a.Mov(x64.RDX, x64.RCX) // move it along with the terminating 0
	a.AddImm(x64.RDX, 2)
	a.Sub(x64.RDX, x64.RSI)
	a.CmpImm(x64.RDX, 2*httpPathCap)
	a.Jcc(x64.A, badURL)
	b.leaCell(x64.RDI, "httpPath")
	copyBytes(b)
	a.Mark(pathDone)

	// 4) Open the session. Write `nef` as the User-Agent; use the machine's proxy settings; synchronous mode (no async flag).
	b.leaCell(x64.RCX, "httpAgent")
	a.MovImm(x64.RDX, accessDefaultProxy)
	a.Xor(x64.R8, x64.R8)
	a.Xor(x64.R9, x64.R9)
	a.Xor(x64.RAX, x64.RAX)
	a.MovStore(x64.RBP, arg5, x64.RAX)
	b.impCallFrom(winhttp, "WinHttpOpen")
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, sessFail)
	b.leaCell(x64.RDX, "httpSess")
	a.MovStore(x64.RDX, 0, x64.RAX)
	a.Jmp(timeout)
	a.Mark(sessFail)
	a.MovImm(x64.RAX, errHttpInternal) // session open failed: this is a number returned by winhttp itself
	httpFail(b)

	// 5) Timeouts: set the same millisecond value for all four stages (resolve, connect, send, receive). A zero value means do not call -
	//    keep the system default, the same "not set" as net.connect(..., 0). Failure to set is also ignored:
	//    the value only says how long we are willing to wait; the request can still complete if setting fails.
	a.Mark(timeout)
	b.get(x64.RAX, sMS)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, connect)
	b.leaCell(x64.RCX, "httpSess")
	a.MovLoad(x64.RCX, x64.RCX, 0)
	a.Mov(x64.RDX, x64.RAX)
	a.Mov(x64.R8, x64.RAX)
	a.Mov(x64.R9, x64.RAX)
	a.MovStore(x64.RBP, arg5, x64.RAX)
	b.impCallFrom(winhttp, "WinHttpSetTimeouts")

	// 6) Connection target: the host-name buffer is the wide characters filled above, including its terminating 0.
	a.Mark(connect)
	b.leaCell(x64.RCX, "httpSess")
	a.MovLoad(x64.RCX, x64.RCX, 0)
	b.leaCell(x64.RDX, "httpHost")
	b.get(x64.R8, sPort)
	a.Xor(x64.R9, x64.R9)
	b.impCallFrom(winhttp, "WinHttpConnect")
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, lastFail)
	b.leaCell(x64.RDX, "httpConn")
	a.MovStore(x64.RDX, 0, x64.RAX)

	// 7) Open the request. First settle the method's wide-character string: the underlying routine passes the method text in and compares it with the seven fixed words
	//    case-insensitively; on a match use that wide string. The two wrappers pass 0 and GET or POST is chosen by whether there is a body.
	//     Pass 0 for version, source and accept-type: the system selects the version (1.1).
	b.get(x64.RAX, sMethod)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, verbWrap)
	verbs := httpVerbs
	hits := make([]x64.Label, len(verbs))
	for i, v := range verbs {
		hits[i] = b.label()
		httpTextIs(b, sMethod, v.data, len(v.lower), hits[i])
	}
	a.Jmp(badVerb) // none of the seven matched
	for i, v := range verbs {
		a.Mark(hits[i])
		b.leaCell(x64.RDX, v.wide)
		a.Jmp(verbReady)
	}
	a.Mark(verbWrap)
	b.leaCell(x64.RDX, "httpGet")
	b.get(x64.RAX, sSend)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, verbReady)
	b.leaCell(x64.RDX, "httpPost")
	a.Mark(verbReady)
	b.leaCell(x64.RCX, "httpConn")
	a.MovLoad(x64.RCX, x64.RCX, 0)
	b.leaCell(x64.R8, "httpPath")
	a.Xor(x64.R9, x64.R9)
	a.Xor(x64.RAX, x64.RAX)
	a.MovStore(x64.RBP, arg5, x64.RAX)
	a.MovStore(x64.RBP, arg6, x64.RAX)
	b.get(x64.RAX, sFlags)
	a.MovStore(x64.RBP, arg7, x64.RAX)
	b.impCallFrom(winhttp, "WinHttpOpenRequest")
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, lastFail)
	b.leaCell(x64.RDX, "httpReq")
	a.MovStore(x64.RDX, 0, x64.RAX)

	// 7.1) Append custom headers. A zero list skips this whole section: the two wrappers and requests without headers take this path.
	//      Validate each one first, then assemble name: value, convert to wide characters and hand it to the system. All validation is done before allocation,
	//      so the 10109 path has no temporary block to release.
	a.Xor(x64.RAX, x64.RAX)
	b.put(sCred, x64.RAX)
	b.get(x64.RAX, sHdrList)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, hdrDone)
	a.Xor(x64.RAX, x64.RAX)
	b.put(sIdx, x64.RAX)
	a.MovImm(x64.RAX, 1)
	b.put(sLine, x64.RAX)
	a.Mark(hdrTop)
	b.get(x64.RDI, sHdrList)
	a.MovLoad(x64.RCX, x64.RDI, cLen)
	b.get(x64.RAX, sIdx)
	a.Cmp(x64.RAX, x64.RCX)
	a.Jcc(x64.AE, hdrDone)
	b.get(x64.RCX, sHdrList)
	b.get(x64.RDX, sIdx)
	b.call("@list_at")
	a.MovLoad(x64.RAX, x64.RAX, 0) // that slot holds a text handle
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, nullElem)
	b.put(sElem, x64.RAX)
	a.MovLoad(x64.RAX, x64.RAX, 0) // the first slot of the text is the byte count
	b.put(sLen, x64.RAX)

	// byteAt reads the slot-th byte of the text sElem into rcx (zero-extended). It clobbers rax and rdi.
	byteAt := func(slot int) {
		b.get(x64.RDI, sElem)
		a.AddImm(x64.RDI, strHead)
		b.get(x64.RAX, slot)
		a.Add(x64.RDI, x64.RAX)
		a.MovZX8(x64.RCX, x64.RDI, 0)
	}

	// One pass: record the first colon and reject carriage returns and newlines - either could splice in an extra header line.
	a.Xor(x64.RAX, x64.RAX)
	b.put(hScan, x64.RAX)
	a.MovImm(x64.RAX, -1)
	b.put(sColon, x64.RAX)
	a.Mark(scanTop)
	b.get(x64.RAX, hScan)
	b.get(x64.RCX, sLen)
	a.Cmp(x64.RAX, x64.RCX)
	a.Jcc(x64.AE, scanDone)
	byteAt(hScan)
	a.CmpImm(x64.RCX, crByte)
	a.Jcc(x64.E, badLine)
	a.CmpImm(x64.RCX, 10)
	a.Jcc(x64.E, badLine)
	a.CmpImm(x64.RCX, 0x3A) // ':'
	a.Jcc(x64.NE, scanNext)
	b.get(x64.RAX, sColon)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.NS, scanNext) // a colon was already recorded: later ones do not count
	b.get(x64.RAX, hScan)
	b.put(sColon, x64.RAX)
	a.Mark(scanNext)
	b.get(x64.RAX, hScan)
	a.AddImm(x64.RAX, 1)
	b.put(hScan, x64.RAX)
	a.Jmp(scanTop)
	a.Mark(scanDone)
	b.get(x64.RAX, sColon)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.S, badLine) // not a single colon

	// The name starts at the first non-whitespace byte.
	a.Xor(x64.RAX, x64.RAX)
	b.put(sNameA, x64.RAX)
	a.Mark(nameTop)
	b.get(x64.RAX, sNameA)
	b.get(x64.RCX, sColon)
	a.Cmp(x64.RAX, x64.RCX)
	a.Jcc(x64.AE, nameDone)
	byteAt(sNameA)
	a.CmpImm(x64.RCX, 0x20)
	a.Jcc(x64.E, nameStep)
	a.CmpImm(x64.RCX, 9)
	a.Jcc(x64.NE, nameDone)
	a.Mark(nameStep)
	b.get(x64.RAX, sNameA)
	a.AddImm(x64.RAX, 1)
	b.put(sNameA, x64.RAX)
	a.Jmp(nameTop)
	a.Mark(nameDone)

	// The name ends at the last non-whitespace byte before the colon.
	b.get(x64.RAX, sColon)
	b.put(sNameB, x64.RAX)
	a.Mark(backTop)
	b.get(x64.RAX, sNameB)
	b.get(x64.RCX, sNameA)
	a.Cmp(x64.RAX, x64.RCX)
	a.Jcc(x64.BE, backDone)
	a.AddImm(x64.RAX, -1)
	b.put(hScan, x64.RAX)
	byteAt(hScan)
	a.CmpImm(x64.RCX, 0x20)
	a.Jcc(x64.E, backStep)
	a.CmpImm(x64.RCX, 9)
	a.Jcc(x64.NE, backDone)
	a.Mark(backStep)
	b.get(x64.RAX, sNameB)
	a.AddImm(x64.RAX, -1)
	b.put(sNameB, x64.RAX)
	a.Jmp(backTop)
	a.Mark(backDone)
	b.get(x64.RAX, sNameB)
	b.get(x64.RCX, sNameA)
	a.Cmp(x64.RAX, x64.RCX)
	a.Jcc(x64.BE, badLine) // name is all whitespace, which is the same as no name

	// The value starts at the first non-whitespace byte after the colon; trailing whitespace is kept as is.
	b.get(x64.RAX, sColon)
	a.AddImm(x64.RAX, 1)
	b.put(sValA, x64.RAX)
	a.Mark(valTop)
	b.get(x64.RAX, sValA)
	b.get(x64.RCX, sLen)
	a.Cmp(x64.RAX, x64.RCX)
	a.Jcc(x64.AE, valDone)
	byteAt(sValA)
	a.CmpImm(x64.RCX, 0x20)
	a.Jcc(x64.E, valStep)
	a.CmpImm(x64.RCX, 9)
	a.Jcc(x64.NE, valDone)
	a.Mark(valStep)
	b.get(x64.RAX, sValA)
	a.AddImm(x64.RAX, 1)
	b.put(sValA, x64.RAX)
	a.Jmp(valTop)
	a.Mark(valDone)

	// Slice the name and the value and assemble name: value. Both slicing and assembly allocate blocks, freed as soon as used:
	// the text in the list belongs to the caller; this layer only reads it once.
	b.get(x64.RCX, sElem)
	b.get(x64.RDX, sNameA)
	b.get(x64.R8, sNameB)
	a.Sub(x64.R8, x64.RDX)
	b.call("@str_sub")
	b.put(hName, x64.RAX)

	// The three credential names: a match sets sCred to 1 and redirects are not followed for this request.
	for _, v := range httpCredNames {
		httpTextIs(b, hName, v.data, len(v.lower), credHit)
	}
	a.Jmp(credDone)
	a.Mark(credHit)
	a.MovImm(x64.RAX, 1)
	b.put(sCred, x64.RAX)
	a.Mark(credDone)

	b.get(x64.RCX, sElem)
	b.get(x64.RDX, sValA)
	b.get(x64.R8, sLen)
	a.Sub(x64.R8, x64.RDX)
	b.call("@str_sub")
	b.put(hValue, x64.RAX)
	b.get(x64.RCX, hName)
	b.leaCell(x64.RDX, "sHttpColon")
	b.call("@str_cat")
	b.put(hTmp, x64.RAX)
	b.get(x64.RCX, hName)
	b.call("@free")
	b.get(x64.RCX, hTmp)
	b.get(x64.RDX, hValue)
	b.call("@str_cat")
	b.put(hNorm, x64.RAX)
	b.get(x64.RCX, hTmp)
	b.call("@free")
	b.get(x64.RCX, hValue)
	b.call("@free")

	// Convert to wide characters and hand to the system to append. A line that does not fit in wideCap wide characters is also rejected.
	b.get(x64.RCX, hNorm)
	b.storageCell(x64.RDX, "aWide")
	b.call("@to_wide")
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, tooLong)
	b.leaCell(x64.RCX, "httpReq")
	a.MovLoad(x64.RCX, x64.RCX, 0)
	b.leaCell(x64.RDX, "aWide")
	a.MovImm(x64.R8, -1) // pass -1 as the length: let it compute from the terminating 0
	a.MovImm(x64.R9, addReqAdd)
	b.impCallFrom(winhttp, "WinHttpAddRequestHeaders")
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, hdrFail)
	b.get(x64.RCX, hNorm)
	b.call("@free")
	a.Mark(hdrNext)
	b.get(x64.RAX, sIdx)
	a.AddImm(x64.RAX, 1)
	b.put(sIdx, x64.RAX)
	b.get(x64.RAX, sLine)
	a.AddImm(x64.RAX, 1)
	b.put(sLine, x64.RAX)
	a.Jmp(hdrTop)
	a.Mark(hdrDone)

	// 7.2) All three switches are set on the request handle, before sending.
	//      Ignore certificate errors: give all five SECURITY_FLAG_IGNORE_* at once.
	//      Measured (Windows 10 19045): the weak-signature bit 0x10000 is not accepted; the whole value returns ERROR_INVALID_PARAMETER(87);
	//      removing it leaves the four from winhttp.h (0x3300), which are accepted. So try five first, fall back to four, and only report if both fail.
	//      The session handle cannot be used for this: setting it after the request is open returns 12018 (wrong handle state).
	b.get(x64.RAX, sIgnore)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, skipCert)
	b.leaCell(x64.RCX, "httpReq")
	a.MovLoad(x64.RCX, x64.RCX, 0)
	a.MovImm(x64.RDX, optSecurityFlags)
	b.leaCell(x64.R8, "httpSecFlags")
	a.MovImm(x64.R9, 4)
	b.impCallFrom(winhttp, "WinHttpSetOption")
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.NE, certSet)
	b.leaCell(x64.RCX, "httpReq")
	a.MovLoad(x64.RCX, x64.RCX, 0)
	a.MovImm(x64.RDX, optSecurityFlags)
	b.leaCell(x64.R8, "httpSecFlagsFour")
	a.MovImm(x64.R9, 4)
	b.impCallFrom(winhttp, "WinHttpSetOption")
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, lastFail)
	a.Mark(certSet)
	a.Mark(skipCert)

	//      Automatic decompression enables only the gzip bit: the system decompresses gzip and also writes Accept-Encoding itself.
	//      The deflate bit is off - the system only accepts raw deflate without a wrapper, while most servers send the
	//      zlib-wrapped form, so enabling it reports 0x80004004 midway through the read. Deflate responses are taken as is,
	//      and decoded by @http_inflate at the end of @http_body (it handles both wrappers).
	//      The return value is ignored: below Windows 8.1 this option does not exist, and failure just means the feature is absent.
	b.leaCell(x64.RCX, "httpReq")
	a.MovLoad(x64.RCX, x64.RCX, 0)
	a.MovImm(x64.RDX, optDecompression)
	b.leaCell(x64.R8, "httpDecomp")
	a.MovImm(x64.R9, 4)
	b.impCallFrom(winhttp, "WinHttpSetOption")

	//      With a credential header given, no auto-follow: 30x is returned to the caller as is.
	b.get(x64.RAX, sCred)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, skipRedirect)
	b.leaCell(x64.RCX, "httpReq")
	a.MovLoad(x64.RCX, x64.RCX, 0)
	a.MovImm(x64.RDX, optRedirectPolicy)
	b.leaCell(x64.R8, "httpNoRedirect")
	a.MovImm(x64.R9, 4)
	b.impCallFrom(winhttp, "WinHttpSetOption")
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, lastFail)
	a.Mark(skipRedirect)

	// 8) Send and wait for the response. The headers were appended one by one above, so pass 0 for additional headers here;
	//    Host and Content-Length are filled in by the system; only the body block is sent (all arguments are 0 when there is no body).
	b.get(x64.RAX, sSend)
	a.Mov(x64.R9, x64.RAX) // lpOptional = block body; 0 sends nothing
	a.Xor(x64.RDX, x64.RDX)
	a.Xor(x64.R8, x64.R8) // additional request headers: none
	a.Mov(x64.RAX, x64.RDX)
	a.MovStore(x64.RBP, arg5, x64.RAX) // byte count of additional headers: 0
	a.MovStore(x64.RBP, arg6, x64.RAX) // total length to send: pass 0 so the system computes the actual length
	a.MovStore(x64.RBP, arg7, x64.RAX) // dwContext: this version offers no callback to the user
	a.Test(x64.R9, x64.R9)
	a.Jcc(x64.E, sendIt)
	a.AddImm(x64.R9, BytesBody) // data sits after the block header
	b.get(x64.RAX, sSend)
	a.MovLoad(x64.RAX, x64.RAX, BytesLen)
	a.MovStore(x64.RBP, arg5, x64.RAX)
	a.MovStore(x64.RBP, arg6, x64.RAX)
	a.Mark(sendIt)
	b.leaCell(x64.RCX, "httpReq")
	a.MovLoad(x64.RCX, x64.RCX, 0)
	b.impCallFrom(winhttp, "WinHttpSendRequest")
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, lastFail)
	b.leaCell(x64.RCX, "httpReq")
	a.MovLoad(x64.RCX, x64.RCX, 0)
	a.Xor(x64.RDX, x64.RDX)
	b.impCallFrom(winhttp, "WinHttpReceiveResponse")
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, lastFail)
	b.epilogue()

	a.Mark(badURL)
	a.MovImm(x64.RAX, errHttpInvalidU) // no system call at this point; the number is assigned by this layer (mapped to the 10104 sentence)
	httpFail(b)

	a.Mark(lastFail)
	b.impCall("GetLastError")
	httpFail(b)

	// The five codes of this layer and two mid-stream failures. The message is spliced piece by piece and handed to httpOwnFail:
	// it closes the handle before throwing, so the assembled sentence and the number are both put into state slots first.
	a.Mark(negLimit)
	a.MovImm(x64.RCX, codeHttpNegLimit)
	b.leaCell(x64.RDX, "sHttpLimitNeg")
	httpOwnFail(b)

	a.Mark(badVerb)
	b.leaCell(x64.RAX, "sHttpVerb")
	b.put(hTmp, x64.RAX)
	cat(hTmp, func() { b.get(x64.RDX, sMethod) })
	cat(hTmp, func() { b.leaCell(x64.RDX, "sHttpVerbTail") })
	a.MovImm(x64.RCX, codeHttpBadVerb)
	b.get(x64.RDX, hTmp)
	httpOwnFail(b)

	a.Mark(nullElem)
	a.MovImm(x64.RCX, codeNullRef)
	b.leaCell(x64.RDX, "sNullRef")
	httpOwnFail(b)

	a.Mark(tooLong)
	b.get(x64.RCX, hNorm) // the assembled line is built here: release before throwing
	b.call("@free")
	a.Jmp(badLine)

	a.Mark(badLine)
	b.leaCell(x64.RAX, "sHttpHdr")
	b.put(hTmp, x64.RAX)
	b.get(x64.RCX, sLine)
	b.call("@int_str")
	b.put(hValue, x64.RAX) // by the time we get here both name and value blocks have been released; borrow this slot for the digit string
	cat(hTmp, func() { b.get(x64.RDX, hValue) })
	b.get(x64.RCX, hValue)
	b.call("@free")
	cat(hTmp, func() { b.leaCell(x64.RDX, "sHttpHdrTail") })
	a.MovImm(x64.RCX, codeHttpBadHdr)
	b.get(x64.RDX, hTmp)
	httpOwnFail(b)

	a.Mark(hdrFail)
	b.impCall("GetLastError") // take the number first: the @free below will wipe it
	b.put(hScan, x64.RAX)
	b.get(x64.RCX, hNorm)
	b.call("@free")
	b.get(x64.RAX, hScan)
	httpFail(b)
}

// @http_status (rcx = that `Response` block): writes the status code into the first slot
// (offset 0) and returns nothing. WINHTTP_QUERY_STATUS_CODE | WINHTTP_QUERY_FLAG_NUMBER returns
// the number directly, so "200" never has to be decoded character by character. The buffer is a
// static slot: before entering, its size is set to 4 and the slot zeroed (four bytes come back,
// and the remaining four header bytes must read 0 for it to be right).
func httpStatus(b *rt) {
	a := b.a
	b.prologue()
	b.put(0, x64.RCX) // that Response object
	b.leaCell(x64.RAX, "httpDw")
	a.MovImm(x64.RDX, 4)
	a.MovStore(x64.RAX, 0, x64.RDX)
	b.leaCell(x64.RAX, "httpStatus")
	a.Xor(x64.RDX, x64.RDX)
	a.MovStore(x64.RAX, 0, x64.RDX)
	b.leaCell(x64.RCX, "httpReq")
	a.MovLoad(x64.RCX, x64.RCX, 0)
	a.MovImm(x64.RDX, queryStatusCode|queryFlagNumber)
	a.Xor(x64.R8, x64.R8) // the lookup is not for a named header
	b.leaCell(x64.R9, "httpStatus")
	b.leaCell(x64.RAX, "httpDw")
	a.MovStore(x64.RBP, arg5, x64.RAX)
	a.Xor(x64.RAX, x64.RAX)
	a.MovStore(x64.RBP, arg6, x64.RAX) // WINHTTP_NO_HEADER_INDEX
	b.impCallFrom(winhttp, "WinHttpQueryHeaders")
	a.Test(x64.RAX, x64.RAX)
	asked := b.label()
	a.Jcc(x64.NE, asked)
	b.impCall("GetLastError")
	httpFail(b)
	a.Mark(asked)
	b.leaCell(x64.RDX, "httpStatus")
	a.MovLoad(x64.RDX, x64.RDX, 0)
	b.get(x64.RAX, 0)
	a.MovStore(x64.RAX, 0, x64.RDX) // status slot: the first cell of the field table (responseFields in internal/check/check.go)
	b.epilogue()
}

// @http_headers (rcx = that `Response` block): asks for the whole raw header block,
// translates it to UTF-8, splits it on CRLF into a `list<string>` and writes it into the second
// slot (offset 8), returning nothing. The first line is the status line (the `HTTP/1.1 200 OK`
// sentence) and is not put in the list - the status slot already says what it says. Every
// remaining line goes in verbatim as one `"name: value"`, and splitting further is the program
// author's own `split` (this layer stops at "one entry per line"). A double line break and a
// trailing empty line are both skipped. The line break searched for is the byte 13 (CR): the
// header block is ASCII territory and every UTF-8 continuation byte is above 0x80, so no
// multi-byte character contains a 13 or 10 byte value and a byte-wise scan cannot cut in the
// wrong place - the same reasoning as case folding recognising ASCII only.
func httpHeaders(b *rt) {
	const (
		hOut  = 0 // that Response object
		hSz   = 1 // byte count of the whole raw header block (including the terminating 0)
		hRaw  = 2 // wide-character buffer on the heap
		hText = 3 // converted UTF-8 text
		hList = 4 // list obtained by splitting
		hN    = 5 // byte count of the text
		hI    = 6 // scan position
		hJ    = 7 // start of the current line
		hWide = 8 // inputs to wideToText: address of the wide string
		hChar = 9 // and: number of wide characters
	)
	a := b.a
	b.prologue()
	b.put(hOut, x64.RCX)
	// Set the text slot to 0 first: on the "no headers at all" branch it is never written,
	// and the byte-count read below relies on that 0 to know it need not read a text header.
	a.Xor(x64.RCX, x64.RCX)
	b.put(hText, x64.RCX)
	done := b.label()
	mkList := b.label() // the "no headers at all" branch lands here: create the list and write the segment count
	noBuf := b.label()
	haveRaw := b.label() // second query succeeded: the size is the value it wrote back

	// 1) First size query: pass NULL as the buffer, the system writes "how many bytes are needed" into httpDw.
	//    A response with no headers returns "success", leaving the size slot at 0; the branch below handles that.
	b.leaCell(x64.RAX, "httpDw")
	a.Xor(x64.RDX, x64.RDX)
	a.MovStore(x64.RAX, 0, x64.RDX)
	b.leaCell(x64.RCX, "httpReq")
	a.MovLoad(x64.RCX, x64.RCX, 0)
	a.MovImm(x64.RDX, queryRawHeadersCRLF)
	a.Xor(x64.R8, x64.R8)
	a.Xor(x64.R9, x64.R9)
	b.leaCell(x64.RAX, "httpDw")
	a.MovStore(x64.RBP, arg5, x64.RAX)
	a.Xor(x64.RAX, x64.RAX)
	a.MovStore(x64.RBP, arg6, x64.RAX)
	b.impCallFrom(winhttp, "WinHttpQueryHeaders")
	b.leaCell(x64.RAX, "httpDw")
	a.MovLoad(x64.RAX, x64.RAX, 0)
	b.put(hSz, x64.RAX)
	a.CmpImm(x64.RAX, 2) // not even room for the terminating 0 = there are no headers
	a.Jcc(x64.B, mkList)

	// 2) Allocate a buffer of that size; only the second pass actually writes. If the query failed, free the buffer before the common tail.
	a.Mov(x64.RCX, x64.RAX)
	a.Xor(x64.RDX, x64.RDX)
	b.call("@alloc")
	b.put(hRaw, x64.RAX)
	b.leaCell(x64.RCX, "httpReq")
	a.MovLoad(x64.RCX, x64.RCX, 0)
	a.MovImm(x64.RDX, queryRawHeadersCRLF)
	a.Xor(x64.R8, x64.R8)
	b.get(x64.R9, hRaw)
	b.leaCell(x64.RAX, "httpDw")
	a.MovStore(x64.RBP, arg5, x64.RAX)
	a.Xor(x64.RAX, x64.RAX)
	a.MovStore(x64.RBP, arg6, x64.RAX)
	b.impCallFrom(winhttp, "WinHttpQueryHeaders")
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, noBuf)          // failure: free the buffer and throw by GetLastError
	b.leaCell(x64.RAX, "httpDw") // success: the slot now holds the bytes actually written (including the terminating 0)
	a.MovLoad(x64.RAX, x64.RAX, 0)
	b.put(hSz, x64.RAX)
	a.Jmp(haveRaw)
	a.Mark(noBuf)
	b.get(x64.RCX, hRaw) // this buffer was allocated in this pass: free before throwing
	b.call("@free")
	b.impCall("GetLastError")
	httpFail(b)
	a.Mark(haveRaw)

	// 3) Convert to UTF-8: the wide-character count is "byte count halved, minus the terminating one".
	//    Above httpHdrChars only the first part is converted (the derivation of that limit is written at the constant).
	b.get(x64.RAX, hSz)
	a.ShrImm(x64.RAX, 1)
	a.AddImm(x64.RAX, -1)
	haveChars := b.label()
	a.CmpImm(x64.RAX, httpHdrChars)
	a.Jcc(x64.BE, haveChars)
	a.MovImm(x64.RAX, httpHdrChars)
	a.Mark(haveChars)
	b.put(hChar, x64.RAX)
	b.get(x64.RAX, hRaw)
	b.put(hWide, x64.RAX)
	wideToText(b, hWide, hChar) // returns rax=new text (the destination is this thread's aBuf and becomes an object as soon as built)
	b.put(hText, x64.RAX)
	b.get(x64.RCX, hRaw) // free the wide-character buffer as soon as done: the text has its own new block
	b.call("@free")

	// 4) Create the list first, then set the element count. The element runtime type tag follows the same rule as file.list_names_dir and regular_expression.split.
	a.Mark(mkList)
	a.Xor(x64.RCX, x64.RCX)
	a.MovImm(x64.RDX, tagString) // a text list: tagString also selects content comparison for its elements
	b.call("@list_new")
	b.put(hList, x64.RAX)
	b.get(x64.RAX, hText)
	a.Test(x64.RAX, x64.RAX)
	zeroN := b.label()
	haveN := b.label()
	a.Jcc(x64.E, zeroN)
	a.MovLoad(x64.RAX, x64.RAX, 0) // the first slot of the text is its byte count
	a.Jmp(haveN)
	a.Mark(zeroN)
	a.Xor(x64.RAX, x64.RAX)
	a.Mark(haveN)
	b.put(hN, x64.RAX)

	// addLine takes the [hJ, hI) interval (only non-empty is taken): a sliced line is held by the list once added.
	addLine := func() {
		skip := b.label()
		b.get(x64.RAX, hI)
		b.get(x64.RDX, hJ)
		a.Cmp(x64.RAX, x64.RDX)
		a.Jcc(x64.BE, skip)
		b.get(x64.RCX, hText)
		b.get(x64.RDX, hJ)
		b.get(x64.R8, hI)
		a.Sub(x64.R8, x64.RDX)
		b.call("@str_sub")
		a.Mov(x64.RDX, x64.RAX)
		b.get(x64.RCX, hList)
		b.call("@list_add")
		a.Mark(skip)
	}

	// 5) Skip the first line (the status line): scan to the first CR and move the line start two bytes past it.
	//    Both loops use the same byte test, each setting its own label.
	a.Xor(x64.RAX, x64.RAX)
	b.put(hI, x64.RAX)
	sTop, sGo := b.label(), b.label()
	a.Mark(sTop)
	b.get(x64.RAX, hI)
	b.get(x64.RCX, hN)
	a.Cmp(x64.RAX, x64.RCX)
	a.Jcc(x64.AE, done) // not even a status line: the whole run is empty
	b.get(x64.RDI, hText)
	a.AddImm(x64.RDI, strHead)
	a.Add(x64.RDI, x64.RAX)
	a.MovZX8(x64.RCX, x64.RDI, 0) // reading one byte needs zero extension: MovLoad8 writes only the low eight bits, leaving other values in the high bits
	a.Test(x64.RCX, x64.RCX)
	a.Jcc(x64.E, done) // at the terminating 0: there is no next line after this round
	a.CmpImm(x64.RCX, crByte)
	a.Jcc(x64.E, sGo)
	a.AddImm(x64.RAX, 1)
	b.put(hI, x64.RAX)
	a.Jmp(sTop)
	a.Mark(sGo)
	a.AddImm(x64.RAX, 2) // skip CR and LF
	b.put(hI, x64.RAX)
	b.put(hJ, x64.RAX)

	// 6) Split line by line: [hJ, hI) is one line; at a CR, take that slice and move the line start two bytes past the CR.
	xTop, xScan, xLast, xHit := b.label(), b.label(), b.label(), b.label()
	a.Mark(xTop)
	b.get(x64.RAX, hJ)
	b.put(hI, x64.RAX)
	a.Mark(xScan)
	b.get(x64.RAX, hI)
	b.get(x64.RCX, hN)
	a.Cmp(x64.RAX, x64.RCX)
	a.Jcc(x64.AE, xLast)
	b.get(x64.RDI, hText)
	a.AddImm(x64.RDI, strHead)
	a.Add(x64.RDI, x64.RAX)
	a.MovZX8(x64.RCX, x64.RDI, 0)
	a.Test(x64.RCX, x64.RCX)
	a.Jcc(x64.E, xLast) // at the terminating 0: this slice is the last line (the spelling without a CR ending)
	a.CmpImm(x64.RCX, crByte)
	a.Jcc(x64.E, xHit)
	a.AddImm(x64.RAX, 1)
	b.put(hI, x64.RAX)
	a.Jmp(xScan)
	// At the end of the string: the last line has no CR ending (some servers omit the trailing newline), take it by the same rule
	a.Mark(xLast)
	addLine()
	a.Jmp(done)
	a.Mark(xHit)
	addLine()
	b.get(x64.RAX, hI) // move the line start two bytes past that CR (addLine clobbered registers, reload)
	a.AddImm(x64.RAX, 2)
	b.put(hJ, x64.RAX)
	a.Jmp(xTop)

	// 7) Write the list into the second slot. Every entry is a new block from @str_sub; the source string was allocated and will be freed by this layer -
	//    the same ownership rule as text.split: after splitting the source is freed and the pieces are held by the list.
	a.Mark(done)
	b.get(x64.RCX, hText)
	b.call("@free")
	b.get(x64.RAX, hList)
	b.get(x64.RCX, hOut)
	a.MovStore(x64.RCX, 8, x64.RAX) // headers slot
	b.epilogue()
}

// @http_body (rcx = that `Response` block): reads one chunk per round, builds a bytes block
// when done and writes it into the third slot (offset 16), returning nothing. Total length is
// never guessed: WinHttpReadData returns "how many bytes this round" and 0 means the stream is
// finished. Chunked transfer, a response without Content-Length, and a body larger than one
// buffer all take this same path. When the accumulating buffer is too small it doubles and
// moves once - what moves is only "the bytes received so far", so it never runs into a
// neighbouring header.
func httpBody(b *rt) {
	const (
		bOut   = 0 // that Response object
		bBuf   = 1 // accumulation buffer (on the heap)
		bCap   = 2 // its capacity
		bTotal = 3 // bytes received so far
		bNew   = 4 // new buffer when doubling
		bBody  = 5 // the bytes block returned
		bGot   = 6 // bytes read this round
		bMsg   = 7 // accumulator for the over-limit sentence
		bTmp   = 8 // block newly created during assembly
		bNum   = 9 // digit string spliced into the sentence
	)
	a := b.a
	b.prologue()
	b.put(bOut, x64.RCX)
	rTop, rDone, grow, fitted, readFail := b.label(), b.label(), b.label(), b.label(), b.label()
	noCap, overCap := b.label(), b.label()
	bodyStore, inflateFail, inflateOver, inflateUse := b.label(), b.label(), b.label(), b.label()

	// First ask whether this response's Content-Encoding is deflate, and store the result in the httpDeflate slot.
	// gzip was already decoded by the system on receive (@http_begin enables only the gzip bit), so only deflate is checked here.
	// If the header is absent (most responses), keep 0 and take the body as is.
	encCmp, encMatch, encDone := b.label(), b.label(), b.label()
	b.leaCell(x64.RAX, "httpDeflate")
	a.Xor(x64.RDX, x64.RDX)
	a.MovStore(x64.RAX, 0, x64.RDX)
	b.leaCell(x64.RAX, "httpDw")
	a.MovImm(x64.RDX, wideCap*2)
	a.MovStore(x64.RAX, 0, x64.RDX)
	b.leaCell(x64.RCX, "httpReq")
	a.MovLoad(x64.RCX, x64.RCX, 0)
	a.MovImm(x64.RDX, queryContentEncoding)
	a.Xor(x64.R8, x64.R8) // the lookup is not for a named header
	b.leaCell(x64.R9, "aWide")
	b.leaCell(x64.RAX, "httpDw")
	a.MovStore(x64.RBP, arg5, x64.RAX)
	a.Xor(x64.RAX, x64.RAX)
	a.MovStore(x64.RBP, arg6, x64.RAX) // WINHTTP_NO_HEADER_INDEX
	b.impCallFrom(winhttp, "WinHttpQueryHeaders")
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, encDone) // no such header: not deflate
	// Compare the wide string in aWide with "deflate" character by character (case-insensitively); set 1 only on a full match.
	b.leaCell(x64.RSI, "aWide")
	b.leaCell(x64.RDI, "httpDeflateWord")
	a.Mark(encCmp)
	a.MovZX16(x64.RCX, x64.RSI, 0)
	a.MovZX16(x64.RDX, x64.RDI, 0)
	a.Test(x64.RCX, x64.RCX)
	a.Jcc(x64.E, encMatch) // source at the end: see whether the word also ended there
	a.OrImm(x64.RCX, 0x20)
	a.OrImm(x64.RDX, 0x20)
	a.Cmp(x64.RCX, x64.RDX)
	a.Jcc(x64.NE, encDone)
	a.AddImm(x64.RSI, 2)
	a.AddImm(x64.RDI, 2)
	a.Jmp(encCmp)
	a.Mark(encMatch)
	a.Test(x64.RDX, x64.RDX)
	a.Jcc(x64.NE, encDone) // word longer than the source: not the same word
	b.leaCell(x64.RAX, "httpDeflate")
	a.MovImm(x64.RDX, 1)
	a.MovStore(x64.RAX, 0, x64.RDX)
	a.Mark(encDone)

	// cat is the same one as in @http_begin: append a piece to the accumulator and free the old block on the spot.
	cat := func(acc int, piece func()) {
		b.get(x64.RCX, acc)
		piece()
		b.call("@str_cat")
		b.put(bTmp, x64.RAX)
		b.get(x64.RCX, acc)
		b.call("@free")
		b.get(x64.RAX, bTmp)
		b.put(acc, x64.RAX)
	}

	// The initial bin requests 8192 bytes: most responses fit in one read, so there is no need to estimate the body size up front.
	a.MovImm(x64.RCX, httpFirst)
	a.Xor(x64.RDX, x64.RDX)
	b.call("@alloc")
	b.put(bBuf, x64.RAX)
	a.MovImm(x64.RAX, httpFirst)
	b.put(bCap, x64.RAX)
	a.Xor(x64.RAX, x64.RAX)
	b.put(bTotal, x64.RAX)

	a.Mark(rTop)
	// Read at most httpChunk bytes per round into the buffer held in the state block: this keeps "is the capacity enough" and "the move" as separate calculations,
	// and avoids reading straight into a buffer that itself takes part in doubling - once doubling moves it, the bytes already read would be lost.
	b.leaCell(x64.RCX, "httpReq")
	a.MovLoad(x64.RCX, x64.RCX, 0)
	b.leaCell(x64.RDX, "httpChunkBuf")
	a.MovImm(x64.R8, httpChunk)
	b.leaCell(x64.R9, "httpGot")
	b.impCallFrom(winhttp, "WinHttpReadData")
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, readFail)
	b.leaCell(x64.RAX, "httpGot")
	a.MovLoad(x64.RAX, x64.RAX, 0)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, rDone) // 0 bytes = this stream is finished
	b.put(bGot, x64.RAX)
	// Take the limit from the state slot (written by @http_begin): 0 means unlimited. If received plus this round exceeds the limit
	// throw 10106 and no Response is returned - no half value, for the same reason as the six net codes.
	b.leaCell(x64.RAX, "httpMax")
	a.MovLoad(x64.RAX, x64.RAX, 0)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, noCap)
	b.get(x64.RDX, bTotal)
	b.get(x64.RCX, bGot)
	a.Add(x64.RDX, x64.RCX)
	a.Cmp(x64.RDX, x64.RAX)
	a.Jcc(x64.A, overCap)
	a.Mark(noCap)
	// Capacity check: received plus this round; if it exceeds capacity, swap the buffer first
	b.get(x64.RAX, bGot) // the compare above clobbered rax, reload this round's byte count
	b.get(x64.RDX, bTotal)
	a.Add(x64.RDX, x64.RAX)
	b.get(x64.RCX, bCap)
	a.Cmp(x64.RDX, x64.RCX)
	a.Jcc(x64.BE, fitted)
	// The new buffer is the larger of "double the capacity" and "accumulated total plus one more round's remainder" -
	// for a response over 8192 bytes in a single round, doubling is not enough, so the latter must decide.
	a.ShlImm(x64.RCX, 1)
	a.Mov(x64.R8, x64.RCX)
	a.Mov(x64.RAX, x64.RDX)
	a.AddImm(x64.RAX, httpChunk)
	a.Cmp(x64.R8, x64.RAX)
	a.Jcc(x64.AE, grow) // doubled capacity is enough: no need to raise it by the latter
	a.Mov(x64.R8, x64.RAX)
	a.Mark(grow)
	b.put(bCap, x64.R8) // write the new capacity into the slot first: both @alloc and @free below clobber r8
	a.Mov(x64.RCX, x64.R8)
	a.Xor(x64.RDX, x64.RDX)
	b.call("@alloc")
	b.put(bNew, x64.RAX)
	b.get(x64.RDI, bNew) // bytes already received moved into the new buffer
	b.get(x64.RSI, bBuf)
	b.get(x64.RDX, bTotal)
	copyBytes(b)
	b.get(x64.RCX, bBuf)
	b.call("@free")
	b.get(x64.RAX, bNew)
	b.put(bBuf, x64.RAX)
	a.Mark(fitted)
	// append the bytes received this round to the end of the accumulation buffer
	b.get(x64.RDI, bBuf)
	b.get(x64.RAX, bTotal)
	a.Add(x64.RDI, x64.RAX)
	b.leaCell(x64.RSI, "httpChunkBuf")
	b.get(x64.RDX, bGot)
	copyBytes(b)
	b.get(x64.RAX, bTotal) // bytes received: add this round
	b.get(x64.RDX, bGot)
	a.Add(x64.RAX, x64.RDX)
	b.put(bTotal, x64.RAX)
	a.Jmp(rTop)

	a.Mark(rDone)
	// Build the bytes block, move the whole accumulation buffer into it, then free the buffer.
	b.get(x64.RCX, bTotal)
	b.call("@bytes_new")
	b.put(bBody, x64.RAX)
	b.get(x64.RDI, bBody)
	a.AddImm(x64.RDI, BytesBody)
	b.get(x64.RSI, bBuf)
	b.get(x64.RDX, bTotal)
	copyBytes(b)
	b.get(x64.RCX, bBuf)
	b.call("@free")
	// If deflate, hand it to @http_inflate: it returns a new bytes block, or 0 if decoding fails.
	// After decoding, check the limit again against the decoded size - under the limit compressed but over it decoded still counts as over.
	b.leaCell(x64.RAX, "httpDeflate")
	a.MovLoad(x64.RAX, x64.RAX, 0)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, bodyStore)
	b.get(x64.RCX, bBody)
	b.call("@http_inflate")
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, inflateFail)
	b.put(bNew, x64.RAX)
	b.leaCell(x64.RAX, "httpMax")
	a.MovLoad(x64.RAX, x64.RAX, 0)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, inflateUse) // no limit set
	b.get(x64.RDX, bNew)
	a.MovLoad(x64.RDX, x64.RDX, BytesLen)
	a.Cmp(x64.RDX, x64.RAX)
	a.Jcc(x64.A, inflateOver)
	a.Mark(inflateUse)
	b.get(x64.RCX, bBody) // free the compressed block as soon as done
	b.call("@free")
	b.get(x64.RAX, bNew)
	b.put(bBody, x64.RAX)
	a.Mark(bodyStore)
	b.get(x64.RAX, bBody)
	b.get(x64.RCX, bOut)
	a.MovStore(x64.RCX, 16, x64.RAX) // body slot
	b.epilogue()

	// Undecodable: free the compressed block and throw by this layer's own code (httpOwnFail closes the handle).
	a.Mark(inflateFail)
	b.get(x64.RCX, bBody)
	b.call("@free")
	a.MovImm(x64.RCX, codeHttpBadZip)
	b.leaCell(x64.RDX, "sHttpInflate")
	httpOwnFail(b)

	// Over the limit after decoding: free both blocks, treat the decoded size as "received", and take the same over-limit tail as on read.
	a.Mark(inflateOver)
	b.get(x64.RCX, bBody)
	b.call("@free")
	b.get(x64.RAX, bNew)
	b.put(bBuf, x64.RAX) // the overCap path will free it
	a.MovLoad(x64.RAX, x64.RAX, BytesLen)
	b.put(bTotal, x64.RAX)
	a.Xor(x64.RAX, x64.RAX)
	b.put(bGot, x64.RAX)
	a.Jmp(overCap)

	a.Mark(readFail)
	b.get(x64.RCX, bBuf) // the buffer was allocated by this routine: free before throwing
	b.call("@free")
	b.impCall("GetLastError")
	httpFail(b)

	// Over the limit: the sentence carries both the limit and the received count, so the reader knows how far over it is.
	a.Mark(overCap)
	b.get(x64.RCX, bBuf)
	b.call("@free")
	b.leaCell(x64.RAX, "sHttpOver")
	b.put(bMsg, x64.RAX)
	b.leaCell(x64.RCX, "httpMax")
	a.MovLoad(x64.RCX, x64.RCX, 0)
	b.call("@int_str")
	b.put(bNum, x64.RAX)
	cat(bMsg, func() { b.get(x64.RDX, bNum) })
	b.get(x64.RCX, bNum)
	b.call("@free")
	cat(bMsg, func() { b.leaCell(x64.RDX, "sHttpOverMid") })
	b.get(x64.RCX, bTotal)
	b.get(x64.RDX, bGot)
	a.Add(x64.RCX, x64.RDX)
	b.call("@int_str")
	b.put(bNum, x64.RAX)
	cat(bMsg, func() { b.get(x64.RDX, bNum) })
	b.get(x64.RCX, bNum)
	b.call("@free")
	cat(bMsg, func() { b.leaCell(x64.RDX, "sNetClose") })
	a.MovImm(x64.RCX, codeHttpOverBody)
	b.get(x64.RDX, bMsg)
	httpOwnFail(b)
}

// @http_close(): closes the three handles of this request one by one and returns nothing.
// These three are not the language's handle class (only Socket/Listener are closed where the
// name is voided): they are winhttp's session, connection and request, to be collected when
// one http.get finishes, and the user never holds a name for them. The url slot is zeroed along
// with them - the next request will put its own text there.
func httpClose(b *rt) {
	a := b.a
	b.prologue()
	httpCloseHandles(b)
	b.leaCell(x64.RCX, "httpU")
	a.Xor(x64.RDX, x64.RDX)
	a.MovStore(x64.RCX, 0, x64.RDX)
	b.epilogue()
}
