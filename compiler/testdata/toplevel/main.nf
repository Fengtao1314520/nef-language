import { count, line } from "./stock.nf"

// stock's top level has already run twice by now: count() and line() still read its top-level list
console.print(count(), line(), count())
