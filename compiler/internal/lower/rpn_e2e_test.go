// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

// rpn_e2e_test.go compiles samples/rpn.nf into a real executable and runs it.
//
// This sample first exposed two bugs no test covered:
// `list.remove(value)` had its equality test reversed at run time (see listremove_e2e_test.go),
// and a dict growing a second bucket array faulted when the key was a computed text (root cause
// was in @alloc's unlinking; fixed, with coverage in dictgrow_e2e_test.go; samples/wordfreq.nf exercises the same path).

package lower_test

import (
	"os"
	"strings"
	"testing"

	"neflang.org/nf/internal/exetest"
)

func TestSampleRpn(t *testing.T) {
	const path = "../../../samples/rpn.nf"
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("读样例失败：%v", err)
	}
	src := string(raw)
	exe := buildAt(t, path, src)
	r := exetest.Run(t, exe, "rpn.exe")
	want := "9\n4\ncannot evaluate:  10022   division by zero\ncannot evaluate:  121   expression incomplete; 3 values left\n"
	if r.Stdout != want || r.Code != 0 {
		t.Fatalf("rpn.nf跑出来是 %q 码 %d，要 %q 码 0", r.Stdout, r.Code, want)
	}

	// Fix one of the two deliberate faults: the statement that should raise 10022 now computes a
	// result and the catch block misses the code, so this program must fail. Break the sample's "wrong caught code exits 1" line and this test fails.
	mended := strings.Replace(src, `console.print(c.run("8 0 /"))`, `console.print(c.run("8 2 /"))`, 1)
	if mended == src {
		t.Fatal("样例里找不到那一句除 0，改法失效")
	}
	fixed := exetest.Run(t, buildAt(t, path, mended), "rpn.exe")
	if !strings.Contains(fixed.Stdout, "1 wrong results") || fixed.Code != 1 {
		t.Fatalf("一处故意的错误没抛出来时得到 %q 码 %d，要含「有 1 处结果不对」、码 1", fixed.Stdout, fixed.Code)
	}
}
