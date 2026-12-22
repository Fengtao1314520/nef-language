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
	"fmt"
	"sort"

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

// ThreadInfo is the wire-visible summary of one live thread.
type ThreadInfo struct {
	ID   int    `json:"id"`
	Name string `json:"name"`
}

// ThreadState holds the independent stop, step, and stack base state of one live thread.
type ThreadState struct {
	ID        int
	OSTID     uint32
	Name      string
	Stopped   bool
	Reason    string
	Last      int
	SiteID    int
	RBP       uintptr
	Depth     int
	Thrown    bool
	ThrowTop  codegen.Site
	Step      stepMode
	StepDepth int
	StepFrom  int
	Pause     bool
}

// Session is the books of one debugged program. Sites is the checkpoint table returned by
// the emit step, numbered uniquely across the whole program.
type Session struct {
	sites       []codegen.Site
	breaks      map[int]bool
	throwOn     bool
	globalPause bool

	threads   map[int]*ThreadState // logical threadID -> state
	byOSTID   map[uint32]int       // Windows OS TID -> logical threadID
	nextTID   int                  // starts at 2 (1 is reserved for main)
	activeTID int                  // most recently stopped threadID (fallback for tid==0)

	// Legacy single-thread mirrors of the active thread's last stop state.
	Last  int
	RBP   uintptr
	Depth int
	ID    int
}

func New(sites []codegen.Site) *Session {
	main := &ThreadState{ID: 1, Name: "main", StepFrom: -1}
	return &Session{
		sites:     sites,
		breaks:    map[int]bool{},
		threads:   map[int]*ThreadState{1: main},
		byOSTID:   map[uint32]int{},
		nextTID:   2,
		activeTID: 1,
	}
}

// RegisterMain binds the OS thread ID of the main thread to logical thread ID 1 ("main").
func (s *Session) RegisterMain(osTID uint32) *ThreadState {
	th, ok := s.threads[1]
	if !ok {
		th = &ThreadState{ID: 1, Name: "main", StepFrom: -1}
		s.threads[1] = th
	}
	th.OSTID = osTID
	th.Name = "main"
	s.byOSTID[osTID] = 1
	s.activeTID = 1
	return th
}

// EnsureThread looks up osTID in the live thread table, allocating a new logical thread ID
// (2, 3, ...) if this is the first checkpoint reached by that OS thread.
func (s *Session) EnsureThread(osTID uint32) (*ThreadState, bool) {
	if tid, ok := s.byOSTID[osTID]; ok {
		if th, exists := s.threads[tid]; exists {
			return th, false
		}
	}
	id := s.nextTID
	s.nextTID++
	th := &ThreadState{
		ID:       id,
		OSTID:    osTID,
		Name:     fmt.Sprintf("thread-%d", id),
		StepFrom: -1,
		Pause:    s.globalPause,
	}
	s.threads[id] = th
	s.byOSTID[osTID] = id
	return th, true
}

// UnregisterThread removes a finished thread from the live table, guarding against OS TID reuse.
func (s *Session) UnregisterThread(tid int, osTID uint32) {
	delete(s.threads, tid)
	if cur, ok := s.byOSTID[osTID]; ok && cur == tid {
		delete(s.byOSTID, osTID)
	}
}

// Threads returns all currently live threads sorted by ascending logical ID.
func (s *Session) Threads() []ThreadInfo {
	out := make([]ThreadInfo, 0, len(s.threads))
	for _, th := range s.threads {
		out = append(out, ThreadInfo{ID: th.ID, Name: th.Name})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// ThreadState returns the state for logical tid (falling back to activeTID when tid == 0).
func (s *Session) ThreadState(tid int) (*ThreadState, bool) {
	if tid == 0 {
		tid = s.activeTID
	}
	th, ok := s.threads[tid]
	return th, ok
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

// OnHitThread decides whether logical thread tid should stop at checkpoint id.
func (s *Session) OnHitThread(tid, id int, rbp uintptr, depth int) Action {
	th, ok := s.ThreadState(tid)
	if !ok {
		return Run
	}
	if s.breaks[id] {
		s.haltThread(th, id, rbp, depth, "breakpoint")
		return Stop
	}
	if th.Pause || s.globalPause {
		th.Pause = false
		s.globalPause = false
		s.haltThread(th, id, rbp, depth, "pause")
		return Stop
	}
	switch th.Step {
	case stepOver:
		if id != th.StepFrom && depth <= th.StepDepth {
			s.haltThread(th, id, rbp, depth, "step")
			return Stop
		}
	case stepInto:
		if id != th.StepFrom {
			s.haltThread(th, id, rbp, depth, "step")
			return Stop
		}
	case stepOut:
		if depth < th.StepDepth {
			s.haltThread(th, id, rbp, depth, "step")
			return Stop
		}
	}
	return Run
}

func (s *Session) haltThread(th *ThreadState, id int, rbp uintptr, depth int, reason string) {
	th.Stopped = true
	th.Reason = reason
	th.Last = id
	th.SiteID = id
	th.RBP = rbp
	th.Depth = depth
	th.Step = stepNone
	th.Thrown = false
	th.Pause = false
	s.activeTID = th.ID
	s.Last, s.RBP, s.Depth, s.ID = id, rbp, depth, id
}

// OnHit is the single-thread wrapper delegating to activeTID.
func (s *Session) OnHit(id int, rbp uintptr, depth int) Action {
	return s.OnHitThread(s.activeTID, id, rbp, depth)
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

// OnThrowThread decides whether logical thread tid should stop on an uncaught throw.
func (s *Session) OnThrowThread(tid int, top codegen.Site, rbp uintptr, depth int) Action {
	if !s.throwOn {
		return Run
	}
	th, ok := s.ThreadState(tid)
	if !ok {
		return Run
	}
	s.haltThread(th, ThrowID, rbp, depth, "exception")
	th.Thrown = true
	th.ThrowTop = top
	return Stop
}

// OnThrow is the single-thread wrapper delegating to activeTID.
func (s *Session) OnThrow(top codegen.Site, rbp uintptr, depth int) Action {
	return s.OnThrowThread(s.activeTID, top, rbp, depth)
}

// PauseThread marks tid (or all live threads when tid == 0) to stop at the next checkpoint.
func (s *Session) PauseThread(tid int) {
	if tid == 0 {
		s.globalPause = true
		for _, th := range s.threads {
			th.Pause = true
		}
		return
	}
	if th, ok := s.threads[tid]; ok {
		th.Pause = true
	}
}

// Pause is the single-thread wrapper requesting a pause on all threads.
func (s *Session) Pause() { s.PauseThread(0) }

// ReasonOf returns the stop reason for logical tid.
func (s *Session) ReasonOf(tid int) string {
	th, ok := s.ThreadState(tid)
	if !ok || th.Reason == "" {
		return "step"
	}
	return th.Reason
}

// Reason says what caused the active thread's stop: breakpoint or step.
func (s *Session) Reason() string { return s.ReasonOf(s.activeTID) }

// ContinueThread resumes either all stopped threads (all == true or tid == 0) or only tid,
// returning the sorted list of logical thread IDs that transitioned from Stopped to running.
func (s *Session) ContinueThread(tid int, all bool) []int {
	var resumed []int
	if all || tid == 0 {
		for _, th := range s.threads {
			if th.Stopped {
				th.Step = stepNone
				th.Stopped = false
				resumed = append(resumed, th.ID)
			}
		}
		sort.Ints(resumed)
		return resumed
	}
	if th, ok := s.threads[tid]; ok && th.Stopped {
		th.Step = stepNone
		th.Stopped = false
		return []int{th.ID}
	}
	return nil
}

// Continue is the single-thread wrapper resuming activeTID without clearing pause.
func (s *Session) Continue() {
	if th, ok := s.ThreadState(s.activeTID); ok {
		th.Step = stepNone
		th.Stopped = false
	}
}

// StepThread arms a step on logical tid (falling back to activeTID when tid == 0) and returns
// true if the thread was stopped and should be resumed.
func (s *Session) StepThread(tid int, mode string) bool {
	th, ok := s.ThreadState(tid)
	if !ok || !th.Stopped {
		return false
	}
	th.StepFrom = th.SiteID
	th.StepDepth = th.Depth
	switch mode {
	case "in":
		th.Step = stepInto
	case "out":
		th.Step = stepOut
	default:
		th.Step = stepOver
	}
	th.Stopped = false
	return true
}

// Step is the single-thread wrapper arming a step on activeTID.
func (s *Session) Step(mode string) {
	th, ok := s.ThreadState(s.activeTID)
	if !ok {
		return
	}
	th.StepFrom = th.SiteID
	th.StepDepth = th.Depth
	switch mode {
	case "in":
		th.Step = stepInto
	case "out":
		th.Step = stepOut
	default:
		th.Step = stepOver
	}
	th.Stopped = false
}

// Stopped says whether the active thread is currently stopped in front of the user.
func (s *Session) Stopped() bool {
	th, ok := s.ThreadState(s.activeTID)
	return ok && th.Stopped
}

// SiteOf returns the source position where logical tid is currently stopped.
func (s *Session) SiteOf(tid int) (codegen.Site, bool) {
	th, ok := s.ThreadState(tid)
	if !ok {
		return codegen.Site{}, false
	}
	if th.Thrown {
		return th.ThrowTop, th.ThrowTop.Line != 0
	}
	for _, at := range s.sites {
		if at.ID == th.SiteID {
			return at, true
		}
	}
	return codegen.Site{}, false
}

// Site hands out the source position of the active thread's stopped checkpoint.
func (s *Session) Site() (codegen.Site, bool) { return s.SiteOf(s.activeTID) }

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
