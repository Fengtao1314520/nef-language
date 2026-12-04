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

// The thread id agreed with the editor: debugging follows the program's own thread only, and a
// started thread never stops, so this single id is all the protocol ever sends. Letting both threads
// stop would need a thread list and stopped events carrying each id.
const threadID = 1

type server struct {
	out   *writer
	start Start

	link  *debug.Link
	wait  func() int
	seq   int
	seqMu sync.Mutex
	// frameFiles records which file each frame of the most recent stack came from (keyed by the frame number sent to the editor, 1-based).
	// Hover evaluation needs "what is written above this name in the frame's file"; without this table the file cannot be found.
	// Requests are all handled in this one loop, so the table needs no lock.
	frameFiles map[int]string

	// varRefs assigns variable references to compound values: the editor clicks an item and asks for its children by number.
	// Numbers start at 1 (0 is reserved for "not expandable"); the recorded address and type are passed to the child process as-is.
	varRefs map[int]varRef
	nextRef int
}

// varRef is the identity of one expandable variable: its address in the debuggee's memory,
// its type annotation, and the frame it came from.
type varRef struct {
	frame   int
	address uint64
	typ     string
}

// Serve runs one conversation: until standard input closes or a disconnect arrives.
func Serve(in io.Reader, w io.Writer, start Start) error {
	s := &server{out: &writer{w: w}, start: start, frameFiles: map[int]string{},
		varRefs: map[int]varRef{}}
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
	events := make(chan debug.Message)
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
			"supportsConfigurationDoneRequest": true,
			"supportsTerminateRequest":         true,
			// pause: the runtime checks in with the host on every statement, so a pause request can take effect.
			"supportsSuspendRequest": true,
			// Hover: only existing names can be looked up; expressions cannot be evaluated (that needs an evaluator).
			"supportsEvaluateForHovers": true,
			// Memory view: every location variable carries its address in memory.
			"supportsMemoryReferences":  true,
			"supportsReadMemoryRequest": true,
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
		s.reply(seq, cmd, true, map[string]any{
			"threads": []map[string]any{{"id": threadID, "name": "nf program"}},
		})
	case "stackTrace":
		s.stackTrace(seq, args)
	case "scopes":
		// Two scopes per frame: that frame's locals plus the top-level names living in static slots
		// (when stopped at the file top level, `let k` is in that set, while the frame itself is empty).
		// References pair with frame numbers: locals = frame×2−1 (odd), statics = frame×2 (even).
		// Frame numbers start at 1 so neither reference is 0 - in the protocol 0 means "nothing to inspect".
		n := intOf(args["frameId"])
		s.reply(seq, cmd, true, map[string]any{
			"scopes": []map[string]any{
				{"name": "Locals", "kind": "locals", "variablesReference": n*2 - 1, "expensive": false},
				{"name": "Statics", "kind": "static", "variablesReference": n * 2, "expensive": false},
			},
		})
	case "variables":
		s.variables(seq, args)
	case "continue":
		s.toChild(debug.Message{Cmd: "continue"})
		s.reply(seq, cmd, true, map[string]any{"allThreadsContinued": true})
	case "next", "stepIn", "stepOut":
		mode := map[string]string{"next": "over", "stepIn": "in", "stepOut": "out"}[cmd]
		s.toChild(debug.Message{Cmd: "step", Mode: mode})
		s.reply(seq, cmd, true, map[string]any{})
	case "pause":
		s.toChild(debug.Message{Cmd: "pause"})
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

func (s *server) stackTrace(seq int, args map[string]any) {
	frames := []map[string]any{}
	s.frameFiles = map[int]string{}
	if reply, ok := s.askChild(debug.Message{Cmd: "stack"}); ok {
		for _, f := range reply.Frames {
			s.frameFiles[f.ID+1] = f.File
			frames = append(frames, map[string]any{
				// Frame numbers start at 1: protocol 0 means "nothing to inspect",
				// and using it as the first frame's number would stop the editor from sending variable requests.
				"id": f.ID + 1, "name": f.Name, "line": f.Line, "column": f.Col,
				"source": map[string]any{"path": f.File, "name": baseName(f.File)},
			})
		}
	}
	s.reply(seq, "stackTrace", true, map[string]any{"stackFrames": frames, "totalFrames": len(frames)})
}

// refBase starts the numbering of expandable variables at one million, clear of the odd/even
// scope codes; a reference in that range is resolved through varRefs into a child request.
const refBase = 1_000_000

func (s *server) variables(seq int, args map[string]any) {
	vars := []map[string]any{}
	ref := intOf(args["variablesReference"])
	if ref >= refBase {
		// An expanded compound value: the child process reads its direct children using the recorded address and type.
		if target, ok := s.varRefs[ref]; ok {
			if reply, ok := s.askChild(debug.Message{Cmd: "expand",
				Address: target.address, Type: target.typ, Frame: target.frame}); ok {
				for _, v := range reply.Vars {
					vars = append(vars, s.varEntry(v, target.frame))
				}
			}
		}
		s.reply(seq, "variables", true, map[string]any{"variables": vars})
		return
	}
	// References come from the scopes reply: odd means local (mapped back to the child's frame index), even means static.
	cmd, frame := "locals", (ref-1)/2
	if ref%2 == 0 {
		cmd, frame = "globals", 0
	}
	if reply, ok := s.askChild(debug.Message{Cmd: cmd, Frame: frame}); ok {
		for _, v := range reply.Vars {
			vars = append(vars, s.varEntry(v, frame))
		}
	}
	s.reply(seq, "variables", true, map[string]any{"variables": vars})
}

// varEntry turns one debuggee variable into a DAP variable row. Expandable ones get a non-zero
// reference the editor can use to ask for children; the rest keep 0.
func (s *server) varEntry(v debug.VarInfo, frame int) map[string]any {
	vr := 0
	if v.Compound {
		s.nextRef++
		ref := refBase + s.nextRef
		s.varRefs[ref] = varRef{frame: frame, address: v.Address, typ: v.Type}
		vr = ref
	}
	return map[string]any{
		"name": v.Name, "value": v.Value, "type": v.Type, "variablesReference": vr,
		"memoryReference": fmt.Sprintf("0x%x", v.Address),
	}
}

// evaluate is the hover request: it only accepts positions of names that already exist - locals
// in this frame and names in the top-level static slots. When a name is not found it answers failure
// rather than an empty string, so the editor greys the row out instead of showing a phantom value.
// Alongside the current value the reply carries the comment written above where that name was
// declared (English description and example): stopped on a variable, that comment is often the thing the
// reader wants. It comes from the file this frame belongs to, found by the same rules the editor's
// hover uses (internal/ls's DocForName), so the two cannot disagree.
func (s *server) evaluate(seq int, args map[string]any) {
	name, _ := args["expression"].(string)
	frame := intOf(args["frameId"]) - 1 // editor frame numbers start at 1, the child's at 0
	reply, ok := s.askChild(debug.Message{Cmd: "evaluate", Frame: frame, Name: name})
	if !ok || !reply.Found {
		s.reply(seq, "evaluate", false, map[string]any{
			"message": "cannot find " + name + " in this frame or at top level. Expressions are not evaluated here; bind an intermediate value with let first.",
		})
		return
	}
	result := reply.Value
	if doc := ls.DocForName(s.frameFiles[frame+1], name); doc != "" {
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
		s.event("stopped", map[string]any{
			"reason": ev.Reason, "threadId": threadID, "allThreadsStopped": true,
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
