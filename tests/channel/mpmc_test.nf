// @case channel_mpmc
method producer(take pipe:Channel<int>):int {
    let count:int = 0
    for (i:int from 0 until 25) {
        let v:int = i
        pipe.send(take v)
        count = count + 1
    }
    return count
}
method consumer(take pipe:Channel<int>):int {
    let total:int = 0
    while (true) {
        try {
            let v:int = pipe.recv()
            total = total + v
        } catch (code, msg, at) {
            if (code == 10126) { break }
            throw (code, msg)
        }
    }
    return total
}
let ch:Channel<int> = channel.new<int>(4)
let p0:Thread<int> = thread.start(producer, ch.clone())
let p1:Thread<int> = thread.start(producer, ch.clone())
let p2:Thread<int> = thread.start(producer, ch.clone())
let p3:Thread<int> = thread.start(producer, ch.clone())
let c0:Thread<int> = thread.start(consumer, ch.clone())
let c1:Thread<int> = thread.start(consumer, ch.clone())
let c2:Thread<int> = thread.start(consumer, ch.clone())
let c3:Thread<int> = thread.start(consumer, ch.clone())
let sent:int = p0.wait() + p1.wait() + p2.wait() + p3.wait()
ch.close()
let got:int = c0.wait() + c1.wait() + c2.wait() + c3.wait()
console.print(sent, got)
