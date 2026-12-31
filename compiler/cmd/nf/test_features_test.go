// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

package main

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestNativeTestRunnerCaseFilterAndGroups(t *testing.T) {
	nf := nfExe(t)
	root := t.TempDir()
	write(t, root, "alpha_test.nf", "// @case alpha_case\nconsole.print(\"alpha\")\n")
	write(t, root, "beta_test.nf", "// @case beta_case\n// @external\nconsole.print(\"beta\")\n")
	write(t, root, "gamma_test.nf", "console.print(\"gamma\")\n")

	out, errOut, code := runNfFull(t, nf, root, "test", ".", "--filter", "alpha_case", "--format", "json")
	if code != 0 || errOut != "" {
		t.Fatalf("--filter by case name failed: code=%d out=%q err=%q", code, out, errOut)
	}
	var rep testReport
	if err := json.Unmarshal([]byte(out), &rep); err != nil {
		t.Fatalf("invalid json: %v\n%s", err, out)
	}
	if rep.Total != 1 || rep.Cases[0].Case != "alpha_case" || rep.Cases[0].Group != "offline" {
		t.Fatalf("unexpected filtered report: %+v", rep)
	}

	out, _, code = runNfFull(t, nf, root, "test", ".", "--offline", "--format", "json")
	if code != 0 {
		t.Fatalf("--offline failed: code=%d\n%s", code, out)
	}
	rep = testReport{}
	_ = json.Unmarshal([]byte(out), &rep)
	if rep.Total != 2 {
		t.Fatalf("--offline should skip the @external case, got %d cases: %+v", rep.Total, rep.Cases)
	}

	out, _, code = runNfFull(t, nf, root, "test", ".", "--external-only", "--format", "json")
	if code != 0 {
		t.Fatalf("--external-only failed: code=%d\n%s", code, out)
	}
	rep = testReport{}
	_ = json.Unmarshal([]byte(out), &rep)
	if rep.Total != 1 || rep.Cases[0].Case != "beta_case" || rep.Cases[0].Group != "external" {
		t.Fatalf("unexpected --external-only report: %+v", rep)
	}

	_, errOut, code = runNfFull(t, nf, root, "test", ".", "--offline", "--external-only")
	if code != 2 || !strings.Contains(errOut, "cannot be combined") {
		t.Fatalf("expected mutually exclusive flags to fail with code 2, got %d / %q", code, errOut)
	}
}

func TestNativeTestRunnerLeakCheck(t *testing.T) {
	nf := nfExe(t)
	root := t.TempDir()
	write(t, root, "clean_test.nf", `// @case clean_case
let ROUNDS:int = 1
if (length(args) > 0) { ROUNDS = text.to_int(args[0]) }
let total:int = 0
for (i:int from 0 until ROUNDS) {
    let xs:list<int> = [i]
    total = total + xs[0]
}
console.print(total)
`)
	write(t, root, "leak_test.nf", `// @case leak_case
let ROUNDS:int = 1
if (length(args) > 0) { ROUNDS = text.to_int(args[0]) }
let keep:list<list<int>> = []
for (i:int from 0 until ROUNDS) {
    let xs:list<int> = [i]
    keep.add(take xs)
}
console.print(length(keep))
`)

	out, errOut, code := runNfFull(t, nf, root, "test", ".", "--leak-check", "--leak-rounds", "5", "--format", "json")
	if code != 1 {
		t.Fatalf("expected exit 1 when an intentional leak is caught: code=%d out=%q err=%q", code, out, errOut)
	}
	var rep testReport
	if err := json.Unmarshal([]byte(out), &rep); err != nil {
		t.Fatalf("invalid json: %v\n%s", err, out)
	}
	if rep.Total != 2 {
		t.Fatalf("expected 2 cases, got %d: %+v", rep.Total, rep.Cases)
	}
	byCase := map[string]testResult{}
	for _, c := range rep.Cases {
		byCase[c.Case] = c
	}
	clean, leak := byCase["clean_case"], byCase["leak_case"]
	if clean.Status != "passed" || clean.Leak == nil || !clean.Leak.Checked || !clean.Leak.Passed {
		t.Fatalf("clean case should pass leak check: %+v", clean)
	}
	if leak.Status != "failed" || leak.Leak == nil || !leak.Leak.Checked || leak.Leak.Passed ||
		leak.Leak.DeltaLiveBlocks <= 0 || leak.Leak.DeltaLiveBytes <= 0 {
		t.Fatalf("intentional leak should be caught: %+v", leak)
	}
}
