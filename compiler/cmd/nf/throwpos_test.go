// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

// throwpos_test.go pins the cross-file case: the throw is written in a package's file and
// caught in the project's file, so the catch block's third name must read that package file's
// position, not the position of the catching sentence. Only real files and a real package can
// show this: the position is laid out during lowering, per the file being lowered, and a
// single-file lowering test merges the two files into one and cannot tell them apart.
package main

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const posPackFacade = `export method boom():int {
    let xs:list<int> = []
    return xs[3]
}
`

func TestPositionNamesTheThrowingFile(t *testing.T) {
	nf := nfExe(t)
	root := t.TempDir()
	write(t, root, "nf.json", `{"deps": { "boom": "1.0" } }`)
	write(t, root, "libs/boom/nf.json", `{"name": "boom", "version": "1.0", "deps": {}}`)
	write(t, root, "libs/boom/boom.nf", posPackFacade)
	write(t, root, "main.nf", `import boom from "libs/boom"

try {
    console.print(boom.boom())
} catch (code, msg, at) {
    console.print(code, msg)
    console.print(at)
}
console.print("caught and continuing")
`)

	jit, code := runNf(t, nf, filepath.Join(root, "main.nf"))
	if code != 0 {
		t.Fatalf("catching the throw from the package did not complete (%d): %s", code, jit)
	}
	if !strings.Contains(jit, "10031 index out of bounds") {
		t.Fatalf("the throw message did not appear: %q", jit)
	}
	if !strings.Contains(jit, "boom.nf:3:14") {
		t.Fatalf("position did not point to the package file: %q", jit)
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
