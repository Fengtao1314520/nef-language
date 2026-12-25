// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestExportSchemaSingleTypeAndBundle(t *testing.T) {
	dir := t.TempDir()
	entry := filepath.Join(dir, "models.nf")
	src := `
enum Mode {
    Fast = 1
    Safe = 2
}

@json(allow_extra)
struct Config {
    @json("app_name")
    name: string
    retries: int
    mode: Mode
    @json(skip)
    secret: string
}
`
	if err := os.WriteFile(entry, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}

	// 1. Single type export
	single, err := exportSchema(entry, "Config")
	if err != nil {
		t.Fatalf("exportSchema(Config) failed: %v", err)
	}
	var obj map[string]any
	if err := json.Unmarshal([]byte(single), &obj); err != nil {
		t.Fatalf("invalid JSON from exportSchema(Config): %v\n%s", err, single)
	}
	if obj["additionalProperties"] != true {
		t.Fatalf("expected additionalProperties=true, got %v", obj["additionalProperties"])
	}
	props := obj["properties"].(map[string]any)
	if _, ok := props["app_name"]; !ok {
		t.Fatalf("expected wire name app_name in properties: %s", single)
	}
	if _, ok := props["secret"]; ok {
		t.Fatalf("skipped field secret must not be in properties: %s", single)
	}

	// 2. Bundle export (all concrete types in entry)
	bundle, err := exportSchema(entry, "")
	if err != nil {
		t.Fatalf("exportSchema(bundle) failed: %v", err)
	}
	if !strings.Contains(bundle, `"$defs"`) || !strings.Contains(bundle, `"Config"`) || !strings.Contains(bundle, `"Mode"`) {
		t.Fatalf("expected $defs bundle with Config and Mode, got:\n%s", bundle)
	}

	// 3. Unknown type returns an error
	if _, err := exportSchema(entry, "Missing"); err == nil {
		t.Fatalf("expected error for unknown type name")
	}
}
