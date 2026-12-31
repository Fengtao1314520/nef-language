// @case H0_throw
class Box {
    n:int
    xs:list<int>
}
let ROUNDS:int = 1
if (length(args) > 0) {
    ROUNDS = text.to_int(args[0])
}
let total:int = 0
for (i:int from 0 until ROUNDS) {
    try {
        let b:Box = new Box(n: i, xs: [i, i + 1])
        let d:dict<string, int> = {"k": i}
        let s:string = "abc" + number.to_string(i)
        total = total + b.n + length(b.xs) + d["k"] + length(s)
        throw (206, "unwind")
    } catch (code, msg, at) {
        total = total + 1
    }
}
console.print(total)
