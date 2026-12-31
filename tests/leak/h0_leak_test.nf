// @case H0_leak
class Box {
    n:int
    xs:list<int>
}
let keep:list<Box> = []
let ROUNDS:int = 1
if (length(args) > 0) {
    ROUNDS = text.to_int(args[0])
}
for (i:int from 0 until ROUNDS) {
    let b:Box = new Box(n: i, xs: [i, i + 1])
    keep.add(take b)
}
console.print(length(keep))
