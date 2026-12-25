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
	// Both a written function name and an `fn` name with a `take` parameter are accepted.
	expectOK(t, `method w(take n:int):int { return n }
let a:Thread<int> = thread.start(w, 1)
let f:fn(take int):int = w
let b:Thread<int> = thread.start(f, 2)
console.print(a.wait(), b.wait())
`)
	// Missing `take` on the thread entry parameter is rejected (no whole-program prescan).
	expectErr(t, `method w(n:int):int { return n }
let a:Thread<int> = thread.start(w, 1)`,
		"thread entry function 'w' parameter must be declared 'take'")
	// The type parameter on the handle follows the return type of the function being started.
	expectOK(t, `method w(take s:string):string { return s }
let a:Thread<string> = thread.start(w, "甲")
console.print(a.wait())
`)
	// Filling the type parameter wrong uses the existing sentence: it is a type mismatch.
	expectErr(t, `method w(take n:int):int { return n }
let a:Thread<string> = thread.start(w, 1)`,
		"expected Thread<string>, got Thread<int>; types do not convert automatically")
	// Wrong argument count borrows the existing "takes N arguments" sentence.
	expectErr(t, `method w(take n:int):int { return n }
let a:Thread<int> = thread.start(w)`,
		"'thread.start' expects 2 argument(s), got 1")
	// The function being started may only take one argument.
	expectErr(t, `method w(take a:int, b:int):int { return a }
let t:Thread<int> = thread.start(w, 1)`,
		"thread entry function 'w' takes 2 parameter(s); expected 1")
	// No return value is also not allowed.
	expectErr(t, `method w(take n:int) { console.print(n) }
let t:Thread<int> = thread.start(w, 1)`,
		"thread entry function 'w' must return a value")
	// When the first position is not a function.
	expectErr(t, `let n:int = 1
let t:Thread<int> = thread.start(n, 1)`,
		"first argument to thread.start must be a top-level function or 'fn' variable")
	// A generic top-level function cannot be handed out directly.
	expectErr(t, `method twice<Element>(take v:Element):Element { return v }
let t:Thread<int> = thread.start(twice, 1)`,
		"generic function 'twice' requires explicit type arguments when used as a value")
	// The type-name side: Thread carries only one type parameter.
	expectErr(t, `let t:Thread = null`, "'Thread' expects 1 type argument(s), got 0")
	expectErr(t, `let t:Thread<int, int> = null`, "'Thread' expects 1 type argument(s), got 2")
}

func TestThreadCrossTypes(t *testing.T) {
	// Value types (including enums and the byte family), text, and class handles can all go both ways.
	for _, one := range []struct{ decl, arg, ret string }{
		{"method w(take v:int):int { return v }", "0", "int"},
		{"method w(take v:boolean):boolean { return v }", "true", "boolean"},
		{"method w(take v:float):float { return v }", "1.5", "float"},
		{"method w(take v:byte):byte { return v }", "2 as byte", "byte"},
		{"method w(take v:unicode):unicode { return v }", "'x'", "unicode"},
		{"method w(take v:string):string { return v }", `"甲"`, "string"},
		{"class Box { n:int }\nmethod w(take v:Box):Box { return v }", "new Box(n: 1)", "Box"},
		{"enum Color { red }\nmethod w(take v:Color):Color { return v }", "Color.red", "Color"},
	} {
		expectOK(t, one.decl+`
let t:Thread<`+one.ret+`> = thread.start(w, `+one.arg+`)
`)
	}
	// Composite uniquely-owned types can now cross threads safely under single `take` ownership.
	for _, one := range []struct{ decl, arg, ret string }{
		{"method w(take xs:list<int>):list<int> { return xs }", "[1, 2]", "list<int>"},
		{"method w(take d:dict<string, int>):dict<string, int> { return d }", `{"a": 1}`, "dict<string, int>"},
		{"method w(take s:hashset<int>):hashset<int> { return s }", "{1, 2}", "hashset<int>"},
		{"method w(take b:Bytes):Bytes { return b }", "bytes.allocate(4)", "Bytes"},
		{"method w(take j:Json):Json { return j }", `json.parse("[1]")`, "Json"},
		{"enum Opt { None\n Some(v:int) }\nmethod w(take o:Opt):Opt { return o }", "Opt.Some(v: 1)", "Opt"},
	} {
		expectOK(t, one.decl+`
let t:Thread<`+one.ret+`> = thread.start(w, `+one.arg+`)
`)
	}
	// Boxed `object` and function values still cannot cross threads.
	expectErr(t, `method w(take o:object):int { return 1 }
let t:Thread<int> = thread.start(w, 7 as object)`,
		"type object cannot be sent across threads")
	// Fields on a class handle go along with that object.
	expectOK(t, `class Node { kids:list<int> }
method w(take arg:Node):int { return length(arg.kids) }
let t:Thread<int> = thread.start(w, new Node(kids: [1, 2]))`)
	// A list containing a non-cross-thread element (object) is still rejected recursively.
	expectErr(t, `method w(take xs:list<object>):int { return length(xs) }
let t:Thread<int> = thread.start(w, [])`,
		"type list<object> cannot be sent across threads")
	// A function value as an ordinary argument is still rejected.
	expectErr(t, `method q(n:int):int { return n }
method w(take f:fn(int):int):int { return 1 }
let g:fn(int):int = q
let t:Thread<int> = thread.start(w, take g)`,
		"type fn(int):int cannot be sent across threads")
	// Thread handles are in the same category as the other system handles.
	expectErr(t, `let xs:list<Thread<int>> = []`,
		"system handle type Thread<int> cannot be stored in 'list'")
	expectErr(t, `method w(take n:int):int { return n }
let t:Thread<int> = thread.start(w, 1)
let o:object = take t as object`,
		"cannot box Thread<int>: a box holds class, struct, or value types; store each value separately")
	expectErr(t, `let d:dict<Thread<int>, int> = {}`,
		"system handle type Thread<int> cannot be stored in 'dict'")
	expectOK(t, `method w(take arg:Thread<int>):int { return 1 }`)
}

func TestThreadArgIsHandedOver(t *testing.T) {
	// The incoming class handle transfers ownership via `take`.
	expectErr(t, `class Box { n:int }
method w(take arg:Box):int { return arg.n }
let b:Box = new Box(n: 1)
let t:Thread<int> = thread.start(w, take b)
console.print(b.n)`,
		"b has already been handed out, this name cannot be written again")
	expectErr(t, `class Box { n:int }
method w(take arg:Box):int { return arg.n }
let b:Box = new Box(n: 1)
let t:Thread<int> = thread.start(w, take b)
let c:Box = take b`,
		"b has already been handed out, this name cannot be written again")
	// Using the name fully before handing it over is legal.
	expectOK(t, `class Box { n:int }
method w(take arg:Box):int { return arg.n }
let b:Box = new Box(n: 1)
console.print(b.n)
let t:Thread<int> = thread.start(w, take b)
console.print(t.wait())
`)
	// An `export shared` name cannot be taken into a thread.
	expectErr(t, `class Box { n:int }
export shared box:Box = new Box(n: 1)
method w(take arg:Box):int { return arg.n }
let t:Thread<int> = thread.start(w, take box)`,
		"box is an 'export shared' name and can only be used in place, not handed out")
	// Loop borrows cannot be taken into a thread.
	expectErr(t, `class Box { n:int }
method w(take arg:Box):int { return arg.n }
let xs:list<Box> = [new Box(n: 1)]
for (one:Box in xs) {
    let t:Thread<int> = thread.start(w, take one)
    console.print(t.wait())
}`,
		"one handed out by iteration is a read-only borrow and cannot be handed out")
	// Under rule 1A, a named value-type variable passed to `take` is also invalidated.
	expectErr(t, `method w(take v:int):int { return v }
let n:int = 5
let t:Thread<int> = thread.start(w, take n)
console.print(n + t.wait())
`, "n has already been handed out, this name cannot be written again")
}
