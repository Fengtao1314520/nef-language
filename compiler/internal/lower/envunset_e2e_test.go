// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

package lower_test

import (
	"testing"
)

// TestUnsetEnvironmentVariable covers both ends of this rule: after successful deletion, `get`
// throws 10061; deleting one that does not exist does nothing and does not throw (consistent with
// the shape when the three removes cannot find their target).
func TestUnsetEnvironmentVariable(t *testing.T) {
	got, code := run(t, `
environment.set("NF_UNSET_DEMO", "1")
console.print(environment.get("NF_UNSET_DEMO"))
environment.unset("NF_UNSET_DEMO")
try {
    console.print(environment.get("NF_UNSET_DEMO"))
} catch (c, m, at) {
    console.print(c)
}
environment.unset("NF_UNSET_DEMO")
console.print("删第二次也没事")
`)
	want := "1\n10061\n删第二次也没事\n"
	if got != want || code != 0 {
		t.Fatalf("deleting environment variable is wrong:\n got %q code %d\nwant %q", got, code, want)
	}
}

// TestUnsetBadNameThrows: when the name is so bad the system call does not accept it (`=` is the
// separator for environment variable names), it still goes through the environment group's common
// default error code 10060 - the same group of functions must handle bad names consistently.
func TestUnsetBadNameThrows(t *testing.T) {
	got, code := run(t, `
try {
    environment.unset("NF=BAD")
    console.print("没抛")
} catch (c, m, at) {
    console.print(c, m)
}
`)
	want := "10060 environment operation failed\n"
	if got != want || code != 0 {
		t.Fatalf("bad name should throw 10060:\n got %q code %d\nwant %q", got, code, want)
	}
}

// TestUnsetBorrowsItsName: the name counts as a read-only borrow: `unset` does not keep the text
// passed in, so each round deleting with the same name does not ask for one extra byte.
func TestUnsetBorrowsItsName(t *testing.T) {
	per := heapSlope(t, `
for (i:int from 0 until @N@) {
    environment.unset("NF_UNSET0")
}
console.print("跑完了")
`)
	if per > 2 {
		t.Fatalf("deleting environment variable still leaves %v bytes per round, the argument side should not keep the name", per)
	}
}

// TestUnsetFreesTheAssembledName: the name is the kind assembled on the spot
// (`"NF_UNSET" + number.to_string(...)`): the operator reads both operands once and keeps
// neither, so the right-hand side "just assembled this round" is unknown to anyone at the end of
// that layer and is returned there. No extra byte per round.
//
// This test used to pin "32 bytes per round" - the operator's two operands fell outside the
// "middle step of an expression" family (registration only happens in the standard library's
// read-only borrow argument windows), and the assembled segment was not returned by anyone. After
// fixing, changed to require 0; the remaining part of the same family (the `xs[0][0]` kind of
// read) is still managed by the midread/heap groups of pins.
//
// The name is assembled on the spot (`"NF_UNSET" + number.to_string(...)`). A binary operator
// reads both operands once and keeps neither, so the freshly assembled right-hand side is unknown
// to anyone at the end of that layer and is returned there - no extra byte per round. This test
// used to pin 32 bytes a round, the state before fresh operands were registered at the operator's
// own layer.
func TestUnsetFreesTheAssembledName(t *testing.T) {
	per := heapSlope(t, `
for (i:int from 0 until @N@) {
    environment.unset("NF_UNSET" + number.to_string(i % 2))
}
console.print("跑完了")
`)
	if per > 2 {
		t.Fatalf("拼出来的名字每轮还留 %v 字节，运算符那一层该把它还掉", per)
	}
}

// TestEnvironmentNames pins environment.names(): it returns the names of all environment variables in
// the current process as a `list<string>`, listing names only and no values. A unique name is added
// with set to confirm it appears in the table, and each round's table is returned at end of statement (200 and 2,000 rounds measure the same heap).
func TestEnvironmentNames(t *testing.T) {
	got, code := run(t, `
environment.set("NEF_ENV_NAMES_PROBE", "值甲")
let xs:list<string> = environment.names()
let found:boolean = false
for (i:int from 0 until length(xs)) {
    if (xs[i] == "NEF_ENV_NAMES_PROBE") { found = true }
}
console.print(found, length(xs) > 0)
environment.unset("NEF_ENV_NAMES_PROBE")
`)
	if got != "true true\n" || code != 0 {
		t.Fatalf("environment.names 不对: got %q 码 %d", got, code)
	}
	slope := heapSlope(t, `for (i:int from 0 until @N@) { let xs:list<string> = environment.names() }`)
	if slope > 2 {
		t.Fatalf("environment.names 每轮漏内存：%.1f 字节", slope)
	}
}
