// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

// Gate-1: continuous fuzzing of the JSON reference parser. This Go implementation is the
// comparison side of the machine-code version, so a panic on arbitrary text makes the whole
// comparison harness unusable. Both the parse and the two output helpers are exercised.
package rtjson

import "testing"

func FuzzJSON(f *testing.F) {
	for _, seed := range []string{
		`{"a":[1,-2,3.5,true,false,null],"b":"text"}`,
		`[]`,
		`{"nested":{"k":1}}`,
		`{"bad"`,
		`01`,
		"",
		`"\u00e9"`,
	} {
		f.Add([]byte(seed))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > 4096 {
			return
		}
		text := string(data)
		tree := Parse(text)
		if tree.Root == nil {
			_ = ReasonName(tree.Reason)
			return
		}
		_ = Sig(tree.Root)
		_ = Answer(text)
	})
}
