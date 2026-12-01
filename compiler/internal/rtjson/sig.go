// Copyright 2026 Feng Tao (Nate)
//
// SPDX-License-Identifier: Apache-2.0
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

// sig.go writes a whole tree as one line, purely for the two-way comparison. The nef-side
// signature function (the program that runs for real in internal/lower/json_e2e_test.go) builds
// the same line out of the twelve json members. Only when the two agree character for character
// can we say the machine-code version really parsed the text into this tree.
package rtjson

import (
	"strconv"
	"strings"

	"neflang.org/nf/internal/rtfloat"
)

// Sig returns the one-line spelling: null and true and false stand alone; n3/3.0 is one
// number, integer-face value then float-face value, with 0 written where a face is unused; s:甲
// is a piece of text, already decoded; a[1,2] and o{x:1,y:2} are an array and an object, the
// object's keys in the order written.
func Sig(n *Node) string {
	if n == nil {
		return "bad"
	}
	switch n.Kind {
	case KNull:
		return "null"
	case KTrue:
		return "true"
	case KFalse:
		return "false"
	case KInt:
		return "n" + strconv.FormatInt(n.Int, 10) + "/" + rtfloat.Shortest(n.Float)
	case KFloat:
		return "n0/" + rtfloat.Shortest(n.Float)
	case KStr:
		return "s:" + n.Text
	case KArr:
		var b strings.Builder
		b.WriteString("a[")
		for i, v := range n.Vals {
			if i > 0 {
				b.WriteString(",")
			}
			b.WriteString(Sig(v))
		}
		return b.String() + "]"
	case KObj:
		var b strings.Builder
		b.WriteString("o{")
		for i, k := range n.Keys {
			if i > 0 {
				b.WriteString(",")
			}
			b.WriteString(k)
			b.WriteString(":")
			b.WriteString(Sig(n.Vals[i]))
		}
		return b.String() + "}"
	}
	return "bad"
}

// Answer is the answer line a sample should produce: a signature when it parses, "bad:" plus
// the user-facing message when it does not. The actual-run test (internal/lower/json_e2e_test.go)
// compares line against exactly this line - it writes that table into a file and has the
// product read it in, one answer per line.
func Answer(text string) string {
	t := Parse(text)
	if t.Root != nil {
		return Sig(t.Root)
	}
	return Bad + t.Explain(text)
}

// ReasonName is the name of one error kind, for the tests only: writing RValue in the table
// is easier to read than a run of Chinese.
func ReasonName(r Reason) string {
	names := [...]string{
		"ok", "truncated", "expected a value", "object missing comma or brace", "expected a quoted key",
		"missing colon", "array missing comma or bracket", "missing closing quote", "unescaped control character",
		"invalid escape", "not four hex digits after u", "lone surrogate", "malformed number",
		"misspelled null", "misspelled true", "misspelled false", "trailing garbage",
	}
	if r <= RNone || int(r) >= len(names) {
		return "no such reason"
	}
	return names[r]
}
