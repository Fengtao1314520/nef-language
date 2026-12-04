// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

package pkgload

import (
	"os"
	"path/filepath"
	"testing"
)

// A manifest saved by Notepad starts with a UTF-8 BOM. The marker belongs to the file
// encoding, not to the JSON document, so the loader accepts it like any other nf.json.
func TestManifestAcceptsUTF8BOM(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "nf.json"), []byte("\uFEFF{\"name\":\"demo\",\"version\":\"1.0.0\"}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	meta, ok := New().rootMeta(filepath.ToSlash(dir))
	if !ok || meta.Name != "demo" || meta.Version != "1.0.0" {
		t.Fatalf("BOM 开头的清单没有读出来：ok=%v meta=%+v", ok, meta)
	}
}
