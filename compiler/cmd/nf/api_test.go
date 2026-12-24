// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAPIExportJSONAndText(t *testing.T) {
	dir := t.TempDir()
	src := `
export const VERSION:string = "1.0.0"
const INTERNAL:int = 9

export type JobID = int

export enum Color {
    Red = 1
    Green = 2
}

export enum TaskState {
    Pending
    Running(progress:int)
    Failed(code:int, message:string)
}

export enum Option<T> {
    None
    Some(value:T)
}

export interface Sink {
    method put(take item:Job)
}

export struct Point {
    x:int
    y:int
}

export class Job {
    id:int
    label:string
}

export class Queue<T> {
    items:list<T>
    method push(take item:T) {
        this.items.add(take item)
    }
}

export method enqueue(take job:Job, retry:int = 3):boolean {
    return retry > 0
}

method privateHelper(x:int):int {
    return x + 1
}
`
	entry := filepath.Join(dir, "pkg.nf")
	if err := os.WriteFile(entry, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}

	var out, errBuf bytes.Buffer
	code := runAPI([]string{"--format", "json", entry}, &out, &errBuf)
	if code != 0 || errBuf.Len() != 0 {
		t.Fatalf("nf api json failed: code=%d stderr=%q", code, errBuf.String())
	}

	var snap apiSnapshot
	if err := json.Unmarshal(out.Bytes(), &snap); err != nil {
		t.Fatalf("invalid json: %v\n%s", err, out.String())
	}
	if snap.Version != "1" {
		t.Fatalf("expected version 1, got %q", snap.Version)
	}
	if len(snap.Functions) != 1 || snap.Functions[0].Name != "enqueue" {
		t.Fatalf("expected only exported function enqueue, got %+v", snap.Functions)
	}
	enq := snap.Functions[0]
	if len(enq.Params) != 2 || !enq.Params[0].Take || enq.Params[0].HasDefault || enq.Params[1].Take || !enq.Params[1].HasDefault {
		t.Fatalf("unexpected enqueue params: %+v", enq.Params)
	}
	if enq.ReturnType != "boolean" {
		t.Fatalf("expected return type boolean, got %q", enq.ReturnType)
	}
	if len(snap.Constants) != 1 || snap.Constants[0].Name != "VERSION" || snap.Constants[0].Type != "string" {
		t.Fatalf("unexpected constants: %+v", snap.Constants)
	}
	if len(snap.Enums) != 3 {
		t.Fatalf("expected 3 exported enums, got %d", len(snap.Enums))
	}
	// Enums sorted: Color, Option, TaskState
	if snap.Enums[0].Name != "Color" || snap.Enums[0].Tagged {
		t.Fatalf("expected Color plain enum, got %+v", snap.Enums[0])
	}
	if snap.Enums[0].Variants[0].Value == nil || *snap.Enums[0].Variants[0].Value != 1 {
		t.Fatalf("expected Color.Red = 1, got %+v", snap.Enums[0].Variants[0])
	}
	if snap.Enums[1].Name != "Option" || !snap.Enums[1].Tagged || len(snap.Enums[1].TypeParams) != 1 {
		t.Fatalf("expected Option<T> tagged enum, got %+v", snap.Enums[1])
	}
	if snap.Enums[2].Name != "TaskState" || !snap.Enums[2].Tagged || len(snap.Enums[2].Variants[2].Fields) != 2 {
		t.Fatalf("expected TaskState tagged enum with Failed(code,message), got %+v", snap.Enums[2])
	}
	if len(snap.Interfaces) != 1 || len(snap.Interfaces[0].Methods) != 1 || !snap.Interfaces[0].Methods[0].Params[0].Take {
		t.Fatalf("expected Sink.put(take item:Job), got %+v", snap.Interfaces)
	}
	// Empty slices must serialize as [] not null
	if strings.Contains(out.String(), ": null") {
		t.Fatalf("JSON snapshot should not contain null arrays:\n%s", out.String())
	}

	// Text mode
	var textOut, textErr bytes.Buffer
	if c := runAPI([]string{entry}, &textOut, &textErr); c != 0 || textErr.Len() != 0 {
		t.Fatalf("nf api text failed: code=%d err=%q", c, textErr.String())
	}
	if !strings.Contains(textOut.String(), "export method enqueue(take job:Job, retry:int = ...):boolean") {
		t.Fatalf("unexpected text output:\n%s", textOut.String())
	}
}

func TestAPIDiffBreakingAndNonBreaking(t *testing.T) {
	dir := t.TempDir()
	v1 := filepath.Join(dir, "v1.nf")
	v2Compat := filepath.Join(dir, "v2_compat.nf")
	v2Break := filepath.Join(dir, "v2_break.nf")

	if err := os.WriteFile(v1, []byte(`
export class Job {
    id:int
}

export enum TaskState {
    Pending
    Done(code:int)
}

export interface Runner {
    method run(take j:Job)
}

export method submit(take j:Job, timeout:int = 1000):int {
    return timeout
}
`), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(v2Compat, []byte(`
export class Job {
    id:int
    tag:string
}

export enum TaskState {
    Pending
    Done(code:int)
}

export interface Runner {
    method run(take j:Job)
}

export method submit(take j:Job, timeout:int = 1000, retries:int = 1):int {
    return timeout + retries
}

export method health():boolean {
    return true
}
`), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(v2Break, []byte(`
export class Job {
    id:int
}

export enum TaskState {
    Pending
    Done(code:string)
    Cancelled(reason:string)
}

export interface Runner {
    method run(take j:Job)
    method stop()
}

export method submit(j:Job, delay:int = 1000):int {
    return delay
}
`), 0o644); err != nil {
		t.Fatal(err)
	}

	// Save v1 snapshot to JSON and diff JSON against v2_compat.nf
	var snapBuf, errBuf bytes.Buffer
	if code := runAPI([]string{"--format", "json", v1}, &snapBuf, &errBuf); code != 0 {
		t.Fatalf("export v1 failed: %s", errBuf.String())
	}
	v1JSON := filepath.Join(dir, "v1.api.json")
	if err := os.WriteFile(v1JSON, snapBuf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}

	var diffOut, diffErr bytes.Buffer
	code := runAPI([]string{"diff", "--format", "json", v1JSON, v2Compat}, &diffOut, &diffErr)
	if code != 0 || diffErr.Len() != 0 {
		t.Fatalf("expected compatible diff exit 0, got %d err=%q out=%s", code, diffErr.String(), diffOut.String())
	}
	var compatRep apiDiffReport
	if err := json.Unmarshal(diffOut.Bytes(), &compatRep); err != nil {
		t.Fatalf("invalid diff json: %v", err)
	}
	if compatRep.BreakingCount != 0 || compatRep.NonBreakingCount < 2 {
		t.Fatalf("expected 0 breaking and >=2 non-breaking, got %+v", compatRep)
	}

	// Diff v1.api.json against v2_break.nf
	diffOut.Reset()
	diffErr.Reset()
	code = runAPI([]string{"diff", "--format", "json", v1JSON, v2Break}, &diffOut, &diffErr)
	if code != 1 {
		t.Fatalf("expected breaking diff exit 1, got %d out=%s err=%s", code, diffOut.String(), diffErr.String())
	}
	var breakRep apiDiffReport
	if err := json.Unmarshal(diffOut.Bytes(), &breakRep); err != nil {
		t.Fatalf("invalid break diff json: %v", err)
	}
	kinds := map[string]bool{}
	for _, ch := range breakRep.Changes {
		if ch.Severity == "breaking" {
			kinds[ch.Kind] = true
		}
	}
	for _, want := range []string{"param_take_changed", "param_name_changed", "variant_payload_changed", "variant_added", "method_added"} {
		if !kinds[want] {
			t.Errorf("missing expected breaking change kind %q in %+v", want, breakRep.Changes)
		}
	}
}

func TestAPIGenericBoundExportAndDiff(t *testing.T) {
	dir := t.TempDir()
	f1 := filepath.Join(dir, "b1.nf")
	f2 := filepath.Join(dir, "b2.nf")
	if err := os.WriteFile(f1, []byte(`
export interface Printable {
    method format():string
}
export method show<T>(x:T):string {
    return ""
}
`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f2, []byte(`
export interface Printable {
    method format():string
}
export method show<T:Printable>(x:T):string {
    return x.format()
}
`), 0o644); err != nil {
		t.Fatal(err)
	}
	var out, errBuf bytes.Buffer
	if code := runAPI([]string{"--format", "json", f2}, &out, &errBuf); code != 0 {
		t.Fatalf("export b2 failed: %s", errBuf.String())
	}
	var snap apiSnapshot
	if err := json.Unmarshal(out.Bytes(), &snap); err != nil {
		t.Fatal(err)
	}
	if len(snap.Functions) != 1 || len(snap.Functions[0].TypeParams) != 1 || snap.Functions[0].TypeParams[0].Bound != "Printable" {
		t.Fatalf("expected bound Printable in API snapshot: %+v", snap.Functions)
	}
	out.Reset()
	errBuf.Reset()
	// Tightening `<T>` -> `<T:Printable>` is breaking
	if code := runAPI([]string{"diff", "--format", "json", f1, f2}, &out, &errBuf); code != 1 {
		t.Fatalf("expected breaking exit 1 when adding bound, got %d out=%s err=%s", code, out.String(), errBuf.String())
	}
	out.Reset()
	errBuf.Reset()
	// Relaxing `<T:Printable>` -> `<T>` is non-breaking
	if code := runAPI([]string{"diff", "--format", "json", f2, f1}, &out, &errBuf); code != 0 {
		t.Fatalf("expected non-breaking exit 0 when removing bound, got %d out=%s err=%s", code, out.String(), errBuf.String())
	}
}
