// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

package lower_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// header_e2e_test.go covers the two built-in Response query members: case-insensitive
// lookup, missing headers, and every value of a repeated header.
func TestResponseHeaderLookup(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Add("X-Nef-Case", "mixed-case")
		w.Header().Add("X-Nef-Multi", "first")
		w.Header().Add("X-Nef-Multi", "second")
		w.Header().Set("Content-Type", "text/plain")
		_, _ = w.Write([]byte("ok"))
	}))
	defer srv.Close()
	got, code := run(t, `
let r:Response = http.get("`+urlOf(srv)+`/", [], 5000)
let all:list<string> = r.header_all("x-nef-multi")
console.print(r.header("X-NEF-CASE"), r.header("x-nef-case"), r.header("no-such-header") == null)
console.print(length(all), all[0], all[1], length(r.header_all("no-such-header")), r.header("x-nef-multi"))
`)
	want := "mixed-case mixed-case true\n2 first second 0 first\n"
	if code != 0 || got != want {
		t.Fatalf("header lookup failed:\n got %q code %d\nwant %q", got, code, want)
	}
	if !strings.Contains(got, "mixed-case") {
		t.Fatalf("unexpected output: %q", got)
	}
}
