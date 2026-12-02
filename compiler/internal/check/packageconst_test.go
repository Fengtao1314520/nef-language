// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

package check

// A package-exported number (`export const`) is readable by dot outside the package.
//
// Previously only two things were done: `greet.make()` is a function (check-side memberPkgFunc),
// `greet.Pair` is a type name (the double-name branch on the resolveType side); `greet.LIMIT`,
// which takes a number, had no such path and reported "this package does not export LIMIT" - the
// name clearly had export written on it.
//
// The value-type side has no ownership problem: `const` can only pair with value types (checked
// in def.go's hoistTopDecls), and reading it out is just a number, so there is no case of two
// people holding the same block. The `export shared` half is defined as not handed to outside the
// package; to hand it out, write a function.

import "testing"

const pkgConstSrc = `export const LIMIT:int = 4096
export const RATIO:float = 1.5
export const ready:boolean = true
export const code_assert_failed:int = 206
const priv:int = 1
export shared counter:int = 0

export method twice(n:int):int {
    return n * 2
}
`

// Several correct spellings: read directly, participate in arithmetic, serve as an argument,
// assign to a name.
func TestPackageConstIsReadable(t *testing.T) {
	errs := pkgRun(t, pkgConstSrc, `import greet from "libs/greet"

let n:int = greet.LIMIT
console.print(n + 1, greet.RATIO, greet.ready, greet.LIMIT * 2)
console.print(greet.twice(greet.LIMIT))
method later() {
    throw (greet.code_assert_failed, "标题不对")
}
later()
`)
	if len(errs) > 0 {
		t.Fatalf("a package-exported number should be readable, actual errors: %v", msgs(errs))
	}
}

// The type read out follows: using the int number as text is rejected.
func TestPackageConstKeepsItsType(t *testing.T) {
	errs := pkgRun(t, pkgConstSrc, `import greet from "libs/greet"

let s:string = greet.LIMIT
console.print(s)
`)
	expectMsg(t, errs, "expected string, got int; types do not convert automatically")
}

func TestPackageConstRefused(t *testing.T) {
	t.Run("number without export", func(t *testing.T) {
		errs := pkgRun(t, pkgConstSrc, `import greet from "libs/greet"

console.print(greet.priv)
`)
		expectMsg(t, errs, "greet member priv is not exported; packages only expose exported members")
	})

	t.Run("called as a function", func(t *testing.T) {
		errs := pkgRun(t, pkgConstSrc, `import greet from "libs/greet"

console.print(greet.LIMIT())
`)
		expectMsg(t, errs, "LIMIT is a package-exported number and cannot be called")
	})

	t.Run("shared still not readable", func(t *testing.T) {
		errs := pkgRun(t, pkgConstSrc, `import greet from "libs/greet"

console.print(greet.counter)
`)
		expectMsg(t, errs, "greet member counter is 'export shared': it is shared only inside the package and cannot be read outside")
	})

	t.Run("往它里面写", func(t *testing.T) {
		errs := pkgRun(t, pkgConstSrc, `import greet from "libs/greet"

greet.LIMIT = 3
console.print(greet.LIMIT)
`)
		expectMsg(t, errs, "cannot assign to const 'greet.LIMIT'")
	})

	t.Run("自增减", func(t *testing.T) {
		errs := pkgRun(t, pkgConstSrc, `import greet from "libs/greet"

greet.LIMIT++
console.print(greet.LIMIT)
`)
		expectMsg(t, errs, "cannot increment or decrement const 'greet.LIMIT'")
	})
}
