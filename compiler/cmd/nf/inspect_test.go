// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

// inspect_test.go pins `nf inspect`: it reports the manifest, the whole bundled
// dependency tree, and every checksum status from a read-only pass over the
// archive.

package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"neflang.org/nf/internal/pkgfmt"
)

// inspectFixture writes a valid archive whose dependency chain has two nested
// layers: app -> pkg/b/2.0 -> pkg/b/2.0/pkg/c/1.0.
func inspectFixture(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	entries := map[string]string{
		"app.nf":                      "export method app():int { return 1 }\n",
		"pkg/b/2.0/nf.json":           `{"name":"b","version":"2.0","deps":{"c":"1.0"}}` + "\n",
		"pkg/b/2.0/b.nf":              "export method b():int { return 2 }\n",
		"pkg/b/2.0/pkg/c/1.0/nf.json": `{"name":"c","version":"1.0","deps":{}}` + "\n",
		"pkg/b/2.0/pkg/c/1.0/c.nf":    "export method c():int { return 3 }\n",
	}
	meta := pkgfmt.Meta{Name: "app", Version: "1.0", Deps: map[string]string{"b": "2.0"}}
	for name, text := range entries {
		meta.Files = append(meta.Files, noteOfFor(name, text))
	}
	return writeContainer(t, root, "app"+pkgfmt.Suffix, meta, entries)
}

func requireOutput(t *testing.T, out string, wants ...string) {
	t.Helper()
	for _, want := range wants {
		if !strings.Contains(out, want) {
			t.Errorf("inspect output missing %q:\n%s", want, out)
		}
	}
}

// TestInspectPrintsMetadataNestedTreeAndChecksums pins the full read-only report
// for a clean archive, including the nested dependency path.
func TestInspectPrintsMetadataNestedTreeAndChecksums(t *testing.T) {
	exe := nfExe(t)
	archive := inspectFixture(t)
	out, code := runNf(t, exe, "inspect", archive)
	if code != 0 {
		t.Fatalf("nf inspect exit code is %d, want 0:\n%s", code, out)
	}
	requireOutput(t, out,
		"name: app",
		"version: 1.0",
		"b: 2.0",
		"app 1.0 (root)",
		"b 2.0 [pkg/b/2.0]",
		"c 1.0 [pkg/b/2.0/pkg/c/1.0]",
		"OK        app.nf sha256=",
		"summary: 0 failure(s)",
	)
	if got := strings.Count(out, "OK        "); got != 5 {
		t.Errorf("inspect reported %d OK entries, want 5:\n%s", got, out)
	}
}

// TestInspectCollectsMismatchMissingAndUnlisted pins that a checksum failure
// no longer hides the other two problems in the same archive.
func TestInspectCollectsMismatchMissingAndUnlisted(t *testing.T) {
	exe := nfExe(t)
	root := t.TempDir()
	const body = "export method app():int { return 1 }\n"
	meta := pkgfmt.Meta{Name: "app", Version: "1.0"}
	meta.Files = []pkgfmt.Entry{
		noteOfFor("good.nf", body),
		noteOfFor("tampered.nf", body),
		{Name: "gone.nf", Bytes: 1, SHA256: strings.Repeat("0", 64)},
	}
	entries := map[string]string{
		"good.nf":     body,
		"tampered.nf": strings.Replace(body, "return 1", "return 2", 1),
		"extra.nf":    "export method extra():int { return 3 }\n",
	}
	archive := writeContainer(t, root, "bad"+pkgfmt.Suffix, meta, entries)
	out, code := runNf(t, exe, "inspect", archive)
	if code != 1 {
		t.Fatalf("nf inspect exit code is %d, want 1:\n%s", code, out)
	}
	requireOutput(t, out,
		"MISMATCH  tampered.nf",
		"MISSING   gone.nf",
		"UNLISTED  extra.nf",
		"OK        good.nf",
		"summary: 3 failure(s)",
	)
}

// TestInspectContinuesAfterCorruptEntry pins that a ZIP CRC failure is reported
// together with a later checksum mismatch rather than stopping the audit.
func TestInspectContinuesAfterCorruptEntry(t *testing.T) {
	exe := nfExe(t)
	root := t.TempDir()
	const corruptText = "export method corrupted():int { return 1234567890 /* unique payload */ }\n"
	const original = "export method mismatch():int { return 42 }\n"
	meta := pkgfmt.Meta{Name: "app", Version: "1.0"}
	meta.Files = []pkgfmt.Entry{noteOfFor("corrupt.nf", corruptText), noteOfFor("mismatch.nf", original)}
	entries := map[string]string{
		"corrupt.nf":  corruptText,
		"mismatch.nf": strings.Replace(original, "42", "43", 1),
	}
	archive := writeContainer(t, root, "corrupt"+pkgfmt.Suffix, meta, entries)
	raw, err := os.ReadFile(archive)
	if err != nil {
		t.Fatal(err)
	}
	i := bytes.Index(raw, []byte(corruptText))
	if i < 0 {
		t.Fatal("cannot locate the stored entry to corrupt")
	}
	raw[i] ^= 0x20
	if err := os.WriteFile(archive, raw, 0o644); err != nil {
		t.Fatal(err)
	}

	out, code := runNf(t, exe, "inspect", archive)
	if code != 1 {
		t.Fatalf("nf inspect exit code is %d, want 1:\n%s", code, out)
	}
	requireOutput(t, out,
		"CORRUPT   corrupt.nf",
		"MISMATCH  mismatch.nf",
		"summary: 2 failure(s)",
	)
}

// TestInspectDoesNotModifyArchive pins the read-only promise: the archive bytes,
// timestamp, and directory listing stay unchanged after an audit.
func TestInspectDoesNotModifyArchive(t *testing.T) {
	exe := nfExe(t)
	archive := inspectFixture(t)
	before, err := os.ReadFile(archive)
	if err != nil {
		t.Fatal(err)
	}
	beforeInfo, err := os.Stat(archive)
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Dir(archive)
	beforeNames, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}

	out, code := runNf(t, exe, "inspect", archive)
	if code != 0 {
		t.Fatalf("nf inspect exit code is %d, want 0:\n%s", code, out)
	}
	after, err := os.ReadFile(archive)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Error("nf inspect changed the archive bytes")
	}
	afterInfo, err := os.Stat(archive)
	if err != nil {
		t.Fatal(err)
	}
	if !beforeInfo.ModTime().Equal(afterInfo.ModTime()) {
		t.Error("nf inspect changed the archive timestamp")
	}
	afterNames, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(beforeNames) != len(afterNames) {
		t.Fatalf("directory entry count changed from %d to %d", len(beforeNames), len(afterNames))
	}
	for i := range beforeNames {
		if beforeNames[i].Name() != afterNames[i].Name() {
			t.Errorf("directory entry %d changed from %q to %q", i, beforeNames[i].Name(), afterNames[i].Name())
		}
	}
}
