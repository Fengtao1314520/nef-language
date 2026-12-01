// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

package check

import "testing"

// net_test.go covers the checker surface of the `net` group:
// the signatures of the two group functions, the ownership rejection rules for the two handle
// kinds, and where a null handle is legal.
//
// This only covers the "said at the checker stage" rules; the actual run end-to-end is in
// `internal/lower/net_e2e_test.go`.

func TestNetFuncSignatures(t *testing.T) {
	expectOK(t, `let s:Socket = net.connect("127.0.0.1", 80, 3000)
let l:Listener = net.listen(8080)
let a:Socket = l.accept()
let m:Bytes = "hi".to_bytes()
console.print(s.send(m), s.recv_into(bytes.allocate(8)))
a.close()
s.close()
l.close()
`)
	// The timeout position cannot be omitted: there are no threads, so a connection must have a
	// deadline
	expectErr(t, `let s:Socket = net.connect("127.0.0.1", 80)`,
		"connect takes 3 arguments, got 2")
	// Port and timeout are both integers; text cannot be mixed in
	expectErr(t, `let s:Socket = net.connect("127.0.0.1", "80", 3000)`,
		"expected int, got string; types do not convert automatically")
	expectErr(t, `let s:Socket = net.listen("8080")`,
		"expected int, got string; types do not convert automatically")
	// The two handle kinds are separate and cannot substitute for each other
	expectErr(t, `let l:Listener = net.connect("127.0.0.1", 80, 3000)`,
		"expected Listener, got Socket; types do not convert automatically")
	// accept and send/recv_into/close only hang on their own handle kind
	expectErr(t, `let l:Listener = net.listen(8080)
console.print(l.recv_into(bytes.allocate(4)))`,
		"no recv_into on Listener")
}

// TestHandleCannotGoIntoContainers covers this family of rejection rules: a handle's destination
// is "close once", while a container position wants "a block of memory that can be held and then
// dismantled".
func TestHandleCannotGoIntoContainers(t *testing.T) {
	expectErr(t, `let xs:list<Socket> = []`,
		"Socket cannot go into list: it is a handle given by the operating system, and only stays in names, arguments, and return values")
	expectErr(t, `let d:dict<string, Listener> = {}`,
		"Listener cannot go into dict: it is a handle given by the operating system, and only stays in names, arguments, and return values")
	expectErr(t, `let hs:hashset<Socket> = {}`,
		"Socket cannot go into hashset: it is a handle given by the operating system, and only stays in names, arguments, and return values")
	// Boxing is the same family: there is no handle tier in a box
	expectErr(t, `let s:Socket = net.connect("127.0.0.1", 1, 0)
let o:object = s as object`,
		"Socket cannot be boxed: a box only holds class, struct, and value types; to mix, put them in one by one")
	// Length is only for those five types: a handle has no "how long" question
	expectErr(t, `let s:Socket = net.connect("127.0.0.1", 1, 0)
console.print(length(s))`,
		"length cannot count Socket: only list, dict, hashset, string, and bytes have a length")
}

// TestHandleNullable covers that the two handle kinds are in the same tier as reference types:
// `null` can be written and can enter an `if`.
// Dotted members on a null handle is runtime error 10092; the checker only manages type shape.
func TestHandleNullable(t *testing.T) {
	expectOK(t, `let s:Socket = null
if (s == null) {
    console.print("还没连")
}
s = net.connect("127.0.0.1", 1, 0)
`)
	expectOK(t, `method pick(l:Listener):Listener {
    return l
}
`)
}
