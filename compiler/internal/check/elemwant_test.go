// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

// elemwant_test.go covers element type propagation for container literals: what type each item
// in a container literal should be must be passed down from the angle-bracket one in the left-side
// annotation. Before propagation, the rule "a literal landing in a byte-expected position is
// recognized as byte" only covered the whole-expression level, not the elements, so
// `let xs:list<byte> = [0, 255]` reported "expected list<byte>, got list<int>".
package check

import "testing"

func TestByteLiteralInContainerLiteral(t *testing.T) {
	// All three container kinds can pass the element type down
	expectOK(t, "let xs:list<byte> = [0, 255]\nconsole.print(xs)\n")
	expectOK(t, "let d:dict<string, byte> = {\"a\": 7}\nconsole.print(d)\n")
	expectOK(t, "let s:hashset<byte> = {1, 2}\nconsole.print(s)\n")
	// The key side also gets it: the key position of dict<byte, int>
	expectOK(t, "let d:dict<byte, int> = {200: 1}\nconsole.print(d)\n")
	// One level of nesting still passes it down
	expectOK(t, "let xss:list<list<byte>> = [[0, 255]]\nconsole.print(xss)\n")
	// When the position is not byte, the literal is still recognized by its own type
	expectOK(t, "let xs:list<int> = [1, 300]\nconsole.print(xs)\n")

	// Out of range is reported on the spot, still the byte range message, with line and column
	// pointing at that number
	expectErr(t, "let xs:list<byte> = [300]\n", "byte can only hold 0-255, got 300")
	expectErr(t, "let d:dict<string, byte> = {\"a\": 256}\n", "byte can only hold 0-255, got 256")
	// Mixing is still that message, with the element type being the one recognized
	expectErr(t, "let xs:list<byte> = [1, \"a\"]\n", "a list can only hold one element type: mixed byte and string")
	// A non-literal number cannot pass through this rule: a computed int does not land in a byte
	// position. The error is at the container level (list<byte> vs list<int>), not the element
	// level - this spot cannot silently accept it.
	expectErr(t, "let n:int = 300\nlet xs:list<byte> = [n]\n", "expected list<byte>, got list<int>; types do not convert automatically")
	// The annotation says list<int>, so the byte recognition cannot be applied
	expectErr(t, "let xs:list<int> = [1, 2.5]\n", "a list can only hold one element type: mixed int and float")
}
