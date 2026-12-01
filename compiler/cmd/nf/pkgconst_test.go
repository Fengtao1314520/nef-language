// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

// pkgconst_test.go pins this behavior: a package-exported `const` is readable by dot outside the
// package, and the value read is the same string on both paths (in-memory run and product
// generation).
//
// This checks "after the checker accepts it, can the backend really read that one static slot":
// static slots are arranged by declaration node, in execution order, and the package file's top-
// level names are arranged before the entry point, so reading it in the entry point gets the same
// slot. The checker-side rules (no export, shared, called as a function, written into, self-
// increment) are pinned sentence by sentence in `internal/check/packageconst_test.go`, not
// repeated here.
package main

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const pkgConstFacade = `export const LIMIT:int = 4096
export const ratio:float = 0.5
export const ready:boolean = true
const priv:int = 1

export method twice(n:int):int {
    return n * 2
}
`

func TestReadsPackageConst(t *testing.T) {
	nf := nfExe(t)
	root := t.TempDir()
	write(t, root, "nf.json", `{"deps": { "greet": "1.0" } }`)
	write(t, root, "libs/greet/nf.json", `{"name": "greet", "version": "1.0", "deps": {}}`)
	write(t, root, "libs/greet/greet.nf", pkgConstFacade)
	write(t, root, "main.nf", `import greet from "libs/greet"

let n:int = greet.LIMIT
console.print(n + 4, greet.twice(greet.LIMIT), greet.ratio, greet.ready)
`)

	jit, code := runNf(t, nf, filepath.Join(root, "main.nf"))
	if code != 0 {
		t.Fatalf("reading a package-exported const should work (%d): %s", code, jit)
	}
	if want := "4100 8192 0.5 true\n"; jit != want {
		t.Fatalf("in-memory run got %q, want %q", jit, want)
	}

	out := filepath.Join(t.TempDir(), "main.exe")
	if _, code := runNf(t, nf, "build", filepath.Join(root, "main.nf"), "-o", out); code != 0 {
		t.Fatalf("nf build exit code is %d", code)
	}
	b, err := exec.Command(out).Output()
	if err != nil {
		t.Fatalf("running product failed: %v", err)
	}
	if string(b) != jit {
		t.Fatalf("product gave %q, in-memory run gave %q, two paths differ", string(b), jit)
	}
}

// The top-level "use before write" rule holds here too: a package const's position in the facade
// file does not affect readability; the static slot is arranged first, the value computed later.
// This tests "the value is in the slot only after the package's own top-level runs".
func TestPackageConstValueIsItsOwnTopLevelRun(t *testing.T) {
	nf := nfExe(t)
	root := t.TempDir()
	write(t, root, "nf.json", `{"deps": { "counter": "1.0" } }`)
	write(t, root, "libs/counter/nf.json", `{"name": "counter", "version": "1.0", "deps": {}}`)
	write(t, root, "libs/counter/counter.nf", `const seed:int = 20
export const step:int = seed * 2
`)
	write(t, root, "main.nf", `import counter from "libs/counter"

console.print(counter.step)
`)
	out, code := runNf(t, nf, filepath.Join(root, "main.nf"))
	if code != 0 || strings.TrimSpace(out) != "40" {
		t.Fatalf("package's own top-level computation wrong (%d): %s", code, out)
	}
}
