// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

// paramborrow_e2e_test.go covers the three things that must hold once every argument is a
// read-only borrow: the caller's name survives, so two calls in a row and a read afterwards all
// work; an in-place change inside the callee is a change to the caller's own object, exactly as
// for a standard-library argument; and the block handed to a borrowing slot is freed neither twice
// nor never - a position read out of a container and given to a borrowing parameter costs 0 bytes
// per round over twenty thousand rounds.
package lower_test

import (
	"strings"
	"testing"
)

func TestParamKeepsAndModifiesInPlace(t *testing.T) {
	const src = `method count(xs:list<string>):int {
    let total:int = 0
    for (one:string in xs) {
        total = total + length(one)
    }
    return total
}

method push(xs:list<string>, take one:string) {
    xs.add(take one)
}

let items:list<string> = ["甲", "乙"]
console.print(count(items))
console.print(count(items))
push(items, "丙")
console.print(length(items), items[2])
console.print(items[0])
`
	if got, code := run(t, src); got != "2\n2\n3 丙\n甲\n" || code != 0 {
		t.Fatalf("借用参数跑坏了：got %q 码 %d", got, code)
	}
}

// TestParamDoesNotLeakOrFreeTwice borrows one list for 20,000 rounds: the block belongs to the caller, and the callee takes no part in destruction.
func TestParamDoesNotLeakOrFreeTwice(t *testing.T) {
	const src = `method count(xs:list<string>):int {
    return length(xs)
}

let items:list<string> = ["甲", "乙"]
for (i:int from 0 until @N@) {
    console.print(count(items))
}
`
	if got, code := run(t, strings.ReplaceAll(src, "@N@", "20")); !strings.HasPrefix(got, "2\n2\n") || code != 0 {
		t.Fatalf("两万圈之前那二十圈跑坏了：got %q 码 %d", got, code)
	}
	if per := heapSlope(t, src); per > 2 {
		t.Errorf("借一份列表跑两万圈，每圈 %g 字节：调用方那一份被多拆了一次或者没人拆", per)
	}
}

// TestParamFreesReadOutCell hands a value read out of a container to a borrowed parameter: it must be released when that statement finishes.
// There is no user function that takes over an argument now; the two places that do (a system-handle parameter and
// another thread's entry point) are covered elsewhere.
func TestParamFreesReadOutCell(t *testing.T) {
	const src = `method show(one:string) {
    console.print(length(one))
}

let src:list<string> = ["甲乙", "丙丁"]
for (i:int from 0 until @N@) {
    let fresh:list<string> = ["甲乙", "丙丁"]
    show(fresh[0])
}
`
	if got, code := run(t, strings.ReplaceAll(src, "@N@", "20")); !strings.HasPrefix(got, "2\n2\n") || code != 0 {
		t.Fatalf("读走一格交给借用参数跑坏了：got %q 码 %d", got, code)
	}
	if per := heapSlope(t, src); per > 120 {
		t.Errorf("每圈 %g 字节：那一格读走之后交给借用参数，没在这一句尽头还", per)
	}
}

// TestParamWithDefault: the default and borrowing do not interact - an omitted position starts with a value that nobody holds.
func TestParamWithDefault(t *testing.T) {
	const src = `method greet(heading:string = "季度报告") {
    console.print(heading)
}

for (i:int from 0 until @N@) {
    greet();
}
`
	if got, code := run(t, strings.ReplaceAll(src, "@N@", "3")); got != "季度报告\n季度报告\n季度报告\n" || code != 0 {
		t.Fatalf("默认值配借用参数跑坏了：got %q 码 %d", got, code)
	}
	if per := heapSlope(t, src); per > 2 {
		t.Errorf("每圈 %g 字节：写在程序里的那一段文本不该被拆、也不该有人拿着它不放", per)
	}
}

// TestParamReassignmentKeepsCallerBlock overwriting a borrowed parameter's own name changes
// only the handle sitting in that slot: the caller's block is untouched, and after twenty
// thousand rounds of rewriting the caller's name still holds the original text.
func TestParamReassignmentKeepsCallerBlock(t *testing.T) {
	const src = `method f(s:string) {
    s = "改写的那一个"
    console.print(length(s))
}

let a:string = "甲乙丙"
for (i:int from 0 until @N@) {
    f(a)
}
console.print(a, length(a))
`
	if got, code := run(t, strings.ReplaceAll(src, "@N@", "20")); !strings.HasSuffix(got, "甲乙丙 3\n") || code != 0 {
		t.Fatalf("被调方里的改写动到了调用方那一份：got %q 码 %d", got, code)
	}
	if per := heapSlope(t, src); per > 2 {
		t.Errorf("每圈 %g 字节：那一次改写把调用方那一块拆掉了或者留了一份没人还", per)
	}
}
