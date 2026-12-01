// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

package check

import "testing"

// process_test.go covers the checker-stage rules for the `process` tier:
// the two names are reserved, the `process` group has only `start`, the type has only `wait` and
// `close`, and that handle kind cannot enter containers or boxes, only staying in names,
// arguments, and return values.
//
// The runtime side (actual exit codes, the three numbers, reaping the process) is in
// `internal/lower/proc_e2e_test.go`.

// TestProcessNamesAreReserved covers that `process` and `Process` are both in the built-in name
// table.
func TestProcessNamesAreReserved(t *testing.T) {
	expectErr(t, "let process:int = 1\n", "process is a built-in name and cannot be used as a name")
	expectErr(t, "let Process:int = 1\n", "Process is a built-in name and cannot be used as a name")
	expectErr(t, "method process(n:int):int { return n }\n", "process is a built-in name and cannot be used as a name")
	expectErr(t, "struct Process {\n    n:int\n}\n", "Process is a built-in name and cannot be used as a name")
	expectOK(t, "let p:Process = process.start(\"cmd.exe /c exit 0\")\nconsole.print(p.wait())\n")
}

// TestProcessCallShapes covers the shapes of the three: `start` takes a string and returns a
// Process, group-name form only recognizes `start`; `wait` returns an integer, `close` returns
// nothing, and neither takes arguments.
func TestProcessCallShapes(t *testing.T) {
	expectErr(t, "let p:Process = process.start(4)\n", "expected string, got int; types do not convert automatically")
	expectErr(t, "let p:Process = process.start()\n", "start takes 1 argument, got 0")
	expectErr(t, "let p:Process = process.make(\"x\")\n", "no make in the process group")
	expectErr(t, "let p:Process = process.start(\"x\")\nlet n:int = process.wait(p)\n", "no wait in the process group")
	expectOK(t, "let line:string = \"cmd.exe /c exit 0\"\nlet p:Process = process.start(line)\n")
	expectOK(t, "let p:Process = process.start(\"x\")\nlet n:int = p.wait()\np.close()\n")
	expectErr(t, "let p:Process = process.start(\"x\")\nlet s:string = p.wait()\n",
		"expected string, got int; types do not convert automatically")
	expectErr(t, "let p:Process = process.start(\"x\")\np.wait(1)\n", "wait takes 0 arguments, got 1")
	expectErr(t, "let p:Process = process.start(\"x\")\np.close(1)\n", "close takes 0 arguments, got 1")
	expectErr(t, "let p:Process = process.start(\"x\")\np.stop()\n", "no stop on Process")
	expectErr(t, "let t:Process<int> = process.start(\"x\")\n", "Process does not take type parameters")
}

// TestProcessGoesNowhereButAName covers that tier's rejection rules, the same family as sockets:
// cannot enter containers, cannot enter boxes, cannot be a key. The only places it can be written
// are names, arguments, and return values.
func TestProcessGoesNowhereButAName(t *testing.T) {
	expectErr(t, "let xs:list<Process> = []\n",
		"Process cannot go into list: it is a handle given by the operating system, and only stays in names, arguments, and return values")
	expectErr(t, "let d:dict<Process, int> = {}\n",
		"Process cannot go into dict: it is a handle given by the operating system, and only stays in names, arguments, and return values")
	expectErr(t, "let p:Process = process.start(\"x\")\nlet o:object = p as object\n",
		"Process cannot be boxed: a box only holds class, struct, and value types; to mix, put them in one by one")
	expectErr(t, "let p:Process = process.start(\"x\")\nconsole.print(p is Process)\n",
		"the right side of is can only be a type that might be in a box")
	// Fields and method parameters and return values all accept it (same rejection rule as
	// sockets)
	expectOK(t, "class Holder {\n    child:Process\n}\nlet h:Holder = new Holder(child: process.start(\"x\"))\n")
	expectOK(t, "method take(p:Process):int { return p.wait() }\n")
}
