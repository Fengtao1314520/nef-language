// Without starting a browser, listen and connect a socket pair locally and check three things:
// a large byte block is echoed unchanged; a message split into two fragments is reassembled;
// a ping from the peer (opcode 9) gets a pong (opcode 10) back.
//
// math.set_seed fixes the four mask bytes, so two runs of this program send identical bytes.
//
// Run from the repository root: ./nf.exe webtest/selftest/socket_check.nf

import wt from "libs/web_test"

// The peer socket: bytes read are accumulated, taken as needed, and the consumed prefix is then removed.
class Peer {
    sock:Socket
    kept:Bytes

    method pull() {
        let block:Bytes = bytes.allocate(8192)
        let n:int = this.sock.recv_into(block)
        if (n <= 0) {
            throw (202, "对面先关了这条连接")
        }
        let old:Bytes = take this.kept
        this.kept = bytes.join([take old, block.slice(0, n)])
    }

    // Read until size bytes have arrived, return exactly size bytes (extra stays in the buffer)
    method read_up_to(size:int):Bytes {
        while (length(this.kept) < size) {
            this.pull()
        }
        return this.kept.slice(0, size)
    }

    method drop(size:int) {
        let all:Bytes = take this.kept
        this.kept = all.slice(size, length(all))
    }

    method send_raw(body:Bytes) {
        this.sock.send(body)
    }
}

class Door {
    listener:Listener
    port:int
}

// Ports start at 45000; on 10104 (occupied) add one and retry, up to one hundred times.
// The language has no 'bind any port then ask its number' operation, so the caller remembers the port.
method open_door():Door {
    let out:Door = new Door()
    let p:int = 45000
    let done:boolean = false
    while (!done) {
        try {
            out.listener = net.listen(p)
            done = true
        } catch (code, msg, at) {
            if (code != 10104) {
                throw (code, msg)
            }
            p = p + 1
            if (p > 45100) {
                exit (1, "从 45000 起一百个端口都被占着")
            }
        }
    }
    out.port = p
    return out
}

method from_numbers(xs:list<int>):Bytes {
    let out:Bytes = bytes.allocate(length(xs))
    for (i:int from 0 until length(xs)) {
        out[i] = xs[i] as byte
    }
    return out
}

method check_int(title:string, got:int, want:int):boolean {
    if (got != want) {
        console.print("失败  " + title, "给", got, "要", want)
        return false
    }
    console.print("通过  " + title)
    return true
}

method check_true(title:string, got:boolean):boolean {
    if (!got) {
        console.print("失败  " + title, "要真，给的是假")
        return false
    }
    console.print("通过  " + title)
    return true
}

let bad:int = 0
math.set_seed(20261021)

let door:Door = open_door()
let client:Socket = net.connect("127.0.0.1", door.port, 5000)
let peer_sock:Socket = door.listener.accept()
let peer:Peer = new Peer(sock: take peer_sock, kept: bytes.allocate(0))
let b:wt.Browser = wt.wrap_socket(take client)
console.print("自己连自己，端口", door.port)

// 1. A 20,000-byte payload is compressed into one frame, sent, decoded by the peer, and compared.
let body_text:string = "x".repeat(20000)
let frame:Bytes = wt.build_frame(body_text, from_numbers([1, 2, 3, 4]))
let frame_size:int = length(frame)
b.send_all_bytes(frame)
let got_back:Bytes = peer.read_up_to(frame_size)
let ok1:boolean = check_int("一、对面收到的字节数", length(got_back), frame_size)
if (!ok1) {
    bad = bad + 1
}
let one:wt.Frame = wt.read_frame(got_back)
let ok2:boolean = check_true("一、拆得开", one.ready)
if (!ok2) {
    bad = bad + 1
}
let two_text:string = "x".repeat(20000)
let ok3:boolean = check_int("一、正文的字符数", length(text.from_bytes(one.payload)), length(two_text))
if (!ok3) {
    bad = bad + 1
}
peer.drop(frame_size)

// 2. The peer sends one message in two fragments: the first has FIN clear (0x01), the second is a continuation with FIN set (0x80).
let frag_head:Bytes = from_numbers([0x01, 0x02, 65, 66])
let frag_tail:Bytes = from_numbers([0x80, 0x02, 67, 68])
peer.send_raw(bytes.join([take frag_head, take frag_tail]))
let msg_a:string = b.next_message()
let ok4:boolean = check_true("二、两段拼成一条", msg_a == "ABCD")
if (!ok4) {
    bad = bad + 1
}

// 3. The peer sends an empty ping (0x89 0x00); this side must pong, followed by a complete message so the
//    read does not block waiting.
let ping:Bytes = from_numbers([0x89, 0x00, 0x81, 0x02, 65, 66])
peer.send_raw(ping)
let msg_b:string = b.next_message()
let ok5:boolean = check_true("三、ping 之后照常收到一条消息", msg_b == "AB")
if (!ok5) {
    bad = bad + 1
}
let pong:Bytes = peer.read_up_to(6)
let ok6:boolean = check_int("三、pong 的第一个字节是 0x8A", pong[0] as int, 0x8A)
if (!ok6) {
    bad = bad + 1
}
let ok7:boolean = check_int("三、pong 的长度那个位置是 0x80（掩码位加上零个字节）", pong[1] as int, 0x80)
if (!ok7) {
    bad = bad + 1
}

// 4. A notification without an id arrives before the reply; matching the reply must skip it and must not throw 10092.
//    (This really happens in a browser: a notification arrives immediately after Target.attachToTarget.)
let key_a:Bytes = from_numbers([9, 8, 7, 6])
let key_b:Bytes = from_numbers([9, 8, 7, 6])
let notice:Bytes = wt.build_frame("{\"method\":\"Target.targetCreated\",\"params\":{}}", key_a)
let answer:Bytes = wt.build_frame("{\"id\":1,\"result\":{\"ok\":true}}", key_b)
peer.send_raw(bytes.join([take notice, take answer]))
let got_reply:string = b.call("Nop", "{}")
let ok8:boolean = check_true("四、跳过头上那条通知，认回了自己的答复", got_reply == "{\"id\":1,\"result\":{\"ok\":true}}")
if (!ok8) {
    bad = bad + 1
}

b.close()
console.print("—— 自测跑完，失败", bad, "处")
if (bad > 0) {
    exit (1, "收发那一段有 " + number.to_string(bad) + " 处不对")
}
console.print("all passed")
