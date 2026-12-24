// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

package lower_test

import (
	"strings"
	"testing"

	"neflang.org/nf/internal/ir"
)

func TestTaggedEnumIRDescriptorAndDestroyByTag(t *testing.T) {
	src := `
class Job { n:int }
enum TaskState {
    Pending
    Running(progress:int)
    Failed(code:int, message:string)
    Done(job:Job)
}
method work() {
    let s:TaskState = TaskState.Done(job: new Job(n: 1))
    s = TaskState.Pending
    console.print(s)
}
work()
`
	p := front(t, src, false)

	// 1. Descriptor table has a KindTaggedEnum entry with 4 variant TagRefs.
	var teDesc *ir.Desc
	for i := range p.Descs {
		if p.Descs[i].Kind == ir.KindTaggedEnum {
			teDesc = &p.Descs[i]
			break
		}
	}
	if teDesc == nil {
		t.Fatalf("expected a KindTaggedEnum descriptor in prog.Descs")
	}
	if len(teDesc.Tags) != 4 {
		t.Fatalf("expected 4 variant TagRefs on TaskState descriptor, got %d", len(teDesc.Tags))
	}
	// Verify variant 3 (Done) descriptor has 1 field at byte offset 8.
	doneDesc := p.Descs[teDesc.Tags[3].Desc]
	if len(doneDesc.Fields) != 1 || doneDesc.Fields[0].Off != 8 {
		t.Fatalf("expected Done variant field at offset 8, got %+v", doneDesc.Fields)
	}

	// 2. nef.destroy dispatches on ir.KindTaggedEnum.
	destroyFn := findIRFunc(t, p, "nef.destroy")
	foundKindBranch := false
	for _, in := range destroyFn.Body {
		if br, ok := in.(*ir.Br); ok && br.Op == "==" {
			if k, isK := br.B.(ir.K); isK && k == ir.K(int64(ir.KindTaggedEnum)) {
				foundKindBranch = true
				break
			}
		}
	}
	if !foundKindBranch {
		t.Fatalf("expected nef.destroy to dispatch on ir.KindTaggedEnum (%d)", ir.KindTaggedEnum)
	}

	// 3. Overwriting `s = TaskState.Pending` invokes nef.destroy on old value before storing new handle.
	workFn := findIRFunc(t, p, "work")
	destroyCalls := 0
	for _, in := range workFn.Body {
		if cal, ok := in.(*ir.Call); ok && cal.Fn == "nef.destroy" {
			destroyCalls++
		}
	}
	if destroyCalls < 2 {
		t.Fatalf("expected nef.destroy on both overwrite and scope exit in work(), got %d:\n%s", destroyCalls, ir.Dump(p))
	}
}

func TestTaggedEnumIRSwitchTakeZeroesPayloadSlot(t *testing.T) {
	src := `
class Job { n:int }
enum Result<T, E> {
    Ok(value:T)
    Err(error:E)
}
method takeOut(take r:Result<Job, string>):Job {
    switch (r) {
        case Ok(take j):
            return j
        case Err(msg):
            return new Job(n: length(msg))
    }
}
method borrowOnly(r:Result<Job, string>):int {
    switch (r) {
        case Ok(j):
            return j.n
        case Err(msg):
            return length(msg)
    }
}
let r1:Result<Job, string> = Result<Job, string>.Ok(value: new Job(n: 5))
console.print(borrowOnly(r1))
let got:Job = takeOut(take r1)
console.print(got.n)
`
	p := front(t, src, false)

	// In takeOut, destructuring `case Ok(take j):` must load offset 8 and immediately store 0 to offset 8.
	takeFn := findIRFunc(t, p, "takeOut")
	foundZeroPayload := false
	for i := 0; i+1 < len(takeFn.Body); i++ {
		ld, ok1 := takeFn.Body[i].(*ir.Load)
		st, ok2 := takeFn.Body[i+1].(*ir.Store)
		if !ok1 || !ok2 {
			continue
		}
		if ld.Off == 8 && st.Off == 8 && ld.Base == st.Base {
			if k, isK := st.S.(ir.K); isK && k == 0 {
				foundZeroPayload = true
				break
			}
		}
	}
	if !foundZeroPayload {
		t.Fatalf("expected Load [head+8] followed by Store [head+8], 0 for 'case Ok(take j):':\n%s", ir.Dump(p))
	}

	// In borrowOnly, destructuring `case Ok(j):` must NOT store 0 to offset 8.
	borrowFn := findIRFunc(t, p, "borrowOnly")
	for _, in := range borrowFn.Body {
		if st, ok := in.(*ir.Store); ok && st.Off == 8 {
			if k, isK := st.S.(ir.K); isK && k == 0 {
				t.Fatalf("borrow destructuring 'case Ok(j):' must not zero payload slot:\n%s", ir.Dump(p))
			}
		}
	}
}

func TestTaggedEnumIRStrictFlatJsonValidation(t *testing.T) {
	src := `
enum TaskState {
    Pending
    Failed(code:int, message:string)
}
let s:TaskState = TaskState.Failed(code: 500, message: "timeout")
let j:Json = json.from_value(s)
let back:TaskState = json.to_value<TaskState>(j)
console.print(back)
`
	p := front(t, src, false)

	// 1. nef.json.of handles ir.KindTaggedEnum.
	jsonOf := findIRFunc(t, p, "nef.json.of")
	hasTaggedOf := false
	for _, in := range jsonOf.Body {
		if br, ok := in.(*ir.Br); ok && br.Op == "==" {
			if k, isK := br.B.(ir.K); isK && k == ir.K(int64(ir.KindTaggedEnum)) {
				hasTaggedOf = true
				break
			}
		}
	}
	if !hasTaggedOf {
		t.Fatalf("expected nef.json.of to dispatch on ir.KindTaggedEnum")
	}

	// 2. Synthesized nef.json.to_value.0 checks "tag", dispatches with @str_eq for each variant,
	// checks exact member counts (1 for Pending, 3 for Failed), and throws on unknown tag / missing field.
	tvFn := findIRFunc(t, p, "nef.json.to_value.0")
	dump := ir.Dump(&ir.Prog{Funcs: []*ir.Func{tvFn}, Strings: p.Strings})
	for _, want := range []string{
		"@str_eq",
		"nef.json.at",
		"@throw",
	} {
		if !strings.Contains(dump, want) {
			t.Fatalf("expected %q in %s IR:\n%s", want, tvFn.Name, dump)
		}
	}
	// Check pooled strings contain strict flat JSON validation diagnostics and variant names.
	strSet := map[string]bool{}
	for _, s := range p.Strings {
		strSet[s] = true
	}
	for _, wantStr := range []string{
		"tag",
		"Pending",
		"Failed",
		"code",
		"message",
		"json.to_value: missing required 'tag' field at ",
		"json.to_value: unknown enum variant tag at ",
		"json.to_value: object has an unexpected number of members at ",
		"json.to_value: missing field at ",
	} {
		if !strSet[wantStr] {
			t.Fatalf("expected pooled string %q for strict flat JSON validation", wantStr)
		}
	}
}

func TestPlainEnumIRUnchanged(t *testing.T) {
	src := `
enum Color { Red = 0, Green, Blue }
let c:Color = Color.Green
let j:Json = json.from_value(c)
let back:Color = json.to_value<Color>(j)
console.print(back as int)
`
	p := front(t, src, false)
	for _, d := range p.Descs {
		if d.Kind == ir.KindTaggedEnum {
			t.Fatalf("plain integer enum must not emit a KindTaggedEnum descriptor")
		}
	}
}
