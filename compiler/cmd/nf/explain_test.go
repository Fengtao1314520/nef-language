// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestExplainOwnershipLifecycleAndInvalidation(t *testing.T) {
	dir := t.TempDir()
	src := `
class Job {
    id:int
}

class Holder {
    child:Job
}

method consume(take j:Job) {
    console.print(j.id)
}

method pure_read(j:Job):int {
    return j.id
}

let a:Job = new Job(id: 1)
let id:int = pure_read(a)
consume(take a)
console.print(a.id)

let b:Job = new Job(id: 2)
consume(take b)
b = new Job(id: 3)
console.print(b.id)

let h:Holder = new Holder(child: new Job(id: 4))
let extracted:Job = take h.child
console.print(extracted.id)
`
	entry := filepath.Join(dir, "life.nf")
	if err := os.WriteFile(entry, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}

	// Explain entire file in JSON format (even with use-after-move error on `a`)
	var out, errBuf bytes.Buffer
	code := runExplain([]string{"--format", "json", entry}, &out, &errBuf)
	if code != 0 || errBuf.Len() != 0 {
		t.Fatalf("nf explain json failed: code=%d err=%q", code, errBuf.String())
	}
	var rep explainReport
	if err := json.Unmarshal(out.Bytes(), &rep); err != nil {
		t.Fatalf("invalid explain json: %v\n%s", err, out.String())
	}
	if len(rep.Diagnostics) == 0 {
		t.Fatalf("expected use-after-move diagnostic in explain report")
	}

	byName := map[string]explainSymbol{}
	for _, s := range rep.Symbols {
		byName[s.Scope+":"+s.Name] = s
	}

	// 1. `a`: created -> handoff -> invalidated
	symA, ok := byName["<top-level>:a"]
	if !ok {
		t.Fatalf("missing symbol a in %+v", rep.Symbols)
	}
	if !symA.Moved || symA.Transfers != 1 || symA.Ownership != "exclusive" {
		t.Fatalf("unexpected plan for a: %+v", symA)
	}
	evKinds := map[string]bool{}
	for _, ev := range symA.Events {
		evKinds[ev.Kind] = true
	}
	for _, want := range []string{"created", "handoff", "invalidated"} {
		if !evKinds[want] {
			t.Fatalf("symbol a missing event %q: %+v", want, symA.Events)
		}
	}

	// 2. `b`: created -> handoff -> reassigned -> released at scope exit
	symB, ok := byName["<top-level>:b"]
	if !ok {
		t.Fatalf("missing symbol b")
	}
	bKinds := map[string]bool{}
	for _, ev := range symB.Events {
		bKinds[ev.Kind] = true
	}
	if !bKinds["handoff"] || !bKinds["reassigned"] {
		t.Fatalf("symbol b should have handoff + reassigned events: %+v", symB.Events)
	}
	if !strings.Contains(symB.Release, "restored via reassignment") {
		t.Fatalf("unexpected release note for b: %q", symB.Release)
	}

	// 3. `pure_read`'s parameter `j`: runtime borrow-table pruned
	symPure, ok := byName["pure_read:j"]
	if !ok {
		t.Fatalf("missing symbol pure_read:j")
	}
	if symPure.ParamBorrow || !strings.Contains(symPure.BorrowNote, "pruned") {
		t.Fatalf("expected pruned borrow note for pure_read:j, got %+v", symPure)
	}

	// 4. `consume`'s parameter `j`: explicit take parameter
	symTake, ok := byName["consume:j"]
	if !ok || !symTake.TakeParam {
		t.Fatalf("expected consume:j to be marked take_param, got %+v", symTake)
	}

	// 5. Field take `h.child`
	if len(rep.FieldTakes) != 1 || rep.FieldTakes[0].Target != "h.child" {
		t.Fatalf("expected field_take for h.child, got %+v", rep.FieldTakes)
	}

	// Filter by --symbol in text mode
	var textOut, textErr bytes.Buffer
	if c := runExplain([]string{"--symbol", "a", entry}, &textOut, &textErr); c != 0 || textErr.Len() != 0 {
		t.Fatalf("nf explain --symbol a failed: code=%d err=%q", c, textErr.String())
	}
	if !strings.Contains(textOut.String(), "symbol a") || !strings.Contains(textOut.String(), "invalidated") {
		t.Fatalf("unexpected text output:\n%s", textOut.String())
	}
}
