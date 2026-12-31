// @case H4_throw
method worker(take n:int):int {
    return n + 1
}
let ROUNDS:int = 1
if (length(args) > 0) {
    ROUNDS = text.to_int(args[0])
}
let total:int = 0
for (i:int from 0 until ROUNDS) {
    try {
        let t:Thread<int> = thread.start(worker, 1)
        total = total + t.wait()
        throw (206, "unwind")
    } catch (code, msg, at) {
        total = total + 1
    }
}
console.print(total)
