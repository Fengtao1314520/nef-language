// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

// forwarddecl_test.go pins the read-before-initialised case at the top level. Names are
// registered by hoistTopDecls, so such a line passes type checking and at run time reads a static
// slot whose value was never computed: a null handle for a reference type, zero for a value type,
// with no message on screen. The compiler now refuses it and names the line that holds the
// initialiser. A function body is not checked - a function runs after the top level.
package check

import "testing"

func TestForwardTopLevelLetRefused(t *testing.T) {
	expectErr(t, "console.print(ahead)\nlet ahead:string = \"declared later\"\n",
		"ahead is initialized on line 2 of this file, but this statement reads it first: move this statement after that one")
	// Other statements in between are also rejected; the criterion is that the initialiser line
	// comes later
	expectErr(t, "let n:int = 1\nconsole.print(n, later)\nlet later:list<int> = [1, 2]\n",
		"later is initialized on line 3 of this file, but this statement reads it first: move this statement after that one")
	// Value types are the same: what is read is the zero value, not "uninitialised" and fine
	expectErr(t, "console.print(count)\nlet count:int = 7\n",
		"count is initialized on line 2 of this file, but this statement reads it first: move this statement after that one")
}

func TestTopLevelOrderOKStillPasses(t *testing.T) {
	expectOK(t, "let first:string = \"甲\"\nconsole.print(first)\n")
	// Reading a top-level name declared later inside a function body: functions are called after
	// the top level runs, so this is legal
	expectOK(t, "method show():string { return later }\nlet later:string = \"后面声明\"\nconsole.print(show())\n")
	// Names used before declaration that are functions and types: that rule does not distinguish
	// order, still legal
	expectOK(t, "console.print(deep())\nmethod deep():int { return 3 }\n")
}
