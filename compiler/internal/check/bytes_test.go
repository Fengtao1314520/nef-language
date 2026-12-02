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
	expectErr(t, "let bytes:int = 1\n", "'bytes' is a built-in name and cannot be used as an identifier")
	expectErr(t, "method bytes(n:int):int { return n }\n", "'bytes' is a built-in name and cannot be used as an identifier")
	expectErr(t, "struct bytes {\n    n:int\n}\n", "'bytes' is a built-in name and cannot be used as an identifier")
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
	expectErr(t, "let b:Bytes = bytes.allocate()\n", "allocate takes 1 argument(s), got 0")
	expectErr(t, "let b:Bytes = bytes.allocate(4, 5)\n", "allocate takes 1 argument(s), got 2")
	expectErr(t, "let b:Bytes = bytes.make(4)\n", "module bytes has no member make")
	expectErr(t, "let b:Bytes = bytes.allocate(4)\nlet c:Bytes = bytes.slice(b, 0, 2)\n", "module bytes has no member slice")
	expectErr(t, "let t:Bytes<int> = bytes.allocate(4)\n", "type Bytes does not take type arguments")
	// The base64 pair: writing base64 hangs on the type (same path as `to_bytes`), reading it
	// back hangs on the group (same path as `text.from_base64`). Wrong return or argument types
	// go through the same "types do not convert automatically" message.
	expectOK(t, "let b:Bytes = bytes.allocate(4)\nlet s:string = b.to_base64()\nconsole.print(s)\n")
	expectOK(t, "let b:Bytes = bytes.from_base64(\"YQ==\")\nconsole.print(length(b), b.to_base64())\n")
	expectErr(t, "let b:Bytes = bytes.allocate(4)\nlet n:int = b.to_base64()\n",
		"expected int, got string; types do not convert automatically")
	expectErr(t, "let b:Bytes = bytes.allocate(4)\nlet s:string = b.to_base64(1)\n", "to_base64 takes 0 argument(s), got 1")
	expectErr(t, "let b:Bytes = bytes.from_base64(4)\n", "expected string, got int; types do not convert automatically")
	expectErr(t, "let b:Bytes = bytes.from_base64()\n", "from_base64 takes 1 argument(s), got 0")
	expectErr(t, "let b:Bytes = bytes.to_base64(bytes.allocate(4))\n", "module bytes has no member to_base64")
	// Joining byte blocks: takes a `list<Bytes>`, returns a new block. The list position is not
	// "fits and it's fine" - wrong element tier is a different tier, same rejection rule as
	// `text.join` taking `list<string>`.
	expectOK(t, "let xs:list<Bytes> = []\nlet b:Bytes = bytes.join(xs)\nconsole.print(length(b))\n")
	expectOK(t, "let b:Bytes = bytes.join([bytes.allocate(0), \"甲\".to_bytes()])\n")
	expectErr(t, "let b:Bytes = bytes.join(4)\n", "expected list<Bytes>, got int; types do not convert automatically")
	expectErr(t, "let xs:list<int> = []\nlet b:Bytes = bytes.join(xs)\n",
		"expected list<Bytes>, got list<int>; types do not convert automatically")
	expectErr(t, "console.print(bytes.join([\"甲\"]))\n", "expected list<Bytes>, got list<string>; types do not convert automatically")
	expectErr(t, "let b:Bytes = bytes.join()\n", "join takes 1 argument(s), got 0")
	expectErr(t, "let b:Bytes = bytes.allocate(4)\nlet c:Bytes = b.join()\n", "Bytes has no member join")
}

// TestBytesCellTypes covers both sides of the index: the position is int, and the value at that
// position is byte. A literal written out of bounds is the same sentence as `list<byte>`, and
// writing an integer variable is also the same sentence (no automatic conversion).
func TestBytesCellTypes(t *testing.T) {
	expectOK(t, "let b:Bytes = bytes.allocate(4)\nb[0] = 255\nconsole.print(b[0], length(b))\n")
	expectErr(t, "let b:Bytes = bytes.allocate(4)\nb[0] = 300\n", "byte can only hold 0-255, got 300")
	expectErr(t, "let b:Bytes = bytes.allocate(4)\nlet n:int = 7\nb[0] = n\n",
		"expected byte, got int; types do not convert automatically")
	expectErr(t, "let b:Bytes = bytes.allocate(4)\nb[0] = '甲'\n",
		"expected byte, got unicode; types do not convert automatically")
	expectErr(t, "let b:Bytes = bytes.allocate(4)\nlet s:string = b[\"甲\"]\n",
		"expected int, got string; types do not convert automatically")
	// What is taken out is a byte: byte itself does not participate on both sides of arithmetic;
	// to add, first as int
	expectOK(t, "let b:Bytes = bytes.allocate(4)\nconsole.print(b[0] as int + 1)\n")
	expectErr(t, "let b:Bytes = bytes.allocate(4)\nconsole.print(b[0] + 1)\n",
		"operands of + must have the same type: byte and int")
}

// TestBytesCannotBeBoxed covers that this tier cannot go into a box, the same rejection rule as
// containers and `Json`: putting it in, taking it back, and asking with `is` - all three are
// rejected at the check stage, not left until the codegen step.
func TestBytesCannotBeBoxed(t *testing.T) {
	expectErr(t, "let b:Bytes = bytes.allocate(4)\nlet o:object = b as object\n",
		"cannot box Bytes: a box holds class, struct, or value types; store each value separately")
	expectErr(t, "let o:object = 1 as object\nlet b:Bytes = o as bytes\n",
		"a box cannot contain Bytes: it cannot be boxed or unboxed")
	expectErr(t, "let b:Bytes = bytes.allocate(4)\nconsole.print(b is bytes)\n",
		"the right operand of is must be a type that can be stored in a box")
	// The legitimate form still passes: put an int in the box, check bytes for null separately
	expectOK(t, "let o:object = 1 as object\nlet b:Bytes = bytes.allocate(4)\nconsole.print(o is int, b == null)\n")
}

// TestBytesMembersAndLength covers having only `slice` as a member on the type, with length via the `length(b)` function.
func TestBytesMembersAndLength(t *testing.T) {
	expectOK(t, "let b:Bytes = bytes.allocate(4)\nconsole.print(length(b), b.slice(1, 3))\n")
	expectErr(t, "let b:Bytes = bytes.allocate(4)\nconsole.print(b.length())\n", "Bytes has no member length")
	expectErr(t, "let b:Bytes = bytes.allocate(4)\nconsole.print(b.add(1))\n", "Bytes has no member add")
	expectErr(t, "let b:Bytes = bytes.allocate(4)\nconsole.print(b.slice(1))\n", "slice takes 2 argument(s), got 1")
	expectErr(t, "let b:Bytes = bytes.allocate(4)\nconsole.print(b.slice(\"甲\", 2))\n",
		"expected int, got string; types do not convert automatically")
}

// TestBytesCannotBeAKey covers that it cannot be a dict key or a hashset member (both say "key",
// with no value half in the hashset case): this category falls into the last rule of keyReason and gets the same answer as `Json`.
func TestBytesCannotBeAKey(t *testing.T) {
	expectErr(t, "let b:Bytes = bytes.allocate(4)\nlet d:dict<bytes, int> = {}\n",
		"type Bytes cannot be used as dict key: type is not hashable")
	expectErr(t, "let s:hashset<Bytes> = {}\n",
		"type Bytes cannot be used as hashset key: type is not hashable")
}

// TestBytesCannotBeIterated covers `bytes` not supporting `for ... in` iteration: `for (x:byte in b)` is rejected during checking
// (the message in `stmt.go`); to walk every position, use an indexed loop, which still passes.
func TestBytesCannotBeIterated(t *testing.T) {
	expectErr(t, "let b:Bytes = bytes.allocate(4)\nfor (x:byte in b) {\n    console.print(x)\n}\n",
		"cannot iterate over type Bytes")
	expectErr(t, "let b:Bytes = bytes.allocate(4)\nfor (x:int in b) {\n    console.print(x)\n}\n",
		"cannot iterate over type Bytes")
	expectOK(t, "let b:Bytes = bytes.allocate(4)\nfor (i:int from 0 until length(b)) {\n    console.print(b[i])\n}\n")
}
