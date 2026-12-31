// @case H3_normal
let ROUNDS:int = 1
if (length(args) > 0) {
    ROUNDS = text.to_int(args[0])
}
let total:int = 0
for (i:int from 0 until ROUNDS) {
    let p:Process = process.start("cmd.exe /c exit 0")
    total = total + p.wait()
    p.close()
}
console.print(total)
