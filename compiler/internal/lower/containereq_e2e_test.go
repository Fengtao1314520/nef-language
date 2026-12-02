// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

package lower_test

import "testing"

// TestContainerEqualityIsIdentity pins this rule: equality between containers is by identity,
// using the same rule as `class` and `object`.
//
// Same content does not count as equal (`[1, 2] == [1, 2]` is `false`); comparing two references
// to the same object counts as equal.
// This test only pins the current behavior without changing the implementation: equality by
// identity is the current behavior, and this test prevents it from drifting later.
func TestContainerEqualityIsIdentity(t *testing.T) {
	got, code := run(t, `let a:list<int> = [1, 2]
let b:list<int> = [1, 2]
console.print(a == a, a == b, a != b)

let d:dict<int, int> = {1: 2}
let e:dict<int, int> = {1: 2}
console.print(d == d, d == e)

let s:hashset<int> = {1}
let u:hashset<int> = {1}
console.print(s == s, s == u)
`)
	if code != 0 {
		t.Fatalf("exit code %d: %s", code, got)
	}
	want := "true false true\ntrue false\ntrue false\n"
	if got != want {
		t.Fatalf("container equality is not by identity:\ngot %q\nwant %q", got, want)
	}
}
