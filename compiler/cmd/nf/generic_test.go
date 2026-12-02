// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

// generic_test.go pins cross-package generics: a package defines declarations with type
// parameters and the project instantiates them with other types. These run real subprocesses
// through the whole package-loading path (the nf.json dependency, the package root inside name
// keys), the same way pack_test.go does.
//
// One existing limitation shapes the spelling: `new` accepts a single name only, and
// `new pkg.Type(...)` has never been accepted by this compiler (a value of a type like
// greet.Pair arrives through a function the package exports). So the instances here come from
// exported functions, and the project receives them with type annotations.
package main

import (
	"path/filepath"
	"strings"
	"testing"
)

// TestGenericPackageInstantiatesOnUsingSide pins "instances are built on the using side":
// the container keeps source files, and the package itself uses Counter<int> once; the project
// wants Counter<string> and Counter<float>, and those two come
// into being during the project's own compile.
func TestGenericPackageInstantiatesOnUsingSide(t *testing.T) {
	exe := nfExe(t)
	root := t.TempDir()
	write(t, root, "nf.json", `{"deps": { "counters": "1.0" } }`)
	write(t, root, "libs/counters/nf.json", `{"name": "counters", "version": "1.0", "deps": {}}`)
	write(t, root, "libs/counters/counters.nf", `export class Counter<Item> {
    v:Item

    method get():Item {
        return v
    }

    method plus(k:Item):Item {
        v = k
        return v
    }
}

export method build<T>(v:T):Counter<T> {
    return new Counter<T>(v: v)
}

export method sample():int {
    let c:Counter<int> = build(1)
    return c.get()
}
`)
	write(t, root, "main.nf", `import counters from "libs/counters"

let a:counters.Counter<string> = counters.build("甲")
let b:counters.Counter<float> = counters.build(1.5)
console.print(counters.sample(), a.get(), b.plus(2.5), b.get())
console.print(counters.build(7), counters.build("乙"))
`)
	out, code := nfRun(t, exe, filepath.Join(root, "main.nf"))
	if code != 0 {
		t.Fatalf("instantiating a package generic in the project should work (%d): %s", code, out)
	}
	want := "1 甲 2.5 2.5\nCounter<int> { v: 7 } Counter<string> { v: \"乙\" }\n"
	if out != want {
		t.Errorf("got %q, want %q", out, want)
	}
}

// TestTwoPackagesWithSameGenericName pins the package root inside an instance's key: two
// packages each define a class Cell<T> with different fields, and the project uses both. Merge
// the keys and printing and destruction follow the other one's shape - the same rule that keeps
// a project's `Pair` apart from a package's same-named Pair, brackets and all.
func TestTwoPackagesWithSameGenericName(t *testing.T) {
	exe := nfExe(t)
	root := t.TempDir()
	write(t, root, "nf.json", `{"deps": { "left": "1.0", "right": "1.0" } }`)
	write(t, root, "libs/left/nf.json", `{"name": "left", "version": "1.0", "deps": {}}`)
	write(t, root, "libs/left/left.nf", `export class Cell<T> {
    a:T
}

export method makeCell<T>(v:T):Cell<T> {
    return new Cell<T>(a: v)
}
`)
	write(t, root, "libs/right/nf.json", `{"name": "right", "version": "1.0", "deps": {}}`)
	write(t, root, "libs/right/right.nf", `export class Cell<T> {
    a:T
    b:int
}

export method makeCell<T>(v:T):Cell<T> {
    return new Cell<T>(a: v, b: 7)
}
`)
	write(t, root, "main.nf", `import left from "libs/left"
import right from "libs/right"

let x:left.Cell<int> = left.makeCell(1)
let y:right.Cell<string> = right.makeCell("甲")
console.print(x, y)
`)
	out, code := nfRun(t, exe, filepath.Join(root, "main.nf"))
	if code != 0 {
		t.Fatalf("两只同名不同包的泛型该跑通（%d）：%s", code, out)
	}
	if !strings.Contains(out, "Cell<int> { a: 1 }") || !strings.Contains(out, `Cell<string> { a: "甲", b: 7 }`) {
		t.Errorf("两只实例的打印该各自按自己的形状：got %q", out)
	}
}

// TestGenericPackageRefusesProjectNames pins that a package still cannot see the project
// once instantiation is involved: a generic field in the package naming a type only the project
// defines reports inside the package's file, drawn out by the project building that instance.
func TestGenericPackageRefusesProjectNames(t *testing.T) {
	exe := nfExe(t)
	root := t.TempDir()
	write(t, root, "nf.json", `{"deps": { "inner": "1.0" } }`)
	write(t, root, "libs/inner/nf.json", `{"name": "inner", "version": "1.0", "deps": {}}`)
	write(t, root, "libs/inner/inner.nf", `export class Holder<T> {
    v:T
    w:ProjectOnly
}

export method makeHolder<T>(v:T):Holder<T> {
    return new Holder<T>(v: v, w: null)
}
`)
	write(t, root, "main.nf", `import inner from "libs/inner"

struct ProjectOnly {
    n:int
}

method probe(h:inner.Holder<int>) {
    console.print(1)
}

probe(inner.makeHolder(1))
`)
	out, code := nfRun(t, exe, "check", filepath.Join(root, "main.nf"))
	if code == 0 || !strings.Contains(out, "undefined type 'ProjectOnly'") {
		t.Errorf("包里的字段写工程里的类型名该被拦住（%d）：%s", code, out)
	}
	if !strings.Contains(out, "inner.nf") {
		t.Errorf("报错该归到定义它的那份包文件：%s", out)
	}
}

// TestTwoPackagesSameInstanceName covers the case `TestTwoPackagesWithSameGenericName` does not:
// TestTwoPackagesSameInstanceName covers the one case TestTwoPackagesWithSameGenericName does
// not: two packages each declare class Cell<T> with different fields and the project instantiates
// both with the same argument. There the keys differ by themselves; here both read Cell<int>, so only
// the package root inside the internal key tells them apart. Merge them and printing loses "b: 7"
// while the heavier release walks a three-field shape over a two-field block. This also settles the
// question left open before work started, which asked for a new rejection sentence on duplicate
// instance names: measured, none is needed - the internal key carries the package root, so
// two same-named instances were never the same slot and nothing collides. The error list grows by
// nothing.
func TestTwoPackagesSameInstanceName(t *testing.T) {
	exe := nfExe(t)
	root := t.TempDir()
	write(t, root, "nf.json", `{"deps": { "left": "1.0", "right": "1.0" } }`)
	write(t, root, "libs/left/nf.json", `{"name": "left", "version": "1.0", "deps": {}}`)
	write(t, root, "libs/left/left.nf", `export class Cell<T> {
    a:T
}

export method makeCell<T>(v:T):Cell<T> {
    return new Cell<T>(a: v)
}
`)
	write(t, root, "libs/right/nf.json", `{"name": "right", "version": "1.0", "deps": {}}`)
	write(t, root, "libs/right/right.nf", `export class Cell<T> {
    a:T
    b:int
}

export method makeCell<T>(v:T):Cell<T> {
    return new Cell<T>(a: v, b: 7)
}
`)
	write(t, root, "main.nf", `import left from "libs/left"
import right from "libs/right"

let x:left.Cell<int> = left.makeCell(1)
let y:right.Cell<int> = right.makeCell(2)
console.print(x, y)
`)
	out, code := nfRun(t, exe, filepath.Join(root, "main.nf"))
	if code != 0 {
		t.Fatalf("两只同名同实参的实例该各自一格（%d）：%s", code, out)
	}
	want := "Cell<int> { a: 1 } Cell<int> { a: 2, b: 7 }\n"
	if out != want {
		t.Fatalf("两只实例的键合成一格了：\n got %q\nwant %q", out, want)
	}
}
