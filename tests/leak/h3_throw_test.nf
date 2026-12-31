// @case H3_throw
let ROUNDS:int = 1
if (length(args) > 0) {
    ROUNDS = text.to_int(args[0])
}
let total:int = 0
for (i:int from 0 until ROUNDS) {
    try {
        let p:Process = process.start("cmd.exe /c exit 0")
        total = total + p.wait()
        throw (206, "unwind")
    } catch (code, msg, at) {
        total = total + 1
    }
}
console.print(total)
