// Sample 5: count word frequencies in a text and report them in order of first appearance.
// Covers split and length, dictionary reads and writes with contains, and iteration handing over a read-only borrow,
//      indexing also handing over a read-only borrow (the position keeps its value),
//      text assigned to a name or written into a container position shares one block, so counts.add and order.add
//      can both take the same key which stays usable; a mutable value written into a container position is handed over and the old name stops working,
//      and a missing key is 10032, which is why new words are checked with contains first.


let body:string = "the quick brown fox jumps over the lazy dog the fox and the hound"
let words:list<string> = body.split(" ")

let counts:dict<string, int> = {}
let order:list<string> = []
for (w:string in words) {
    let key:string = w
    if (counts.contains(key)) {
        counts[key] = counts[key] + 1
    } else {
        let key2:string = key
        counts.set(take key, 1)
        order.add(take key2)
    }
}

let best:int = 0
for (w:string in order) {
    if (counts[w] > best) {
        best = counts[w]
    }
}
console.print("words ", length(words), " distinct ", length(order), " highest count ", best)
for (w:string in order) {
    if (counts[w] == best) {
        console.print("top ", w, " ", counts[w])
    }
    console.print(w, counts[w])
}
