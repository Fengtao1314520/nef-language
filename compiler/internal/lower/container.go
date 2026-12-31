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

package lower

import (
	"fmt"

	"neflang.org/nf/internal/ast"
	"neflang.org/nf/internal/check"
	"neflang.org/nf/internal/ir"
	"neflang.org/nf/internal/runtime"
)

// stdContainer lowers built-in `length(...)` and method calls on containers, `bytes`,
// and OS/runtime handles.
func (c *fc) stdContainer(x *ast.Call, ref check.CallRef, t check.Type) (ir.Val, check.Type, error) {
	if ref.Std == "length" {
		v, vt, err := c.expr(x.Args[0])
		if err != nil {
			return nil, t, err
		}
		c.guardNotNull(v)
		off := runtime.CellLen
		switch vt.Kind {
		case check.List, check.Dict, check.Set:
		case check.Str:
			// `length` on `string` returns the Unicode code-point count rather than UTF-8 byte length.
			off = runtime.StrCount
		case check.Bytes:
			off = runtime.BytesLen
		case check.Json:
			ensureJSON(c.l)
			d := c.f.Temp()
			c.f.Emit(&ir.Call{D: d, HasD: true, Fn: fnJSONCount, Args: []ir.Val{v},
				FT: []ir.T{ir.TInt}, RT: ir.TInt})
			return d, t, nil
		default:
			return nil, t, fmt.Errorf("internal compiler error: unsupported type %s for length", vt)
		}
		d := c.f.Temp()
		c.f.Emit(&ir.Load{D: d, Base: v, Off: off, T: ir.TInt})
		return d, t, nil
	}

	m, ok := x.Callee.(*ast.Member)
	if !ok {
		return nil, t, fmt.Errorf("internal compiler error: expected member call syntax for %s", ref.Std)
	}
	recv, rt, err := c.expr(m.What)
	if err != nil {
		return nil, t, err
	}
	c.guardNotNull(recv)
	switch ref.Std {
	case "dict.set", "dict.remove", "dict.contains",
		"hashset.add", "hashset.remove", "hashset.contains":
		return c.mapAction(x, ref, t)
	}
	switch ref.Std {
	case "list.add":
		// Source slot is already zeroed by `*ast.Take`; guard exclusive handle in c.held
		// across @list_add so OOM releases it once, then zero guard once stored in list.
		addOuter, addFrom := c.openWindow()
		v, vt, err := c.expr(x.Args[0])
		if err != nil {
			return nil, t, err
		}
		v, err = c.cellValue(v, vt, x.Args[0])
		if err != nil {
			return nil, t, err
		}
		c.shareText(v, x.Args[0], vt)
		guard, guarded := c.pushTakeGuard(v, vt)
		c.closeWindow(addOuter, addFrom, v, guard)
		c.f.Emit(&ir.Call{Fn: "@list_add", Args: []ir.Val{recv, c.bitsOf(guard, vt)},
			FT: []ir.T{ir.TInt, ir.TInt}})
		if guarded {
			c.f.Emit(&ir.Mov{D: guard, S: ir.K(0), T: ir.TInt})
		}
		return nil, t, nil
	case "list.sort":
		// Sort comparison mode: 0 = signed 64-bit int, 1 = string content, 2 = float64.
		mode := int64(0)
		if len(rt.Args) > 0 {
			switch rt.Args[0].Kind {
			case check.Str:
				mode = 1
			case check.Float:
				mode = 2
			}
		}
		c.f.Emit(&ir.Call{Fn: "@list_sort", Args: []ir.Val{recv, ir.K(mode)},
			FT: []ir.T{ir.TInt, ir.TInt}})
		return nil, t, nil
	case "list.sort_by":
		// Borrow comparator function value; pass `way = 1` when elements are `float` (passed in XMM registers).
		fn, _, err := c.expr(x.Args[0])
		if err != nil {
			return nil, t, err
		}
		c.guardNotNull(fn)
		way := int64(0)
		if len(rt.Args) > 0 && rt.Args[0].Kind == check.Float {
			way = 1
		}
		c.f.Emit(&ir.Call{Fn: "@list_sort_by", Args: []ir.Val{recv, fn, ir.K(way)},
			FT: []ir.T{ir.TInt, ir.TInt, ir.TInt}})
		return nil, t, nil
	case "list.index_of", "list.contains":
		cOuter, cFrom := c.openWindow()
		v, vt, err := c.expr(x.Args[0])
		if err != nil {
			return nil, t, err
		}
		same := int64(0)
		if len(rt.Args) > 0 && rt.Args[0].Kind == check.Str {
			same = 1 // Compare `string` elements by content, all others by 64-bit bits.
		}
		d := c.f.Temp()
		c.f.Emit(&ir.Call{D: d, HasD: true, Fn: "@list_index_of",
			Args: []ir.Val{recv, c.bitsOf(v, vt), ir.K(same)},
			FT:   []ir.T{ir.TInt, ir.TInt, ir.TInt}, RT: ir.TInt})
		c.closeWindow(cOuter, cFrom)
		if ref.Std == "list.contains" {
			has := c.f.Temp()
			c.f.Emit(&ir.Cmp{Op: ">=", D: has, A: d, B: ir.K(0), T: ir.TInt})
			return has, t, nil
		}
		return d, t, nil
	case "dict.keys", "dict.values":
		which := check.Type{}
		side := int64(0)
		if ref.Std == "dict.values" {
			side = 1
			if len(rt.Args) > 1 {
				which = rt.Args[1]
			}
		} else if len(rt.Args) > 0 {
			which = rt.Args[0]
		}
		way := int64(0)
		if which.Kind == check.Str {
			way = 1 // Copy string entries so the new list owns independent string blocks.
		}
		d := c.f.Temp()
		c.f.Emit(&ir.Call{D: d, HasD: true, Fn: "@dict_entries",
			Args: []ir.Val{recv, ir.K(side), ir.K(way), ir.K(tagList)},
			FT:   []ir.T{ir.TInt, ir.TInt, ir.TInt, ir.TInt}, RT: ir.TInt})
		return d, t, nil
	case "list.first", "list.last":
		// Reuse subscript bounds checking (`last` on an empty list computes index -1 -> error 10031).
		at := c.f.Temp()
		if ref.Std == "list.first" {
			c.f.Emit(&ir.Mov{D: at, S: ir.K(0), T: ir.TInt})
		} else {
			c.f.Emit(&ir.Load{D: at, Base: recv, Off: runtime.CellLen, T: ir.TInt})
			c.f.Emit(&ir.Bin{Op: "-", D: at, A: at, B: ir.K(1), T: ir.TInt})
		}
		cell, err := c.cellOf(recv, rt, at)
		if err != nil {
			return nil, t, err
		}
		return c.readCell(cell, rt, t)
	case "list.clear":
		var elem check.Type
		if len(rt.Args) > 0 {
			elem = rt.Args[0]
		}
		if !reclaimable(elem) {
			// Scalar elements require no destruction: reset length and bump the mutation version counter.
			c.f.Emit(&ir.Store{Base: recv, Off: runtime.CellLen, S: ir.K(0), T: ir.TInt})
			ver := c.f.Temp()
			c.f.Emit(&ir.Load{D: ver, Base: recv, Off: runtime.CellVer, T: ir.TInt})
			c.f.Emit(&ir.Bin{Op: "+", D: ver, A: ver, B: ir.K(1), T: ir.TInt})
			c.f.Emit(&ir.Store{Base: recv, Off: runtime.CellVer, S: ver, T: ir.TInt})
			return nil, t, nil
		}
		loop, done := c.f.Fresh(), c.f.Fresh()
		n := c.f.Temp()
		c.f.Emit(&ir.Lbl{At: loop})
		c.f.Emit(&ir.Load{D: n, Base: recv, Off: runtime.CellLen, T: ir.TInt})
		c.f.Emit(&ir.Jz{V: n, To: done})
		v := c.f.Temp()
		c.f.Emit(&ir.Call{D: v, HasD: true, Fn: "@list_pop_last", Args: []ir.Val{recv},
			FT: []ir.T{ir.TInt}, RT: ir.TInt})
		if err := c.releaseVal(v, elem); err != nil {
			return nil, t, err
		}
		c.f.Emit(&ir.Jump{To: loop})
		c.f.Emit(&ir.Lbl{At: done})
		return nil, t, nil
	case "dict.clear", "hashset.clear":
		var keyT, valT check.Type
		if len(rt.Args) > 0 {
			keyT = rt.Args[0]
		}
		if ref.Std == "dict.clear" && len(rt.Args) > 1 {
			valT = rt.Args[1]
		}
		if reclaimable(keyT) || (ref.Std == "dict.clear" && reclaimable(valT)) {
			cur := c.f.Temp()
			c.f.Emit(&ir.Load{D: cur, Base: recv, Off: runtime.CellData, T: ir.TInt})
			top, done := c.f.Fresh(), c.f.Fresh()
			c.f.Emit(&ir.Lbl{At: top})
			bk := c.f.Temp()
			c.f.Emit(&ir.Call{D: bk, HasD: true, Fn: "@map_next",
				Args: []ir.Val{recv, cur}, FT: []ir.T{ir.TInt, ir.TInt}, RT: ir.TInt})
			c.f.Emit(&ir.Jz{V: bk, To: done})
			c.f.Emit(&ir.Bin{Op: "+", D: cur, A: bk, B: ir.K(runtime.BucketPad), T: ir.TInt})
			if reclaimable(keyT) {
				k := c.f.Temp()
				c.f.Emit(&ir.Load{D: k, Base: bk, Off: runtime.BucketKey, T: ir.TInt})
				if err := c.releaseIfAny(k, keyT); err != nil {
					return nil, t, err
				}
			}
			if ref.Std == "dict.clear" && reclaimable(valT) {
				v := c.f.Temp()
				c.f.Emit(&ir.Load{D: v, Base: bk, Off: runtime.BucketVal, T: ir.TInt})
				if err := c.releaseIfAny(v, valT); err != nil {
					return nil, t, err
				}
			}
			c.f.Emit(&ir.Jump{To: top})
			c.f.Emit(&ir.Lbl{At: done})
		}
		c.f.Emit(&ir.Call{Fn: "@map_clear", Args: []ir.Val{recv}, FT: []ir.T{ir.TInt}})
		return nil, t, nil
		// Read-only borrow: list.slice, bytes.slice, socket.recv_into, dict.get.
	case "dict.get":
		// Borrow `key`; if present, release the unused `default` value and return the table entry,
		// otherwise return `default`. Disable outer temporary tracking because `d` merges two slots.
		defer c.noBorrow()()
		if err := c.preEvalArgs(x, ref); err != nil {
			return nil, t, err
		}
		args := orderedExprs(x, ref)
		kv, kt, err := c.expr(args[0])
		if err != nil {
			return nil, t, err
		}
		c.guardNotNull(kv)
		key := c.bitsOf(kv, kt)
		dv, dt, err := c.expr(args[1])
		if err != nil {
			return nil, t, err
		}
		hit := c.f.Temp()
		c.f.Emit(&ir.Call{D: hit, HasD: true, Fn: "@map_contains", Args: []ir.Val{recv, key},
			FT: []ir.T{ir.TInt, ir.TInt}, RT: ir.TInt})
		absent, done := c.f.Fresh(), c.f.Fresh()
		d := c.f.Temp()
		c.f.Emit(&ir.Jz{V: hit, To: absent})
		cell, err := c.cellOf(recv, rt, key)
		if err != nil {
			return nil, t, err
		}
		got, _, err := c.readCell(cell, rt, t)
		if err != nil {
			return nil, t, err
		}
		c.f.Emit(&ir.Mov{D: d, S: got, T: c.rt(t)})
		if err := c.releaseIfAny(dv, dt); err != nil {
			return nil, t, err
		}
		c.f.Emit(&ir.Jump{To: done})
		c.f.Emit(&ir.Lbl{At: absent})
		c.f.Emit(&ir.Mov{D: d, S: dv, T: c.rt(t)})
		c.f.Emit(&ir.Lbl{At: done})
		return d, t, nil
	case "dict.take":
		// Detach the reference value for `key` and zero the bucket's value slot while leaving
		// the key entry in the dictionary (`contains` remains true and `length` is unchanged).
		kv, kt, err := c.expr(x.Args[0])
		if err != nil {
			return nil, t, err
		}
		c.guardNotNull(kv)
		key := c.bitsOf(kv, kt)
		cell, err := c.cellOf(recv, rt, key)
		if err != nil {
			return nil, t, err
		}
		d, _, err := c.readCell(cell, rt, t)
		if err != nil {
			return nil, t, err
		}
		c.f.Emit(&ir.Store{Base: cell, Off: 0, S: ir.K(0), T: ir.TInt})
		return d, t, nil
	case "list.reverse":
		c.f.Emit(&ir.Call{Fn: "@list_reverse", Args: []ir.Val{recv}, FT: []ir.T{ir.TInt}})
		return nil, t, nil
	case "list.add_all":
		other, _, err := c.expr(x.Args[0])
		if err != nil {
			return nil, t, err
		}
		c.guardNotNull(other)
		way := int64(0)
		if len(rt.Args) > 0 && rt.Args[0].Kind == check.Str {
			way = 1 // Copy string elements into independently owned allocations.
		}
		c.f.Emit(&ir.Call{Fn: "@list_add_all", Args: []ir.Val{recv, other, ir.K(way)},
			FT: []ir.T{ir.TInt, ir.TInt, ir.TInt}})
		return nil, t, nil
	case "list.to_set":
		way, d := int64(0), c.f.Temp()
		if len(rt.Args) > 0 && rt.Args[0].Kind == check.Str {
			way = 1
		}
		c.f.Emit(&ir.Call{D: d, HasD: true, Fn: "@list_to_set",
			Args: []ir.Val{recv, ir.K(way), ir.K(c.keyMode(rt)), ir.K(tagSet)},
			FT:   []ir.T{ir.TInt, ir.TInt, ir.TInt, ir.TInt}, RT: ir.TInt})
		return d, t, nil
	case "list.slice":
		if err := c.preEvalArgs(x, ref); err != nil {
			return nil, t, err
		}
		args := orderedExprs(x, ref)
		lo, _, err := c.expr(args[0])
		if err != nil {
			return nil, t, err
		}
		hi, _, err := c.expr(args[1])
		if err != nil {
			return nil, t, err
		}
		way, d := int64(0), c.f.Temp()
		if len(rt.Args) > 0 && rt.Args[0].Kind == check.Str {
			way = 1
		}
		c.f.Emit(&ir.Call{D: d, HasD: true, Fn: "@list_slice",
			Args: []ir.Val{recv, lo, hi, ir.K(way), ir.K(tagList)},
			FT:   []ir.T{ir.TInt, ir.TInt, ir.TInt, ir.TInt, ir.TInt}, RT: ir.TInt})
		return d, t, nil
	case "bytes.slice":
		if err := c.preEvalArgs(x, ref); err != nil {
			return nil, t, err
		}
		args := orderedExprs(x, ref)
		lo, _, err := c.expr(args[0])
		if err != nil {
			return nil, t, err
		}
		hi, _, err := c.expr(args[1])
		if err != nil {
			return nil, t, err
		}
		d := c.f.Temp()
		c.f.Emit(&ir.Call{D: d, HasD: true, Fn: "@bytes_slice",
			Args: []ir.Val{recv, lo, hi}, FT: []ir.T{ir.TInt, ir.TInt, ir.TInt}, RT: ir.TInt})
		return d, t, nil
	case "bytes.to_base64":
		d := c.f.Temp()
		c.f.Emit(&ir.Call{D: d, HasD: true, Fn: "@bytes_b64_encode", Args: []ir.Val{recv},
			FT: []ir.T{ir.TInt}, RT: ir.TInt})
		return d, t, nil
	case "response.header", "response.header_all":
		// The two query members of the built-in Response read the headers list already stored
		// in field 8; no second network trip. The runtime routine scans the lines, folds ASCII
		// letter case, and allocates a fresh value (or a fresh list of values) for the caller.
		name, _, err := c.expr(x.Args[0])
		if err != nil {
			return nil, t, err
		}
		c.guardNotNull(name)
		hdrs := c.f.Temp()
		c.f.Emit(&ir.Load{D: hdrs, Base: recv, Off: 8, T: ir.TInt})
		all := ir.K(0)
		if ref.Std == "response.header_all" {
			all = ir.K(1)
		}
		d := c.f.Temp()
		c.f.Emit(&ir.Call{D: d, HasD: true, Fn: "@http_header_get",
			Args: []ir.Val{hdrs, name, all}, FT: []ir.T{ir.TInt, ir.TInt, ir.TInt}, RT: ir.TInt})
		return d, t, nil
	case "httpstream.read":
		// One chunk at a time: the runtime reads at most max_bytes and returns a fresh
		// bytes block, empty when the response is finished.
		n, _, err := c.expr(x.Args[0])
		if err != nil {
			return nil, t, err
		}
		d := c.f.Temp()
		c.f.Emit(&ir.Call{D: d, HasD: true, Fn: "@http_stream_read", Args: []ir.Val{recv, n},
			FT: []ir.T{ir.TInt, ir.TInt}, RT: ir.TInt})
		return d, t, nil
	case "httpstream.header", "httpstream.header_all":
		// The runtime asks this stream's request for the raw header block, builds the same
		// list<string> as a completed Response, queries it with the Response helper and
		// releases both the temporary list and the temporary block before returning.
		name, _, err := c.expr(x.Args[0])
		if err != nil {
			return nil, t, err
		}
		c.guardNotNull(name)
		// The scratch block is a raw 24-byte cell (tag is irrelevant: the runtime
		// frees it with @free_guarded, never through a type descriptor).
		tag := tagInt
		all := ir.K(0)
		if ref.Std == "httpstream.header_all" {
			all = ir.K(1)
		}
		d := c.f.Temp()
		c.f.Emit(&ir.Call{D: d, HasD: true, Fn: "@http_stream_header",
			Args: []ir.Val{recv, name, all, ir.K(tag)},
			FT:   []ir.T{ir.TInt, ir.TInt, ir.TInt, ir.TInt}, RT: ir.TInt})
		return d, t, nil
	case "httpstream.close":
		// The name is deliberately kept: a second close reports 10120 instead of
		// silently doing nothing. Scope teardown calls the quiet form, which treats
		// the already-closed handle as a no-op.
		c.f.Emit(&ir.Call{Fn: "@http_stream_close", Args: []ir.Val{recv}, FT: []ir.T{ir.TInt}})
		return nil, t, nil
	case "filereader.read_line":
		d := c.f.Temp()
		c.f.Emit(&ir.Call{D: d, HasD: true, Fn: "@file_reader_line", Args: []ir.Val{recv},
			FT: []ir.T{ir.TInt}, RT: ir.TInt})
		return d, t, nil
	case "filereader.close":
		c.f.Emit(&ir.Call{Fn: "@file_reader_close", Args: []ir.Val{recv}, FT: []ir.T{ir.TInt}})
		return nil, t, nil
	case "listener.accept":
		d := c.f.Temp()
		c.f.Emit(&ir.Call{D: d, HasD: true, Fn: "@net_accept", Args: []ir.Val{recv},
			FT: []ir.T{ir.TInt}, RT: ir.TInt})
		return d, t, nil
	case "socket.send", "socket.send_all", "socket.recv_into":
		fn := "@net_send"
		if ref.Std == "socket.send_all" {
			fn = "@net_send_all"
		} else if ref.Std == "socket.recv_into" {
			fn = "@net_recv_into"
		}
		if err := c.preEvalArgs(x, ref); err != nil {
			return nil, t, err
		}
		argsExpr := orderedExprs(x, ref)
		blk, _, err := c.expr(argsExpr[0])
		if err != nil {
			return nil, t, err
		}
		c.guardNotNull(blk)
		args := []ir.Val{recv, blk}
		fts := []ir.T{ir.TInt, ir.TInt}
		if ref.Std == "socket.recv_into" {
			// Optional byte offset defaults to 0.
			var off ir.Val = ir.K(0)
			if len(argsExpr) > 1 && argsExpr[1] != nil {
				off, _, err = c.expr(argsExpr[1])
				if err != nil {
					return nil, t, err
				}
			}
			args = append(args, off)
			fts = append(fts, ir.TInt)
		}
		d := c.f.Temp()
		c.f.Emit(&ir.Call{D: d, HasD: true, Fn: fn, Args: args, FT: fts, RT: ir.TInt})
		return d, t, nil
	case "socket.peer_address":
		d := c.f.Temp()
		c.f.Emit(&ir.Call{D: d, HasD: true, Fn: "@net_peer_address", Args: []ir.Val{recv},
			FT: []ir.T{ir.TInt}, RT: ir.TInt})
		return d, t, nil
	case "socket.close", "listener.close", "process.close":
		// Invoke the OS handle closer and zero `recv` so scope-exit cleanup becomes a no-op.
		c.f.Emit(&ir.Call{Fn: closerOf(rt), Args: []ir.Val{recv}, FT: []ir.T{ir.TInt}})
		c.f.Emit(&ir.Mov{D: recv, S: ir.K(0), T: ir.TInt})
		return nil, t, nil
	case "thread.number":
		// The handle's low 32 bits are the table slot; the high half is the generation and
		// stays out of the documented number.
		d := c.f.Temp()
		c.f.Emit(&ir.Call{D: d, HasD: true, Fn: "@thread_number", Args: []ir.Val{recv},
			FT: []ir.T{ir.TInt}, RT: ir.TInt})
		return d, t, nil
	case "thread.wait":
		// Join the worker thread, retrieve its return value, and zero `recv` so scope-exit
		// cleanup skips a second `@thread_join`.
		d := c.f.Temp()
		c.f.Emit(&ir.Call{D: d, HasD: true, Fn: "@thread_wait", Args: []ir.Val{recv},
			FT: []ir.T{ir.TInt}, RT: ir.TInt})
		c.f.Emit(&ir.Mov{D: recv, S: ir.K(0), T: ir.TInt})
		return d, t, nil
	case "thread.wait_timeout":
		ms, _, err := c.expr(x.Args[0])
		if err != nil {
			return nil, t, err
		}
		d := c.f.Temp()
		c.f.Emit(&ir.Call{D: d, HasD: true, Fn: "@thread_wait_timeout", Args: []ir.Val{recv, ms},
			FT: []ir.T{ir.TInt, ir.TInt}, RT: ir.TInt})
		return d, t, nil
	case "channel.clone":
		d := c.f.Temp()
		c.f.Emit(&ir.Call{D: d, HasD: true, Fn: "@chan_clone", Args: []ir.Val{recv},
			FT: []ir.T{ir.TInt}, RT: ir.TInt})
		return d, t, nil
	case "channel.send":
		// The element is handed over to the channel; keep it guarded across the call
		// so an exception (closed channel) or OOM releases it exactly once.
		sendOuter, sendFrom := c.openWindow()
		v, vt, err := c.expr(x.Args[0])
		if err != nil {
			return nil, t, err
		}
		v, err = c.cellValue(v, vt, x.Args[0])
		if err != nil {
			return nil, t, err
		}
		c.shareText(v, x.Args[0], vt)
		guard, guarded := c.pushTakeGuard(v, vt)
		c.closeWindow(sendOuter, sendFrom, v, guard)
		c.f.Emit(&ir.Call{Fn: "@chan_send", Args: []ir.Val{recv, c.bitsOf(guard, vt)},
			FT: []ir.T{ir.TInt, ir.TInt}})
		if guarded {
			c.f.Emit(&ir.Mov{D: guard, S: ir.K(0), T: ir.TInt})
		}
		return nil, t, nil
	case "channel.recv":
		var elem check.Type
		if len(rt.Args) > 0 {
			elem = rt.Args[0]
		}
		d := c.f.Temp()
		c.f.Emit(&ir.Call{D: d, HasD: true, Fn: "@chan_recv", Args: []ir.Val{recv},
			FT: []ir.T{ir.TInt}, RT: ir.TInt})
		if c.rt(elem) == ir.TFlt {
			f := c.f.Temp()
			c.f.Emit(&ir.Mov{D: f, S: d, T: ir.TFlt})
			return f, t, nil
		}
		return d, t, nil
	case "channel.close":
		// Idempotent close; keep recv so scope-exit cleanup still releases the refCount.
		c.f.Emit(&ir.Call{Fn: "@chan_close", Args: []ir.Val{recv}, FT: []ir.T{ir.TInt}})
		return nil, t, nil
	case "process.wait":
		d := c.f.Temp()
		c.f.Emit(&ir.Call{D: d, HasD: true, Fn: "@proc_wait", Args: []ir.Val{recv},
			FT: []ir.T{ir.TInt}, RT: ir.TInt})
		return d, t, nil
	case "list.insert_at":
		insOuter, insFrom := c.openWindow()
		if err := c.preEvalArgs(x, ref); err != nil {
			return nil, t, err
		}
		args := orderedExprs(x, ref)
		at, _, err := c.expr(args[0])
		if err != nil {
			return nil, t, err
		}
		v, vt, err := c.expr(args[1])
		if err != nil {
			return nil, t, err
		}
		v, err = c.cellValue(v, vt, args[1])
		if err != nil {
			return nil, t, err
		}
		c.shareText(v, args[1], vt)
		guard, guarded := c.pushTakeGuard(v, vt)
		c.closeWindow(insOuter, insFrom, v, guard)
		c.f.Emit(&ir.Call{Fn: "@list_insert",
			Args: []ir.Val{recv, at, c.bitsOf(guard, vt)}, FT: []ir.T{ir.TInt, ir.TInt, ir.TInt}})
		if guarded {
			c.f.Emit(&ir.Mov{D: guard, S: ir.K(0), T: ir.TInt})
		}
		return nil, t, nil
	case "list.remove_at":
		// Read out the element at `at` and shift subsequent elements left via `@list_shift_out`.
		at, _, err := c.expr(x.Args[0])
		if err != nil {
			return nil, t, err
		}
		cell, err := c.cellOf(recv, rt, at)
		if err != nil {
			return nil, t, err
		}
		got, _, err := c.readCell(cell, rt, t)
		if err != nil {
			return nil, t, err
		}
		c.f.Emit(&ir.Call{Fn: "@list_shift_out", Args: []ir.Val{recv, at},
			FT: []ir.T{ir.TInt, ir.TInt}})
		return got, t, nil
	case "hashset.union", "hashset.intersect", "hashset.difference":
		other, _, err := c.expr(x.Args[0])
		if err != nil {
			return nil, t, err
		}
		c.guardNotNull(other)
		// Set operation code: 0 = union, 1 = intersect, 2 = difference; copy string keys when `way == 1`.
		way := int64(0)
		if len(rt.Args) > 0 && rt.Args[0].Kind == check.Str {
			way = 1
		}
		which := int64(0)
		switch ref.Std {
		case "hashset.intersect":
			which = 1
		case "hashset.difference":
			which = 2
		}
		d := c.f.Temp()
		c.f.Emit(&ir.Call{D: d, HasD: true, Fn: "@set_op",
			Args: []ir.Val{recv, other, ir.K(which), ir.K(way), ir.K(tagSet)},
			FT:   []ir.T{ir.TInt, ir.TInt, ir.TInt, ir.TInt, ir.TInt}, RT: ir.TInt})
		return d, t, nil
	case "list.remove":
		v, vt, err := c.expr(x.Args[0])
		if err != nil {
			return nil, t, err
		}
		mode := int64(0)
		if len(rt.Args) > 0 && rt.Args[0].Kind == check.Str {
			mode = 1
		}
		elem := check.Type{}
		if len(rt.Args) > 0 {
			elem = rt.Args[0]
		}
		if !reclaimable(elem) {
			// Scalar elements may legitimately equal 0, so `@list_remove_flag` returns 1/0 directly.
			d := c.f.Temp()
			c.f.Emit(&ir.Call{D: d, HasD: true, Fn: "@list_remove_flag",
				Args: []ir.Val{recv, c.bitsOf(v, vt), ir.K(mode)},
				FT:   []ir.T{ir.TInt, ir.TInt, ir.TInt}, RT: ir.TInt})
			return d, t, nil
		}
		gone := c.f.Temp()
		c.f.Emit(&ir.Call{D: gone, HasD: true, Fn: "@list_remove",
			Args: []ir.Val{recv, c.bitsOf(v, vt), ir.K(mode)},
			FT:   []ir.T{ir.TInt, ir.TInt, ir.TInt}, RT: ir.TInt})
		// Release the removed heap allocation (non-zero handle when found, 0 when absent).
		if err := c.releaseIfAny(gone, elem); err != nil {
			return nil, t, err
		}
		d := c.f.Temp()
		c.f.Emit(&ir.Cmp{Op: "!=", D: d, A: gone, B: ir.K(0), T: ir.TInt})
		return d, t, nil
	}
	_ = rt
	return nil, t, fmt.Errorf("unsupported standard library call %s in backend", ref.Std)
}

// channelNew lowers `channel.new<T>(cap)`. The element descriptor and destructor
// function are handed to @chan_new so leftover elements are destroyed when the
// last channel reference is released. Plain value types need neither.
func (c *fc) channelNew(x *ast.Call, ref check.CallRef, t check.Type) (ir.Val, check.Type, error) {
	capVal, _, err := c.expr(x.Args[0])
	if err != nil {
		return nil, t, err
	}
	elem := ref.Type
	var desc ir.Val = ir.K(0)
	var destroy ir.Val = ir.K(0)
	if elem.Kind == check.Str {
		destroy = ir.Fn("@free_guarded")
	} else if reclaimable(elem) {
		d, err := c.l.descOf(elem)
		if err != nil {
			return nil, t, err
		}
		desc = ir.D(d)
		destroy = ir.Fn(destroyFn)
	}
	d := c.f.Temp()
	c.f.Emit(&ir.Call{D: d, HasD: true, Fn: "@chan_new",
		Args: []ir.Val{capVal, desc, destroy},
		FT:   []ir.T{ir.TInt, ir.TInt, ir.TInt}, RT: ir.TInt})
	return d, t, nil
}

// mapStore lowers dictionary/set insertion (`d[k] = v`, `d.set(k, v)`, `s.add(k)`):
// if `key` already exists, replaces the value (freeing both the overwritten value and any
// caller-owned duplicate key block); otherwise inserts `(key, val)` via `@map_put`.
