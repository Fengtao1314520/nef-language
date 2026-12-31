// @case H5_throw
// @external
let ROUNDS:int = 1
if (length(args) > 0) {
    ROUNDS = text.to_int(args[0])
}
let URL:string = "http://127.0.0.1:18765/ok"
if (length(args) > 3 && args[3] != "-") {
    URL = args[3]
}
let total:int = 0
for (i:int from 0 until ROUNDS) {
    try {
        let s:HttpStream = http.stream(URL)
        let b:Bytes = s.read(64)
        total = total + length(b)
        throw (206, "unwind")
    } catch (code, msg, at) {
        total = total + 1
    }
}
console.print(total)
