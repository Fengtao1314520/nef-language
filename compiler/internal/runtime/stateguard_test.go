// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

// This file tests from inside the package: the cell list and the static data are both
// unexported.

package runtime

import "testing"

// TestStateCellsAreNotStatic pins that the two halves do not overlap: a name in the list
// must not also be a static cell, and every size must be positive.
//
// The three helpers pick a route by name: in the list means this thread's block, otherwise the
// static segment. With a name in both, the code reads the block while the emit step backfills
// the static position - both compile, both print something, and only a second thread shows the
// split. A name in neither cannot hide: the backfill step names it on the spot (internal/pe).
func TestStateCellsAreNotStatic(t *testing.T) {
	_, at := dataBytes()
	for _, c := range stateCells {
		if _, dup := at[c.name]; dup {
			t.Errorf("%s is in both: the static position is still there, and the block has another copy at %d", c.name, stateBlock.at[c.name])
		}
		if c.size <= 0 {
			t.Errorf("the size of %s is not positive: %d", c.name, c.size)
		}
	}
}

// TestStateBlockBytes pins how large the block adds up to. Every thread asks for this block
// as it starts, so its size is part of what a thread costs, and every cell in the list counts
// here. A changed number means someone added to each thread's share, and the document about the
// memory layout has to move with it. Segment 5 added three cells - the default handler's landing
// point, the release re-entry mark and this thread's own error number - taking 252,200 to 252,224;
// the same day added selfEntry, the cell the exhausted-stack path reads to tell which thread it is
// on, taking 252,224 to 252,232. On 2026-11-10 the HTTP group added two more, taking 252,232 to
// 252,248: the byte cap on the response body, written where the request is opened and read where
// the body is read, and the sentence this layer raises itself, which needs a cell because closing
// handles clobbers the registers. On 2026-11-12 HTTP added httpDeflate, whether the response is
// deflate-compressed, written where the body read starts by querying Content-Encoding and read at
// the end to decide whether to unpack it itself, taking 252,248 to 252,256. On 2026-11-12 the
// borrow table added two cells - the count and 64 slots of handles handed out as borrows -
// taking 252,256 to 252,776. Adding the 8-byte atomic reference-count slot to the
// string header grows the three per-thread string buffers by 8 bytes each, taking
// 252,784 to 252,808. The fixed-capacity fix replaces the five large file buffers and the
// inline 64-slot borrow table with pointer cells backed by VirtualAlloc blocks that grow on
// demand, taking the block down to 79,696 bytes. One more pointer cell reserves a fixed
// emergency stack for @die_stack, taking it to 79,704 bytes. The synchronous process.run tier adds
// one wide-directory pointer cell and two 96-byte reader blocks, taking it to 79,904 bytes.
// Chunked console input adds one counter for the bytes already read but not yet returned by
// @read_line, taking it to 79,912 bytes.
func TestStateBlockBytes(t *testing.T) {
	const want = 79912
	if got := StateBytes(); got != want {
		t.Errorf("each thread's state block is now %d bytes, previously pinned at %d", got, want)
	}
}
