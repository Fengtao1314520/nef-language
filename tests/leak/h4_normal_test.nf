// @case H4_normal
method worker(take n:int):int {
    return n + 1
}
let ROUNDS:int = 1
if (length(args) > 0) {
    ROUNDS = text.to_int(args[0])
}
let total:int = 0
for (i:int from 0 until ROUNDS) {
    let t:Thread<int> = thread.start(worker, 1)
    total = total + t.wait()
}
console.print(total)
