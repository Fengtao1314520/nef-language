// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

package check

import "testing"

func TestNamedArgsValid(t *testing.T) {
	// Mix positional and named args, out-of-order named args, skipping middle defaults
	expectOK(t, `
method connect(host:string, port:int = 443, timeout:int = 5000, secure:boolean = false):string {
    return host
}
console.print(connect("example.com", timeout: 10000, secure: true))
console.print(connect(secure: false, host: "localhost"))
`)
	// Class method named args
	expectOK(t, `
class Client {
    prefix:string
    method send(route:string, method_name:string = "GET", retry:int = 0):string {
        return this.prefix + route + method_name
    }
}
let c:Client = new Client(prefix: "http://x")
console.print(c.send("/a", retry: 2))
`)
	// Generic function inference with named args
	expectOK(t, `
method pair<A, B>(first:A, second:B):A {
    return first
}
let n:int = pair(second: "hi", first: 42)
console.print(n)
`)
	// Standard library function with named args
	expectOK(t, `
let r:Response = http.request(url: "https://example.com", method: "GET", timeout_ms: 1000)
console.print(r.status)
`)
}

func TestNamedArgsErrors(t *testing.T) {
	// Unknown parameter
	expectErr(t, `
method connect(host:string, timeout:int = 5000) {}
connect("a", bogus: 1)
`, "unknown parameter 'bogus' in call to 'connect'")
	// Duplicate parameter (positional + named)
	expectErr(t, `
method connect(host:string, timeout:int = 5000) {}
connect("a", host: "b")
`, "duplicate argument for parameter 'host'")
	// Duplicate parameter (named + named)
	expectErr(t, `
method connect(host:string, timeout:int = 5000) {}
connect(host: "a", host: "b")
`, "duplicate argument for parameter 'host'")
	// Missing required parameter
	expectErr(t, `
method connect(host:string, port:int, timeout:int = 5000) {}
connect("a", timeout: 1000)
`, "missing required argument 'port' in call to 'connect'")
	// Variadic rejects named args
	expectErr(t, `
console.print(values: 1)
`, "variadic function 'console.print' does not support named arguments")
	// Function value rejects named args
	expectErr(t, `
method add(a:int, b:int):int { return a + b }
let f:fn(int, int):int = add
console.print(f(a: 1, b: 2))
`, "function values do not support named arguments")
	// Borrowed element alongside container write with named args
	expectErr(t, `
method wipe(target:list<list<int>>, elem:list<int>) {
    target.clear()
}
let a:list<list<int>> = [[1]]
wipe(elem: a[0], target: a)
`, "cannot pass element borrowed from 'a' alongside 'a' to a function that mutates it")
}
