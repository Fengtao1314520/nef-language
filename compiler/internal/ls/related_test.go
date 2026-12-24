// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

package ls

import (
	"encoding/json"
	"strings"
	"testing"
)

// A handover error carries the first handover as LSP relatedInformation, with the same
// UTF-16 conversion and file URI the editor uses for the primary squiggle.
func TestHandoverDiagnosticHasRelatedInformation(t *testing.T) {
	const src = "class Bag {\n    n:int\n}\nmethod main():int {\n" +
		"    let b:Bag = new Bag(n: 1)\n" +
		"    let keep:list<Bag> = [take b]\n" +
		"    console.print(b)\n" +
		"    return 0\n}\n"
	d := onlyDiag(t, "/p/main.nf", src)
	if !strings.Contains(d.Message, "has already been handed out") {
		t.Fatalf("unexpected primary diagnostic: %s", d.Message)
	}
	wantRange(t, d, 6, 18, 19)
	if len(d.RelatedInformation) != 1 {
		t.Fatalf("expected 1 related position, got %d: %+v", len(d.RelatedInformation), d.RelatedInformation)
	}
	r := d.RelatedInformation[0]
	if r.Message != "'b' was handed out here" {
		t.Errorf("unexpected related message: %q", r.Message)
	}
	if r.Location.URI != uriFromPath("/p/main.nf") {
		t.Errorf("unexpected related URI: %q", r.Location.URI)
	}
	if r.Location.Range.Start.Line != 5 || r.Location.Range.Start.Character != 31 ||
		r.Location.Range.End.Character != 32 {
		t.Errorf("unexpected related range: %+v", r.Location.Range)
	}
	b, err := json.Marshal(d)
	if err != nil {
		t.Fatalf("诊断序列化失败：%v", err)
	}
	if !strings.Contains(string(b), `"relatedInformation"`) || !strings.Contains(string(b), r.Location.URI) {
		t.Fatalf("relatedInformation 没有进入 LSP JSON：%s", b)
	}
}
