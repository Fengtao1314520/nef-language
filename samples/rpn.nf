// Sample 4: evaluate reverse Polish notation and report invalid expressions through the language error path.
// Covers class fields and methods, methods that name fields directly, a read-only borrow receiver that still mutates in place,
//      switch over text without fall-through, list indexing and removal by value
//      (so the stack tracks position with sp instead of remove), division by zero as 10022 thrown on the spot,
//      text.to_int with length, and exiting with status 1 when a caught error is not the one expected.


class Stack {
    cells:list<int>
    sp:int
    method push(v:int) {
        cells[sp] = v
        sp = sp + 1
    }
    method pop():int {
        if (sp == 0) {
            throw (120, "stack empty; cannot pop")
        }
        sp = sp - 1
        return cells[sp]
    }
    method size():int {
        return sp
    }
}

class Calc {
    method run(expr:string):int {
        let s:Stack = new Stack(cells: [0, 0, 0, 0, 0, 0, 0, 0], sp: 0)
        let tokens:list<string> = expr.split(" ")
        for (t:string in tokens) {
            if (t == "") {
                continue
            }
            switch (t) {
                "+" { s.push(s.pop() + s.pop()) }
                "-" {
                    let b:int = s.pop()
                    let a:int = s.pop()
                    s.push(a - b)
                }
                "*" { s.push(s.pop() * s.pop()) }
                "/" {
                    let b:int = s.pop()
                    let a:int = s.pop()
                    s.push(a / b)
                }
                default { s.push(text.to_int(t)) }
            }
        }
        let rest:int = s.size()
        if (rest != 1) {
            throw (121, "expression incomplete; " + number.to_string(rest) + " values left")
        }
        return s.pop()
    }
}

let c:Calc = new Calc()

console.print(c.run("1 2 + 3 *"))
console.print(c.run("10 4 - 2 -"))

// The two deliberate errors each catch one code: a wrong code, or no throw at all, means this program failed,
// with exit code 1. As a self-check, correct output alone is not enough; the program must report its own failure.
let bad:int = 0

try {
    console.print(c.run("8 0 /"))
    bad = bad + 1
} catch (code, msg, at) {
    console.print("cannot evaluate: ", code, " ", msg)
    if (code != 10022) {
        bad = bad + 1
    }
}

try {
    console.print(c.run("1 2 3"))
    bad = bad + 1
} catch (code, msg, at) {
    console.print("cannot evaluate: ", code, " ", msg)
    if (code != 121) {
        bad = bad + 1
    }
}

if (bad != 0) {
    exit (1, number.to_string(bad) + " wrong results")
}
