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

// corpus.go is the table used by the two-way comparison: one table, three uses. The rtjson
// tests use it to check the Go version; the actual-run test in internal/lower writes it out as
// a file and has the product read one line per case and print a signature, compared word for
// word against this table; and the wording of json.explain is fixed here too. Every row in the
// table contains no newline - the file written out is exactly these entries, split by line.
// Things that cannot be expressed as a one-line sample, such as newlines and control characters
// inside text, are kept in a separate small table in json_test.go.
package rtjson

import "strings"

// Case is one sample: in is the text to read, want is the answer it should produce. want
// has two spellings: a one-line signature such as `a[...]` or `o{...}` (fully expanded), or
// `bad:<which kind of error>`.
type Case struct {
	In   string
	Want string
	Why  Reason // filled with the corresponding reason number when want is "bad"
}

// Bad is the answer prefix for a failed case.
const Bad = "bad:"

// Cases is that table. Its order is the order of the two-way comparison, and both tests
// follow it.
var Cases = []Case{
	// the three whole-word literals
	{`null`, `null`, RNone},
	{`true`, `true`, RNone},
	{`false`, `false`, RNone},
	{`  true  `, `true`, RNone},
	{"\ttrue", `true`, RNone},

	// numbers: integer face
	{`0`, `n0/0.0`, RNone},
	{`-0`, `n0/0.0`, RNone},
	{`3`, `n3/3.0`, RNone},
	{`-12`, `n-12/-12.0`, RNone},
	{`2026`, `n2026/2026.0`, RNone},

	// numbers: decimal face and exponent
	{`3.5`, `n0/3.5`, RNone},
	{`-0.5`, `n0/-0.5`, RNone},
	{`0.1`, `n0/0.1`, RNone},
	{`1.5e-3`, `n0/0.0015`, RNone},
	{`1e3`, `n0/1000.0`, RNone},
	{`1E+3`, `n0/1000.0`, RNone},
	{`0.0`, `n0/0.0`, RNone},

	// numbers: int64 containment boundaries and a few that do not fit (degrade to the decimal face)
	{`9223372036854775807`, `n9223372036854775807/9223372036854776000.0`, RNone},
	{`-9223372036854775808`, `n-9223372036854775808/-9223372036854776000.0`, RNone},
	{`9223372036854775808`, `n0/9223372036854778000.0`, RNone},
	{`-9223372036854775809`, `n0/-9223372036854778000.0`, RNone},
	{`1234567890123456789012`, `n0/1234567890123456800000.0`, RNone},
	{`1e999`, `n0/Inf`, RNone},
	{`-1e999`, `n0/-Inf`, RNone},

	// a few malformed number spellings
	{`01`, Bad, RNumber},
	{`00`, Bad, RNumber},
	{`+1`, Bad, RValue},
	{`.5`, Bad, RValue},
	{`1.`, Bad, RNumber},
	{`1e`, Bad, RNumber},
	{`1e+`, Bad, RNumber},
	{`-`, Bad, RTruncated},
	{`123abc`, Bad, RJunk},

	// text: direct and the nine escapes
	{`""`, `s:`, RNone},
	{`"甲"`, `s:甲`, RNone},
	{`"甲乙丙"`, `s:甲乙丙`, RNone},
	{"\"a\\\"b\"", `s:a"b`, RNone},
	{"\"a\\\\b\"", `s:a\b`, RNone},
	{"\"a\\/b\"", `s:a/b`, RNone},
	{`"\u0041"`, `s:A`, RNone},
	{`"\u00e9"`, `s:é`, RNone},
	{`"\u004A\u006B"`, `s:Jk`, RNone},
	{`"\uD83D\uDE00"`, `s:😀`, RNone},
	{`"\uFFFF"`, "s:\uFFFF", RNone},

	// text: illegal escapes
	{`"abc`, Bad, RStrClose},
	{`"\x41"`, Bad, REScape},
	{`"\u12"`, Bad, RHex},
	{`"\uZZZZ"`, Bad, RHex},
	{`"\u00"`, Bad, RHex},
	{`"\uD800"`, Bad, RSurrogate},
	{`"\uDC00"`, Bad, RSurrogate},
	{`"\uD800A"`, Bad, RSurrogate},
	{`"\uD800\u0041"`, Bad, RSurrogate},
	{`"\`, Bad, RTruncated},

	// arrays
	{`[]`, `a[]`, RNone},
	{`[ ]`, `a[]`, RNone},
	{`[1,2,3]`, `a[n1/1.0,n2/2.0,n3/3.0]`, RNone},
	{`[null,true,false]`, `a[null,true,false]`, RNone},
	{`[[1],[2]]`, `a[a[n1/1.0],a[n2/2.0]]`, RNone},
	{`[[[[[1]]]]]`, `a[a[a[a[a[n1/1.0]]]]]`, RNone},
	{`["甲","乙"]`, `a[s:甲,s:乙]`, RNone},
	{`[1,]`, Bad, RValue},
	{`[1 2]`, Bad, RArrClose},
	{`[1`, Bad, RTruncated},
	{`[`, Bad, RTruncated},
	{`]`, Bad, RValue},
	{`[1,2] extra`, Bad, RJunk},

	// objects: order, duplicate keys, empty object
	{`{}`, `o{}`, RNone},
	{`{ }`, `o{}`, RNone},
	{`{"a":1}`, `o{a:n1/1.0}`, RNone},
	{`{"a" : 1 }`, `o{a:n1/1.0}`, RNone},
	{`{"":1}`, `o{:n1/1.0}`, RNone},
	{`{"b":1,"a":2}`, `o{b:n1/1.0,a:n2/2.0}`, RNone},
	{`{"a":1,"a":2}`, `o{a:n2/2.0}`, RNone},
	{`{"a":1,"b":2,"a":3}`, `o{a:n3/3.0,b:n2/2.0}`, RNone},
	{`{"甲":"乙"}`, `o{甲:s:乙}`, RNone},
	{`{"k":{}}`, `o{k:o{}}`, RNone},
	{`{"a":[1,{"b":null}]}`, `o{a:a[n1/1.0,o{b:null}]}`, RNone},
	{`{"a":{"b":{"c":{"d":1}}}}`, `o{a:o{b:o{c:o{d:n1/1.0}}}}`, RNone},
	{`{a:1}`, Bad, RKeyQuote},
	{`{"a"1}`, Bad, RColon},
	{`{"a":}`, Bad, RValue},
	{`{"a":1,}`, Bad, RKeyQuote},
	{`{"a":1`, Bad, RTruncated},
	{`{`, Bad, RTruncated},
	{`{,}`, Bad, RKeyQuote},
	{`{"a":1"b":2}`, Bad, RObjClose},

	// a complete configuration sample: combining the various spellings above
	{
		`{"name":"nef","version":1,"tags":["语言","编译器"],` +
			`"server":{"host":"127.0.0.1","port":8080,"tls":false,"limit":null},"ratio":0.85}`,
		`o{name:s:nef,version:n1/1.0,tags:a[s:语言,s:编译器],` +
			`server:o{host:s:127.0.0.1,port:n8080/8080.0,tls:false,limit:null},ratio:n0/0.85}`,
		RNone,
	},

	// empty text and whitespace-only text
	{``, Bad, RTruncated},
	{`   `, Bad, RTruncated},

	// wrong case and illegal word literals
	{`nul`, Bad, RNullLit},
	{`Null`, Bad, RValue},
	{`TRUE`, Bad, RValue},
	{`tru`, Bad, RTrueLit},
	{`fals`, Bad, RFalseLit},
	{`NaN`, Bad, RValue},
	{`Infinity`, Bad, RValue},
	{`infinity`, Bad, RValue},
}

// First returns the answer line case i should produce.
func (c Case) First() string {
	if c.Want == Bad {
		return Bad + ReasonName(c.Why)
	}
	return c.Want
}

// Text writes every sample of the whole table as the content of one file: one per line, in
// the same order, with no trailing blank line (`split` cuts on newlines, so one extra newline
// would add an empty sample).
func Text() string {
	list := make([]string, len(Cases))
	for i, c := range Cases {
		list[i] = c.In
	}
	return strings.Join(list, "\n")
}

// Wants returns the expected answers for the whole table, again one per line with no
// trailing blank line. The answers are the First form (a failed case goes only as far as "which
// kind of error"): this is what the reference implementation's own test compares against.
func Wants() string {
	list := make([]string, len(Cases))
	for i, c := range Cases {
		list[i] = c.First()
	}
	return strings.Join(list, "\n")
}

// Answers uses the same table as Wants, except that a failed case carries "line n, column
// m" plus the user-facing message. The actual-run test compares against this form, because the
// product only speaks through the twelve json members and cannot name a reason code.
func Answers() string {
	list := make([]string, len(Cases))
	for i, c := range Cases {
		list[i] = Answer(c.In)
	}
	return strings.Join(list, "\n")
}
