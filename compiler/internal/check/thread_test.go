// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

package check

import "testing"

// thread_test.go covers the checker surface of the `thread` group: what each of the three
// positions of that group function requires, the rejection rules for the handle family, and
// which types can cross a thread and which cannot.
//
// This only covers the "said at the checker stage" rules; the actual run end-to-end is in
// `internal/lower/thread_e2e_test.go`.

func TestThreadStartShapes(t *testing.T) {
	// Both a written function name and an `fn` name are accepted: the first position wants the
	// entry address of that function.
	expectOK(t, `method w(n:int):int { return n }
let a:Thread<int> = thread.start(w, 1)
let f:fn(int):int = w
let b:Thread<int> = thread.start(f, 2)
console.print(a.wait(), b.wait())
`)
	// The type parameter on the handle follows the return type of the function being started.
	expectOK(t, `method w(s:string):string { return s }
let a:Thread<string> = thread.start(w, "甲")
console.print(a.wait())
`)
	// Filling the type parameter wrong uses the existing sentence: it is a type mismatch, not
	// "thread written wrong".
	expectErr(t, `method w(n:int):int { return n }
let a:Thread<string> = thread.start(w, 1)`,
		"expected Thread<string>, got Thread<int>; types do not convert automatically")
	// Wrong argument count borrows the existing "takes N arguments" sentence.
	expectErr(t, `method w(n:int):int { return n }
let a:Thread<int> = thread.start(w)`,
		"'thread.start' expects 2 argument(s), got 1")
	// The function being started may only take one argument: each cell in the runtime table has
	// only one position for the argument.
	expectErr(t, `method w(a:int, b:int):int { return a }
let t:Thread<int> = thread.start(w, 1)`,
		"thread entry function 'w' takes 2 parameter(s); expected 1")
	// No return value is also not allowed: the type parameter on the handle has no source.
	expectErr(t, `method w(n:int) { console.print(n) }
let t:Thread<int> = thread.start(w, 1)`,
		"thread entry function 'w' must return a value")
	// When the first position is not a function (an integer, a container), the sentence is
	// "expects a function name or an fn name".
	expectErr(t, `let n:int = 1
let t:Thread<int> = thread.start(n, 1)`,
		"first argument to thread.start must be a top-level function or 'fn' variable")
	// A generic top-level function cannot be handed out directly: what to fill in for that
	// instance has no evidence here.
	expectErr(t, `method twice<Element>(v:Element):Element { return v }
let t:Thread<int> = thread.start(twice, 1)`,
		"generic function 'twice' requires explicit type arguments when used as a value")
	// The type-name side: Thread carries only one type parameter, same criterion as containers.
	expectErr(t, `let t:Thread = null`, "'Thread' expects 1 type argument(s), got 0")
	expectErr(t, `let t:Thread<int, int> = null`, "'Thread' expects 1 type argument(s), got 2")
}

// TestThreadCrossTypes covers the whitelist of what can cross a thread and the row of what
// cannot.
// The criterion is "has the release point for this kind been settled per thread": value types
// and text do not participate in recursive release, `class` handle ownership was ruled in
// section 1.7.4 sentence three, and the rest have no answer yet.
func TestThreadCrossTypes(t *testing.T) {
	// Value types (including enums and the byte family), text, and class handles can all go both
	// ways.
	for _, one := range []struct{ decl, arg, ret string }{
		{"method w(v:int):int { return v }", "0", "int"},
		{"method w(v:boolean):boolean { return v }", "true", "boolean"},
		{"method w(v:float):float { return v }", "1.5", "float"},
		{"method w(v:byte):byte { return v }", "2 as byte", "byte"},
		{"method w(v:unicode):unicode { return v }", "'x'", "unicode"},
		{"method w(v:string):string { return v }", `"甲"`, "string"},
		{"class Box { n:int }\nmethod w(v:Box):Box { return v }", "new Box(n: 1)", "Box"},
		{"enum Color { red }\nmethod w(v:Color):Color { return v }", "Color.red", "Color"},
	} {
		expectOK(t, one.decl+`
let t:Thread<`+one.ret+`> = thread.start(w, `+one.arg+`)
`)
	}
	// Containers, bytes, boxes, and function values each get one rejection sentence (the same
	// sentence, with the type name swapped).
	expectErr(t, `method w(xs:list<int>):int { return length(xs) }
let t:Thread<int> = thread.start(w, [1, 2])`,
		"type list<int> cannot be sent across threads")
	expectErr(t, `method w(b:Bytes):int { return length(b) }
let t:Thread<int> = thread.start(w, bytes.allocate(4))`,
		"type Bytes cannot be sent across threads")
	expectErr(t, `method w(o:object):int { return 1 }
let t:Thread<int> = thread.start(w, 7 as object)`,
		"type object cannot be sent across threads")
	// Fields on a class handle go along with that object: the return point is the object, as ruled in section 1.7.4, third sentence.
	expectOK(t, `class Node { kids:list<int> }
method w(arg:Node):int { return length(arg.kids) }
let t:Thread<int> = thread.start(w, new Node(kids: [1, 2]))`)
	// The same criterion on the return side: the diagnostic is reported at the name of the function being started.
	expectErr(t, `method w(n:int):list<int> { return [n] }
let t:Thread<int> = thread.start(w, 1)`,
		"type list<int> cannot be sent across threads")
	// A function value as an ordinary argument is still rejected (the first argument position is the only opening).
	expectErr(t, `method q(n:int):int { return n }
method w(f:fn(int):int):int { return 1 }
let g:fn(int):int = q
let t:Thread<int> = thread.start(w, g)`,
		"type fn(int):int cannot be sent across threads")
	// Thread handles are in the same category as the other three system handles: no containers, no boxes, no keys.
	expectErr(t, `let xs:list<Thread<int>> = []`,
		"system handle type Thread<int> cannot be stored in 'list'")
	expectErr(t, `method w(n:int):int { return n }
let t:Thread<int> = thread.start(w, 1)
let o:object = t as object`,
		"cannot box Thread<int>: a box holds class, struct, or value types; store each value separately")
	expectErr(t, `let d:dict<Thread<int>, int> = {}`,
		"system handle type Thread<int> cannot be stored in 'dict'")
	// System-provided handles passed as arguments follow the handover rule: only one owner can close that position.
	expectOK(t, `method w(arg:Thread<int>):int { return 1 }`)
}

// TestThreadArgIsHandedOver covers the incoming argument being handled by the existing handover rule:
// the original name is invalidated on the spot, while `export shared` names and the three read-only borrows are still rejected.
func TestThreadArgIsHandedOver(t *testing.T) {
	// The incoming class handle follows the existing handover rule: the name no longer holds it, and writing it afterwards gets that diagnostic.
	expectErr(t, `class Box { n:int }
method w(arg:Box):int { return arg.n }
let b:Box = new Box(n: 1)
let t:Thread<int> = thread.start(w, b)
console.print(b.n)`,
		"b has already been handed out, this name cannot be written again")
	expectErr(t, `class Box { n:int }
method w(arg:Box):int { return arg.n }
let b:Box = new Box(n: 1)
let t:Thread<int> = thread.start(w, b)
let c:Box = b`,
		"b has already been handed out, this name cannot be written again")
	// Using the name fully before handing it over is legal: the name is not read after the handover.
	expectOK(t, `class Box { n:int }
method w(arg:Box):int { return arg.n }
let b:Box = new Box(n: 1)
console.print(b.n)
let t:Thread<int> = thread.start(w, b)
console.print(t.wait())
`)
	// An `export shared` name is blocked outside the thread body: it is one cell shared by the whole program.
	expectErr(t, `class Box { n:int }
export shared box:Box = new Box(n: 1)
method w(arg:Box):int { return arg.n }
let t:Thread<int> = thread.start(w, box)`,
		"box is an 'export shared' name and can only be used in place, not handed out")
	// What a walk hands over is a read-only borrow and cannot be passed into a thread.
	expectErr(t, `class Box { n:int }
method w(arg:Box):int { return arg.n }
let xs:list<Box> = [new Box(n: 1)]
for (one:Box in xs) {
    let t:Thread<int> = thread.start(w, one)
    console.print(t.wait())
}`,
		"one handed out by iteration is a read-only borrow and cannot be handed out")
	// A value type is not a handover: the original name stays usable (same rule as passing to an ordinary function).
	expectOK(t, `method w(v:int):int { return v }
let n:int = 5
let t:Thread<int> = thread.start(w, n)
console.print(n + t.wait())
`)
}
