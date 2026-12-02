// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

package lower_test

import (
	"strings"
	"testing"
)

// Rule: the values produced on the spot by the intermediate steps of an expression are released
// in reverse order of production when the statement reaches its end.
//
// The error form of this family is not "leak" but "release too early": if the value of an
// intermediate step is still to be used by the next statement, the position in the bucket, or the
// side that catches it, releasing it on the spot is continuing to use an already-released handle.
// So each segment first reads out the values to verify, then measures the heap. Reading a position
// does not hand out that value; the blocks concatenated, sliced out, and copied out in the
// intermediate steps are still returned according to this rule; each segment below only reads the
// same position once or twice, and the segments that read twice are used to prove that position
// was not read empty.
//
// Order matters: all run() assertions are placed before heapSlope - heapSlope sets NEF_HEAP,
// subsequent run() output will have an extra `heap ...` line.

// TestMidReadValuesStillRight: runs each of the nine spellings once; not a single value may
// change.
func TestMidReadValuesStillRight(t *testing.T) {
	got, code := run(t, `let xs:list<list<int>> = [[1, 2], [3, 4]]
xs[0][0];
console.print(length(xs), xs[1][0])
`)
	if got != "2 3\n" || code != 0 {
		t.Fatalf("this statement is not caught, the one read out by the intermediate step:\n got %q code %d\nwant \"2 3\\n\"", got, code)
	}

	got, code = run(t, `let d:dict<string, list<int>> = {"甲": [1, 2], "乙": [3]}
d["甲"][0];
console.print(length(d), d["乙"][0])
`)
	if got != "2 3\n" || code != 0 {
		t.Fatalf("the dict cell poked again:\n got %q code %d\nwant \"2 3\\n\"", got, code)
	}

	got, code = run(t, `struct Rec {
    n:int
}
let cs:list<Rec> = [Rec { n: 7 }, Rec { n: 8 }]
cs[0].n;
cs[1].n;
console.print(cs[0].n, cs[1].n)
`)
	if got != "7 8\n" || code != 0 {
		t.Fatalf("after the copy read out of the value-type cell is dismantled, that cell is still readable:\n got %q code %d\nwant \"7 8\\n\"", got, code)
	}

	got, code = run(t, `let xs:list<list<int>> = [[1, 2], [3, 4]]
console.print(xs[0][0], xs[0][1])
console.print(length(xs))
`)
	if got != "1 2\n2\n" || code != 0 {
		t.Fatalf("reading twice both succeed, the container cell is not empty:\n got %q code %d\nwant \"1 2\\n2\\n\"", got, code)
	}

	got, code = run(t, `let xs:list<list<int>> = [[1, 2]]
let t:int = xs[0][0];
console.print(t)
`)
	if got != "1\n" || code != 0 {
		t.Fatalf("the intermediate step in a declaration's initial value:\n got %q code %d\nwant \"1\\n\"", got, code)
	}

	got, code = run(t, `method tail(rows:list<list<int>>):list<int> {
    return rows.remove_at(0);
}
let back:list<int> = tail([[5, 6]])
console.print(back[0], back[1])
`)
	if got != "5 6\n" || code != 0 {
		t.Fatalf("what return hands back is the cell that was taken out:\n got %q code %d\nwant \"5 6\\n\"", got, code)
	}

	got, code = run(t, `class Node {
    v:int

    method twice():int {
        return v + v
    }
}
let xs:list<Node> = [new Node(v: 3), new Node(v: 4)]
console.print(xs[0].twice(), xs[1].twice())
`)
	if got != "6 8\n" || code != 0 {
		t.Fatalf("读出来当方法接收者：\n got %q 码 %d\nwant \"6 8\\n\"", got, code)
	}

	got, code = run(t, `let xs:list<list<int>> = [[1, 2], [3, 4]]
for (v:int in xs[0]) {
    console.print(v)
}
console.print(length(xs))
`)
	if got != "1\n2\n2\n" || code != 0 {
		t.Fatalf("遍历的是读走的那一条：\n got %q 码 %d\nwant \"1\\n2\\n2\\n\"", got, code)
	}

	got, code = run(t, `let xs:list<list<int>> = [[3, 4], [1, 2]]
let sum:int = 0
for (j:int from 0 until xs[1][0]) {
    sum = sum + j + 10
}
console.print(sum, length(xs))
`)
	if got != "10 2\n" || code != 0 {
		t.Fatalf("计数边界里中间那一步：\n got %q 码 %d\nwant \"10 2\\n\"", got, code)
	}
}

// TestMidReadIntoCell treats a value handed into a container slot as "not uncaught": `add`, `insert_at`, `d[key]=value`,
// and `d.set(key, value)` all leave the handle in the slot, and the slot is the holder. The window logic must exclude these,
// while releasing the other intermediate steps as usual.
func TestMidReadIntoCell(t *testing.T) {
	got, code := run(t, `let ys:list<list<int>> = [[1, 2], [3, 4]]
let xs:list<list<int>> = [[9]]
xs.add(ys.remove_at(0))
xs.insert_at(0, ys.remove_at(0))
console.print(length(xs), length(ys))
console.print(xs[0][0], xs[0][1], xs[2][0], xs[2][1])
`)
	if got != "3 0\n3 4 1 2\n" || code != 0 {
		t.Fatalf("add／insert_at 交进去的那两条还在容器里：\n got %q 码 %d\nwant \"3 0\\n3 4 1 2\\n\"", got, code)
	}

	got, code = run(t, `let ks:list<string> = ["甲", "乙"]
let d:dict<string, int> = {}
d[ks[0] + ""] = 7
d.set(ks[1] + "", 8)
console.print(d["甲"], d["乙"], length(d), length(ks))
`)
	if got != "7 8 2 2\n" || code != 0 {
		t.Fatalf("键复制一份进桶里之后，源那一头的名字还在：\n got %q 码 %d\nwant \"7 8 2 2\\n\"", got, code)
	}

	got, code = run(t, `class Bag {
    xs:list<int>
}
let bags:list<Bag> = [new Bag(xs: [1]), new Bag(xs: [2])]
bags[0].xs.add(99)
console.print(bags[0].xs[1], length(bags[0].xs))
`)
	if got != "99 2\n" || code != 0 {
		t.Fatalf("读出来的一格当接收者，add 之后那一格照旧读得到：\n got %q 码 %d\nwant \"99 2\\n\"", got, code)
	}

	got, code = run(t, `let vs:list<list<int>> = [[7, 8]]
let xs:list<list<int>> = [[1]]
xs.add(vs.remove_at(0))
console.print(xs[1][0], xs[1][1])
`)
	if got != "7 8\n" || code != 0 {
		t.Fatalf("摘出来的那一条进另一条 list 的一格：\n got %q 码 %d\nwant \"7 8\\n\"", got, code)
	}
}

// TestMidReadRemoveAndContains: keys for remove/contains are only compared once and are not left in the table, so the routine releases them on exit.
// The release must be placed after `@map_remove`/`@map_contains` is emitted; any earlier and the compared object is already-freed text.
func TestMidReadRemoveAndContains(t *testing.T) {
	got, code := run(t, `let ks:list<string> = ["甲", "乙"]
let d:dict<string, int> = {"甲": 1, "乙": 2, "丙": 3}
console.print(d.contains(ks[0]))
d.remove(ks[1])
console.print(length(d), d["丙"])
`)
	if got != "true\n2 3\n" || code != 0 {
		t.Fatalf("contains／remove 的键比完才还：\n got %q 码 %d\nwant \"true\\n2 3\\n\"", got, code)
	}

	got, code = run(t, `let xs:list<list<int>> = [[1, 2], [3, 4]]
let a:list<int> = xs.remove_at(0)
console.print(a[0], length(a))
a.remove_at(0)
console.print(a[0], length(a))
`)
	if got != "1 2\n2 1\n" || code != 0 {
		t.Fatalf("remove_at 之后那一条还在原处：\n got %q 码 %d\nwant \"1 2\\n2 1\\n\"", got, code)
	}

	got, code = run(t, `let xs:list<list<int>> = [[1, 2], [3, 4]]
let a:list<int> = xs.remove_at(1)
console.print(a.index_of(4), a.index_of(9), length(a))
`)
	if got != "1 -1 2\n" || code != 0 {
		t.Fatalf("index_of 找不着的那个键值不影响后面：\n got %q 码 %d\nwant \"1 -1 2\\n\"", got, code)
	}
}

// TestDictGetStillKeepsBothPaths checks that both outcomes of `d.get(key, default)` return a borrowed value: a hit returns the dict's
// slot, a miss returns the caller's default. Neither may be captured by a name, and reading the dict leaves it unchanged.
func TestDictGetStillKeepsBothPaths(t *testing.T) {
	got, code := run(t, `let d:dict<string, list<int>> = {"甲": [1, 2]}
console.print(d.get("甲", [9])[0], d.get("甲", [9])[1])
console.print(d.get("乙", [7, 8])[0], d.get("乙", [7, 8])[1], length(d))
`)
	if got != "1 2\n7 8 1\n" || code != 0 {
		t.Fatalf("命中与没命中两条路：\n got %q 码 %d\nwant \"1 2\\n7 8 1\\n\"", got, code)
	}
}

// TestMidReadSweep reads once per round: the difference between the two round counts divided by the count is the bytes left per round, and must be 0.
// A list<int> is 88 bytes including its header and two slots, and a class object is 16 bytes - that is what each round leaked before the fix.
func TestMidReadSweep(t *testing.T) {
	const stmt = `let total:int = 0
for (i:int from 0 until @N@) {
    let xs:list<list<int>> = [[i, i], [i, i]]
    xs[0][0];
    total = total + 1
}
console.print(total)
`
	const decl = `let total:int = 0
for (i:int from 0 until @N@) {
    let xs:list<list<int>> = [[i, i], [i, i]]
    let t:int = xs[0][0];
    total = total + t
}
console.print(total)
`
	// The left-hand path used to be written directly as `xs[0][0] = 7;`; current rules refuse it at check time (writing through
	// consecutive subscripts is not supported). Reading a slot no longer hands over its value, so changing the inner one means taking it
	// out first: what `remove_at` hands over belongs to this name, and after the change it is either put back or allowed to go out of scope.
	const assign = `let total:int = 0
for (i:int from 0 until @N@) {
    let xs:list<list<int>> = [[1, 1], [1, 1]]
    let row:list<int> = xs.remove_at(0)
    row[0] = 7
    total = total + row[0] + length(xs)
}
console.print(total)
`
	const recv = `class Node {
    v:int

    method ping() {
        console.print(v)
    }
}
let total:int = 0
for (i:int from 0 until @N@) {
    let xs:list<Node> = [new Node(v: 7), new Node(v: 8)]
    xs[0].ping()
    total = total + 1
}
console.print(total)
`
	// The segments that print more only run three rounds; the output is checked before measuring the heap
	// so extra printed lines do not disturb the measurement.
	if got, code := run(t, strings.ReplaceAll(recv, "@N@", "3")); got != "7\n7\n7\n3\n" || code != 0 {
		t.Fatalf("接收者那一段跑坏了：码 %d got %q", code, got)
	}
	for _, one := range []struct {
		name string
		tmpl string
	}{
		{"这一句没人接住", stmt},
		{"声明的初值", decl},
		{"先摘出来再写那个位置", assign},
		{"读出来的接收者", recv},
	} {
		per := heapSlope(t, one.tmpl)
		t.Logf("%-16s 每轮 %8.1f 字节", one.name, per)
		if per > 2 {
			t.Errorf("%s：每轮还留 %g 字节，中间那一步没登记上", one.name, per)
		}
	}
}

// TestUnboxOfABorrowKeepsTheBox checks that boxing and unboxing along a read keeps the same borrow,
// leaving the box and the container slot untouched. Reading the value twice from the same box must return the same value, and the container stays full afterwards.
func TestUnboxOfABorrowKeepsTheBox(t *testing.T) {
	got, code := run(t, `class Circle {
    r:float
}
let box:list<object> = [new Circle(r: 2.0) as object, new Circle(r: 3.0) as object]
console.print((box[0] as Circle).r, (box[0] as Circle).r, length(box))
for (one:object in box) {
    console.print((one as Circle).r, (one as Circle).r, one is Circle)
}
console.print(length(box), box[1] is Circle)
`)
	const want = "2.0 2.0 2\n2.0 2.0 true\n3.0 3.0 true\n2 true\n"
	if got != want || code != 0 {
		t.Fatalf("顺着拆盒子跑坏了：码 %d\n got %q\nwant %q", code, got, want)
	}

	const circleMethod = `class Circle {
    r:float

    method kind():int {
        return 1
    }
}
let total:int = 0
for (i:int from 0 until @N@) {
    let box:list<object> = [new Circle(r: 2.0) as object]
    for (one:object in box) {
        total = total + (one as Circle).kind()
    }
}
console.print(total)
`
	// `kind()` just carries a read number back so the optimizer cannot remove the whole chain because nothing prints it
	if got, code := run(t, strings.ReplaceAll(circleMethod, "@N@", "3")); got != "3\n" || code != 0 {
		t.Fatalf("拆出来调方法那一段跑坏了：码 %d got %q", code, got)
	}
	per := heapSlope(t, circleMethod)
	t.Logf("%-16s 每轮 %8.1f 字节", "顺着拆盒子借用", per)
	if per > 2 {
		t.Errorf("顺着拆盒子：每轮还留 %g 字节，借来的那一份被当成接手了", per)
	}
}
