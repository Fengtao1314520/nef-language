// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

// throw_test.go pins the breakOnThrow judgement: with the switch off a throw does not
// stop, with it on it does; the stop reports its reason as exception and its position is the
// throwing statement itself; a later breakpoint stop replaces that position rather than
// keeping the one belonging to the previous reason.

package debug_test

import (
	"testing"

	"neflang.org/nf/internal/codegen"
	"neflang.org/nf/internal/debug"
)

func TestThrowStopNeedsTheSwitch(t *testing.T) {
	s := debug.New(sites)
	top := codegen.Site{ID: 2, Func: "twice", Offset: 0x40, File: "t.nf", Line: 2, Col: 20}
	if s.OnThrow(top, 0x1000, 1) != debug.Run {
		t.Fatal("switch is off, the throw step should not stop")
	}
	if s.Stopped() {
		t.Error("did not stop, should not say stopped")
	}

	s.SetBreakOnThrow(true)
	if !s.BreakOnThrow() {
		t.Fatal("switch is on, should be recognizable")
	}
	if s.OnThrow(top, 0x1000, 2) != debug.Stop {
		t.Fatal("switch is on, an uncaught throw should stop")
	}
	if s.Reason() != "exception" {
		t.Errorf("stop reason should be exception, got %q", s.Reason())
	}
	if at, ok := s.Site(); !ok || at.Line != 2 || at.Func != "twice" {
		t.Errorf("stop position should be the throwing statement itself: %+v (found %v)", at, ok)
	}

	// A different stop mode: later in the same session, stopping on a breakpoint, the position
	// should follow - that position belongs to that breakpoint.
	if got := s.SetBreakpoints("t.nf", []int{3}); len(got) != 1 {
		t.Fatalf("line 3 should be pinnable, got back %v", got)
	}
	s.OnHit(3, 0x2000, 1)
	if at, _ := s.Site(); at.Line != 3 || at.Func != "twice" {
		t.Errorf("after stopping on a breakpoint, position should change to line 3, got %+v", at)
	}
	if s.Reason() != "breakpoint" {
		t.Errorf("reason should also change to breakpoint, got %q", s.Reason())
	}
}

// After a throw stop, pressing continue: each subsequent checkpoint is asked as usual, should
// not keep the "throw" thing around.
// This pins that both reason and position are replaced by the next halt, and that stepping still
// works normally after a throw stop.
func TestThrowStopDoesNotStickAfterwards(t *testing.T) {
	s := debug.New(sites)
	s.SetBreakOnThrow(true)
	top := codegen.Site{ID: 2, Func: "twice", Offset: 0x40, File: "t.nf", Line: 2, Col: 20}
	if s.OnThrow(top, 0x1000, 2) != debug.Stop {
		t.Fatal("first throw should stop")
	}
	s.Continue()
	s.Step("over")
	// After stepping, stop on the next statement (id should change, depth should be same or
	// shallower): no breakpoint on that path, reason should be step.
	if s.OnHit(4, 0x1000, 1) != debug.Stop {
		t.Fatal("pressing next should stop on the next checkpoint")
	}
	if at, _ := s.Site(); at.ID != 4 || at.Line != 6 {
		t.Errorf("position should change to line 6's checkpoint, got %+v", at)
	}
	if s.Reason() != "step" {
		t.Errorf("reason should be step, got %q", s.Reason())
	}
}
