// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

package lower_test

import (
	"strings"
	"testing"
)

// TestContainerBoxingRefusedByFrontend covers the other end of this rule on the backend:
// the error for boxing a whole container comes from the check stage, no longer entering the
// "backend has not implemented these" group.
//
// Previously it was let through by the frontend and only named at the emit step, with the words
// "boxing list<int> into a box: this one is still empty, no broken-down form" - that is a
// language rule (a box only holds class, struct, and value types), stated as if the backend
// had not done a piece, and it also made programs that passed `nf check` unable to run.
func TestContainerBoxingRefusedByFrontend(t *testing.T) {
	err := compileErr("let l:list<int> = [1]\nlet o:object = l as object\nconsole.print(o)\n")
	if err == nil {
		t.Fatal("boxing a whole container should be caught")
	}
	got := err.Error()
	if !strings.Contains(got, "cannot box list<int>: a box holds class, struct, or value types; store each value separately") {
		t.Fatalf("error is not the frontend one: %v", got)
	}
	if strings.Contains(got, "backend has not implemented these") {
		t.Fatalf("this one has been changed to a frontend rule, should not enter the backend group: %v", got)
	}
}

// TestBoxTwiceRefusedByFrontend covers the other end of the double-boxing rule: the error for
// `o as object` (where `o` is already declared as `object`) comes from the check stage.
// Previously it was also let through by the check and only reported at the emit step as
// "box-to-box does not emit in this version".
func TestBoxTwiceRefusedByFrontend(t *testing.T) {
	err := compileErr("class Bag {\n    n:int\n}\nlet o:object = new Bag(n: 1) as object\nlet p:object = o as object\nconsole.print(p)\n")
	if err == nil {
		t.Fatal("boxing a box again should be caught")
	}
	got := err.Error()
	if !strings.Contains(got, "object is already boxed and does not need boxing again") {
		t.Fatalf("error is not the frontend one: %v", got)
	}
	if strings.Contains(got, "backend has not implemented these") {
		t.Fatalf("this one has been changed to a frontend rule, should not enter the backend group: %v", got)
	}
}
