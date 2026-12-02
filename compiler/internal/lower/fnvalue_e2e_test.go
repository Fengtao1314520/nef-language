// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

// fnvalue_e2e_test.go covers functions used as values: `fn(param types):return type` holds
// an entry address, and a name, an argument, a return value and a field all carry it - the callee
// issues one indirect call through that address. Three hard facts are pinned here: what may be
// handed over is a top-level function whose signature matches (a method is not), a text argument
// in a borrowed position is read once and changes no holder, and this path grows nothing per
// round.
package lower_test

import (
	"strings"
	"testing"
)

// TestFnValueThroughNameArgAndReturn: a function value walks the full path: handed to a name,
// handed out as an argument, returned from the callee and called again, reassigned and called
// once more.
func TestFnValueThroughNameArgAndReturn(t *testing.T) {
	got, code := run(t, `
method twice(v:int):int {
    return v * 2
}

method three_times(v:int):int {
    return v * 3
}

method apply(by:fn(int):int, n:int):int {
    return by(n) + by(n)
}

method pick(larger:boolean):fn(int):int {
    if (larger) {
        return three_times
    }
    return twice
}

let f:fn(int):int = twice
console.print(f(3), apply(twice, 4), apply(f, 5))
f = pick(true)
console.print(f(6), apply(f, 7))
`)
	if got != "6 16 20\n18 42\n" || code != 0 {
		t.Fatalf("function value path walked out as %q code %d", got, code)
	}
}

// TestFnValueBorrowedTextArgs: the comparator tier: two borrowed texts each read their length
// once, neither side becomes a holder, so the same kind of call can be repeated in a loop.
// The arguments are the two positions read from a container; the borrowed position does not take
// over, and when this statement finishes, the two read steps are returned; the two positions in
// the container are empty, the count unchanged.
func TestFnValueBorrowedTextArgs(t *testing.T) {
	got, code := run(t, `
method by_length(a:string, b:string):int {
    return length(a) - length(b)
}

let words:list<string> = ["短", "长一点的那一个"]
let by:fn(string, string):int = by_length
let first:int = by(words[0], words[1])
console.print(first, by("甲乙丙", "丁"), length(words))
`)
	if got != "-6 2 2\n" || code != 0 {
		t.Fatalf("borrowed text arguments walking the function value path are %q code %d", got, code)
	}
}

// TestFnValueInFieldCall: a field holds a function value, then called by name through it: the
// same thing as catching it in a name.
func TestFnValueInFieldCall(t *testing.T) {
	got, code := run(t, `
method twice(v:int):int {
    return v * 2
}

class Runner {
    step:fn(int):int

    method go(n:int):int {
        return step(n) + 1
    }
}

let r:Runner = new Runner(step: twice)
console.print(r.go(3), r.step(10))
`)
	if got != "7 20\n" || code != 0 {
		t.Fatalf("字段里那份函数值调用出来是 %q 码 %d", got, code)
	}
}

// TestFnValueEmptyPositionIsRefused: an unset function-value slot is 0, so calling it would jump to a
// null address; this spot is refused on the spot under the "null reference dereference" rule, with the position of this call reported.
func TestFnValueEmptyPositionIsRefused(t *testing.T) {
	got, code := run(t, `
method twice(v:int):int {
    return v * 2
}

class Runner {
    step:fn(int):int
}

let a:Runner = new Runner(step: twice)
let b:Runner = new Runner()
console.print(a.step(3))
try {
    console.print(b.step(3))
} catch (code, msg, at) {
    console.print(code, msg, at)
}
`)
	if !strings.HasPrefix(got, "6\n10092 null reference dereference t.nf:14:21\n") || code != 0 {
		t.Fatalf("空的那个函数位置没被挡下来：%q 码 %d", got, code)
	}
}

// TestFnValueDoesNotGrow: the two workloads differ only in "call through a name or through a value";
// round counts and every allocation step are identical, and cumulative heap bytes must match - a function-value slot is just an address and allocates no new block.
func TestFnValueDoesNotGrow(t *testing.T) {
	const body = `
method twice(v:int):int {
    return v + 0
}

__DECL__
let sum:int = 0
for (i:int from 0 until 20000) {
    sum = sum + __CALL__
}
console.print(sum)
`
	directSrc := strings.ReplaceAll(strings.ReplaceAll(body, "__DECL__", ""), "__CALL__", "twice(i)")
	valueSrc := strings.ReplaceAll(strings.ReplaceAll(body,
		"__DECL__", "let by:fn(int):int = twice"), "__CALL__", "by(i)")
	_, direct := runHeap(t, directSrc)
	_, viaValue := runHeap(t, valueSrc)
	if direct != viaValue {
		t.Fatalf("按名字调用要过 %d 字节，按值调用要过 %d 字节，两条路不一样", direct, viaValue)
	}
}
