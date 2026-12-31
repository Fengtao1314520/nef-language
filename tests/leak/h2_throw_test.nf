// @case H2_throw
let ROUNDS:int = 1
if (length(args) > 0) {
    ROUNDS = text.to_int(args[0])
}
let PORT:int = 18766
if (length(args) > 2 && args[2] != "-") {
    PORT = text.to_int(args[2])
}
let total:int = 0
for (i:int from 0 until ROUNDS) {
    try {
        let l:Listener = net.listen(PORT + i, "127.0.0.1")
        let c:Socket = net.connect("127.0.0.1", PORT + i, 2000)
        let s:Socket = l.accept()
        total = total + 1
        throw (206, "unwind")
    } catch (code, msg, at) {
        total = total + 1
    }
}
console.print(total)
