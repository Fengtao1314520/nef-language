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
	"time"
)

// In workerBreakProgram only the worker thread reaches line 3: the main thread starts it and
// waits for the result.
const workerBreakProgram = `
method work(take n:int):int {
    let k:int = n + 1
    return k
}
let t:Thread<int> = thread.start(work, 1)
console.print(t.wait())
`

// concurrentStopProgram lets both the worker (line 3) and the main thread (line 8) hit
// independent breakpoints concurrently so step isolation and per-thread frames can be verified.
const concurrentStopProgram = `
method work(take n:int):int {
    let k:int = n + 10
    let m:int = k + 1
    return m
}
let t:Thread<int> = thread.start(work, 5)
let a:int = 100
let b:int = a + 1
console.print(t.wait() + b)
`

// exitCleanupProgram joins the worker thread before reaching line 8 on the main thread, so
// the worker should be removed from the live thread list by the time main stops there.
const exitCleanupProgram = `
method work(take n:int):int {
    let k:int = n * 2
    return k
}
let t:Thread<int> = thread.start(work, 21)
let res:int = t.wait()
console.print(res)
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

	var out strings.Builder
	ev := c.takeEvent("stopped", &out)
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
	if term := c.takeEvent("terminated", &out); term == nil {
		t.Fatal("the program never reached terminated")
	}
	if !strings.Contains(out.String(), "2\n") {
		t.Fatalf("expected worker result 2 on stdout, got %q", out.String())
	}
}

// TestDAPMultiThreadConcurrentStopAndStepIsolation verifies that when main and a worker thread
// both stop at breakpoints, their stack frames and locals remain isolated, stepping the worker
// does not resume main, and continuing with singleThread=false resumes all stopped threads.
func TestDAPMultiThreadConcurrentStopAndStepIsolation(t *testing.T) {
	nf := nfExe(t)
	dir := t.TempDir()
	src := filepath.Join(dir, "main.nf")
	if err := os.WriteFile(src, []byte(concurrentStopProgram), 0o644); err != nil {
		t.Fatalf("setup failed: %v", err)
	}
	c := startDAP(t, nf)
	defer c.cmd.Process.Kill()

	c.request("initialize", map[string]any{"adapterID": "nf"})
	c.wantEvent("initialized")
	c.request("launch", map[string]any{"program": filepath.ToSlash(src)})
	got := c.request("setBreakpoints", map[string]any{
		"source":      map[string]any{"path": filepath.ToSlash(src)},
		"breakpoints": []map[string]any{{"line": 3}, {"line": 8}},
	})
	list := listOf(bodyOf(got)["breakpoints"])
	if len(list) != 2 {
		t.Fatalf("two breakpoints should return two, got %v", list)
	}
	for i, raw := range list {
		if bp, _ := raw.(map[string]any); bp["verified"] != true {
			t.Fatalf("breakpoint %d should be verified, got: %v", i, bp)
		}
	}
	c.request("configurationDone", nil)

	var out strings.Builder
	seen := map[int]bool{}
	workerTID := 0
	for len(seen) < 2 {
		ev := c.takeEvent("stopped", &out)
		tid := int(bodyOf(ev)["threadId"].(float64))
		seen[tid] = true
		if tid > 1 {
			workerTID = tid
		}
	}
	if !seen[1] || workerTID <= 1 {
		t.Fatalf("expected both main (1) and worker (>1) stopped, got %v", seen)
	}

	// Inspect both threads independently: frameIds and locals must not collide.
	wFrames := listOf(bodyOf(c.request("stackTrace", map[string]any{"threadId": workerTID}))["stackFrames"])
	mFrames := listOf(bodyOf(c.request("stackTrace", map[string]any{"threadId": 1}))["stackFrames"])
	if len(wFrames) == 0 || len(mFrames) == 0 {
		t.Fatalf("expected non-empty stacks for both threads, got worker=%v main=%v", wFrames, mFrames)
	}
	wTop := wFrames[0].(map[string]any)
	mTop := mFrames[0].(map[string]any)
	if wTop["name"] != "work" || num(wTop["line"]) != 3 {
		t.Fatalf("worker expected at work:3, got %v", wTop)
	}
	if num(mTop["line"]) != 8 {
		t.Fatalf("main expected at line 8, got %v", mTop)
	}
	if num(wTop["id"]) == num(mTop["id"]) {
		t.Fatalf("distinct threads must not share frameId %v", wTop["id"])
	}

	wScopes := listOf(bodyOf(c.request("scopes", map[string]any{"frameId": num(wTop["id"])}))["scopes"])
	wVars := listOf(bodyOf(c.request("variables", map[string]any{"variablesReference": num(wScopes[0].(map[string]any)["variablesReference"])}))["variables"])
	foundN := false
	for _, raw := range wVars {
		v := raw.(map[string]any)
		if v["name"] == "n" && v["value"] == "5" {
			foundN = true
		}
	}
	if !foundN {
		t.Fatalf("expected worker parameter n=5, got %v", wVars)
	}

	// Step only the worker thread; main must remain stopped at line 8.
	c.request("next", map[string]any{"threadId": workerTID})
	stepEv := c.takeEvent("stopped", &out)
	if num(bodyOf(stepEv)["threadId"]) != workerTID || bodyOf(stepEv)["reason"] != "step" {
		t.Fatalf("expected step stop on worker %d, got %v", workerTID, bodyOf(stepEv))
	}
	wFramesAfter := listOf(bodyOf(c.request("stackTrace", map[string]any{"threadId": workerTID}))["stackFrames"])
	if len(wFramesAfter) == 0 || num(wFramesAfter[0].(map[string]any)["line"]) != 4 {
		t.Fatalf("worker expected at line 4 after next, got %v", wFramesAfter)
	}
	mFramesAfter := listOf(bodyOf(c.request("stackTrace", map[string]any{"threadId": 1}))["stackFrames"])
	if len(mFramesAfter) == 0 || num(mFramesAfter[0].(map[string]any)["line"]) != 8 {
		t.Fatalf("main must still be stopped at line 8, got %v", mFramesAfter)
	}

	// Continue all stopped threads and verify program completion.
	contResp := c.request("continue", map[string]any{"threadId": workerTID, "singleThread": false})
	if bodyOf(contResp)["allThreadsContinued"] != true {
		t.Fatalf("expected allThreadsContinued=true, got %v", bodyOf(contResp))
	}
	if term := c.takeEvent("terminated", &out); term == nil {
		t.Fatal("the program never reached terminated")
	}
	if !strings.Contains(out.String(), "117\n") {
		t.Fatalf("expected 117 on stdout, got %q", out.String())
	}
}

// TestDAPMultiThreadExitCleanup verifies that once a worker thread finishes and is joined by
// main, it is unregistered from the live thread list reported by the threads request.
func TestDAPMultiThreadExitCleanup(t *testing.T) {
	nf := nfExe(t)
	dir := t.TempDir()
	src := filepath.Join(dir, "main.nf")
	if err := os.WriteFile(src, []byte(exitCleanupProgram), 0o644); err != nil {
		t.Fatalf("setup failed: %v", err)
	}
	c := startDAP(t, nf)
	defer c.cmd.Process.Kill()

	c.request("initialize", map[string]any{"adapterID": "nf"})
	c.wantEvent("initialized")
	c.request("launch", map[string]any{"program": filepath.ToSlash(src)})
	got := c.request("setBreakpoints", map[string]any{
		"source":      map[string]any{"path": filepath.ToSlash(src)},
		"breakpoints": []map[string]any{{"line": 8}},
	})
	list := listOf(bodyOf(got)["breakpoints"])
	if len(list) != 1 || list[0].(map[string]any)["verified"] != true {
		t.Fatalf("line 8 breakpoint should be verified, got %v", list)
	}
	c.request("configurationDone", nil)

	var out strings.Builder
	ev := c.takeEvent("stopped", &out)
	if num(bodyOf(ev)["threadId"]) != 1 {
		t.Fatalf("expected stop on main thread 1 after wait(), got %v", bodyOf(ev))
	}

	// watchThreadExit unregisters the worker asynchronously once its OS handle signals; poll
	// briefly until only main remains.
	deadline := time.Now().Add(2 * time.Second)
	var thList []any
	for {
		thResp := c.request("threads", nil)
		thList = listOf(bodyOf(thResp)["threads"])
		if len(thList) == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("expected only main thread after worker exit, still saw %v", thList)
		}
		time.Sleep(20 * time.Millisecond)
	}
	only := thList[0].(map[string]any)
	if num(only["id"]) != 1 || only["name"] != "main" {
		t.Fatalf("expected remaining thread to be id=1 name=main, got %v", only)
	}

	c.request("continue", map[string]any{"threadId": 1})
	if term := c.takeEvent("terminated", &out); term == nil {
		t.Fatal("the program never reached terminated")
	}
	if !strings.Contains(out.String(), "42\n") {
		t.Fatalf("expected 42 on stdout, got %q", out.String())
	}
}
