// Sample 6: a stock table whose values are structs.
// Covers struct fields and literals with every field listed, dictionary reads and writes with a contains check before access,
//      iteration handing over a read-only borrow, split, slice and text.to_int, and that a struct in memory
//      is one block: reading copies it, writing hands that position to the container.


struct Stock {
    name:string
    qty:int
}

let rows:list<string> = "苹果:3 梨:7 桃:1 苹果:2 梨:5".split(" ")
let by:dict<string, Stock> = {}

for (r:string in rows) {
    let cells:list<string> = r.split(":")
    let what:string = cells[0]
    let num:int = text.to_int(cells[1])
    let key:string = what.slice(0, length(what))
    if (by.contains(key)) {
        by[key] = Stock{name: what, qty: by[key].qty + num}
    } else {
        by.set(take key, Stock{name: what, qty: num})
    }
}

let total:int = 0
let most:int = 0
for (k:string in by) {
    let s:Stock = by[k]
    total = total + s.qty
    if (s.qty > most) {
        most = s.qty
    }
}
console.print("kinds ", length(by), " total ", total, " largest ", most)
