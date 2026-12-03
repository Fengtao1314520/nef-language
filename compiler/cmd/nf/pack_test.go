// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

// pack_test.go pins the container `nf pack` hands over.
//
// Spawns real subprocesses: every sentence this command writes goes to stderr, and the exit
// code is on the command-line side too.
package main

import (
	"archive/zip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"testing"

	"neflang.org/nf/internal/pkgfmt"
)

// write creates a file under the temp directory by slash path.
func write(t *testing.T, root, rel, text string) string {
	t.Helper()
	full := filepath.FromSlash(filepath.Join(root, rel))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	return full
}

// nfRun runs a command and returns all the text it wrote and the exit code.
func nfRun(t *testing.T, exe string, args ...string) (string, int) {
	t.Helper()
	cmd := exec.Command(exe, args...)
	var buf strings.Builder
	cmd.Stdout = &buf
	cmd.Stderr = &buf
	err := cmd.Run()
	code := 0
	if ee, ok := err.(*exec.ExitError); ok {
		code = ee.ExitCode()
	} else if err != nil {
		t.Fatalf("起 nf 失败：%v", err)
	}
	return buf.String(), code
}

// A package: the facade imports another file in the package, then a dependency; the dependency
// itself carries another in-package file.
func TestPackBuildsContainerFromSourceDirs(t *testing.T) {
	exe := nfExe(t)
	root := t.TempDir()
	write(t, root, "nf.json", `{
  "name": "greet",
  "version": "1.0",
  "deps": { "shout": "2.0" }
}`+"\n")
	write(t, root, "greet.nf", `import shout from "libs/shout"
import { bang } from "./helper.nf"

export method greet(name:string):string {
    return shout.shoutOnce(name) + bang()
}
`)
	write(t, root, "helper.nf", `export method bang():string { return "!" }`)
	write(t, root, "libs/shout/nf.json", `{"name": "shout", "version": "2.0", "deps": {}}`)
	write(t, root, "libs/shout/shout.nf", `import { mark } from "./mark.nf"

export method shoutOnce(s:string):string { return s + mark() }
`)
	write(t, root, "libs/shout/mark.nf", `export method mark():string { return ">" }`)

	out, code := nfRun(t, exe, "pack", filepath.Join(root, "greet.nf"))
	if code != 0 {
		t.Fatalf("打包该成，退出码 %d：%s", code, out)
	}
	container := filepath.Join(root, "greet.nfpack")
	meta, files, err := pkgfmt.Open(container)
	if err != nil {
		t.Fatal(err)
	}
	if meta.Name != "greet" || meta.Version != "1.0" || meta.Deps["shout"] != "2.0" {
		t.Errorf("容器里那份清单不对：%+v", meta)
	}
	var rels []string
	for _, f := range files {
		rels = append(rels, f.Rel)
	}
	sort.Strings(rels)
	want := []string{
		"greet.nf",
		"helper.nf",
		"pkg/shout/2.0/mark.nf",
		"pkg/shout/2.0/nf.json",
		"pkg/shout/2.0/shout.nf",
	}
	if strings.Join(rels, " ") != strings.Join(want, " ") {
		t.Errorf("条目不对：\n got %v\nwant %v", rels, want)
	}
	text, ok := pkgfmt.Find(files, "pkg/shout/2.0/shout.nf")
	if !ok || !strings.Contains(text, "mark()") {
		t.Errorf("依赖那份源文件没并进来：%q", text)
	}
}

// A dependency replaced by an already built container must take the same path, with byte-for-byte identical entries.
func TestPackSwallowsContainerDependency(t *testing.T) {
	exe := nfExe(t)
	root := t.TempDir()
	dep := filepath.Join(root, "libs", "shout")
	if err := os.MkdirAll(dep, 0o755); err != nil {
		t.Fatal(err)
	}
	write(t, root, "libs/shout/nf.json", `{"name": "shout", "version": "2.0", "deps": {}}`)
	write(t, root, "libs/shout/shout.nf", `export method shoutOnce(s:string):string { return s + ">" }`)

	// First pack the dependency into a container placed next to greet (`libs/shout.nfpack`),
	// then delete the dependency's source directory: the outer package can only read from the container.
	if code, out := nfRunCodeOut(t, exe, "pack", filepath.Join(dep, "shout.nf"), "-o", filepath.Join(root, "libs", "shout"+pkgfmt.Suffix)); code != 0 {
		t.Fatalf("先打依赖该成：%s", out)
	}
	if err := os.RemoveAll(dep); err != nil {
		t.Fatal(err)
	}

	write(t, root, "nf.json", `{"name": "greet", "version": "1.0", "deps": {"shout": "2.0"}}`)
	write(t, root, "greet.nf", `import shout from "libs/shout"

export method greet(name:string):string { return shout.shoutOnce(name) }
`)
	if code, out := nfRunCodeOut(t, exe, "pack", filepath.Join(root, "greet.nf")); code != 0 {
		t.Fatalf("打外层该成：%s", out)
	}
	_, files, err := pkgfmt.Open(filepath.Join(root, "greet.nfpack"))
	if err != nil {
		t.Fatal(err)
	}
	var rels []string
	for _, f := range files {
		rels = append(rels, f.Rel)
	}
	sort.Strings(rels)
	// The absorbed package carries its own nf.json: its deps answer "which version of c?",
	// without it a further import cannot resolve the version (TestNestedDependencyChainRuns pins the same behaviour).
	if strings.Join(rels, " ") != "greet.nf pkg/shout/2.0/nf.json pkg/shout/2.0/shout.nf" {
		t.Errorf("从容器里吞进来的条目不对：%v", rels)
	}
}

// Once packed, the project only needs `import greet from "libs/greet"` to reach a binary:
// this case covers reading from the container, including relative imports in the facade, dot access to functions and to types.
func TestPackThenRunFromContainer(t *testing.T) {
	exe := nfExe(t)
	packDir := t.TempDir()
	write(t, packDir, "nf.json", `{"name": "greet", "version": "1.0", "deps": {}}`)
	write(t, packDir, "greet.nf", `import { mark } from "./mark.nf"

export struct Pair {
    left:int
}

export method make():Pair {
    return Pair { left: 1 }
}

export method twice(n:int):int {
    return n * 2
}

export method shout(s:string):string {
    return s + mark()
}
`)
	write(t, packDir, "mark.nf", `export method mark():string { return "!" }`)

	proj := t.TempDir()
	write(t, proj, "nf.json", `{"deps": { "greet": "1.0" } }`)
	write(t, proj, "main.nf", `import greet from "libs/greet"

let p:greet.Pair = greet.make()
console.print(p.left, greet.twice(21), greet.shout("hi"))
`)

	if code, out := nfRunCodeOut(t, exe, "pack", filepath.Join(packDir, "greet.nf"),
		"-o", filepath.Join(proj, "libs", "greet"+pkgfmt.Suffix)); code != 0 {
		t.Fatalf("打包该成：%s", out)
	}

	cmd := exec.Command(exe, filepath.Join(proj, "main.nf"))
	var buf strings.Builder
	cmd.Stdout, cmd.Stderr = &buf, &buf
	if err := cmd.Run(); err != nil {
		t.Fatalf("直接跑没过：%v\n%s", err, buf.String())
	}
	if got := buf.String(); got != "1 42 hi!\n" {
		t.Errorf("输出不对：got %q", got)
	}

	// Versions must agree: a requested version that differs from the one in the container is rejected.
	write(t, proj, "nf.json", `{"deps": { "greet": "9.9" } }`)
	out, code := nfRun(t, exe, "check", filepath.Join(proj, "main.nf"))
	if code != 1 || !strings.Contains(out, "version mismatch for package greet: required 9.9, found 1.0 in ") {
		t.Errorf("版本对不上该拦住（%d）：%s", code, out)
	}
}

// The source-directory path also works without packing, so a package author can edit a line without rebuilding.
func TestRunFromPackageSourceDir(t *testing.T) {
	exe := nfExe(t)
	root := t.TempDir()
	write(t, root, "nf.json", `{"deps": { "greet": "1.0" } }`)
	write(t, root, "libs/greet/nf.json", `{"name": "greet", "version": "1.0", "deps": {}}`)
	write(t, root, "libs/greet/greet.nf", `export method twice(n:int):int { return n * 2 }
`)
	write(t, root, "main.nf", `import greet from "libs/greet"

console.print(greet.twice(4))
`)
	out, code := nfRun(t, exe, filepath.Join(root, "main.nf"))
	if code != 0 || !strings.Contains(out, "8") {
		t.Fatalf("从源文件目录引包该跑通（%d）：%s", code, out)
	}
}

// The same package imported under two spellings that differ in case counts once: one file reached by several paths is loaded once,
// and the package top level runs once. On case-insensitive file systems those paths name the same directory,
// while package identity is a path string (the name table keys on package root plus original name). Without normalising the spelling,
// the top level runs twice and every type in the package becomes two types.
func TestPackageReachedByTwoSpellingsLoadsOnce(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("这一条要的是不区分大小写的文件系统；现在只有 Windows 这一头（pkgload.caseInsensitiveFS）")
	}
	exe := nfExe(t)
	root := t.TempDir()
	write(t, root, "nf.json", `{"deps": { "greet": "1.0" } }`)
	write(t, root, "libs/greet/nf.json", `{"name": "greet", "version": "1.0", "deps": {}}`)
	write(t, root, "libs/greet/greet.nf", `export struct Pair {
    n:int
}

export method make():Pair {
    return Pair { n: 7 }
}

console.print("包的顶层跑了一次")
`)
	// A second project file imports the same package using the other spelling.
	write(t, root, "helper.nf", `import Greet from "libs/Greet"

export method viaOtherSpell():int {
    let p:Greet.Pair = Greet.make()
    return p.n
}
`)
	write(t, root, "main.nf", `import greet from "libs/greet"
import { viaOtherSpell } from "./helper.nf"

let p:greet.Pair = greet.make()
console.print(p.n, viaOtherSpell())
`)
	got := runEntry(t, exe, filepath.Join(root, "main.nf"))
	if n := strings.Count(got, "包的顶层跑了一次"); n != 1 {
		t.Fatalf("那份包的顶层跑了 %d 遍（要 1 遍），实际输出：%q", n, got)
	}
	if got != "包的顶层跑了一次\n7 7\n" {
		t.Fatalf("两种写法该读同一份包的同一个值，实际输出：%q", got)
	}
	if out, code := nfRun(t, exe, "check", filepath.Join(root, "main.nf")); code != 0 || !strings.Contains(out, "checked 3 file(s)") {
		t.Fatalf("装载该只算 3 份文件（main、helper、greet），实际（%d）：%s", code, out)
	}
}

func nfRunCodeOut(t *testing.T, exe string, args ...string) (int, string) {
	out, code := nfRun(t, exe, args...)
	return code, out
}

// When a dependency has dependencies of its own (a → b → c), each pkg/ layer along the chain must be readable.
//
// This pins two fragile spots: if packing only collects a dependency's sources but not its nf.json,
// then b's "which version of c?" is lost inside the container; on the reading side, detecting a container by path suffix alone
// sends b's layer (`a.nfpack/pkg/b/1.0`) down the path that walks the project's `libs/` directory on disk.
// With both broken, the diagnostic only says "no container libs/c.nfpack" and never points at the root cause.
func TestNestedDependencyChainRuns(t *testing.T) {
	exe := nfExe(t)
	root := t.TempDir()

	// The innermost package c.
	write(t, root, "c/nf.json", `{"name": "c", "version": "1.0", "deps": {}}`)
	write(t, root, "c/c.nf", `export struct Node {
    n:int
}

export method make():Node {
    return Node { n: 5 }
}

export method twice(k:int):int {
    return k * 2
}
`)
	// The middle layer b: the facade exports its own types, while c's types stay internal to the package.
	write(t, root, "b/nf.json", `{"name": "b", "version": "1.0", "deps": { "c": "1.0" } }`)
	write(t, root, "b/libs/c/nf.json", `{"name": "c", "version": "1.0", "deps": {}}`)
	write(t, root, "b/libs/c/c.nf", `export struct Node {
    n:int
}

export method make():Node {
    return Node { n: 5 }
}

export method twice(k:int):int {
    return k * 2
}
`)
	write(t, root, "b/b.nf", `import c from "libs/c"

export struct Count {
    value:int
}

export method build():Count {
    let n:c.Node = c.make()
    return Count { value: n.n + 1 }
}

export method shout(k:int):int {
    return c.twice(k) + 1
}
`)
	// The outermost layer a: it imports b and can use only b's own types.
	write(t, root, "a/nf.json", `{"name": "a", "version": "1.0", "deps": { "b": "1.0" } }`)
	write(t, root, "a/libs/b/nf.json", `{"name": "b", "version": "1.0", "deps": { "c": "1.0" } }`)
	write(t, root, "a/libs/b/libs/c/nf.json", `{"name": "c", "version": "1.0", "deps": {}}`)
	write(t, root, "a/libs/b/libs/c/c.nf", `export struct Node {
    n:int
}

export method make():Node {
    return Node { n: 5 }
}

export method twice(k:int):int {
    return k * 2
}
`)
	write(t, root, "a/libs/b/b.nf", `import c from "libs/c"

export struct Count {
    value:int
}

export method build():Count {
    let n:c.Node = c.make()
    return Count { value: n.n + 1 }
}

export method shout(k:int):int {
    return c.twice(k) + 1
}
`)
	write(t, root, "a/a.nf", `import b from "libs/b"

export method total():int {
    let w:b.Count = b.build()
    return w.value + b.shout(1)
}
`)
	if code, out := nfRunCodeOut(t, exe, "pack", filepath.Join(root, "a/a.nf"),
		"-o", filepath.Join(root, "proj/libs", "a"+pkgfmt.Suffix)); code != 0 {
		t.Fatalf("打 a 该成：%s", out)
	}

	// The entry must include the middle layer's own manifest - without it there is no way to know which version of c b needs.
	_, files, err := pkgfmt.Open(filepath.ToSlash(filepath.Join(root, "proj", "libs", "a"+pkgfmt.Suffix)))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"pkg/b/1.0/nf.json", "pkg/b/1.0/pkg/c/1.0/c.nf"} {
		if _, ok := pkgfmt.Find(files, want); !ok {
			t.Errorf("容器里缺 %s 这一条", want)
		}
	}

	write(t, root, "proj/nf.json", `{"deps": { "a": "1.0" } }`)
	write(t, root, "proj/main.nf", `import a from "libs/a"

console.print(a.total())
`)
	// 5 + 1 = 6 and 2×1 + 1 = 3, so the total is 9.
	if got := runEntry(t, exe, filepath.Join(root, "proj/main.nf")); got != "9\n" {
		t.Fatalf("三层依赖跑出的数不对（要 9）：%q", got)
	}
}

// The brace-less form imports a package; when the path starts with `./`, the diagnostic "no container libs/x.nf.nfpack"
// does not point at the root cause - the braces are what needs fixing.
func TestPackageImportOfLocalFileRefused(t *testing.T) {
	exe := nfExe(t)
	root := t.TempDir()
	write(t, root, "util.nf", `export method twice(n:int):int { return n * 2 }`)
	write(t, root, "main.nf", `import util from "./util.nf"

console.print(util.twice(3))
`)
	out, code := nfRun(t, exe, "check", filepath.Join(root, "main.nf"))
	if code != 1 || !strings.Contains(out, `relative import "./util.nf" requires braces`) {
		t.Errorf("这一句该指到花括号上（%d）：%s", code, out)
	}
}

// nfRunIn behaves like nfRun but changes the working directory to dir first: the entry point gets a bare file name,
// pinning the most common usage of running nf inside the project directory.
func nfRunIn(t *testing.T, dir, exe string, args ...string) (string, int) {
	t.Helper()
	cmd := exec.Command(exe, args...)
	cmd.Dir = dir
	var buf strings.Builder
	cmd.Stdout, cmd.Stderr = &buf, &buf
	err := cmd.Run()
	code := 0
	if ee, ok := err.(*exec.ExitError); ok {
		code = ee.ExitCode()
	} else if err != nil {
		t.Fatalf("起 nf 失败：%v", err)
	}
	return buf.String(), code
}

// A package may import its dependency only with a whole-module import (`import shout from "libs/shout"`): the braced form
// requires a path starting with ./ or ../, and a bare "libs/shout" is invalid at the checker. Packing rejects that spelling,
// so a delivered container does not fail to compile in the consumer's project with a diagnostic that misses the author.
func TestPackRefusesBraceDependency(t *testing.T) {
	exe := nfExe(t)
	root := t.TempDir()
	write(t, root, "nf.json", `{"name": "greet", "version": "1.0", "deps": {"shout": "2.0"}}`)
	write(t, root, "greet.nf", `import { shoutOnce } from "libs/shout"

export method greet(name:string):string { return shoutOnce(name) }
`)
	out, code := nfRun(t, exe, "pack", filepath.Join(root, "greet.nf"))
	if code != 1 || !strings.Contains(out, `package dependency requires import <name> from "libs/<name>"`) {
		t.Errorf("依赖要走整块挂名那一种（%d）：%s", code, out)
	}
}

// run executes one entry file and returns everything it prints (a failed run fails the test).
func runEntry(t *testing.T, exe, entry string) string {
	t.Helper()
	cmd := exec.Command(exe, entry)
	var buf strings.Builder
	cmd.Stdout, cmd.Stderr = &buf, &buf
	if err := cmd.Run(); err != nil {
		t.Fatalf("跑 %s 没过：%v\n%s", entry, err, buf.String())
	}
	return buf.String()
}

// Two packages declaring a same-named type must not clash when used together: it has to compile and run correctly,
// with runtime type descriptors and type tags kept separate (if they collide, printing shows another type's fields or memory is decoded wrongly).
func TestTwoPackagesWithSameTypeName(t *testing.T) {
	exe := nfExe(t)
	root := t.TempDir()
	write(t, root, "nf.json", `{"deps": { "aa": "1.0", "bb": "1.0" } }`)
	write(t, root, "libs/aa/nf.json", `{"name": "aa", "version": "1.0", "deps": {}}`)
	write(t, root, "libs/aa/aa.nf", `export struct Pair {
    left:int
}

export method make():Pair {
    return Pair { left: 1 }
}
`)
	write(t, root, "libs/bb/nf.json", `{"name": "bb", "version": "1.0", "deps": {}}`)
	write(t, root, "libs/bb/bb.nf", `export struct Pair {
    name:string
}

export method make():Pair {
    return Pair { name: "hi" }
}
`)
	write(t, root, "main.nf", `import aa from "libs/aa"
import bb from "libs/bb"

let x:aa.Pair = aa.make()
let y:bb.Pair = bb.make()
console.print(x.left, y.name, x, y)
`)
	got := runEntry(t, exe, filepath.Join(root, "main.nf"))
	if strings.Count(got, "Pair") < 2 || !strings.Contains(got, "1 hi") {
		t.Fatalf("两只 Pair 各印各的字段，实际输出：%q", got)
	}
	if !strings.Contains(got, "left") || !strings.Contains(got, "name") {
		t.Fatalf("形状表串了（一只该有 left、另一只该有 name），实际输出：%q", got)
	}
}

// Two versions of the same package coexist: each is absorbed into its own container with its own package root, and each computes its own numbers.
func TestTwoVersionsOfOnePackageRun(t *testing.T) {
	exe := nfExe(t)
	root := t.TempDir()

	// First pack both versions of c and place them next to the two outer packages.
	write(t, root, "c13/nf.json", `{"name": "c", "version": "1.3.0", "deps": {}}`)
	write(t, root, "c13/c.nf", `export struct Pair {
    left:int
}

export method make():Pair {
    return Pair { left: 13 }
}
`)
	write(t, root, "c20/nf.json", `{"name": "c", "version": "2.0.0", "deps": {}}`)
	write(t, root, "c20/c.nf", `export struct Pair {
    left:int
}

export method make():Pair {
    return Pair { left: 20 }
}
`)
	if code, out := nfRunCodeOut(t, exe, "pack", filepath.Join(root, "c13/c.nf"),
		"-o", filepath.Join(root, "bigA/libs", "c"+pkgfmt.Suffix)); code != 0 {
		t.Fatalf("先打 c 1.3.0 该成：%s", out)
	}
	if code, out := nfRunCodeOut(t, exe, "pack", filepath.Join(root, "c20/c.nf"),
		"-o", filepath.Join(root, "bigB/libs", "c"+pkgfmt.Suffix)); code != 0 {
		t.Fatalf("先打 c 2.0.0 该成：%s", out)
	}

	bigFacade := `import c from "libs/c"

export method value():int {
    let p:c.Pair = c.make()
    return p.left
}
`
	write(t, root, "bigA/nf.json", `{"name": "bigA", "version": "1.0", "deps": { "c": "1.3.0" } }`)
	write(t, root, "bigA/bigA.nf", bigFacade)
	write(t, root, "bigB/nf.json", `{"name": "bigB", "version": "1.0", "deps": { "c": "2.0.0" } }`)
	write(t, root, "bigB/bigB.nf", bigFacade)
	if code, out := nfRunCodeOut(t, exe, "pack", filepath.Join(root, "bigA/bigA.nf"),
		"-o", filepath.Join(root, "proj/libs", "bigA"+pkgfmt.Suffix)); code != 0 {
		t.Fatalf("打 bigA 该成：%s", out)
	}
	if code, out := nfRunCodeOut(t, exe, "pack", filepath.Join(root, "bigB/bigB.nf"),
		"-o", filepath.Join(root, "proj/libs", "bigB"+pkgfmt.Suffix)); code != 0 {
		t.Fatalf("打 bigB 该成：%s", out)
	}

	write(t, root, "proj/nf.json", `{"deps": { "bigA": "1.0", "bigB": "1.0" } }`)
	write(t, root, "proj/main.nf", `import bigA from "libs/bigA"
import bigB from "libs/bigB"

console.print(bigA.value(), bigB.value())
`)
	if got := runEntry(t, exe, filepath.Join(root, "proj/main.nf")); got != "13 20\n" {
		t.Fatalf("同一个包的两份版本各算各的，实际输出：%q", got)
	}
}

// Rejection paths for packing: every subtest pins one diagnostic and one exit code.
func TestPackRefusals(t *testing.T) {
	exe := nfExe(t)

	t.Run("没有清单", func(t *testing.T) {
		root := t.TempDir()
		write(t, root, "greet.nf", `export method greet():string { return "hi" }`)
		out, code := nfRun(t, exe, "pack", filepath.Join(root, "greet.nf"))
		if code != 1 || !strings.Contains(out, "cannot read manifest") {
			t.Errorf("原话或退出码不对（%d）：%s", code, out)
		}
	})

	t.Run("清单里的名字跟门面不一样", func(t *testing.T) {
		root := t.TempDir()
		write(t, root, "nf.json", `{"name": "other", "version": "1.0", "deps": {}}`)
		write(t, root, "greet.nf", `export method greet():string { return "hi" }`)
		out, code := nfRun(t, exe, "pack", filepath.Join(root, "greet.nf"))
		if code != 1 || !strings.Contains(out, "name in nf.json is other, expected greet.nf") {
			t.Errorf("原话或退出码不对（%d）：%s", code, out)
		}
	})

	t.Run("引了依赖却没在清单里写哪一版", func(t *testing.T) {
		root := t.TempDir()
		write(t, root, "nf.json", `{"name": "greet", "version": "1.0", "deps": {}}`)
		write(t, root, "greet.nf", `import shout from "libs/shout"

export method greet():string { return shout.shoutOnce("hi") }
`)
		out, code := nfRun(t, exe, "pack", filepath.Join(root, "greet.nf"))
		if code != 1 || !strings.Contains(out, `nf.json: import "libs/shout" has no version for shout in the deps of nf.json`) {
			t.Errorf("原话或退出码不对（%d）：%s", code, out)
		}
	})

	t.Run("清单写的版本跟依赖那一份不一样", func(t *testing.T) {
		root := t.TempDir()
		write(t, root, "nf.json", `{"name": "greet", "version": "1.0", "deps": {"shout": "9.9"}}`)
		write(t, root, "greet.nf", `import shout from "libs/shout"

export method greet():string { return shout.shoutOnce("hi") }
`)
		write(t, root, "libs/shout/nf.json", `{"name": "shout", "version": "2.0", "deps": {}}`)
		write(t, root, "libs/shout/shout.nf", `export method shoutOnce(s:string):string { return s }`)
		out, code := nfRun(t, exe, "pack", filepath.Join(root, "greet.nf"))
		if code != 1 || !strings.Contains(out, "required shout 9.9, but ") || !strings.Contains(out, "contains version 2.0") {
			t.Errorf("原话或退出码不对（%d）：%s", code, out)
		}
	})

	t.Run("相对引入跨出包目录", func(t *testing.T) {
		// The package directory sits one level inside the test's temp dir: `../outside` still lands in that temp dir and is removed with it.
		root := filepath.Join(t.TempDir(), "pkg")
		write(t, root, "nf.json", `{"name": "greet", "version": "1.0", "deps": {}}`)
		write(t, root, "greet.nf", `import { far } from "../outside/util.nf"

export method greet():string { return far() }
`)
		write(t, root, "../outside/util.nf", `export method far():string { return "f" }`)
		out, code := nfRun(t, exe, "pack", filepath.Join(root, "greet.nf"))
		if code != 1 || !strings.Contains(out, "points outside the package directory; a package can only include its own files") {
			t.Errorf("原话或退出码不对（%d）：%s", code, out)
		}
	})

	t.Run("没有门面文件", func(t *testing.T) {
		root := t.TempDir()
		write(t, root, "nf.json", `{"name": "greet", "version": "1.0", "deps": {}}`)
		out, code := nfRun(t, exe, "pack", filepath.Join(root, "greet.nf"))
		if code != 1 || !strings.Contains(out, "missing facade file greet.nf") {
			t.Errorf("原话或退出码不对（%d）：%s", code, out)
		}
	})

	t.Run("门面不是 .nf", func(t *testing.T) {
		root := t.TempDir()
		write(t, root, "nf.json", `{"name": "greet", "version": "1.0", "deps": {}}`)
		out, code := nfRun(t, exe, "pack", filepath.Join(root, "greet.txt"))
		if code != 2 || !strings.Contains(out, "facade file name must be <package name>.nf") {
			t.Errorf("原话或退出码不对（%d）：%s", code, out)
		}
	})
}

// A hand-written container: the manifest (meta.Files) and the entry contents (entries) are deliberately inconsistent.
// It is not produced by nf pack because this case is specifically about a container whose manifest and contents disagree.
func writeContainer(t *testing.T, dir, name string, meta pkgfmt.Meta, entries map[string]string) string {
	t.Helper()
	full := filepath.Join(dir, name)
	f, err := os.Create(full)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	head, err := json.Marshal(meta)
	if err != nil {
		t.Fatal(err)
	}
	w, err := zw.CreateHeader(&zip.FileHeader{Name: "nf.json", Method: zip.Store})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write(append(head, '\n')); err != nil {
		t.Fatal(err)
	}
	var rels []string
	for rel := range entries {
		rels = append(rels, rel)
	}
	sort.Strings(rels)
	for _, rel := range rels {
		w, err := zw.CreateHeader(&zip.FileHeader{Name: rel, Method: zip.Store})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(w, entries[rel]); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	return full
}

// The checksum guard pins four cases: a mismatched entry, an entry missing from the manifest, a manifest entry missing from the
// container, and a container with no manifest at all.
func TestPackChecksumListIsCheckedOnLoad(t *testing.T) {
	const body = "export method greet():string { return \"hi\" }\n"
	good := pkgfmt.Meta{Name: "greet", Version: "1.0"}
	good.Files = []pkgfmt.Entry{noteOfFor("greet.nf", body)}

	t.Run("内容被改过一个字节", func(t *testing.T) {
		root := t.TempDir()
		meta := good
		meta.Files = append([]pkgfmt.Entry(nil), good.Files...)
		container := writeContainer(t, root, "greet.nfpack", meta, map[string]string{
			"greet.nf": body,
		})
		if _, _, err := pkgfmt.Open(container); err != nil {
			t.Fatalf("对得上的容器不该报错：%v", err)
		}
		// Replace the content with another string of the same length: the byte count in the manifest still matches, so the checksum must catch it.
		tampered := strings.Replace(body, "hi", "yo", 1)
		bad := writeContainer(t, root, "bad.nfpack", meta, map[string]string{"greet.nf": tampered})
		_, _, err := pkgfmt.Open(bad)
		if err == nil || !strings.Contains(err.Error(), "checksum mismatch for greet.nf: expected ") {
			t.Fatalf("没抓出被改过的那一条：%v", err)
		}
		if !strings.Contains(err.Error(), "expected "+good.Files[0].SHA256+", got ") {
			t.Errorf("报错里没给出期望与实际那两串：%v", err)
		}
	})

	t.Run("字节数对不上", func(t *testing.T) {
		root := t.TempDir()
		meta := good
		meta.Files = []pkgfmt.Entry{{Name: "greet.nf", Bytes: 3, SHA256: good.Files[0].SHA256}}
		container := writeContainer(t, root, "size.nfpack", meta, map[string]string{"greet.nf": body})
		if _, _, err := pkgfmt.Open(container); err == nil ||
			!strings.Contains(err.Error(), fmt.Sprintf("size mismatch for greet.nf: expected 3 bytes, got %d", len(body))) {
			t.Fatalf("字节数那一处没报出来：%v", err)
		}
	})

	t.Run("容器里多出一条没记的", func(t *testing.T) {
		root := t.TempDir()
		container := writeContainer(t, root, "extra.nfpack", good, map[string]string{
			"greet.nf": body,
			"other.nf": "export method other():int { return 1 }\n",
		})
		if _, _, err := pkgfmt.Open(container); err == nil ||
			!strings.Contains(err.Error(), "entry other.nf is missing from manifest 'files'") {
			t.Fatalf("多出来那一条没报出来：%v", err)
		}
	})

	t.Run("清单上记的那一条不在容器里", func(t *testing.T) {
		root := t.TempDir()
		meta := good
		meta.Files = append(meta.Files, pkgfmt.Entry{Name: "gone.nf", Bytes: 1, SHA256: strings.Repeat("0", 64)})
		container := writeContainer(t, root, "missing.nfpack", meta, map[string]string{"greet.nf": body})
		if _, _, err := pkgfmt.Open(container); err == nil ||
			!strings.Contains(err.Error(), "manifest entry gone.nf not found in archive") {
			t.Fatalf("少了那一条没报出来：%v", err)
		}
	})

	t.Run("打包之后改过容器里的一个字节", func(t *testing.T) {
		exe := nfExe(t)
		root := t.TempDir()
		write(t, root, "nf.json", `{"name": "greet", "version": "1.0", "deps": {}}`)
		write(t, root, "greet.nf", body)
		if code, out := nfRunCodeOut(t, exe, "pack", filepath.Join(root, "greet.nf")); code != 0 {
			t.Fatalf("打包该成：%s", out)
		}
		container := filepath.Join(root, "greet.nfpack")
		raw, err := os.ReadFile(container)
		if err != nil {
			t.Fatal(err)
		}
		// Replace the source hi with yo: same length, so the manifest byte count still matches, but the zip's own CRC stops it first.
		placed := false
		for i := 0; i+1 < len(raw); i++ {
			if raw[i] == 'h' && raw[i+1] == 'i' {
				raw[i], raw[i+1] = 'y', 'o'
				placed = true
				break
			}
		}
		if !placed {
			t.Fatal("容器里找不到那两处 hi，改法失效")
		}
		if err := os.WriteFile(container, raw, 0o644); err != nil {
			t.Fatal(err)
		}
		if _, _, err := pkgfmt.Open(container); err == nil ||
			!strings.Contains(err.Error(), "corrupted archive entry greet.nf:") {
			t.Fatalf("改过一个字节没报出是哪一条：%v", err)
		}
	})

	t.Run("整份容器没有清单", func(t *testing.T) {
		root := t.TempDir()
		nosum := pkgfmt.Meta{Name: "greet", Version: "1.0"}
		container := writeContainer(t, root, "nosum.nfpack", nosum, map[string]string{"greet.nf": body})
		if _, _, err := pkgfmt.Open(container); err == nil ||
			!strings.Contains(err.Error(), "manifest nf.json is missing 'files' checksums (repack with 'nf pack')") {
			t.Fatalf("没有校验值那一种没报出来：%v", err)
		}
	})
}

// noteOfFor computes the checksum that one entry in the container should record (same algorithm as inside pkgfmt).
func noteOfFor(rel, text string) pkgfmt.Entry {
	sum := sha256.Sum256([]byte(text))
	return pkgfmt.Entry{Name: rel, Bytes: len(text), SHA256: hex.EncodeToString(sum[:])}
}
