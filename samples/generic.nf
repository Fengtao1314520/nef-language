// Sample 10: one declaration, one instance per type it is used with.
// Covers a generic class, a generic struct, a generic top-level function, a method inside a generic class carrying its own type parameter, brackets left out where the argument types say what to fill, and two instances being two types that `is` tells apart.


// Bucket is a generic class: the type of its contents is written at each use.
class Bucket<Item> {
    v:Item

    method peek():Item {
        return v
    }

    // The method carries another type parameter: the two bracket levels are independent, and only duplicate names are an error.
    method again<Extra>(echo:Extra):Extra {
        return echo
    }
}

// Edge is a generic struct: each field gets its own type.
struct Edge<From, To> {
    from:From
    to:To
}

// second is a generic top-level function: both arguments share one type, which is inferred here.
method second<Element>(first:Element, next:Element):Element {
    return next
}

let numbers:Bucket<int> = new Bucket<int>(v: 41)
let words:Bucket<string> = new Bucket<string>(v: "甲")

console.print(numbers.peek() + 1)
console.print(words.peek(), words.again("乙"))

// The two instances are two types: after boxing, `is` tells them apart.
// Asking the obvious question adds nothing (`numbers is Bucket<int>` is known at compile time and is rejected),
// so the object is boxed first and then asked about both specializations.
let box:object = (take numbers) as object
console.print(box is Bucket<int>, box is Bucket<string>)

let e:Edge<int, string> = Edge<int, string>{from: 1, to: "丙"}
console.print(e.from, e.to)

// Omitting brackets where types are inferred is the same usage as writing them.
console.print(second(2, 21), second<string>("丁", "戊"))
