// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

package lower_test

import (
	"os"
	"strings"
	"testing"
)

// E2E runtime & NEF_HEAP=1 tests for Phase 2 #7 (single `take` ownership model),
// prepared for execution on CI / unrestricted dev machines (Task Card #V).

func runTakeWithHeap(t *testing.T, src string) (string, [8]int64) {
	t.Helper()
	t.Setenv("NEF_HEAP", "1")
	out, code := run(t, src)
	if code != 0 {
		t.Fatalf("program exited with code %d, output:\n%s", code, out)
	}
	if os.Getenv("NEF_HEAP") == "" {
		t.Fatal("NEF_HEAP env not active")
	}
	return heapColumns(t, out)
}

func TestTakeE2EFieldMoveSetsNull(t *testing.T) {
	out, cols := runTakeWithHeap(t, `
class Job { n:int }
class Holder { child:Job }
let h:Holder = new Holder(child: new Job(n: 42))
let y:Job = take h.child
console.print(y.n, h.child == null)
`)
	if out != "42 true" {
		t.Fatalf("got %q, want \"42 true\"", out)
	}
	if cols[2] != 0 {
		t.Fatalf("expected 0 live heap blocks at exit, got %d (cols=%v)", cols[2], cols)
	}
}

func TestTakeE2EB2LaterArgThrowsFreesOnce(t *testing.T) {
	out, cols := runTakeWithHeap(t, `
class Job { n:int }
method boom():int {
    throw (1, "boom")
}
method consume(take j:Job, n:int) {
    console.print(j.n, n)
}
method runOnce() {
    let a:Job = new Job(n: 7)
    try {
        consume(take a, boom())
    } catch (code, msg, at) {
        console.print(code, msg)
    }
}
runOnce()
`)
	if out != "1 boom" {
		t.Fatalf("got %q, want \"1 boom\"", out)
	}
	// The first throw lazily allocates a persistent 512-byte StTraceRows buffer (64 * 8 bytes).
	if cols[2] != 0 && !(cols[2] == 1 && cols[3] == 512) {
		t.Fatalf("B2 leaked heap blocks: live=%d bytes=%d (cols=%v)", cols[2], cols[3], cols)
	}
}

func TestTakeE2EB3CalleeThrowsBeforeStoreFreesOnce(t *testing.T) {
	out, cols := runTakeWithHeap(t, `
class Job { n:int }
class Holder {
    x:Job
    method store(take a:Job) {
        boom()
        this.x = take a
    }
}
method boom() {
    throw (2, "callee_boom")
}
method runOnce() {
    let h:Holder = new Holder()
    let a:Job = new Job(n: 9)
    try {
        h.store(take a)
    } catch (code, msg, at) {
        console.print(code, msg, h.x == null)
    }
}
runOnce()
`)
	if out != "2 callee_boom true" {
		t.Fatalf("got %q, want \"2 callee_boom true\"", out)
	}
	// The first throw lazily allocates a persistent 512-byte StTraceRows buffer (64 * 8 bytes).
	if cols[2] != 0 && !(cols[2] == 1 && cols[3] == 512) {
		t.Fatalf("B3 leaked heap blocks: live=%d bytes=%d (cols=%v)", cols[2], cols[3], cols)
	}
}

func TestTakeE2EB4ContainerAndReassignment(t *testing.T) {
	out, cols := runTakeWithHeap(t, `
class Job { n:int }
method consume(take j:Job) {
    let _k:int = j.n
}
method runOnce() {
    let items:list<Job> = []
    let a:Job = new Job(n: 1)
    items.add(take a)
    a = new Job(n: 2)
    consume(take a)
    a = new Job(n: 3)
    let d:dict<string, Job> = {}
    let k:string = "first"
    d.set(take k, take a)
    console.print(length(items), length(d))
}
runOnce()
`)
	if strings.TrimSpace(out) != "1 1" {
		t.Fatalf("got %q, want \"1 1\"", out)
	}
	if cols[2] != 0 {
		t.Fatalf("B4 / reassignment leaked heap blocks: live=%d (cols=%v)", cols[2], cols)
	}
}

func TestTakeE2EThreadTransferZeroLeak(t *testing.T) {
	out, cols := runTakeWithHeap(t, `
class Job { n:int }
method worker(take j:Job):int {
    return j.n * 2
}
method runOnce() {
    let j:Job = new Job(n: 21)
    let th:Thread<int> = thread.start(worker, take j)
    console.print(th.wait())
}
runOnce()
`)
	if strings.TrimSpace(out) != "42" {
		t.Fatalf("got %q, want \"42\"", out)
	}
	if cols[2] != 0 {
		t.Fatalf("thread transfer leaked heap blocks: live=%d (cols=%v)", cols[2], cols)
	}
}
