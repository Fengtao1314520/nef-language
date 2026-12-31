// @case channel_residual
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
