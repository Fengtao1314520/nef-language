// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

package check

import "testing"

// TestRefuseNoValueArg covers "a non-returning action cannot be placed where a value is
// expected".
//
// Typed argument positions were rejected long ago ("expected int, got no return value"); these
// spots go through landing points without a written type - `console.print`'s variadic arguments
// and `length`'s type that follows the argument - previously the checker let them through and
// only reported "the backend has not implemented these yet: cannot print no return value" at
// code generation.
func TestRefuseNoValueArg(t *testing.T) {
	expectErr(t, "method show() { console.print(\"甲\") }\nconsole.print(show())\n", "show does not return a value, so there is no value available at that position")
	expectErr(t, "let l:list<int> = [1, 2]\nconsole.print(l.sort())\n", "sort does not return a value, so there is no value available at that position")
	expectErr(t, "let l:list<int> = [1, 2]\nconsole.print(1, l.add(3), 2)\n", "add does not return a value, so there is no value available at that position")
	expectErr(t, "method show() { console.print(\"甲\") }\nconsole.print(length(show()))\n", "show does not return a value, so there is no value available at that position")
	// The typed position is rejected by exprExpected, using the existing sentence (this rule does
	// not change it)
	expectErr(t, "method show() { console.print(\"甲\") }\nlet s:string = \"甲\"\nconsole.print(s.starts_with(show()))\n", "expected string, got no return value; types do not convert automatically")
	expectErr(t, "method show() { console.print(\"甲\") }\nconsole.print_error(show())\n", "show does not return a value, so there is no value available at that position")
	expectErr(t, "console.print(environment.unset(\"NF_UNSET_DEMO\"))\n", "unset does not return a value, so there is no value available at that position")
	// Standing alone as a statement is a legal use (no one catches the value in this sentence, so
	// it is dismantled at the end of the sentence); do not reject it in passing
	expectOK(t, "let l:list<int> = [1, 2]\nl.sort()\nconsole.print(l[0], length(l))\n")
	// Those that return a value still work: `length`'s type follows the argument, and the
	// argument just needs a shape
	expectOK(t, "let l:list<int> = [1, 2]\nl.add(3)\nconsole.print(length(l), l[2])\n")
}
