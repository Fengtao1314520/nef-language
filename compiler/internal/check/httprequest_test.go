// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

package check

import "testing"

// httprequest_test.go covers the checker surface of the new low-level `http.request`:
// the types of the seven positions, the last two positions are optional, and the two wrappers
// keep their shape.
//
// The actual send is in `internal/lower/httprequest_e2e_test.go`.

func TestHttpRequestSignature(t *testing.T) {
	expectOK(t, `let hs:list<string> = ["X-Nef: 甲"]
let b:Bytes = "甲".to_bytes()
let r:Response = http.request("POST", "http://127.0.0.1/", b, hs, 5000)
let s:Response = http.request("GET", "http://127.0.0.1/", null, hs, 5000, true, 1024)
let u:Response = http.request("GET", "http://127.0.0.1/")
console.print(r.status, s.status, u.status, length(b), length(hs))
`)
	// Body, headers, timeout, and the last two switches all have defaults, but omission must be
	// consecutive from the end.
	expectOK(t, `let r:Response = http.request("GET", "http://x/")
let s:Response = http.request("GET", "http://x/", null, [])
let t:Response = http.request("GET", "http://x/", null, [], 5000)
console.print(r.status, s.status, t.status)
`)
	expectErr(t, `let r:Response = http.request("GET")`,
		"request takes 7 argument(s), got 1")
	expectErr(t, `let r:Response = http.request("GET", "http://x/", null, [], 5000, false, 0, true)`,
		"request takes 7 argument(s), got 8")
	expectErr(t, `let r:Response = http.request("GET", "http://x/", null, [], 5000, 1024)`,
		"expected boolean, got int; types do not convert automatically")
	expectErr(t, `let r:Response = http.request(1, "http://x/")`,
		"expected string, got int; types do not convert automatically")
	expectErr(t, `let d:dict<string, string> = {}
let r:Response = http.request("GET", "http://x/", null, d)`,
		"expected list<string>, got dict<string, string>; types do not convert automatically")
	expectErr(t, `let r:Response = http.request("GET", "http://x/", null, [1])`,
		"expected list<string>, got list<int>; types do not convert automatically")
	expectErr(t, `let r:Response = http.request("GET", "http://x/", "甲")`,
		"expected Bytes, got string; types do not convert automatically")
	expectErr(t, `let r:Response = http.request("GET", "http://x/", null, [], "5000")`,
		"expected int, got string; types do not convert automatically")
	expectErr(t, `let r:Response = http.request("GET", "http://x/", null, [], 5000, false, "1024")`,
		"expected int, got string; types do not convert automatically")
	// Headers and body are only read once: after the call, the original names are still usable
	expectOK(t, `let hs:list<string> = ["X: 1"]
let b:Bytes = bytes.allocate(4)
let r:Response = http.request("POST", "http://x/", b, hs, 5000)
console.print(length(hs), length(b), r.status)
`)
}

// TestHttpWrappersKeepTheirShape pins the two wrappers: after the low-level one's parameters
// changed order, get is still "url, headers, timeout" three positions, post is still "url, body,
// headers, timeout" four positions, the last two have defaults; swapping the bottom to
// `http.request` does not change what the caller writes.
func TestHttpWrappersKeepTheirShape(t *testing.T) {
	expectOK(t, `let r:Response = http.get("http://x/")
let s:Response = http.post("http://x/", "甲".to_bytes())
console.print(r.status, s.status)
`)
	// The headers position can be written: an empty list and a few headers are both accepted
	expectOK(t, `let hs:list<string> = ["X-T: 1"]
let r:Response = http.get("http://x/", hs, 5000)
let s:Response = http.post("http://x/", "甲".to_bytes(), hs, 5000)
console.print(r.status, s.status, length(hs))
`)
	expectErr(t, `let r:Response = http.get("http://x/", [], 5000, 5000)`,
		"get takes 3 argument(s), got 4")
	expectErr(t, `let r:Response = http.post("http://x/", "甲")`,
		"expected Bytes, got string; types do not convert automatically")
}
