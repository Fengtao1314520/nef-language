// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

package check

import (
	"testing"

	"neflang.org/nf/internal/ast"
)

// TestGenericInstanceArguments pins which types may be filled in: the judgments match the
// containers' account line by line, so Json, the three system handles and a function value each
// hit one existing sentence, and one instance never converts into another. Every sentence here
// is already on the list; this segment adds none.
func TestGenericInstanceArguments(t *testing.T) {
	head := "class Box<Content> {\n    v:Content\n}\n\n"
	expectErr(t, head+"let a:Box<Socket> = new Box<Socket>(v: null)\n",
		"system handle type Socket cannot be stored in 'Box'")
	expectOK(t, head+"let a:Box<Json> = new Box<Json>(v: json.parse(\"1\"))\nconsole.print(a.v.kind())\n")
	// Function values can go into container instances (2026-11-15): it is an 8-byte entry
	// address, and the field holds it.
	expectOK(t, "method twice(v:int):int {\n    return v * 2\n}\n"+head+"let a:Box<fn(int):int> = new Box<fn(int):int>(v: twice)\nlet f:fn(int):int = a.v\nconsole.print(f(3))\n")
	expectErr(t, head+"let a:Box<int> = new Box<string>(v: \"甲\")\n",
		"expected Box<int>, got Box<string>; types do not convert automatically")
	expectOK(t, head+"let a:Box<int> = new Box<int>(v: 3)\nlet b:Box<string> = new Box<string>(v: \"甲\")\nconsole.print(a.v, b.v)\n")
	expectOK(t, head+"let a:Box<list<int>> = new Box<list<int>>(v: [1, 2])\nconsole.print(length(a.v))\n")
}

// TestGenericParameterCount pins the existing sentence for an argument-count mismatch: too
// few and too many report the same line, the container's own sentence.
func TestGenericParameterCount(t *testing.T) {
	head := "class Box<Content> {\n    v:Content\n}\n\n"
	expectErr(t, head+"let a:Box = new Box(v: 3)\n",
		"'Box' expects 1 type argument(s), got 0")
	expectErr(t, head+"let a:Box<int, string> = new Box<int>(v: 3)\n",
		"'Box' expects 1 type argument(s), got 2")
	two := "class Pair<First, Second> {\n    left:First\n    right:Second\n}\n\n"
	expectErr(t, two+"let p:Pair<int> = new Pair<int>(left: 1)\n",
		"'Pair' expects 2 type argument(s), got 1")
	// The brackets after `new` hold types too, not names: an unbound name there gets the
	// "no such type" sentence, reported at the place that wrote it.
	expectErr(t, head+"class Holder<Item> {\n    inner:Box<Item>\n}\n\nlet h:Holder<int> = new Holder<Item>(inner: null)\n",
		"undefined type 'Item'")
}

// TestGenericTemplateIsNotAType pins that the template is not itself a usable type: Box and
// Box<int> are two records and the former flattens no fields, which is what would otherwise let
// two instances crowd into one field table. A definition without parameters keeps its refusal.
// The value-building forms (`Pnt{...}`, `new Box(...)`) cannot read the brackets yet, but they
// must report the missing-brackets sentence rather than an unlocatable "Pnt has no field x".
func TestGenericTemplateIsNotAType(t *testing.T) {
	expectErr(t, "class Box<Content> {\n    v:Content\n}\n\nclass Other {\n    b:Box\n}\n",
		"'Box' expects 1 type argument(s), got 0")
	expectErr(t, "struct S {\n    v:int\n}\n\nlet x:S<int> = S{v: 1}\n",
		"type 'S' is not generic and does not take type arguments")
	expectErr(t, "struct Pnt<X> {\n    x:X\n}\n\nlet p:Pnt<int> = Pnt{x: 1}\n",
		"Pnt requires 1 type argument(s), got 0")
	expectErr(t, "class Box<Content> {\n    v:Content\n}\n\nlet a:Box<int> = new Box(v: 1)\n",
		"Box requires 1 type argument(s), got 0")
}

// TestTypeParameterNameCollisions pins the two limits on parameter names: the spelling is
// unrestricted (`Item` and `T` both parse), while colliding with a built-in name or repeating a
// name is wrong, each reported by a sentence already on the list.
func TestTypeParameterNameCollisions(t *testing.T) {
	expectErr(t, "class Box<list> {\n    v:int\n}\n\nlet a:Box<int> = new Box<int>(v: 1)\n",
		"'list' is a built-in name and cannot be used as an identifier")
	expectErr(t, "class Pair<Same, Same> {\n    left:int\n    right:int\n}\n\nlet p:Pair<int, string> = new Pair<int, string>(left: 1, right: \"甲\")\n",
		"'Same' is already defined")
	expectOK(t, "class Box<T> {\n    v:T\n}\n\nclass Pair<First, Second> {\n    left:First\n    right:Second\n}\n\nlet a:Box<int> = new Box<int>(v: 1)\nlet p:Pair<int, string> = new Pair<int, string>(left: 2, right: \"乙\")\nconsole.print(a.v, p.left, p.right)\n")
}

// TestNestedGenericInstanceFields pins instances inside instances: Holder's field names
// Box<Item>, so Holder<int> must resolve the inner one to Box<int>. The parameter mappings
// stack, and the inner resolution leaves the outer one in place (pushTypeEnv in generic.go).
func TestNestedGenericInstanceFields(t *testing.T) {
	src := `class Box<Content> {
    v:Content
}

class Holder<Item> {
    inner:Box<Item>
    tag:int
}

let h:Holder<int> = new Holder<int>(inner: new Box<int>(v: 7), tag: 1)
console.print(h.inner.v, h.tag)
`
	expectOK(t, src)
	expectErr(t, `class Box<Content> {
    v:Content
}

class Holder<Item> {
    inner:Box<Item>
}

let h:Holder<int> = new Holder<int>(inner: new Box<string>(v: "甲"))
`, "expected Box<int>, got Box<string>; types do not convert automatically")
}

// TestSelfReferentialGenericClass pins that self-reference follows the same rule as a
// declaration in the source: a field pointing back at its own type is refused, for classes too -
// measured, the non-generic `class Link { next:Link }` reports that same sentence. An instance
// may hold a field pointing at a *different* instance (`Link<int>` holding a Link<string>), since
// those are two types.
func TestSelfReferentialGenericClass(t *testing.T) {
	expectErr(t, `class Link<Item> {
    val:Item
    next:Link<Item>
}

let a:Link<int> = new Link<int>(val: 1, next: null)
`, "field cannot recursively contain its enclosing type")
	expectOK(t, `class Leaf<X> {
    v:X
}

class Link<Item> {
    val:Item
    side:Leaf<Item>
}

let a:Link<int> = new Link<int>(val: 1, side: new Leaf<int>(v: 2))
console.print(a.side.v, a.val)
`)
}

// TestGenericInstanceNotCreatedKeepsProgram pins a program that declares but never
// instantiates: one template sits in the name table and neither its field nor method table may
// be flattened, or the parameter would raise an unlocatable "no such type as Content".
func TestGenericInstanceNotCreatedKeepsProgram(t *testing.T) {
	expectOK(t, "class Box<Content> {\n    v:Content\n\n    method get():Content {\n        return v\n    }\n}\n\nconsole.print(1)\n")
}

// TestGenericInstanceMethodBodiesChecked pins bodies checked once per instance: the
// template pass checks none (`Item` has no argument attached yet), and once an instance exists
// its own types are what the body is judged against. The program below returns the same `1`
// from both instantiations: right for Box<int>, wrong for Box<string>, and only the mismatching
// instance reports - which is the evidence that each copy was checked.
func TestGenericInstanceMethodBodiesChecked(t *testing.T) {
	expectOK(t, `class Box<Content> {
    v:Content

    method get():Content {
        return 1
    }
}

let a:Box<int> = new Box<int>(v: 3)
console.print(a.get())
`)
	expectErr(t, `class Box<Content> {
    v:Content

    method get():Content {
        return 1
    }
}

let a:Box<int> = new Box<int>(v: 3)
let b:Box<string> = new Box<string>(v: "甲")
console.print(a.get(), b.get())
`, "expected string, got int; types do not convert automatically")
	// An error at another place in the body is found too: call a non-existent function and the message points at the line where it is written.
	// Other mistakes in a body are found the same way: calling a function that does not exist
	// reports on the line that wrote it.
	expectErr(t, `class Box<Content> {
    v:Content

    method get():Content {
        return nowhere(1)
    }
}

let a:Box<int> = new Box<int>(v: 3)
console.print(a.get())
`, "undefined function 'nowhere'")
}

// TestGenericInstanceBodyMintsInstances pins minting inside a body: Maker<int>'s method
// builds Box<string>. Entries added while the queue drains must keep draining, instead of a
// body going unchecked until every file's pass is over.
func TestGenericInstanceBodyMintsInstances(t *testing.T) {
	expectOK(t, `class Box<Content> {
    v:Content

    method get():Content {
        return v
    }
}

class Maker<Item> {
    seed:Item

    method make():Box<string> {
        return new Box<string>(v: "甲")
    }
}

let m:Maker<int> = new Maker<int>(seed: 1)
let b:Box<string> = m.make()
console.print(b.get(), m.seed)
`)
	expectErr(t, `class Box<Content> {
    v:Content
}

class Maker<Item> {
    seed:Item

    method make():Box<string> {
        return new Box<string>(v: 1)
    }
}

let m:Maker<int> = new Maker<int>(seed: 1)
console.print(m.make())
`, "expected string, got int; types do not convert automatically")
}

// TestGenericInstanceMethodCallsSibling pins one instance calling its own other method:
// twice() calls this.size(), the same spelling an ordinary class needs, and the landing name is
// the instance's key (Cell<int>.size) rather than the template's.
func TestGenericInstanceMethodCallsSibling(t *testing.T) {
	expectOK(t, `class Cell<T> {
    v:T

    method size():int {
        return 2
    }

    method twice():int {
        return this.size() + this.size()
    }
}

let a:Cell<int> = new Cell<int>(v: 1)
console.print(a.twice())
`)
	expectErr(t, `class Cell<T> {
    v:T

    method size():int {
        return 2
    }

    method twice():int {
        return this.sizes()
    }
}

let a:Cell<int> = new Cell<int>(v: 1)
console.print(a.twice())
`, "type Cell<int> has no field or method sizes")
}

// TestGenericFunctionCall pins the three call shapes for a top-level generic function:
// inferred when no brackets are written, bound as written when they are, and the existing
// type-mismatch sentence when two arguments disagree. When nothing can infer a parameter, a
// newly written sentence reports it.
func TestGenericFunctionCall(t *testing.T) {
	twice := `method twice<Element>(v:Element):Element {
    return v
}

`
	expectOK(t, twice+"let a:int = twice(21)\nlet b:string = twice(\"甲\")\nconsole.print(a, b)\n")
	expectErr(t, twice+"let a:int = twice(21)\nlet b:string = twice(\"甲\")\nconsole.print(a, b, twice(1.5))\nlet c:string = twice(3)\n",
		"expected string, got int; types do not convert automatically")
	// If a type parameter appears in no parameter position, there is no argument to infer it from: the new diagnostic points exactly at this case.
	// A parameter appearing in no argument position has nothing to infer it from, which is what
	// the new sentence reports.
	expectErr(t, `method noneOf<Element>(k:int):int {
    return k
}

console.print(noneOf(1))
`, "cannot infer type parameter 'Element' for 'noneOf'")
	expectOK(t, `method noneOf<Element>(k:int):int {
    return k
}

console.print(noneOf<string>(1))
`)
	// Inference works through nesting too: `list<Item>` matched against `list<int>` binds Item to int.
	// Nested positions bind too: list<Item> against list<int> binds Item to int.
	expectOK(t, `method firstOf<Item>(xs:list<Item>):Item {
    return xs[0] + 0
}

let n:int = firstOf([1, 2, 3])
console.print(n)
`)
}

// TestGenericStructLiteral pins `Pnt<int, string>{x: 1, y: "A"}`: fields are checked
// against the flattened instance, a missing field or a wrong type reports an existing sentence,
// and leaving the brackets out stays refused.
func TestGenericStructLiteral(t *testing.T) {
	head := `struct Pnt<X, Y> {
    x:X
    y:Y
}

`
	expectOK(t, head+"let p:Pnt<int, string> = Pnt<int, string>{x: 1, y: \"甲\"}\nconsole.print(p.x, p.y)\n")
	expectErr(t, head+"let p:Pnt<int, string> = Pnt<int, string>{x: \"甲\", y: 1}\n",
		"expected int, got string; types do not convert automatically")
	expectErr(t, head+"let p:Pnt<int, string> = Pnt<int, string>{x: 1}\n",
		"Pnt<int, string>'s field y was not given a value: a literal must list all fields")
	expectErr(t, head+"let p:Pnt<int, string> = Pnt{x: 1, y: 2}\n",
		"Pnt requires 2 type argument(s), got 0")
}

// TestGenericInstanceFieldRules pins instance fields against the same rules a source
// declaration faces: pointing back at itself, a cycle through two structs, a handle in a struct
// field, and Json in a class field are all refused. The type named is the instance (`A<int>`) -
// printing and error text both have to say which instance is meant.
func TestGenericInstanceFieldRules(t *testing.T) {
	expectErr(t, `struct A<X> {
    b:B<X>
}

struct B<X> {
    a:A<X>
}

let x:A<int> = A<int>{b: B<int>{a: x}}
`, "circular field dependency in struct 'A<int>'")
	// Field rules can only be decided when the instance is generated: the template pass does not check fields (`X` in `Holder<X>` has no argument yet),
	// so the message below is only reported once `Want<int>` is actually generated.
	// Field rules can only be judged once an instance exists: the template pass checks no fields
	// (the `X` inside `Holder<X>` has no argument yet), so the sentence below appears when
	// `Want<int>` is actually built.
	expectErr(t, `class Holder<X> {
    v:X
}

struct Want<X> {
    h:Holder<X>
}

let w:Want<int> = Want<int>{h: null}
`, "struct field must be a value type, string, or struct, got Holder<int>")
}

// TestTemplateSignatureMintsNoInstance pins that the editor's template signature mints no
// instance: build<T>(v:T):Counter<T> names another parameterized type in its return, and laying
// that line out only builds a reader-facing string - no name table entry, no Instances entry, no
// queued body, no report. An instance built from the placeholder T is never used by a program, so
// emitting it would be dead weight. That this pass must run in the file that defines the template
// is pinned by cmd/nf's TestGenericPackageInstantiatesOnUsingSide: resolving Counter for the
// package's build in the project's context used to answer the no-such-type sentence.
func TestTemplateSignatureMintsNoInstance(t *testing.T) {
	src := `class Counter<Item> {
    v:Item

    method get():Item {
        return v
    }
}

method build<T>(v:T):Counter<T> {
    return new Counter<T>(v: v)
}

let c:Counter<int> = build(1)
console.print(c.get())
`
	errs, facts := RunWithFacts(&Program{Files: []*ast.File{mustFile(t, "t.nf", src)}, Entry: "t.nf"}, true)
	if len(errs) > 0 {
		t.Fatalf("编辑器那一栏不该报出东西：%v", msgs(errs))
	}
	if got := facts.Signature("build"); got != "build(v: T): Counter<T>" {
		t.Errorf("模板那一行的签名不对：得到 %q", got)
	}
	for key := range facts.Instances {
		if key == "Counter<T>" {
			t.Errorf("占位实参生成了一只从来没人用的实例：%s", key)
		}
	}
}

// TestGenericRecursionIsStopped pins the depth limit. A body that passes a larger type to
// itself (f<T> calling f<list<T>>) is valid at every single step, so the pending queue would
// grow until the checker ran out of memory; the limit reports a sentence instead.
func TestGenericRecursionIsStopped(t *testing.T) {
	expectErr(t, `method f<T>(x:T):int {
    return f<list<T>>([x])
}

console.print(f<int>(1))
`, "generic instantiation nests type arguments more than 32 levels deep")
}

func TestSingleInterfaceGenericBounds(t *testing.T) {
	common := `interface Printable {
    label:string
    method format():string
}

interface RichPrintable base Printable {
    method detail():string
}

class Note base Printable {
    method format():string {
        return this.label
    }
}

class Report base RichPrintable {
    method format():string {
        return this.label
    }
    method detail():string {
        return this.label
    }
}

class Plain {
    id:int
}
`
	// Valid function, class, and transitive base-interface satisfaction.
	expectOK(t, common+`
method render<T:Printable>(item:T):string {
    return item.format() + item.label
}

class Printer<T:Printable> {
    doc:T
    method show():string {
        return this.doc.format()
    }
}

let n:Note = new Note(label: "hi")
let r:Report = new Report(label: "rep")
console.print(render(n), render(r))
let p:Printer<Report> = new Printer<Report>(doc: take r)
console.print(p.show())
`)

	// Non-implementing class and primitive rejected at instantiation.
	expectErr(t, common+`
method render<T:Printable>(item:T):string {
    return item.format()
}

let pl:Plain = new Plain(id: 1)
console.print(render(pl))
`, "type Plain does not implement interface 'Printable' required by type parameter 'T'")

	expectErr(t, common+`
method render<T:Printable>(item:T):string {
    return item.format()
}
console.print(render(42))
`, "type int does not implement interface 'Printable' required by type parameter 'T'")

	// Non-interface bound rejected at declaration time.
	expectErr(t, common+`
method badBound<T:Plain>(item:T) {
}
`, "generic constraint 'Plain' on type parameter 'T' must be an interface")

	// Declaration-time body check catches missing member on bounded type parameter with zero callers.
	expectErr(t, common+`
method broken<T:Printable>(item:T):string {
    return item.nope()
}
`, "type parameter T (constrained by Printable) has no field or method nope")

	// Distinct type parameters with the same interface bound cannot be conflated.
	expectErr(t, common+`
method mix<T:Printable, U:Printable>(take a:T, take b:U):T {
    return b
}
`, "expected T, got U; types do not convert automatically")

	// Constrained generic struct and tagged enum.
	expectOK(t, `interface HasX {
    x:int
}
struct Vec base HasX {
    y:int
}
struct Wrap<T:HasX> {
    v:T
}
let w:Wrap<Vec> = Wrap<Vec>{v: Vec{x: 1, y: 2}}
console.print(w.v.x)
`)
	expectErr(t, common+`
enum Boxed<T:Printable> {
    Empty
    Full(item:T)
}
let e:Boxed<Plain> = Boxed<Plain>.Empty
`, "type Plain does not implement interface 'Printable' required by type parameter 'T'")
}
