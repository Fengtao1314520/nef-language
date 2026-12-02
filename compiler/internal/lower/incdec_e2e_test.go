// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

package lower_test

import (
	"strings"
	"testing"
)

// TestIncdecAndDefaults: covers two features: `i++`/`i--` and default values for function
// parameters.
//
// The semantics of `++` is just `i = i + 1`, so overflow throws 10021, and `byte` reaching the
// top also throws; default values are filled in at the **call site** (the callee must have a value
// in the parameter slot as soon as it enters), and omitted arguments are computed as literals and
// filled in.
func TestIncdecAndDefaults(t *testing.T) {
	got, code := run(t, `let i:int = 0
i++
i++
i--
console.print(i)

let k:byte = 254
k++
console.print(k)

let f:float = 1.5
f++
f--
console.print(f)

method line(a:int, d:int = 7):int {
    return a * 10 + d
}

console.print(line(1), line(1, 2))

class Counter {
    n:int

    method step(by:int = 3):int {
        n = n + by
        return n
    }
}

let c:Counter = new Counter()
console.print(c.step(), c.step(10), c.n)
`)
	want := "1\n255\n1.5\n17 12\n3 13 13\n"
	if got != want || code != 0 {
		t.Fatalf("++/-- and defaults are wrong:\n got %q code %d\nwant %q", got, code, want)
	}

	// Overflow: `i++` and `i = i + 1` follow the same rule, throws 10021
	over, overCode := run(t, `let top:int = 9223372036854775807
top++
console.print(top)
`)
	if overCode != 1 || !strings.Contains(over, "error (10021)") {
		t.Fatalf("int at top plus one more should throw 10021: got %q code %d", over, overCode)
	}
}

// TestDefaultsRefuseWhatTheyCannotDo: pins two compile-time refusal behaviors.
func TestDefaultsRefuseWhatTheyCannotDo(t *testing.T) {
	// A const name cannot self-increment/decrement (checker rule)
	if err := compileErr("const c:int = 1\nc++\nconsole.print(c)\n"); err == nil ||
		!strings.Contains(err.Error(), "cannot increment or decrement") {
		t.Fatalf("const self-increment/decrement should be caught: err=%v", err)
	}
	// Missing an argument that has no default value
	if err := compileErr("method f(a:int, b:int):int { return a + b }\nconsole.print(f(1))\n"); err == nil ||
		!strings.Contains(err.Error(), "f requires 2 argument(s), got 1") {
		t.Fatalf("missing argument should be caught: err=%v", err)
	}
	// What a default value can be written as: literals, const names, and arithmetic of the two are
	// allowed; the rest are refused at the **parameter declaration site** - previously the check
	// let it through and only named it at code generation, stating a language rule as an
	// implementation gap.
	if err := compileErr("let floorValue:int = 3\nmethod f(a:int, b:int = floorValue):int { return a + b }\nconsole.print(f(1))\n"); err == nil ||
		!strings.Contains(err.Error(), "default parameter value must be a literal, const, or arithmetic expression") {
		t.Fatalf("non-const default value should be caught at the declaration site: err=%v", err)
	}
	if err := compileErr("method g():int { return 3 }\nmethod f(a:int, b:int = g()):int { return a + b }\nconsole.print(f(1))\n"); err == nil ||
		!strings.Contains(err.Error(), "default parameter value must be a literal, const, or arithmetic expression") {
		t.Fatalf("函数调用当默认值该被拦: err=%v", err)
	}
	got, code := run(t, `
const STEP:int = 2
method page(n:int = 10, wide:int = STEP * 4):int { return n + wide }
console.print(page(), page(1), page(1, 1))
`)
	if got != "18 9 2\n" || code != 0 {
		t.Fatalf("const 名字与常量算术的默认值跑不对: got %q 码 %d", got, code)
	}
}
