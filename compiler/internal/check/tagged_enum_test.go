// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

package check

import (
	"testing"

	"neflang.org/nf/internal/ast"
)

func TestTaggedEnumForbiddenTagAndMixedValues(t *testing.T) {
	// Reserved field name `tag` is rejected.
	expectErr(t, `
enum Bad {
    A(tag:int)
}
`, "tagged enum variant 'Bad.A' cannot declare a field named 'tag'")

	// Mixing payload variant with `= int` on another variant is rejected.
	expectErr(t, `
enum Mixed {
    A = 1
    B(x:int)
}
`, "tagged enum 'Mixed' cannot mix payload variants with explicit integer values")

	// Direct recursive value containment is rejected.
	expectErr(t, `
enum Rec {
    Leaf
    Node(next:Rec)
}
`, "tagged enum 'Rec' cannot recursively contain itself by value")
}

func TestTaggedEnumSwitchExhaustivenessAndDeadBranches(t *testing.T) {
	const header = `
enum TaskState {
    Pending
    Running(progress:int)
    Success(output:string)
    Failed(code:int, message:string)
}
`
	// Missing variant without `default` lists missing variant names.
	expectErr(t, header+`
let s:TaskState = TaskState.Pending
switch (s) {
    case Pending:
        console.print("p")
    case Running(p):
        console.print(p)
}
`, "non-exhaustive switch on enum 'TaskState'; missing variant(s): Success, Failed")

	// Duplicate variant case rejected.
	expectErr(t, header+`
let s:TaskState = TaskState.Pending
switch (s) {
    case Pending:
        console.print(1)
    case Pending:
        console.print(2)
    default:
        console.print(0)
}
`, "duplicate switch case for variant 'Pending'")

	// Exhaustive switch followed by redundant `default` rejected.
	expectErr(t, header+`
let s:TaskState = TaskState.Pending
switch (s) {
    case Pending:
        console.print(1)
    case Running(p):
        console.print(p)
    case Success(out):
        console.print(out)
    case Failed(code, msg):
        console.print(code, msg)
    default:
        console.print(0)
}
`, "unreachable 'default' branch in exhaustive switch on enum 'TaskState'")

	// Case after `default` rejected.
	expectErr(t, header+`
let s:TaskState = TaskState.Pending
switch (s) {
    default:
        console.print(0)
    case Pending:
        console.print(1)
}
`, "unreachable branch after 'default' in switch")

	// Exhaustive switch satisfies return-path checking without needing `default`.
	expectOK(t, header+`
method statusCode(s:TaskState):int {
    switch (s) {
        case Pending:
            return 0
        case Running(p):
            return p
        case Success(out):
            return length(out)
        case Failed(code, msg):
            return code
    }
}
let st:TaskState = TaskState.Failed(code: 500, message: "timeout")
console.print(statusCode(st))
`)
}

func TestTaggedEnumBindingScopeAndTake(t *testing.T) {
	// Bindings are scoped to their switch arm and undefined outside.
	expectErr(t, `
enum TaskState {
    Pending
    Failed(code:int, message:string)
}
let s:TaskState = TaskState.Failed(code: 500, message: "err")
switch (s) {
    case Pending:
        console.print("p")
    case Failed(code, msg):
        console.print(code, msg)
}
console.print(code)
`, "undefined name 'code'")

	// Default destructuring borrows without invalidating source enum; exclusive payload cannot escape.
	expectOK(t, `
class Job { n:int }
enum Outcome {
    Empty
    Ok(data:Job)
}
let res:Outcome = Outcome.Ok(data: new Job(n: 7))
switch (res) {
    case Empty:
        console.print(0)
    case Ok(d):
        console.print(d.n)
}
switch (res) {
    case Empty:
        console.print(0)
    case Ok(d):
        console.print(d.n)
}
`)

	expectErr(t, `
class Job { n:int }
enum Outcome {
    Empty
    Ok(data:Job)
}
let res:Outcome = Outcome.Ok(data: new Job(n: 7))
switch (res) {
    case Empty:
        console.print(0)
    case Ok(d):
        let stolen:Job = take d
        console.print(stolen.n)
}
`, "d handed out by iteration is a read-only borrow and cannot be handed out")

	// `case Ok(take d):` extracts ownership of payload and invalidates source enum variable.
	expectOK(t, `
class Job { n:int }
enum Outcome {
    Empty
    Ok(data:Job)
}
method extract(take res:Outcome):Job {
    switch (res) {
        case Empty:
            return new Job(n: 0)
        case Ok(take d):
            return d
    }
}
let r:Outcome = Outcome.Ok(data: new Job(n: 9))
let got:Job = extract(take r)
console.print(got.n)
`)

	// Reading source enum after a `take` destructuring arm is rejected.
	expectErr(t, `
class Job { n:int }
enum Outcome {
    Empty
    Ok(data:Job)
}
let res:Outcome = Outcome.Ok(data: new Job(n: 7))
switch (res) {
    case Empty:
        console.print(0)
    case Ok(take d):
        console.print(d.n)
}
switch (res) {
    case Empty:
        console.print(0)
    case Ok(d):
        console.print(d.n)
}
`, "res has already been handed out, this name cannot be written again")

	// Cannot `take` payload from a borrowed enum parameter.
	expectErr(t, `
class Job { n:int }
enum Outcome {
    Empty
    Ok(data:Job)
}
method bad(res:Outcome) {
    switch (res) {
        case Empty:
            console.print(0)
        case Ok(take d):
            console.print(d.n)
    }
}
`, "cannot 'take' payload from a read-only borrow in switch")
}

func TestGenericTaggedEnumsAndLayout(t *testing.T) {
	src := `
class Job { n:int }
enum Option<T> {
    None
    Some(value:T)
}
enum Result<T, E> {
    Ok(value:T)
    Err(error:E)
}

method unwrapInt(o:Option<int>):int {
    switch (o) {
        case None:
            return -1
        case Some(v):
            return v
    }
}

method unwrapJob(take r:Result<Job, string>):int {
    switch (r) {
        case Ok(take j):
            return j.n
        case Err(msg):
            return length(msg)
    }
}

let oi:Option<int> = Option<int>.Some(value: 42)
let on:Option<int> = Option<int>.None
let rj:Result<Job, string> = Result<Job, string>.Ok(value: new Job(n: 7))
console.print(unwrapInt(oi), unwrapInt(on), unwrapJob(take rj))
`
	prog := &Program{Files: []*ast.File{mustFile(t, "t.nf", src)}, Entry: "t.nf"}
	errs, facts := RunWithFacts(prog, true)
	if len(errs) > 0 {
		t.Fatalf("unexpected errors: %v", msgs(errs))
	}
	optInfo, ok := facts.TaggedEnums["Option<int>"]
	if !ok || len(optInfo.Variants) != 2 {
		t.Fatalf("missing Option<int> layout in Facts.TaggedEnums: %+v", optInfo)
	}
	if optInfo.Variants[0].Name != "None" || optInfo.Variants[0].Tag != 0 || optInfo.Variants[0].Size != 8 {
		t.Fatalf("unexpected None variant layout: %+v", optInfo.Variants[0])
	}
	if optInfo.Variants[1].Name != "Some" || optInfo.Variants[1].Tag != 1 || optInfo.Variants[1].Fields[0].Off != 8 || optInfo.Variants[1].Size != 16 {
		t.Fatalf("unexpected Some variant layout: %+v", optInfo.Variants[1])
	}
	resInfo, ok := facts.TaggedEnums["Result<Job, string>"]
	if !ok || len(resInfo.Variants) != 2 {
		t.Fatalf("missing Result<Job, string> layout in Facts.TaggedEnums: %+v", resInfo)
	}
}

func TestTaggedEnumJsonValidationAndPlainEnumCompat(t *testing.T) {
	// Tagged enum with JSON-compatible fields passes json.from_value and json.to_value<T>.
	expectOK(t, `
enum TaskState {
    Pending
    Failed(code:int, message:string)
}
let s:TaskState = TaskState.Failed(code: 500, message: "timeout")
let j:Json = json.from_value(s)
let back:TaskState = json.to_value<TaskState>(j)
switch (back) {
    case Pending:
        console.print(0)
    case Failed(code, msg):
        console.print(code, msg)
}
`)
	// Tagged enum containing a non-JSON field is rejected by json.to_value<T>.
	expectErr(t, `
enum WithBytes {
    Empty
    Raw(buf:Bytes)
}
let j:Json = json.parse("{}")
let b:WithBytes = json.to_value<WithBytes>(j)
`, "cannot read WithBytes from JSON: WithBytes.Raw field buf cannot be read back: bytes has no JSON form; decode a base64 string first")

	// Plain integer enum remains unchanged (compatible with `= int` and `as int`).
	expectOK(t, `
enum Color { Red = 0, Green, Blue }
let c:Color = Color.Green
let n:int = c as int
switch (c) {
    Color.Red { console.print(0) }
    Color.Green { console.print(n) }
    Color.Blue { console.print(2) }
}
`)
}
