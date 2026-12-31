// @case H2_leak
class Holder {
    s:Socket
}
let ROUNDS:int = 1
if (length(args) > 0) {
    ROUNDS = text.to_int(args[0])
}
let PORT:int = 18766
if (length(args) > 2 && args[2] != "-") {
    PORT = text.to_int(args[2])
}
let keep:list<Holder> = []
for (i:int from 0 until ROUNDS) {
    let l:Listener = net.listen(PORT + i, "127.0.0.1")
    let c:Socket = net.connect("127.0.0.1", PORT + i, 2000)
    let s:Socket = l.accept()
    let h:Holder = new Holder(s: take s)
    keep.add(take h)
    c.close()
    l.close()
}
console.print(length(keep))
