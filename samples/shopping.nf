// Sample 1: add up the character counts of the items in one list.
// Covers the top level being one scope, length as a function, iteration handing over a read-only borrow, and a parameter that borrows without taking.


let items:list<string> = ["书包", "笔记本", "雨伞"]
const want:int = 3                       // const with a value type is valid

method count_chars(xs:list<string>):int {
    let total:int = 0
    for (s:string in xs) {              // s is a read-only borrow of the position and expires at scope end
        total = total + length(s)
    }
    return total
}

const n:int = length(items)             // built-ins take read-only borrows, so items remains usable
console.print("total ", n, " items, character count: ", count_chars(items))

// count_chars takes a read-only borrow: the list is read once and items remains usable after the return.
// console.print(items[0]) would also work: reading a position does not take it, so items[0] stays.
console.print("done")
