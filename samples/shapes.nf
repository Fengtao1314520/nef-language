// Sample 3: shapes and perimeters.
// Covers new with initial values, boxing and unboxing, taking an object out of a container in two steps, `is` as a type check that takes nothing, and that an interface name is not a type.


interface Shape {
    method perim():float
}

class Circle base Shape {
    r:float
    method perim():float { return 2.0 * 3.14159 * r }
}

class Square base Shape {
    side:float
    method perim():float { return side * 4.0 }
}

let c:Circle = new Circle(r: 2.0)         // every field must be supplied; order does not matter
let s:Square = new Square(side: 3.0)
console.print("circle: ", c.perim(), " square: ", s.perim())

let box:list<object> = []
box.add((take c) as object)                // boxing is explicit; after handing c over, c is no longer an owner
box.add((take s) as object)

let one_box:list<object> = [new Circle(r: 2.0) as object]
let own:object = one_box.remove_at(0)      // step 1: remove the element; one_box[0] is then a null handle
let back:Circle = (take own) as Circle     // step 2: unbox
console.print("unboxed: ", back.perim())

// An interface name is not a type; mixed values must be checked one by one.
for (i:int from 0 until length(box)) {
    if (box[i] is Circle) {
        console.print("a circle, perimeter: ", (box[i] as Circle).perim())
    } else if (box[i] is Square) {
        console.print("a square, perimeter: ", (box[i] as Square).perim())
    } else {
        // when the box position is a null handle, both `is` checks are false and this branch runs
        console.print("slot", i, "is empty")
    }
}
