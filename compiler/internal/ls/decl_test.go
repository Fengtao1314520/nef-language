// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

// decl_test.go pins finding a comment by name: the debug adapter holds a name and a file, and
// must get back the same markdown body the editor's hover shows. An unknown name or an unreadable
// file answer with nothing.
package ls

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const docSample = `// Adds two numbers together.
// Example:
// let s:int = add(1, 2)
method add(a:int, b:int):int {
    return a + b
}

// The total for this run.
let total:int = add(1, 2)
console.print(total)
`

func TestDocForNameReturnsDescriptionAndExample(t *testing.T) {
	path := writeSample(t, docSample)
	got := DocForName(path, "add")
	for _, want := range []string{"Adds two numbers together", "**Example**", "let s:int = add(1, 2)"} {
		if !strings.Contains(got, want) {
			t.Errorf("the comment for add does not contain %q, got: %q", want, got)
		}
	}
	if !strings.Contains(DocForName(path, "total"), "The total for this run") {
		t.Errorf("the top-level let comment was not read out: %q", DocForName(path, "total"))
	}
}

func TestDocForNameIsQuietWhenThereIsNothingToShow(t *testing.T) {
	path := writeSample(t, docSample)
	if got := DocForName(path, "missing_name"); got != "" {
		t.Errorf("an unrecognized name should answer empty, got %q", got)
	}
	// A declaration with no comment above it: that parameter has no comment.
	path2 := writeSample(t, "method twice(n:int):int {\n    return n * 2\n}\n")
	if got := DocForName(path2, "twice"); got != "" {
		t.Errorf("no comment above the declaration should answer empty, got %q", got)
	}
	if got := DocForName(filepath.Join(filepath.Dir(path), "no-such-file.nf"), "add"); got != "" {
		t.Errorf("an unreadable file should answer empty, got %q", got)
	}
}

// writeSample puts one text into a .nf file in a temporary directory and returns its path; the
// directory cleans up with the test.
func writeSample(t *testing.T, text string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "sample.nf")
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatalf("failed to write sample: %v", err)
	}
	return filepath.ToSlash(path)
}
