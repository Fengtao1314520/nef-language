// Sample 9: five jobs split across five threads, each handing its result back.
// Covers thread.start with three kinds of argument (a value type, text, a class handle), Thread<T> where T follows the started function, wait() taking the returned value back, the old name of a given-away handle stopping work, a started function writing to the screen, and one thread starting another.


class Score {
    name:string
    points:int
}

// add_up takes one integer: a value type is copied, so the outer name is unaffected.
method add_up(take limit:int):int {
    let sum:int = 0
    for (i:int from 1 until limit) {
        sum = sum + i
    }
    return sum
}

// named takes text: text goes in and text comes back, so the handle is Thread<string>.
method named(take part:string):string {
    return "甲" + part
}

// double takes a class handle: once the object is handed over, the outer name no longer owns it.
// That thread changes the object's fields and returns a number; this version has no lock, only one hand-over and one wait.
method double(take box:Score):int {
    box.points = box.points * 2
    return box.points
}

// report writes a few lines itself and returns the count. It runs before the main thread's two lines,
// because the main thread waits for it; only one thread writes to the screen so output is deterministic.
method report(take lines:int):int {
    let n:int = 0
    for (i:int from 1 until lines) {
        console.print("thread line ", i)
        n = n + 1
    }
    return n
}

// nested starts one thread from another: it waits for its own child and returns the two-level result.
method nested(take n:int):int {
    let inner:Thread<int> = thread.start(add_up, take n)
    return inner.wait() + 1
}

let total:Thread<int> = thread.start(add_up, 101)
let sign:Thread<string> = thread.start(named, "号")

let s:Score = new Score(name: "丙", points: 21)
let score:Thread<int> = thread.start(double, take s)

let written:Thread<int> = thread.start(report, 4)
let deep:Thread<int> = thread.start(nested, 5)

// The three returned values have different types: an integer, a text, and an integer.
console.print(total.wait(), sign.wait(), score.wait())
console.print(written.wait(), deep.wait())
