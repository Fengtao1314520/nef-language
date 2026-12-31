// @case H4_leak
class Holder {
    t:Thread<int>
}
method worker(take n:int):int {
    return n + 1
}
let ROUNDS:int = 1
if (length(args) > 0) {
    ROUNDS = text.to_int(args[0])
}
let keep:list<Holder> = []
for (i:int from 0 until ROUNDS) {
    let t:Thread<int> = thread.start(worker, 1)
    let h:Holder = new Holder(t: take t)
    keep.add(take h)
}
console.print(length(keep))
