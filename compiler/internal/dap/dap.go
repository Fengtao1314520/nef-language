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

// Package dap is the side that talks to the editor: it takes debug requests on standard
// input and answers with responses and events on standard output. The message shape is fixed by
// the Debug Adapter Protocol: the same framing as the language server (Content-Length plus a
// JSON body), carrying seq, type (request/response/event) and command. A request gets either a
// success or a failure back; stopping and program end are events this side sends on its own
// initiative. The program being debugged does not live in this process: when it finishes it
// asks the operating system to end the whole process (exit), and in the same
// process the protocol would end along with it. So this side only translates; the child process
// is started by the command line, and the two sides share a local loopback connection
// (internal/debug's Link).
package dap

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"sync"

	"neflang.org/nf/internal/debug"
	"neflang.org/nf/internal/ls"
)

// Start is handed in by the command-line side and starts one debugged child process. port
// is the port this side waits for it to connect back to, throwStop carries launch.json's
// breakOnThrow (stop on the throw nobody catches), onOutput receives the text the program writes
// to the screen and to standard error, and category is "stdout" or "stderr". The returned wait
// waits for that process to end and gives its exit code.
type Start func(program string, args []string, port string, throwStop bool, onOutput func(category, text string)) (wait func() int, err error)

type server struct {
	out   *writer
	start Start

	link  *debug.Link
	wait  func() int
	seq   int
	seqMu sync.Mutex

	// frames maps globally unique DAP frameIds (starting at 1) to (threadID, frameIdx, file)
	// so concurrent stopped threads never collide on stack frame lookups.
	frames      map[int]frameRef
	nextFrameID int

	// refs maps globally unique DAP variablesReferences (starting at 1) to locals, globals,
	// or expandable compound values.
	refs      map[int]scopeRef
	nextRefID int
}

type frameRef struct {
	threadID int
	frameIdx int    // 0-based index in child's stack
	file     string // for ls.DocForName hover lookup
}

type scopeRef struct {
	kind     string // "locals" | "globals" | "expand"
	threadID int
	frameIdx int
	address  uint64
	typ      string
}

// Serve runs one conversation: until standard input closes or a disconnect arrives.
func Serve(in io.Reader, w io.Writer, start Start) error {
	s := &server{
		out:    &writer{w: w},
		start:  start,
		frames: map[int]frameRef{},
		refs:   map[int]scopeRef{},
	}
	requests := make(chan map[string]any)
	go func() {
		defer close(requests)
		r := newReader(in)
		for {
			m, err := r.read()
			if err != nil {
				return
			}
			requests <- m
		}
	}()
	events := make(chan debug.Message, 64)
	eventsOpen := true

	for eventsOpen {
		select {
		case m, ok := <-requests:
			if !ok {
				return nil
			}
			if s.handle(m, events) {
				return nil
			}
		case ev, ok := <-events:
			if !ok {
				eventsOpen = false
				continue
			}
			s.report(ev)
		}
	}
	return nil
}

// handle recognizes the dozen or so requests of the debug protocol. Anything unrecognised
// gets a "no such request" back rather than silence - without a reply the editor waits
// indefinitely. Returning true means this conversation is over (disconnect).
func (s *server) handle(m map[string]any, events chan<- debug.Message) bool {
	cmd, _ := m["command"].(string)
	seq := intOf(m["seq"])
	args, _ := m["arguments"].(map[string]any)
	if args == nil {
		args = map[string]any{}
	}
	switch cmd {
	case "initialize":
		s.reply(seq, cmd, true, map[string]any{
			"supportsConfigurationDoneRequest":      true,
			"supportsTerminateRequest":              true,
			"supportsSuspendRequest":                true,
			"supportsEvaluateForHovers":             true,
			"supportsMemoryReferences":              true,
			"supportsReadMemoryRequest":             true,
			"supportsSingleThreadExecutionRequests": true,
		})
		s.event("initialized", map[string]any{})
	case "launch":
		if err := s.launch(args, events); err != nil {
			s.reply(seq, cmd, false, map[string]any{"message": err.Error()})
			return false
		}
		s.reply(seq, cmd, true, map[string]any{})
	case "setBreakpoints":
		s.reply(seq, cmd, true, map[string]any{"breakpoints": s.setBreakpoints(args)})
	case "configurationDone":
		s.toChild(debug.Message{Cmd: "start"})
		s.reply(seq, cmd, true, map[string]any{})
	case "threads":
		threads := []map[string]any{}
		if reply, ok := s.askChild(debug.Message{Cmd: "threads"}); ok {
			for _, t := range reply.Threads {
				threads = append(threads, map[string]any{"id": t.ID, "name": t.Name})
			}
		}
		s.reply(seq, cmd, true, map[string]any{"threads": threads})
	case "stackTrace":
		s.stackTrace(seq, args)
	case "scopes":
		s.scopes(seq, args)
	case "variables":
		s.variables(seq, args)
	case "continue":
		tid := intOf(args["threadId"])
		single, _ := args["singleThread"].(bool)
		all := !single
		s.toChild(debug.Message{Cmd: "continue", ThreadID: tid, AllThreads: all})
		if all {
			s.clearThreadFrames(0)
		} else {
			s.clearThreadFrames(tid)
		}
		s.reply(seq, cmd, true, map[string]any{"allThreadsContinued": all})
	case "next", "stepIn", "stepOut":
		mode := map[string]string{"next": "over", "stepIn": "in", "stepOut": "out"}[cmd]
		tid := intOf(args["threadId"])
		s.toChild(debug.Message{Cmd: "step", ThreadID: tid, Mode: mode})
		s.clearThreadFrames(tid)
		s.reply(seq, cmd, true, map[string]any{})
	case "pause":
		tid := intOf(args["threadId"])
		s.toChild(debug.Message{Cmd: "pause", ThreadID: tid})
		s.reply(seq, cmd, true, map[string]any{})
	case "evaluate":
		s.evaluate(seq, args)
	case "readMemory":
		s.readMemory(seq, args)
	case "terminate":
		s.toChild(debug.Message{Cmd: "terminate"})
		s.reply(seq, cmd, true, map[string]any{})
	case "disconnect":
		s.toChild(debug.Message{Cmd: "terminate"})
		s.reply(seq, cmd, true, map[string]any{})
		return true
	default:
		s.reply(seq, cmd, false, map[string]any{"message": "nf debugger does not support this request: " + cmd})
	}
	return false
}

// launch starts the child process, waits for it to connect, and turns whatever it reports
// on the wire into events.
func (s *server) launch(args map[string]any, events chan<- debug.Message) error {
	program, _ := args["program"].(string)
	if program == "" {
		return fmt.Errorf("launch is missing 'program': specify the .nf file to debug")
	}
	var progArgs []string
	if list, ok := args["args"].([]any); ok {
		for _, v := range list {
			progArgs = append(progArgs, fmt.Sprint(v))
		}
	}
	// breakOnThrow is the launch.json switch: only true is accepted; any other spelling is treated as off.
	throwStop, _ := args["breakOnThrow"].(bool)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return fmt.Errorf("cannot open the local debug listener: %w", err)
	}
	port := strconv.Itoa(ln.Addr().(*net.TCPAddr).Port)
	onOutput := func(category, text string) {
		s.event("output", map[string]any{"category": category, "output": text})
	}
	wait, err := s.start(program, progArgs, port, throwStop, onOutput)
	if err != nil {
		ln.Close()
		return err
	}
	link, err := debug.Wait(ln, events)
	if err != nil {
		ln.Close()
		return fmt.Errorf("cannot wait for the debuggee: %w", err)
	}
	s.link = link
	s.wait = wait
	return nil
}

func (s *server) toChild(m debug.Message) {
	if s.link == nil {
		return
	}
	s.link.Send(m)
}

func (s *server) askChild(m debug.Message) (debug.Message, bool) {
	if s.link == nil {
		return debug.Message{}, false
	}
	return s.link.Ask(m)
}

// setBreakpoints reports every breakpoint of this file to the child process. A line that
// cannot be pinned is reported as unpinned, otherwise the editor draws a solid dot and the
// program runs straight past it without stopping.
func (s *server) setBreakpoints(args map[string]any) []map[string]any {
	src, _ := args["source"].(map[string]any)
	path, _ := src["path"].(string)
	var lines []int
	list, _ := args["breakpoints"].([]any)
	for _, b := range list {
		bm, _ := b.(map[string]any)
		if bm == nil {
			continue
		}
		lines = append(lines, intOf(bm["line"]))
	}
	verified := []int{}
	if reply, ok := s.askChild(debug.Message{Cmd: "breakpoints", File: path, Lines: lines}); ok {
		verified = reply.Verified
	}
	out := []map[string]any{}
	for _, line := range lines {
		ok := false
		for _, v := range verified {
			if v == line {
				ok = true
			}
		}
		msg := ""
		if !ok {
			msg = "no statement on this line; breakpoint not verified"
		}
		out = append(out, map[string]any{
			"verified": ok, "line": line,
			"source":  map[string]any{"path": path},
			"message": msg,
		})
	}
	return out
}

func (s *server) clearThreadFrames(tid int) {
	if tid == 0 {
		s.frames = map[int]frameRef{}
		s.refs = map[int]scopeRef{}
		return
	}
	for id, fr := range s.frames {
		if fr.threadID == tid {
			delete(s.frames, id)
		}
	}
	for id, sr := range s.refs {
		if sr.threadID == tid {
			delete(s.refs, id)
		}
	}
}

func (s *server) stackTrace(seq int, args map[string]any) {
	tid := intOf(args["threadId"])
	frames := []map[string]any{}
	if reply, ok := s.askChild(debug.Message{Cmd: "stack", ThreadID: tid}); ok {
		for _, f := range reply.Frames {
			s.nextFrameID++
			fid := s.nextFrameID
			s.frames[fid] = frameRef{threadID: tid, frameIdx: f.ID, file: f.File}
			frames = append(frames, map[string]any{
				"id": fid, "name": f.Name, "line": f.Line, "column": f.Col,
				"source": map[string]any{"path": f.File, "name": baseName(f.File)},
			})
		}
	}
	s.reply(seq, "stackTrace", true, map[string]any{"stackFrames": frames, "totalFrames": len(frames)})
}

func (s *server) scopes(seq int, args map[string]any) {
	fr, ok := s.frames[intOf(args["frameId"])]
	if !ok {
		s.reply(seq, "scopes", true, map[string]any{"scopes": []map[string]any{}})
		return
	}
	s.nextRefID++
	localsRef := s.nextRefID
	s.refs[localsRef] = scopeRef{kind: "locals", threadID: fr.threadID, frameIdx: fr.frameIdx}

	s.nextRefID++
	globalsRef := s.nextRefID
	s.refs[globalsRef] = scopeRef{kind: "globals", threadID: fr.threadID}

	s.reply(seq, "scopes", true, map[string]any{
		"scopes": []map[string]any{
			{"name": "Locals", "kind": "locals", "variablesReference": localsRef, "expensive": false},
			{"name": "Statics", "kind": "static", "variablesReference": globalsRef, "expensive": false},
		},
	})
}

func (s *server) variables(seq int, args map[string]any) {
	vars := []map[string]any{}
	sr, ok := s.refs[intOf(args["variablesReference"])]
	if !ok {
		s.reply(seq, "variables", true, map[string]any{"variables": vars})
		return
	}
	switch sr.kind {
	case "expand":
		if reply, ok := s.askChild(debug.Message{
			Cmd: "expand", ThreadID: sr.threadID, Frame: sr.frameIdx,
			Address: sr.address, Type: sr.typ,
		}); ok {
			for _, v := range reply.Vars {
				vars = append(vars, s.varEntry(v, sr.threadID, sr.frameIdx))
			}
		}
	case "locals":
		if reply, ok := s.askChild(debug.Message{
			Cmd: "locals", ThreadID: sr.threadID, Frame: sr.frameIdx,
		}); ok {
			for _, v := range reply.Vars {
				vars = append(vars, s.varEntry(v, sr.threadID, sr.frameIdx))
			}
		}
	case "globals":
		if reply, ok := s.askChild(debug.Message{Cmd: "globals"}); ok {
			for _, v := range reply.Vars {
				vars = append(vars, s.varEntry(v, sr.threadID, 0))
			}
		}
	}
	s.reply(seq, "variables", true, map[string]any{"variables": vars})
}

// varEntry turns one debuggee variable into a DAP variable row. Expandable ones get a non-zero
// reference the editor can use to ask for children; the rest keep 0.
func (s *server) varEntry(v debug.VarInfo, tid, frame int) map[string]any {
	vr := 0
	if v.Compound {
		s.nextRefID++
		ref := s.nextRefID
		s.refs[ref] = scopeRef{
			kind:     "expand",
			threadID: tid,
			frameIdx: frame,
			address:  v.Address,
			typ:      v.Type,
		}
		vr = ref
	}
	return map[string]any{
		"name": v.Name, "value": v.Value, "type": v.Type, "variablesReference": vr,
		"memoryReference": fmt.Sprintf("0x%x", v.Address),
	}
}

func (s *server) evaluate(seq int, args map[string]any) {
	name, _ := args["expression"].(string)
	fr, ok := s.frames[intOf(args["frameId"])]
	tid, frame, file := 0, 0, ""
	if ok {
		tid, frame, file = fr.threadID, fr.frameIdx, fr.file
	}
	reply, ok := s.askChild(debug.Message{Cmd: "evaluate", ThreadID: tid, Frame: frame, Name: name})
	if !ok || !reply.Found {
		s.reply(seq, "evaluate", false, map[string]any{
			"message": "cannot find " + name + " in this frame or at top level. Expressions are not evaluated here; bind an intermediate value with let first.",
		})
		return
	}
	result := reply.Value
	if doc := ls.DocForName(file, name); doc != "" {
		result += "\n\n" + doc
	}
	s.reply(seq, "evaluate", true, map[string]any{"result": result, "variablesReference": 0})
}

// readMemory copies a run of bytes for the memory view. The address is the hex string the
// editor handed back plus the offset it supplies; the reply reports the first byte actually
// returned, so paging in the memory view keeps its position.
func (s *server) readMemory(seq int, args map[string]any) {
	ref, _ := args["memoryReference"].(string)
	base, err := strconv.ParseUint(strings.TrimPrefix(strings.TrimPrefix(ref, "0x"), "0X"), 16, 64)
	if err != nil {
		s.reply(seq, "readMemory", false, map[string]any{"message": "cannot parse memory address: " + ref})
		return
	}
	off := int64(intOf(args["offset"]))
	if off < 0 && uint64(-off) > base {
		s.reply(seq, "readMemory", false, map[string]any{"message": "the offset moves the address before zero"})
		return
	}
	if off > 0 && uint64(off) > ^uint64(0)-base {
		s.reply(seq, "readMemory", false, map[string]any{"message": "the offset moves the address past the end of the address space"})
		return
	}
	addr := base + uint64(off)
	count := intOf(args["count"])
	if count <= 0 {
		count = 256
	}
	reply, ok := s.askChild(debug.Message{Cmd: "memory", Address: addr, Count: count})
	if !ok || reply.Data == "" {
		s.reply(seq, "readMemory", false, map[string]any{"message": "cannot read that memory range"})
		return
	}
	s.reply(seq, "readMemory", true, map[string]any{"data": reply.Data, "address": fmt.Sprintf("0x%x", addr)})
}

func baseName(p string) string {
	if i := strings.LastIndexAny(p, "/\\"); i >= 0 {
		return p[i+1:]
	}
	return p
}

// Responses and events both carry this side's own sequence number; writing takes a lock,
// because an event and a response may try to go out at the same moment.
type writer struct {
	mu sync.Mutex
	w  io.Writer
}

func (w *writer) send(m map[string]any) {
	b, err := json.Marshal(m)
	if err != nil {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	fmt.Fprintf(w.w, "Content-Length: %d\r\n\r\n", len(b))
	w.w.Write(b)
}

func (s *server) reply(seq int, cmd string, ok bool, body map[string]any) {
	s.seqMu.Lock()
	s.seq++
	n := s.seq
	s.seqMu.Unlock()
	m := map[string]any{
		"seq": n, "type": "response", "request_seq": seq,
		"command": cmd, "success": ok,
	}
	if body != nil {
		m["body"] = body
	}
	s.out.send(m)
}

func (s *server) event(name string, body map[string]any) {
	s.seqMu.Lock()
	s.seq++
	n := s.seq
	s.seqMu.Unlock()
	s.out.send(map[string]any{"seq": n, "type": "event", "event": name, "body": body})
}

// report translates what the child process sent up into events the editor understands.
func (s *server) report(ev debug.Message) {
	switch ev.Event {
	case "stopped":
		tid := ev.ThreadID
		if tid == 0 {
			tid = 1
		}
		s.event("stopped", map[string]any{
			"reason": ev.Reason, "threadId": tid, "allThreadsStopped": ev.AllThreads,
		})
	case "thread":
		s.event("thread", map[string]any{
			"reason": ev.Reason, "threadId": ev.ThreadID,
		})
	case "exit":
		code := 0
		if s.wait != nil {
			code = s.wait()
		}
		s.event("exited", map[string]any{"exitCode": code})
		s.event("terminated", map[string]any{})
	}
}

// The reading side: framing is the same as the language server's (Content-Length plus a
// JSON body).
type reader struct {
	r *bufio.Reader
}

func newReader(r io.Reader) *reader { return &reader{r: bufio.NewReader(r)} }

func (rd *reader) read() (map[string]any, error) {
	length := -1
	for {
		line, err := rd.r.ReadString('\n')
		if err != nil {
			return nil, err
		}
		line = strings.TrimRight(line, "\r\n")
		if line == "" {
			break
		}
		name, value, ok := strings.Cut(line, ":")
		if ok && strings.EqualFold(strings.TrimSpace(name), "content-length") {
			n, err := strconv.Atoi(strings.TrimSpace(value))
			if err != nil {
				return nil, fmt.Errorf("Content-Length is not a number: %q", line)
			}
			length = n
		}
	}
	if length < 0 {
		return nil, fmt.Errorf("missing Content-Length header")
	}
	body := make([]byte, length)
	if _, err := io.ReadFull(rd.r, body); err != nil {
		return nil, err
	}
	var m map[string]any
	if err := json.Unmarshal(body, &m); err != nil {
		return nil, err
	}
	return m, nil
}

func intOf(v any) int {
	switch n := v.(type) {
	case float64:
		return int(n)
	case int:
		return n
	case json.Number:
		i, _ := n.Int64()
		return int(i)
	}
	return 0
}
