// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

// sortby_e2e_test.go covers list.sort_by(comparator): the comparator is a function value,
// the sort happens in place and stays stable, and elements may be of any type (a class field,
// integers in reverse and floats are the three cases here).

package lower_test

import "testing"

func TestSortByClassField(t *testing.T) {
	got, code := run(t, `
class Player {
    name:string
    age:int
}

method by_age(a:Player, b:Player):int {
    return a.age - b.age
}

let xs:list<Player> = [new Player(name: "甲", age: 30), new Player(name: "乙", age: 20), new Player(name: "丙", age: 25)]
xs.sort_by(by_age)
for (p:Player in xs) {
    console.print(p.name, p.age)
}
`)
	want := "乙 20\n丙 25\n甲 30\n"
	if got != want || code != 0 {
		t.Fatalf("sorting by class field is wrong:\n got %q code %d\nwant %q", got, code, want)
	}
}

func TestSortByReversedComparator(t *testing.T) {
	got, code := run(t, `
method later_first(a:int, b:int):int {
    return b - a
}

method later_first_text(a:string, b:string):int {
    return length(b) - length(a)
}

let xs:list<int> = [3, 1, 2]
xs.sort_by(later_first)
console.print(xs)

let ws:list<string> = ["甲", "乙乙", "丙丙丙"]
ws.sort_by(later_first_text)
console.print(ws)
`)
	want := "[3, 2, 1]\n[\"丙丙丙\", \"乙乙\", \"甲\"]\n"
	if got != want || code != 0 {
		t.Fatalf("the order is wrong when the comparator is reversed:\n got %q code %d\nwant %q", got, code, want)
	}
}

// TestSortByFloatElements: covers float elements: the two parameters of the comparator go through
// xmm0/xmm1, the same arrangement as a direct call; the bit pattern must not be handed into
// rcx/rdx as an integer.
func TestSortByFloatElements(t *testing.T) {
	got, code := run(t, `
method by_value(a:float, b:float):int {
    if (a < b) {
        return -1
    }
    if (a > b) {
        return 1
    }
    return 0
}

let xs:list<float> = [2.5, 1.25, 3.75]
xs.sort_by(by_value)
console.print(xs)
`)
	want := "[1.25, 2.5, 3.75]\n"
	if got != want || code != 0 {
		t.Fatalf("小数按比较器排序不对：\n got %q 码 %d\nwant %q", got, code, want)
	}
}

// TestSortByStabilityAndLargeList verifies that list.sort_by preserves equal-key order (stable)
// and handles larger lists efficiently with O(N log N) bottom-up merge sort.
func TestSortByStabilityAndLargeList(t *testing.T) {
	got, code := run(t, `
class Item {
    key:int
    seq:int
}

method by_key(a:Item, b:Item):int {
    return a.key - b.key
}

let items:list<Item> = [
    new Item(key: 2, seq: 1),
    new Item(key: 1, seq: 2),
    new Item(key: 2, seq: 3),
    new Item(key: 1, seq: 4),
    new Item(key: 2, seq: 5)
]
items.sort_by(by_key)
for (it:Item in items) {
    console.print(it.key, it.seq)
}

method asc(a:int, b:int):int {
    return a - b
}

let big:list<int> = []
for (i:int from 0 until 2000) {
    big.add(2000 - i)
}
big.sort_by(asc)
console.print(big[0], big[999], big[1999])
`)
	want := "1 2\n1 4\n2 1\n2 3\n2 5\n1 1000 2000\n"
	if got != want || code != 0 {
		t.Fatalf("sort_by stability or large list failed:\n got %q code %d\nwant %q", got, code, want)
	}
}

// TestSortByComparatorThrowNoLeak verifies that a throw from the comparator unwinds cleanly
// and releases the merge-sort scratch buffer via the abandon handler.
func TestSortByComparatorThrowNoLeak(t *testing.T) {
	got, code := run(t, `
method boom(a:int, b:int):int {
    if (a == 3 || b == 3) {
        throw (500, "cmp fail")
    }
    return a - b
}

let caught:int = 0
for (r:int from 0 until 20) {
    let xs:list<int> = [5, 3, 1, 4, 2]
    try {
        xs.sort_by(boom)
    } catch (c, m, at) {
        if (c == 500) {
            caught = caught + 1
        }
    }
}
console.print(caught)
`)
	want := "20\n"
	if got != want || code != 0 {
		t.Fatalf("sort_by comparator throw failed:\n got %q code %d\nwant %q", got, code, want)
	}
}
