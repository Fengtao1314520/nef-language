// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

package lower_test

import (
	"strings"
	"testing"
)

// A read-only method receiver keeps its handle in the runtime borrow table until the frame
// ends. Overwriting the container slot that supplied the receiver releases the same handle
// early, and code 10097 must name the call that lent it out. Write summaries cannot see this
// shared global, so the runtime guard is the one that catches it.
func TestBorrowedReceiverReleaseNamesCallSite(t *testing.T) {
	const src = `class Node {
    n:int
    method bump() {
        xs[0] = new Node(n: 2)
        console.print(this.n)
    }
}
export shared xs:list<Node> = [new Node(n: 1)]
xs[0].bump()
`
	got, code := run(t, src)
	if code != 1 || !strings.Contains(got, "error (10097): the block to reclaim is currently borrowed") {
		t.Fatalf("这次替换本该撞上借用表：got %q code %d", got, code)
	}
	if !strings.Contains(got, "(at t.nf:9:3)") {
		t.Fatalf("10097 应指向借用方的调用点 t.nf:9:3，得到 %q", got)
	}
}
