// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

package check

// Whole-block named import and the `pkg.thing` access form.
//
// This does not read from disk: the correspondence between package roots and import statements is
// filled into Program's two tables by the loading side; the checker layer only recognizes these
// two tables (the `pkgload` side has a separate actual-run test covering the disk-reading path).

import (
	"testing"

	"neflang.org/nf/internal/ast"
)

const pkgMain = "C:/p/main.nf"
const pkgFacade = "C:/p/libs/greet.nfpack/greet.nf"
const pkgRoot = "C:/p/libs/greet.nfpack"

// pkgRun takes a facade source file and an entry source file and assembles a two-file program:
// the facade says it belongs to the libs/greet.nfpack package, and the entry's
// `import greet from "libs/greet"` points to it.
func pkgRun(t *testing.T, facadeSrc, mainSrc string) []Error {
	t.Helper()
	greet := mustFile(t, pkgFacade, facadeSrc)
	main := mustFile(t, pkgMain, mainSrc)
	prog := &Program{
		Files:    []*ast.File{greet, main},
		Entry:    pkgMain,
		PkgRefs:  map[string]string{},
		PkgRoots: map[string]string{pkgFacade: pkgRoot},
	}
	prog.PkgRefs[PkgRefKey(pkgMain, "libs/greet")] = pkgRoot
	return Run(prog)
}

// Functions and types exported by a package, accessed by dot from outside, both work.
const pkgGreetSrc = `export struct Pair {
    left:int
}

method hidden():int {
    return 7
}

export method make():Pair {
    return Pair { left: 1 }
}

export method twice(n:int):int {
    return n * 2
}
`

func TestPackageImportCallAndType(t *testing.T) {
	errs := pkgRun(t, pkgGreetSrc, `import greet from "libs/greet"

let p:greet.Pair = greet.make()
console.print(p.left, greet.twice(3))
`)
	if len(errs) > 0 {
		t.Fatalf("functions and types in the package should both be accessible, actual errors: %v", msgs(errs))
	}
}

// The six rejection spots, each covering one complete message.
func TestPackageImportRefused(t *testing.T) {
	t.Run("no export written", func(t *testing.T) {
		errs := pkgRun(t, pkgGreetSrc, `import greet from "libs/greet"

console.print(greet.hidden())
`)
		expectMsg(t, errs, "hidden in greet does not have export written: a package only hands out exported things")
	})

	t.Run("not in the package", func(t *testing.T) {
		errs := pkgRun(t, pkgGreetSrc, `import greet from "libs/greet"

console.print(greet.nothere())
`)
		expectMsg(t, errs, "the greet package does not export nothere")
	})

	t.Run("函数名当类型写", func(t *testing.T) {
		errs := pkgRun(t, pkgGreetSrc, `import greet from "libs/greet"

let p:greet.twice = 1
console.print(p)
`)
		expectMsg(t, errs, "greet 里的 twice 是一个函数，不能当类型写")
	})

	t.Run("引进来却没用", func(t *testing.T) {
		errs := pkgRun(t, pkgGreetSrc, `import greet from "libs/greet"

console.print(1)
`)
		expectMsg(t, errs, "import 了 greet 这个包却没用到")
	})

	t.Run("同一个挂名挂两次", func(t *testing.T) {
		greet := mustFile(t, pkgFacade, pkgGreetSrc)
		main := mustFile(t, pkgMain, `import greet from "libs/greet"
import greet from "libs/greet"

console.print(greet.twice(1))
`)
		prog := &Program{
			Files:    []*ast.File{greet, main},
			Entry:    pkgMain,
			PkgRefs:  map[string]string{PkgRefKey(pkgMain, "libs/greet"): pkgRoot},
			PkgRoots: map[string]string{pkgFacade: pkgRoot},
		}
		expectMsg(t, Run(prog), "greet 这个名字已经挂过一个包了：一个挂名只能指一个包")
	})

	t.Run("与本文件的定义撞", func(t *testing.T) {
		greet := mustFile(t, pkgFacade, pkgGreetSrc)
		main := mustFile(t, pkgMain, `import greet from "libs/greet"

method greet():int {
    return 1
}
console.print(greet())
`)
		prog := &Program{
			Files:    []*ast.File{greet, main},
			Entry:    pkgMain,
			PkgRefs:  map[string]string{PkgRefKey(pkgMain, "libs/greet"): pkgRoot},
			PkgRoots: map[string]string{pkgFacade: pkgRoot},
		}
		expectMsg(t, Run(prog), "本文件里已经有 greet 这个名字，包的挂名不能与它撞：给这句 import 换个挂名")
	})

	t.Run("挂名占了标准库的组名", func(t *testing.T) {
		greet := mustFile(t, "C:/p/libs/time.nfpack/time.nf", pkgGreetSrc)
		main := mustFile(t, pkgMain, `import time from "libs/time"

console.print(time.twice(1))
`)
		prog := &Program{
			Files:    []*ast.File{greet, main},
			Entry:    pkgMain,
			PkgRefs:  map[string]string{PkgRefKey(pkgMain, "libs/time"): "C:/p/libs/time.nfpack"},
			PkgRoots: map[string]string{"C:/p/libs/time.nfpack/time.nf": "C:/p/libs/time.nfpack"},
		}
		expectMsg(t, Run(prog), "time 是标准库的组名，包的挂名不能用它")
	})

	t.Run("装载那一头没解析出来", func(t *testing.T) {
		main := mustFile(t, pkgMain, `import greet from "libs/greet"

console.print(greet.twice(1))
`)
		prog := &Program{Files: []*ast.File{main}, Entry: pkgMain}
		expectMsg(t, Run(prog), `找不到 import 的包 "libs/greet"`)
	})

	t.Run("包里的名字点两层", func(t *testing.T) {
		errs := pkgRun(t, pkgGreetSrc, `import greet from "libs/greet"

let p:greet.Pair.left = 1
console.print(p)
`)
		expectMsg(t, errs, "包里的名字只点一层：greet.Pair.left 这样写认不出")
	})
}

func expectMsg(t *testing.T, errs []Error, want string) {
	t.Helper()
	for _, e := range errs {
		if e.Msg == want {
			return
		}
	}
	t.Fatalf("没报出整句 %q；实际报错：%v", want, msgs(errs))
}
