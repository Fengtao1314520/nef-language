// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

// defhover_test.go pins what hover answers when the cursor rests on the name in a definition
// line: top-level functions, methods inside a class body, methods carrying their own type
// parameters, and method declarations inside an interface all answer with a signature, and the
// comment written above the declaration reaches the screen. A function with type parameters
// answers with the template (its parameters keep their own names), not the instance some call in
// the same file happens to reach.
package ls

import (
	"strings"
	"testing"
)

const defSrc = `// Returns the number it was given.
method plain(a:int):int {
    return a
}

// Returns what it was given; the type is settled at the call site.
method twice<Element>(v:Element):Element {
    return v
}

class Cell<T> {
    v:T

    // Reads the stored value.
    method get():T {
        return v
    }

    method take<E>(k:E):E {
        return k
    }
}

interface Shape {
    method perim():float
}

let c:Cell<int> = new Cell<int>(v: 1)
let n:int = twice(1)
let s:string = twice("甲")
let k:string = c.take("乙")
`

// hoverDef asks about a definition line: the anchor runs to the end of the name, so the
// cursor sits right after it.
func hoverDef(t *testing.T, anchor string) *HoverResult {
	t.Helper()
	h := Hover("/p/def.nf", defSrc, cursorAfter(defSrc, anchor))
	if h == nil {
		t.Fatalf("asking about %q on the definition line got no answer", anchor)
	}
	return h
}

func TestHoverOnAFunctionDefinition(t *testing.T) {
	h := hoverDef(t, "method plain")
	for _, w := range []string{"plain(a: int): int", "Returns the number it was given."} {
		if !strings.Contains(h.Contents.Value, w) {
			t.Errorf("hover does not contain %q: %q", w, h.Contents.Value)
		}
	}
}

func TestHoverOnAGenericFunctionDefinition(t *testing.T) {
	h := hoverDef(t, "method twice")
	if !strings.Contains(h.Contents.Value, "twice(v: Element): Element") {
		t.Errorf("definition line should show the generic template: %q", h.Contents.Value)
	}
	for _, w := range []string{"twice(v: int): int", "twice(v: string): string"} {
		if strings.Contains(h.Contents.Value, w) {
			t.Errorf("definition line answered a specialization %q: %q", w, h.Contents.Value)
		}
	}
	if !strings.Contains(h.Contents.Value, "Returns what it was given; the type is settled at the call site.") {
		t.Errorf("comment above the declaration was not shown: %q", h.Contents.Value)
	}
}

func TestHoverOnAMethodDefinition(t *testing.T) {
	h := hoverDef(t, "method get")
	if !strings.Contains(h.Contents.Value, "Cell.get(): T") {
		t.Errorf("method in the generic template should keep its own type parameter: %q", h.Contents.Value)
	}
	if !strings.Contains(h.Contents.Value, "Reads the stored value.") {
		t.Errorf("comment above the method was not shown: %q", h.Contents.Value)
	}
}

func TestHoverOnAMethodWithOwnTypeParameters(t *testing.T) {
	h := hoverDef(t, "method take")
	if !strings.Contains(h.Contents.Value, "Cell.take(k: E): E") {
		t.Errorf("method with its own type parameter should show the template: %q", h.Contents.Value)
	}
}

func TestHoverOnAnInterfaceMethodDeclaration(t *testing.T) {
	h := hoverDef(t, "method perim")
	if !strings.Contains(h.Contents.Value, "Shape.perim(): float") {
		t.Errorf("interface method declaration did not show a signature: %q", h.Contents.Value)
	}
}
