// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

package cache

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestCacheHitPartialInvalidationAndTransitiveDeps(t *testing.T) {
	root := t.TempDir()
	fp := BuildFingerprint("v1.0.0", "windows-x64", "cmd=check")
	store := New(root, fp)

	// Graph: A -> B -> C, and independent D.
	sources := map[string]string{
		"A.nf": "import { b } from \"./B.nf\"\nlet x:int = b()\n",
		"B.nf": "import { c } from \"./C.nf\"\nexport method b():int { return c() }\n",
		"C.nf": "export method c():int { return 1 }\n",
		"D.nf": "export method d():int { return 2 }\n",
	}
	deps := map[string][]string{
		"A.nf": {"B.nf"},
		"B.nf": {"C.nf"},
		"C.nf": nil,
		"D.nf": nil,
	}
	hashes := map[string]string{}
	for k, v := range sources {
		hashes[k] = ContentHash(v)
	}
	tkeys := ComputeTransitiveKeys(hashes, deps, fp)
	for k := range sources {
		if err := store.SaveModule(&ModuleEntry{
			Path:          k,
			ContentHash:   hashes[k],
			Deps:          deps[k],
			TransitiveKey: tkeys[k],
		}); err != nil {
			t.Fatalf("SaveModule(%s) failed: %v", k, err)
		}
	}

	// 1. Unchanged content -> 100% cache hit.
	probe, _ := store.ProbeModules(hashes, deps)
	if !probe.AllHit || len(probe.Hits) != 4 || len(probe.Misses) != 0 {
		t.Fatalf("expected all 4 modules to hit, got hits=%v misses=%v", probe.Hits, probe.Misses)
	}
	if _, _, ok := store.FastProbe("A.nf", func(p string) (string, bool) { s, ok := sources[p]; return s, ok }); !ok {
		t.Fatalf("expected FastProbe(A.nf) to hit on unchanged sources")
	}

	// 2. CRLF vs LF normalization still hits.
	sources["C.nf"] = "export method c():int { return 1 }\r\n"
	if _, _, ok := store.FastProbe("A.nf", func(p string) (string, bool) { s, ok := sources[p]; return s, ok }); !ok {
		t.Fatalf("expected CRLF-normalized source to keep cache hit")
	}

	// 3. Modify C.nf -> C, B, A invalidate; independent D still hits!
	sources["C.nf"] = "export method c():int { return 42 }\n"
	hashes["C.nf"] = ContentHash(sources["C.nf"])
	probe, _ = store.ProbeModules(hashes, deps)
	if probe.AllHit {
		t.Fatalf("expected partial miss after editing C.nf")
	}
	if len(probe.Hits) != 1 || probe.Hits[0] != "D.nf" {
		t.Fatalf("expected only independent D.nf to hit, got hits=%v misses=%v", probe.Hits, probe.Misses)
	}
	if len(probe.Misses) != 3 {
		t.Fatalf("expected A.nf, B.nf, C.nf to miss, got %v", probe.Misses)
	}
	if _, _, ok := store.FastProbe("A.nf", func(p string) (string, bool) { s, ok := sources[p]; return s, ok }); ok {
		t.Fatalf("expected FastProbe(A.nf) to miss after editing C.nf")
	}

	// 4. Delete dependency C.nf -> FastProbe misses cleanly.
	delete(sources, "C.nf")
	if _, _, ok := store.FastProbe("A.nf", func(p string) (string, bool) { s, ok := sources[p]; return s, ok }); ok {
		t.Fatalf("expected FastProbe(A.nf) to miss when C.nf is deleted")
	}
}

func TestCacheCompilerVersionAndCorruptionFallback(t *testing.T) {
	root := t.TempDir()
	fp1 := BuildFingerprint("v1.0.0", "windows-x64", "cmd=build")
	fp2 := BuildFingerprint("v1.1.0", "windows-x64", "cmd=build")
	store1 := New(root, fp1)
	store2 := New(root, fp2)

	src := "console.print(1)\n"
	hashes := map[string]string{"main.nf": ContentHash(src)}
	deps := map[string][]string{"main.nf": nil}
	tkeys := ComputeTransitiveKeys(hashes, deps, fp1)
	if err := store1.SaveModule(&ModuleEntry{
		Path:          "main.nf",
		ContentHash:   hashes["main.nf"],
		TransitiveKey: tkeys["main.nf"],
	}); err != nil {
		t.Fatal(err)
	}
	bin := []byte("MZ-fake-pe-binary-payload")
	if err := store1.SaveBuild(tkeys["main.nf"], "app.exe", bin); err != nil {
		t.Fatal(err)
	}

	// 1. Same compiler version hits both module and build cache.
	got, ok := store1.LoadBuild(tkeys["main.nf"], "app.exe")
	if !ok || !bytes.Equal(got, bin) {
		t.Fatalf("expected build cache hit with identical bytes")
	}

	// 2. Different compiler version invalidates module & build cache.
	if _, ok := store2.LoadModule("main.nf"); ok {
		t.Fatalf("expected compiler version bump to invalidate module cache")
	}
	if _, ok := store2.LoadBuild(tkeys["main.nf"], "app.exe"); ok {
		t.Fatalf("expected compiler version bump to invalidate build cache")
	}

	// 3. Corrupted module JSON falls back safely without panic.
	modFile := store1.moduleFile("main.nf")
	if err := os.WriteFile(modFile, []byte("{corrupted json"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, ok := store1.LoadModule("main.nf"); ok {
		t.Fatalf("expected corrupted module JSON to return miss")
	}

	// 4. Corrupted build binary (checksum mismatch) falls back safely.
	binFile := store1.buildBinFile(tkeys["main.nf"], "app.exe")
	if err := os.WriteFile(binFile, []byte("tampered-bytes"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, ok := store1.LoadBuild(tkeys["main.nf"], "app.exe"); ok {
		t.Fatalf("expected tampered build binary to fail SHA-256 verification")
	}

	// 5. Clean removes `.nf-cache/`.
	if err := Clean(root); err != nil {
		t.Fatalf("Clean failed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, DirName)); !os.IsNotExist(err) {
		t.Fatalf("expected .nf-cache/ to be removed after Clean")
	}
}
