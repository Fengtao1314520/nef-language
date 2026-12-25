// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

package main

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"neflang.org/nf/internal/cache"
)

func TestIncrementalCacheProjectVsSingleFileAndParity(t *testing.T) {
	// 1. Single-file mode (no nf.json) must NOT create `.nf-cache/`.
	singleDir := t.TempDir()
	singleFile := filepath.Join(singleDir, "hello.nf")
	if err := os.WriteFile(singleFile, []byte("console.print(1)\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if code := cmdCheck([]string{singleFile}); code != 0 {
		t.Fatalf("single-file cmdCheck failed with code %d", code)
	}
	if _, err := os.Stat(filepath.Join(singleDir, cache.DirName)); !os.IsNotExist(err) {
		t.Fatalf("single-file mode must not write .nf-cache/")
	}

	// 2. Project mode (nf.json present) creates `.nf-cache/`, hits on second run,
	//    invalidates on dep edit/delete, handles corruption, and matches `--no-cache` output byte-for-byte.
	projDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(projDir, "nf.json"), []byte(`{"name":"demo","version":"0.1.0","entry":"main.nf"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	libPath := filepath.Join(projDir, "lib.nf")
	mainPath := filepath.Join(projDir, "main.nf")
	if err := os.WriteFile(libPath, []byte("export method answer():int { return 42 }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(mainPath, []byte("import { answer } from \"./lib.nf\"\nconsole.print(answer())\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// First check populates `.nf-cache/modules/`.
	if code := cmdCheck([]string{projDir}); code != 0 {
		t.Fatalf("project cmdCheck (cold) failed with code %d", code)
	}
	cacheDir := filepath.Join(projDir, cache.DirName)
	if _, err := os.Stat(filepath.Join(cacheDir, "modules")); err != nil {
		t.Fatalf("expected .nf-cache/modules to be created in project mode: %v", err)
	}

	// Second check hits cache cleanly.
	if code := cmdCheck([]string{projDir}); code != 0 {
		t.Fatalf("project cmdCheck (warm) failed with code %d", code)
	}

	// Build with cache vs build with `--no-cache` must produce byte-for-byte identical PE binaries.
	outCached := filepath.Join(projDir, "cached.exe")
	outWarm := filepath.Join(projDir, "warm.exe")
	outNoCache := filepath.Join(projDir, "nocache.exe")
	if code := cmdBuild([]string{"-o", outCached, projDir}); code != 0 {
		t.Fatalf("project cmdBuild (cold) failed with code %d", code)
	}
	if code := cmdBuild([]string{"-o", outWarm, projDir}); code != 0 {
		t.Fatalf("project cmdBuild (warm) failed with code %d", code)
	}
	if code := cmdBuild([]string{"--no-cache", "-o", outNoCache, projDir}); code != 0 {
		t.Fatalf("project cmdBuild (--no-cache) failed with code %d", code)
	}
	// Note: OriginalFilename in PE version resource uses filepath.Base(out), so compare two builds
	// with the same output filename (one cached, one --no-cache).
	b1, err := os.ReadFile(outCached)
	if err != nil {
		t.Fatal(err)
	}
	if code := cmdBuild([]string{"--no-cache", "-o", outCached, projDir}); code != 0 {
		t.Fatalf("project cmdBuild (--no-cache same name) failed with code %d", code)
	}
	b2, err := os.ReadFile(outCached)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(b1, b2) {
		t.Fatalf("cached build PE bytes differ from --no-cache full build (%d vs %d bytes)", len(b1), len(b2))
	}

	// Alternating check -> build -> check must keep separate fingerprint subdirectories so
	// neither command overwrites the other's module cache entries.
	fpDirs, err := os.ReadDir(filepath.Join(cacheDir, "modules"))
	if err != nil || len(fpDirs) < 2 {
		t.Fatalf("expected separate fingerprint subdirectories in .nf-cache/modules after check+build, got %v (err=%v)", fpDirs, err)
	}

	// Corrupt a module cache JSON file -> cmdCheck falls back cleanly and succeeds.
	var corruptTarget string
	_ = filepath.WalkDir(filepath.Join(cacheDir, "modules"), func(p string, d os.DirEntry, werr error) error {
		if werr == nil && !d.IsDir() && filepath.Ext(p) == ".json" && corruptTarget == "" {
			corruptTarget = p
		}
		return nil
	})
	if corruptTarget == "" {
		t.Fatalf("expected module cache JSON files under .nf-cache/modules")
	}
	if err := os.WriteFile(corruptTarget, []byte("<<<not-json>>>"), 0o644); err != nil {
		t.Fatal(err)
	}
	if code := cmdCheck([]string{projDir}); code != 0 {
		t.Fatalf("cmdCheck must recover safely from corrupted cache file, got code %d", code)
	}

	// Modify imported module to introduce a type error -> cache invalidates and reports error!
	if err := os.WriteFile(libPath, []byte("export method answer():string { return \"bad\" }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(mainPath, []byte("import { answer } from \"./lib.nf\"\nlet n:int = answer()\nconsole.print(n)\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if code := cmdCheck([]string{projDir}); code == 0 {
		t.Fatalf("expected cmdCheck to invalidate cache and fail after imported module signature change")
	}

	// `nf clean` removes `.nf-cache/`.
	if code := cmdClean([]string{projDir}); code != 0 {
		t.Fatalf("cmdClean failed with code %d", code)
	}
	if _, err := os.Stat(cacheDir); !os.IsNotExist(err) {
		t.Fatalf("expected .nf-cache/ to be removed by nf clean")
	}

	// `--no-cache` must not recreate `.nf-cache/`.
	if err := os.WriteFile(mainPath, []byte("import { answer } from \"./lib.nf\"\nconsole.print(answer())\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if code := cmdCheck([]string{"--no-cache", projDir}); code != 0 {
		t.Fatalf("cmdCheck --no-cache failed with code %d", code)
	}
	if _, err := os.Stat(cacheDir); !os.IsNotExist(err) {
		t.Fatalf("expected --no-cache to skip creating .nf-cache/")
	}
}
