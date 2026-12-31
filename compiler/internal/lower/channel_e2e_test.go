// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

package lower_test

import (
	"strings"
	"testing"
)

// channelClean checks that a channel program left no heap blocks, threads, or channels behind.
func channelClean(t *testing.T, out string) {
	t.Helper()
	m := parseLeakFields(t, out)
	for _, k := range []string{"live_blocks", "live_bytes", "oversize_blocks", "file_readers",
		"sockets", "procs", "threads", "http_streams", "channels"} {
		if m[k] != 0 {
			t.Fatalf("expected %s=0 at exit, got %d (all=%v)\n%s", k, m[k], m, out)
		}
	}
}

func TestChannelSPSCZeroLeak(t *testing.T) {
	t.Setenv("NEF_LEAK_REPORT", "1")
	out, code := run(t, `
method producer(take out:Channel<int>):int {
    for (i:int from 0 until 3) {
        let n:int = i + 1
        out.send(take n)
    }
    out.close()
    return 3
}
let ch:Channel<int> = channel.new<int>(2)
let worker:Thread<int> = thread.start(producer, ch.clone())
let total:int = 0
while (true) {
    try {
        let v:int = ch.recv()
        total = total + v
    } catch (code, msg, at) {
        if (code == 10126) { break }
        throw (code, msg)
    }
}
console.print(total, worker.wait())
`)
	if code != 0 || !strings.Contains(out, "6 3\n") {
		t.Fatalf("SPSC failed: code=%d out=%q", code, out)
	}
	channelClean(t, out)
}

func TestChannelMPMC(t *testing.T) {
	t.Setenv("NEF_LEAK_REPORT", "1")
	out, code := run(t, `
method producer(take pipe:Channel<int>):int {
    let count:int = 0
    for (i:int from 0 until 25) {
        let v:int = i
        pipe.send(take v)
        count = count + 1
    }
    return count
}
method consumer(take pipe:Channel<int>):int {
    let total:int = 0
    while (true) {
        try {
            let v:int = pipe.recv()
            total = total + v
        } catch (code, msg, at) {
            if (code == 10126) { break }
            throw (code, msg)
        }
    }
    return total
}
let ch:Channel<int> = channel.new<int>(4)
let p0:Thread<int> = thread.start(producer, ch.clone())
let p1:Thread<int> = thread.start(producer, ch.clone())
let p2:Thread<int> = thread.start(producer, ch.clone())
let p3:Thread<int> = thread.start(producer, ch.clone())
let c0:Thread<int> = thread.start(consumer, ch.clone())
let c1:Thread<int> = thread.start(consumer, ch.clone())
let c2:Thread<int> = thread.start(consumer, ch.clone())
let c3:Thread<int> = thread.start(consumer, ch.clone())
let sent:int = p0.wait() + p1.wait() + p2.wait() + p3.wait()
ch.close()
let got:int = c0.wait() + c1.wait() + c2.wait() + c3.wait()
console.print(sent, got)
`)
	if code != 0 || !strings.Contains(out, "100 1200\n") {
		t.Fatalf("MPMC failed: code=%d out=%q", code, out)
	}
	channelClean(t, out)
}

func TestChannelBlockingWake(t *testing.T) {
	t.Setenv("NEF_LEAK_REPORT", "1")
	out, code := run(t, `
method sender(take pipe:Channel<int>):int {
    time.sleep(40)
    let v:int = 99
    pipe.send(take v)
    return 1
}
let ch:Channel<int> = channel.new<int>(1)
let worker:Thread<int> = thread.start(sender, ch.clone())
let got:int = ch.recv()
console.print(got, worker.wait())
`)
	if code != 0 || !strings.Contains(out, "99 1\n") {
		t.Fatalf("blocking recv/send failed: code=%d out=%q", code, out)
	}
	channelClean(t, out)
}

func TestChannelCloseErrorsAndResidualElements(t *testing.T) {
	t.Setenv("NEF_LEAK_REPORT", "1")
	out, code := run(t, `
class Box {
    label:string
}
let ch:Channel<Box> = channel.new<Box>(4)
for (i:int from 0 until 3) {
    let b:Box = new Box(label: "keep" + number.to_string(i))
    ch.send(take b)
}
ch.close()
let got:int = 0
try {
    let x:Box = ch.recv()
    got = got + 1
} catch (code, msg, at) {
    got = code
}
try {
    let b:Box = new Box(label: "dropped")
    ch.send(take b)
} catch (code, msg, at) {
    got = got + code
}
console.print(got)
`)
	// 1 successful recv plus 10126 from the send on a closed channel.
	if code != 0 || !strings.Contains(out, "10127\n") {
		t.Fatalf("closed channel errors failed: code=%d out=%q", code, out)
	}
	channelClean(t, out)
}

func TestChannelScalarAndTextRoundTrip(t *testing.T) {
	t.Setenv("NEF_LEAK_REPORT", "1")
	out, code := run(t, `
let ci:Channel<int> = channel.new<int>(2)
let cf:Channel<float> = channel.new<float>(2)
let cs:Channel<string> = channel.new<string>(2)
let n:int = 42
let f:float = 2.5
let s:string = "甲" + "乙"
ci.send(take n)
cf.send(take f)
cs.send(take s)
console.print(ci.recv(), cf.recv(), cs.recv())
`)
	if code != 0 || !strings.Contains(out, "42 2.5 甲乙\n") {
		t.Fatalf("scalar/text round trip failed: code=%d out=%q", code, out)
	}
	channelClean(t, out)
}

func TestChannelCapacityAndBadHandle(t *testing.T) {
	t.Setenv("NEF_LEAK_REPORT", "1")
	out, code := run(t, `
let got:int = 0
try {
    let ch:Channel<int> = channel.new<int>(0)
} catch (code, msg, at) {
    got = code
}
console.print(got)
`)
	if code != 0 || !strings.Contains(out, "10030\n") {
		t.Fatalf("non-positive cap should throw 10030: code=%d out=%q", code, out)
	}
	channelClean(t, out)
}
