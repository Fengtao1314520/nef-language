// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"neflang.org/nf/internal/check"
	"neflang.org/nf/internal/pe"
	"neflang.org/nf/internal/pkgload"
)

// TestBuildEmbedsCompilerVersion pins the handover from `main.version` (also
// injectable with -ldflags -X) to the RT_VERSION resource of `nf build` output.
func TestBuildEmbedsCompilerVersion(t *testing.T) {
	dir := t.TempDir()
	src := write(t, dir, "versioned.nf", "console.print(1)\n")
	nf := filepath.Join(dir, "nf.exe")
	build := exec.Command("go", "build", "-o", nf, "-ldflags", "-X main.version=1.2.3.4", "./cmd/nf")
	build.Dir = moduleDir(t)
	if b, err := build.CombinedOutput(); err != nil {
		t.Fatalf("building versioned nf failed: %v\n%s", err, b)
	}
	out := filepath.Join(dir, "versioned.exe")
	if _, code := runNf(t, nf, "build", src, "-o", out); code != 0 {
		t.Fatalf("nf build returned %d", code)
	}
	exe, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	info, err := pe.ParseVersionResource(exe)
	if err != nil {
		t.Fatalf("nf build output has no readable version resource: %v", err)
	}
	if info.Version != "1.2.3.4" || info.FileVersion != [4]uint16{1, 2, 3, 4} ||
		info.ProductVersion != [4]uint16{1, 2, 3, 4} {
		t.Fatalf("compiler version was not embedded: %+v", info)
	}
	if info.OriginalFilename != "versioned.exe" {
		t.Fatalf("OriginalFilename is %q, want the output base name", info.OriginalFilename)
	}
}

// TestCompileAllKeepsUnreadableVersionString covers the default dev version:
// the numeric fields fall back to 0.0.0.0 while the string table keeps "dev".
func TestCompileAllKeepsUnreadableVersionString(t *testing.T) {
	dir := t.TempDir()
	src := write(t, dir, "dev.nf", "console.print(1)\n")
	prog := &check.Program{Entry: filepath.ToSlash(src)}
	if !load(prog, src, map[string]bool{}, pkgload.New(), "") {
		t.Fatal("loading the test source failed")
	}
	exe, ok := compileAll(prog, "dev", "dev.exe")
	if !ok {
		t.Fatal("compileAll failed")
	}
	info, err := pe.ParseVersionResource(exe)
	if err != nil {
		t.Fatalf("compileAll output has no readable version resource: %v", err)
	}
	if info.Version != "dev" || info.FileVersion != [4]uint16{} {
		t.Fatalf("dev version was not preserved: %+v", info)
	}
}
