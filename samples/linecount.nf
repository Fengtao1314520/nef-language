// Sample 2: read a file and count how many lines fall on each length.
// Covers args at the entry point, file.read, the member form of split, dictionary contains/add, iterating over keys only, try/catch and exit codes from 100 up.
// The branch that catches an unreadable file ends with exit code 1: this program assumes a readable path, so a read failure means the run is broken.
//
// `file`, `path`, `text`, `number` and `time` are standard-library group names and reserved, so they cannot be variable names.


method tally(target:string, width:int) {
    let body:string = file.read(target)
    let lines:list<string> = body.split("\n")
    let by_length:dict<int, int> = {}

    for (line:string in lines) {
        let n:int = length(line)
        if (by_length.contains(n)) {
            by_length[n] = by_length[n] + 1
        } else {
            by_length.set(take n, 1)
        }
    }

    for (size:int in by_length) {              // only keys are handed over; values are read by key
        if (size <= width) {
            console.print("length ", size, ": ", by_length[size], " lines")
        }
    }
}

if (length(args) == 0) {
    exit (100, "expected a file path")
}

const print_up_to:int = 20

try {
    let first:string = args[0]                  // read the first argument; text shares the block and the position stays put
    tally(first, print_up_to)
} catch (code, msg, at) {
    console.print("cannot read: ", code, msg) // 10041 unreadable and 10044 invalid UTF-8 are both handled here
    exit (1, "cannot read that file") // a readable path is required; a read failure means the run is broken
}
