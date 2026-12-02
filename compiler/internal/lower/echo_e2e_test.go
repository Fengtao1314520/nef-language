// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

// echo_e2e_test.go compiles samples/echo.nf into a real artifact, starts it, and connects from
// another process to run it through.
//
// What is pinned is this public sample itself: command-line arguments come in, the port is
// obtainable, the waiting-for-connection line actually prints, `accept` receives a handle that
// can send and receive, one connection can echo several rounds, and when the other side closes,
// this one cleans up and exits on its own.
// If the sample is written wrong or the language layer regresses, this sounds the alarm first.

package lower_test

import (
	"bufio"
	"io"
	"net"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"

	"neflang.org/nf/internal/exetest"
)

func TestSampleEchoServesGoClient(t *testing.T) {
	const srcPath = "../../../samples/echo.nf"
	raw, err := os.ReadFile(srcPath)
	if err != nil {
		t.Fatalf("reading sample failed: %v", err)
	}
	port := freePort(t)
	exe := exetest.Write(t, buildAt(t, srcPath, string(raw)), "nf-echo.exe")

	cmd := exec.Command(exe, strconv.Itoa(port))
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatalf("cannot connect to stdout: %v", err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatalf("sample will not start: %v", err)
	}
	lines := make(chan string, 8)
	go func() {
		sc := bufio.NewScanner(out)
		for sc.Scan() {
			lines <- sc.Text()
		}
		close(lines)
	}()
	// If any step cannot proceed, kill this one first, otherwise it will linger outside this test
	// process holding the port.
	fail := func(f string, args ...any) {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		t.Fatalf(f, args...)
	}
	next := func(what string) string {
		select {
		case got := <-lines:
			return got
		case <-time.After(20 * time.Second):
			fail("%s: cannot wait for the next line", what)
		}
		return ""
	}

	if got := next("waiting for port line"); got != "waiting on port: "+strconv.Itoa(port) {
		fail("first line should be \"waiting on port: %d\", got %q", port, got)
	}

	c, derr := net.Dial("tcp", "127.0.0.1:"+strconv.Itoa(port))
	if derr != nil {
		fail("cannot connect to the sample I started: %v", derr)
	}
	// Echo two rounds: the second proves that after receiving the echo, that `recv_into` is still
	// waiting on this connection, rather than taking one and packing up.
	for _, word := range []string{"ping-one", "ping-two"} {
		if _, werr := c.Write([]byte(word)); werr != nil {
			_ = c.Close()
			fail("sending %q cannot go out: %v", word, werr)
		}
		back := make([]byte, len(word))
		_ = c.SetReadDeadline(time.Now().Add(20 * time.Second))
		if _, rerr := io.ReadFull(c, back); rerr != nil {
			_ = c.Close()
			fail("回声 %q 没读回来：%v", word, rerr)
		}
		if string(back) != word {
			_ = c.Close()
			fail("回声不对：%q 要 %q", string(back), word)
		}
	}
	if got := next("connection accepted"); strings.TrimSpace(got) != "connection accepted" {
		_ = c.Close()
		fail("连进来之后那一句不对：%q", got)
	}
	if err := c.Close(); err != nil {
		fail("客户端这一头关不掉：%v", err)
	}
	if got := next("peer closed; shutting down"); strings.TrimSpace(got) != "peer closed; shutting down" {
		fail("对方关了之后那一句不对：%q", got)
	}
	// After sending the closing line this program should exit by itself with code 0.
	select {
	case extra := <-lines:
		if strings.TrimSpace(extra) != "" {
			fail("收摊之后还多印了一行：%q", extra)
		}
	case <-time.After(20 * time.Second):
		fail("对方都关了，这一份还没退出")
	}
	if err := cmd.Wait(); err != nil {
		fail("样例收尾不干净：%v", err)
	}
}
