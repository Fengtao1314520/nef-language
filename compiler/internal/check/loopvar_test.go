// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

package check

import "testing"

// loopvar_test.go covers that the type annotation on a `for` loop variable really counts: the
// type written must be the iterated object's own type, and a mismatch is a compile error.
// Annotations were previously dropped: `for (x:string in xs)` with `xs` as `list<int>` passed
// the checker and printed 1, 22 at run time.
//
// The error reuses the "types do not convert automatically" sentence, the same rule as
// assignment, arguments, and indexing; no new message is added.

func TestLoopVarTypeMustMatch(t *testing.T) {
	// Four iterable kinds, with the right annotation, still pass.
	expectOK(t, "let xs:list<int> = []\nfor (x:int in xs) {\n    console.print(x)\n}\n")
	expectOK(t, "let d:dict<string, int> = {}\nfor (k:string in d) {\n    console.print(k)\n}\n")
	expectOK(t, "let s:string = \"甲乙\"\nfor (ch:unicode in s) {\n    console.print(ch)\n}\n")
	expectOK(t, "let bs:list<byte> = []\nfor (b:byte in bs) {\n    console.print(b)\n}\n")
	expectOK(t, "class P {\n    n:int\n}\nlet ps:list<P> = []\nfor (p:P in ps) {\n    console.print(p.n)\n}\n")
	// A counting loop yields int, so the annotation must be int too.
	expectOK(t, "for (i:int from 0 until 3) {\n    console.print(i)\n}\n")

	// Annotation mismatch: one sentence per kind.
	expectErr(t, "let xs:list<int> = []\nfor (x:string in xs) {\n    console.print(x)\n}\n",
		"expected string, got int; types do not convert automatically")
	expectErr(t, "let d:dict<string, int> = {}\nfor (v:int in d) {\n    console.print(v)\n}\n",
		"expected int, got string; types do not convert automatically")
	expectErr(t, "let s:string = \"甲乙\"\nfor (ch:int in s) {\n    console.print(ch)\n}\n",
		"expected int, got unicode; types do not convert automatically")
	expectErr(t, "class P {\n    n:int\n}\nclass Q {\n    m:int\n}\nlet ps:list<P> = []\nfor (q:Q in ps) {\n    console.print(q.m)\n}\n",
		"expected Q, got P; types do not convert automatically")
	// A box is not a "holds anything" entry: the item in the container is not object, so
	// annotating it as object is a mismatch.
	expectErr(t, "let xs:list<int> = []\nfor (x:object in xs) {\n    console.print(x)\n}\n",
		"expected object, got int; types do not convert automatically")
	// A counting loop uses the same rule.
	expectErr(t, "for (i:string from 0 until 3) {\n    console.print(i)\n}\n",
		"expected string, got int; types do not convert automatically")
}
