// Self-check for the frame layer: no browser start, no network, only byte comparisons.
//
// Run from the repository root: ./nf.exe webtest/selftest/frame_check.nf
// prints "all passed" with exit code 0, or prints the failing lines with exit code 1.
//
// The expected values come from two sources:
// 1. The three length tiers and the mask example in RFC 6455 section 5; the eleven bytes of the "Hello" frame were calculated by hand from that text.
//    'H'=0x48^0x37=0x7F, 'e'=0x65^0xFA=0x9F, 'l'=0x6C^0x21=0x4D, 'l'=0x6C^0x58=0x34, 'o'=0x6F^0x37=0x58.
// 2. Reply frames actually received from local Edge 155 and Chrome 155: unmasked, JSON payload,
//    with a length in the one-byte tier (the frame in section 4 has that shape).

import wt from "libs/web_test"

method from_numbers(xs:list<int>):Bytes {
    let out:Bytes = bytes.allocate(length(xs))
    for (i:int from 0 until length(xs)) {
        out[i] = xs[i] as byte
    }
    return out
}

method check_bytes(name:string, got:Bytes, want:Bytes):boolean {
    if (length(got) != length(want)) {
        console.print("失败  " + name, "长度", length(got), "要", length(want))
        console.print("  给", got)
        console.print("  要", want)
        return false
    }
    for (i:int from 0 until length(want)) {
        if (got[i] != want[i]) {
            console.print("失败  " + name, "第", i, "格", got[i], "要", want[i])
            return false
        }
    }
    console.print("通过  " + name)
    return true
}

method check_int(name:string, got:int, want:int):boolean {
    if (got != want) {
        console.print("失败  " + name, "给", got, "要", want)
        return false
    }
    console.print("通过  " + name)
    return true
}

method check_true(name:string, got:boolean):boolean {
    if (!got) {
        console.print("失败  " + name, "要真，给的是假")
        return false
    }
    console.print("通过  " + name)
    return true
}

method check_text(name:string, got:string, want:string):boolean {
    if (got != want) {
        console.print("失败  " + name, "给", got, "要", want)
        return false
    }
    console.print("通过  " + name)
    return true
}

let bad:int = 0

// 1. A masked frame in the small length tier, using the four-byte mask key from the RFC example.
let key1:Bytes = from_numbers([0x37, 0xFA, 0x21, 0x58])
let want1:Bytes = from_numbers([0x81, 0x85, 0x37, 0xFA, 0x21, 0x58, 0x7F, 0x9F, 0x4D, 0x34, 0x58])
let got1:Bytes = wt.build_frame("Hello", key1)
let ok1:boolean = check_bytes("一、Hello 掩码一帧", got1, want1)
if (!ok1) {
    bad = bad + 1
}

// 2. 130 bytes take the two-byte length tier; a zero mask key leaves the payload unchanged.
let zeros:Bytes = from_numbers([0, 0, 0, 0])
let mid:Bytes = wt.build_frame("A".repeat(130), zeros)
let ok2:boolean = check_int("二、总长 2+2+4+130", length(mid), 138)
if (!ok2) {
    bad = bad + 1
}
let ok3:boolean = check_int("二、第一个字节 0x81", mid[0] as int, 0x81)
if (!ok3) {
    bad = bad + 1
}
let ok4:boolean = check_int("二、第二个字节 0xFE", mid[1] as int, 0xFE)
if (!ok4) {
    bad = bad + 1
}
let wide2:int = ((mid[2] as int) << 8) | (mid[3] as int)
let ok5:boolean = check_int("二、后面两格读出 130", wide2, 130)
if (!ok5) {
    bad = bad + 1
}
let mid_body:Bytes = mid.slice(8, 138)
let mid_want:Bytes = "A".repeat(130).to_bytes()
let ok6:boolean = check_bytes("二、正文一格不差", mid_body, mid_want)
if (!ok6) {
    bad = bad + 1
}

// 3. A 70,000-byte payload takes the eight-byte length tier.
let big_zeros:Bytes = from_numbers([0, 0, 0, 0])
let big:Bytes = wt.build_frame("B".repeat(70000), big_zeros)
let ok7:boolean = check_int("三、总长 2+8+4+70000", length(big), 70014)
if (!ok7) {
    bad = bad + 1
}
let ok8:boolean = check_int("三、第二个字节 0xFF", big[1] as int, 0xFF)
if (!ok8) {
    bad = bad + 1
}
let wide:int = 0
for (i:int from 0 until 8) {
    wide = (wide << 8) | (big[2 + i] as int)
}
let ok9:boolean = check_int("三、八格读出 70000", wide, 70000)
if (!ok9) {
    bad = bad + 1
}

// 4. Decode an unmasked frame (this is what the browser sends us).
let buf4:Bytes = from_numbers([0x81, 0x05, 72, 105, 33, 63, 33])
let one:wt.Frame = wt.read_frame(buf4)
let ok10:boolean = check_true("四、拆开了", one.ready)
if (!ok10) {
    bad = bad + 1
}
let ok11:boolean = check_int("四、操作码是 text", one.opcode, 1)
if (!ok11) {
    bad = bad + 1
}
let ok12:boolean = check_true("四、FIN 置着", one.fin)
if (!ok12) {
    bad = bad + 1
}
let left4:int = length(one.rest)
let ok13:boolean = check_int("四、七个字节全吃掉", left4, 0)
if (!ok13) {
    bad = bad + 1
}
let body4:string = text.from_bytes(one.payload)
let ok14:boolean = check_text("四、正文", body4, "Hi!?!")
if (!ok14) {
    bad = bad + 1
}

// 5. Decode a masked frame by reading back the eleven bytes from section 1.
let buf5:Bytes = from_numbers([0x81, 0x85, 0x37, 0xFA, 0x21, 0x58, 0x7F, 0x9F, 0x4D, 0x34, 0x58])
let two:wt.Frame = wt.read_frame(buf5)
let ok15:boolean = check_true("五、拆开了", two.ready)
if (!ok15) {
    bad = bad + 1
}
let body5:string = text.from_bytes(two.payload)
let ok16:boolean = check_text("五、遮掉的正文还原", body5, "Hello")
if (!ok16) {
    bad = bad + 1
}

// 6. An incomplete frame: the remainder is copied and retained.
let buf6:Bytes = from_numbers([0x81, 0x05, 72])
let part:wt.Frame = wt.read_frame(buf6)
let ok17:boolean = check_true("六、说还没成一帧", part.ready == false)
if (!ok17) {
    bad = bad + 1
}
let left6:int = length(part.rest)
let ok18:boolean = check_int("六、三格都留着", left6, 3)
if (!ok18) {
    bad = bad + 1
}

// 7. Two blocks back to back: after the first is consumed, the remainder is exactly the second.
let a7:Bytes = from_numbers([0x81, 0x02, 65, 66])
let b7:Bytes = from_numbers([0x81, 0x05, 72, 105, 33, 63, 33])
let joined:Bytes = bytes.join([take a7, take b7])
let first:wt.Frame = wt.read_frame(joined)
let body7:string = text.from_bytes(first.payload)
let ok19:boolean = check_text("七、头一块的正文", body7, "AB")
if (!ok19) {
    bad = bad + 1
}
let tail7:Bytes = take first.rest
let left7:int = length(tail7)
let ok20:boolean = check_int("七、剩下七格", left7, 7)
if (!ok20) {
    bad = bad + 1
}
let second:wt.Frame = wt.read_frame(tail7)
let body7b:string = text.from_bytes(second.payload)
let ok21:boolean = check_text("七、第二块的正文", body7b, "Hi!?!")
if (!ok21) {
    bad = bad + 1
}

// 8. Encode a large frame and decode it again; the 130-byte tier is exercised in both directions.
let key8:Bytes = from_numbers([1, 2, 3, 4])
let frame8:Bytes = wt.build_frame("A".repeat(130), key8)
let round:wt.Frame = wt.read_frame(frame8)
let ok22:boolean = check_true("八、拆开了", round.ready)
if (!ok22) {
    bad = bad + 1
}
let size8:int = length(round.payload)
let ok23:boolean = check_int("八、正文 130 格", size8, 130)
if (!ok23) {
    bad = bad + 1
}
let body8:string = text.from_bytes(round.payload)
let want8:string = "A".repeat(130)
let ok24:boolean = check_text("八、正文还是那一段", body8, want8)
if (!ok24) {
    bad = bad + 1
}

console.print("—— 自测跑完，失败", bad, "处")
if (bad > 0) {
    exit (1, "帧的编码与解码有 " + number.to_string(bad) + " 处不对")
}
console.print("all passed")
