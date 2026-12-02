// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

// packagename_test.go covers two things after the name table carries package qualification:
// two same-named things each belong to their own package; a facade cannot hand out a type from a
// dependency.
//
// Same approach as packageimport_test.go: no disk reading; the correspondence between package
// roots and import statements is filled into Program's three tables (PkgRefs, PkgRoots,
// Facades) by the loading side; the checker layer only recognizes these three tables.

package check

import (
	"testing"

	"neflang.org/nf/internal/ast"
)

const aaFacade = "C:/p/libs/aa.nfpack/aa.nf"
const aaRoot = "C:/p/libs/aa.nfpack"
const bbFacade = "C:/p/libs/bb.nfpack/bb.nf"
const bbRoot = "C:/p/libs/bb.nfpack"

// aaSrc and bbSrc each have a `Pair` with different fields. When the name table stores by bare
// name, the second one is rejected with "Pair is already defined"; with package qualification,
// the two each belong to their own package root.
const aaSrc = `export struct Pair {
    left:int
}

export method make():Pair {
    return Pair { left: 1 }
}
`

const bbSrc = `export struct Pair {
    name:string
}

export method make():Pair {
    return Pair { name: "hi" }
}
`

// twoPkg assembles an "entry + two packages" program.
func twoPkg(t *testing.T, mainSrc string) *Program {
	t.Helper()
	aa := mustFile(t, aaFacade, aaSrc)
	bb := mustFile(t, bbFacade, bbSrc)
	main := mustFile(t, pkgMain, mainSrc)
	return &Program{
		Files: []*ast.File{main, aa, bb},
		Entry: pkgMain,
		PkgRefs: map[string]string{
			PkgRefKey(pkgMain, "libs/aa"): aaRoot,
			PkgRefKey(pkgMain, "libs/bb"): bbRoot,
		},
		PkgRoots: map[string]string{aaFacade: aaRoot, bbFacade: bbRoot},
	}
}

// Two packages each have a Pair; using them together should not collide.
func TestTwoPackagesSameTypeName(t *testing.T) {
	errs := Run(twoPkg(t, `import aa from "libs/aa"
import bb from "libs/bb"

let x:aa.Pair = aa.make()
let y:bb.Pair = bb.make()
console.print(x.left, y.name)
`))
	if len(errs) > 0 {
		t.Fatalf("two same-named Pairs should each belong to their own package, actual errors: %v", msgs(errs))
	}
}

// Belonging to different package roots means two types: catching bb.make()'s return with
// aa.Pair must be rejected, and the message must carry each package root - looking only at the
// bare name cannot tell which one it is.
func TestSameTypeNameFromTwoPackagesNotInterchangeable(t *testing.T) {
	want := "expected " + aaRoot + "/Pair, got " + bbRoot + "/Pair; types do not convert automatically"
	expectMsg(t, Run(twoPkg(t, `import aa from "libs/aa"
import bb from "libs/bb"

let x:aa.Pair = bb.make()
console.print(x.left)
`)), want)
}

// Two versions of the same package side by side: the two `c` values have different package roots (each imported from its own package) and do not interfere.
func TestTwoVersionsOfOnePackage(t *testing.T) {
	c13 := mustFile(t, "C:/p/libs/big1.nfpack/pkg/c/1.3.0/c.nf", `export struct Pair {
    left:int
}

export method make():Pair {
    return Pair { left: 13 }
}
`)
	c20 := mustFile(t, "C:/p/libs/big2.nfpack/pkg/c/2.0.0/c.nf", `export struct Pair {
    left:int
}

export method make():Pair {
    return Pair { left: 20 }
}
`)
	big1 := mustFile(t, "C:/p/libs/big1.nfpack/big1.nf", `import c from "libs/c"

export method value():int {
    let p:c.Pair = c.make()
    return p.left
}
`)
	big2 := mustFile(t, "C:/p/libs/big2.nfpack/big2.nf", `import c from "libs/c"

export method value():int {
    let p:c.Pair = c.make()
    return p.left
}
`)
	main := mustFile(t, pkgMain, `import big1 from "libs/big1"
import big2 from "libs/big2"

console.print(big1.value(), big2.value())
`)
	const r13 = "C:/p/libs/big1.nfpack/pkg/c/1.3.0"
	const r20 = "C:/p/libs/big2.nfpack/pkg/c/2.0.0"
	prog := &Program{
		Files: []*ast.File{main, big1, big2, c13, c20},
		Entry: pkgMain,
		PkgRefs: map[string]string{
			PkgRefKey(pkgMain, "libs/big1"): "C:/p/libs/big1.nfpack",
			PkgRefKey(pkgMain, "libs/big2"): "C:/p/libs/big2.nfpack",
			PkgRefKey(big1.Path, "libs/c"):  r13,
			PkgRefKey(big2.Path, "libs/c"):  r20,
		},
		PkgRoots: map[string]string{
			"C:/p/libs/big1.nfpack/big1.nf": "C:/p/libs/big1.nfpack",
			"C:/p/libs/big2.nfpack/big2.nf": "C:/p/libs/big2.nfpack",
			c13.Path:                        r13,
			c20.Path:                        r20,
		},
	}
	if errs := Run(prog); len(errs) > 0 {
		t.Fatalf("同一个包的两份版本该能并存，实际报错：%v", msgs(errs))
	}
}

// The brace form of import may not point inside a package: it is for files in a project to reference one another.
func TestBraceImportIntoPackageRefused(t *testing.T) {
	aa := mustFile(t, aaFacade, aaSrc)
	bb := mustFile(t, bbFacade, bbSrc)
	main := mustFile(t, pkgMain, `import { Pair } from "./libs/aa.nfpack/aa.nf"

let x:Pair = 1
console.print(x)
`)
	prog := &Program{
		Files:    []*ast.File{main, aa, bb},
		Entry:    pkgMain,
		PkgRefs:  map[string]string{PkgRefKey(pkgMain, "libs/aa"): aaRoot},
		PkgRoots: map[string]string{aaFacade: aaRoot, bbFacade: bbRoot},
	}
	expectMsg(t, Run(prog), "'./libs/aa.nfpack/aa.nf' belongs to a package; use 'import <alias> from \"...\"' instead of named imports")
}

// Files inside a package cannot reference project-level things in reverse: the same package must still compile when used in a different project.
func TestPackageImportingProjectFileRefused(t *testing.T) {
	helper := mustFile(t, "C:/p/libs/util.nf", `export method far():int { return 1 }`)
	aa := mustFile(t, aaFacade, `import { far } from "../util.nf"

export method value():int {
    return far()
}
`)
	main := mustFile(t, pkgMain, `import aa from "libs/aa"

console.print(aa.value())
`)
	prog := &Program{
		Files:    []*ast.File{main, helper, aa},
		Entry:    pkgMain,
		PkgRefs:  map[string]string{PkgRefKey(pkgMain, "libs/aa"): aaRoot},
		PkgRoots: map[string]string{aaFacade: aaRoot},
	}
	expectMsg(t, Run(prog), "package file cannot import '../util.nf' from outside its own package")
}

// Two files within the package referencing each other via braces still work: this rule only governs stepping outside the package.
func TestSiblingFileInSamePackageOkay(t *testing.T) {
	helper := mustFile(t, aaRoot+"/inner.nf", `export method twice(n:int):int { return n * 2 }`)
	aa := mustFile(t, aaFacade, `import { twice } from "./inner.nf"

export method value():int {
    return twice(3)
}
`)
	main := mustFile(t, pkgMain, `import aa from "libs/aa"

console.print(aa.value())
`)
	prog := &Program{
		Files:    []*ast.File{main, aa, helper},
		Entry:    pkgMain,
		PkgRefs:  map[string]string{PkgRefKey(pkgMain, "libs/aa"): aaRoot},
		PkgRoots: map[string]string{aaFacade: aaRoot, helper.Path: aaRoot},
	}
	if errs := Run(prog); len(errs) > 0 {
		t.Fatalf("同包内花括号引该认，实际报错：%v", msgs(errs))
	}
}

// depProgram assembles a program of "facade + the dependencies it imports"; onFacade marks whether this copy is imported as a facade.
func depProgram(t *testing.T, facadeSrc string, onFacade bool) *Program {
	t.Helper()
	const layer = "C:/p/libs/aa.nfpack/pkg/c/1.0"
	dep := mustFile(t, layer+"/c.nf", `export struct Pair {
    left:int
}
`)
	facade := mustFile(t, aaFacade, facadeSrc)
	main := mustFile(t, pkgMain, `import aa from "libs/aa"

console.print(1)
`)
	prog := &Program{
		Files:    []*ast.File{main, facade, dep},
		Entry:    pkgMain,
		PkgRefs:  map[string]string{PkgRefKey(pkgMain, "libs/aa"): aaRoot, PkgRefKey(facade.Path, "libs/c"): layer},
		PkgRoots: map[string]string{aaFacade: aaRoot, dep.Path: layer},
	}
	if onFacade {
		prog.Facades = map[string]bool{aaFacade: true}
	}
	return prog
}

const leakyFacadeSrc = `import c from "libs/c"

export method value(x:c.Pair):int {
    return x.left
}
`

// A type handed out by the facade must be one defined by this package.
func TestFacadeMayNotLeakDependencyType(t *testing.T) {
	expectMsg(t, Run(depProgram(t, leakyFacadeSrc, true)),
		"package entry file cannot export type 'Pair' from another package")
}

// When the same source file is not used as a facade, it is not rejected: other files in the package may use the dependency.
func TestLeakRuleOnlyAppliesToFacade(t *testing.T) {
	errs := Run(depProgram(t, leakyFacadeSrc, false))
	for _, e := range errs {
		if e.Msg == "Pair 是别的包里的类型：门面只能导出这个包自己定义的类型" {
			t.Fatalf("这一条只管门面：%v", msgs(errs))
		}
	}
}

// The facade handing out a type defined in its own package is not a leak.
func TestFacadeOwnTypeOkay(t *testing.T) {
	src := `import c from "libs/c"

struct Inner {
    n:int
}

export struct Wrap {
    inner:Inner
}

export method value(w:Wrap):int {
    return w.inner.n
}
`
	errs := Run(depProgram(t, src, true))
	for _, e := range errs {
		if e.Msg == "Inner 是别的包里的类型：门面只能导出这个包自己定义的类型" ||
			e.Msg == "Wrap 是别的包里的类型：门面只能导出这个包自己定义的类型" {
			t.Fatalf("自己包里的类型不该被拦：%v", msgs(errs))
		}
	}
}

// Types inside angle brackets count too: `list<c.Pair>` still hands out a type from another package.
func TestFacadeLeakInsideContainer(t *testing.T) {
	src := `import c from "libs/c"

export method value(xs:list<c.Pair>):int {
    return 0
}
`
	expectMsg(t, Run(depProgram(t, src, true)),
		"package entry file cannot export type 'Pair' from another package")
}

// The alias `export type Row = Pair` inside the package is also recognised as `a.Row` from outside: value construction and the field table follow
// the fully resolved type (alias keys are also stored per package).
func TestPackageExportedAlias(t *testing.T) {
	facade := mustFile(t, aaFacade, `export struct Pair {
    left:int
}

export type Row = Pair

export method make():Row {
    return Pair { left: 3 }
}
`)
	main := mustFile(t, pkgMain, `import aa from "libs/aa"

let r:aa.Row = aa.make()
console.print(r.left)
`)
	prog := &Program{
		Files:    []*ast.File{main, facade},
		Entry:    pkgMain,
		PkgRefs:  map[string]string{PkgRefKey(pkgMain, "libs/aa"): aaRoot},
		PkgRoots: map[string]string{aaFacade: aaRoot},
	}
	if errs := Run(prog); len(errs) > 0 {
		t.Fatalf("包里导出的别名该当类型用，实际报错：%v", msgs(errs))
	}
}

// Project-level names are invisible to the package: a file inside the package referencing a type that exists only in the project reports "no such type".
func TestPackageCannotSeeProjectNames(t *testing.T) {
	helper := mustFile(t, "C:/p/util.nf", `export struct Point {
    x:int
}
`)
	aa := mustFile(t, aaFacade, `export method make():Point {
    return Point { x: 1 }
}
`)
	main := mustFile(t, pkgMain, `import { Point } from "./util.nf"
import aa from "libs/aa"

let p:Point = Point { x: 2 }
console.print(p.x)
`)
	prog := &Program{
		Files:    []*ast.File{main, helper, aa},
		Entry:    pkgMain,
		PkgRefs:  map[string]string{PkgRefKey(pkgMain, "libs/aa"): aaRoot},
		PkgRoots: map[string]string{aaFacade: aaRoot},
	}
	expectMsg(t, Run(prog), "undefined type 'Point'")
}

// An aliased type under a different name should still be the same type: the field table and shape only look at the canonical name at the definition site.
func TestAliasedImportIsTheSameType(t *testing.T) {
	helper := mustFile(t, "C:/p/util.nf", `export struct Point {
    x:int
}

export method make():Point {
    return Point { x: 1 }
}
`)
	main := mustFile(t, pkgMain, `import { Point as P, make } from "./util.nf"

let a:P = make()
console.print(a.x)
`)
	prog := &Program{Files: []*ast.File{main, helper}, Entry: pkgMain}
	if errs := Run(prog); len(errs) > 0 {
		t.Fatalf("改名引来的类型该是同一只，实际报错：%v", msgs(errs))
	}
}
