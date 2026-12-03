// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

package lower_test

import (
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
)

// httpstream_e2e_test.go covers the streaming HTTP handle: multiple read rounds,
// header queries on an open stream, explicit close, stale handles and scope-exit
// cleanup. The peer is a local httptest server, so no external network is used.

func streamServer(t *testing.T, n int) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Add("X-Nef-Multi", "first")
		w.Header().Add("X-Nef-Multi", "second")
		buf := make([]byte, n)
		for i := range buf {
			buf[i] = byte(i % 251)
		}
		_, _ = w.Write(buf)
	}))
}

func TestHttpStreamChunkedRead(t *testing.T) {
	const n = 10000
	srv := streamServer(t, n)
	defer srv.Close()
	got, code := run(t, `
let s:HttpStream = http.stream("`+urlOf(srv)+`/chunks", [], 5000)
let total:int = 0
let rounds:int = 0
let first:int = -1
let last:int = -1
while (rounds < 100) {
    let part:Bytes = s.read(4096)
    if (length(part) == 0) { break }
    if (first < 0) { first = part[0] }
    last = part[length(part) - 1]
    total = total + length(part)
    rounds = rounds + 1
}
console.print(total, rounds >= 3, first, last)
`)
	want := strconv.Itoa(n) + " true 0 " + strconv.Itoa((n-1)%251) + "\n"
	if code != 0 || got != want {
		t.Fatalf("chunked read failed:\n got %q code %d\nwant %q", got, code, want)
	}
}

func TestHttpStreamHeaders(t *testing.T) {
	srv := streamServer(t, 3)
	defer srv.Close()
	got, code := run(t, `
let s:HttpStream = http.stream("`+urlOf(srv)+`/", [], 5000)
let all:list<string> = s.header_all("x-nef-multi")
console.print(s.header("X-NEF-MULTI"), length(all), all[0], all[1], s.header("no-such") == null)
s.close()
`)
	want := "first 2 first second true\n"
	if code != 0 || got != want {
		t.Fatalf("stream header lookup failed:\n got %q code %d\nwant %q", got, code, want)
	}
}

func TestHttpStreamCloseAndStaleHandle(t *testing.T) {
	srv := streamServer(t, 5)
	defer srv.Close()
	got, code := run(t, `
let s:HttpStream = http.stream("`+urlOf(srv)+`/", [], 5000)
s.close()
console.print("closed")
`)
	if code != 0 || got != "closed\n" {
		t.Fatalf("explicit close should succeed: %q code %d", got, code)
	}
	got, code = run(t, `
let s:HttpStream = http.stream("`+urlOf(srv)+`/", [], 5000)
s.close()
s.close()
`)
	if code != 1 || !strings.Contains(got, "error (10120): this HTTP stream is closed or no longer valid") {
		t.Fatalf("second close must raise 10120: %q code %d", got, code)
	}
}

func TestHttpStreamScopeCleanup(t *testing.T) {
	srv := streamServer(t, 32)
	defer srv.Close()
	src := strings.ReplaceAll(`
let total:int = 0
for (i:int from 0 until @N@) {
    let s:HttpStream = http.stream("@URL@", [], 5000)
    total = total + length(s.read(64))
}
console.print(total)
`, "@URL@", urlOf(srv))
	per := heapSlope(t, src)
	t.Logf("每圈开一个流并读完                      每圈 %8.1f 字节", per)
	if per >= 2 {
		t.Fatalf("scope exit leaked %.1f bytes per round", per)
	}
}
