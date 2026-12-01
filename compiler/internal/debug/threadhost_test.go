// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

// threadhost_test.go records one measurement taken before rule 119 starts. It changes no
// behaviour: it pins "what the host looks like today" so that segment 7's "follow the main
// thread only" has something to land on.
package debug_test

import (
	"encoding/json"
	"testing"

	"neflang.org/nf/internal/debug"
)

// TestSecondHitOverwritesTheOnlyStopRecord pins this: one hit records one scene, the next
// hit overwrites it. The wire between host and child carries no thread id - Message has no such
// field and OnHit takes a checkpoint number, a frame base and a depth - so "which thread
// stopped" never arrives today; on the editor side dap always reports thread id 1, one thread in
// the list and allThreadsStopped true. With a second thread running, two hits overwrite each
// other: the position and the variables the editor shows are whichever came last.
func TestSecondHitOverwritesTheOnlyStopRecord(t *testing.T) {
	s := debug.New(sites)
	if got := s.SetBreakpoints("t.nf", []int{2}); len(got) != 1 {
		t.Fatalf("line 2 should be pinnable, got back %v", got)
	}
	if s.OnHit(1, 0x1000, 1) != debug.Stop {
		t.Fatal("line 2's breakpoint did not stop")
	}
	firstLast, firstRBP, firstDepth := s.Last, s.RBP, s.Depth
	s.Continue()
	if s.OnHit(2, 0x2000, 4) != debug.Stop {
		t.Fatal("the second checkpoint on the same breakpoint should also stop")
	}
	if s.Last == firstLast || s.RBP != uintptr(0x2000) || s.Depth != 4 {
		t.Fatalf("second hit did not overwrite the scene: Last=%d RBP=%x Depth=%d (previous RBP=%x Depth=%d)",
			s.Last, s.RBP, s.Depth, firstRBP, firstDepth)
	}
	if at, ok := s.Site(); !ok || at.ID != 2 {
		t.Fatalf("asking where it stopped now, the answer can only be the later one: %+v ok=%v", at, ok)
	}
}

// TestWireMessageHasNoThreadField pins the other half of the measurement: a message on that
// wire has no thread number. Even if the child wrote a thread, the message read back would not
// carry it - the field table has no such entry.
func TestWireMessageHasNoThreadField(t *testing.T) {
	var m debug.Message
	if err := json.Unmarshal([]byte(`{"event":"stopped","reason":"breakpoint","thread":7,"threadId":7}`), &m); err != nil {
		t.Fatalf("this message should be readable: %v", err)
	}
	if m.Event != "stopped" || m.Reason != "breakpoint" {
		t.Fatalf("existing fields were read wrong: %+v", m)
	}
	b, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	var raw map[string]any
	if err := json.Unmarshal(b, &raw); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"thread", "threadId", "thread_id"} {
		if _, ok := raw[key]; ok {
			t.Fatalf("the reply should not have a thread number entry (%s): %s", key, b)
		}
	}
}
