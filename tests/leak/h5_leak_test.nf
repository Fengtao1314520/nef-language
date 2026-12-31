// @case H5_leak
// @external
class Holder {
    s:HttpStream
}
let ROUNDS:int = 1
if (length(args) > 0) {
    ROUNDS = text.to_int(args[0])
}
let URL:string = "http://127.0.0.1:18765/ok"
if (length(args) > 3 && args[3] != "-") {
    URL = args[3]
}
let keep:list<Holder> = []
for (i:int from 0 until ROUNDS) {
    let s:HttpStream = http.stream(URL)
    let h:Holder = new Holder(s: take s)
    keep.add(take h)
}
console.print(length(keep))
