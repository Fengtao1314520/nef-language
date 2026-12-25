// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

package lower_test

import (
	"bytes"
	"compress/flate"
	"compress/gzip"
	"compress/zlib"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
)

// httprequest_e2e_test.go covers the low-level `http.request` and its two wrappers.
//
// The peer is still a server started with Go in this test process (`httptest`); requests do not
// leave the machine. TLS is in this time: the last one verifies the "ignore certificate error"
// switch, with the self-signed certificate generated on the spot by `httptest.NewTLSServer`.

// TestHttpRequestHeadersAndVerb: verifies that custom headers and method are actually sent: the
// server side records the method and two headers; a lowercase method is sent uppercase. The
// five-position form (last two omitted) and the seven-position form take the same path.
func TestHttpRequestHeadersAndVerb(t *testing.T) {
	var gotMethod, gotTrace, gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/thing" { // only record the first trip: the second is a different method, don't overwrite it
			gotMethod = r.Method
			gotTrace = r.Header.Get("X-Nef-Trace")
			gotAuth = r.Header.Get("Authorization")
		}
		_, _ = w.Write([]byte("ok"))
	}))
	defer srv.Close()
	got, code := run(t, `
let hs:list<string> = ["X-Nef-Trace: 42", "Authorization: Bearer abc123"]
let r:Response = http.request("delete", "`+urlOf(srv)+`/thing", null, hs, 5000)
console.print(r.status, text.from_bytes(r.body))
let s:Response = http.request("GET", "`+urlOf(srv)+`/again", null, hs, 5000, false, 0)
console.print(s.status, length(hs))
`)
	want := "200 ok\n200 2\n"
	if got != want || code != 0 {
		t.Fatalf("this trip is wrong:\n got %q code %d\nwant %q", got, code, want)
	}
	if gotMethod != "DELETE" || gotTrace != "42" || gotAuth != "Bearer abc123" {
		t.Fatalf("what the server sees is wrong: %s trace=%q auth=%q", gotMethod, gotTrace, gotAuth)
	}
}

// TestHttpWrappersCarryHeaders: pins the two newly added trailing headers on the wrappers: get
// and post can both send with auth headers; omitting that position means no headers at all (the
// old two/three-argument forms work as before).
func TestHttpWrappersCarryHeaders(t *testing.T) {
	var gotAuth, gotTrace string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" || r.Header.Get("X-Nef") != "" {
			gotAuth = r.Header.Get("Authorization")
			gotTrace = r.Header.Get("X-Nef")
		}
		_, _ = w.Write([]byte("ok"))
	}))
	defer srv.Close()
	got, code := run(t, `
let hs:list<string> = ["Authorization: Bearer tok9", "X-Nef: 7"]
let a:Response = http.get("`+urlOf(srv)+`/", [], 5000)
console.print(a.status)
let b:Response = http.get("`+urlOf(srv)+`/", hs, 5000)
console.print(b.status, length(hs))
let c:Response = http.post("`+urlOf(srv)+`/", "x".to_bytes(), hs, 5000)
console.print(c.status)
`)
	if code != 0 {
		t.Fatalf("this trip did not succeed: %q code %d", got, code)
	}
	if !strings.Contains(got, "200\n200 2\n200") {
		t.Fatalf("output is wrong: %q", got)
	}
	if gotAuth != "Bearer tok9" || gotTrace != "7" {
		t.Fatalf("封装没把头发出去：auth=%q trace=%q", gotAuth, gotTrace)
	}
}

// TestHttpRequestSevenVerbs recognizes all seven verbs, case-insensitively.
func TestHttpRequestSevenVerbs(t *testing.T) {
	for _, verb := range []string{"GET", "POST", "PUT", "DELETE", "PATCH", "HEAD", "OPTIONS"} {
		t.Run(verb, func(t *testing.T) {
			var got string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				got = r.Method
				_, _ = w.Write([]byte("v"))
			}))
			defer srv.Close()
			body := "null"
			if verb == "POST" || verb == "PUT" || verb == "PATCH" {
				body = `"甲".to_bytes()`
			}
			gotOut, code := run(t, `
let r:Response = http.request("`+strings.ToLower(verb)+`", "`+urlOf(srv)+`/", `+body+`, [], 5000)
console.print(r.status)
`)
			if code != 0 || !strings.Contains(gotOut, "200") {
				t.Fatalf("%s 这一趟没成：%q 码 %d", verb, gotOut, code)
			}
			if got != verb {
				t.Fatalf("写的是小写，服务器该看到 %s，实际 %q", verb, got)
			}
		})
	}
}

// TestHttpRequestUnknownVerb pins 10108: an unrecognized method raises on the spot with the written verb in the message.
func TestHttpRequestUnknownVerb(t *testing.T) {
	got, code := run(t, `
let r:Response = http.request("GETT", "http://127.0.0.1:9/", null, [], 5000)
console.print(r.status)
`)
	if code != 1 || !strings.Contains(got, "error (10108): method GETT is not supported") {
		t.Fatalf("方法不认得那一句不对：%q 码 %d", got, code)
	}
}

// TestHttpRequestHeaderLineChecked reports 10109 for each of three bad forms: no colon, an empty
// surrounding whitespace trimmed.
func TestHttpRequestHeaderLineChecked(t *testing.T) {
	cases := []struct {
		name, src, want string
	}{
		{"没有冒号", `["Accept: application/json", "没有冒号的一行"]`,
			"error (10109): line 2: expected header as name: value"},
		{"名字为空", `[": 值"]`,
			"error (10109): line 1: expected header as name: value"},
		{"名字全是空白", `["   : 值"]`,
			"error (10109): line 1: expected header as name: value"},
		{"含换行", `["X: 1\nX-Extra: 2"]`,
			"error (10109): line 1: expected header as name: value"},
		{"含回车", `["X: 1\u000DX-Extra: 2"]`,
			"error (10109): line 1: expected header as name: value"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, code := run(t, `
let hs:list<string> = `+c.src+`
let r:Response = http.request("GET", "http://127.0.0.1:9/", null, hs, 5000)
console.print(r.status)
`)
			if code != 1 || !strings.Contains(got, c.want) {
				t.Fatalf("得到 %q 码 %d，要含 %q", got, code, c.want)
			}
		})
	}
}

// TestHttpRequestHeaderTrimmed checks which spelling the server receives after whitespace is trimmed.
func TestHttpRequestHeaderTrimmed(t *testing.T) {
	var got string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Get("X-Nef-Trace")
		_, _ = w.Write([]byte("ok"))
	}))
	defer srv.Close()
	gotOut, code := run(t, `
let hs:list<string> = ["  X-Nef-Trace :  42  "]
let r:Response = http.request("GET", "`+urlOf(srv)+`/", null, hs, 5000)
console.print(r.status)
`)
	if code != 0 || !strings.Contains(gotOut, "200") || got != "42" {
		t.Fatalf("空白没去掉：%q 码 %d，服务器收到 %q", gotOut, code, got)
	}
}

// TestHttpRequestNullHeaderElem checks that a null element in the list is rejected before a null pointer is handed to the system.
func TestHttpRequestNullHeaderElem(t *testing.T) {
	got, code := run(t, `
let hs:list<string> = []
hs.add(null)
let r:Response = http.request("GET", "http://127.0.0.1:9/", null, hs, 5000)
console.print(r.status)
`)
	if code != 1 || !strings.Contains(got, "error (10092): accessing a member or calling a method on an empty handle") {
		t.Fatalf("空头那一条要先挡下来：%q 码 %d", got, code)
	}
}

// TestHttpRequestMaxBody raises 10106 above the limit with both numbers; a limit of 0 accepts
// everything, and a negative limit raises 10107.
func TestHttpRequestMaxBody(t *testing.T) {
	const n = 20000
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		buf := make([]byte, n)
		for i := range buf {
			buf[i] = byte(i%251 + 1)
		}
		_, _ = w.Write(buf)
	}))
	defer srv.Close()
	u := urlOf(srv)

	got, code := run(t, `
let r:Response = http.request("GET", "`+u+`/", null, [], 10000, false, 1000)
console.print(r.status)
`)
	if code != 1 || !strings.Contains(got, "error (10106): response exceeds the size limit (limit 1000, received ") {
		t.Fatalf("超上限那一句不对：%q 码 %d", got, code)
	}

	got, code = run(t, `
let r:Response = http.request("GET", "`+u+`/", null, [], 10000)
console.print(r.status, length(r.body))
`)
	if code != 0 || got != "200 "+strconv.Itoa(n)+"\n" {
		t.Fatalf("上限省掉就是全部收下：%q 码 %d", got, code)
	}

	got, code = run(t, `
let r:Response = http.request("GET", "`+u+`/", null, [], 10000, false, 0)
console.print(length(r.body))
`)
	if code != 0 || got != strconv.Itoa(n)+"\n" {
		t.Fatalf("上限写 0 也是全部收下：%q 码 %d", got, code)
	}

	got, code = run(t, `
let r:Response = http.request("GET", "`+u+`/", null, [], 10000, false, -1)
console.print(r.status)
`)
	if code != 1 || !strings.Contains(got, "error (10107): the response size limit cannot be negative") {
		t.Fatalf("负上限那一句不对：%q 码 %d", got, code)
	}

	// Exactly at the limit is not over
	got, code = run(t, `
let r:Response = http.request("GET", "`+u+`/", null, [], 10000, false, `+strconv.Itoa(n)+`)
console.print(length(r.body))
`)
	if code != 0 || got != strconv.Itoa(n)+"\n" {
		t.Fatalf("正好等于上限该收下：%q 码 %d", got, code)
	}
}

// TestHttpRequestGzip checks that with automatic decompression a compressed response yields the uncompressed content.
// The server always compresses, so this does not depend on the caller setting Accept-Encoding.
func TestHttpRequestGzip(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Encoding", "gzip")
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		gz := gzip.NewWriter(w)
		_, _ = gz.Write([]byte("压缩过的正文 甲"))
		_ = gz.Close()
	}))
	defer srv.Close()
	got, code := run(t, `
let r:Response = http.request("GET", "`+urlOf(srv)+`/", null, [], 5000)
console.print(r.status, text.from_bytes(r.body))
`)
	if code != 0 || !strings.Contains(got, "200 压缩过的正文 甲") {
		t.Fatalf("压缩应答没解开：%q 码 %d", got, code)
	}
}

// TestHttpRequestDeflateZlib: the server sends zlib-wrapped deflate, as most servers do.
// winhttp only accepts raw deflate, so this form is unwrapped by @http_inflate itself.
func TestHttpRequestDeflateZlib(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Encoding", "deflate")
		var buf bytes.Buffer
		zw := zlib.NewWriter(&buf)
		_, _ = zw.Write([]byte("zlib 包裹的正文 乙"))
		_ = zw.Close()
		_, _ = w.Write(buf.Bytes())
	}))
	defer srv.Close()
	got, code := run(t, `
let r:Response = http.get("`+urlOf(srv)+`/", [], 5000)
console.print(r.status, text.from_bytes(r.body))
`)
	if code != 0 || !strings.Contains(got, "200 zlib 包裹的正文 乙") {
		t.Fatalf("zlib 包裹的 deflate 没解开：%q 码 %d", got, code)
	}
}

// TestHttpRequestDeflateRaw checks that unwrapped raw deflate is accepted too.
func TestHttpRequestDeflateRaw(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Encoding", "deflate")
		var buf bytes.Buffer
		fw, _ := flate.NewWriter(&buf, flate.DefaultCompression)
		_, _ = fw.Write([]byte("raw deflate 的正文 丙"))
		_ = fw.Close()
		_, _ = w.Write(buf.Bytes())
	}))
	defer srv.Close()
	got, code := run(t, `
let r:Response = http.get("`+urlOf(srv)+`/", [], 5000)
console.print(r.status, text.from_bytes(r.body))
`)
	if code != 0 || !strings.Contains(got, "200 raw deflate 的正文 丙") {
		t.Fatalf("raw deflate 没解开：%q 码 %d", got, code)
	}
}

// for byte after http.get decompresses it.
func TestHttpRequestDeflateBig(t *testing.T) {
	var sb strings.Builder
	for i := 0; i < 500; i++ {
		sb.WriteString("第 " + strconv.Itoa(i) + " 行 甲乙丙丁戊己庚辛壬癸\n")
	}
	want := sb.String()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Encoding", "deflate")
		var buf bytes.Buffer
		zw := zlib.NewWriter(&buf)
		_, _ = zw.Write([]byte(want))
		_ = zw.Close()
		_, _ = w.Write(buf.Bytes())
	}))
	defer srv.Close()
	got, code := run(t, `
let r:Response = http.get("`+urlOf(srv)+`/", [], 8000)
console.print(r.status, length(r.body))
`)
	if code != 0 || !strings.Contains(got, "200 "+strconv.Itoa(len(want))) {
		t.Fatalf("大 deflate 正文长度不对：%q 码 %d（要 %d 字节）", got, code, len(want))
	}
}

// after decompression also raises 10106.
func TestHttpRequestDeflateOverLimit(t *testing.T) {
	body := strings.Repeat("甲", 5000) // 15,000 bytes after decompression
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Encoding", "deflate")
		var buf bytes.Buffer
		zw := zlib.NewWriter(&buf)
		_, _ = zw.Write([]byte(body))
		_ = zw.Close()
		_, _ = w.Write(buf.Bytes())
	}))
	defer srv.Close()
	got, code := run(t, `
let r:Response = http.request("GET", "`+urlOf(srv)+`/", null, [], 5000, false, 100)
console.print(r.status)
`)
	if code != 1 || !strings.Contains(got, "error (10106): response exceeds the size limit") {
		t.Fatalf("解开后超上限该抛 10106：%q 码 %d", got, code)
	}
}

// TestHttpRequestDeflateCorrupt: Content-Encoding says deflate but the body is garbage, so 10113 is raised.
func TestHttpRequestDeflateCorrupt(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Encoding", "deflate")
		_, _ = w.Write([]byte{0xFF, 0xFE, 0xFD, 0xFC, 0xFB, 0xFA})
	}))
	defer srv.Close()
	got, code := run(t, `
let r:Response = http.get("`+urlOf(srv)+`/", [], 5000)
console.print(r.status)
`)
	if code != 1 || !strings.Contains(got, "error (10113): cannot decompress the response body") {
		t.Fatalf("解不开该抛 10113：%q 码 %d", got, code)
	}
}

// TestHttpRequestRedirectCredentials checks that supplying a credentials header disables automatic
// following and returns the 30x unchanged; requests without those three headers still follow to the end.
func TestHttpRequestRedirectCredentials(t *testing.T) {
	var hits int32
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		_, _ = w.Write([]byte("到了"))
	}))
	defer target.Close()
	from := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, urlOf(target)+"/final", http.StatusFound)
	}))
	defer from.Close()

	got, code := run(t, `
let hs:list<string> = ["Authorization: Bearer token-alpha"]
let r:Response = http.request("GET", "`+urlOf(from)+`/start", null, hs, 5000)
console.print(r.status)
`)
	if code != 0 || got != "302\n" {
		t.Fatalf("带凭据头该拿到 302：%q 码 %d", got, code)
	}
	if atomic.LoadInt32(&hits) != 0 {
		t.Fatalf("带凭据头不该跟到另一台：对面被打了 %d 次", atomic.LoadInt32(&hits))
	}

	got, code = run(t, `
let r:Response = http.request("GET", "`+urlOf(from)+`/start", null, ["X-Nef: 1"], 5000)
console.print(r.status, text.from_bytes(r.body))
`)
	if code != 0 || got != "200 到了\n" {
		t.Fatalf("不带凭据头该跟随到底：%q 码 %d", got, code)
	}
	if atomic.LoadInt32(&hits) != 1 {
		t.Fatalf("不带凭据头该跟过去一次：实际 %d 次", atomic.LoadInt32(&hits))
	}
}

// in the sixth slot allows it.
func TestHttpRequestIgnoreCert(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("加密的"))
	}))
	defer srv.Close()

	got, code := run(t, `
let r:Response = http.request("GET", "`+srv.URL+`/", null, [], 8000, true)
console.print(r.status, text.from_bytes(r.body))
`)
	if code != 0 || got != "200 加密的\n" {
		t.Fatalf("忽略证书错误那一次没成：%q 码 %d", got, code)
	}

	got, code = run(t, `
let r:Response = http.request("GET", "`+srv.URL+`/", null, [], 8000)
console.print(r.status)
`)
	if code != 1 || !strings.Contains(got, "error (10101): cannot connect to this address") {
		t.Fatalf("默认该拒证书：%q 码 %d", got, code)
	}
}

// TestHttpRequestPostBody checks that the low-level body path and the `http.post` wrapper are the
// same code: the server echoes the bytes it received and both ends agree.
func TestHttpRequestPostBody(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		_, _ = w.Write(body)
	}))
	defer srv.Close()
	got, code := run(t, `
let msg:Bytes = "甲乙丙".to_bytes()
let r:Response = http.request("POST", "`+urlOf(srv)+`/echo", msg, ["Content-Type: application/octet-stream"], 5000)
let s:Response = http.post("`+urlOf(srv)+`/echo", msg, [], 5000)
console.print(r.status, text.from_bytes(r.body), length(msg))
console.print(s.status, text.from_bytes(s.body))
`)
	want := "200 甲乙丙 9\n200 甲乙丙\n"
	if got != want || code != 0 {
		t.Fatalf("底层与封装该答同一段字节：\n got %q 码 %d\nwant %q", got, code, want)
	}
}

// TestHttpRequestUrlPortWithoutPath pins a found defect: when a URL has a port but no path, the
// splitting code takes atColon → digStop → cut and never assigns the path-start slot, so it reads
// characters. Two consecutive requests in a loop hit it most easily.
func TestHttpRequestUrlPortWithoutPath(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("路径是 " + r.URL.Path))
	}))
	defer srv.Close()
	got, code := run(t, `
let total:int = 0
for (i:int from 0 until 3) {
    let r:Response = http.get("`+urlOf(srv)+`", [], 5000)
    total = total + r.status
    console.print(text.from_bytes(r.body))
}
console.print(total)
`)
	want := "路径是 /\n路径是 /\n路径是 /\n600\n"
	if got != want || code != 0 {
		t.Fatalf("带端口不带路径该补一个斜杠：\n got %q 码 %d\nwant %q", got, code, want)
	}
}

// TestHttpArgTempsReclaimedAtSentenceEnd pins ownership of "intermediate values handed into a group
// function": body, header list, and URL are read once at run time, after which the caller is the sole
// holder and they should be destroyed at end of statement.
// This spot used to leak: `http.post(url, "a".to_bytes(), ms)` left a 24-byte block per round
// (HEAD measured 24.0 bytes per round for the same shape). The rule reuses the one for `dict.add`
// destruction), rather than adding a separate HTTP rule.
func TestHttpArgTempsReclaimedAtSentenceEnd(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		_, _ = w.Write([]byte("0123456789"))
	}))
	defer srv.Close()
	cases := []struct{ name, src string }{
		{"封装的正文是当场造的", `
for (i:int from 0 until @N@) {
    let r:Response = http.post("@URL@", "甲".to_bytes(), [], 5000)
    total = total + r.status
}`},
		{"底层的正文与头都是当场造的", `
for (i:int from 0 until @N@) {
    let r:Response = http.request("POST", "@URL@", "甲".to_bytes(), ["X-Nef: 1"], 5000)
    total = total + r.status
}`},
		{"网址是当场拼出来的", `
for (i:int from 0 until @N@) {
    let r:Response = http.get("@URL@" + "/", [], 5000)
    total = total + r.status
}`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			src := "let total:int = 0\n" + strings.ReplaceAll(c.src, "@URL@", urlOf(srv)) + "\nconsole.print(total)\n"
			per := heapSlope(t, src)
			t.Logf("%-26s 每轮 %8.1f 字节", c.name, per)
			if per >= 2 {
				t.Fatalf("交进组函数的中间值每轮漏了 %.1f 字节", per)
			}
		})
	}
}

// TestHttpRequestSlope checks ownership: each round sends one request with headers and destroys the
// temporary blocks that should be dismantled at end of statement.
// The body uses a name rather than an expression like `"a".to_bytes()`: the latter leaks 24 bytes
// per round in `http.post` even before this case (HEAD measured 24.0 bytes per round for the same
// shape) and belongs to the intermediate-value ledger, not this test - here only header temporaries and the two `Response` fields matter.
func TestHttpRequestSlope(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body) // read the body fully: otherwise the server closes this connection early
		_, _ = w.Write([]byte("0123456789"))
	}))
	defer srv.Close()
	tmpl := `
let msg:Bytes = "甲".to_bytes()
let total:int = 0
for (i:int from 0 until @N@) {
    let hs:list<string> = ["X-Nef: 1", "Accept: text/plain"]
    let r:Response = http.request("POST", "@URL@", msg, hs, 5000)
    total = total + r.status + length(r.body) + length(r.headers)
}
console.print(total)
`
	src := strings.ReplaceAll(tmpl, "@URL@", urlOf(srv))
	per := heapSlope(t, src)
	t.Logf("每一圈带着头发一次请求                      每圈 %8.1f 字节", per)
	if per >= 2 {
		t.Fatalf("句尽头该拆的那些每轮漏了 %.1f 字节", per)
	}
}

// TestHttpPaddedStructBodyAcrossProfiles brings a reported failure onto this machine: two profiles
// run in sequence, each logging in once and then sending a batch of GETs with n and heartbeat POSTs,
// with bodies built from structs by `json.from_value`; the returned JSON is parsed, fields are read,
// and values are taken. Both structs have narrow fields (`{boolean, int, boolean, string}` and a
// nine-field heartbeat DTO) whose width sum is smaller than the aligned layout, so a block built at
// the sum runs past its end into the next block's header (see the `BlockSize` comment in
// `internal/check/layout.go`), and the process exits at some call boundary with `0xC0000005` or `0xC0000409` and no message.
// This deserves its own case: `TestStructNarrowPadKeepsItsBlock` only pins printing, copying, and
// `json.from_value`, never sending a struct over the network; the reported crash was on the combined
// HTTP + JSON + cleanup path, where the heap neighbor is a response body or tree node, so the damage
// and the moment it shows up differ (it takes several rounds to fail).
func TestHttpPaddedStructBodyAcrossProfiles(t *testing.T) {
	var beats int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/hb" {
			atomic.AddInt32(&beats, 1)
			_, _ = w.Write([]byte(`{"code":0,"ok":true}`))
			return
		}
		n := r.URL.Query().Get("n")
		if n == "" {
			n = "0"
		}
		_, _ = w.Write([]byte(`{"code":0,"seq":` + n + `,"owner":"sim"}`))
	}))
	defer srv.Close()

	src := `
struct Login {
    instance:int
    sessionUuid:string
    id:string
    password:string
    isMTLogin:boolean
    loginTime:string
}

struct Heartbeat {
    ip:string
    sessionUuid:string
    userInstance:int
    timeStamp:string
    pageVisible:boolean
    count:int
    isFallback:boolean
    tabOwnerId:string
    tabOwnerGeneration:string
}

method body_of<Value>(value:Value):string {
    return json.from_value(value).to_json()
}

method run_one(name:string, n_cases:int):int {
    let fails:int = 0
    let lg:Login = Login {
        instance: 1,
        sessionUuid: name,
        id: "002",
        password: "1234",
        isMTLogin: false,
        loginTime: "1794886000"
    }
    if (length(body_of(lg)) == 0) {
        fails = fails + 1
    }
    for (i:int from 0 until n_cases) {
        let r:Response = http.get("@URL@/status?n=" + number.to_string(i), [], 5000)
        if (r.status != 200) {
            fails = fails + 1
        }
        let doc:Json = json.parse(text.from_bytes(r.body))
        if (doc == null) {
            fails = fails + 1
        } else {
            if (doc["seq"].to_int(-1) != i) {
                fails = fails + 1
            }
            let owner:Json = doc.take("owner")
            if (owner.to_text() != "sim") {
                fails = fails + 1
            }
        }
        if (i % 3 == 0) {
            let hb:Heartbeat = Heartbeat {
                ip: "127.0.0.1",
                sessionUuid: name,
                userInstance: 1,
                timeStamp: "1795000000000",
                pageVisible: true,
                count: i,
                isFallback: false,
                tabOwnerId: "owner",
                tabOwnerGeneration: "1"
            }
            let hb_body:Json = json.from_value(hb)
            let hr:Response = http.post("@URL@/hb", hb_body, [], 5000)
            if (hr.status != 200) {
                fails = fails + 1
            }
            let back:Json = json.parse(text.from_bytes(hr.body))
            if (back == null) {
                fails = fails + 1
            } else {
                if (back["ok"].to_boolean(false) == false) {
                    fails = fails + 1
                }
            }
        }
    }
    return fails
}

let first:int = run_one("primary", 4)
console.print("profile 1:", first)
let second:int = run_one("secondary", 2)
console.print("profile 2:", second)
console.print("done")
`
	got, code := run(t, strings.ReplaceAll(src, "@URL@", urlOf(srv)))
	want := "profile 1: 0\nprofile 2: 0\ndone\n"
	if got != want || code != 0 {
		t.Fatalf("两个 profile 走完这一趟不对：\n got %q 码 %d\nwant %q", got, code, want)
	}
	if n := atomic.LoadInt32(&beats); n != 3 {
		t.Fatalf("心跳 POST 收到 %d 次，要 3 次（第一个 profile 两次、第二个一次）", n)
	}
}
