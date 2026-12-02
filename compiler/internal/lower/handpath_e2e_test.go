// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

// handpath_e2e_test.go pins the fact that "a try body has several exits": each exit owes one
// PopHandler; having popped on one path does not mean it was popped on another.
//
// The defect's shape (issue #10): the first `return` in a `try` body popped the handler, but the
// ledger recorded "this level has already popped", so the remaining exits of the same try - the
// second `return`, normal completion - no longer emit `PopHandler`. The chain therefore keeps a
// record pointing at the frame that just returned; the frame-tail chain pop treats that residue
// as its own cleanup record and pops and returns it, while this frame's real cleanup record stays
// on the chain. The next person to pop the chain reads `[voided frame+24]` for "previous", which
// is a wild pointer: on Windows it manifests as `0xC0000005`, with no Nef-level error, and the
// program dies halfway.
//
// Why pin with instruction counting: the chain is linked at runtime, and when that position is
// read depends on what is on the stack at that moment. Running the same shape once often does not
// show it (the cleanup segment zeroes used slots, so the second pass is a no-op), so behavioral
// tests can only pin "the shape works"; the truly definitive observation point is on the emitted
// instructions.

package lower_test

import (
	"strings"
	"testing"
)

// countInFunc counts how many times a certain instruction was emitted in a function body
// (`what` takes forms like "pop handler"; `push handler → L0` with a landing point is counted by
// prefix).
func countInFunc(t *testing.T, dump, fn, what string) int {
	t.Helper()
	body, ok := funcBody(dump, fn)
	if !ok {
		t.Fatalf("function %s not found in dump", fn)
	}
	n := 0
	for _, line := range strings.Split(body, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), what) {
			n++
		}
	}
	return n
}

// funcBody cuts out the segment from `func name (slots=…)` to the next `func `.
func funcBody(dump, fn string) (string, bool) {
	lines := strings.Split(dump, "\n")
	head := "func " + fn + " ("
	start := -1
	for i, line := range lines {
		if strings.HasPrefix(line, head) {
			start = i
			break
		}
	}
	if start < 0 {
		return "", false
	}
	end := len(lines)
	for i := start + 1; i < len(lines); i++ {
		if strings.HasPrefix(lines[i], "func ") {
			end = i
			break
		}
	}
	return strings.Join(lines[start:end], "\n"), true
}

// TestTryBodyOwesOnePopPerExit: counts the one pop owed by each of the try body's three exits.
//
// This method has four `ret` sites: two `return`s in the body, one in the catch block, and one
// after the try completes. Each owes one frame-tail pop (this frame hangs one frame-scope cleanup
// record). In addition, the try body's three exits - two `return`s and "normal completion" - each
// owe one more:
//
//	4 (frame tail) + 3 (body's three exits) = 7
//
// The catch block's `return` owes none: when a throw walks to the catch block, the runtime walk
// step has already popped this level.
//
// Before the fix there were only 5 here: the second `return` and "completion" paths had no pop
// at all, leaving a record on the chain pointing at a voided frame (the source of the issue #10
// crash).
//
// One pop is owed per exit of a try body. This method has four `ret` sites: two `return`s in
// the body, one in the catch block, and one after the try; each owes the frame-tail pop (this
// frame hangs one frame-scope cleanup record). The body's three exits - two `return`s and
// falling off the end - owe one more each: 4 + 3 = 7. The catch block's `return` owes none,
// because the runtime's walk already unlinked that layer. Before the fix there were only five.
func TestTryBodyOwesOnePopPerExit(t *testing.T) {
	src := `
class R {
    hits:int

    method pick(n:int):boolean {
        try {
            if (n > 0) {
                return true
            }
            return false
        } catch (code, msg, op) {
            return false
        }
    }
}
`
	dump := dumpIR(t, src)
	if got, want := countInFunc(t, dump, "R.pick", "pop handler"), 7; got != want {
		t.Fatalf("R.pick 里 pop handler 发了 %d 条，要 %d 条：\n%s", got, want, mustBody(t, dump, "R.pick"))
	}
	if got, want := countInFunc(t, dump, "R.pick", "push handler"), 1; got != want {
		t.Fatalf("R.pick 里 push handler 发了 %d 条，要 %d 条", got, want)
	}
	if got, want := countInFunc(t, dump, "R.pick", "push abandon"), 1; got != want {
		t.Fatalf("R.pick 里 push abandon 发了 %d 条，要 %d 条", got, want)
	}
}

// Pins the restore-after-each-branch rule: a `return` in the first branch does not cancel the
// other exits of the same try, nor the later branch's `return`. Three returns plus the frame's
// tail ret give six frame pops, and the try body's four exits give four more: 10.
// Pins the restore-after-each-branch rule: a `return` in the first branch does not cancel the
// other exits of the same try, nor the later branch's `return`. Three returns plus the frame's
// tail ret give six frame pops, and the try body's four exits give four more: 10.
func TestTryBodyPopsSurviveLaterBranches(t *testing.T) {
	src := `
class R {
    kind:int

    method pick(n:int):boolean {
        try {
            if (kind == 0) {
                return n > 0
            }
            if (kind == 1) {
                return n > 1
            }
            if (kind == 2) {
                return n > 2
            }
        } catch (code, msg, op) {
            return false
        }
        return true
    }
}
`
	dump := dumpIR(t, src)
	if got, want := countInFunc(t, dump, "R.pick", "pop handler"), 10; got != want {
		t.Fatalf("R.pick 里 pop handler 发了 %d 条，要 %d 条：\n%s", got, want, mustBody(t, dump, "R.pick"))
	}
}

// The behaviour-side pin: a method on a class, several `return`s inside a try body, called in a
// loop, with a later throw still caught properly. This one passes before the fix too - when the
// broken chain gets read depends on what the stack holds - so the instruction-count tests above
// are the real guard. It stays because it runs the shape people actually write.
// The behaviour-side pin: a method on a class, several `return`s inside a try body, called in a
// loop, with a later throw still caught properly. This one passes before the fix too - when the
// broken chain gets read depends on what the stack holds - so the instruction-count tests above
// are the real guard. It stays because it runs the shape people actually write.
func TestTryReturnsInLoopKeepRunning(t *testing.T) {
	got, code := run(t, `
struct P {
    a:boolean
    b:int
    c:boolean
    d:string
}

class Runner {
    hits:int

    method pick(n:int):boolean {
        let p:P = P { a: true, b: n, c: false, d: "v" + number.to_string(n) }
        try {
            if (n % 2 == 0) {
                hits = hits + 1
                return true
            }
            if (n % 3 == 0) {
                return false
            }
            hits = hits + 1
            return p.b > 0
        } catch (code, msg, op) {
            return false
        }
    }

    method run(total:int) {
        for (i:int from 0 until total) {
            this.pick(i)
        }
    }
}

let r:Runner = new Runner(hits: 0)
r.run(300)
let caught:int = 0
try {
    throw (9001, "故意的")
} catch (code, msg, op) {
    caught = code
}
console.print("hits", r.hits, "caught", caught)
`)
	want := "hits 250 caught 9001\n"
	if got != want || code != 0 {
		t.Fatalf("得到 %q 码 %d，要 %q 码 0", got, code, want)
	}
}

func mustBody(t *testing.T, dump, fn string) string {
	t.Helper()
	body, ok := funcBody(dump, fn)
	if !ok {
		return "（找不到 " + fn + "）"
	}
	return body
}
