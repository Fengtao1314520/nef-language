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

// dap_windows.go is the debugged process: it compiles with Debug on, puts the machine code
// into this process's own memory, and writes the host callback's address into the DbgGuest slot
// before starting the thread. Every time the program reaches the start of a statement, those
// four instructions call back into the Go side (what the emit step produces: the number in rcx,
// this frame's rbp in rdx). The Go side decides whether to stop; if it does, it reports
// "stopped at line n" to the parent process and waits for its command. The parent is what faces
// the editor - see dap.go and internal/dap.
package main

import (
	"bufio"
	"encoding/base64"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"unsafe"

	"neflang.org/nf/internal/check"
	"neflang.org/nf/internal/codegen"
	"neflang.org/nf/internal/debug"
	"neflang.org/nf/internal/lower"
	"neflang.org/nf/internal/pe"
	"neflang.org/nf/internal/pkgload"
)

var procReadProcessMemo = kernel32.NewProc("ReadProcessMemory")

// procGetThreadID identifies which OS thread reached a statement checkpoint.
var procGetThreadID = kernel32.NewProc("GetCurrentThreadId")

// procOpenThread and procCloseHandle watch worker threads for exit so finished threads are
// removed from the live thread table and reported via DAP "thread" exited events.
var (
	procOpenThread  = kernel32.NewProc("OpenThread")
	procCloseHandle = kernel32.NewProc("CloseHandle")
)

const threadSynchronize = 0x00100000

// mainThreadID is the program's main thread OS ID, written after creating it and before resuming it.
var mainThreadID atomic.Uintptr

// procReader reads the VirtualAlloc'd block inside this process. It goes through
// ReadProcessMemory to pair with the WriteProcessMemory used for writing: Go neither knows that
// block exists nor should be watching it for us (see the note at the top of run_windows.go).
type procReader struct{}

func (procReader) Read(addr uintptr, n int) ([]byte, bool) {
	if n <= 0 || n > 1<<20 {
		return nil, false
	}
	b := make([]byte, n)
	var got uintptr
	r, _, _ := syscall.SyscallN(procReadProcessMemo.Addr(), currentProcess, addr,
		uintptr(unsafe.Pointer(&b[0])), uintptr(n), uintptr(unsafe.Pointer(&got)))
	if r == 0 || int(got) != n {
		return nil, false
	}
	return b, true
}

// cmdDebuggee runs one debugged program. args looks like: file.nf --debuggee port [the
// program's own arguments ...].
func cmdDebuggee(args []string) int {
	port := ""
	throwStop := false
	var progArgs []string
	for i := 1; i < len(args); i++ {
		if args[i] == "--debuggee" {
			if i+1 >= len(args) {
				fmt.Fprintln(os.Stderr, "--debuggee requires a port number")
				return 2
			}
			port = args[i+1]
			i++
			continue
		}
		if args[i] == "--break-on-throw" {
			// breakOnThrow from the editor's launch.json: stop only at an unhandled throw.
			// This is the child process's own argument and must not be mixed into the program's args.
			throwStop = true
			continue
		}
		progArgs = append(progArgs, args[i])
	}
	if port == "" {
		fmt.Fprintln(os.Stderr, "--debuggee port number is required")
		return 2
	}
	// Make the path absolute and fold the drive letter to lower case: breakpoints reported by the editor are absolute paths
	// (of the file:///c%3A/... form, whose drive letter is already lower case), so both sides must use the same spelling to match.
	abs, err := filepath.Abs(args[0])
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	entry := normPath(abs)

	prog := &check.Program{Entry: entry, Debug: true}
	seen := map[string]bool{}
	pk := pkgload.New()
	if !load(prog, entry, seen, pk, "") {
		return 1
	}
	errs, facts := check.RunWithFacts(prog, true)
	if len(errs) > 0 {
		for _, e := range errs {
			fmt.Fprintln(os.Stderr, e.Error())
		}
		fmt.Fprintf(os.Stderr, "found %d error(s)\n", len(errs))
		return 1
	}
	p, err := lower.Run(prog, facts)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	l := codegen.NewLinker()
	d := codegen.BuildData(p)
	ent, err := codegen.Emit(p, l, d)
	if err != nil {
		fmt.Fprintln(os.Stderr, "code generation failed:", err)
		return 1
	}
	if d.DbgHost < 0 {
		fmt.Fprintln(os.Stderr, "debug information is disabled; cannot debug")
		return 1
	}
	ji, err := l.Jit(d.User, ent, hostSpare)
	if err != nil {
		fmt.Fprintln(os.Stderr, "cannot create in-memory image:", err)
		return 1
	}
	total := len(ji.Img.Bytes) + hostSpare
	base, _, errno := syscall.SyscallN(procVirtualAlloc.Addr(), 0, uintptr(total), memCommitReserve, pageExecuteReadWrite)
	if base == 0 {
		fmt.Fprintln(os.Stderr, "VirtualAlloc failed:", errno)
		return 1
	}
	if !poke(base, 0, ji.Img.Bytes) {
		fmt.Fprintln(os.Stderr, "cannot copy code into memory")
		return 1
	}
	if code := fillImports(base, ji.Img.Iat); code != 0 {
		return code
	}
	cmd := commandLine(entry, progArgs)
	at := len(ji.Img.Bytes)
	if len(cmd) > hostSpare {
		fmt.Fprintln(os.Stderr, "too many arguments for this build")
		return 1
	}
	if !poke(base, at, cmd) || !poke64(base, ji.CmdW, uint64(base)+uint64(at)) {
		fmt.Fprintln(os.Stderr, "cannot write arguments into memory")
		return 1
	}

	conn, err := net.Dial("tcp", "127.0.0.1:"+port)
	if err != nil {
		fmt.Fprintln(os.Stderr, "cannot connect to debug client:", err)
		return 1
	}

	sess := debug.New(l.Sites())
	sess.SetBreakOnThrow(throwStop)
	tgt := debug.NewTarget(procReader{}, base, l.Sites(), p)
	// The absolute address of each static slot: the data segment starts at Img.DataAt, and BuildData gives the slot's offset within it.
	tgt.Statics = make([]uintptr, p.Globals)
	for slot, off := range d.Global {
		if int(slot) < len(tgt.Statics) {
			tgt.Statics[int(slot)] = base + uintptr(ji.Img.DataAt) + uintptr(off)
		}
	}
	var mu sync.Mutex  // protects Session and gates; never held during network I/O or blocking waits
	var wmu sync.Mutex // serializes wire writes across callbacks, exit watchers, and command replies
	send := func(m debug.Message) {
		wmu.Lock()
		defer wmu.Unlock()
		debug.WriteMessage(conn, m)
	}
	gates := map[int]chan struct{}{1: make(chan struct{}, 1)}
	startGate := make(chan struct{})

	watchThreadExit := func(logicalID int, osTID uint32) {
		h, _, _ := syscall.SyscallN(procOpenThread.Addr(), threadSynchronize, 0, uintptr(osTID))
		if h != 0 {
			syscall.SyscallN(procWaitForSingle.Addr(), h, waitInfinite)
			syscall.SyscallN(procCloseHandle.Addr(), h)
		}
		mu.Lock()
		sess.UnregisterThread(logicalID, osTID)
		delete(gates, logicalID)
		mu.Unlock()
		send(debug.Message{Event: "thread", Reason: "exited", ThreadID: logicalID})
	}

	// Host callback invoked at every statement checkpoint and uncaught throw by any OS thread
	// executing JIT code (both main and thread.start workers). Each stopped thread parks on its
	// own capacity-1 channel without ever using Win32 SuspendThread.
	cb := syscall.NewCallback(func(id, arg2, arg3 uintptr) uintptr {
		rawTID, _, _ := procGetThreadID.Call()
		osTID := uint32(rawTID)

		mu.Lock()
		th, created := sess.EnsureThread(osTID)
		tid := th.ID
		if created {
			gates[tid] = make(chan struct{}, 1)
		}
		var act debug.Action
		if int(id) == debug.ThrowID {
			top, _ := tgt.SiteAtAddr(arg2)
			act = sess.OnThrowThread(tid, top, arg3, tgt.Depth(arg3))
		} else {
			act = sess.OnHitThread(tid, int(id), arg2, tgt.Depth(arg2))
		}
		reason := sess.ReasonOf(tid)
		site, _ := sess.SiteOf(tid)
		ch := gates[tid]
		mu.Unlock()

		if created {
			send(debug.Message{Event: "thread", Reason: "started", ThreadID: tid})
			go watchThreadExit(tid, osTID)
		}
		if act == debug.Stop && ch != nil {
			send(debug.Message{
				Event:      "stopped",
				Reason:     reason,
				ThreadID:   tid,
				AllThreads: false,
				File:       site.File,
				Line:       site.Line,
				Col:        site.Col,
			})
			<-ch
		}
		return 0
	})
	// That address lies in the user data section, while the offset used for the poke is relative to the whole image: the data section starts at Img.DataAt.
	// Without adding that base the callback address would be written into the code section and the program would crash on entry (same computation as at ji.CmdW).
	if !poke64(base, ji.Img.DataAt+d.DbgHost, uint64(cb)) {
		fmt.Fprintln(os.Stderr, "cannot write callback address")
		return 1
	}

	// Handle commands from the parent one by one: breakpoints, stack and variables can be answered at any time; no thread is started before start,
	// and continue or step only releases the thread that is stopped halfway.
	go func() {
		r := bufio.NewReader(conn)
		for {
			m, err := debug.ReadMessage(r)
			if err != nil {
				os.Exit(0) // the other end is gone: tear everything down rather than leaving an unattended thread running
			}
			switch m.Cmd {
			case "start":
				close(startGate)
			case "threads":
				mu.Lock()
				threads := sess.Threads()
				mu.Unlock()
				send(debug.Message{Cmd: "threads", Reply: true, Threads: threads})
			case "breakpoints":
				mu.Lock()
				verified := sess.SetBreakpoints(normPath(m.File), m.Lines)
				mu.Unlock()
				send(debug.Message{Cmd: "breakpoints", Reply: true, Verified: verified})
			case "stack":
				mu.Lock()
				frames := stackOf(tgt, sess, m.ThreadID)
				mu.Unlock()
				send(debug.Message{Cmd: "stack", Reply: true, Frames: frames})
			case "locals":
				mu.Lock()
				vars := localsOf(tgt, sess, m.ThreadID, m.Frame)
				mu.Unlock()
				send(debug.Message{Cmd: "locals", Reply: true, Vars: vars})
			case "globals":
				// Top-level names are not on any frame, so m.Frame is ignored; once the program is laid out they are readable,
				// while statements not yet reached hold 0 or leftovers from a previous user, reported as they decode.
				mu.Lock()
				vars := varList(tgt.Globals())
				mu.Unlock()
				send(debug.Message{Cmd: "globals", Reply: true, Vars: vars})
			case "pause":
				// Every statement checks back here while running, so the pause flag is visible on the next statement.
				mu.Lock()
				sess.PauseThread(m.ThreadID)
				mu.Unlock()
			case "continue":
				mu.Lock()
				resumed := sess.ContinueThread(m.ThreadID, m.AllThreads)
				var toWake []chan struct{}
				for _, tid := range resumed {
					if ch := gates[tid]; ch != nil {
						toWake = append(toWake, ch)
					}
				}
				mu.Unlock()
				for _, ch := range toWake {
					release(ch)
				}
			case "step":
				mu.Lock()
				var ch chan struct{}
				if sess.StepThread(m.ThreadID, m.Mode) {
					if th, ok := sess.ThreadState(m.ThreadID); ok {
						ch = gates[th.ID]
					}
				}
				mu.Unlock()
				if ch != nil {
					release(ch)
				}
			case "evaluate":
				mu.Lock()
				value, found := evaluateOf(tgt, sess, m.ThreadID, m.Frame, m.Name)
				mu.Unlock()
				send(debug.Message{Cmd: "evaluate", Reply: true, Value: value, Found: found})
			case "expand":
				// Expand a compound value: the address and type come from the parent, and the child reads children with the same layout as that frame.
				mu.Lock()
				kids := tgt.Children(uintptr(m.Address), m.Type)
				mu.Unlock()
				send(debug.Message{Cmd: "expand", Reply: true, Vars: varList(kids)})
			case "memory":
				mu.Lock()
				data, ok := tgt.Memory(uintptr(m.Address), m.Count)
				mu.Unlock()
				encoded := ""
				if ok {
					encoded = base64.StdEncoding.EncodeToString(data)
				}
				send(debug.Message{Cmd: "memory", Reply: true, Data: encoded})
			case "terminate":
				os.Exit(0)
			}
		}
	}()

	<-startGate
	// The thread starts suspended, not because it runs too early but because the callback
	// address is already written into the product: the thread reaches its first checkpoint the
	// moment it lands, and if mainThreadID were still unset that "which thread am I" check would
	// treat the program as somebody else. Write the number, then release it, and the check has
	// something to compare against.
	var tid uint32
	th, _, errno := syscall.SyscallN(procCreateThread.Addr(), 0, uintptr(pe.StackReserve),
		base+uintptr(ent), 0, createSuspended, uintptr(unsafe.Pointer(&tid)))
	if th == 0 {
		fmt.Fprintln(os.Stderr, "CreateThread failed:", errno)
		return 1
	}
	mainThreadID.Store(uintptr(tid))
	mu.Lock()
	sess.RegisterMain(tid)
	mu.Unlock()
	syscall.SyscallN(procResumeThread.Addr(), uintptr(th))
	// A normal program termination calls ExitProcess itself and takes the whole process with it; reaching the two lines below means it returned on its own.
	syscall.SyscallN(procWaitForSingle.Addr(), uintptr(th), waitInfinite)
	send(debug.Message{Event: "exit", Code: 1})
	fmt.Fprintln(os.Stderr, "program returned without calling exit; using exit code 1")
	return 1
}

// release lets a thread that is stopped halfway continue. One slot of buffering keeps the
// command-reading side from stalling even when commands arrive faster than callbacks.
func release(ch chan struct{}) {
	select {
	case ch <- struct{}{}:
	default:
	}
}

// normPath folds a path reported by the editor into the same spelling the checker uses:
// forward slashes, lowercase drive letter. Windows does not distinguish case, so the editor may
// send "F:\a\nf.nf" while the compiler recorded "f:/a/nf.nf" - without folding once they never
// match.
func normPath(p string) string {
	p = filepath.ToSlash(p)
	if len(p) >= 2 && p[1] == ':' {
		p = strings.ToLower(p[:1]) + p[1:]
	}
	return p
}

// stackOf walks up from the frame that stopped and returns the call stack the editor asked
// for. The top frame uses the position of the checkpoint that stopped: a return address says
// where execution continues in the CALLER, so looking it up would report the previous line as
// the current position.
func stackOf(tgt *debug.Target, sess *debug.Session, tid int) []debug.FrameInfo {
	th, ok := sess.ThreadState(tid)
	if !ok || !th.Stopped {
		return nil
	}
	top, _ := sess.SiteOf(th.ID)
	var out []debug.FrameInfo
	for _, f := range tgt.Stack(th.RBP, top) {
		out = append(out, debug.FrameInfo{ID: f.Number, Name: f.Name, File: f.File, Line: f.Line, Col: f.Col})
	}
	// The frame above the top-level statements' `nef.top.<path>` belongs to the runtime
	// trampoline: its return address still lands in user code, so the walk cannot reject it
	// and it shows up as an empty frame or a repeat of the top. Trim it for display only;
	// Depth() keeps the full walk so step-over's depth comparison is unchanged.
	for i, f := range out {
		if strings.HasPrefix(f.Name, "nef.top.") {
			out = out[:i+1]
			break
		}
	}
	return out
}

// localsOf returns the current values of the names in frame n of thread tid.
func localsOf(tgt *debug.Target, sess *debug.Session, tid, n int) []debug.VarInfo {
	th, ok := sess.ThreadState(tid)
	if !ok || !th.Stopped {
		return nil
	}
	top, _ := sess.SiteOf(th.ID)
	frames := tgt.Stack(th.RBP, top)
	if n < 0 || n >= len(frames) {
		return nil
	}
	return varList(tgt.Locals(frames[n]))
}

// varList turns the locations the decoding path returns into a variable list inside one
// wire message.
func varList(locals []debug.Local) []debug.VarInfo {
	out := make([]debug.VarInfo, 0, len(locals))
	for _, v := range locals {
		out = append(out, debug.VarInfo{Name: v.Name, Type: v.Type, Value: v.Value,
			Address: uint64(v.Addr), Compound: compoundType(v.Type)})
	}
	return out
}

// compoundType says whether a type annotation can be expanded in the variable pane. Lists,
// dicts, hashsets and structs/classes have children; value types, text and handles do not.
func compoundType(t string) bool {
	return strings.HasPrefix(t, "list<") || strings.HasPrefix(t, "dict<") ||
		strings.HasPrefix(t, "hashset<") || t == "Json" ||
		(!strings.Contains(t, "<") && t != "string" && t != "int" && t != "float" &&
			t != "boolean" && t != "byte" && t != "unicode")
}

// evaluateOf is the hover request: look the name up in that frame, then in the top-level
// static slots if the frame has no such name, and say "unknown" if neither side knows it.
// Expressions cannot be evaluated - that would mean running the checker and the lowering at the
// moment of the stop, and this version has no such thing.
func evaluateOf(tgt *debug.Target, sess *debug.Session, tid, n int, name string) (string, bool) {
	th, ok := sess.ThreadState(tid)
	if !ok || !th.Stopped {
		return "", false
	}
	top, _ := sess.SiteOf(th.ID)
	frames := tgt.Stack(th.RBP, top)
	if n < 0 || n >= len(frames) {
		return "", false
	}
	return tgt.Evaluate(frames[n], name)
}
