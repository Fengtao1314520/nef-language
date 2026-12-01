// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

package check

import "testing"

// thread_test.go covers the checker surface of the `thread` group: what each of the three
// positions of that group function requires, the rejection rules for the handle family, and
// which types can cross a thread and which cannot.
//
// This only covers the "said at the checker stage" rules; the actual run end-to-end is in
// `internal/lower/thread_e2e_test.go`.

func TestThreadStartShapes(t *testing.T) {
	// Both a written function name and an `fn` name are accepted: the first position wants the
	// entry address of that function.
	expectOK(t, `method w(n:int):int { return n }
let a:Thread<int> = thread.start(w, 1)
let f:fn(int):int = w
let b:Thread<int> = thread.start(f, 2)
console.print(a.wait(), b.wait())
`)
	// The type parameter on the handle follows the return type of the function being started.
	expectOK(t, `method w(s:string):string { return s }
let a:Thread<string> = thread.start(w, "甲")
console.print(a.wait())
`)
	// Filling the type parameter wrong uses the existing sentence: it is a type mismatch, not
	// "thread written wrong".
	expectErr(t, `method w(n:int):int { return n }
let a:Thread<string> = thread.start(w, 1)`,
		"expected Thread<string>, got Thread<int>; types do not convert automatically")
	// Wrong argument count borrows the existing "takes N arguments" sentence.
	expectErr(t, `method w(n:int):int { return n }
let a:Thread<int> = thread.start(w)`,
		"thread.start takes 2 arguments, got 1")
	// The function being started may only take one argument: each cell in the runtime table has
	// only one position for the argument.
	expectErr(t, `method w(a:int, b:int):int { return a }
let t:Thread<int> = thread.start(w, 1)`,
		"w takes 2 arguments: starting a thread requires it to take only one argument")
	// No return value is also not allowed: the type parameter on the handle has no source.
	expectErr(t, `method w(n:int) { console.print(n) }
let t:Thread<int> = thread.start(w, 1)`,
		"w has no return value: the handle needs the type it returns written on it")
	// When the first position is not a function (an integer, a container), the sentence is
	// "expects a function name or an fn name".
	expectErr(t, `let n:int = 1
let t:Thread<int> = thread.start(n, 1)`,
		"the first argument of thread.start expects a written function name or an fn name")
	// A generic top-level function cannot be handed out directly: what to fill in for that
	// instance has no evidence here.
	expectErr(t, `method twice<Element>(v:Element):Element { return v }
let t:Thread<int> = thread.start(twice, 1)`,
		"twice is generic; fill in the type parameter first before handing it out")
	// The type-name side: Thread carries only one type parameter, same criterion as containers.
	expectErr(t, `let t:Thread = null`, "Thread requires 1 type parameter, got 0")
	expectErr(t, `let t:Thread<int, int> = null`, "Thread requires 1 type parameter, got 2")
}

// TestThreadCrossTypes covers the whitelist of what can cross a thread and the row of what
// cannot.
// The criterion is "has the release point for this kind been settled per thread": value types
// and text do not participate in recursive release, `class` handle ownership was ruled in
// section 1.7.4 sentence three, and the rest have no answer yet.
func TestThreadCrossTypes(t *testing.T) {
	// Value types (including enums and the byte family), text, and class handles can all go both
	// ways.
	for _, one := range []struct{ decl, arg, ret string }{
		{"method w(v:int):int { return v }", "0", "int"},
		{"method w(v:boolean):boolean { return v }", "true", "boolean"},
		{"method w(v:float):float { return v }", "1.5", "float"},
		{"method w(v:byte):byte { return v }", "2 as byte", "byte"},
		{"method w(v:unicode):unicode { return v }", "'x'", "unicode"},
		{"method w(v:string):string { return v }", `"甲"`, "string"},
		{"class Box { n:int }\nmethod w(v:Box):Box { return v }", "new Box(n: 1)", "Box"},
		{"enum Color { red }\nmethod w(v:Color):Color { return v }", "Color.red", "Color"},
	} {
		expectOK(t, one.decl+`
let t:Thread<`+one.ret+`> = thread.start(w, `+one.arg+`)
`)
	}
	// Containers, bytes, boxes, and function values each get one rejection sentence (the same
	// sentence, with the type name swapped).
	expectErr(t, `method w(xs:list<int>):int { return length(xs) }
let t:Thread<int> = thread.start(w, [1, 2])`,
		"list<int> 不能交给另一条线程：这一类的归还点还没按线程各一份定下来")
	expectErr(t, `method w(b:Bytes):int { return length(b) }
let t:Thread<int> = thread.start(w, bytes.allocate(4))`,
		"Bytes cannot be handed to another thread: the release point for this kind has not been settled per thread yet")
	expectErr(t, `method w(o:object):int { return 1 }
let t:Thread<int> = thread.start(w, 7 as object)`,
		"object 不能交给另一条线程：这一类的归还点还没按线程各一份定下来")
	// class 句柄身上的字段跟着那一个对象一起过去：归还点是那一个对象，第 1.7.4 节第三句已裁。
	expectOK(t, `class Node { kids:list<int> }
method w(arg:Node):int { return length(arg.kids) }
let t:Thread<int> = thread.start(w, new Node(kids: [1, 2]))`)
	// 返回值那一侧同一条判据：报的位置是被起的那个函数那一个名字。
	expectErr(t, `method w(n:int):list<int> { return [n] }
let t:Thread<int> = thread.start(w, 1)`,
		"list<int> 不能交给另一条线程：这一类的归还点还没按线程各一份定下来")
	// 函数值作为普通实参仍然拒（第一个入参那个位置是唯一开着的口子）。
	expectErr(t, `method q(n:int):int { return n }
method w(f:fn(int):int):int { return 1 }
let g:fn(int):int = q
let t:Thread<int> = thread.start(w, g)`,
		"fn(int):int 不能交给另一条线程：这一类的归还点还没按线程各一份定下来")
	// 线程句柄那一族与另三类系统句柄同档：进不了容器、进不了盒子、当不了键。
	expectErr(t, `let xs:list<Thread<int>> = []`,
		"Thread<int> 进不了 list：它是操作系统给的句柄，只待在名字、实参与返回值里")
	expectErr(t, `method w(n:int):int { return n }
let t:Thread<int> = thread.start(w, 1)
let o:object = t as object`,
		"Thread<int> 装不进盒子：盒子只装 class、struct 和值类型，要混装就一个一个装进去")
	expectErr(t, `let d:dict<Thread<int>, int> = {}`,
		"Thread<int> 不能当 dict 的键：这个类型不能当键")
	// 系统给的句柄当参数走的是交出那一条：那一个位置只有一个能关它的持有者。
	expectOK(t, `method w(arg:Thread<int>):int { return 1 }`)
}

// TestThreadArgIsHandedOver 覆盖交进去的那一个实参按现成的"交出"规则处理：
// 原来那个名字当场作废，`export shared` 的那一个名字与只读借用的那三种仍然拒。
func TestThreadArgIsHandedOver(t *testing.T) {
	// 交进去的那一个 class 句柄走现成的交出规则：那个名字当场不再持有，往后写它就是那句。
	expectErr(t, `class Box { n:int }
method w(arg:Box):int { return arg.n }
let b:Box = new Box(n: 1)
let t:Thread<int> = thread.start(w, b)
console.print(b.n)`,
		"b 已经交出去了，这个名字不能再写")
	expectErr(t, `class Box { n:int }
method w(arg:Box):int { return arg.n }
let b:Box = new Box(n: 1)
let t:Thread<int> = thread.start(w, b)
let c:Box = b`,
		"b 已经交出去了，这个名字不能再写")
	// 交出去之前用完再交是合法的：那一个名字在交出之后不再被读。
	expectOK(t, `class Box { n:int }
method w(arg:Box):int { return arg.n }
let b:Box = new Box(n: 1)
console.print(b.n)
let t:Thread<int> = thread.start(w, b)
console.print(t.wait())
`)
	// `export shared` 的名字挡在线程体外：那是整个程序共用的一格。
	expectErr(t, `class Box { n:int }
export shared box:Box = new Box(n: 1)
method w(arg:Box):int { return arg.n }
let t:Thread<int> = thread.start(w, box)`,
		"box 是 export shared 的名字，只能就地用，不能交出")
	// 遍历得到的那一份是只读借用，交不进线程。
	expectErr(t, `class Box { n:int }
method w(arg:Box):int { return arg.n }
let xs:list<Box> = [new Box(n: 1)]
for (one:Box in xs) {
    let t:Thread<int> = thread.start(w, one)
    console.print(t.wait())
}`,
		"遍历交出的 one 是只读借用，不能交出去")
	// 值类型不是交出：原来那个名字照旧能用（与递给普通函数同一条）。
	expectOK(t, `method w(v:int):int { return v }
let n:int = 5
let t:Thread<int> = thread.start(w, n)
console.print(n + t.wait())
`)
}
