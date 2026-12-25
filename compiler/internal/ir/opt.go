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

package ir

import "math"

// Optimize applies local, semantics-preserving peephole optimizations to every
// function in p without disturbing labels, debug checkpoints, or exception handlers.
// It returns the number of rewrites performed.
func Optimize(p *Prog) int {
	if p == nil {
		return 0
	}
	total := 0
	for _, fn := range p.Funcs {
		total += optimizeFunc(fn)
	}
	return total
}

func optimizeFunc(fn *Func) int {
	if fn == nil || len(fn.Body) == 0 {
		return 0
	}
	rewrites := 0
	out := make([]Inst, 0, len(fn.Body))

	for i := 0; i < len(fn.Body); i++ {
		in := fn.Body[i]
		var next Inst
		if i+1 < len(fn.Body) {
			next = fn.Body[i+1]
		}
		_, nextIsOverflow := next.(*IfOverflow)

		switch x := in.(type) {
		case *Mov:
			if x.D == x.S {
				rewrites++
				continue
			}
		case *Bin:
			if x.T == TInt && !nextIsOverflow {
				if a, okA := x.A.(K); okA {
					if b, okB := x.B.(K); okB {
						if res, ok := foldIntBin(x.Op, int64(a), int64(b)); ok {
							out = append(out, &Mov{D: x.D, S: K(res), T: TInt})
							rewrites++
							continue
						}
					}
				}
			}
		case *Cmp:
			if x.T == TInt {
				if a, okA := x.A.(K); okA {
					if b, okB := x.B.(K); okB {
						if res, ok := evalIntCmp(x.Op, int64(a), int64(b)); ok {
							var v int64
							if res {
								v = 1
							}
							out = append(out, &Mov{D: x.D, S: K(v), T: TInt})
							rewrites++
							continue
						}
					}
				}
			}
		case *Jz:
			if c, ok := x.V.(K); ok {
				rewrites++
				if int64(c) == 0 {
					out = append(out, &Jump{To: x.To})
				}
				continue
			}
		case *Jnz:
			if c, ok := x.V.(K); ok {
				rewrites++
				if int64(c) != 0 {
					out = append(out, &Jump{To: x.To})
				}
				continue
			}
		case *Br:
			if x.T == TInt {
				if a, okA := x.A.(K); okA {
					if b, okB := x.B.(K); okB {
						if res, ok := evalIntCmp(x.Op, int64(a), int64(b)); ok {
							if x.Neg {
								res = !res
							}
							rewrites++
							if res {
								out = append(out, &Jump{To: x.To})
							}
							continue
						}
					}
				}
			}
		}
		out = append(out, in)
	}

	// Second pass: drop Jump immediately targeting the next Lbl.
	final := make([]Inst, 0, len(out))
	for i := 0; i < len(out); i++ {
		if j, ok := out[i].(*Jump); ok && i+1 < len(out) {
			if lbl, isLbl := out[i+1].(*Lbl); isLbl && lbl.At == j.To {
				rewrites++
				continue
			}
		}
		final = append(final, out[i])
	}
	fn.Body = final
	return rewrites
}

// foldIntBin folds signed 64-bit integer arithmetic and bitwise ops only when
// guaranteed not to overflow or trap.
func foldIntBin(op string, a, b int64) (int64, bool) {
	switch op {
	case "+":
		if (b > 0 && a > math.MaxInt64-b) || (b < 0 && a < math.MinInt64-b) {
			return 0, false
		}
		return a + b, true
	case "-":
		if (b < 0 && a > math.MaxInt64+b) || (b > 0 && a < math.MinInt64+b) {
			return 0, false
		}
		return a - b, true
	case "*":
		if a == 0 || b == 0 {
			return 0, true
		}
		if (a == -1 && b == math.MinInt64) || (b == -1 && a == math.MinInt64) {
			return 0, false
		}
		res := a * b
		if res/a != b {
			return 0, false
		}
		return res, true
	case "&":
		return a & b, true
	case "|":
		return a | b, true
	case "^":
		return a ^ b, true
	}
	return 0, false
}

func evalIntCmp(op string, a, b int64) (bool, bool) {
	switch op {
	case "==":
		return a == b, true
	case "!=":
		return a != b, true
	case "<":
		return a < b, true
	case "<=":
		return a <= b, true
	case ">":
		return a > b, true
	case ">=":
		return a >= b, true
	}
	return false, false
}
