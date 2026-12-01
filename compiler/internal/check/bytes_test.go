// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

package check

import "testing"

// bytes_test.go covers the checker-stage rules for the `bytes` tier: the name is reserved,
// where it can be written, what each side of the index accepts, it cannot be boxed, it cannot
// be a key, the `bytes` group has only `new` and `from_base64`, the type has only `slice` and
// `to_base64` members, and `for ... in` iteration is not supported.
//
// The runtime side (actual numbers and out-of-range messages) is in
// `internal/lower/bytes_e2e_test.go`.

// TestBytesNameIsReserved covers that `bytes` is in the built-in name table: using it as a name
// is rejected; using it as a type name, group name, container element, or field is all legal.
func TestBytesNameIsReserved(t *testing.T) {
	expectErr(t, "let bytes:int = 1\n", "bytes is a built-in name and cannot be used as a name")
	expectErr(t, "method bytes(n:int):int { return n }\n", "bytes is a built-in name and cannot be used as a name")
	expectErr(t, "struct bytes {\n    n:int\n}\n", "bytes is a built-in name and cannot be used as a name")
	expectOK(t, "let b:Bytes = bytes.allocate(4)\nclass Holder {\n    data:Bytes\n}\n")
	expectOK(t, "let xs:list<Bytes> = []\nlet d:dict<string, bytes> = {}\n")
}

// TestBytesCallShapes covers the shape of `bytes.allocate(capacity)`: takes an integer, returns
// a bytes block; group-name calls only recognize `new`, and `slice` hangs on the type, not the
// group.
func TestBytesCallShapes(t *testing.T) {
	expectOK(t, "let b:Bytes = bytes.allocate(4)\nconsole.print(length(b))\n")
	expectOK(t, "let n:int = 8\nlet b:Bytes = bytes.allocate(n)\n")
	expectErr(t, "let b:Bytes = bytes.allocate(\"四\")\n", "expected int, got string; types do not convert automatically")
	expectErr(t, "let b:Bytes = bytes.allocate()\n", "allocate takes 1 argument, got 0")
	expectErr(t, "let b:Bytes = bytes.allocate(4, 5)\n", "allocate takes 1 argument, got 2")
	expectErr(t, "let b:Bytes = bytes.make(4)\n", "no make in the bytes group")
	expectErr(t, "let b:Bytes = bytes.allocate(4)\nlet c:Bytes = bytes.slice(b, 0, 2)\n", "no slice in the bytes group")
	expectErr(t, "let t:Bytes<int> = bytes.allocate(4)\n", "Bytes does not take type parameters")
	// The base64 pair: writing base64 hangs on the type (same path as `to_bytes`), reading it
	// back hangs on the group (same path as `text.from_base64`). Wrong return or argument types
	// go through the same "types do not convert automatically" message.
	expectOK(t, "let b:Bytes = bytes.allocate(4)\nlet s:string = b.to_base64()\nconsole.print(s)\n")
	expectOK(t, "let b:Bytes = bytes.from_base64(\"YQ==\")\nconsole.print(length(b), b.to_base64())\n")
	expectErr(t, "let b:Bytes = bytes.allocate(4)\nlet n:int = b.to_base64()\n",
		"expected int, got string; types do not convert automatically")
	expectErr(t, "let b:Bytes = bytes.allocate(4)\nlet s:string = b.to_base64(1)\n", "to_base64 takes 0 arguments, got 1")
	expectErr(t, "let b:Bytes = bytes.from_base64(4)\n", "expected string, got int; types do not convert automatically")
	expectErr(t, "let b:Bytes = bytes.from_base64()\n", "from_base64 takes 1 argument, got 0")
	expectErr(t, "let b:Bytes = bytes.to_base64(bytes.allocate(4))\n", "no to_base64 in the bytes group")
	// Joining byte blocks: takes a `list<Bytes>`, returns a new block. The list position is not
	// "fits and it's fine" - wrong element tier is a different tier, same rejection rule as
	// `text.join` taking `list<string>`.
	expectOK(t, "let xs:list<Bytes> = []\nlet b:Bytes = bytes.join(xs)\nconsole.print(length(b))\n")
	expectOK(t, "let b:Bytes = bytes.join([bytes.allocate(0), \"甲\".to_bytes()])\n")
	expectErr(t, "let b:Bytes = bytes.join(4)\n", "expected list<Bytes>, got int; types do not convert automatically")
	expectErr(t, "let xs:list<int> = []\nlet b:Bytes = bytes.join(xs)\n",
		"expected list<Bytes>, got list<int>; types do not convert automatically")
	expectErr(t, "console.print(bytes.join([\"甲\"]))\n", "expected list<Bytes>, got list<string>; types do not convert automatically")
	expectErr(t, "let b:Bytes = bytes.join()\n", "join takes 1 argument, got 0")
	expectErr(t, "let b:Bytes = bytes.allocate(4)\nlet c:Bytes = b.join()\n", "no join on Bytes")
}

// TestBytesCellTypes covers both sides of the index: the position is int, and the value at that
// position is byte. A literal written out of bounds is the same sentence as `list<byte>`, and
// writing an integer variable is also the same sentence (no automatic conversion).
func TestBytesCellTypes(t *testing.T) {
	expectOK(t, "let b:Bytes = bytes.allocate(4)\nb[0] = 255\nconsole.print(b[0], length(b))\n")
	expectErr(t, "let b:Bytes = bytes.allocate(4)\nb[0] = 300\n", "byte can only hold 0-255, here it is 300")
	expectErr(t, "let b:Bytes = bytes.allocate(4)\nlet n:int = 7\nb[0] = n\n",
		"here a byte is wanted, but an int was given; types do not convert automatically")
	expectErr(t, "let b:Bytes = bytes.allocate(4)\nb[0] = '甲'\n",
		"here a byte is wanted, but a unicode was given; types do not convert automatically")
	expectErr(t, "let b:Bytes = bytes.allocate(4)\nlet s:string = b[\"甲\"]\n",
		"这里要的是 int，给的是 string；类型之间不自动转换")
	// What is taken out is a byte: byte itself does not participate on both sides of arithmetic;
	// to add, first as int
	expectOK(t, "let b:Bytes = bytes.allocate(4)\nconsole.print(b[0] as int + 1)\n")
	expectErr(t, "let b:Bytes = bytes.allocate(4)\nconsole.print(b[0] + 1)\n",
		"both sides of + must be the same type: byte and int")
}

// TestBytesCannotBeBoxed covers that this tier cannot go into a box, the same rejection rule as
// containers and `Json`: putting it in, taking it back, and asking with `is` - all three are
// rejected at the check stage, not left until the codegen step.
func TestBytesCannotBeBoxed(t *testing.T) {
	expectErr(t, "let b:Bytes = bytes.allocate(4)\nlet o:object = b as object\n",
		"Bytes cannot be put into a box: a box only holds class, struct, and value types; to mix, put them in one by one")
	expectErr(t, "let o:object = 1 as object\nlet b:Bytes = o as bytes\n",
		"there is no Bytes in the box: it cannot go into a box, and cannot be taken out")
	expectErr(t, "let b:Bytes = bytes.allocate(4)\nconsole.print(b is bytes)\n",
		"the right side of is can only be a type that might be in the box")
	// The legitimate form still passes: put an int in the box, check bytes for null separately
	expectOK(t, "let o:object = 1 as object\nlet b:Bytes = bytes.allocate(4)\nconsole.print(o is int, b == null)\n")
}

// TestBytesMembersAndLength 覆盖类型上只有 `slice` 这一条成员、长度走 `length(b)` 这一个函数。
func TestBytesMembersAndLength(t *testing.T) {
	expectOK(t, "let b:Bytes = bytes.allocate(4)\nconsole.print(length(b), b.slice(1, 3))\n")
	expectErr(t, "let b:Bytes = bytes.allocate(4)\nconsole.print(b.length())\n", "Bytes 上没有 length")
	expectErr(t, "let b:Bytes = bytes.allocate(4)\nconsole.print(b.add(1))\n", "Bytes 上没有 add")
	expectErr(t, "let b:Bytes = bytes.allocate(4)\nconsole.print(b.slice(1))\n", "slice 收 2 个参数，这里给了 1 个")
	expectErr(t, "let b:Bytes = bytes.allocate(4)\nconsole.print(b.slice(\"甲\", 2))\n",
		"这里要的是 int，给的是 string；类型之间不自动转换")
}

// TestBytesCannotBeAKey 覆盖它当不了 dict 的键与 hashset 的成员（两处说的都是"键"，
// hashset 那一种没有值那一半）：这一档落进 keyReason 最后那一条，与 `Json` 是同一句答复。
func TestBytesCannotBeAKey(t *testing.T) {
	expectErr(t, "let b:Bytes = bytes.allocate(4)\nlet d:dict<bytes, int> = {}\n",
		"Bytes 不能当 dict 的键：这个类型不能当键")
	expectErr(t, "let s:hashset<Bytes> = {}\n",
		"Bytes 不能当 hashset 的键：这个类型不能当键")
}

// TestBytesCannotBeIterated 覆盖 `bytes` 不支持 `for ... in` 遍历：`for (x:byte in b)` 在检查阶段
// 拒绝（`stmt.go` 里那句报错），要一路走过每一个位置就拿下标的计数循环，那一条照旧通过。
func TestBytesCannotBeIterated(t *testing.T) {
	expectErr(t, "let b:Bytes = bytes.allocate(4)\nfor (x:byte in b) {\n    console.print(x)\n}\n",
		"Bytes 不能遍历")
	expectErr(t, "let b:Bytes = bytes.allocate(4)\nfor (x:int in b) {\n    console.print(x)\n}\n",
		"Bytes 不能遍历")
	expectOK(t, "let b:Bytes = bytes.allocate(4)\nfor (i:int from 0 until length(b)) {\n    console.print(b[i])\n}\n")
}
