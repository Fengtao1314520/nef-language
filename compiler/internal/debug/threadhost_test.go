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

// TestWireMessageCarriesThreadField verifies that debug.Message round-trips the threadId,
// allThreads, and threads fields required for multi-thread debugging.
func TestWireMessageCarriesThreadField(t *testing.T) {
	var m debug.Message
	if err := json.Unmarshal([]byte(`{"event":"stopped","reason":"breakpoint","threadId":7,"allThreads":false}`), &m); err != nil {
		t.Fatalf("message should decode: %v", err)
	}
	if m.Event != "stopped" || m.Reason != "breakpoint" || m.ThreadID != 7 || m.AllThreads {
		t.Fatalf("unexpected decoded message: %+v", m)
	}
	b, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	var raw map[string]any
	if err := json.Unmarshal(b, &raw); err != nil {
		t.Fatal(err)
	}
	if got, ok := raw["threadId"].(float64); !ok || int(got) != 7 {
		t.Fatalf("expected threadId=7 in encoded JSON, got %s", b)
	}
}

func TestSessionMultiThreadIndependentStopAndStep(t *testing.T) {
	s := debug.New(sites)
	s.RegisterMain(1001)
	th2, created := s.EnsureThread(2002)
	if !created || th2.ID != 2 {
		t.Fatalf("expected worker thread ID 2, got %+v created=%v", th2, created)
	}
	if got := s.SetBreakpoints("t.nf", []int{2, 3}); len(got) != 2 {
		t.Fatalf("expected 2 breakpoints, got %v", got)
	}
	if s.OnHitThread(1, 1, 0x1000, 1) != debug.Stop {
		t.Fatal("thread 1 should stop at site 1")
	}
	if s.OnHitThread(2, 3, 0x2000, 2) != debug.Stop {
		t.Fatal("thread 2 should stop at site 3")
	}
	threads := s.Threads()
	if len(threads) != 2 || threads[0].ID != 1 || threads[1].ID != 2 {
		t.Fatalf("expected threads [1, 2], got %+v", threads)
	}
	s1, ok1 := s.SiteOf(1)
	s2, ok2 := s.SiteOf(2)
	if !ok1 || s1.ID != 1 || !ok2 || s2.ID != 3 {
		t.Fatalf("thread sites collided: s1=%+v(%v) s2=%+v(%v)", s1, ok1, s2, ok2)
	}
	if !s.StepThread(2, "over") {
		t.Fatal("StepThread(2) should return true")
	}
	st1, _ := s.ThreadState(1)
	st2, _ := s.ThreadState(2)
	if !st1.Stopped || st2.Stopped {
		t.Fatalf("stepping thread 2 must leave thread 1 stopped: st1.Stopped=%v st2.Stopped=%v", st1.Stopped, st2.Stopped)
	}
	// Stop thread 2 again, then ContinueThread(0, true) must resume both.
	if s.OnHitThread(2, 3, 0x2000, 2) != debug.Stop {
		t.Fatal("thread 2 should stop again at site 3")
	}
	resumed := s.ContinueThread(0, true)
	if len(resumed) != 2 || resumed[0] != 1 || resumed[1] != 2 {
		t.Fatalf("ContinueThread(0, true) expected [1, 2], got %v", resumed)
	}
}

func TestSessionThreadUnregisterAndOSTIDReuse(t *testing.T) {
	s := debug.New(sites)
	s.RegisterMain(100)
	th2, _ := s.EnsureThread(200)
	s.UnregisterThread(th2.ID, 200)
	if threads := s.Threads(); len(threads) != 1 || threads[0].ID != 1 {
		t.Fatalf("expected only main thread after unregister, got %+v", threads)
	}
	// OS reuses TID 200 for a brand-new thread: must receive monotonic logical ID 3.
	th3, created := s.EnsureThread(200)
	if !created || th3.ID != 3 {
		t.Fatalf("expected logical ID 3 on reused OS TID, got %+v created=%v", th3, created)
	}
}

func TestSessionDuplicateContinueNoDoubleRelease(t *testing.T) {
	s := debug.New(sites)
	s.RegisterMain(100)
	s.SetBreakpoints("t.nf", []int{2})
	if s.OnHitThread(1, 1, 0x1000, 1) != debug.Stop {
		t.Fatal("expected stop")
	}
	first := s.ContinueThread(1, false)
	if len(first) != 1 || first[0] != 1 {
		t.Fatalf("first continue expected [1], got %v", first)
	}
	second := s.ContinueThread(1, false)
	if len(second) != 0 {
		t.Fatalf("duplicate continue must return empty slice, got %v", second)
	}
}
