// Copyright 2026 Feng Tao (Nate)
//
// SPDX-License-Identifier: Apache-2.0
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

// Package debug keeps the debugger's own books: which checkpoints carry breakpoints, how
// far a step should go, and which frame is in hand when the program stops. It only knows
// checkpoint numbers and addresses and never touches the protocol - that lives on the cmd/nf
// side.
package debug

import (
	"neflang.org/nf/internal/codegen"
	"neflang.org/nf/internal/runtime"
)

// Action is "what to do once this checkpoint is hit".
type Action int

const (
	Run  Action = iota // do not stop, keep running
	Stop               // stop and ask the editor
)

type stepMode int

const (
	stepNone stepMode = iota
	stepOver
	stepInto
	stepOut
)

// Session is the books of one debugged program. Sites is the checkpoint table returned by
// the emit step, numbered uniquely across the whole program.
type Session struct {
	sites  []codegen.Site
	breaks map[int]bool
	step   stepMode
	// stepDepth and stepFrom are the frame depth and checkpoint at the moment the step command
	// was issued: over waits for "same depth, different number", into waits for "different
	// number", out waits for "shallower depth".
	stepDepth int
	stepFrom  int
	// Last is the checkpoint the program last stopped at; both the editor and breakpoint
	// decisions read it.
	Last  int
	RBP   uintptr
	Depth int
	ID    int // the checkpoint number the program is currently stopped at
	// reason says why this stop happened: the editor shows different icons for a breakpoint
	// stop and a step stop.
	reason string
	// throwOn carries whether breakOnThrow is on the editor side: only when it is on does the
	// program stop on a throw nobody catches. The question is asked on the two runtime throw
	// paths (@throw and @rethrow), which return to this host, and the stop decision is made
	// here.
	throwOn bool
	// thrown and throwTop say the current stop is a throw: that trap is not in the checkpoint
	// table (the table holds only statement-boundary checkpoints), so the host looks up the
	// position and hands it in, and Site() reports that position.
	thrown   bool
	throwTop codegen.Site
	// pause is the "the editor pressed pause" flag. While running, every statement also asks the
	// host once, so once the flag is set the next checkpoint stops; it is cleared after one stop,
	// otherwise pressing continue would stop at every statement.
	pause bool
}

func New(sites []codegen.Site) *Session {
	return &Session{sites: sites, breaks: map[int]bool{}, stepFrom: -1}
}

// SetBreakpoints translates "these lines of this file" into checkpoint numbers: one line
// may match several (two statements on one line, or one statement lowered into several
// checkpoints), and all of them get pinned. It returns the lines that were genuinely pinned so
// the editor can draw a solid dot. A line that cannot be pinned (no statement there - a blank
// line or a lone closing brace) is reported as unpinned too, so it never looks pinned.
func (s *Session) SetBreakpoints(file string, lines []int) []int {
	s.dropFile(file)
	pinned := map[int]bool{}
	for _, line := range lines {
		for _, at := range s.sites {
			if at.File == file && at.Line == line {
				s.breaks[at.ID] = true
				pinned[line] = true
			}
		}
	}
	var out []int
	for _, line := range lines {
		if pinned[line] {
			out = append(out, line)
		}
	}
	return out
}

func (s *Session) dropFile(file string) {
	for _, at := range s.sites {
		if at.File == file {
			delete(s.breaks, at.ID)
		}
	}
}

// OnHit is the question every checkpoint asks: stop or go. depth is computed by the host
// and passed in (it has to read memory).
func (s *Session) OnHit(id int, rbp uintptr, depth int) Action {
	if s.breaks[id] {
		s.halt(id, rbp, depth, "breakpoint", stepNone)
		return Stop
	}
	if s.pause {
		s.halt(id, rbp, depth, "pause", stepNone)
		return Stop
	}
	switch s.step {
	case stepOver:
		// Same depth **or shallower**: stopping on a `return` and pressing step again would
		// return the function to the level above; recognising only the same depth would wait
		// forever (observed: the program ran to the end and the debugger never stopped).
		if id != s.stepFrom && depth <= s.stepDepth {
			s.halt(id, rbp, depth, "step", stepNone)
			return Stop
		}
	case stepInto:
		if id != s.stepFrom {
			s.halt(id, rbp, depth, "step", stepNone)
			return Stop
		}
	case stepOut:
		if depth < s.stepDepth {
			s.halt(id, rbp, depth, "step", stepNone)
			return Stop
		}
	}
	return Run
}

func (s *Session) halt(id int, rbp uintptr, depth int, reason string, after stepMode) {
	s.Last, s.RBP, s.Depth, s.ID, s.reason = id, rbp, depth, id, reason
	s.step = after
	s.thrown = false
	s.pause = false // clear the pause flag after one stop, otherwise pressing continue would stop at every statement
}

// ThrowID is the number that asks "the throw happened here", the same one the runtime's
// @throw puts in (it is defined in internal/runtime and both sides take it from there).
const ThrowID = runtime.DbgThrowID

// SetBreakOnThrow records whether the editor asked to stop on a throw. It is settled when
// this run starts and never changes midway: the switch lives in launch.json, so changing it
// means starting the debug session again.
func (s *Session) SetBreakOnThrow(on bool) { s.throwOn = on }

// BreakOnThrow hands back the switch as it now stands; both the tests and the question
// "why did this run not stop" read it.
func (s *Session) BreakOnThrow() bool { return s.throwOn }

// OnThrow is the question the throw asks: stop or go. top is the checkpoint the host found
// from that return address in the code (the throwing statement), rbp is that frame's base and
// depth is its frame number. One condition stops it: the switch is on. The runtime has already
// skipped the throws somebody catches - those never even ask - so everything reaching here is
// caught by nobody.
func (s *Session) OnThrow(top codegen.Site, rbp uintptr, depth int) Action {
	if !s.throwOn {
		return Run
	}
	s.halt(ThrowID, rbp, depth, "exception", stepNone)
	s.thrown = true
	s.throwTop = top
	return Stop
}

// Pause raises a flag: stop at the next checkpoint and report the reason as pause. Even
// while running, every statement asks the host, so the flag is seen one statement later.
func (s *Session) Pause() { s.pause = true }

// Reason says what caused this stop: breakpoint or step.
func (s *Session) Reason() string {
	if s.reason == "" {
		return "step"
	}
	return s.reason
}

// Continue means "run, stopping only at breakpoints". It deliberately leaves pause alone:
// that flag is lowered only by an actual stop. Pressing pause and then continue while stopped
// means exactly "show me the next statement", and clearing the flag here would swallow that
// pause.
func (s *Session) Continue() { s.step = stepNone }

// Step issues one step. mode is "over", "in" or "out"; anything unrecognised is handled as
// over.
func (s *Session) Step(mode string) {
	s.stepFrom = s.ID
	s.stepDepth = s.Depth
	switch mode {
	case "in":
		s.step = stepInto
	case "out":
		s.step = stepOut
	default:
		s.step = stepOver
	}
}

// Stopped says whether the program is currently stopped in front of the user.
func (s *Session) Stopped() bool { return s.ID != 0 }

// Site hands out the source position of the checkpoint that is stopped. When the stop
// happened at a throw the table has no such number - the trap is not a checkpoint - so what
// comes back is the one the host looked up and stored.
func (s *Session) Site() (codegen.Site, bool) {
	if s.thrown {
		return s.throwTop, s.throwTop.Line != 0
	}
	for _, at := range s.sites {
		if at.ID == s.ID {
			return at, true
		}
	}
	return codegen.Site{}, false
}

// SitesByLine returns every checkpoint number that falls on a given line; both the tests
// and the "can this line be pinned" question use it.
func (s *Session) SitesByLine(file string, line int) []int {
	var out []int
	for _, at := range s.sites {
		if at.File == file && at.Line == line {
			out = append(out, at.ID)
		}
	}
	return out
}
