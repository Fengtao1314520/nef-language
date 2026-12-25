// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

// heaplock_e2e_test.go pins that the heap lock path must be released after it finishes.
//
// That lock is non-reentrant: the same thread trying to take it again while holding it will stop
// there. The @alloc branch that cannot get memory must therefore release first before walking
// @throw_walk - during the walk, @pop_handler returning a handler record calls @free, which also
// needs the lock.
// If the release is missed, this program will not error, only stop: the catch block can no longer
// allocate, and the second large request cannot even reach the throw step. So both are pinned
// with "can still allocate after catching"; a stop is reported by go test's timeout.

package lower_test

import (
	"testing"
)

func TestCaughtOutOfMemoryKeepsHeapUsable(t *testing.T) {
	got, code := run(t, `
let big:int = 4294967296
try {
    let b:Bytes = bytes.allocate(big)
    console.print("这么大的请求本该抛出来")
} catch (c, m, at) {
    console.print(c, m)
}
let xs:list<int> = [1, 2, 3]
console.print(length(xs), xs[0])
`)
	want := "10091 cannot get memory from the operating system\n3 1\n"
	if got != want || code != 0 {
		t.Fatalf("after catching 10091, the heap should still work: \n got %q code %d\nwant %q", got, code, want)
	}
}

// A second equally too-large request must throw again: if the lock is still held, this time it
// cannot even reach the throw.
func TestOutOfMemoryTwiceThrowsTwice(t *testing.T) {
	got, code := run(t, `
let big:int = 4294967296
let hits:list<int> = []
for (i:int from 0 until 2) {
    try {
        let b:Bytes = bytes.allocate(big)
        console.print(b)
    } catch (c, m, at) {
        let code:int = c
        hits.add(take code)
    }
}
console.print(hits[0], hits[1], length(hits))
`)
	if want := "10091 10091 2\n"; got != want || code != 0 {
		t.Fatalf("two too-large requests should each throw once: \n got %q code %d\nwant %q", got, code, want)
	}
}
