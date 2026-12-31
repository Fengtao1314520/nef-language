// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

package check

import "testing"

func TestChannelShapes(t *testing.T) {
	expectOK(t, `let ch:Channel<int> = channel.new<int>(4)
let copy:Channel<int> = ch.clone()
let v:int = 7
ch.send(take v)
let got:int = ch.recv()
ch.close()
console.print(got)
`)
	expectOK(t, `let ch:Channel<string> = channel.new<string>(2)
let s:string = "a" + "b"
ch.send(take s)
let got:string = ch.recv()
ch.close()
console.print(got)
`)
	expectOK(t, `method send_one(take out:Channel<int>):int {
    let n:int = 1
    out.send(take n)
    out.close()
    return 1
}
let ch:Channel<int> = channel.new<int>(2)
let w:Thread<int> = thread.start(send_one, ch.clone())
console.print(ch.recv(), w.wait())
`)
}

func TestChannelRejections(t *testing.T) {
	expectErr(t, `let ch:Channel<int> = channel.new(4)`,
		"channel.new requires exactly one explicit type argument, got 0")
	expectErr(t, `let ch:Channel<object> = channel.new<object>(4)`,
		"type object cannot be sent across threads")
	expectErr(t, `let ch:Channel<Socket> = channel.new<Socket>(4)`,
		"type Socket cannot be sent across threads")
	expectErr(t, `let ch:list<Channel<int>> = []`,
		"system handle type Channel<int> cannot be stored in 'list'")
	expectErr(t, `let ch:Channel<int> = channel.new<int>(4)
let v:int = 1
ch.send(v)`, "argument 'v' is passed to a 'take' parameter; write 'take v' to transfer ownership")
	expectErr(t, `let ch:Channel<int> = channel.new<int>(4)
ch.send("bad")`, "expected int, got string; types do not convert automatically")
}

func TestChannelCrossThreadOK(t *testing.T) {
	if !crossThreadOK(Type{Kind: Channel, Name: "Channel", Args: []Type{typeInt}}) {
		t.Fatal("Channel<int> must cross threads")
	}
	if !crossThreadOK(Type{Kind: Channel, Name: "Channel", Args: []Type{
		{Kind: List, Name: "list", Args: []Type{typeStr}},
	}}) {
		t.Fatal("Channel<list<string>> must cross threads")
	}
	if crossThreadOK(Type{Kind: Channel, Name: "Channel", Args: []Type{typeObj}}) {
		t.Fatal("Channel<object> must be rejected")
	}
	if !IsSystemHandle(Channel) {
		t.Fatal("Channel must be a system handle kind")
	}
	if !(Type{Kind: Channel, Name: "Channel", Args: []Type{typeInt}}).Nullable() {
		t.Fatal("Channel<T> must be nullable")
	}
	if got := (Type{Kind: Channel, Name: "Channel", Args: []Type{typeInt}}).Key(); got != "Channel<int>" {
		t.Fatalf("channel key = %q, want Channel<int>", got)
	}
}
