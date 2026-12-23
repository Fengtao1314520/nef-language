// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

package pkgload

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"neflang.org/nf/internal/check"
	"neflang.org/nf/internal/pkgfmt"
)

func TestLockfileDetectsTampering(t *testing.T) {
	root := t.TempDir()
	libDir := filepath.Join(root, "libs", "greet")
	if err := os.MkdirAll(libDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "nf.json"), []byte(`{"entry":"main.nf","deps":{"greet":"1.0"}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(libDir, "nf.json"), []byte(`{"name":"greet","version":"1.0","deps":{}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	greetFile := filepath.Join(libDir, "greet.nf")
	if err := os.WriteFile(greetFile, []byte("export method hi():string { return \"ok\" }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	mainFile := filepath.ToSlash(filepath.Join(root, "main.nf"))
	if err := os.WriteFile(mainFile, []byte("import greet from \"libs/greet\"\nconsole.print(greet.hi())\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	pk := New()
	lf, err := pk.GenerateLock(root)
	if err != nil {
		t.Fatalf("GenerateLock failed: %v", err)
	}
	lockPath := filepath.Join(root, pkgfmt.LockManifest)
	if err := pkgfmt.WriteLock(lockPath, lf); err != nil {
		t.Fatalf("WriteLock failed: %v", err)
	}

	// Clean verify & Resolve succeed
	pk2 := New()
	if err := pk2.VerifyProjectLock(root); err != nil {
		t.Fatalf("VerifyProjectLock should pass: %v", err)
	}
	prog := &check.Program{Entry: mainFile}
	if _, _, err := pk2.Resolve(prog, mainFile, "libs/greet", ""); err != nil {
		t.Fatalf("Resolve should pass with valid lockfile: %v", err)
	}

	// Tamper with greet.nf while keeping version "1.0"
	if err := os.WriteFile(greetFile, []byte("export method hi():string { return \"evil\" }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	pk3 := New()
	if _, _, err := pk3.Resolve(prog, mainFile, "libs/greet", ""); err == nil || !strings.Contains(err.Error(), "content hash mismatch") {
		t.Fatalf("expected content hash mismatch after tampering, got %v", err)
	}
	if err := pk3.VerifyProjectLock(root); err == nil || !strings.Contains(err.Error(), "content hash mismatch") {
		t.Fatalf("expected VerifyProjectLock mismatch after tampering, got %v", err)
	}
}

func TestCompilerVersionConstraint(t *testing.T) {
	if err := pkgfmt.CheckCompilerVersion(">=1.0.0", "dev"); err != nil {
		t.Fatalf("dev baseline 1.0.0 should satisfy >=1.0.0, got %v", err)
	}
	if err := pkgfmt.CheckCompilerVersion(">=2.0.0", "dev"); err == nil {
		t.Fatal("dev baseline 1.0.0 should not satisfy >=2.0.0")
	}
	if err := pkgfmt.CheckCompilerVersion("^1.2.0", "1.5.0"); err != nil {
		t.Fatalf("1.5.0 should satisfy ^1.2.0: %v", err)
	}
	if err := pkgfmt.CheckCompilerVersion("^1.2.0", "2.0.0"); err == nil {
		t.Fatal("2.0.0 should not satisfy ^1.2.0")
	}
}
