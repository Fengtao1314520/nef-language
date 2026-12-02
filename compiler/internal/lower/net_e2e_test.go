// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

package lower_test

import (
	"bufio"
	"net"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"

	"neflang.org/nf/internal/exetest"
)

// net_e2e_test.go covers this group of `net` members: the TCP client and server.
//
// Ports are always obtained on the spot (`freePort`: ask the system for an unused one, read it, and
// return it immediately); a fixed port would collide with processes on other machines. The peer is
// either the same nf program (it listens and connects itself; the loopback backlog accepts the
// case leaves the local machine. There is no test of outside network access: those need data written to files that day and an offline switch to be reliable, while what is checked here is only this layer's own connectivity.

// to files that day and an offline switch to be reliable, while what is checked here is only this layer's own connectivity.
//
// freePort obtains a free local port: listen once, read the port number, and close immediately.
// timing gap in this implementation, showing as 10104 (address or port unavailable) in the matching test, which passes on a rerun.
func freePort(t *testing.T) int {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("拿一个空端口都拿不到：%v", err)
	}
	n := l.Addr().(*net.TCPAddr).Port
	if err := l.Close(); err != nil {
		t.Fatalf("还端口没成：%v", err)
	}
	return n
}

// echoOnce starts an echo server for one connection: receive a segment, send it back unchanged, and close.
// It returns the port it listened on and a cleanup function.
func echoOnce(t *testing.T) (int, func()) {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("回声服务起不来：%v", err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		c, err := l.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		buf := make([]byte, 4096)
		for {
			_ = c.SetReadDeadline(time.Now().Add(5 * time.Second))
			n, err := c.Read(buf)
			if n > 0 {
				if _, werr := c.Write(buf[:n]); werr != nil {
					return
				}
			}
			if err != nil || n == 0 {
				return
			}
		}
	}()
	return l.Addr().(*net.TCPAddr).Port, func() {
		_ = l.Close()
		select {
		case <-done:
		case <-time.After(6 * time.Second):
		}
	}
}

// echoServe starts a continuously serving echo server: for each connection it sends the received
// bytes straight back until the caller runs stop. `echoOnce` serves one connection; the per-round growth tests run thousands of rounds and use this one.
func echoServe(t *testing.T) (int, func()) {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("回声服务起不来：%v", err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			c, err := l.Accept()
			if err != nil {
				return // stop has closed the listening handle: that error is the server's shutdown signal
			}
			go func() {
				defer c.Close()
				buf := make([]byte, 4096)
				for {
					_ = c.SetReadDeadline(time.Now().Add(15 * time.Second))
					n, err := c.Read(buf)
					if n > 0 {
						if _, werr := c.Write(buf[:n]); werr != nil {
							return
						}
					}
					if err != nil || n == 0 {
						return
					}
				}
			}()
		}
	}()
	return l.Addr().(*net.TCPAddr).Port, func() {
		_ = l.Close()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
		}
	}
}

// TestNetSelfServe listens, connects, and accepts inside one program, sending a message each way.
//
// This covers the whole path of the layer: handles can be created, connected, used to send and
// invalidated" has not closed a handle still in use (the listener and two sockets share a block but have distinct lifetimes).
func TestNetSelfServe(t *testing.T) {
	p := freePort(t)
	got, code := run(t, `
let port:int = `+strconv.Itoa(p)+`
let srv:Listener = net.listen(port)
let cli:Socket = net.connect("127.0.0.1", port, 3000)
let acc:Socket = srv.accept()
let msg:Bytes = "ping".to_bytes()
console.print(cli.send(msg))
let got:Bytes = bytes.allocate(16)
let n:int = acc.recv_into(got)
console.print(n, text.from_bytes(got.slice(0, n)))
console.print(acc.send(got.slice(0, n)))
let back:Bytes = bytes.allocate(16)
console.print(cli.recv_into(back))
console.print(text.from_bytes(back.slice(0, 4)))
console.print(cli, srv)
`)
	want := "4\n4 ping\n4\n4\nping\nSocket Listener\n"
	if got != want || code != 0 {
		t.Fatalf("自己跟自己走不通：\n got %q 码 %d\nwant %q", got, code, want)
	}
}

// TestNetAddressSendAllAndPeer pins four new network shapes: the bind address of net.listen,
// socket.peer_address in dotted decimal, send_all's full-block resending, and recv_into's offset.
// Only loopback is bound to avoid competing for interfaces with other tests; the port is obtained on the spot.
func TestNetAddressSendAllAndPeer(t *testing.T) {
	p := freePort(t)
	got, code := run(t, `
let port:int = `+strconv.Itoa(p)+`
let srv:Listener = net.listen(port, "127.0.0.1")
let cli:Socket = net.connect("127.0.0.1", port, 3000)
let acc:Socket = srv.accept()
console.print(acc.peer_address(), cli.peer_address())
let msg:Bytes = "hello".to_bytes()
console.print(cli.send_all(msg))
let buf:Bytes = bytes.allocate(16)
let n:int = acc.recv_into(buf, 4)
console.print(n, text.from_bytes(buf.slice(4, 4+n)))
`)
	want := "127.0.0.1 127.0.0.1\n5\n5 hello\n"
	if got != want || code != 0 {
		t.Fatalf("地址/补发/偏移那几条不对：\n got %q 码 %d\nwant %q", got, code, want)
	}
	// Omitting the address still binds all interfaces and works exactly as before.
	got, code = run(t, `
let port:int = `+strconv.Itoa(p)+`
let srv:Listener = net.listen(port)
srv.close()
console.print("默认地址可用")
`)
	if got != "默认地址可用\n" || code != 0 {
		t.Fatalf("省掉地址那条不对: got %q 码 %d", got, code)
	}
}

// TestNetToGoServer covers nf as client and Go as server: text, binary data, and the "bytes sent" result.
func TestNetToGoServer(t *testing.T) {
	port, stop := echoOnce(t)
	defer stop()
	got, code := run(t, `
let cli:Socket = net.connect("127.0.0.1", `+strconv.Itoa(port)+`, 3000)
let msg:Bytes = "甲a".to_bytes()
console.print(cli.send(msg))
let back:Bytes = bytes.allocate(8)
let n:int = cli.recv_into(back)
console.print(n, text.from_bytes(back.slice(0, n)))
cli.close()
`)
	want := "4\n4 甲a\n"
	if got != want || code != 0 {
		t.Fatalf("客户端这一头不对：\n got %q 码 %d\nwant %q", got, code, want)
	}
}

// TestNetServeGoClient covers the reverse: nf is the server and Go connects in.
//
// A real executable (`nf build` output) is used because it must be connected to by another process
// the test connects only after reading it, to avoid connecting too early.
func TestNetServeGoClient(t *testing.T) {
	port := freePort(t)
	src := `
let port:int = text.to_int(args[0])
let srv:Listener = net.listen(port)
console.print("ready")
let c:Socket = srv.accept()
let buf:Bytes = bytes.allocate(32)
let n:int = c.recv_into(buf)
c.send(buf.slice(0, n))
console.print(n)
`
	path := exetest.Write(t, build(t, src), "nf-server.exe")
	cmd := exec.Command(path, strconv.Itoa(port))
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatalf("接不上标准输出：%v", err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatalf("服务器起不来：%v", err)
	}
	lines := make(chan string, 4)
	go func() {
		sc := bufio.NewScanner(out)
		for sc.Scan() {
			lines <- sc.Text()
		}
		close(lines)
	}()
	// Any failure kills the child process before reporting, so no server process is left behind.
	fail := func(f string, args ...any) {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		t.Fatalf(f, args...)
	}
	var ready string
	select {
	case ready = <-lines:
	case <-time.After(15 * time.Second):
		fail("等不到服务器那一句 ready")
	}
	if strings.TrimSpace(ready) != "ready" {
		fail("第一行要的是 ready，得到 %q", ready)
	}
	c, cerr := net.Dial("tcp", "127.0.0.1:"+strconv.Itoa(port))
	if cerr != nil {
		fail("连不上自己起的服务器：%v", cerr)
	}
	if _, werr := c.Write([]byte("hi there")); werr != nil {
		_ = c.Close()
		fail("送不出去：%v", werr)
	}
	echo := make([]byte, 16)
	_ = c.SetReadDeadline(time.Now().Add(15 * time.Second))
	n, rerr := c.Read(echo)
	_ = c.Close()
	if rerr != nil || n == 0 {
		fail("回声没读回来：%v（%q）", rerr, echo[:n])
	}
	if string(echo[:n]) != "hi there" {
		fail("回声不对：%q", string(echo[:n]))
	}
	var count string
	select {
	case count = <-lines:
	case <-time.After(15 * time.Second):
		fail("服务器没报它收到几个字节")
	}
	if count != "8" {
		fail("服务器自己报的字节数不对：%q", count)
	}
	if err := cmd.Wait(); err != nil {
		fail("服务器收尾不干净：%v", err)
	}
}

// unresolvableHost is a host name whose failure to resolve is decidable locally: one label longer
// than 63 characters, so GetAddrInfoW reports a name error without asking DNS. `*.invalid` is not
// used because this machine's DNS maps nonexistent domains to 198.18.0.x (a proxy's virtual
// mapping for 10103, not this machine's DNS configuration.
func unresolvableHost() string {
	return strings.Repeat("nef-no-such-host-", 5)
}

// TestNetCodes checks on which paths each of the four error codes in the 10100 band is raised.
// shape without asserting the system-specific part.
func TestNetCodes(t *testing.T) {
	dead := freePort(t) // a port with no listener: connection refused
	badName := unresolvableHost()
	cases := []struct {
		name, src, want string
	}{
		{"端口没人听", `let s:Socket = net.connect("127.0.0.1", ` + strconv.Itoa(dead) + `, 2000)`,
			"error (10101): cannot connect to this address"},
		{"名字解析不到", `let s:Socket = net.connect("` + badName + `", 80, 2000)`,
			"error (10103): cannot resolve " + badName + " (this address)"},
		{"端口是 0", `let l:Listener = net.listen(0)`, "error (10104): this address or port is not usable"},
		{"端口越界", `let s:Socket = net.connect("127.0.0.1", 70000, 2000)`, "error (10104): this address or port is not usable"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, code := run(t, c.src+"\n")
			if code != 1 || !strings.Contains(got, c.want) {
				t.Fatalf("得到 %q 码 %d，要含 %q", got, code, c.want)
			}
			if !strings.Contains(got, "(system code ") {
				t.Fatalf("消息里要带上系统给的原号码：%q", got)
			}
		})
	}
}

// TestNetRecvTimeout checks that timeouts cover sending and receiving (`getaddrinfo` has no timeout
// `recv_into` must raise 10102 at the millisecond count given to `net.connect`.
func TestNetRecvTimeout(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("起不来：%v", err)
	}
	defer l.Close()
	port := l.Addr().(*net.TCPAddr).Port
	hang := make(chan struct{})
	go func() {
		defer close(hang)
		c, err := l.Accept()
		if err != nil {
			return
		}
		// test process does not leave a connection that never returns.
		time.Sleep(8 * time.Second)
		_ = c.Close()
	}()
	got, code := run(t, `
let s:Socket = net.connect("127.0.0.1", `+strconv.Itoa(port)+`, 400)
let buf:Bytes = bytes.allocate(8)
console.print(s.recv_into(buf))
`)
	if code != 1 || !strings.Contains(got, "error (10102): timed out waiting for a reply") {
		t.Fatalf("超时那一条不对：\n got %q 码 %d", got, code)
	}
	<-hang
}

// TestListenerScopeEndFreesPort checks that "close automatically at end of scope" is really emitted:
// a listening handle is created in a callee, and as soon as it returns the same port must be free -
// a second handle can bind it, proving `closesocket` ran there.
// A listener rather than a socket is chosen because the check is unambiguous: a still-open port
// cannot be bound (10104, system error 10048), with no need to wait for process exit or depend on
// timing. `TestNetConnectLoopReleases` only covers "a thousand rounds without crashing" - it still
// case supplies the evidence that the close is emitted.
func TestListenerScopeEndFreesPort(t *testing.T) {
	p := freePort(t)
	got, code := run(t, `
let port:int = `+strconv.Itoa(p)+`
method hold(p:int) {
    let first:Listener = net.listen(p)
}
hold(port)
let second:Listener = net.listen(port)
console.print("又绑得上")
`)
	want := "又绑得上\n"
	if got != want || code != 0 {
		t.Fatalf("里层那只没在名字作废处关掉：\n got %q 码 %d\nwant %q", got, code, want)
	}
}

// TestNetClosedHandleIsVoid checks "using a handle after close is invalid": `close()` zeroes the
// slot, so accessing a member through that name is 10092, not a second system close or a receive on the stale handle.
func TestNetClosedHandleIsVoid(t *testing.T) {
	port, stop := echoOnce(t)
	defer stop()
	got, code := run(t, `
let s:Socket = net.connect("127.0.0.1", `+strconv.Itoa(port)+`, 3000)
s.close()
let buf:Bytes = bytes.allocate(4)
console.print(s.recv_into(buf))
`)
	if code != 1 || !strings.Contains(got, "error (10092): null reference dereference") {
		t.Fatalf("关过再用要按空句柄那一条说：%q 码 %d", got, code)
	}
}

// TestNetConnectLoopReleases checks the "repeatedly create handles" path works: one connection per
// round for a thousand rounds, automatically closed at end of name, without crashing.
//
// It cannot prove that the close was emitted - removing `@net_close` in `releaseOne`
// (`internal/lower/lower.go`) still passes these rounds, because what leaks is the peer's temporary
// port and the system allows a second connection. `TestListenerScopeEndFreesPort` supplies that evidence.
//
// The round count cannot keep growing: on this machine this "peer closes first" pattern holds
// temporary ports for a while, and several thousand rounds hit 10048 (address or port unavailable) -
// a system port-table limit, not an ownership problem. Per-round bytes are covered by `TestHeapSlopeHandles`: 5,000 rounds connecting once each, measuring exactly the byte count.
func TestNetConnectLoopReleases(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("起不来：%v", err)
	}
	defer l.Close()
	port := l.Addr().(*net.TCPAddr).Port
	stop := make(chan struct{})
	go func() {
		for {
			select {
			case <-stop:
				return
			default:
			}
			c, aerr := l.Accept()
			if aerr != nil {
				return
			}
			_ = c.Close() // close immediately: every round on the other side is connect and close at once
		}
	}()
	got, code := run(t, `
let total:int = 0
for (i:int from 0 until 1000) {
    let s:Socket = net.connect("127.0.0.1", `+strconv.Itoa(port)+`, 3000)
    total = total + 1
}
console.print(total)
`)
	close(stop)
	if got != "1000\n" || code != 0 {
		t.Fatalf("四千圈各连一次不对：\n got %q 码 %d", got, code)
	}
}
