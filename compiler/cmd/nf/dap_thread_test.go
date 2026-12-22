// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

package main

// dap_thread_test.go covers multi-thread debugging visibility in nf dap: worker threads
// created via thread.start register with the host at their first checkpoint, hit breakpoints
// independently with their own threadId, expose their call stack and locals, and resume cleanly.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// In workerBreakProgram only the worker thread reaches line 3: the main thread starts it and
// waits for the result.
const workerBreakProgram = `
method work(n:int):int {
    let k:int = n + 1
    return k
}
let t:Thread<int> = thread.start(work, 1)
console.print(t.wait())
`

// TestDAPMultiThreadWorkerBreakpoint verifies that a breakpoint inside a thread.start worker
// stops the worker thread with a non-main threadId, enumerates both threads, inspects the
// worker's stack frame and parameter, and finishes cleanly on continue.
func TestDAPMultiThreadWorkerBreakpoint(t *testing.T) {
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

	ev := c.wantEvent("stopped")
	workerTID := int(bodyOf(ev)["threadId"].(float64))
	if workerTID <= 1 {
		t.Fatalf("expected worker threadId > 1, got %d", workerTID)
	}

	thResp := c.request("threads", nil)
	thList := listOf(bodyOf(thResp)["threads"])
	if len(thList) < 2 {
		t.Fatalf("expected at least 2 live threads, got %v", thList)
	}

	stResp := c.request("stackTrace", map[string]any{"threadId": workerTID})
	frames := listOf(bodyOf(stResp)["stackFrames"])
	if len(frames) == 0 {
		t.Fatalf("expected non-empty stackTrace for worker thread %d", workerTID)
	}
	topFrame := frames[0].(map[string]any)
	if topFrame["name"] != "work" {
		t.Fatalf("expected top frame 'work', got %v", topFrame["name"])
	}
	fid := int(topFrame["id"].(float64))

	scResp := c.request("scopes", map[string]any{"frameId": fid})
	scopes := listOf(bodyOf(scResp)["scopes"])
	localsRef := int(scopes[0].(map[string]any)["variablesReference"].(float64))
	vResp := c.request("variables", map[string]any{"variablesReference": localsRef})
	vars := listOf(bodyOf(vResp)["variables"])
	foundN := false
	for _, raw := range vars {
		v := raw.(map[string]any)
		if v["name"] == "n" && v["value"] == "1" {
			foundN = true
		}
	}
	if !foundN {
		t.Fatalf("expected worker parameter n=1 in locals, got %v", vars)
	}

	c.request("continue", map[string]any{"threadId": workerTID})
	var out strings.Builder
	if term := c.takeEvent("terminated", &out); term == nil {
		t.Fatal("the program never reached terminated")
	}
	if !strings.Contains(out.String(), "2\n") {
		t.Fatalf("expected worker result 2 on stdout, got %q", out.String())
	}
}
