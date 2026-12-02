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
	expectErr(t, "let process:int = 1\n", "'process' is a built-in name and cannot be used as an identifier")
	expectErr(t, "let Process:int = 1\n", "'Process' is a built-in name and cannot be used as an identifier")
	expectErr(t, "method process(n:int):int { return n }\n", "'process' is a built-in name and cannot be used as an identifier")
	expectErr(t, "struct Process {\n    n:int\n}\n", "'Process' is a built-in name and cannot be used as an identifier")
	expectOK(t, "let p:Process = process.start(\"cmd.exe /c exit 0\")\nconsole.print(p.wait())\n")
}

// TestProcessCallShapes covers the shapes of the three: `start` takes a string and returns a
// Process, group-name form only recognizes `start`; `wait` returns an integer, `close` returns
// nothing, and neither takes arguments.
func TestProcessCallShapes(t *testing.T) {
	expectErr(t, "let p:Process = process.start(4)\n", "expected string, got int; types do not convert automatically")
	expectErr(t, "let p:Process = process.start()\n", "start takes 1 argument(s), got 0")
	expectErr(t, "let p:Process = process.make(\"x\")\n", "module process has no member make")
	expectErr(t, "let p:Process = process.start(\"x\")\nlet n:int = process.wait(p)\n", "module process has no member wait")
	expectOK(t, "let line:string = \"cmd.exe /c exit 0\"\nlet p:Process = process.start(line)\n")
	expectOK(t, "let p:Process = process.start(\"x\")\nlet n:int = p.wait()\np.close()\n")
	expectErr(t, "let p:Process = process.start(\"x\")\nlet s:string = p.wait()\n",
		"expected string, got int; types do not convert automatically")
	expectErr(t, "let p:Process = process.start(\"x\")\np.wait(1)\n", "wait takes 0 argument(s), got 1")
	expectErr(t, "let p:Process = process.start(\"x\")\np.close(1)\n", "close takes 0 argument(s), got 1")
	expectErr(t, "let p:Process = process.start(\"x\")\np.stop()\n", "Process has no member stop")
	expectErr(t, "let t:Process<int> = process.start(\"x\")\n", "type Process does not take type arguments")
}

// TestProcessGoesNowhereButAName covers that tier's rejection rules, the same family as sockets:
// cannot enter containers, cannot enter boxes, cannot be a key. The only places it can be written
// are names, arguments, and return values.
func TestProcessGoesNowhereButAName(t *testing.T) {
	expectErr(t, "let xs:list<Process> = []\n",
		"system handle type Process cannot be stored in 'list'")
	expectErr(t, "let d:dict<Process, int> = {}\n",
		"system handle type Process cannot be stored in 'dict'")
	expectErr(t, "let p:Process = process.start(\"x\")\nlet o:object = p as object\n",
		"cannot box Process: a box holds class, struct, or value types; store each value separately")
	expectErr(t, "let p:Process = process.start(\"x\")\nconsole.print(p is Process)\n",
		"the right operand of is must be a type that can be stored in a box")
	// Fields and method parameters and return values all accept it (same rejection rule as
	// sockets)
	expectOK(t, "class Holder {\n    child:Process\n}\nlet h:Holder = new Holder(child: process.start(\"x\"))\n")
	expectOK(t, "method take(p:Process):int { return p.wait() }\n")
}
