// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

// generic_test.go pins what the editor sees for generics: after a dot the list holds field
// and method names (not keyed names like take<string>), parameter help answers the instance this
// call actually lands on, and hovering the template's own name shows the signature with its type
// parameters.
package ls

import (
	"strings"
	"testing"
)

const genericSrc = `class Cell<T> {
    v:T

    method get():T {
        return v
    }

    method take<E>(k:E):E {
        return k
    }
}

method twice<Element>(v:Element):Element {
    return v
}

let c:Cell<int> = new Cell<int>(v: 1)
let n:int = twice(1)
let s:string = twice("甲")
`

// TestCompletionAfterDotOnAnInstance pins that the dot offers names: c. must list v, get and
// take, with take once - two keyed instances must not each add a line.
func TestCompletionAfterDotOnAnInstance(t *testing.T) {
	text := genericSrc + "c.\n"
	got := labels(Completion("/p/sample.nf", text, cursorAfter(text, "c.")))
	for _, w := range []string{"v", "get", "take"} {
		if !hasLabel(got, w) {
			t.Errorf("cannot complete %s after c.: %v", w, got)
		}
	}
	for _, line := range got {
		if strings.Contains(line, "<") {
			t.Errorf("a keyed name with angle brackets appeared in completion: %v", got)
		}
	}
	if strings.Count(strings.Join(got, "\n"), "\ntake") > 1 {
		t.Errorf("take was listed more than once: %v", got)
	}
}

// TestSignatureHelpNamesTheInstance pins that help shows the instance each call reaches:
// twice(1) reads twice(v: int): int, twice("first") reads twice(v: string): string.
func TestSignatureHelpNamesTheInstance(t *testing.T) {
	two := `method twice<Element>(v:Element):Element {
    return v
}

let n:int = twice(1)
let s:string = twice("甲")
`
	first := SignatureHelpInfo("p.nf", two, cursorAfter(two, "twice(1"))
	if first == nil || len(first.Signatures) != 1 {
		t.Fatalf("no parameter help given in twice(1: %+v", first)
	}
	if got := first.Signatures[0].Label; got != "twice(v: int): int" {
		t.Errorf("the signature of the first instance is wrong: got %q", got)
	}
	second := SignatureHelpInfo("p.nf", two, cursorAfter(two, `twice("甲"`))
	if second == nil || len(second.Signatures) != 1 {
		t.Fatalf(`twice("甲" 里没给出参数提示：%+v`, second)
	}
	if got := second.Signatures[0].Label; got != "twice(v: string): string" {
		t.Errorf("第二份实例的签名不对：得到 %q", got)
	}
}

// TestSignatureHelpForMethodWithOwnParameters pins help for a method carrying its own
// parameters: c.take("second") answers Cell<int>.take(k: string): string, and the same instance
// shows while typing the next slot - the key holds both argument layers, the display only the
// reader-facing one.
func TestSignatureHelpForMethodWithOwnParameters(t *testing.T) {
	text := genericSrc + `let k:string = c.take("乙")
`
	help := SignatureHelpInfo("p.nf", text, cursorAfter(text, `c.take("乙"`))
	if help == nil || len(help.Signatures) != 1 {
		t.Fatalf("c.take( 里没给出参数提示：%+v", help)
	}
	if got := help.Signatures[0].Label; got != "Cell<int>.take(k: string): string" {
		t.Errorf("方法级类型参数的签名不对：得到 %q", got)
	}
}

// TestGenericNamesInEditor pins what the name column and hover each answer: the column lists
// twice once, with the template's signature (twice(v: Element): Element - the parameter's own name
// kept), while hover on twice(1) answers the instance that call reaches (twice(v: int): int) and
// twice("first") answers twice(v: string): string.
func TestGenericNamesInEditor(t *testing.T) {
	text := genericSrc + "twic\n"
	got := Completion("/p/sample.nf", text, cursorAfter(text, "twic"))
	var hits []string
	for _, it := range got {
		if it.Label == "twice" {
			hits = append(hits, it.Detail)
		}
	}
	if len(hits) != 1 {
		t.Fatalf("twice 在名字栏里列了 %d 条：%v", len(hits), hits)
	}
	if hits[0] != "twice(v: Element): Element" {
		t.Errorf("名字栏里的模板签名不对：得到 %q", hits[0])
	}
	first := Hover("/p/sample.nf", genericSrc, cursorOn(genericSrc, "twice(1)"))
	if first == nil {
		t.Fatal("悬停在 twice(1) 上没有内容")
	}
	if !strings.Contains(first.Contents.Value, "twice(v: int): int") {
		t.Errorf("第一次调用的悬停没落到那一只实例：%q", first.Contents.Value)
	}
	second := Hover("/p/sample.nf", genericSrc, cursorOn(genericSrc, `twice("甲")`))
	if second == nil {
		t.Fatal(`悬停在 twice("甲") 上没有内容`)
	}
	if !strings.Contains(second.Contents.Value, "twice(v: string): string") {
		t.Errorf(`第二次调用的悬停没落到那一只实例：%q`, second.Contents.Value)
	}
}

func TestConstrainedGenericCompletionAndDiagnostics(t *testing.T) {
	src := `interface Printable {
    label:string
    method format():string
}

interface RichPrintable base Printable {
    method detail():string
}

method render<T:RichPrintable>(item:T):string {
    let s:string = item.format()
    item.
    return s
}
`
	got := labels(Completion("/p/bound.nf", src, cursorAfter(src, "    item.")))
	for _, want := range []string{"label", "format", "detail"} {
		if !hasLabel(got, want) {
			t.Errorf("constrained generic completion missing %q after item.: %v", want, got)
		}
	}

	badSrc := `interface Printable {
    method format():string
}

method broken<T:Printable>(item:T):string {
    return item.unknown_method()
}
`
	diags := Diagnostics("/p/bound_bad.nf", badSrc)
	found := false
	for _, list := range diags {
		for _, d := range list {
			if strings.Contains(d.Message, "has no field or method unknown_method") {
				found = true
				break
			}
		}
	}
	if !found {
		t.Fatalf("expected declaration-time diagnostic for unknown_method on constrained T, got: %+v", diags)
	}
}
