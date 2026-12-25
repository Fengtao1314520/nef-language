// Encoding and decoding of WebSocket frames(RFC 6455 section 5).
//
// This file only handles the shape of one frame, not the content of a CDP message or which command it belongs to.
// The file is split because failure modes differ:a frame is malformed, it appears in a real browser as
// "this connection is no longer usable"(10105), The farther from the protocol text, the harder it is to locate a fault.
//
// Two writing constraints, verified in practice:
// 1. Content inside opening brackets may span lines; a newline after `[` or `,` is accepted.
// 2. the buffer passed to take_wire is a read-only borrow:read but not taken, the caller's buffer stays in its own
//    hands.so an incomplete frame also returns a copy(not the original block):the cost is one copy,
//    in exchange the buffer has one owner and is never destroyed in two places.

// The result of decoding one frame.a false ready means this block is not yet a full frame, payload is then empty,
// The result of splitting one frame off the front of a block: a false ready means the block is not a whole frame yet, and then payload is empty while rest is a copy of what was received.
export class Wire {
    ready:boolean
    fin:boolean
    opcode:int
    payload:Bytes
    rest:Bytes
}

// Encode one text as a frame to send:FIN plus the text opcode(1), length is encoded in three bands(under 126 uses one
// byte, under 65536 uses two, larger uses eight, all big-endian), followed by a four-byte masking key
// and the masked payload.frames sent by a client must always be masked.
// Packs one text frame: FIN plus opcode 1, the length in its three widths (one byte below 126, two below 65536, eight beyond that, all big-endian), then the four-byte masking key and the masked body. Everything a client sends is masked, and the key has to be exactly four bytes because the comparison values are written out as fixed text.
export method encode_text(payload:Bytes, key:Bytes):Bytes {
    return encode_frame(1, payload, key)
}

// Same as above, with the opcode supplied by a parameter:pong needs 10.
// The same packing with the opcode given from outside, which is what pong needs (10). Only frames with FIN set are packed here: every command we send fits one message, so nothing is continued.
export method encode_frame(opcode:int, payload:Bytes, key:Bytes):Bytes {
    if (length(key) != 4) {
        throw (203, "掩码密钥要四个字节")
    }
    let n:int = length(payload)
    let head:int = 2
    if (n >= 126) {
        if (n < 65536) {
            head = 4
        } else {
            head = 10
        }
    }
    let out:Bytes = bytes.allocate(head + 4 + n)
    out[0] = (0x80 | opcode) as byte
    if (head == 2) {
        out[1] = (0x80 + n) as byte
    } else if (head == 4) {
        out[1] = 0xFE as byte
        out[2] = ((n >> 8) & 255) as byte
        out[3] = (n & 255) as byte
    } else {
        out[1] = 0xFF as byte
        for (i:int from 0 until 8) {
            let shift:byte = ((7 - i) * 8) as byte
            out[2 + i] = ((n >> shift) & 255) as byte
        }
    }
    for (i:int from 0 until 4) {
        out[head + i] = key[i]
    }
    for (i:int from 0 until n) {
        let one:int = payload[i] as int
        let m:int = key[i & 3] as int
        out[head + 4 + i] = (one ^ m) as byte
    }
    return out
}

// Take the first frame from the head of a byte block.the function consumes the input block(the caller's name is then void),
// Wire.rest is the unused remainder:after a successful decode, what is left after the header and payload,
// when incomplete, it is a copy of the whole block.
// Splits the first frame off a block. The block handed in is this function's to dispose of (the caller's name is spent on the way in), and Wire.rest is what is left over: a fresh copy when a frame came off, a copy of what was received when it did not.
export method take_wire(buf:Bytes):Wire {
    let out:Wire = new Wire()
    out.ready = false
    out.payload = bytes.allocate(0)
    let n:int = length(buf)
    out.rest = buf.slice(0, n)
    if (n >= 2) {
        let b0:int = buf[0] as int
        let b1:int = buf[1] as int
        let masked:boolean = (b1 & 0x80) != 0
        let len:int = b1 & 0x7f
        let at:int = 2
        let enough:boolean = true
        if (len == 126) {
            if (n < 4) {
                enough = false
            } else {
                len = ((buf[2] as int) << 8) | (buf[3] as int)
                at = 4
            }
        } else if (len == 127) {
            if (n < 10) {
                enough = false
            } else {
                len = 0
                for (i:int from 0 until 8) {
                    len = (len << 8) | (buf[2 + i] as int)
                }
                at = 10
            }
        }
        let key_at:int = at
        if (masked) {
            at = at + 4
        }
        if (enough && n >= at + len) {
            let body:Bytes = bytes.allocate(len)
            for (i:int from 0 until len) {
                let v:int = buf[at + i] as int
                if (masked) {
                    v = v ^ (buf[key_at + (i & 3)] as int)
                }
                body[i] = v as byte
            }
            out.fin = (b0 & 0x80) != 0
            out.opcode = b0 & 0x0f
            out.payload = take body
            out.rest = buf.slice(at + len, n)
            out.ready = true
        }
    }
    return out
}
