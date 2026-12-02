// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

// heap_stress_test.go pins the bottom-line account of "each block only manages its own segment".
//
// What this test covers: dict growing a second bucket array once caused a crash that could not be
// read out of three segments of assembly - `@alloc` when taking a block from the free list only
// looks at the tier, not the size recorded in the block's own header, and tiers are divided by
// powers-of-2 upper bounds; the same tier holds blocks smaller than this one (data 128 and data
// 192 are both in the upper-bound-256 tier), so the 128 block was handed to the bucket array
// needing 192, and the trailing 64 bytes were written onto the neighboring block. **No output
// segment changed at all**, until rehashing went to read that out-of-bounds-written position and
// segfaulted.
//
// So this test does not ask "is what is printed correct", it asks only one thing: **have each
// block's own bytes been touched**.
// The approach is random sizes (specifically picking those that can form a size pair in the same
// tier) repeatedly requesting blocks, writing a marker belonging only to itself across the whole
// block, randomly returning a batch, requesting again, then verifying from scratch all blocks
// still in hand.
//
// The random is a fixed seed: the same file generates the same instruction sequence on any
// machine, so failures can be reproduced.
//
// Reverse-verified: removing the "if too small, hang back at the tier head" check in `alloc` of
// `internal/runtime/runtime.go` (changing `a.Jcc(x64.AE, fit)` to `a.Jmp(fit)`), this test fails
// immediately, reporting the mismatched word count.

package runtime_test

import (
	"fmt"
	"math/rand"
	"strings"
	"testing"

	"neflang.org/nf/internal/x64"
)

// Each pair of **same-tier** sizes in stressSizes is carefully chosen: the block returned to the
// list will sit exactly under the next one.
//
// The low segment (total size ≤512) is **one tier, one size**, there is no "same tier, two large
// one small" in it; that shape can only be made in the high segment - so the paired groups are all
// above 512 (600/1000 both in upper-bound 1024, 1100/1900 both in 2048, 2100/3000 and 3500/4000
// both in 4096).
// The low-segment numbers are kept as-is, testing the exact tier itself (16 and 24 each in their
// own tier, not occupying each other) and the zero-clear rule for splitting blocks.
var stressSizes = []int64{8, 16, 24, 60, 100, 128, 192, 264, 384, 500, 600, 1000, 1100, 1900, 2100, 3000, 3500, 4000}

// The 30th cell in the frame counts "mismatched words", the 31st cell counts "verified words"
// (24 cells for in-hand blocks, leaving a few cells of margin).
const (
	slotLive  = 24 // in-hand blocks occupy at most the twenty-four cells 0..23
	slotCheck = 30
	slotBad   = 31
)

func TestHeapStressOverwrite(t *testing.T) {
	rnd := rand.New(rand.NewSource(20261003))
	d := newDrv(t)
	// Zero the two counters first (written in frame slots; afterwards each block retrieves its own
	// address by number)
	d.a.MovImm(x64.RAX, 0)
	d.a.MovStore(x64.RBP, int32(-8*(slotCheck+1)), x64.RAX)
	d.a.MovStore(x64.RBP, int32(-8*(slotBad+1)), x64.RAX)

	type hold struct {
		id    int // global number, the marker is computed from it; two blocks cannot collide into the same content
		words int // how many words this block verifies
	}
	var inHand = make([]*hold, slotLive) // the index is the frame slot number; nil means that position is empty
	blocks := 0

	pattern := func(h *hold, j int) int64 {
		return int64(uint64(h.id)*0x10000 + uint64(j))
	}

	// fill writes a marker belonging only to this block across the whole block: each cell is
	// "block number × 65536 + which cell".
	fill := func(slot int, h *hold) {
		d.a.MovLoad(x64.RSI, x64.RBP, int32(-8*(slot+1)))
		for j := 0; j < h.words; j++ {
			d.a.MovImm(x64.RAX, pattern(h, j))
			d.a.MovStore(x64.RSI, int32(8*j), x64.RAX)
		}
	}

	// check reads this block again; if it does not match, adds one entry to the slotBad position.
	check := func(slot int, h *hold) {
		d.a.MovLoad(x64.RSI, x64.RBP, int32(-8*(slot+1)))
		for j := 0; j < h.words; j++ {
			d.a.MovLoad(x64.RAX, x64.RSI, int32(8*j))
			d.a.MovImm(x64.RDX, pattern(h, j))
			d.a.Cmp(x64.RAX, x64.RDX)
			good := d.label()
			d.a.Jcc(x64.E, good)
			d.a.MovLoad(x64.RCX, x64.RBP, int32(-8*(slotBad+1)))
			d.a.AddImm(x64.RCX, 1)
			d.a.MovStore(x64.RBP, int32(-8*(slotBad+1)), x64.RCX)
			d.a.Mark(good)
			d.a.MovLoad(x64.RCX, x64.RBP, int32(-8*(slotCheck+1)))
			d.a.AddImm(x64.RCX, 1)
			d.a.MovStore(x64.RBP, int32(-8*(slotCheck+1)), x64.RCX)
		}
	}

	// grab allocates a fresh block and fills it with a marker; if no free slot is available it reuses the same slot (the old block was already returned).
	grab := func() {
		size := stressSizes[rnd.Intn(len(stressSizes))]
		h := &hold{id: blocks, words: int(size / 8)}
		if h.words == 0 {
			h.words = 1
		}
		blocks++
		slot := -1
		for i := 0; i < slotLive; i++ {
			if inHand[i] == nil {
				slot = i
				break
			}
		}
		if slot < 0 {
			t.Fatalf("帧槽不够用了：%d 块在手", slotLive)
		}
		d.alloc(size, int64(0x5000+blocks))
		d.save(slot)
		inHand[slot] = h
		fill(slot, h)
	}

	const waves = 5
	checked := 0
	for w := 0; w < waves; w++ {
		// One round: first top up the slots still held.
		for free := 0; free < slotLive; free++ {
			if inHand[free] == nil {
				grab()
			}
		}
		// Then verify every held block again from the start (an out-of-bounds write into another block shows up here).
		for i, h := range inHand {
			if h != nil {
				check(i, h)
				checked += h.words
			}
		}
		// Return 30-40 percent at random, putting blocks back on the free list so the next round has smaller-than-bin material.
		for i, h := range inHand {
			if h != nil && rnd.Intn(100) < 35 {
				d.free(i)
				inHand[i] = nil
				_ = h
			}
		}
	}

	// Final full verification, then print the number of words checked and the number of mismatches.
	for i, h := range inHand {
		if h != nil {
			check(i, h)
			checked += h.words
		}
	}
	d.a.MovLoad(x64.RCX, x64.RBP, int32(-8*(slotCheck+1)))
	d.call("@put_int")
	d.space()
	d.a.MovLoad(x64.RCX, x64.RBP, int32(-8*(slotBad+1)))
	d.call("@put_int")
	d.nl()

	got, code := run(t, d.finish(t, 0))
	want := fmt.Sprintf("%d 0\n", checked)
	if got != want || code != 0 {
		t.Fatalf("堆上的块互相覆盖了：\n got %q 码 %d\nwant %q", got, code, want)
	}
	// Keep a visible measurement of how many words this run checked; rerun to confirm it after changing the test.
	t.Logf("这一趟验了 %d 个字，对不上 0（块 %d 笔）", checked, blocks)
	// Prove the test is not a no-op: the number of checked words must be large enough.
	if checked < 3000 {
		t.Fatalf("这一趟只验了 %d 个字，量不够", checked)
	}
	if !strings.HasSuffix(got, " 0\n") {
		t.Fatalf("对不上的笔数不是 0：%q", got)
	}
}
