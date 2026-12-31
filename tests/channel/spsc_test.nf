// @case channel_spsc
method producer(take out:Channel<int>):int {
    for (i:int from 0 until 3) {
        let n:int = i + 1
        out.send(take n)
    }
    out.close()
    return 3
}
let ch:Channel<int> = channel.new<int>(2)
let worker:Thread<int> = thread.start(producer, ch.clone())
let total:int = 0
while (true) {
    try {
        let v:int = ch.recv()
        total = total + v
    } catch (code, msg, at) {
        if (code == 10126) { break }
        throw (code, msg)
    }
}
console.print(total, worker.wait())
