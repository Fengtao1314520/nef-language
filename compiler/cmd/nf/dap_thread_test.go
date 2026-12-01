// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

package main

// dap_thread_test.go pins the answer that nf dap follows the program's own
// thread only. The guard sits on the host side - in the callback in cmd/nf/dap_windows.go -
// rather than in the product's machine code, because paying two more memory reads at every
// checkpoint is not worth it and whether to stop was the host's decision anyway. The callback
// compares thread numbers first and lets anything that is not the program's own thread through.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// In workerBreakProgram only that thread reaches line 3: the main thread starts the thread and
// waits, passing through no breakpoint line.
const workerBreakProgram = `
method work(n:int):int {
    let k:int = n + 1
    return k
}
let t:Thread<int> = thread.start(work, 1)
console.print(t.wait())
`

// TestDebugIgnoresWorkerThread pins the "does not stop" side. The breakpoint sits on line 3,
// which only that thread reaches, so the host must never stop and the program must still finish
// with code 0. Without the check the callback arrives from the second thread, the session records
// its frame base as if it were the program's own scene, sends one stopped event on the wire and
// then waits on the resume channel for a command. Nobody reaches the breakpoint on the main
// thread in this program, so no command ever comes: that thread hangs, the program never finishes,
// and what turns red here first is "the program never reached the end". Verified in reverse once -
// removing the check reproduces exactly that.
func TestDebugIgnoresWorkerThread(t *testing.T) {
	nf := nfExe(t)
	dir := t.TempDir()
	src := filepath.Join(dir, "main.nf")
	if err := os.WriteFile(src, []byte(workerBreakProgram), 0o644); err != nil {
		t.Fatalf("setup failed: %v", err)
	}
	c := startDAP(t, nf)
	defer c.cmd.Process.Kill()

	c.request("initialize", map[string]any{"adapterID": "nf"})
	c.wantEvent("initialized")
	c.request("launch", map[string]any{"program": filepath.ToSlash(src)})
	got := c.request("setBreakpoints", map[string]any{
		"source":      map[string]any{"path": filepath.ToSlash(src)},
		"breakpoints": []map[string]any{{"line": 3}},
	})
	list := listOf(bodyOf(got)["breakpoints"])
	if len(list) != 1 {
		t.Fatalf("one breakpoint should return one, got %v", list)
	}
	if bp, _ := list[0].(map[string]any); bp["verified"] != true {
		t.Fatalf("line 3 should be pinnable, got: %v", bp)
	}
	c.request("configurationDone", nil)

	var out strings.Builder
	if ev := c.takeEvent("terminated", &out); ev == nil {
		t.Fatal("the program never reached the end")
	}
	if n := c.countEvent("stopped"); n != 0 {
		t.Fatalf("only that one thread passes the breakpoint; the host should not stop even once, actually stopped %d times\noutput %q", n, out.String())
	}
	if !strings.Contains(out.String(), "2\n") {
		t.Fatalf("did not read the number handed back by that one thread on the screen: %q", out.String())
	}
}
