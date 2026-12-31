// @case H1_throw
let ROUNDS:int = 1
if (length(args) > 0) {
    ROUNDS = text.to_int(args[0])
}
let TEST_FILE:string = "README.md"
if (length(args) > 1 && args[1] != "-") {
    TEST_FILE = args[1]
}
let total:int = 0
for (i:int from 0 until ROUNDS) {
    try {
        let r:FileReader = file.open_lines(TEST_FILE)
        let line:string = r.read_line()
        total = total + length(line)
        throw (206, "unwind")
    } catch (code, msg, at) {
        total = total + 1
    }
}
console.print(total)
