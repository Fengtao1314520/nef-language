// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

package lower_test

import (
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"neflang.org/nf/internal/ir"
)

// http_e2e_test.go covers the `http` group members: the HTTP client goes through winhttp.
//
// The peer is fixed to an HTTP server started with Go in this test process (`httptest`); requests
// do not leave the machine: accessing the external network requires writing same-day data to a
// file and setting an offline switch to be reliable, and what this layer verifies is whether it
// itself is connected, where the status code/headers/body three items each come from, and whether
// those three kinds of handles are all closed cleanly.
// The TLS path (https) is not in this test's scope: the local server needs a certificate, and
// certificate-related matters will be handled together after 1.0.

// urlOf returns the httptest server's address, which can be written directly into a Nef string
// literal.
func urlOf(srv *httptest.Server) string { return srv.URL }

// TestHttpGet: verifies the three return items: status code is a number, body is a whole block of
// bytes, headers are one per line.
//
// Header lines are returned as-is ("name: value"); the test only checks "this line exists", does
// not compare line order, and does not compare the Date value - order and date are decided by the
// server, and hard-coding them would become a comparison dependent on environment state.
func TestHttpGet(t *testing.T) {
	var gotPath, gotMethod string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath, gotMethod = r.URL.RequestURI(), r.Method
		w.Header().Set("X-Nef-Test", "nef")
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = w.Write([]byte("pong 乙"))
	}))
	defer srv.Close()
	got, code := run(t, `
let r:Response = http.get("`+urlOf(srv)+`/hello", [], 5000)
console.print(r.status, text.from_bytes(r.body), length(r.body))
console.print(r.headers.index_of("X-Nef-Test: nef") >= 0, length(r.headers) >= 2)
console.print(r)
`)
	lines := strings.Split(strings.TrimRight(got, "\n"), "\n")
	if code != 0 || len(lines) != 3 {
		t.Fatalf("GET trip is wrong:\n got %q code %d\nwant three lines", got, code)
	}
	if lines[0] != "200 pong 乙 8" || lines[1] != "true true" {
		t.Fatalf("first two lines are wrong: %q", got)
	}
	if !strings.Contains(lines[2], "Response") || !strings.Contains(lines[2], "200") {
		t.Fatalf("third line should say it is a Response with the status code, per the built-in struct print form: %q", lines[2])
	}
	if gotPath != "/hello" || gotMethod != "GET" {
		t.Fatalf("what the server sees for this trip is wrong: %s %s", gotMethod, gotPath)
	}
}

// TestHttpPostEcho: verifies the byte block sent out: the body enters the server as-is, the
// method is POST.
// The server returns the received bytes as-is, so the "sent amount" and "received amount" match
// on both ends.
func TestHttpPostEcho(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = w.Write(body)
	}))
	defer srv.Close()
	got, code := run(t, `
let msg:Bytes = "甲乙丙".to_bytes()
let r:Response = http.post("`+urlOf(srv)+`/echo", msg, [], 5000)
console.print(r.status, length(msg), length(r.body), text.from_bytes(r.body))
console.print(r.body[0], r.body[8])
`)
	// The first UTF-8 byte of one non-ASCII character is 231, the last byte of another is 153: take one byte from
	// each end; if what is sent and what is answered back do not match, it will be caught on the
	// spot.
	want := "200 9 9 甲乙丙\n231 153\n"
	if got != want || code != 0 {
		t.Fatalf("POST 这一趟不对：\n got %q 码 %d\nwant %q", got, code, want)
	}
}

// TestHttpBigBody checks body-buffer doubling: one receive is 4,096 bytes and the reply is larger
// check compares end bytes and total length, and a missed or duplicated move fails on the spot.
func TestHttpBigBody(t *testing.T) {
	const n = 200000
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/octet-stream")
		buf := make([]byte, n)
		for i := range buf {
			buf[i] = byte(i % 251)
		}
		buf[0] = 7
		buf[n-1] = 211
		_, _ = w.Write(buf)
	}))
	defer srv.Close()
	got, code := run(t, `
let r:Response = http.get("`+urlOf(srv)+`/big", [], 10000)
console.print(r.status, length(r.body), r.body[0], r.body[`+strconv.Itoa(n-1)+`])
console.print(r.body[4096], r.body[8192])
`)
	// The four values follow `i % 251`: 4,096 − 251×16 = 80 and 8,192 − 251×32 = 160,
	// while byte zero and the last byte were deliberately changed to 7 and 211.
	// A wrong move across a buffer boundary, a missing move, or a duplicate changes the values.
	want := "200 200000 7 211\n80 160\n"
	if got != want || code != 0 {
		t.Fatalf("大正文这一趟不对：\n got %q 码 %d\nwant %q", got, code, want)
	}
}

// TestHttpTwoInARow checks the lifetime of three handles: two consecutive requests each open and
// close their own. If the first was not fully closed before the second began, the second would use
// a stale handle - @http_begin first closes any leftover handle from the previous request to prevent that; this test checks that both requests succeed.
func TestHttpTwoInARow(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Echo the decoded path and query string separately: both must be present to confirm that "the part after the question mark was sent".
		w.Write([]byte(r.URL.Path))
		if r.URL.RawQuery != "" {
			w.Write([]byte("?" + r.URL.RawQuery))
		}
	}))
	defer srv.Close()
	got, code := run(t, `
let a:Response = http.get("`+urlOf(srv)+`/一", [], 5000)
let b:Response = http.get("`+urlOf(srv)+`/二?x=1", [], 5000)
console.print(a.status, text.from_bytes(a.body))
console.print(b.status, text.from_bytes(b.body), length(b.headers) >= 1)
`)
	want := "200 /一\n200 /二?x=1 true\n"
	if got != want || code != 0 {
		t.Fatalf("连着两次不对：\n got %q 码 %d\nwant %q", got, code, want)
	}
}

// TestHttpCodes checks how winhttp errors map into the 10100 band:
// three cases hit one code each, and every message carries the raw system error number.
func TestHttpCodes(t *testing.T) {
	// The host-name case does not use *.invalid: this machine's DNS maps nonexistent domains to
	// 198.18.0.x, so resolution succeeds. A host name starting with a hyphen is accepted by winhttp's
	// URL parser, and name resolution then fails consistently (12007 → 10103), independent of local DNS setup.
	badName := "-nef-no-such-host"
	cases := []struct {
		name, src, want string
	}{
		{"家族不认", `let r:Response = http.get("ftp://nef.invalid/x", [], 2000)`,
			"error (10104): this address or port is not usable"},
		{"empty URL", `let r:Response = http.get("", [], 2000)`,
			"error (10104): this address or port is not usable"},
		{"主机名解析不到", `let r:Response = http.get("http://` + badName + `/", [], 5000)`,
			"error (10103): cannot resolve http://" + badName + "/ (this address)"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, code := run(t, c.src+"\n")
			if code != 1 || !strings.Contains(got, c.want) {
				t.Fatalf("得到 %q 码 %d，要含 %q", got, code, c.want)
			}
			if !strings.Contains(got, "(system code ") {
				t.Fatalf("消息里要带上系统给的原号码：%q", got)
			}
		})
	}
}

// TestHttpTimeout checks that the timeout covers four phases (`net.connect` covers only connect and
// transfer, since `getaddrinfo` has no timeout; here `WinHttpSetTimeouts` covers resolution, connect,
// send, and receive): the server accepts but sends nothing, so 10102 must be raised at the given milliseconds.
func TestHttpTimeout(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("起不来：%v", err)
	}
	defer l.Close()
	port := l.Addr().(*net.TCPAddr).Port
	done := make(chan struct{})
	go func() {
		defer close(done)
		c, aerr := l.Accept()
		if aerr != nil {
			return
		}
		// Neither side reads or replies; close after eight seconds - the peer connects only once in this test
		time.Sleep(8 * time.Second)
		_ = c.Close()
	}()
	got, code := run(t, `
let r:Response = http.get("http://127.0.0.1:`+strconv.Itoa(port)+`/", [], 500)
console.print(r.status)
`)
	if code != 1 || !strings.Contains(got, "error (10102): timed out waiting for a reply") {
		t.Fatalf("超时那一条不对：\n got %q 码 %d", got, code)
	}
	// deferred close of the listening handle handles cleanup.
}

// TestHttpSlope checks ownership of `Response` and its two members: one request per round, result
// caught, and at end of statement the `body` bytes should be destroyed and the `headers` list
// released with its slots. Extra bytes per round should be 0, measured like `TestHeapSlopeHandles`
// (200 rounds versus 5,000 rounds).
// The peer is a local `httptest` server: this checks the memory ledger, not the network itself.
func TestHttpSlope(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Nef-One", "1")
		_, _ = w.Write([]byte("0123456789"))
	}))
	defer srv.Close()
	tmpl := `
let total:int = 0
for (i:int from 0 until @N@) {
    let r:Response = http.get("@URL@", [], 5000)
    total = total + r.status + length(r.body) + length(r.headers)
}
console.print(total)
`
	src := strings.ReplaceAll(tmpl, "@URL@", urlOf(srv))
	per := heapSlope(t, src)
	t.Logf("每一圈发一次请求                        每圈 %8.1f 字节", per)
	if per >= 2 {
		t.Fatalf("句尽头该拆的那些每圈漏了 %.1f 字节", per)
	}
}

// TestHttpNullUrlIsGuarded checks both static checking and run time: the URL slot is a reference
// type, so passing null to make a request raises 10092 rather than handing a null pointer to the system.
func TestHttpNullUrlIsGuarded(t *testing.T) {
	got, code := run(t, `
let u:string = null
let r:Response = http.get(u, [], 1000)
console.print(r.status)
`)
	if code != 1 || !strings.Contains(got, "error (10092): null reference dereference") {
		t.Fatalf("空网址要先挡下来：%q 码 %d", got, code)
	}
}

// TestHTTPRequestOptionalArguments pins the trailing defaults of http.request. The checker
// fills them in, but lowering indexes the call-site slice: omitting body, headers or the
// switches used to panic the compiler instead of producing a program. Build only - running
// would need a server.
// TestHTTPDefaultTimeout pins the documented 30000 ms default at the IR level: the runtime
// reads 0 as "no timeout", so passing 0 for an omitted argument silently removed the limit.
func TestHTTPDefaultTimeout(t *testing.T) {
	for _, call := range []string{
		`let r: Response = http.get("http://127.0.0.1:1/")`,
		`let r: Response = http.post("http://127.0.0.1:1/", null)`,
		`let r: Response = http.request("GET", "http://127.0.0.1:1/")`,
	} {
		dump := ir.Dump(progOf(t, call+"\nconsole.print(r.status)\n"))
		found := false
		for _, line := range strings.Split(dump, "\n") {
			if strings.Contains(line, "@http_begin") && strings.Contains(line, "30000") {
				found = true
			}
		}
		if !found {
			t.Errorf("省略超时的 %s 没有传 30000：\n%s", call, dump)
		}
	}
}

func TestHTTPRequestOptionalArguments(t *testing.T) {
	for _, call := range []string{
		`let r: Response = http.request("GET", "http://127.0.0.1:1/")`,
		`let r: Response = http.request("GET", "http://127.0.0.1:1/", null)`,
		`let r: Response = http.request("GET", "http://127.0.0.1:1/", null, [])`,
		`let r: Response = http.request("GET", "http://127.0.0.1:1/", null, [], 1000)`,
		`let r: Response = http.request("GET", "http://127.0.0.1:1/", null, [], 1000, false)`,
		`let r: Response = http.request("GET", "http://127.0.0.1:1/", null, [], 1000, false, 0)`,
	} {
		build(t, call+"\nconsole.print(r.status)\n")
	}
}
