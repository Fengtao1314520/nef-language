// @case H3_leak
class Holder {
    p:Process
}
let ROUNDS:int = 1
if (length(args) > 0) {
    ROUNDS = text.to_int(args[0])
}
let keep:list<Holder> = []
for (i:int from 0 until ROUNDS) {
    let p:Process = process.start("cmd.exe /c exit 0")
    let h:Holder = new Holder(p: take p)
    keep.add(take h)
}
console.print(length(keep))
