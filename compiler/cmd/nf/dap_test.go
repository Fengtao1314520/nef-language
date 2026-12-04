// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

// dap_test.go runs a full end-to-end debug session: spawns a real `nf dap` (which is the
// adapter), talks to it over the debug protocol, and lets it spawn the debugged subprocess.
// Breakpoints must really stop, variables must really be readable, and after continuing the
// program must actually run to completion.
//
// The program's screen output comes back via the protocol's output event; the test side does not
// separately hook the subprocess's pipes: the subprocess's stdout is held by the adapter.
package main

import (
	"bufio"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// The last two lines are for "pause": after stopping at console.print(k), pressing pause must
// still stop at the next statement.
const dapProgram = "method twice(n: int): int {\n    let m: int = n * 2\n    return m\n}\n\nlet k: int = twice(21)\nconsole.print(k)\nconsole.print(k + 1)\n"

type dapClient struct {
	t       *testing.T
	cmd     *exec.Cmd
	stdin   io.WriteCloser
	seq     int
	replies chan map[string]any
	events  chan map[string]any
}

func startDAP(t *testing.T, exe string) *dapClient {
	t.Helper()
	cmd := exec.Command(exe, "dap")
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatalf("cannot connect stdin: %v", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatalf("cannot connect stdout: %v", err)
	}
	c := &dapClient{t: t, cmd: cmd, stdin: stdin,
		replies: make(chan map[string]any, 32), events: make(chan map[string]any, 32)}
	if err := cmd.Start(); err != nil {
		t.Fatalf("cannot start nf dap: %v", err)
	}
	go c.readLoop(bufio.NewReader(stdout))
	return c
}

// readLoop splits the messages the adapter writes back: responses go to replies, events go to
// events.
func (c *dapClient) readLoop(r *bufio.Reader) {
	defer close(c.replies)
	defer close(c.events)
	for {
		body, err := readFrame(r)
		if err != nil {
			return
		}
		var m map[string]any
		if json.Unmarshal([]byte(body), &m) != nil {
			continue
		}
		if m["type"] == "response" {
			c.replies <- m
			continue
		}
		c.events <- m
	}
}

func readFrame(r *bufio.Reader) (string, error) {
	length := -1
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return "", err
		}
		line = strings.TrimRight(line, "\r\n")
		if line == "" {
			break
		}
		name, value, ok := strings.Cut(line, ":")
		if ok && strings.EqualFold(strings.TrimSpace(name), "content-length") {
			n, err := strconv.Atoi(strings.TrimSpace(value))
			if err != nil {
				return "", err
			}
			length = n
		}
	}
	if length < 0 {
		return "", fmt.Errorf("no Content-Length in the message header")
	}
	body := make([]byte, length)
	if _, err := io.ReadFull(r, body); err != nil {
		return "", err
	}
	return string(body), nil
}

// request writes one request and waits for its reply: the debug protocol matches by
// request_seq; here we go one by one, and a mismatch means the adapter itself is confused.
func (c *dapClient) request(cmd string, args map[string]any) map[string]any {
	c.t.Helper()
	c.seq++
	m := map[string]any{"seq": c.seq, "type": "request", "command": cmd}
	if args != nil {
		m["arguments"] = args
	}
	body, err := json.Marshal(m)
	if err != nil {
		c.t.Fatalf("cannot assemble the request: %v", err)
	}
	if _, err := fmt.Fprintf(c.stdin, "Content-Length: %d\r\n\r\n%s", len(body), body); err != nil {
		c.t.Fatalf("cannot write the request: %v", err)
	}
	select {
	case got, ok := <-c.replies:
		if !ok {
			c.t.Fatalf("the other end broke while waiting for the %s reply", cmd)
		}
		if num(got["request_seq"]) != c.seq {
			c.t.Fatalf("the %s reply does not match: want %d, got %v", cmd, c.seq, got["request_seq"])
		}
		if got["success"] != true {
			c.t.Fatalf("%s replied with failure: %v", cmd, got["body"])
		}
		return got
	case <-time.After(60 * time.Second):
		c.t.Fatalf("timed out waiting for the %s reply", cmd)
	}
	return nil
}

// requestFail writes a request and waits for a reply like request, but allows the other side to
// reply with failure: used to pin "where it should refuse, it must actually refuse". Returns
// (body, success).
func (c *dapClient) requestFail(cmd string, args map[string]any) (map[string]any, bool) {
	c.t.Helper()
	c.seq++
	m := map[string]any{"seq": c.seq, "type": "request", "command": cmd}
	if args != nil {
		m["arguments"] = args
	}
	body, err := json.Marshal(m)
	if err != nil {
		c.t.Fatalf("cannot assemble the request: %v", err)
	}
	if _, err := fmt.Fprintf(c.stdin, "Content-Length: %d\r\n\r\n%s", len(body), body); err != nil {
		c.t.Fatalf("cannot write the request: %v", err)
	}
	select {
	case got, ok := <-c.replies:
		if !ok {
			c.t.Fatalf("the other end broke while waiting for the %s reply", cmd)
		}
		return bodyOf(got), got["success"] == true
	case <-time.After(60 * time.Second):
		c.t.Fatalf("timed out waiting for the %s reply", cmd)
	}
	return nil, false
}

// wantEvent waits for one event; if the kind does not match, keep waiting (events come in
// sequence in the protocol).
func (c *dapClient) wantEvent(kind string) map[string]any {
	c.t.Helper()
	select {
	case got, ok := <-c.events:
		if !ok {
			c.t.Fatalf("the other end broke while waiting for event %s", kind)
		}
		if got["event"] != kind {
			c.t.Fatalf("waiting for event %s, got %v first", kind, got["event"])
		}
		return got
	case <-time.After(60 * time.Second):
		c.t.Fatalf("timed out waiting for event %s", kind)
	}
	return nil
}

// takeEvent collects events for a while and returns once the requested kind has arrived; output events are accumulated in out along the way.
func (c *dapClient) takeEvent(kind string, out *strings.Builder) map[string]any {
	c.t.Helper()
	deadline := time.After(60 * time.Second)
	for {
		select {
		case got, ok := <-c.events:
			if !ok {
				c.t.Fatalf("等事件 %s 时那一头断了", kind)
			}
			if got["event"] == kind {
				return got
			}
			if got["event"] == "output" {
				b, _ := got["body"].(map[string]any)
				out.WriteString(fmt.Sprint(b["output"]))
			}
		case <-deadline:
			c.t.Fatalf("等事件 %s 超时，已经攒到的输出：%q", kind, out.String())
		}
	}
}

// countEvent counts incoming events over two seconds and reports how many of the requested kind arrived.
// After one stop and resume the program should run to completion; a second query for the same throw would show up here.
func (c *dapClient) countEvent(kind string) int {
	c.t.Helper()
	n := 0
	for {
		select {
		case got, ok := <-c.events:
			if !ok {
				return n
			}
			if got["event"] == kind {
				n++
			}
		case <-time.After(2 * time.Second):
			return n
		}
	}
}

func num(v any) int {
	if f, ok := v.(float64); ok {
		return int(f)
	}
	return -1
}

func bodyOf(m map[string]any) map[string]any {
	b, _ := m["body"].(map[string]any)
	if b == nil {
		return map[string]any{}
	}
	return b
}

// listOf extracts an array from a response body; a non-array is treated as empty so the caller's assertion reports what is missing.
func listOf(v any) []any {
	list, _ := v.([]any)
	return list
}

func TestDebugSessionEndToEnd(t *testing.T) {
	nf := nfExe(t)
	dir := t.TempDir()
	src := filepath.Join(dir, "main.nf")
	if err := os.WriteFile(src, []byte(dapProgram), 0o644); err != nil {
		t.Fatalf("备料失败：%v", err)
	}
	c := startDAP(t, nf)
	defer c.cmd.Process.Kill()

	c.request("initialize", map[string]any{"adapterID": "nf"})
	c.wantEvent("initialized")
	c.request("launch", map[string]any{"program": filepath.ToSlash(src)})

	// Line 3 is `return m`: m has just been computed there, so its value is visible.
	got := c.request("setBreakpoints", map[string]any{
		"source":      map[string]any{"path": filepath.ToSlash(src)},
		"breakpoints": []map[string]any{{"line": 3}},
	})
	list, _ := bodyOf(got)["breakpoints"].([]any)
	if len(list) != 1 {
		t.Fatalf("一条断点该回一条，得到 %v", bodyOf(got)["breakpoints"])
	}
	if bp, _ := list[0].(map[string]any); bp["verified"] != true {
		t.Fatalf("第 3 行该钉得住，实际：%v", bp)
	}
	c.request("configurationDone", nil)

	stop := c.wantEvent("stopped")
	if bodyOf(stop)["reason"] != "breakpoint" {
		t.Errorf("停下来的理由不对：%v", bodyOf(stop))
	}

	st := c.request("stackTrace", map[string]any{"threadId": 1})
	frames, _ := bodyOf(st)["stackFrames"].([]any)
	if len(frames) != 2 {
		t.Fatalf("这一份程序该有两帧（twice 与顶层），得到 %d：%v", len(frames), bodyOf(st))
	}
	top, _ := frames[0].(map[string]any)
	if num(top["line"]) != 3 || top["name"] != "twice" {
		t.Errorf("栈顶不对：%v", top)
	}
	// Line 6 writes `let k: int = twice(21)`: the caller's position is the first byte after that call,
	// so it should report line 6 - not the outer frame's position (an earlier off-by-one error lived here).
	if len(frames) > 1 {
		f1, _ := frames[1].(map[string]any)
		if num(f1["line"]) != 6 {
			t.Errorf("上一层该在第 6 行，得到 %v", f1)
		}
	}

	sc := c.request("scopes", map[string]any{"frameId": num(top["id"])})
	scopes, _ := bodyOf(sc)["scopes"].([]any)
	if len(scopes) != 2 {
		t.Fatalf("一帧该有局部与静态两个作用域，得到 %v", bodyOf(sc))
	}
	ref := num(scopes[0].(map[string]any)["variablesReference"])
	name0, _ := scopes[0].(map[string]any)["name"].(string)
	if name0 != "Locals" {
		t.Errorf("第一个作用域该叫局部，得到 %q", name0)
	}
	// In the protocol variablesReference 0 means "nothing to inspect here",
	// so the editor never asks again and the variable pane stays empty. The first frame's reference must be non-zero.
	if ref == 0 {
		t.Fatalf("作用域的引用号是 0，编辑器会当成没有变量可取：%v", bodyOf(sc))
	}
	vr := c.request("variables", map[string]any{"variablesReference": ref})
	vars, _ := bodyOf(vr)["variables"].([]any)
	want := map[string]string{"n": "21", "m": "42"}
	if len(vars) != len(want) {
		t.Fatalf("该看到 n 与 m 两格，得到 %v", bodyOf(vr))
	}
	refs := map[string]string{}
	for _, v := range vars {
		vm, _ := v.(map[string]any)
		name, _ := vm["name"].(string)
		refs[name], _ = vm["memoryReference"].(string)
		if w, ok := want[name]; !ok {
			t.Errorf("多出来一个名字 %q", name)
		} else if vm["value"] != w {
			t.Errorf("%s = %v，要 %s", name, vm["value"], w)
		}
	}

	// Hover: ask about m under the mouse; the answer should be 42.
	ev := c.request("evaluate", map[string]any{"expression": "m", "frameId": num(top["id"]), "context": "hover"})
	if bodyOf(ev)["result"] != "42" {
		t.Errorf("悬停 m 该得到 42，实际 %v", bodyOf(ev))
	}
	// Ask about a name absent from this frame: the request must fail, not return an empty value as if it had read something.
	if body, ok := c.requestFail("evaluate", map[string]any{"expression": "没这个", "frameId": num(top["id"]), "context": "hover"}); ok {
		t.Errorf("认不得的名字该回失败，实际回了成功：%v", body)
	}

	// Memory view: copy 8 bytes from m's address; it should be 42 in little-endian order.
	if refs["m"] == "" {
		t.Fatal("变量那一格没带内存地址，内存视图开不起来")
	}
	mem := c.request("readMemory", map[string]any{"memoryReference": refs["m"], "count": 8})
	raw, err := base64.StdEncoding.DecodeString(fmt.Sprint(bodyOf(mem)["data"]))
	if err != nil || len(raw) != 8 || binary.LittleEndian.Uint64(raw) != 42 {
		t.Errorf("抄 m 那一格得到 %x（err %v），要 42 的小端八字节", raw, err)
	}
	// The reply's address is the first byte of the returned data, so an offset must move it.
	base, err := strconv.ParseUint(strings.TrimPrefix(refs["m"], "0x"), 16, 64)
	if err != nil {
		t.Fatalf("变量地址 %q 解析不了：%v", refs["m"], err)
	}
	shifted := c.request("readMemory", map[string]any{"memoryReference": refs["m"], "offset": 8, "count": 8})
	if got := fmt.Sprint(bodyOf(shifted)["address"]); got != fmt.Sprintf("0x%x", base+8) {
		t.Errorf("偏移 8 之后回的地址是 %s，要 0x%x", got, base+8)
	}
	if body, ok := c.requestFail("readMemory", map[string]any{"memoryReference": "0x0", "offset": -1, "count": 8}); ok {
		t.Errorf("负偏移越过零该回失败，实际回了成功：%v", body)
	}

	// Step once: from the callee's return back into the caller; the reason should be step.
	c.request("next", nil)
	if bodyOf(c.wantEvent("stopped"))["reason"] != "step" {
		t.Errorf("单步之后报的理由不对")
	}

	// Back in the top frame: `let k` is not on the frame, it lives in a static slot and appears in the "static" scope.
	st2 := c.request("stackTrace", map[string]any{"threadId": 1})
	frames2, _ := bodyOf(st2)["stackFrames"].([]any)
	if len(frames2) < 1 {
		t.Fatalf("单步之后调用栈是空的：%v", bodyOf(st2))
	}
	f0, _ := frames2[0].(map[string]any)
	if num(f0["line"]) == 3 {
		t.Fatalf("单步该走出 twice，栈顶还在第 3 行：%v", f0)
	}
	sc2 := c.request("scopes", map[string]any{"frameId": num(f0["id"])})
	scopes2, _ := bodyOf(sc2)["scopes"].([]any)
	staticRef := 0
	for _, sc := range scopes2 {
		sm, _ := sc.(map[string]any)
		if sm["name"] == "Statics" {
			staticRef = num(sm["variablesReference"])
		}
	}
	if staticRef == 0 {
		t.Fatalf("两个作用域里没有叫静态的那一个：%v", bodyOf(sc2))
	}
	gv := c.request("variables", map[string]any{"variablesReference": staticRef})
	staticVars := map[string]string{}
	for _, v := range listOf(bodyOf(gv)["variables"]) {
		vm, _ := v.(map[string]any)
		staticVars[fmt.Sprint(vm["name"])] = fmt.Sprint(vm["value"])
	}
	if staticVars["k"] != "42" {
		t.Errorf("静态那一栏该列出 k = 42，得到 %v", staticVars)
	}
	// Hover the same name: asking about k in the top frame should answer as well.
	hv := c.request("evaluate", map[string]any{"expression": "k", "frameId": num(f0["id"]), "context": "hover"})
	if bodyOf(hv)["result"] != "42" {
		t.Errorf("悬停 k 该得到 42，实际 %v", bodyOf(hv))
	}

	// Pause: press pause, then resume; the next statement should stop with reason pause.
	// (Every statement checks back with the host, so the flag is visible on the next statement.)
	// An output event may arrive first while waiting - the paused statement itself writes to the screen, which is normal.
	c.request("pause", nil)
	c.request("continue", nil)
	var out strings.Builder
	paused := c.takeEvent("stopped", &out)
	if bodyOf(paused)["reason"] != "pause" {
		t.Errorf("按了暂停该停在下一句，理由该是 pause，实际 %v", bodyOf(paused))
	}

	c.request("continue", nil)
	c.takeEvent("terminated", &out)
	if !strings.Contains(out.String(), "42") {
		t.Errorf("程序自己印的东西没看到，只看到 %q", out.String())
	}
}

// When a line has no statement, the breakpoint must honestly report that it cannot bind - otherwise the editor draws a filled dot and the program never stops there.
func TestBreakpointOnALineWithNoStatement(t *testing.T) {
	nf := nfExe(t)
	dir := t.TempDir()
	src := filepath.Join(dir, "main.nf")
	if err := os.WriteFile(src, []byte(dapProgram), 0o644); err != nil {
		t.Fatalf("备料失败：%v", err)
	}
	c := startDAP(t, nf)
	defer c.cmd.Process.Kill()

	c.request("initialize", nil)
	c.wantEvent("initialized")
	c.request("launch", map[string]any{"program": filepath.ToSlash(src)})
	got := c.request("setBreakpoints", map[string]any{
		"source":      map[string]any{"path": filepath.ToSlash(src)},
		"breakpoints": []map[string]any{{"line": 4}}, // that line contains only a closing brace
	})
	list, _ := bodyOf(got)["breakpoints"].([]any)
	if len(list) != 1 {
		t.Fatalf("该回一条，得到 %v", bodyOf(got))
	}
	bp, _ := list[0].(map[string]any)
	if bp["verified"] == true {
		t.Errorf("只有右花括号的一行钉不住，别报成钉上了：%v", bp)
	}
	if msg, _ := bp["message"].(string); msg == "" {
		t.Errorf("钉不住要说清为什么：%v", bp)
	}
}

// dapThrowProgram is a sample for the throw path: the throw on line 7 has a handler, the one on line 12 does not,
// and both are raised by the runtime itself (the index-out-of-bounds 10031 on line 2) - the most common case.
// When stopped, the top frame should be pick (line 2) and the caller the line 12 that made the call.
const dapThrowProgram = "method pick(xs: list<int>, at: int): int {\n" +
	"    return xs[at]\n" +
	"}\n" +
	"\n" +
	"let nums: list<int> = [1, 2, 3]\n" +
	"try {\n" +
	"    console.print(pick(nums, 9))\n" +
	"} catch (code, msg, at) {\n" +
	"    console.print(\"有人接住\", code)\n" +
	"}\n" +
	"console.print(\"照旧往下跑\")\n" +
	"console.print(pick(nums, 9))\n"

// startThrowDebug starts one debug session; the caller decides whether launch carries breakOnThrow.
func startThrowDebug(t *testing.T, throwStop bool) (*dapClient, string, func()) {
	t.Helper()
	nf := nfExe(t)
	dir := t.TempDir()
	src := filepath.Join(dir, "p.nf")
	if err := os.WriteFile(src, []byte(dapThrowProgram), 0o644); err != nil {
		t.Fatalf("备料失败：%v", err)
	}
	c := startDAP(t, nf)
	c.request("initialize", map[string]any{"adapterID": "nf"})
	c.wantEvent("initialized")
	launch := map[string]any{"program": filepath.ToSlash(src)}
	if throwStop {
		launch["breakOnThrow"] = true
	}
	c.request("launch", launch)
	c.request("configurationDone", nil)
	return c, filepath.Base(src), func() { c.cmd.Process.Kill() }
}

// With breakOnThrow enabled: the handled throw runs to completion without stopping, the unhandled one stops at the throw.
// When stopped, the stack and that frame's locals are readable: the trap is at @throw, before lowering, so the intermediate frames have not been reused yet.
func TestBreakOnThrowStopsOnlyUncaught(t *testing.T) {
	c, name, kill := startThrowDebug(t, true)
	defer kill()

	var out strings.Builder
	stop := c.takeEvent("stopped", &out)
	if bodyOf(stop)["reason"] != "exception" {
		t.Fatalf("该停在抛出上，理由却是 %v（已经攒到的输出：%q）", bodyOf(stop), out.String())
	}

	st := c.request("stackTrace", map[string]any{"threadId": 1})
	frames := listOf(bodyOf(st)["stackFrames"])
	if len(frames) < 2 {
		t.Fatalf("栈里至少要有 pick 与顶层两层，得到 %v", bodyOf(st))
	}
	f0, _ := frames[0].(map[string]any)
	if f0["name"] != "pick" || num(f0["line"]) != 2 {
		t.Errorf("栈顶该是 pick 的第 2 行，得到 %v", f0)
	}
	f1, _ := frames[1].(map[string]any)
	if num(f1["line"]) != 12 {
		t.Errorf("上一层该是写下那一次调用的第 12 行，得到 %v", f1)
	}

	sc := c.request("scopes", map[string]any{"frameId": num(f0["id"])})
	ref := 0
	for _, s := range listOf(bodyOf(sc)["scopes"]) {
		sm, _ := s.(map[string]any)
		if sm["name"] == "Locals" {
			ref = num(sm["variablesReference"])
		}
	}
	if ref == 0 {
		t.Fatalf("那一帧没有可问的局部作用域：%v", bodyOf(sc))
	}
	vr := c.request("variables", map[string]any{"variablesReference": ref})
	vals := map[string]string{}
	for _, v := range listOf(bodyOf(vr)["variables"]) {
		vm, _ := v.(map[string]any)
		vals[fmt.Sprint(vm["name"])] = fmt.Sprint(vm["value"])
	}
	if vals["at"] != "9" {
		t.Errorf("停住那一刻 at 该是 9，得到 %v", vals)
	}

	// Resume: this throw reaches the outermost handler, and the screen still shows the "error occurred..." line and the full call chain.
	// Location text whose path contains a drive letter keeps only the file name, so those two chain lines are matched by p.nf.
	c.request("continue", nil)
	c.takeEvent("terminated", &out)
	got := out.String()
	if !strings.Contains(got, "有人接住 10031") || !strings.Contains(got, "照旧往下跑") {
		t.Errorf("有人接住的那一次不该停，实际输出：%q", got)
	}
	want := []string{"error (10031): index out of bounds", name + ":2:14 pick", name + ":12:15 " + name}
	for _, w := range want {
		if !strings.Contains(got, w) {
			t.Errorf("放行之后要看到的 %q 没看到，实际输出：%q", w, got)
		}
	}
}

// dapFinallyProgram covers a throw path that carries a `finally` block: the throw on line 7 is unhandled,
// cleanup on line 9 runs, and `@rethrow` then continues unwinding.
// A frame with only `try / finally` also counts as a catch record in the handler chain (its target is the start of the cleanup block),
// so @throw treats the throw as handled and does not query it; the query happens at @rethrow,
// and the stop is at this frame's cleanup, not at the innermost throw. The same throw is queried once.
const dapFinallyProgram = "method pick(xs: list<int>, at: int): int {\n" +
	"    return xs[at]\n" +
	"}\n" +
	"\n" +
	"let nums: list<int> = [1, 2, 3]\n" +
	"try {\n" +
	"    console.print(pick(nums, 9))\n" +
	"} finally {\n" +
	"    console.print(\"收尾这一次\")\n" +
	"}\n"

// An unhandled throw with a cleanup block stops only once; after that stop the cleanup runs and the program exits with status 1.
func TestBreakOnThrowStopsOnceThroughFinally(t *testing.T) {
	nf := nfExe(t)
	dir := t.TempDir()
	src := filepath.Join(dir, "q.nf")
	if err := os.WriteFile(src, []byte(dapFinallyProgram), 0o644); err != nil {
		t.Fatalf("备料失败：%v", err)
	}
	c := startDAP(t, nf)
	defer c.cmd.Process.Kill()

	c.request("initialize", map[string]any{"adapterID": "nf"})
	c.wantEvent("initialized")
	c.request("launch", map[string]any{"program": filepath.ToSlash(src), "breakOnThrow": true})
	c.request("configurationDone", nil)

	var out strings.Builder
	stop := c.takeEvent("stopped", &out)
	if bodyOf(stop)["reason"] != "exception" {
		t.Fatalf("该停在没人接住的那一次抛出上，理由却是 %v（攒到的输出：%q）", bodyOf(stop), out.String())
	}
	st := c.request("stackTrace", map[string]any{"threadId": 1})
	frames := listOf(bodyOf(st)["stackFrames"])
	if len(frames) < 1 {
		t.Fatalf("调用栈是空的：%v", bodyOf(st))
	}
	c.request("continue", nil)
	c.takeEvent("terminated", &out)
	got := out.String()
	if !strings.Contains(got, "收尾这一次") {
		t.Errorf("停过之后那一段收尾要跑完，实际输出：%q", got)
	}
	if !strings.Contains(got, "error (10031): index out of bounds") {
		t.Errorf("放行之后要打出的那一句没看到，实际输出：%q", got)
	}
	// The same throw must not be queried twice: @throw marks it handled and only @rethrow queries it, once.
	if extra := c.countEvent("stopped"); extra != 0 {
		t.Errorf("同一条抛出停了两遍（多 %d 次）：%q", extra, got)
	}
}

// With the switch off (the default): never stop - the program runs to exit,
// and the screen still shows the "error occurred..." line and the full call chain.
func TestBreakOnThrowOffRunsThrough(t *testing.T) {
	c, name, kill := startThrowDebug(t, false)
	defer kill()

	var out strings.Builder
	c.takeEvent("terminated", &out)
	got := out.String()
	for _, w := range []string{"有人接住 10031", "照旧往下跑", "error (10031): index out of bounds", name + ":2:14 pick"} {
		if !strings.Contains(got, w) {
			t.Errorf("关着开关时也要看到的 %q 没看到，实际输出：%q", w, got)
		}
	}
}
