// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

package lower_test

import (
	"strings"
	"testing"
)

// E2E runtime, NEF_HEAP=1, and strict flat JSON tests for Phase 2 #8
// (tagged data enums & extended switch), prepared for Task Card #V (CI / unrestricted dev machine).

func TestTaggedEnumE2EOverwriteAndUnwindZeroLeak(t *testing.T) {
	out, cols := runTakeWithHeap(t, `
class Job { n:int }
enum TaskState {
    Pending
    Done(job:Job)
    Failed(code:int, message:string)
}
method boom(cond:boolean) {
    let s:TaskState = TaskState.Done(job: new Job(n: 1))
    s = TaskState.Failed(code: 500, message: "err" + "_1")
    s = TaskState.Done(job: new Job(n: 2))
    if (cond) {
        throw (7, "unwind")
    }
    s = TaskState.Pending
}
try {
    boom(true)
} catch (c, m, at) {
    console.print(c, m)
}
boom(false)
console.print("ok")
`)
	if out != "7 unwind\nok" {
		t.Fatalf("got %q, want \"7 unwind\\nok\"", out)
	}
	// The first throw lazily allocates a persistent 512-byte StTraceRows buffer (64 * 8 bytes).
	if cols[2] != 0 && !(cols[2] == 1 && cols[3] == 512) {
		t.Fatalf("tagged enum overwrite/unwind leaked heap blocks: live=%d bytes=%d (cols=%v)", cols[2], cols[3], cols)
	}
}

func TestTaggedEnumE2EGenericAndSwitchTake(t *testing.T) {
	out, cols := runTakeWithHeap(t, `
class Job { n:int }
enum Option<T> {
    None
    Some(value:T)
}
enum Result<T, E> {
    Ok(value:T)
    Err(error:E)
}
method unwrapJob(take r:Result<Job, string>):Job {
    switch (r) {
        case Ok(take j):
            return j
        case Err(msg):
            return new Job(n: length(msg))
    }
}
method runAll() {
    let oi:Option<int> = Option<int>.Some(value: 10)
    let os:Option<string> = Option<string>.Some(value: "hello")
    let rj:Result<Job, string> = Result<Job, string>.Ok(value: new Job(n: 42))
    let got:Job = unwrapJob(take rj)
    switch (oi) {
        case None:
            console.print(0)
        case Some(v):
            console.print(v)
    }
    switch (os) {
        case None:
            console.print("")
        case Some(s):
            console.print(s)
    }
    console.print(got.n)
}
runAll()
`)
	if strings.TrimSpace(out) != "10\nhello\n42" {
		t.Fatalf("got %q, want \"10\\nhello\\n42\"", out)
	}
	if cols[2] != 0 {
		t.Fatalf("generic tagged enum / switch take leaked heap blocks: live=%d (cols=%v)", cols[2], cols)
	}
}

func TestTaggedEnumE2EFlatJsonRoundTripAndStrictRejection(t *testing.T) {
	out, cols := runTakeWithHeap(t, `
enum TaskState {
    Pending
    Failed(code:int, message:string)
}
method roundTrip() {
    let p:TaskState = TaskState.Pending
    let f:TaskState = TaskState.Failed(code: 500, message: "timeout")
    let jp:Json = json.from_value(p)
    let jf:Json = json.from_value(f)
    console.print(jp.to_json())
    console.print(jf.to_json())
    let bp:TaskState = json.to_value<TaskState>(jp)
    let bf:TaskState = json.to_value<TaskState>(jf)
    switch (bp) {
        case Pending:
            console.print("P")
        case Failed(c, m):
            console.print(c, m)
    }
    switch (bf) {
        case Pending:
            console.print("P")
        case Failed(c, m):
            console.print(c, m)
    }
    let bads:list<string> = [
        "{\"tag\":\"Unknown\"}",
        "{\"tag\":\"Failed\",\"message\":\"x\"}",
        "{\"tag\":\"Failed\",\"code\":\"bad\",\"message\":\"x\"}",
        "{\"tag\":\"Pending\",\"extra\":1}",
        "[1,2,3]"
    ]
    let rejected:int = 0
    for (raw:string in bads) {
        let doc:Json = json.parse(raw)
        try {
            let _x:TaskState = json.to_value<TaskState>(doc)
        } catch (code, msg, at) {
            if (code == 10115) {
                rejected = rejected + 1
            }
        }
    }
    console.print(rejected)
}
roundTrip()
`)
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) != 5 {
		t.Fatalf("expected 5 output lines, got %q", out)
	}
	if lines[0] != `{"tag":"Pending"}` || lines[1] != `{"tag":"Failed","code":500,"message":"timeout"}` ||
		lines[2] != "P" || lines[3] != "500 timeout" || lines[4] != "5" {
		t.Fatalf("unexpected flat JSON output:\n%s", out)
	}
	// Persistent lazy runtime buffers: StTraceRows (512 bytes, allocated on first throw)
	// and borrowTable (256 bytes = 16 * 16B, allocated on first container iteration).
	if cols[2] != 0 && !(cols[2] == 1 && cols[3] == 512) && !(cols[2] == 2 && cols[3] == 768) {
		t.Fatalf("flat JSON round-trip/rejection leaked heap blocks: live=%d bytes=%d (cols=%v)", cols[2], cols[3], cols)
	}
}
