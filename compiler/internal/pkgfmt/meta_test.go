// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

package pkgfmt

import (
	"os"
	"path/filepath"
	"testing"
)

// A manifest written by Notepad carries a UTF-8 BOM. It is part of the file encoding, not
// the JSON document, and both the packer and the loader must accept it.
func TestReadMetaAcceptsUTF8BOM(t *testing.T) {
	path := filepath.Join(t.TempDir(), Manifest)
	if err := os.WriteFile(path, []byte("\uFEFF{\"name\":\"greet\",\"version\":\"1.0\"}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	meta, err := ReadMeta(path)
	if err != nil {
		t.Fatalf("BOM 开头的清单读不出来：%v", err)
	}
	if meta.Name != "greet" || meta.Version != "1.0" {
		t.Fatalf("清单字段不对：%+v", meta)
	}
}
