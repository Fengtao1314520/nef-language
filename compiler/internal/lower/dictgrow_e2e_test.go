// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

// dictgrow_e2e_test.go covers a class of fixed crashes, shaped as "heap-computed text keys +
// dict growth".
//
// The root cause is not in dict: @alloc takes a block from the free list looking only at the size
// class, not the block's own size, and size classes are divided by powers-of-2 upper bounds - so
// it handed the 128-byte-data block to this 192-byte request (the bucket array is exactly 8 slots
// × 24), and the trailing 64 bytes wrote into the neighboring block. When rehashing and moving
// buckets, it read a position in that block with state=1 and key=106, and @hash dereferenced 106
// as a pointer → segfault.
// Static literals as keys do not reach this path: those blocks have all-zero headers, and neither
// @free nor @alloc touches them.

package lower_test

import (
	"os"
	"testing"

	"neflang.org/nf/internal/exetest"
)

// TestDictGrowHeapTextKeys is that minimal reproduction: 20 distinct keys, none repeated, each
// computed on the spot (the earlier "20 keys normal" control ran with static literals, which is
// not valid evidence).
func TestDictGrowHeapTextKeys(t *testing.T) {
	got, code := run(t, `
let words:list<string> = "a b c d e f g h i j k l m n o p q r s t".split(" ")
let by:dict<string, int> = {}
for (w:string in words) {
    let k:string = w.slice(0, length(w))
    by.set(take k, 1)
}
console.print(length(by))
`)
	if got != "20\n" || code != 0 {
		t.Fatalf("growing to a second bucket array got %q code %d, want 20 code 0", got, code)
	}
}

// TestDictGrowCounts covers the duplicate-hit branch: after the same key hits, only the value
// changes, the key position is not swapped.
// total means "count each word again by its occurrence count", i.e. the sum of squares of each
// key's count (3²×6 + 2²).
func TestDictGrowCounts(t *testing.T) {
	got, code := run(t, `
let words:list<string> = "a b c d e f g a b c d e f g a b c d e f".split(" ")
let by:dict<string, int> = {}
for (w:string in words) {
    let k:string = w.slice(0, length(w))
    if (by.contains(k)) {
        by[k] = by[k] + 1
    } else {
        by.set(take k, 1)
    }
}
let total:int = 0
for (w:string in words) {
    total = total + by[w]
}
console.print(length(by), total)
`)
	if got != "7 58\n" || code != 0 {
		t.Fatalf("counting word frequencies got %q code %d, want 7 58 code 0", got, code)
	}
}

// TestDictGrowManyTimes grows all the way to 256 slots: passing through six rehashes in between,
// every slot must be retrievable.
func TestDictGrowManyTimes(t *testing.T) {
	got, code := run(t, `
let by:dict<string, int> = {}
let i:int = 0
while (i < 200) {
    let k:string = "k" + number.to_string(i)
    let v:int = i
    by.set(take k, take v)
    i = i + 1
}
let sum:int = 0
let j:int = 0
while (j < 200) {
    sum = sum + by["k" + number.to_string(j)]
    j = j + 1
}
console.print(length(by), sum, by.contains("k199"), by.contains("k200"))
`)
	if got != "200 19900 true false\n" || code != 0 {
		t.Fatalf("after growing to 256 cells, does not match: got %q code %d", got, code)
	}
}

// TestHashsetGrowHeapText covers the same path in hashset form (all three containers share one table).
func TestHashsetGrowHeapText(t *testing.T) {
	got, code := run(t, `
let words:list<string> = "红 橙 黄 绿 青 蓝 紫 红 橙 黄 绿 青 蓝 紫 白 黑".split(" ")
let seen:hashset<string> = {}
for (w:string in words) {
    let k:string = w.slice(0, length(w))
    seen.add(take k)
}
console.print(length(seen), seen.contains("紫"), seen.contains("灰"))
`)
	if got != "9 true false\n" || code != 0 {
		t.Fatalf("hashset 搬家后对不上：得到 %q 码 %d", got, code)
	}
}

// TestDictIndexStoreKeyOwnership pins `d[key] = value` when the key is text computed on the
// spot: the position takes it and the name is voided there and then. Only the value side used to
// be recorded, so the name stayed a registered holder and its scope-end teardown dismantled the
// block a bucket was using - two rounds over the same keys grew an extra record each time and a
// lookup by content could never find it.
// TestDictIndexStoreKeyOwnership pins `d[key] = value` when the key is text computed on the
// spot: the position takes it and the name is voided there and then. Only the value side used to
// be recorded, so the name stayed a registered holder and its scope-end teardown dismantled the
// block a bucket was using - two rounds over the same keys grew an extra record each time and a
// lookup by content could never find it.
func TestDictIndexStoreKeyOwnership(t *testing.T) {
	got, code := run(t, `
let by:dict<string, int> = {}
for (i:int from 0 until 5) {
    let k:string = "key" + number.to_string(i)
    by[k] = 1
}
for (i:int from 0 until 5) {
    let k:string = "key" + number.to_string(i)
    by[k] = 2
}
let names:list<string> = by.keys()
names.sort()
for (n:string in names) {
    console.print(n, by[n])
}
console.print(length(by), by.contains("key0"), by.get("key4", -1))
`)
	if got != "key0 2\nkey1 2\nkey2 2\nkey3 2\nkey4 2\n5 true 2\n" || code != 0 {
		t.Fatalf("索引赋值写新键之后键坏了：得到 %q 码 %d", got, code)
	}
}

// TestSampleWordFreq compiles the whole wordfreq.nf sample into a real executable and runs it, with expected output pinned from an actual run.
func TestSampleWordFreq(t *testing.T) {
	const path = "../../../samples/wordfreq.nf"
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("读样例失败：%v", err)
	}
	r := exetest.Run(t, buildAt(t, path, string(raw)), "wordfreq.exe")
	want := "words  14  distinct  10  highest count  4\n" +
		"top  the   4\nthe 4\nquick 1\nbrown 1\nfox 2\njumps 1\nover 1\nlazy 1\ndog 1\nand 1\nhound 1\n"
	if r.Stdout != want || r.Code != 0 {
		t.Fatalf("wordfreq.nf跑出来是 %q 码 %d，要 %q 码 0", r.Stdout, r.Code, want)
	}
}
