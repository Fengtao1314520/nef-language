// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

package lower_test

import (
	"path/filepath"
	"testing"
)

// TestProcessWaitReclaimsSlotForLocalHandle fills the first chunk with held children, waits on a
// child in the second chunk, and starts a long-running child that must reuse exactly that slot.
// The stale local handle is then waited on (which must throw 10092 without touching the new child)
// and closed (which must be a no-op). The marker written by the new child proves it survived.
func TestProcessWaitReclaimsSlotForLocalHandle(t *testing.T) {
	dir := t.TempDir()
	marker := filepath.Join(dir, "reuse-local.txt")
	src := slowLine(marker) + `
method hold(n:int, target:string) {
    if (n > 0) {
        let filler:Process = process.start("cmd.exe /c exit 0")
        hold(n - 1, target)
    } else {
        let old:Process = process.start("cmd.exe /c exit 5")
        let code:int = old.wait()
        let fresh:Process = process.start(target)
        try {
            old.wait()
        } catch (staleCode, staleMsg, staleAt) {
            console.print(staleCode)
        }
        old.close()
        time.sleep(2500)
        console.print(code, file.exists("` + filepath.ToSlash(marker) + `"))
        console.print(fresh.wait())
    }
}
hold(128, line)
`
	got, code := run(t, src)
	want := "10092\n5 true\n0\n"
	if got != want || code != 0 {
		t.Fatalf("stale local handle after slot reuse: got %q code %d, want %q", got, code, want)
	}
}

// TestProcessWaitReclaimsSlotForField repeats the reuse check with a Process stored in a class
// field. Lowering cannot statically clear that field after wait(), so both the stale wait and the
// stale close must be rejected by the runtime generation check rather than by a zeroed variable.
func TestProcessWaitReclaimsSlotForField(t *testing.T) {
	dir := t.TempDir()
	marker := filepath.Join(dir, "reuse-field.txt")
	src := slowLine(marker) + `
class Holder {
    child: Process
}
method hold(n:int, target:string) {
    if (n > 0) {
        let filler:Process = process.start("cmd.exe /c exit 0")
        hold(n - 1, target)
    } else {
        let h:Holder = new Holder(child: process.start("cmd.exe /c exit 5"))
        let code:int = h.child.wait()
        let fresh:Process = process.start(target)
        try {
            h.child.wait()
        } catch (staleCode, staleMsg, staleAt) {
            console.print(staleCode)
        }
        h.child.close()
        time.sleep(2500)
        console.print(code, file.exists("` + filepath.ToSlash(marker) + `"))
        console.print(fresh.wait())
    }
}
hold(128, line)
`
	got, code := run(t, src)
	want := "10092\n5 true\n0\n"
	if got != want || code != 0 {
		t.Fatalf("stale field handle after slot reuse: got %q code %d, want %q", got, code, want)
	}
}

// TestProcessImmediateReclaimDoesNotGrowHeap exercises 200 wait/close rounds on the same slot.
// The table entry is reused each round, so neither heap blocks nor OS handles may accumulate.
func TestProcessImmediateReclaimDoesNotGrowHeap(t *testing.T) {
	if used := heapAt(t, `
let total:int = 0
for (i:int from 0 until 200) {
    let p:Process = process.start("cmd.exe /c exit 0")
    total = total + p.wait()
    p.close()
}
console.print(total)
`); used > 4000 {
		t.Errorf("200 wait-and-close rounds used %d heap bytes", used)
	}
}
