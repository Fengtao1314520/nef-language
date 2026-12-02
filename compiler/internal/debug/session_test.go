// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

// session_test.go pins the "stop or keep going" position judgment: breakpoints, three step modes,
// and a line that cannot be pinned must say it cannot be pinned.
package debug_test

import (
	"testing"

	"neflang.org/nf/internal/codegen"
	"neflang.org/nf/internal/debug"
)

// A fake checkpoint table: t.nf line 2 has two (function body), line 3 has one, line 6 has one;
// line 9 has no statement.
var sites = []codegen.Site{
	{ID: 1, Func: "twice", Offset: 0x10, File: "t.nf", Line: 2, Col: 5},
	{ID: 2, Func: "twice", Offset: 0x40, File: "t.nf", Line: 2, Col: 20},
	{ID: 3, Func: "twice", Offset: 0x70, File: "t.nf", Line: 3, Col: 5},
	{ID: 4, Func: "nef.main", Offset: 0x90, File: "t.nf", Line: 6, Col: 9},
}

func TestBreakpointStopsOnlyOnThatLine(t *testing.T) {
	s := debug.New(sites)
	if got := s.SetBreakpoints("t.nf", []int{3}); len(got) != 1 || got[0] != 3 {
		t.Fatalf("line 3 should be pinnable, got back %v", got)
	}
	if s.OnHit(1, 0x1000, 1) != debug.Run {
		t.Error("line 2 has no breakpoint, should not stop")
	}
	if s.OnHit(3, 0x1000, 1) != debug.Stop {
		t.Error("line 3's breakpoint did not stop")
	}
	if !s.Stopped() {
		t.Error("stopped should say stopped")
	}
	at, ok := s.Site()
	if !ok || at.Line != 3 || at.Func != "twice" {
		t.Errorf("stopped position is wrong: %+v", at)
	}
}

// A line with no statement (blank line, only a closing brace) should not lie to the editor that
// it was pinned.
func TestBreakpointOnALineWithNoStatement(t *testing.T) {
	s := debug.New(sites)
	if got := s.SetBreakpoints("t.nf", []int{9}); len(got) != 0 {
		t.Errorf("line 9 has no statement, should return empty, got %v", got)
	}
	for _, id := range []int{1, 2, 3, 4} {
		if s.OnHit(id, 0x1000, 1) != debug.Run {
			t.Errorf("a line that cannot be pinned turned %d into a breakpoint", id)
		}
	}
}

// The setBreakpoints in the protocol carries "all breakpoints for this file"; switching to a
// different file must not erase this one's; conversely, setting the same file again must clear
// the previous ones.
func TestBreakpointsArePerFile(t *testing.T) {
	s := debug.New(sites)
	s.SetBreakpoints("t.nf", []int{3})
	s.SetBreakpoints("other.nf", []int{7})
	if s.OnHit(3, 0x1000, 1) != debug.Stop {
		t.Error("setting a breakpoint on another file erased t.nf's")
	}
	s.Continue()
	s.SetBreakpoints("t.nf", []int{6})
	if s.OnHit(3, 0x1000, 1) != debug.Run {
		t.Error("re-setting the same file did not clear the previous breakpoint")
	}
	if s.OnHit(4, 0x1000, 1) != debug.Stop {
		t.Error("the newly set one did not take effect")
	}
}

// Two statements on one line: pinning this line should count both as breakpoints.
func TestOneLineCanCarrySeveralSites(t *testing.T) {
	s := debug.New(sites)
	s.SetBreakpoints("t.nf", []int{2})
	if s.OnHit(1, 0x1000, 1) != debug.Stop {
		t.Error("line 2's first did not stop")
	}
	s.Continue()
	if s.OnHit(2, 0x1000, 1) != debug.Stop {
		t.Error("第 2 行第二条没停")
	}
}

func TestStepOverSkipsDeeperFrames(t *testing.T) {
	s := debug.New(sites)
	s.SetBreakpoints("t.nf", []int{3})
	if s.OnHit(3, 0x1000, 1) != debug.Stop {
		t.Fatal("先停在第 3 行那一格，才有 over 这一步可发")
	}
	s.Step("over")
	if s.OnHit(2, 0x1000, 2) != debug.Run {
		t.Error("走进被调函数的帧里不该停（over）")
	}
	if s.OnHit(4, 0x1000, 1) != debug.Stop {
		t.Error("回到同一层、号变了，该停（over）")
	}
}

func TestStepIntoStopsAnywhereNew(t *testing.T) {
	s := debug.New(sites)
	s.SetBreakpoints("t.nf", []int{3})
	s.OnHit(3, 0x1000, 1)
	s.Step("in")
	if s.OnHit(2, 0x1000, 2) != debug.Stop {
		t.Error("into 该在下一格停下来，不管在第几层")
	}
}

func TestStepOutWaitsForAShallowerFrame(t *testing.T) {
	s := debug.New(sites)
	s.SetBreakpoints("t.nf", []int{2})
	if s.OnHit(2, 0x1000, 2) != debug.Stop {
		t.Fatal("先在深一层的断点上停住，才有 out 这一步可发")
	}
	s.Step("out")
	if s.OnHit(3, 0x1000, 2) != debug.Run {
		t.Error("还在同一层里不该停（out）")
	}
	if s.OnHit(4, 0x1000, 1) != debug.Stop {
		t.Error("回到浅一层该停（out）")
	}
}

// Hitting a breakpoint while stepping counts as a stop: over would not stop in a deeper frame, but when a breakpoint says stop, it stops.
func TestBreakpointWinsDuringAStep(t *testing.T) {
	s := debug.New(sites)
	s.SetBreakpoints("t.nf", []int{2})
	s.OnHit(1, 0x1000, 1)
	s.SetBreakpoints("t.nf", []int{3})
	s.Step("over")
	if s.OnHit(3, 0x1000, 2) != debug.Stop {
		t.Fatal("断点该赢：over 在深一层不会停，这一条要停")
	}
	if at, _ := s.Site(); at.Line != 3 {
		t.Errorf("停的位置不对：%+v", at)
	}
}

// Stop at the callee's return, then step again: the function returns, the depth decreases by one, and the stop belongs in the caller.
// Checking only "same depth" would never see this, and the program would run to completion (the end-to-end test is red for exactly that reason).
func TestStepOverFromAReturnStopsInCaller(t *testing.T) {
	s := debug.New(sites)
	s.SetBreakpoints("t.nf", []int{3})
	if s.OnHit(3, 0x1000, 2) != debug.Stop {
		t.Fatal("先停在被调函数第 3 行的断点上")
	}
	s.Step("over")
	if s.OnHit(4, 0x1000, 1) != debug.Stop {
		t.Error("返回到上一层之后该停（over）")
	}
}

// Pause: after the editor presses pause, the next checkpoint stops with reason pause.
// This works because every statement checks back with the host during execution, though normally the answer is "go".
func TestPauseStopsAtTheNextStatement(t *testing.T) {
	s := debug.New(sites)
	s.Continue()
	s.Pause()
	if s.OnHit(1, 0x1000, 1) != debug.Stop {
		t.Fatal("按了暂停，下一条检查点该停")
	}
	if s.Reason() != "pause" {
		t.Errorf("停下来的理由该是 pause，得到 %q", s.Reason())
	}
	// After one stop the flag must be cleared: resuming should run to completion rather than stopping at every statement.
	s.Continue()
	if s.OnHit(2, 0x1000, 1) != debug.Run {
		t.Error("暂停的牌子没放下")
	}
}

func TestSitesByLine(t *testing.T) {
	s := debug.New(sites)
	got := s.SitesByLine("t.nf", 2)
	if len(got) != 2 || got[0] != 1 || got[1] != 2 {
		t.Errorf("第 2 行该有 1、2 两条，得到 %v", got)
	}
	if len(s.SitesByLine("t.nf", 99)) != 0 {
		t.Error("没有的那一行不该查出东西")
	}
}
