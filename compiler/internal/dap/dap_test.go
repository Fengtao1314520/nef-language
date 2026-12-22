// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

package dap

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"sync"
	"testing"

	"neflang.org/nf/internal/debug"
)

func dapFrame(m map[string]any) []byte {
	b, _ := json.Marshal(m)
	return []byte(fmt.Sprintf("Content-Length: %d\r\n\r\n%s", len(b), b))
}

func TestDAPMultiThreadRoutingAndFrameIsolation(t *testing.T) {
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	outMsgs := make(chan map[string]any, 64)
	go func() {
		defer close(outMsgs)
		rd := newReader(outR)
		for {
			m, err := rd.read()
			if err != nil {
				return
			}
			outMsgs <- m
		}
	}()

	var (
		wireMu   sync.Mutex
		wireCmds []debug.Message
		childEnd = make(chan struct{})
	)

	startMock := func(program string, args []string, port string, throwStop bool, onOutput func(category, text string)) (func() int, error) {
		conn, err := net.Dial("tcp", "127.0.0.1:"+port)
		if err != nil {
			return nil, err
		}
		go func() {
			defer conn.Close()
			defer close(childEnd)
			r := bufio.NewReader(conn)
			for {
				m, err := debug.ReadMessage(r)
				if err != nil {
					return
				}
				wireMu.Lock()
				wireCmds = append(wireCmds, m)
				wireMu.Unlock()
				switch m.Cmd {
				case "start":
					_ = debug.WriteMessage(conn, debug.Message{Event: "stopped", Reason: "breakpoint", ThreadID: 1, AllThreads: false})
					_ = debug.WriteMessage(conn, debug.Message{Event: "stopped", Reason: "breakpoint", ThreadID: 2, AllThreads: false})
				case "threads":
					_ = debug.WriteMessage(conn, debug.Message{
						Cmd: "threads", Reply: true,
						Threads: []debug.ThreadInfo{{ID: 1, Name: "main"}, {ID: 2, Name: "thread-2"}},
					})
				case "stack":
					name := "main_fn"
					if m.ThreadID == 2 {
						name = "worker_fn"
					}
					_ = debug.WriteMessage(conn, debug.Message{
						Cmd: "stack", Reply: true,
						Frames: []debug.FrameInfo{{ID: 0, Name: name, File: "app.nf", Line: m.ThreadID * 10, Col: 1}},
					})
				case "locals":
					val := "100"
					if m.ThreadID == 2 {
						val = "200"
					}
					_ = debug.WriteMessage(conn, debug.Message{
						Cmd: "locals", Reply: true,
						Vars: []debug.VarInfo{{Name: "x", Type: "int", Value: val, Address: 0x1000}},
					})
				case "evaluate":
					val := "eval-1"
					if m.ThreadID == 2 {
						val = "eval-2"
					}
					_ = debug.WriteMessage(conn, debug.Message{
						Cmd: "evaluate", Reply: true, Value: val, Found: true,
					})
				case "terminate":
					return
				}
			}
		}()
		return func() int { return 0 }, nil
	}

	serveDone := make(chan error, 1)
	go func() {
		serveDone <- Serve(inR, outW, startMock)
		outW.Close()
	}()

	send := func(seq int, cmd string, args map[string]any) {
		_, err := inW.Write(dapFrame(map[string]any{
			"seq": seq, "type": "request", "command": cmd, "arguments": args,
		}))
		if err != nil {
			t.Fatalf("write %s failed: %v", cmd, err)
		}
	}
	readResp := func(cmd string) map[string]any {
		for m := range outMsgs {
			if m["type"] == "response" && m["command"] == cmd {
				if ok, _ := m["success"].(bool); !ok {
					t.Fatalf("%s failed: %+v", cmd, m)
				}
				return m
			}
		}
		t.Fatalf("output closed while waiting for %s", cmd)
		return nil
	}

	send(1, "initialize", nil)
	initResp := readResp("initialize")
	initBody := initResp["body"].(map[string]any)
	if single, _ := initBody["supportsSingleThreadExecutionRequests"].(bool); !single {
		t.Fatalf("expected supportsSingleThreadExecutionRequests=true, got %+v", initBody)
	}

	send(2, "launch", map[string]any{"program": "app.nf"})
	readResp("launch")
	send(3, "configurationDone", nil)
	readResp("configurationDone")

	send(4, "threads", nil)
	thResp := readResp("threads")
	thList := thResp["body"].(map[string]any)["threads"].([]any)
	if len(thList) != 2 {
		t.Fatalf("expected 2 threads, got %+v", thList)
	}

	// Request stackTrace for thread 1 and thread 2; frameIds must be distinct.
	send(5, "stackTrace", map[string]any{"threadId": 1})
	st1 := readResp("stackTrace")["body"].(map[string]any)["stackFrames"].([]any)
	send(6, "stackTrace", map[string]any{"threadId": 2})
	st2 := readResp("stackTrace")["body"].(map[string]any)["stackFrames"].([]any)
	fid1 := intOf(st1[0].(map[string]any)["id"])
	fid2 := intOf(st2[0].(map[string]any)["id"])
	if fid1 == fid2 || fid1 == 0 || fid2 == 0 {
		t.Fatalf("frameIds must be distinct non-zero values: fid1=%d fid2=%d", fid1, fid2)
	}

	// Inspect scopes -> variables -> evaluate on BOTH threads via their isolated frameIds.
	for _, tc := range []struct {
		fid      int
		wantVar  string
		wantEval string
	}{
		{fid1, "100", "eval-1"},
		{fid2, "200", "eval-2"},
	} {
		send(10, "scopes", map[string]any{"frameId": tc.fid})
		sc := readResp("scopes")["body"].(map[string]any)["scopes"].([]any)
		localRef := intOf(sc[0].(map[string]any)["variablesReference"])
		send(11, "variables", map[string]any{"variablesReference": localRef})
		vars := readResp("variables")["body"].(map[string]any)["variables"].([]any)
		if got := vars[0].(map[string]any)["value"]; got != tc.wantVar {
			t.Fatalf("frame %d local value got %v, want %s", tc.fid, got, tc.wantVar)
		}
		send(12, "evaluate", map[string]any{"frameId": tc.fid, "expression": "x"})
		ev := readResp("evaluate")["body"].(map[string]any)["result"]
		if ev != tc.wantEval {
			t.Fatalf("frame %d evaluate got %v, want %s", tc.fid, ev, tc.wantEval)
		}
	}

	// Single-thread continue on thread 2.
	send(20, "continue", map[string]any{"threadId": 2, "singleThread": true})
	contResp := readResp("continue")["body"].(map[string]any)
	if all, _ := contResp["allThreadsContinued"].(bool); all {
		t.Fatalf("expected allThreadsContinued=false for singleThread=true")
	}

	send(21, "disconnect", nil)
	readResp("disconnect")
	inW.Close()
	<-serveDone
	<-childEnd

	// Verify wire received ThreadID=2, AllThreads=false for continue.
	wireMu.Lock()
	defer wireMu.Unlock()
	var sawSingleCont bool
	for _, c := range wireCmds {
		if c.Cmd == "continue" && c.ThreadID == 2 && !c.AllThreads {
			sawSingleCont = true
		}
	}
	if !sawSingleCont {
		var buf bytes.Buffer
		for _, c := range wireCmds {
			fmt.Fprintf(&buf, "%+v\n", c)
		}
		t.Fatalf("wire did not receive single-thread continue for thread 2:\n%s", buf.String())
	}
}
