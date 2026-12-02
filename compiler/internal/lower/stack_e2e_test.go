// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

// stack_e2e_test.go covers "call nesting too deep": the exit code and message when the stack runs out.
//
// The guard adds a comparison under ten bytes at the start of each frame; normal programs cannot
// tell the difference, and only real exhaustion shows whether it works. When it does, the process
// prints one message and exits with code 1 instead of being killed by the operating system - the only outcome before the guard existed.
//
// Both sources live in `testdata/stack/` and are shared with `cmd/nf`: the same source must print
// the same message when run directly and when run as a built executable; writing them twice would break that (cmd/nf compares the two paths side by side).
package lower_test

import (
	"os"
	"path/filepath"
	"testing"
)

const stackLine = "error (10093): call nesting too deep, stack exhausted\n"

func stackFixture(t *testing.T, name string) string {
	t.Helper()
	src, err := os.ReadFile(filepath.Join("..", "..", "testdata", "stack", name))
	if err != nil {
		t.Fatalf("读不到 %s：%v", name, err)
	}
	return string(src)
}

// TestStackGuardPrintsOneLine runs the built executable: after stack exhaustion it prints exactly that message and exits 1.
func TestStackGuardPrintsOneLine(t *testing.T) {
	got, code := run(t, stackFixture(t, "deep.nf"))
	if got != stackLine || code != 1 {
		t.Fatalf("栈用完没按预期收尾：\n got %q 码 %d\nwant %q 码 1", got, code, stackLine)
	}
}

// TestStackGuardKeepsLegalDepth checks "no error below the limit": 5,000 levels of recursion complete normally and exit 0.
func TestStackGuardKeepsLegalDepth(t *testing.T) {
	got, code := run(t, stackFixture(t, "legal.nf"))
	if got != "10000\n" || code != 0 {
		t.Fatalf("5 千层递归被拦了：得到 %q 码 %d，要 \"10000\\n\" 码 0", got, code)
	}
}
