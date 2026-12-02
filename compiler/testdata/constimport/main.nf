import { step, put, count } from "./dep.nf"

// Use an imported const inside a function body: this used to fail because the registered name reached scope one step too late
method doubled():int {
    return step * 2
}

put(step)
put(doubled())
console.print(doubled(), count())
