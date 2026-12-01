// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

package check

import "testing"

// TestFinallyRefusals pins the four refusals and two legal forms around a `finally` stretch.
// That stretch only does cleanup: changing the exit from inside it (return, break, continue) would
// discard whichever exit was already on its way out, so each gets its own sentence. The four catch
// names are registered in the catch scope, so this stretch cannot read them - the existing "no such
// name" sentence covers that, and nothing new was added.
func TestFinallyRefusals(t *testing.T) {
	expectErr(t, "method pick():int {\n    try {\n        return 1\n    } finally {\n        return 2\n    }\n}\n",
		"cannot return in a finally block: to change the exit, write it in try or catch")
	expectErr(t, "for (i:int from 0 until 3) {\n    try {\n        console.print(i)\n    } finally {\n        break\n    }\n}\n",
		"cannot break in a finally block: to break out of a loop, write it in try or catch")
	expectErr(t, "for (i:int from 0 until 3) {\n    try {\n        console.print(i)\n    } finally {\n        continue\n    }\n}\n",
		"cannot continue in a finally block: to move to the next iteration, write it in try or catch")
	expectErr(t, "try {\n    throw (120, \"甲\")\n} catch (code, msg, at) {\n    console.print(code)\n} finally {\n    console.print(msg)\n}\n",
		"no name called msg")
	// The fourth name (the full call chain text) is not readable, using the same sentence
	expectErr(t, "try {\n    throw (120, \"甲\")\n} catch (code, msg, at, trace) {\n    console.print(trace)\n} finally {\n    console.print(trace)\n}\n",
		"no name called trace")

	// Both the normal path and the catch path are legal; in a layer without catch, a return in the
	// try body counts as reaching the end
	expectOK(t, "try {\n    console.print(\"甲\")\n} finally {\n    console.print(\"乙\")\n}\n")
	expectOK(t, "method pick():int {\n    try {\n        return 1\n    } finally {\n        console.print(\"收尾\")\n    }\n}\n")
	expectOK(t, "method pick():int {\n    try {\n        throw (120, \"甲\")\n    } catch (code, msg, at) {\n        return code\n    } finally {\n        console.print(\"收尾\")\n    }\n}\n")
	// Calling an action that throws in the cleanup is still just a normal statement: this block
	// does not reject calls
	expectOK(t, "method risky() {\n    let s:string = null\n    console.print(length(s))\n}\n\ntry {\n    console.print(\"甲\")\n} finally {\n    risky()\n}\n")
	// The fourth name, when written, is readable in this scope; omitting it is also legal
	expectOK(t, "try {\n    throw (120, \"甲\")\n} catch (code, msg, at, trace) {\n    console.print(trace)\n}\n")
}
