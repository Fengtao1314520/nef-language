// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

package check

import (
	"testing"

	"neflang.org/nf/internal/ast"
)

// The backend relies entirely on this one set of Facts conclusions. If it misses or misrecords
// something, the problem only surfaces at the codegen stage, so every item is pinned here; when
// changing check, pass this gate first.
func TestFactsForBackend(t *testing.T) {
	src := `class Circle {
    r:float
    method area():float { return 3.14159 * r * r }
}

struct Point {
    x:int
    y:int
}

struct Beat {
    visible:boolean
    count:int
    fallback:boolean
    owner:string
}

enum Err { bad_path = 100, empty }

const limit:int = 10

method use_items(items:list<string>):int {
    items.add("雨伞")
    let up:string = "abc".to_upper()
    return length(items)
}

method call_it(n:int):int {
    return use_items(names) + n + Err.empty as int
}

let names:list<string> = ["书包"]
console.print(call_it(limit), names[0])
`
	prog := &Program{Files: []*ast.File{mustFile(t, "t.nf", src)}, Entry: "t.nf"}
	errs, f := RunWithFacts(prog, true)
	if len(errs) > 0 {
		t.Fatalf("the sample itself did not pass the checker: %v", msgs(errs))
	}

	// ① Container and text member calls must have a landing point name, not an empty string
	var addKey, upperKey string
	for _, ref := range f.Calls {
		switch ref.Std {
		case "list.add":
			addKey = ref.Std
		case "string.to_upper":
			upperKey = ref.Std
		}
	}
	if addKey == "" || upperKey == "" {
		var all []string
		for _, ref := range f.Calls {
			all = append(all, ref.Std)
		}
		t.Fatalf("member call landing points not recorded: list.add=%q string.to_upper=%q, all=%q", addKey, upperKey, all)
	}

	// ② Methods and functions are lookable by canonical name
	if _, ok := f.Funcs["Circle.area"]; !ok {
		t.Errorf("method not in Funcs: Circle.area is not in the table")
	}
	if _, ok := f.Funcs["use_items"]; !ok {
		t.Errorf("function not in Funcs: use_items is not in the table")
	}

	// ③ Field offsets: class's r is an 8-byte double, struct's x/y are each 8 bytes
	if got := f.ObjectSize("Circle"); got != 8 {
		t.Errorf("the object size of Circle is %d, want 8", got)
	}
	offs := f.FieldOffsets("Point")
	if len(offs) != 2 || offs[0] != 0 || offs[1] != 8 {
		t.Errorf("the field offsets of Point are %v, want [0 8]", offs)
	}
	// Block size and field offsets must be the same layout: boolean takes one byte, the int after
	// it moves to 8, and the gap left behind also counts as this block's land (0, 8, 16, 24, the
	// whole block is 32). Computing by "the sum of each field's width" gives 18, which is the
	// fault that runs past the block tail and crushes the next block's head (see the BlockSize
	// comment in layout.go).
	if got := f.BlockSize(Type{Kind: Struct, Name: "Beat"}); got != 32 {
		t.Errorf("the block size of Beat is %d, want 32", got)
	}
	if got := f.BlockSize(Type{Kind: Struct, Name: "Point"}); got != 16 {
		t.Errorf("the block size of Point is %d, want 16", got)
	}
	if got := f.Sizeof(Type{Kind: Unicode}); got != 4 {
		t.Errorf("the width of unicode is %d, want 4", got)
	}
	if got := f.Sizeof(Type{Kind: Bool}); got != 1 {
		t.Errorf("the width of boolean is %d, want 1", got)
	}
	if got := f.Sizeof(Type{Kind: List, Name: "list"}); got != 8 {
		t.Errorf("the width of the container handle is %d, want 8", got)
	}

	// (4) the value of an enum member
	if f.EnumVals["Err.bad_path"] != 100 || f.EnumVals["Err.empty"] != 101 {
		t.Errorf("the enum values are recorded wrong: %v", f.EnumVals)
	}

	// (7) the kind of a name is distinguishable
	if len(f.Binds) == 0 {
		t.Fatal("一个名字都没记上")
	}
	byName := map[string]Bind{}
	for n, b := range f.Binds {
		byName[n.Text] = b
	}
	if byName["limit"].By != BindGlobalConst {
		t.Errorf("顶层 const 认成了 %d", byName["limit"].By)
	}
	if byName["names"].By != BindGlobalLet || !byName["names"].Global {
		t.Errorf("顶层 let 认成了 %d（Global=%v）", byName["names"].By, byName["names"].Global)
	}
	if byName["n"].By != BindParam {
		t.Errorf("参数认成了 %d", byName["n"].By)
	}
	if byName["up"].By != BindLocal || byName["up"].Global {
		t.Errorf("块里的 let 认成了 %d（Global=%v）", byName["up"].By, byName["up"].Global)
	}
	// A top-level declaration must let us find the initialiser through its Decl node; static slot numbers are assigned from it.
	if byName["names"].Decl == nil {
		t.Error("顶层 let 没带上它的 *ast.Decl 节点")
	}
}

// (2) canonical name: `import { f as g }` must not give one function body two IR names.
func TestFactsCallUsesCanonicalName(t *testing.T) {
	b := mustFile(t, "b.nf", "export method helper(n:int):int { return n }\n")
	main := mustFile(t, "main.nf", "import { helper as h } from \"./b.nf\"\nconsole.print(h(1))\n")
	errs, f := RunWithFacts(&Program{Files: []*ast.File{main, b}, Entry: "main.nf"}, true)
	if len(errs) > 0 {
		t.Fatalf("样例没过检查：%v", msgs(errs))
	}
	for call, ref := range f.Calls {
		if ref.Kind == CallUser && ref.Func != "helper" {
			t.Errorf("调用记成了 %q，要规范名 helper（%d:%d）", ref.Func, call.Pos.Line, call.Pos.Col)
		}
	}
}

// With Facts disabled, behaviour must be exactly as before - that is the path `nf check` takes.
func TestRunStillWorksWithoutFacts(t *testing.T) {
	errs := Run(&Program{Files: []*ast.File{mustFile(t, "t.nf", "let x:int = \"甲\"\n")}, Entry: "t.nf"})
	if len(errs) != 1 {
		t.Fatalf("该报一处类型不对，实际 %d 处：%v", len(errs), msgs(errs))
	}
}
