// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

package check

import "testing"

func TestInterpTypeChecking(t *testing.T) {
	okSrc := `
enum Color {
    Red = 1
    Blue = 2
}
let name:string = "Nef"
let n:int = 7
let f:float = 1.5
let ok:boolean = true
let b:byte = 65 as byte
let ch:unicode = '甲'
let c:Color = Color.Blue
let out:string = $"name={name}, n={n}, f={f}, ok={ok}, b={b}, ch={ch}, c={c}, {{raw}}"
let empty:string = $""
let expr:string = $"sum={n + 3}, sub={name.to_upper()}"
console.print(out, empty, expr)
`
	expectOK(t, okSrc)

	expectErr(t, `
class Box { v:int }
let b:Box = new Box(v: 1)
let s:string = $"box={b}"
`, "cannot interpolate value of type Box; only string, basic types, and plain enum are supported")

	expectErr(t, `
let xs:list<int> = [1, 2]
let s:string = $"xs={xs}"
`, "cannot interpolate value of type list<int>; only string, basic types, and plain enum are supported")

	expectErr(t, `
struct P { x:int }
let p:P = P { x: 1 }
let s:string = $"p={p}"
`, "cannot interpolate value of type P; only string, basic types, and plain enum are supported")
}
