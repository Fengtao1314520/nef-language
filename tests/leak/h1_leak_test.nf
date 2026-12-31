// @case H1_leak
class Holder {
    r:FileReader
}
let keep:list<Holder> = []
let ROUNDS:int = 1
if (length(args) > 0) {
    ROUNDS = text.to_int(args[0])
}
let TEST_FILE:string = "README.md"
if (length(args) > 1 && args[1] != "-") {
    TEST_FILE = args[1]
}
for (i:int from 0 until ROUNDS) {
    let h:Holder = new Holder(r: file.open_lines(TEST_FILE))
    keep.add(take h)
}
console.print(length(keep))
