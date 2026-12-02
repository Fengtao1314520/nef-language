// Sample 8: a throw three levels down, with the whole call chain printed.
// Covers throw, the fourth `catch` name `trace` (the chain as one text), the chain the runtime prints when nobody catches,
//      runtime errors such as index out of bounds (10031) carrying the same chain, and the fourth way to end besides exit (status 1).




//
// Run it with `nf samples/trace.nf`. The last throw is uncaught, so the program exits with status 1;
// the indented lines at the end of the screen are the call chain, one frame per line.



method read_word(words:list<string>, at:int):string {
    return words[at]              // text is shared on read and handing it over does not void the source; out of bounds is 10031
}

method first_of(words:list<string>):string {
    return read_word(words, 9)    // this level only passes through
}

let shelf:list<string> = ["书包", "笔记本", "雨伞"]

// First part: catch it and print the whole chain via the fourth `catch` name `trace`.
let got:string = "nothing caught"
try {
    got = first_of(shelf)
} catch (code, msg, at, trace) {
    console.print("caught: ", code, " ", msg)
    console.print("at: ", at)
    console.print("call chain:")
    console.print(trace)
}
console.print("continuing after catch: ", length(got))

// Second part: leave it uncaught; the chain follows the error line on screen.
// Nothing after this statement runs, and the program exits with status 1.


console.print("the next throw is uncaught")
console.print(first_of(shelf))
