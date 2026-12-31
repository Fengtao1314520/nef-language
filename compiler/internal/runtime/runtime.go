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

//
// The Nef Output Exception (see the LICENSE-EXCEPTION file at the repository
// root) applies to this file: code you write and the binaries you compile with
// it are not subject to the Apache License, and you have no obligation to
// open-source them.

// Package runtime is the small set of routines nef carries itself. They
// are hand-built with the same instruction encoder and hung as one block behind the user code:
// write to the screen, turn an integer into decimal, encode a code point as UTF-8, exit. The
// product depends only on kernel32, links no C runtime and needs nothing installed on this
// machine.
// Every routine shares one frame table: after the entry's push rbp, rsp = rbp-0x100. The low
// 0x20 bytes are the callee's shadow space, the fifth argument lands at [rbp-0xE0], and locals
// count down from [rbp-8]. Only caller-saved registers are used (rax, rcx, rdx, rsi, rdi,
// r8-r11), so routines need not preserve anything for each other. Calls between routines have
// an order: @write sorts first and the rest follow their dependencies. @alloc throws code
// 10091, so it can only be placed after @throw.
package runtime

import (
	"encoding/binary"
	"unicode/utf8"

	"neflang.org/nf/internal/x64"
)

// The built-in error codes. This block holds the few codes that belong to no group
// file, plus the two round-number fallbacks; each group's own codes (41, 51, 60, 61, 71...) sit
// next to the routine that uses them. All of them are 10000 and up: 0-9999 are left for the
// program to write, and separating the bands keeps anyone from thinking they hit a
// built-in code.
const (
	// Exported codes shared between `internal/runtime` and `internal/lower` (single source of truth).
	CodeUnbox       = 10011 // type mismatch on `as` unbox
	CodeRange       = 10013 // value out of range for target type (`int`/`byte`)
	CodeOverflow    = 10021 // integer arithmetic overflow
	CodeDivZero     = 10022 // integer division or remainder by zero
	CodeIndex       = 10031 // index out of bounds: same rule for containers and text
	CodeNoKey       = 10032 // dict has no such key
	CodeMutate      = 10033 // collection modified during iteration
	CodeNullRef     = 10092 // null reference dereference
	CodeJsonToValue = 10115 // JSON tree does not match the requested target type

	codeOverflow   = CodeOverflow
	codeEmptyRange = 10020 // math.random range is empty
	codeCell       = 10030 // default error code for the container and string band: currently only the number bytes.allocate takes uses it
	codeIndex      = CodeIndex
	codeNoKey      = CodeNoKey
	codeNoRoom     = 10091 // cannot get memory from the operating system
	codeStack      = 10093 // call stack too deep, stack exhausted
	// The two borrow-table codes: a block that has been lent out cannot be reclaimed on the spot.
	codeBorrowed    = 10097 // the block being reclaimed is currently borrowed
	codeBorrowFull  = 10098 // retained for message compatibility; the table now grows instead of filling
	borrowSlotBytes = 16    // one borrowed handle (8) plus the caller's position text (8)

	// Writing to a Json tree: an array operation applied to an object, or an object operation applied to an array.
	codeJsonShape = 10114 // this Json tree is not the expected shape
	// A deflate/gzip stream is malformed, or its checksum does not match.
	codeCompress = 10119
)

// Error output fragments. The data section stores these byte sequences verbatim and
// putErrline emits their lengths as immediate operands, so both sides share one definition.
const (
	errHeadText = "error ("
	errMidText  = "): "
	atHeadText  = " (at "
	atTailText  = ")"
)

// Positions inside the frame.
const (
	frameSize = 0x100
	arg5      = -0xE0 // fifth argument landing spot = [rsp+0x20]; each subsequent slot moves toward the rbp side, same table as codegen
	arg6      = -0xD8
	arg7      = -0xD0
	arg8      = -0xC8
	// The ninth and tenth arguments go further out: CreateProcessW has ten parameters, the first four go in registers,
	// the fifth through eighth are already arg5-arg8, and the process-starting routine needs two more argument slots.
	// This frame tier only uses locals in the first twenty slots, which do not overlap with these two (slots 23 and 22).
	arg9  = -0xC0
	arg10 = -0xB8
	// The family above is where this frame, as the CALLER, puts arguments (negative offsets).
	// Reading the fifth and later arguments as the CALLEE uses positive offsets: the caller put
	// them at its own [rsp+0x20], and the return address pushed by call plus this frame's push rbp
	// shifts everything down by 0x10, so that is [rbp+0x30]. The two directions are opposite and
	// must not be mixed (same rule as codegen's inArgOff).
	inArg5  = 0x30
	inArg6  = 0x38
	inArg7  = 0x40
	digits  = -0x28 // upper bound of the digit buffer, 24 bytes up to [rbp-0x40)
	utf8Buf = -0x20 // at most four bytes

	// The fields inside a container object (the handle points at the first position after the object header).
	// Each slot is 8 bytes; the value stored is the intermediate-code slot's value - narrow elements (boolean, byte, unicode)
	// also occupy a full 8 bytes inside a container, so that a container has only one way to move.
	cLen   = 0  // how many items
	cCap   = 8  // how many items the data block can hold
	cData  = 16 // where the data block starts on the heap
	cVer   = 24 // how many times modified: if it changes during iteration, throw code 10033
	cMode  = 32 // how keys compare for equality and hashing: 0 compares the 64 bits, 1 compares by text content
	cTomb  = 40 // how many tombstone slots: empty slots left by deletion, counted in the growth criterion, cleared on rehash
	cObjSz = 48 // how many bytes the container object itself takes (excluding the 8-byte object header)
	minCap = 4  // an empty container first requests a data block at this capacity
)

// The offsets below are one table read by both lowering and the emitter: the
// container object's six fields, the three slots in a bucket, and the first two slots of a
// text object. Both the runtime routines and the intermediate code lay out by it, and neither
// side may count them again.
const (
	CellLen   = cLen  // how many items the container holds
	CellCap   = cCap  // how many items the data block can hold
	CellData  = cData // where the data block starts on the heap
	CellVer   = cVer  // how many times it has been modified: the 10033 check relies on this
	CellMode  = cMode // how keys hash and compare, written in when the table is created
	CellTomb  = cTomb // how many tombstone slots: the debug side and tests use this to gauge degradation
	CellSize  = cObjSz
	BucketPad = stride // how many bytes one bucket slot takes
	BucketKey = bKey   // which slot in the bucket holds the key: iterating a dict hands out this position
	BucketVal = bVal   // which slot in the bucket holds the value: both `d[k]` and `d[k]=v` land here
	StrBytes  = 0      // text: how many bytes the UTF-8 takes
	StrCount  = 8      // text: how many code points, length(text) reads this position
)

// RefKind says where a RIP-relative reference finally points.
type RefKind int

const (
	RefData    RefKind = iota // the runtime's own static data, Name looks up DataAt
	RefIAT                    // slot Off in the import table
	RefRoutine                // RIP-relative call or lea targeting another runtime routine Name
)

// Ref is one position in the code awaiting backfill; At is its offset within the whole Code
// block.
type Ref struct {
	At   int
	Kind RefKind
	Name string
	Off  int
}

// Part is the span one routine occupies within the whole Code block. Parts tile Code in
// order without overlap.
type Part struct {
	Name string
	Off  int
	Refs []Ref
}

// Import is one imported symbol: the function name plus the DLL it lives in. The product
// asks only kernel32.dll and links no C runtime; with one DLL, recording names was enough.
// The network layer also asks ws2_32.dll and winhttp.dll, so every name must carry its own
// module.
type Import struct {
	DLL  string
	Name string
}

// kernel32, ws2_32 and winhttp are the three modules in the table today. Formerly there
// was a single import library; the network layer gives every name its own: winsock lives in
// ws2_32.dll and the HTTP client in winhttp.dll, both system DLLs present on every Windows,
// and still no C runtime.
const (
	kernel32 = "kernel32.dll"
	ws2      = "ws2_32.dll"
	// winhttp is the third module (the lower half of the network layer): the HTTP client is handed to it entirely,
	// TLS, redirects and certificates are done by the system. Still a system DLL present on every Windows,
	// still no C runtime, so "copy and run" is unaffected - the same reason already stated when ws2_32 was added.
	winhttp = "winhttp.dll"
)

// importsOf merges a run of names into one module's imports, used to write the imports
// table.
func importsOf(dll string, names ...string) []Import {
	out := make([]Import, 0, len(names))
	for _, n := range names {
		out = append(out, Import{DLL: dll, Name: n})
	}
	return out
}

// Blob is everything one Build produces.
type Blob struct {
	Code    []byte
	Parts   []Part
	Data    []byte
	DataAt  map[string]int
	Imports []Import
}

// Build emits all routines. @write goes first: every other one calls it.
func Build() Blob {
	b := newRt()
	// The three print routines are ordered by dependency: @write_now only calls the two system names, @out_flush calls it, @write calls those two
	// (registration order is dependency order; the callee must be registered first).
	b.routine("@write_now", writeNow)
	b.routine("@out_flush", outFlush)
	b.routine("@write", write)
	// Print destination (0 = stdout, 1 = stderr): @write reads it, print points set it before writing each segment
	b.routine("@out_err", outErr)
	b.routine("@put_int", putInt)
	b.routine("@put_str", putStr)
	b.routine("@put_char", putChar)
	b.routine("@put_bool", putBool)
	b.routine("@put_space", putSpace)
	b.routine("@put_nl", putNL)
	// @exit calls it, so it is placed before @exit; its own dependencies @write/@put_int/@put_nl are all further ahead.
	b.routine("@heap_report", heapReport)
	b.routine("@leak_report", leakReport)
	b.routine("@leak_sample", leakSample)
	b.routine("@exit", exitProc)
	// The exit path for fatal errors like stack exhaustion. It only calls @out_flush (placed further ahead),
	// not @heap_report, and not WSACleanup: those two steps need a stack that cannot be opened on the spot.
	// The winsock startup step: the first instruction of `nef.main` calls it
	b.routine("@winsock_start", winsockStart)
	// @free is placed before @throw: the throw path must free the handler records it detaches (@throw_walk calls @free).
	b.routine("@free", free)
	// Returning a former fixed scratch buffer. @thread_exit needs it, so it is registered here.
	b.routine("@buf_release", bufRelease)
	// The "error (code): message" line: shared by the path where the chain reaches empty and the default handler at the top of nef.main.
	b.routine("@put_errline", putErrline)
	// Call chain: both the step where @throw_walk reaches an empty chain and the top section of nef.main call it,
	// printing the chain captured on the spot by @trace_build one frame per line to stdout;
	// if nothing was captured, not a single byte is emitted.
	// Its dependencies @write/@put_str/@put_space/@put_nl are all further ahead.
	b.routine("@trace_print", tracePrint)
	// The walker is @throw_walk: a frame's cleanup record, after finishing its own frame's frees, calls back into it to keep walking outward,
	// so it is placed before the routines that call it.
	b.routine("@throw_walk", throwWalk)
	b.routine("@die", die)
	// @alloc must throw code 10091. That path does not call @throw: @throw needs the capture chain, and growing the capture chain needs @alloc,
	// which would form a cycle. So it places the code and message into the two static spots, clears the chain, and calls @throw_walk directly (see that spot in alloc).
	b.routine("@alloc", alloc)
	// @state_init prepares the state block for this thread, needing only @alloc (the heap's own slots are still static,
	// this step does not need R12), so it is placed after @alloc. Called by the startup step and the worker side of section 5.
	b.routine("@state_init", stateInit)
	// The two from section 5: @release_begin reads and writes its own slot, needs nothing; @thread_exit needs @out_flush (placed first)
	// and @exit (placed after @heap_report), so both are placed after @state_init and before the user code that calls them.
	b.routine("@release_begin", releaseBegin)
	b.routine("@thread_exit", threadExit)
	// The stack-exhausted path: every frame checks the stack once at entry and jumps here if it drops below the floor. It is placed after @thread_exit
	// because both sides call it: the program's thread ends entirely, while a spawned thread only ends itself and leaves 10093 for the
	// waiting side to read. Labels are taken on the spot inside `routine`, so dependencies must come first.
	b.routine("@die_stack", dieStack)
	// @trace_build captures the chain on the spot (one address per frame), needing @alloc and @free (when that run of positions grows its block),
	// so it is placed after @alloc and before @throw, which needs it.
	b.routine("@trace_build", traceBuild)
	// @trace_text arranges the captured run into a piece of text: only a catch block that wrote the name `trace` calls it,
	// it needs @alloc, so it is also placed after @alloc.
	b.routine("@trace_text", traceText)
	// @throw only does "store the code, message, and the frame where the throw happened into the three slots in the state block, link the chain, and walk on".
	// @rethrow takes the same path, only these three must be re-placed from the slots: the `finally` section may contain calls,
	// and each operation that might throw places its position into that slot, overwriting the original one.
	// The third argument r8 is that position text; the few spots where the runtime throws on its own cannot name it, so they place 0.
	b.routine("@throw", throw)
	b.routine("@rethrow", rethrow)
	// Full copy of a struct: value types allocate a fresh block on every hand-off, the marker is copied from the source
	b.routine("@copy_block", copyBlock)
	// Growth copies the old bytes through @copy_block, so @buf_ensure is placed after it.
	// Release only needs @free, and @thread_exit calls it, so it sits near @free below.
	b.routine("@buf_ensure", bufEnsure)
	// The two borrow-table routines: both @borrow_add and @free_guarded call @throw (via throwWith),
	// and @free_guarded also calls @free, so both are placed after @throw and before the user code that calls them.
	b.routine("@borrow_add", borrowAdd)
	b.routine("@borrow_drop", borrowDrop)
	b.routine("@free_guarded", freeGuarded)
	// The shape mismatch (code 10114) for writing to a Json tree: only calls @throw, placed after it.
	b.routine("@json_shape_fail", jsonShapeFail)
	// The static slots of the dozen or so json intermediate-code functions rely on this pair for serialization; both need srwTake/srwGive and
	// GetCurrentThreadId, placed where the locks and imports are already in place.
	b.routine("@json_enter", jsonEnter)
	b.routine("@json_leave", jsonLeave)
	// @str_retain is placed after @free only because it and the return of that block belong to the same ledger; it calls nothing itself.
	b.routine("@str_retain", strRetain)
	// The `bytes` tier: all three need only @alloc and @throw, slice needs bytes_new first.
	// The four text-and-file routines moved up to this tier, so they are placed before those (all of @str_to_bytes, @bytes_str,
	// and @file_read_bytes call @bytes_new).
	b.routine("@bytes_new", bytesNew)
	b.routine("@bytes_at", bytesAt)
	b.routine("@bytes_slice", bytesSlice)
	// Joining the blocks in a list into one new block needs bytes_new first.
	b.routine("@bytes_join", bytesJoin)
	// Handler chain: @throw_walk recognises it, a catch block appends one on entry and one on exit, a frame that registered anything appends a frame cleanup record at entry
	b.routine("@push_handler", pushHandler)
	b.routine("@push_abandon", pushAbandon)
	b.routine("@pop_handler", popHandler)
	b.routine("@str_cat", strCat)
	b.routine("@list_new", listNew)
	b.routine("@list_add", listAdd)
	b.routine("@list_at", listAt)
	b.routine("@list_touch", listTouch)
	b.routine("@str_eq", strEq)
	b.routine("@list_remove", listRemove)
	b.routine("@list_remove_flag", listRemoveFlag)
	// The text branch: first compare characters, then cut a slice, and only then split by a delimiter
	b.routine("@str_cmp", strCmp)
	b.routine("@str_sub", strSub)
	b.routine("@str_split", strSplit)
	b.routine("@str_to_int", strToInt)
	// The kind of number with a decimal point coming in from text: unrecognised spellings use the same code as above
	b.routine("@str_to_float", strToFloat)
	// Indexing and iteration over text: first decode one code point, then jump to the next position
	b.routine("@str_at", strAt)
	b.routine("@str_dec", strDec)
	b.routine("@str_adj", strAdj)
	// The operating-system access routines: translation and validation come first, @file_read and @read_line use them later
	b.routine("@count_runes", countRunes)
	b.routine("@to_wide", toWide)
	b.routine("@utf8_ok", utf8Ok)
	b.routine("@file_read", fileRead)
	// The seven from M2b: the three attribute routines share @file_attrs, the two directory routines share @file_list (differing by one flag slot),
	// the two chunked routines one reads a segment and one overwrites a segment. All ordered after @to_wide/@str_sub/@list_add/@free.
	b.routine("@file_attrs", fileAttrs)
	b.routine("@file_size", fileSize)
	b.routine("@file_modified", fileModified)
	b.routine("@file_readonly", fileReadonly)
	b.routine("@file_list", fileList)
	b.routine("@file_read_from", fileReadFrom)
	b.routine("@file_write_at", fileWriteAt)
	// The two directory routines: the reading one needs @list_new, the writing one needs @alloc/@free,
	// both are placed after those and also after @to_wide.
	b.routine("@file_mkdir", fileMkdir)
	b.routine("@file_is_dir", fileIsDir)
	b.routine("@file_rename", fileRename)
	b.routine("@file_rmdir", fileRemoveDir)
	// The other two: copy the whole thing, and build the missing layers all at once
	b.routine("@file_copy", fileCopy)
	b.routine("@file_mkdirs", fileMkdirs)
	b.routine("@file_read_bytes", fileReadBytes)
	b.routine("@file_write_bytes", fileWriteBytes)
	b.routine("@read_line", readLine)
	b.routine("@args", args)
	// dict and hashset share one table; the order they are placed in is the order they call each other
	b.routine("@hash", hashKey)
	b.routine("@key_eq", keyEq)
	b.routine("@map_find", mapFind)
	b.routine("@map_new", mapNew)
	b.routine("@map_grow", mapGrow)
	b.routine("@map_put", mapPut)
	b.routine("@map_at", mapAt)
	b.routine("@map_contains", mapContains)
	b.routine("@map_remove", mapRemove)
	b.routine("@map_remove_flag", mapRemoveFlag)
	b.routine("@map_next", mapNext)
	b.routine("@map_clear", mapClear)
	// The float branch: first the basic operations for decomposition and comparison, and only then @put_float
	b.routine("@f_mul", fMul)
	b.routine("@f_hi", fHi)
	b.routine("@f_expand", fExpand)
	b.routine("@f_round", fRound)
	b.routine("@f_digit", fDigit)
	b.routine("@f_cmp", fCmp)
	b.routine("@f_layout", fLayout)
	b.routine("@put_float", func(x *rt) { putFloat(x, false) })
	// Modulo is placed last: if it needs to print or borrow another routine, those are all already compiled
	b.routine("@f_order", fOrder)
	b.routine("@fmod", fMod)
	// Turning a value into text (number.to_string): @str_wrap is the common finish, so it is placed before the four @*_str routines
	b.routine("@str_wrap", strWrap)
	b.routine("@int_str", intStr)
	b.routine("@char_str", charStr)
	b.routine("@bool_str", boolStr)
	b.routine("@float_str", func(x *rt) { putFloat(x, true) })
	// Actions attached to text and list: search is the foundation, the rest rely on it or on @str_sub to build results
	b.routine("@str_index", strIndex)
	b.routine("@str_contains", strContains)
	b.routine("@str_case", strCase)
	b.routine("@str_trim", strTrim)
	b.routine("@str_rune_off", strRuneOff)
	b.routine("@str_slice", strSlice)
	b.routine("@str_replace", strReplace)
	b.routine("@str_to_list", strToList)
	b.routine("@list_join", listJoin)
	b.routine("@list_free_strings", listFreeStrings)
	// The three for containers and text: the comparison side reuses the three existing checks from @str_eq/@str_cmp/@f_order.
	b.routine("@str_index_of", strIndexOf)
	b.routine("@str_edges", strEdges)
	// Padding at both ends: doubling to fill that segment, trimming to a code-point boundary at the finish
	b.routine("@str_pad", strPad)
	b.routine("@list_index_of", listIndexOf)
	b.routine("@list_sort", listSort)
	b.routine("@list_sort_by", listSortBy)
	b.routine("@dict_entries", dictEntries)
	// These three: head, tail, and clearing the whole thing use the same check as @list_at; the three set routines build a new table via @map_*
	b.routine("@list_pop_last", listPopLast)
	b.routine("@set_op", setOp)
	// The math group: the four integer routines compute on their own, the float ones borrow @f_order's direction mask
	b.routine("@i_abs", iAbs)
	b.routine("@f_abs", fAbs)
	b.routine("@i_min", iMin)
	b.routine("@i_max", iMax)
	b.routine("@f_min", fMin)
	b.routine("@f_max", fMax)
	b.routine("@i_pow", iPow)
	// The three float-rounding-to-integer routines call @math_*: the name @f_round is already taken by "round to p decimal places",
	// and a duplicate name would make routine overwrite the label, sending the earlier call to the wrong place.
	b.routine("@math_floor", intFloor)
	b.routine("@math_ceil", intCeil)
	b.routine("@math_round", intRound)
	b.routine("@f_sqrt", fSqrt)
	// The five later-added math routines: one constant, two trigonometric, one natural log, one float random.
	// The last four use x87 (there is no SSE-instruction way to compute sine on this machine), see the encodings in `x64`.
	b.routine("@f_pi", fPi)
	b.routine("@f_sine", fSine)
	b.routine("@f_cosine", fCosine)
	b.routine("@f_natural_log", fNaturalLog)
	b.routine("@f_random_float", fRandomFloat)
	// The two clock routines: they only take values from the system, do not touch text, so they are placed at the very end and depend on nothing
	b.routine("@time_now", timeNow)
	b.routine("@time_elapsed", timeElapsed)
	b.routine("@time_parts", timeParts) // split a second count into the seven integers of the built-in Calendar
	b.routine("@sleep", sleepMs)
	// The path and environment groups: both rely on the static buffers aWide/wPath/aBuf,
	// they do not call each other, so their order does not matter; the only ordering requirement is that they all come after @to_wide,
	// @str_sub, @alloc, and @throw (those are already registered earlier above)
	b.routine("@path_join", pathJoin)
	b.routine("@path_file_name", pathFileName)
	b.routine("@path_extension", pathExtension)
	b.routine("@path_exists", pathExists)
	b.routine("@env_get", envGet)
	b.routine("@env_set", envSet)
	b.routine("@env_unset", envUnset)
	b.routine("@env_cwd", envCwd)
	b.routine("@env_names", envNames)
	// The three that write outward (file.exists reuses the @path_exists above, the lowering side points straight at it)
	b.routine("@file_write", fileWrite)
	b.routine("@file_append", fileAppend)
	b.routine("@file_remove", fileRemove)
	// The last math routine: random. It only uses kernel32's counter, does not touch text or the heap
	b.routine("@i_random", iRandom)
	// The regular_expression group. The matching engine only uses its three static buffers (instruction block, thread table, the compile-time stack),
	// does not touch the operating system. Order: compile needs @rx_ensure, @rx_scan needs @rx_at, the four entry points need everything before them
	b.routine("@rx_ensure", rxEnsure)
	b.routine("@rx_compile", rxCompile)
	b.routine("@rx_at", rxAt)
	b.routine("@rx_scan", rxScan)
	b.routine("@regex_match", regexMatch)
	b.routine("@regex_find", regexFind)
	b.routine("@regex_replace", regexReplace)
	b.routine("@regex_split", regexSplit)
	// The six attached to list. Order matters: add_all and slice both need @list_add first,
	// to_set needs @map_new and @map_put first, slice and add_all copying text need @str_sub first.
	b.routine("@list_reverse", listReverse)
	b.routine("@list_insert", listInsert)
	b.routine("@list_shift_out", listShiftOut)
	b.routine("@list_add_all", listAddAll)
	b.routine("@list_slice", listSlice)
	b.routine("@list_to_set", listToSet)
	// The remaining routines attached to text, numbers, paths, directories, and math.
	// Order matters: @bytes_str and @b64_decode need @utf8_ok and @str_sub first,
	// @num_str_base needs @str_wrap first, @file_remove_tree needs @file_walk first.
	b.routine("@str_rindex", strRIndex)
	b.routine("@str_trim_head", strTrimHead)
	b.routine("@str_trim_tail", strTrimTail)
	// `text.escape_json`: only calls @alloc, so it is placed with this batch of text actions. It is a prerequisite for the web-side
	// automated test framework: every CDP command is a hand-assembled piece of JSON.
	b.routine("@str_json_escape", strJsonEscape)
	b.routine("@str_repeat", strRepeat)
	b.routine("@str_to_bytes", strToBytes)
	b.routine("@bytes_str", bytesToStr)
	b.routine("@b64_encode", b64Encode)
	b.routine("@b64_decode", b64Decode)
	// The same pair of actions moved to the `bytes` tier (prerequisite for the web-side automated test framework: frames received over TCP are bytes,
	// they must be written as base64 to fit into JSON; conversely the binary returned by `bytes.from_base64` is not validated as UTF-8).
	b.routine("@bytes_b64_encode", b64BytesEncode)
	b.routine("@bytes_b64_decode", b64BytesDecode)
	b.routine("@str_int_base", strToIntBase)
	b.routine("@num_str_base", numToStrBase)
	b.routine("@i_sign", iSign)
	b.routine("@f_sign", fSign)
	b.routine("@set_seed", setSeed)
	b.routine("@f_tangent", fTangent)
	b.routine("@f_arctangent", fArctangent)
	b.routine("@f_log_base_10", fLogBase10)
	b.routine("@f_exponential", fExponential)
	// @f_pow calls @f_natural_log and @f_exponential, both already placed above.
	b.routine("@f_pow", fPow)
	b.routine("@f_is_finite", floatIsFinite)
	b.routine("@path_dir", pathDir)
	b.routine("@path_abs", pathAbs)
	b.routine("@env_chdir", envChdir)
	b.routine("@tz_offset", tzOffset)
	b.routine("@file_walk", fileWalk)
	b.routine("@file_remove_tree", fileRemoveTree)
	// The `net` group. All placed last: @net_fail calls @str_cat/@int_str/@throw,
	// and every other routine calls @net_fail, and registration order is dependency order (a missing label shows up as "label 0 has no landing spot").
	b.routine("@net_fail", netFail)
	b.routine("@net_connect", netConnect)
	b.routine("@net_listen", netListen)
	b.routine("@net_accept", netAccept)
	b.routine("@net_send", netSend)
	b.routine("@net_send_all", netSendAll)
	b.routine("@net_recv_into", netRecvInto)
	b.routine("@net_peer_address", netPeerAddress)
	b.routine("@net_close", netClose)
	// The `http` group: one request is laid out as a straight line by these five (on the `httpAction` side).
	// Order matters: @http_headers needs @list_new/@str_sub/@free, @http_body needs @bytes_new/@alloc,
	// @http_inflate needs @alloc/@free/@bytes_new, and the failure path of all five needs @net_fail,
	// so all are placed after the net group.
	b.routine("@http_begin", httpBegin)
	b.routine("@http_status", httpStatus)
	b.routine("@http_headers", httpHeaders)
	b.routine("@http_inflate", httpInflate)
	b.routine("@http_body", httpBody)
	b.routine("@http_close", httpClose)
	// Response query members: registered after the list and text routines they call.
	b.routine("@http_header_get", httpHeaderGet)
	b.routine("@http_header_list_free", httpHeaderListFree)
	// Streaming handles reuse @http_begin and @http_headers, so they sit after both.
	b.routine("@http_stream_begin", httpStreamBegin)
	b.routine("@http_stream_close", httpStreamClose)
	b.routine("@http_stream_close_quiet", httpStreamCloseQuiet)
	b.routine("@http_stream_read", httpStreamRead)
	b.routine("@http_stream_header", httpStreamHeader)
	// Streaming line-by-line file reader: needs @to_wide/@utf8_ok/@count_runes/@alloc/@throw.
	b.routine("@file_open_lines", fileOpenLines)
	b.routine("@file_reader_line", fileReaderLine)
	b.routine("@file_reader_close", fileReaderClose)
	b.routine("@file_reader_close_quiet", fileReaderClose)
	// The compression tier. Both decoders call @http_inflate and @bytes_slice;
	// the encoders call @alloc/@free/@bytes_new and the shared RFC tables.
	// Registration order is dependency order, so all of those are already above.
	b.routine("@bytes_deflate_compress", bytesDeflateCompress)
	b.routine("@bytes_deflate_decompress", bytesDeflateDecompress)
	b.routine("@bytes_gzip_compress", bytesGzipCompress)
	b.routine("@bytes_gzip_decompress", bytesGzipDecompress)
	// The `process` tier: start a program, wait for it to finish and get the exit code, or end it without waiting.
	// Order matters: all three need @to_wide/@str_cat/@int_str/@free/@throw, and @proc_start also needs the CloseHandle
	// import name - the failure path of all needs @proc_fail, so the four are placed consecutively.
	b.routine("@proc_fail", procFail)
	// The reader is a raw Win32 thread entry: no language state, but @proc_run needs its label.
	// @proc_run itself needs @to_wide/@bytes_new/@proc_fail, all registered above.
	b.routine("@proc_drain", procDrain)
	b.routine("@proc_run", procRun)
	b.routine("@proc_quote_cmd", procQuoteCmd)
	b.routine("@proc_exec", procExec)
	b.routine("@proc_start", procStart)
	b.routine("@proc_wait", procWait)
	b.routine("@proc_close", procClose)
	// The `thread` tier. Order matters here: @thread_begin needs @state_init/@push_handler/
	// @put_errline/@trace_print/@pop_handler/@thread_exit, @thread_start needs @proc_fail,
	// @thread_wait needs @throw - the four routines must be placed after everything they need, so they can all get their labels.
	b.routine("@thread_begin", threadBegin)
	b.routine("@thread_start", threadStart)
	b.routine("@thread_wait", threadWait)
	b.routine("@thread_join", threadJoin)
	b.routine("@thread_number", threadNumber)
	b.routine("@thread_wait_timeout", threadWaitTimeout)
	// The `channel` tier: generational handle table with one SRWLOCK and two condition
	// variables per bounded channel. All dependencies (@alloc/@buf_ensure/@throw) are above.
	b.routine("@chan_new", channelNew)
	b.routine("@chan_clone", channelClone)
	b.routine("@chan_send", channelSend)
	b.routine("@chan_recv", channelRecv)
	b.routine("@chan_close", channelClose)
	b.routine("@chan_release", channelRelease)
	code, refs := b.finish()

	data, at := dataBytes()
	return Blob{
		Code:    code,
		Parts:   partsOf(b.order, refs),
		Data:    data,
		DataAt:  at,
		Imports: imports,
	}
}

// The order of imports is the sequence number in SecIAT; routines look up by name. Names from the same DLL must be written consecutively:
// when assembling the PE, descriptors are cut run by run (runsOf in internal/pe), and interleaving another module's name would fail to assemble.
var imports = groupImports(
	importsOf(kernel32,
		"GetStdHandle", "WriteFile", "ExitProcess", "VirtualAlloc",
		"CreateFileW", "ReadFile", "GetFileSizeEx", "CloseHandle",
		"MultiByteToWideChar", "WideCharToMultiByte", "GetCommandLineW",
		"GetSystemTimeAsFileTime", "QueryPerformanceCounter", "QueryPerformanceFrequency",
		"GetEnvironmentVariableW", "SetEnvironmentVariableW", "GetCurrentDirectoryW", "GetFileAttributesW",
		"GetEnvironmentStringsW", "FreeEnvironmentStringsW",
		"GetCurrentProcess", "GetProcessHandleCount",
		"DeleteFileW",
		// The four needed by the seven from M2b: three for listing directories, one for chunked positioning.
		"FindFirstFileW", "FindNextFileW", "FindClose", "SetFilePointerEx",
		// The ones needed by the nine directory routines: three for directories, one for asking the failure reason once, one for waiting a while.
		"CreateDirectoryW", "RemoveDirectoryW", "MoveFileW", "GetLastError", "Sleep",
		// The other two: copying the whole thing goes through CopyFileW, building layer by layer still uses CreateDirectoryW above.
		"CopyFileW", "SetCurrentDirectoryW", "GetTimeZoneInformation",
		// The `process` tier: start a program, wait for it to finish, ask for the exit code, or end it without waiting.
		// The close-handle one (CloseHandle) already came in with the file and directory path, so only four are added here.
		"CreateProcessW", "WaitForSingleObject", "GetExitCodeProcess", "TerminateProcess",
		// The thread path: needs a TLS slot number and registers this thread's state block into that slot;
		// plus the "end only this thread" one (the branch @thread_exit takes) and the two for starting a thread and returning the state block.
		// Retrieval only happens at the two spots: startup and the worker entry point; after that R12 holds it for life, so `TlsGetValue`
		// is not needed in this version (the day it is needed, add a name to this run and update the import-table test accordingly).
		"TlsAlloc", "TlsSetValue", "AcquireSRWLockExclusive", "ReleaseSRWLockExclusive",
		"ExitThread", "CreateThread", "VirtualFree",
		// The json group is written in intermediate code, with the cursor and error recorded in static slots; per-thread re-entry needs to recognise which thread,
		// so a current thread number is needed.
		"GetCurrentThreadId",
		// The synchronous `process.run` tier: one pair to create the three anonymous pipes,
		// one to choose which ends the child inherits. Appended here so earlier kernel32 slot
		// numbers do not move.
		"CreatePipe", "SetHandleInformation",
		// The `channel` group: Win32 condition variables for bounded send/recv blocking.
		"InitializeConditionVariable", "SleepConditionVariableSRW",
		"WakeConditionVariable", "WakeAllConditionVariable",
	),
	// The network layer: winsock startup and teardown, plus the seventeen names the `net` group asks for, nineteen names in total.
	// InetPtonW writes the listen bind address as IPv4 dotted decimal, getpeername looks up the peer address for a socket.
	// Names from the same module must be listed consecutively (runsOf in internal/pe cuts descriptors by run), so this run is listed in full.
	importsOf(ws2, "WSAStartup", "WSACleanup",
		"socket", "closesocket", "connect", "bind", "listen", "accept", "send", "recv",
		"setsockopt", "getsockopt", "ioctlsocket", "select", "GetAddrInfoW", "FreeAddrInfoW",
		"WSAGetLastError", "InetPtonW", "getpeername"),
	// The `http` group: the three steps of session, connection, and request each take a handle; send, receive the reply, ask for the status code and headers,
	// read the body, set the timeout, append headers, set flags, close handles - eleven names. The three parts of the URL are scanned by this layer itself (see
	// @http_begin in internal/runtime/http.go), not through WinHttpCrackUrl: that one needs
	// the byte shape of URL_COMPONENTS.
	importsOf(winhttp, "WinHttpOpen", "WinHttpConnect", "WinHttpOpenRequest", "WinHttpSendRequest",
		"WinHttpReceiveResponse", "WinHttpReadData", "WinHttpQueryHeaders", "WinHttpSetTimeouts",
		"WinHttpAddRequestHeaders", "WinHttpSetOption", "WinHttpCloseHandle"))

// groupImports merges the per-module name runs into that one table, and the merge order is
// the order the modules stand in. Three modules fed into append would need two nesting levels;
// this routine removes one.
func groupImports(gs ...[]Import) []Import {
	var out []Import
	for _, g := range gs {
		out = append(out, g...)
	}
	return out
}

// VirtualAlloc's four parameters and the relevant flags.
const (
	allocCommitReserve = 0x3000 // MEM_COMMIT | MEM_RESERVE
	pageReadWrite      = 0x04   // PAGE_READWRITE
	minChunk           = 0x100000
	page               = 0x1000
	// outBufCap is the size of one thread's line buffer segment. If a line fits, it is handed over in one go;
	// if it does not fit, the buffer is handed over first and then more is accumulated (that kind of line is split into several writes, the characters on screen are identical).
	outBufCap = 65536
)

// The free-list shape.
//
// Bands: band k holds blocks whose total size (the 8-byte header included) falls in (8<<k, 8<<(k+1)],
// and the largest band caps at 8<<16 = 512 KiB. Anything bigger never enters freeHeads; releasing
// one hangs it on bigFree, a single first-fit list, so a loop that keeps asking for a large block
// reuses it instead of growing the arena.
//
// What hangs on the chain is the DATA POINTER rather than the block start, so the next pointer is written into
// the first 8 bytes of the data area and the header's two slots (runtime type tag and size) stay intact:
// when taken back from the chain, the block's size and how many bytes to zero are still known.
// Therefore the data area must have at least 8 writable bytes - @alloc pads requests under 8 up to 8 (see that line in alloc).
//
// The entries that return immediately without processing are part of the design, not an omission:
// a size of 0 in the header means the block is not on the heap (the 8-byte placeholder header before each literal
// in the static text pool is all zeros, see internal/codegen/data.go), a runtime type tag of FreeSentinel means it is
// already on the chain (a double free becomes a no-op rather than breaking the chain), and the legacy SharedTag means
// the block was marked by the old never-reclaim scheme. A RefTag block is different: it is decremented atomically
// and only chained when the count reaches zero (see @free/@str_retain).
const (
	// Bands are split into two parts: **the low band has one size per band** - total size 16-512 in steps of 8 bytes
	// (63 bands), and only above that the 10 bands of 1024/2048/.../512 KiB. The reason for exact banding in the low band:
	// when a band holds (u/2, u], it must contain two sizes, and the "split only if surplus >= 16" cut cannot handle
	// a **pair that differs by only 8 bytes** (a text-key block totalling 32, a two-field class block totalling 24) -
	// the smaller request occupies the larger block, and when the next request needs the larger block only the smaller
	// one is left on the chain, so each round bumps one extra block (measured 32/64 bytes/round, all blocks returned to the chain, measured level still rising).
	freeExactClasses = 63                    // total size 16-512: one size per band
	freeClasses      = freeExactClasses + 10 // plus the 10 bands of 1024/2048/.../512 KiB
	freeExactMax     = 512                   // top of the low band: above this, the doubling section is used
	freeMinData      = 8
	freeMaxTotal     = 512 << 10
	// freeSplitMin is the threshold for "cutting a large block": the surplus must fit at least one new block header (8) plus a place to hang on the chain (freeMinData).
	// If it cannot be cut, the whole block is handed out - waste is capped at 16 bytes, independent of the band size (see that section in alloc).
	freeSplitMin = 16
	// headerDataMax is the largest data size a block header can record: that field is four
	// bytes (the header is eight in total - four for the runtime type tag, four for the size). A request
	// above it is stored as a much smaller number, so the heap's books no longer match the
	// block's real size while chaining, splitting and wiping all follow the wrong figure. Such a
	// request is not treated as one that can be served: it leaves through the same exit as an
	// out-of-memory request.
	headerDataMax = int64(0xFFFFFFFF)
	// FreeSentinel is written into the type-word slot of a block already on the free list: a double free is recognised and becomes a no-op.
	FreeSentinel = 0x68636565
	// DestroyingTag means "this block is being destroyed": it is written into the same slot before destruction, so a pass that loops back
	// (the same block pointed to from two places, or a field pointing back to itself) is recognised and skipped directly -
	// cycles and diamond references are each destroyed only once, without a separate "where have I destroyed" table.
	// After writing, the block is never read again, so overwriting the runtime type tag costs nothing.
	DestroyingTag = 0x64657374
	// SharedTag is the legacy "never reclaim" mark. It is no longer written by the compiler;
	// @free still recognises it so an old-style block stays harmless.
	SharedTag = 0x73687264
	// RefTag marks a heap string block whose lifetime is governed by an atomic reference
	// count stored at [handle+16]. @alloc writes it (and RC=1) for every tagStringRC request;
	// @str_retain increments it for an additional holder and @free decrements it, chaining
	// the block only when the count reaches zero. Static literals keep a zero-size header
	// and never carry this tag, so both operations treat them as no-ops.
	RefTag = 0x72637374
)

// The per-thread runtime state: one TLS slot points at this block and register R12 holds
// its start for the whole time that thread runs nf code. stateCells below gives the block's
// size and where each cell begins, and every cell is already zero when the block comes from
// the operating system.
//
// These cells used to sit in the static data segment, one copy for the whole program. A second
// thread would walk straight into the first thread's handler chain and pending throw:
// @throw_walk would restore rsp into someone else's stack and treat someone else's catch block
// as its own - that is a smashed stack, not a data race. With them here, reading one cell is
// `mov rax, [r12+n]`, one instruction, exactly as before.
const (
	StHTop         = 0  // head of the handler chain: only @throw_walk/@push_handler/@pop_handler touch it
	StThrowCode    = 8  // the code of the throw
	StThrowMsg     = 16 // the "message" (a text handle)
	StThrowAt      = 24 // the position text of the statement where the throw happened, set by the SetPos in user code
	StOutErr       = 32 // where this run of characters goes: 0 = stdout, 1 = stderr
	StTraceRows    = 40 // the run of "address of each item" captured on the spot
	StTraceRowsN   = 48 // how many items have been captured
	StTraceRowsCap = 56 // how many items that run can hold
	StTraceAt      = 64 // the position text of the innermost line
	StTraceRbp     = 72 // the frame position left by the throw step
	StTraceBusy    = 80 // the guard for the capture step: a second throw while growing that block must not nest a second time
	StStackFloor   = 88 // the stack floor compared at every frame entry (this thread's own)
	// Section 5's three slots sit after the stack floor: @thread_wait reads StThreadError from this block,
	// and it reads another thread's block, so that number must be a constant both sides recognise.
	StDefaultHandler = 96  // landing point of this thread's top default handler
	StReleasing      = 104 // re-entry guard for release_top (only this thread's copy)
	StThreadError    = 112 // how this thread ended: 0 normal, non-zero is that throw
	// StSelfEntry is this thread's position in its own table. @thread_begin writes it; the program's main thread slot
	// is never written, so it is 0. "end only this thread" needs exactly that difference: the @die_stack path
	// ends directly, without going through the handler chain, so there is no other way to know which thread it is on.
	StSelfEntry = 120
)

// stateCells is the block's cell list and its order is the block's order: each cell starts
// at the sum of the sizes before it rounded up to a multiple of 8, and so does the block's own
// size. The first sixteen are the st* constants above, matched cell by cell by
// TestStateBlockLayout; the rest used to live in the static data segment - the scratch cells
// groups keep values in across a call, plus the five big buffers - and each thread now has its
// own copy.
//
// The names do not change: code still asks for a cell by name (loadCell, storeCell, leaCell).
// A name in this table is reached inside the block; a name that is not comes from the static
// data segment as before.
var stateCells = []struct {
	name string
	size int64
}{
	{"hTop", 8},
	{"throwCode", 8},
	{"throwMsg", 8},
	{"throwAt", 8},
	{"outErr", 8},
	{"traceRows", 8},
	{"traceRowsN", 8},
	{"traceRowsCap", 8},
	{"traceAt", 8},
	{"traceRbp", 8},
	{"traceBusy", 8},
	{"stackFloor", 8},
	// Section 5's three slots. defaultHandler is this thread's top default handler landing point (the two threads have two addresses,
	// and the throw step's "was it caught" test must exclude its own); releasing is release_top's re-entry guard,
	// now per thread, so one thread releasing top-level held values does not make another skip its own;
	// threadError records how this thread ended, read by wait() in section 6.
	{"defaultHandler", 8},
	{"releasing", 8},
	{"threadError", 8},
	{"selfEntry", 8},

	// The blocks for file and directory enumeration (file.go, fileops.go). The five scratch
	// buffers are now heap blocks reached through these pointer cells; @buf_ensure grows them
	// on demand, so no caller can walk off a fixed end. findBuf stays inline: FindFirstFileW
	// writes one fixed-size WIN32_FIND_DATAW record and never needs more.
	{"wPath", 8},
	{"rdBuf", 8},
	{"rdPending", 8},
	{"aWide", 8},
	{"aBuf", 8},
	{"findBuf", 592},
	{"enumPat", 8},
	{"findH", 8},
	{"gSize", 8},
	{"gTime", 8},
	{"gRo", 8},
	{"cvBuf", 8},

	// The arrays and control blocks for the two decimal paths (float.go)
	{bufV, limbN * 8},
	{bufLo, limbN * 8},
	{bufHi, limbN * 8},
	{bufC, limbN * 8},
	{bufOut, 512},
	{ctlV, ctlSz},
	{ctlLo, ctlSz},
	{ctlHi, ctlSz},
	{ctlC, ctlSz},

	// The one random-number state (math.go)
	{"rndSeed", 8},

	// Timing origin and frequency (os.go). Both are per thread: the origin is inherently per-thread, and if the frequency stayed static,
	// a second thread would see "frequency already queried" and skip initialisation, reporting seconds since boot using its still-zero origin.
	{"perfStart", 8},
	{"perfFreq", 8},

	// The six regex slots (regex.go)
	{"rxProg", 8},
	{"rxProgCap", 8},
	{"rxLen", 8},
	{"rxEntry", 8},
	{"rxScr", 8},
	{"rxPar", 8},

	// The nine network slots (net.go)
	{"netHints", addrInfoSize},
	{"netRes", 8},
	{"netOne", 8},
	{"netMs", 8},
	{"netLen4", 8},
	{"netOpt", 8},
	{"netFd", 16},
	{"netTv", 8},
	{"netAddr", sockAddrSize},

	// The fourteen HTTP slots (http.go). The User-Agent, the seven method names and the error sentences are fixed at compile time and stay static.
	{"httpSess", 8},
	{"httpConn", 8},
	{"httpReq", 8},
	{"httpU", 8},
	{"httpHost", 2 * httpHostCap},
	{"httpPath", 2 * httpPathCap},
	{"httpDw", 8},
	{"httpGot", 8},
	{"httpStatus", 8},
	{"httpErr", 8},
	{"httpMax", 8},     // byte limit for the response body: written by @http_begin, read by @http_body
	{"httpMsg", 8},     // the sentence to throw for this layer's five codes: closing the handle clobbers registers, so park it here first
	{"httpDeflate", 8}, // whether the response is deflate-compressed: checked at the start of @http_body from Content-Encoding
	{"httpChunkBuf", httpChunk},

	// The three slots for spawning child processes (proc.go). The 128-slot handle table stays static: it records "which child processes are still held",
	// so both threads must see the same ledger, and section 4 puts a lock on it.
	{"procSI", 128},
	{"procPI", 32},
	{"procExit", 8},
	// process.run's synchronous form: one wide buffer for the working directory and one
	// reader control block per captured stream. The blocks belong to the calling thread and
	// are only read after its reader threads have been joined.
	{"procDir", 8},
	{"procOutCtl", ctlSize},
	{"procErrCtl", ctlSize},

	// The line buffer for printing: the pieces of one console.print are first joined here, and the whole line is handed out at that newline.
	// One print lock guards only that WriteFile, so two threads writing their own lines at once do not tear them apart.
	{"outBuf", outBufCap},
	{"outLen", 8},
	{"outDir", 8},

	// The borrow table: handles lent out in this frame, each with the source position of the
	// caller that borrowed it. The count is pushed at frame entry and reduced at frame exit by
	// the number of slots pushed, so cross-frame cleanup records settle automatically and handles
	// from other frames are never left in the table. The table itself is a heap block that grows
	// through @buf_ensure; the three cells here are the only things that stay in every thread's
	// state block.
	{"borrowTop", 8},
	{"borrowCap", 8},
	{"borrowTable", 8},
	// Emergency stack for the stack-exhausted path. It is allocated once per thread with
	// @state_init and is deliberately outside the heap's bookkeeping: at that point the
	// stack is against its guard page and no nested allocation is safe.
	{"emergStack", 8},
}

// dynamicStateBuffers names the state cells that hold a heap pointer rather than an inline
// buffer. leaCell resolves them to the pointer itself, which keeps every existing caller's
// `leaCell(reg, name)` shape unchanged while allowing the backing block to move.
var dynamicStateBuffers = map[string]bool{
	"wPath": true, "rdBuf": true, "aWide": true, "aBuf": true,
	"enumPat": true, "cvBuf": true, "borrowTable": true, "procDir": true,
}

// stateBlock holds the two numbers that list computes: where each cell begins and how large
// the whole block is.
var stateBlock = buildStateBlock()

func buildStateBlock() struct {
	at    map[string]int32
	bytes int64
} {
	var out struct {
		at    map[string]int32
		bytes int64
	}
	out.at = map[string]int32{}
	for _, c := range stateCells {
		if _, dup := out.at[c.name]; dup {
			panic("duplicate state-block name: " + c.name)
		}
		out.bytes += (8 - out.bytes%8) % 8
		out.at[c.name] = int32(out.bytes)
		out.bytes += c.size
	}
	out.bytes += (8 - out.bytes%8) % 8
	return out
}

// StateAt lets code outside this layer ask where a cell begins - today only the test that
// pins the list does. A name missing from the list gives 0, the same position as the first
// cell, so callers must pass names from this table.
func StateAt(name string) int32 { return stateBlock.at[name] }

// StateBytes is the block's size; the test pinning the round-up-to-8s rule uses it.
func StateBytes() int64 { return stateBlock.bytes }

// utf16z lays a pure-ASCII name out as wide characters with the terminating zero. Only
// names fixed at compile time do this, which saves a reverse WideCharToMultiByte call at
// runtime.
func utf16z(s string) []byte {
	out := make([]byte, 0, 2*(len(s)+1))
	for i := 0; i < len(s); i++ {
		out = append(out, s[i], 0)
	}
	return append(out, 0, 0)
}

// importSlot looks up the position in the import table of "which name in which module". -1
// when not found: none of these is something a user can write (all names are fixed on the Go
// side), and the backfill side names the slot number on the spot (internal/pe).
func importSlot(dll, name string) int {
	for i, imp := range imports {
		if imp.DLL == dll && imp.Name == name {
			return i
		}
	}
	return -1
}

func dataBytes() ([]byte, map[string]int) {
	at := map[string]int{}
	var out []byte
	put := func(name string, bs []byte) {
		// A runtime message is a text object: byte count, code-point count, an unused
		// reference slot and the payload. User string literals get an eight-byte zero
		// allocation header in front of that shape so @free reads size 0 and leaves them
		// alone. Runtime messages used to omit it: whether @free mistook one for a heap
		// block depended on whatever four bytes happened to sit before it in the static
		// image. Add the same header here, and keep at[name] pointing at the text object.
		if len(bs) >= strHead+1 {
			bytes := binary.LittleEndian.Uint64(bs[0:8])
			runes := binary.LittleEndian.Uint64(bs[8:16])
			if bytes == uint64(len(bs)-strHead) && runes <= bytes && binary.LittleEndian.Uint64(bs[16:24]) == 0 {
				out = append(out, make([]byte, 8)...)
			}
		}
		at[name] = len(out)
		out = append(out, bs...)
	}
	put("hstdout", make([]byte, 8))
	// The standard-error handle: used by console.print_error. The flag for where to write (0 stdout, 1 stderr)
	// is no longer here; it lives in each thread's own state block (see the stateCells list).
	put("hstderr", make([]byte, 8))
	put("heapCur", make([]byte, 8))
	put("heapEnd", make([]byte, 8))
	// heapFrom is the start of the first arena. @heap_report reports heapCur - heapFrom:
	// in a bump-only heap it is "total ever requested"; with reuse it becomes "peak requested" (returned blocks
	// go back on the list, not to the OS). Both are enough for tests - that quantity is exactly what is compared.
	put("heapFrom", make([]byte, 8))
	// Gate-1's exact live counters. They are program-wide (not per-thread state cells):
	// a block can be allocated on one thread and released on another, and @heap_report
	// reads them at exit from whichever thread gets there last. Both are touched only
	// while heapLock is held, so ordinary loads/stores are enough - no atomics needed.
	// liveBlocks = blocks handed out by @alloc that have not been linked back by @free.
	// liveBytes = the payload sizes recorded in those blocks' headers (the 8-byte header
	// itself is NOT included, matching the second heap column, which sums data sizes).
	// Splitting a reused block does not change either number: the used half is the one
	// allocation, the remainder goes straight back on the chain as a free block.
	put("liveBlocks", make([]byte, 8))
	put("liveBytes", make([]byte, 8))
	// The two independent lenses added on top of Gate-1. Neither is part of the heap's
	// ownership accounting: both are reported in their own columns at the end of the
	// heap line, so the four original columns keep their meaning and order.
	// scratchBlocks/scratchBytes count the VirtualAlloc blocks owned by @buf_ensure and
	// released through @buf_release. They are program-wide but touched from any thread,
	// and the growth path must not take heapLock, so every change is an atomic xadd.
	// Bytes are the full VirtualAlloc request ("capacity header + data"), not just data.
	// oversizeBlocks/oversizeBytes count @alloc blocks whose total size (header included)
	// exceeds freeMaxTotal. They follow liveBlocks/liveBytes' lock discipline: charged under
	// heapLock in @alloc, cancelled under the same lock in @free. The block itself is parked
	// on bigFree rather than freeHeads, so the counters still describe blocks handed out.
	put("scratchBlocks", make([]byte, 8))
	put("scratchBytes", make([]byte, 8))
	put("oversizeBlocks", make([]byte, 8))
	put("oversizeBytes", make([]byte, 8))
	// The 73 bin heads of the free list (freeClasses). Two ranges: total size (including the 8-byte header) <= 512
	// is binned by 8 bytes, 63 bins, **only one size per bin**; above that, 1024...512 KiB in ten power-of-two bins,
	// bin k holds blocks falling in (8<<k, 8<<(k+1)]. The low range is binned exactly because in power-of-two bins a pair of sizes differing by only
	// 8 bytes would take each other's place (and the remainder cannot hold a new header, so it cannot be split).
	put("freeHeads", make([]byte, 8*freeClasses))
	// The TLS slot number: the number obtained by TlsAlloc at startup is stored here; one per program is enough (the slot number is
	// issued by the OS, not one per thread). The start of each thread's state block is held in R12,
	// and the position of every cell in the block is written in the st* constants above.
	put("tlsIdx", make([]byte, 8))
	put("heapLock", make([]byte, 8))
	put("printLock", make([]byte, 8))
	// The dozen or so intermediate-code functions for json share nine static slots (cursor, error, cycle-detection chain). They can now
	// be called by two threads at once, so a reentrant lock serialises them: the lock itself is not reentrant; re-entry is tracked by the owner+depth
	// pair in those two cells, so recursive calls from the same thread do not stop, while other threads cannot enter.
	put("jsonLock", make([]byte, 8))
	put("jsonOwner", make([]byte, 8))
	put("jsonDepth", make([]byte, 8))
	put("wsaOnce", make([]byte, 8))
	// The three call-chain positions: address of the first byte of user code, the table slot, and the number of entries.
	// All are written by user code itself at startup (traceInit in internal/codegen/emit.go);
	// in a program with no user function calls all three are 0, and @trace_build captures nothing when it sees 0.
	// The cells for the throw path and call-chain capture are no longer in the static section: that batch was the "second thread sees
	// the first thread's" one (see the stateCells list and section 002 1.7.4, third sentence).
	put("codeBase", make([]byte, 8))
	put("traceBase", make([]byte, 8))
	put("traceCount", make([]byte, 8))
	// Two positions for the debug path, only written on runs with debug info:
	// dbgHost is "the position of the slot holding the host callback address" (that slot is in the user data section and the emitter puts its
	// address there at startup; the host only recognises the user data section, so the pointer is still written in that slot);
	// codeEnd is the first byte after user code - the whole runtime blob starts there; in the frame chain outward from a throw,
	// the first return address below it is the frame in user code.
	// defaultHandler moved into the state-block list from section 5: the two threads have two landing addresses,
	// so the "was this throw caught" test excludes the one attached to its own thread.
	put("dbgHost", make([]byte, 8))
	put("codeEnd", make([]byte, 8))
	// threadCount is the number of live threads in this program: @state_init adds one per prepared state block, @thread_exit
	// subtracts one per ending thread. It stays static because it is meant to be cross-thread (section 5's "only the last thread calls the tail"
	// reads it), and both add and subtract go through the atomic path.
	put("threadCount", make([]byte, 8))
	// cmdW is a slot for "run directly in memory": the host places this program's arguments as
	// wide characters here, and @args sees content and does not ask GetCommandLineW - otherwise it would get
	// the compiler's command line, which carries `run file.nf`.
	put("cmdW", make([]byte, 8))
	put("sTrue", []byte("true"))
	put("sFalse", []byte("false"))
	put("sSpace", []byte(" "))
	put("sNL", []byte("\n"))
	put("sErrHead", []byte(errHeadText))
	put("sErrMid", []byte(errMidText))
	// The position segment is only printed when @throw_at has placed a position: "(at rpn.nf 6:16)".
	put("sAtHead", []byte(atHeadText))
	put("sAtTail", []byte(atTailText))
	// the four spaces before each call-chain line: the "error occurred..." sentence starts at column zero, and the chain is indented line by line below it.
	put("sTraceIndent", []byte("    "))
	// A self-check only tests use: a program with the NEF_HEAP environment variable prints one line "heap <byte count>" before exit,
	// reporting the total requested from the heap (see @heap_report). There is no language-level function for it and the program's output is not examined -
	// it only prints when the variable is set; otherwise @heap_report produces no output.
	put("envHeap", utf16z("NEF_HEAP"))
	put("sHeapHead", []byte("heap "))
	// Active handle counters maintained atomically across open/close paths for NEF_LEAK_REPORT=1.
	put("activeFileReaders", make([]byte, 8))
	put("activeSockets", make([]byte, 8))
	put("activeProcs", make([]byte, 8))
	put("activeThreads", make([]byte, 8))
	put("activeHttpStreams", make([]byte, 8))
	put("envLeak", utf16z("NEF_LEAK_REPORT"))
	put("envLeakSample", utf16z("NEF_LEAK_SAMPLE"))
	put("sLeakHead", []byte("leak live_blocks="))
	put("sLeakPreHead", []byte("leak_pre live_blocks="))
	put("sLeakLiveBytes", []byte(" live_bytes="))
	put("sLeakOverBlocks", []byte(" oversize_blocks="))
	put("sLeakOverBytes", []byte(" oversize_bytes="))
	put("sLeakFileReaders", []byte(" file_readers="))
	put("sLeakSockets", []byte(" sockets="))
	put("sLeakProcs", []byte(" procs="))
	put("sLeakThreads", []byte(" threads="))
	put("sLeakHttpStreams", []byte(" http_streams="))
	put("sLeakOSHandles", []byte(" os_handles="))
	put("sLeakChannels", []byte(" channels="))
	// sOOM uses a different shape: @throw receives a message that is a string object (byte count + code-point count
	// + RC slot + UTF-8), not raw bytes, so this one must carry the header itself.
	// The entries above all call @write directly with lengths hardcoded in the instructions, which is why raw bytes fit.
	put("sOOM", strObject("cannot get memory from the operating system"))
	// The stack-exhausted sentence (code 10093): only the comparison at each frame entry reaches here.
	put("sStack", strObject("call nesting too deep, stack exhausted"))
	// @list_at itself must throw 10031, so this sentence must also be a string object - whoever writes runtime routines should not
	// have to learn how the lowering layer prepares messages first.
	put("sIndex", strObject("index out of bounds"))
	// the number passed to bytes.allocate is negative (code 10030, the container section's default error code)
	put("sBytesSize", strObject("the number of bytes requested by bytes.allocate cannot be negative"))
	put("sNoKey", strObject("key not found"))
	put("sNotNum", strObject("text does not parse as a number"))
	put("sRange", strObject("value out of range for int"))
	put("sNullRef", strObject("accessing a member or calling a method on an empty handle"))
	put("sNoFile", strObject("cannot read this file"))
	// Code 10042 (cannot write) and the "cannot delete" branch of 10041 each have their own wording; numbers follow the existing numbering, wording is written for the scene
	put("sNoWrite", strObject("cannot write to this file"))
	put("sNoRemove", strObject("cannot delete this file"))
	put("sNotUTF8", strObject("file is not valid UTF-8"))
	// The two borrow-table ones (10097 and 10098): a lent block is being reclaimed, and the borrow table is full.
	put("sBorrowed", strObject("the block to reclaim is currently borrowed"))
	put("sBorrowFull", strObject("too many outstanding borrows"))
	// The one for writing into a Json tree: array and object used the wrong way (code 10114)
	put("sJsonShape", strObject("invalid operation on JSON value: expected object or array"))
	// Compression streams: bad wrapper, bad Huffman data, or a checksum mismatch (code 10119).
	put("sBadCompress", strObject("invalid or corrupted compressed data"))
	// The seven things M2b has to say: code 10045 has one sentence, code 10043 has two - hitting a directory while asking for an attribute, and failing to open a directory.
	put("sNoAttrs", strObject("cannot get file attributes"))
	put("sIsDir", strObject("that is a directory, not a file"))
	put("sNoDir", strObject("cannot open this directory"))
	put("sBadPath", strObject("this path is not usable on this machine"))
	put("sTooDeep", strObject("directory nesting is deeper than 64 levels"))
	// The four directory ones: create and change-directory each have their own code; deleting a non-empty directory stays at 10041 with only the sentence changed.
	put("sMkDir", strObject("cannot create this directory"))
	put("sNoRename", strObject("cannot rename this file"))
	put("sNoRmDir", strObject("cannot delete this directory"))
	// math.power: a negative exponent throws code 10012 (the number is fixed); this sentence belongs to that path alone
	put("sNegExp", strObject("the exponent cannot be negative"))
	// The runtime itself also throws 10021 (overflow in math.absolute_value and math.power); this sentence uses the same wording as the lowering table
	put("sOverflow", strObject("integer overflow"))
	// math.random: the state slot is now in each thread's own state block (stateCells list,
	// 0 means this thread has not taken a seed yet) plus the empty-range sentence (code 10020)
	put("sEmptyRange", strObject("the random range is empty: no value can be drawn when start == end"))
	// fHalf is the eight bytes of 0.5: @f_round implements .5 rounding toward positive by "add it, then floor"
	put("fHalf", []byte{0, 0, 0, 0, 0, 0, 0xE0, 0x3F})
	// base64: the two tables and the sentence "text cannot be read as base64" (code 10014).
	put("sNotB64", strObject("text does not parse as base64"))
	base64Data(put)
	fileData(put)
	osData(put)
	regexData(put)
	winsockData(put)
	netData(put)
	httpData(put)
	httpStreamData(put)
	fileReaderData(put)
	inflateData(put)
	deflateData(put)
	procData(put)
	threadData(put)
	channelData(put)
	// Blocks too large for the biggest bin. They cannot join freeHeads (the class ceiling
	// stops at 512 KiB), so they live on their own single list, first fit. Without this
	// list every large allocation grew the arena forever: a loop reading a 1 MB file
	// leaked 1 MB per round. The cell is last so earlier offsets do not move.
	put("bigFree", make([]byte, 8))
	return out, at
}

// strObject lays out a string in the text-object shape: byte count, code point count,
// the (unused, zero) RC slot, then the UTF-8 bytes. Runtime static messages are never
// returned to the heap, so their RC slot stays zero.
func strObject(s string) []byte {
	var hdr [strHead]byte
	binary.LittleEndian.PutUint64(hdr[0:], uint64(len(s)))
	binary.LittleEndian.PutUint64(hdr[8:], uint64(utf8.RuneCountInString(s)))
	return append(hdr[:], s...)
}

func partsOf(order []namedStart, refs []Ref) []Part {
	parts := make([]Part, len(order))
	for i, o := range order {
		parts[i] = Part{Name: o.name, Off: o.off}
	}
	for _, r := range refs {
		i := 0
		for j, o := range order {
			if o.off <= r.At {
				i = j
			}
		}
		parts[i].Refs = append(parts[i].Refs, r)
	}
	return parts
}

// ---- small wrappers for the assembler ----

type rt struct {
	a     *x64.Asm
	refs  []Ref
	order []namedStart
	next  x64.Label
	lbl   map[string]x64.Label
}

type namedStart struct {
	name string
	off  int
}

func newRt() *rt { return &rt{a: x64.New(), next: 1, lbl: map[string]x64.Label{}} }

// routine first claims a label for this routine and marks it at the start, then assembles,
// so the routines that come later can call it directly.
func (b *rt) routine(name string, build func(*rt)) {
	l := b.next
	b.next++
	b.lbl[name] = l
	b.a.Mark(l)
	b.order = append(b.order, namedStart{name: name, off: b.a.PC()})
	build(b)
}

// call invokes another routine, and only one already finished (@write comes first).
func (b *rt) call(name string) {
	b.a.Call(b.lbl[name])
	b.refs = append(b.refs, Ref{At: b.a.PC() - 4, Kind: RefRoutine, Name: name})
}

// leaRoutine loads the RIP-relative address of another runtime routine into reg,
// recording a RefRoutine fixup so the linker can relocate or prune routines independently.
func (b *rt) leaRoutine(reg int, name string) {
	b.a.LeaLabel(reg, b.lbl[name])
	b.refs = append(b.refs, Ref{At: b.a.PC() - 4, Kind: RefRoutine, Name: name})
}

// label asks for a temporary label inside one function; it shares the counter with routine
// labels, so they cannot collide.
func (b *rt) label() x64.Label {
	l := b.next
	b.next++
	return l
}

func (b *rt) finish() ([]byte, []Ref) {
	code, err := b.a.Finish()
	if err != nil {
		panic("failed to emit runtime routine: " + err.Error())
	}
	return code, b.refs
}

// The next three look up a slot by name: if the name is in the stateCells list it is a cell in this thread's state block,
// otherwise it is a cell in the static data section (the latter records fixups in b.refs; At is an offset into the whole Code).

func (b *rt) loadCell(reg int, name string) {
	if off, ok := stateBlock.at[name]; ok {
		b.a.MovLoad(reg, x64.R12, off)
		return
	}
	at := b.a.MovLoadRIP(reg)
	b.refs = append(b.refs, Ref{At: at, Kind: RefData, Name: name})
}

func (b *rt) storeCell(reg int, name string) {
	if off, ok := stateBlock.at[name]; ok {
		b.a.MovStore(x64.R12, off, reg)
		return
	}
	at := b.a.MovStoreRIP(reg)
	b.refs = append(b.refs, Ref{At: at, Kind: RefData, Name: name})
}

func (b *rt) leaCell(reg int, name string) {
	if off, ok := stateBlock.at[name]; ok {
		if dynamicStateBuffers[name] {
			// The cell is a pointer to a movable heap block. Callers want the block, not the cell.
			b.a.MovLoad(reg, x64.R12, off)
			return
		}
		b.a.LeaMem(reg, x64.R12, off)
		return
	}
	at := b.a.LeaRIP(reg)
	b.refs = append(b.refs, Ref{At: at, Kind: RefData, Name: name})
}

// loadPtrCell loads a pointer out of a cell that may live in the state block (where leaCell
// already reads through it) or in the static segment (where the cell itself must be loaded).
func (b *rt) loadPtrCell(reg int, name string) {
	if _, ok := stateBlock.at[name]; ok && dynamicStateBuffers[name] {
		b.leaCell(reg, name)
		return
	}
	b.leaCell(reg, name)
	b.a.MovLoad(reg, reg, 0)
}

// storageCell is the address of the cell itself. Growth helpers take that address so they
// can replace a pointer without the caller knowing whether the cell lives in the state block
// or in the static segment.
func (b *rt) storageCell(reg int, name string) {
	if off, ok := stateBlock.at[name]; ok {
		b.a.LeaMem(reg, x64.R12, off)
		return
	}
	b.leaCell(reg, name)
}

// loadState, storeState and leaState reach the twelve small cells with their st* number.
// The difference from the three helpers above is that the number is already fixed at compile
// time, with no name to look up - which is also what the emit step uses (the stack check at
// the top of every frame, and the position cell user code fills), since it has no copy of the
// runtime's name table.
func (b *rt) loadState(reg int, off int32) { b.a.MovLoad(reg, x64.R12, off) }

func (b *rt) storeState(reg int, off int32) { b.a.MovStore(x64.R12, off, reg) }

func (b *rt) leaState(reg int, off int32) { b.a.LeaMem(reg, x64.R12, off) }

// put/get are the n-th local of this frame (8 bytes each). A routine keeps a value across a
// call through them: only caller-saved registers are used, so after a call the registers are
// assumed dead.
func (b *rt) put(n, reg int) { b.a.MovStore(x64.RBP, int32(-8*(n+1)), reg) }
func (b *rt) get(reg, n int) { b.a.MovLoad(reg, x64.RBP, int32(-8*(n+1))) }

// throwWith throws on the spot: the code and the message object are handed to @throw. No
// position comes from here - a runtime routine cannot say which source line it is on, and the
// catch block reads the last position user code put into that cell of its state block.
func (b *rt) throwWith(code int64, msgName string) {
	b.a.MovImm(x64.RCX, code)
	b.leaCell(x64.RDX, msgName)
	b.call("@throw")
}

// impCall is "take kernel32's address from the import table and call it"; calling a
// system function is just an ordinary call.
func (b *rt) impCall(name string) { b.impCallFrom(kernel32, name) }

// impCallFrom is the same path but names the module to ask - which is how winsock's two
// DLLs get into the product.
func (b *rt) impCallFrom(dll, name string) {
	at := b.a.MovLoadRIP(x64.RAX)
	b.refs = append(b.refs, Ref{At: at, Kind: RefIAT, Name: name, Off: importSlot(dll, name)})
	b.a.CallReg(x64.RAX)
}

// srwTake and srwGive acquire and release that exclusive lock. Both are system calls and
// wipe the caller-saved registers, so anything a call site must keep has to sit in a frame slot.
//
// This is the non-reentrant lock: a thread holding it and asking again stops there. That is a
// rule, not a shortcut - the path holding the heap lock must not reach for a lock again, which
// is why the out-of-memory branch of @alloc releases before @throw_walk (that walk runs
// @pop_handler, and this returns memory through @free). A stop of this kind shows up in a test
// on the spot instead of being quietly absorbed by a reentrant lock.
func (b *rt) srwTake(name string) {
	b.srwAround("AcquireSRWLockExclusive", name)
}

func (b *rt) srwGive(name string) {
	b.srwAround("ReleaseSRWLockExclusive", name)
}

// srwAround is the shared part of taking and giving: park rdx, r10 and r11 in r13, r14 and
// r15, call the system routine, then read them back. Neither @alloc nor @free touches these
// three, so a caller may legitimately hold a value in them; the two system calls wipe the
// caller-saved group, and without this shield they erase what the caller was carrying. Measured:
// after returning two text blocks the handle that had been sitting in r10 was gone and the
// process ended under the operating system. r13, r14 and r15 belong to the callee-saved group,
// which neither the runtime nor the emit step touches - and the system keeps them either.
func (b *rt) srwAround(api, name string) {
	a := b.a
	a.Mov(x64.R13, x64.RDX)
	a.Mov(x64.R14, x64.R10)
	a.Mov(x64.R15, x64.R11)
	b.leaCell(x64.RCX, name)
	b.impCall(api)
	a.Mov(x64.RDX, x64.R13)
	a.Mov(x64.R10, x64.R14)
	a.Mov(x64.R11, x64.R15)
}

func (b *rt) prologue() {
	b.a.Push(x64.RBP)
	b.a.Mov(x64.RBP, x64.RSP)
	b.a.AddImm(x64.RSP, -frameSize)
}

func (b *rt) epilogue() {
	b.a.AddImm(x64.RSP, frameSize)
	b.a.Pop(x64.RBP)
	b.a.Ret()
}

// ---- routines ----

// @write (rcx = byte address, rdx = count): appends this piece to this thread's line
// buffer.
//
// One `console.print(a, b)` expands into several calls - one per piece, one for the space, one
// for the newline. Everything lands in the buffer and the whole line leaves on one WriteFile
// when the newline arrives, so two threads each write their own line at the same moment and no
// line is split in half - the ruling in 002 section 1.7.2, eleventh item. A line longer than
// the whole buffer flushes first and then accumulates again: the characters on the screen are
// identical, that one line just leaves in several pieces.
//
// Three steps come first: an empty piece returns at once; if the destination stream changed
// while the buffer still holds text, that text goes out first (so a print_error inside one
// sentence still lands where it did before); and a piece larger than the whole buffer does not
// enter it - it takes one WriteFile of its own.
func write(b *rt) {
	a := b.a
	b.prologue()
	a.MovStore(x64.RBP, -8, x64.RCX)
	a.MovStore(x64.RBP, -16, x64.RDX)
	ret := b.label()
	a.Test(x64.RDX, x64.RDX)
	a.Jcc(x64.E, ret)

	b.loadCell(x64.RAX, "outLen")
	b.loadCell(x64.RCX, "outErr")
	b.loadCell(x64.RDX, "outDir")
	sameWay := b.label()
	a.Cmp(x64.RCX, x64.RDX)
	a.Jcc(x64.E, sameWay)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, sameWay)
	b.call("@out_flush")
	b.loadCell(x64.RAX, "outLen")
	b.loadCell(x64.RCX, "outErr")
	a.Mark(sameWay)

	a.MovLoad(x64.RDX, x64.RBP, -16)
	b.loadCell(x64.RAX, "outLen")
	a.Mov(x64.R11, x64.RAX) // length of the old segment: the attach point is just past it
	oversize := b.label()
	a.CmpImm(x64.RDX, outBufCap)
	a.Jcc(x64.A, oversize)
	a.Add(x64.RAX, x64.RDX)
	a.CmpImm(x64.RAX, outBufCap)
	room := b.label()
	a.Jcc(x64.BE, room)
	b.call("@out_flush")
	a.Xor(x64.R11, x64.R11) // after handing over, the buffer is empty
	a.MovLoad(x64.RDX, x64.RBP, -16)
	b.loadCell(x64.RCX, "outErr") // that routine consumes rcx to pass its argument: reload the destination
	a.Mark(room)

	// Attach: move bytes across while also watching for that newline.
	a.MovLoad(x64.RSI, x64.RBP, -8)
	b.leaCell(x64.RDI, "outBuf")
	a.Add(x64.RDI, x64.R11)
	a.Xor(x64.R8, x64.R8)
	fill := b.label()
	filled := b.label()
	a.Mark(fill)
	a.Cmp(x64.R8, x64.RDX)
	a.Jcc(x64.AE, filled)
	a.MovZX8(x64.R10, x64.RSI, 0)
	a.MovStore8(x64.RDI, 0, x64.R10)
	a.AddImm(x64.RSI, 1)
	a.AddImm(x64.RDI, 1)
	a.AddImm(x64.R8, 1)
	a.Jmp(fill)
	a.Mark(filled)

	a.Add(x64.R11, x64.RDX)
	b.storeCell(x64.R11, "outLen")
	b.storeCell(x64.RCX, "outDir")
	a.MovZX8(x64.R10, x64.RSI, -1) // last byte of this piece
	a.CmpImm(x64.R10, 0x0A)
	kept := b.label()
	a.Jcc(x64.NE, kept)
	b.call("@out_flush") // end of line: the whole line goes out at once
	a.Mark(kept)
	a.Jmp(ret)

	a.Mark(oversize)
	b.call("@out_flush")
	a.MovLoad(x64.RCX, x64.RBP, -8)
	a.MovLoad(x64.RDX, x64.RBP, -16)
	b.call("@write_now")
	a.Mark(ret)
	b.epilogue()
}

// @out_flush(): hands over whatever this thread's buffer holds; with nothing in it, it does
// nothing. Before writing it puts the destination recorded in the buffer back into outErr,
// because the routine that actually writes picks its handle from there, and it wipes the length
// afterwards. That one write holds the print lock (inside @write_now), so this line is whole in
// everyone else's eyes too.
func outFlush(b *rt) {
	a := b.a
	b.prologue()
	b.loadCell(x64.RAX, "outLen")
	none := b.label()
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, none)
	b.loadCell(x64.RCX, "outDir")
	b.storeCell(x64.RCX, "outErr")
	b.leaCell(x64.RCX, "outBuf")
	b.loadCell(x64.RDX, "outLen")
	b.call("@write_now")
	a.Xor(x64.RAX, x64.RAX)
	b.storeCell(x64.RAX, "outLen")
	a.Mark(none)
	b.epilogue()
}

func writeNow(b *rt) {
	a := b.a
	b.prologue()
	a.MovStore(x64.RBP, -8, x64.RCX)
	a.MovStore(x64.RBP, -16, x64.RDX)
	b.srwTake("printLock")
	errWay := b.label()
	joined := b.label()
	b.loadState(x64.RAX, StOutErr)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.NE, errWay)

	b.loadCell(x64.RAX, "hstdout")
	have := b.label()
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.NE, have)
	a.MovImm(x64.RCX, -11) // STD_OUTPUT_HANDLE
	b.impCall("GetStdHandle")
	b.storeCell(x64.RAX, "hstdout")
	a.Mark(have)
	b.loadCell(x64.RAX, "hstdout")
	a.Jmp(joined)

	a.Mark(errWay)
	b.loadCell(x64.RAX, "hstderr")
	haveErr := b.label()
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.NE, haveErr)
	a.MovImm(x64.RCX, -12) // STD_ERROR_HANDLE
	b.impCall("GetStdHandle")
	b.storeCell(x64.RAX, "hstderr")
	a.Mark(haveErr)
	b.loadCell(x64.RAX, "hstderr")

	a.Mark(joined)
	a.Mov(x64.RCX, x64.RAX)
	a.MovLoad(x64.RDX, x64.RBP, -8)
	a.MovLoad(x64.R8, x64.RBP, -16)
	a.Xor(x64.R9, x64.R9)
	a.Xor(x64.RAX, x64.RAX)
	a.MovStore(x64.RBP, arg5, x64.RAX)
	b.impCall("WriteFile")
	b.srwGive("printLock")
	b.epilogue()
}

// @out_err (rcx = 0 or 1): puts "which stream the next piece goes to" into a data-section
// position. The printing path sets it before every piece (`console.print` sets 0,
// `console.print_error` sets 1), so a print nested inside an argument cannot carry the outer
// sentence's destination away, and a throw halfway leaves no direction unre-set.
func outErr(b *rt) {
	b.prologue()
	b.storeState(x64.RCX, StOutErr)
	b.epilogue()
}

// @put_int (rcx = int64): writes decimal to stdout.
func putInt(b *rt) {
	a := b.a
	b.prologue()
	a.MovStore(x64.RBP, -8, x64.RCX)
	intChars(b)
	b.call("@write")
	b.epilogue()
}

// intChars writes the int64 at [rbp-8] as decimal: divide by ten collecting remainders,
// write backwards from the end of a frame buffer, and prefix a minus for negatives. It ends
// with rcx = start and rdx = byte count set up - @put_int writes them to stdout and @int_str
// wraps them into text, so the characters on the two paths are guaranteed identical. Negating
// the minimum value yields itself, so the value is divided as an unsigned digit count here,
// never touching the signed-division boundary.
func intChars(b *rt) {
	a := b.a
	a.Xor(x64.R9, x64.R9)
	a.MovLoad(x64.RAX, x64.RBP, -8)
	pos := b.label()
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.NS, pos)
	a.MovImm(x64.R9, 1)
	a.Neg(x64.RAX)
	a.Mark(pos)

	a.LeaMem(x64.RDI, x64.RBP, digits)
	a.MovImm(x64.R11, 10)
	loop := b.label()
	a.Mark(loop)
	a.Xor(x64.RDX, x64.RDX)
	a.Div1(x64.R11)
	a.AddImm(x64.RDX, '0')
	a.AddImm(x64.RDI, -1)
	a.MovStore8(x64.RDI, 0, x64.RDX)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.NE, loop)

	neg := b.label()
	a.Test(x64.R9, x64.R9)
	a.Jcc(x64.E, neg)
	a.AddImm(x64.RDI, -1)
	a.MovImm(x64.RAX, '-')
	a.MovStore8(x64.RDI, 0, x64.RAX)
	a.Mark(neg)

	a.Mov(x64.RCX, x64.RDI)
	a.LeaMem(x64.RDX, x64.RBP, digits)
	a.Sub(x64.RDX, x64.RDI)
}

// @put_str (rcx = text object): the shape is "byte count 8 + code point count 8 + UTF-8
// bytes". An empty handle is not checked here: @throw prints its message through this
// very routine, so the two would call each other in a circle. The null test is emitted by
// lowering before that use (code 10092 is exactly the check at the moment of
// dereferencing).
func putStr(b *rt) {
	a := b.a
	b.prologue()
	a.MovLoad(x64.RDX, x64.RCX, 0)
	a.AddImm(x64.RCX, strHead)
	b.call("@write")
	b.epilogue()
}

// @put_char (rcx = code point): encodes a UTF-8 run on the spot, splitting into four bands
// at the one- to four-byte thresholds.
func putChar(b *rt) {
	a := b.a
	b.prologue()
	a.MovStore(x64.RBP, -8, x64.RCX)
	a.MovLoad(x64.RAX, x64.RBP, -8)
	l1, l2, l3 := b.label(), b.label(), b.label()
	a.CmpImm(x64.RAX, 0x80)
	a.Jcc(x64.B, l1)
	a.CmpImm(x64.RAX, 0x800)
	a.Jcc(x64.B, l2)
	a.CmpImm(x64.RAX, 0x10000)
	a.Jcc(x64.B, l3)
	b.utf8(4)
	emit := b.label()
	a.Jmp(emit)
	a.Mark(l1)
	b.utf8(1)
	a.Jmp(emit)
	a.Mark(l2)
	b.utf8(2)
	a.Jmp(emit)
	a.Mark(l3)
	b.utf8(3)
	a.Mark(emit)
	b.call("@write")
	b.epilogue()
}

// utf8 encodes the code point at [rbp-8] into n bytes in the buffer and sets rcx/rdx as
// @write's arguments. The lead byte's prefix is n ones followed by a zero, i.e. 0xC0/0xE0/0xF0;
// the one-byte form has no prefix.
func (b *rt) utf8(n int) {
	a := b.a
	lead := []int64{0x00, 0xC0, 0xE0, 0xF0}[n-1]
	for j := 0; j < n; j++ {
		shift := uint64(6 * (n - 1 - j))
		a.MovLoad(x64.RDX, x64.RBP, -8)
		if shift > 0 {
			a.ShrImm(x64.RDX, byte(shift))
		}
		if j > 0 {
			a.AndImm(x64.RDX, 0x3F)
			a.OrImm(x64.RDX, 0x80)
		} else if lead != 0 {
			a.OrImm(x64.RDX, int32(lead))
		}
		a.MovStore8(x64.RBP, int32(utf8Buf+j), x64.RDX)
	}
	a.LeaMem(x64.RCX, x64.RBP, utf8Buf)
	a.MovImm(x64.RDX, int64(n))
}

// @put_bool (rcx = 0|1): writes the two literals true or false.
func putBool(b *rt) {
	a := b.a
	b.prologue()
	isFalse := b.label()
	a.Test(x64.RCX, x64.RCX)
	a.Jcc(x64.E, isFalse)
	b.leaCell(x64.RCX, "sTrue")
	a.MovImm(x64.RDX, 4)
	done := b.label()
	a.Jmp(done)
	a.Mark(isFalse)
	b.leaCell(x64.RCX, "sFalse")
	a.MovImm(x64.RDX, 5)
	a.Mark(done)
	b.call("@write")
	b.epilogue()
}

func putSpace(b *rt) {
	a := b.a
	b.prologue()
	b.leaCell(x64.RCX, "sSpace")
	a.MovImm(x64.RDX, 1)
	b.call("@write")
	b.epilogue()
}

func putNL(b *rt) {
	a := b.a
	b.prologue()
	b.leaCell(x64.RCX, "sNL")
	a.MovImm(x64.RDX, 1)
	b.call("@write")
	b.epilogue()
}

// @exit (rcx = exit code) hands it straight to ExitProcess: values already built have been
// released by the caller at the semantic level before arriving here. @heap_report():
// only when the NEF_HEAP environment variable is set does it print one line
// "heap <bump> <on-chain payload> <live blocks> <live payload> <scratch blocks> <scratch bytes> <oversize blocks> <oversize bytes>\n";
// otherwise it does nothing. The first two columns are kept in their original order and meaning, so existing readers
// that only look at the first number still work. The next two come from Gate-1's exact
// counters and are the zero-leak gate: after every block has been returned they are 0/0.
// The last four are the two independent lenses: scratch buffers (atomic, no heapLock) and
// oversized blocks that never enter freeHeads (updated under heapLock, like live). They are
// appended only, so a reader that stops at four columns still sees the original shape.
// What is reported in the first column is heapCur - heapFrom: the total ever asked from
// the heap. Returning a block to the free list does not return it to the operating system, so
// after reuse is wired up this figure reads "what the peak needed", which is exactly what the
// tests compare: over the same ten thousand rounds, the loop that returns each block
// immediately should stay near the first block, while the one that keeps everything grows
// several new blocks. Asking "is this variable set" needs no value: pass an empty buffer of
// length 0 and the return is "how many wide characters it would need" (positive if set, 0 if
// not). The name is laid out as wide characters at compile time (see envHeap).
func heapReport(b *rt) {
	a := b.a
	b.prologue()
	// Ensure heap reports always write to stdout even after an uncaught throw wrote to stderr.
	a.Xor(x64.RAX, x64.RAX)
	b.storeState(x64.RAX, StOutErr)
	b.leaCell(x64.RCX, "envHeap")
	a.Xor(x64.RDX, x64.RDX)
	a.Xor(x64.R8, x64.R8)
	b.impCall("GetEnvironmentVariableW")
	off := b.label()
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, off)
	b.leaCell(x64.RCX, "sHeapHead")
	a.MovImm(x64.RDX, int64(len("heap ")))
	b.call("@write")
	b.loadCell(x64.RCX, "heapCur")
	b.loadCell(x64.RDX, "heapFrom")
	a.Sub(x64.RCX, x64.RDX)
	b.call("@put_int")
	// The second number: **bytes still on the free list right now** (walk all 73 bin heads and sum each linked block's data size).
	// Reason for adding it: the first number is "cumulative bytes requested from the heap", and returning a block to the list does not reduce it - so a change such as splitting bins
	// necessarily makes it grow (we no longer use a 40-byte block for a 48-byte request), yet what it saves is exactly the "live footprint"
	// (= cumulative minus on-list). The earlier waste-reducing change showed up precisely in this indistinguishable value.
	b.call("@put_space")
	a.MovImm(x64.RAX, 0)
	a.MovStore(x64.RBP, -8, x64.RAX)  // which bin
	a.MovStore(x64.RBP, -16, x64.RAX) // cumulative on the list
	// All loop state lives in slots: the path in the middle calls @put_int, and registers do not survive the first call
	aX := b.label()
	aNext := b.label()
	iDone := b.label()
	aXDone := b.label()
	a.Mark(aX)
	a.MovLoad(x64.RCX, x64.RBP, -8)
	a.CmpImm(x64.RCX, freeClasses)
	a.Jcc(x64.AE, iDone)
	b.leaCell(x64.RDI, "freeHeads")
	a.MovLoad(x64.RAX, x64.RBP, -8)
	a.ShlImm(x64.RAX, 3)
	a.Add(x64.RDI, x64.RAX)
	a.MovLoad(x64.RAX, x64.RDI, 0)
	a.MovStore(x64.RBP, -24, x64.RAX) // this bin's list, walked from the bin head
	a.Mark(aNext)
	a.MovLoad(x64.RAX, x64.RBP, -24)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, aXDone)
	a.MovZX32(x64.RDX, x64.RAX, -4) // this block's data size
	a.MovLoad(x64.RCX, x64.RBP, -16)
	a.Add(x64.RCX, x64.RDX)
	a.MovStore(x64.RBP, -16, x64.RCX)
	a.MovLoad(x64.RAX, x64.RAX, 0) // next cell (written in the first eight bytes of the data area)
	a.MovStore(x64.RBP, -24, x64.RAX)
	a.Jmp(aNext)
	a.Mark(aXDone)
	a.MovLoad(x64.RAX, x64.RBP, -8)
	a.AddImm(x64.RAX, 1)
	a.MovStore(x64.RBP, -8, x64.RAX)
	a.Jmp(aX)
	a.Mark(iDone)
	a.MovLoad(x64.RCX, x64.RBP, -16)
	b.call("@put_int")
	// The two exact Gate-1 columns. Both counters are global and were updated under heapLock;
	// @heap_report reads them after all user code has finished, so no lock is needed here.
	b.call("@put_space")
	b.loadCell(x64.RCX, "liveBlocks")
	b.call("@put_int")
	b.call("@put_space")
	b.loadCell(x64.RCX, "liveBytes")
	b.call("@put_int")
	// The two independent lenses, appended at the end only. scratch counters are atomic and
	// may change on any thread; @heap_report runs after user code, at the same point where
	// live is read, so a plain load is enough for the line.
	b.call("@put_space")
	b.loadCell(x64.RCX, "scratchBlocks")
	b.call("@put_int")
	b.call("@put_space")
	b.loadCell(x64.RCX, "scratchBytes")
	b.call("@put_int")
	b.call("@put_space")
	b.loadCell(x64.RCX, "oversizeBlocks")
	b.call("@put_int")
	b.call("@put_space")
	b.loadCell(x64.RCX, "oversizeBytes")
	b.call("@put_int")
	b.call("@put_nl")
	a.Mark(off)
	b.epilogue()
}

// addActive atomically adjusts one of the global active handle counters (clobbers R8/R9).
func (b *rt) addActive(cell string, delta int64) {
	a := b.a
	a.MovImm(x64.R9, delta)
	b.leaCell(x64.R8, cell)
	a.LockXadd(x64.R8, 0, x64.R9)
}

// emitLeakReport writes one machine-readable resource summary line to stdout when
// the given environment variable is set, leaving NEF_HEAP=1 output unchanged.
func emitLeakReport(b *rt, envCell, headCell string) {
	a := b.a
	b.prologue()
	a.Xor(x64.RAX, x64.RAX)
	b.storeState(x64.RAX, StOutErr)
	b.leaCell(x64.RCX, envCell)
	a.Xor(x64.RDX, x64.RDX)
	a.Xor(x64.R8, x64.R8)
	b.impCall("GetEnvironmentVariableW")
	off := b.label()
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, off)

	// Query OS handle count into [rbp-8] (DWORD, zero-extended).
	a.Xor(x64.RAX, x64.RAX)
	a.MovStore(x64.RBP, -8, x64.RAX)
	b.impCall("GetCurrentProcess")
	a.Mov(x64.RCX, x64.RAX)
	a.LeaMem(x64.RDX, x64.RBP, -8)
	b.impCall("GetProcessHandleCount")

	emitKV := func(label, cell string) {
		b.leaCell(x64.RCX, label)
		a.MovImm(x64.RDX, int64(len(leakLabelText(label))))
		b.call("@write")
		b.loadCell(x64.RCX, cell)
		b.call("@put_int")
	}
	emitKV(headCell, "liveBlocks")
	emitKV("sLeakLiveBytes", "liveBytes")
	emitKV("sLeakOverBlocks", "oversizeBlocks")
	emitKV("sLeakOverBytes", "oversizeBytes")
	emitKV("sLeakFileReaders", "activeFileReaders")
	emitKV("sLeakSockets", "activeSockets")
	emitKV("sLeakProcs", "activeProcs")
	emitKV("sLeakThreads", "activeThreads")
	emitKV("sLeakHttpStreams", "activeHttpStreams")
	b.leaCell(x64.RCX, "sLeakOSHandles")
	a.MovImm(x64.RDX, int64(len(" os_handles=")))
	b.call("@write")
	a.MovZX32(x64.RCX, x64.RBP, -8)
	b.call("@put_int")
	b.leaCell(x64.RCX, "sLeakChannels")
	a.MovImm(x64.RDX, int64(len(" channels=")))
	b.call("@write")
	b.loadCell(x64.RCX, "activeChannels")
	b.call("@put_int")
	b.call("@put_nl")

	a.Mark(off)
	b.epilogue()
}

// @leak_report runs in @exit after nef.release_top: T2 (before ExitProcess).
func leakReport(b *rt) {
	emitLeakReport(b, "envLeak", "sLeakHead")
}

// @leak_sample runs in nef.main just before nef.release_top: T1 (after the workload,
// before top-level teardown), so intentionally retained top-level objects are visible.
func leakSample(b *rt) {
	emitLeakReport(b, "envLeakSample", "sLeakPreHead")
}

func leakLabelText(name string) string {
	switch name {
	case "sLeakHead":
		return "leak live_blocks="
	case "sLeakPreHead":
		return "leak_pre live_blocks="
	case "sLeakLiveBytes":
		return " live_bytes="
	case "sLeakOverBlocks":
		return " oversize_blocks="
	case "sLeakOverBytes":
		return " oversize_bytes="
	case "sLeakFileReaders":
		return " file_readers="
	case "sLeakSockets":
		return " sockets="
	case "sLeakProcs":
		return " procs="
	case "sLeakThreads":
		return " threads="
	case "sLeakHttpStreams":
		return " http_streams="
	}
	return ""
}

// @exit (rcx = exit code): returns to the operating system. @heap_report runs first:
// without NEF_HEAP that step is just "skip", so a normal exit prints nothing extra.
func exitProc(b *rt) {
	a := b.a
	b.prologue()
	a.MovStore(x64.RBP, -8, x64.RCX)
	b.call("@out_flush")
	b.call("@heap_report")
	b.call("@leak_report")
	// winsock cleanup. All three exit routes (normal completion, exit, uncaught throw) pass through this one exit,
	// so once this call returns there is no "initialised but never cleaned up" state left.
	a.MovImm(x64.RCX, 0)
	b.impCallFrom(ws2, "WSACleanup")
	a.MovLoad(x64.RCX, x64.RBP, -8)
	b.impCall("ExitProcess")
	b.epilogue()
}

// dbgTrap is placed inside @throw and @rethrow after the chain has been captured: when
// nobody catches this throw, ask the host whether to stop. None of the three steps sits on a
// normal call path. First, if that host position was never written (this program was not built
// with debug information, or the callback has not been placed yet) the whole stretch is skipped.
// Second, if the handler chain carries a catch record that is NOT the default one nef.main hangs
// on top, somebody above does catch it and nothing is asked. Third - what is left is a throw
// nobody catches - so walk the frames outward to the first layer whose return address lies
// inside user code (below codeEnd) and hand the host that address together with that frame's
// base: the address looks the existing checkpoint table up, which gives the throwing statement's
// position and function name, and the stack and its locals are read from that frame upward,
// because the frames the throw passes through are still intact at this moment. The question is
// asked here rather than in the default handler because by then the stack has been rewound
// layer by layer and the cleanup code has reused the frames (the note at @trace_build). One
// throw asks only once: a `try / finally` layer without a `catch` hangs a catch record too -
// its target is the start of that cleanup stretch - so @throw sees it and stays quiet; when
// @rethrow sends the same error onward that record has come off the chain, the default handler
// is all that is left, and the ask lands there.
func dbgTrap(b *rt) {
	a := b.a
	skip := b.label()
	b.loadCell(x64.RAX, "dbgHost")
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, skip)
	a.MovLoad(x64.R10, x64.RAX, 0) // host callback address
	a.Test(x64.R10, x64.R10)
	a.Jcc(x64.E, skip)
	// If it was caught, do not ask further: an entry on the chain whose landing point is not the top default handler is a user catch.
	b.loadCell(x64.R11, "defaultHandler")
	b.loadState(x64.RDX, StHTop)
	head := b.label()
	step := b.label()
	caught := b.label()
	ask := b.label()
	a.Mark(head)
	a.Test(x64.RDX, x64.RDX)
	a.Jcc(x64.E, ask) // end of chain: nobody caught it all the way out
	a.MovLoad(x64.RAX, x64.RDX, hndKind)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.NE, step) // frame-local cleanup record is not a catch block: go one further out
	a.MovLoad(x64.RAX, x64.RDX, hndTarget)
	a.Cmp(x64.RAX, x64.R11)
	a.Jcc(x64.NE, caught)
	a.Mark(step)
	a.MovLoad(x64.RDX, x64.RDX, hndNext)
	a.Jmp(head)
	a.Mark(caught)
	a.Jmp(skip)
	// Uncaught: look outward for the frame that lies in user code. Return addresses on the runtime side are not in the check-point table,
	// so the host cannot locate them and they must be skipped; walking the frame-pointer chain outward follows the same rule as @trace_build.
	a.Mark(ask)
	b.loadCell(x64.RAX, "codeEnd")
	a.Mov(x64.R11, x64.RBP)
	a.MovFromTeb(x64.R9, TebStackBase)
	fHead := b.label()
	fHit := b.label()
	a.Mark(fHead)
	a.MovLoad(x64.RDX, x64.R11, 8)
	a.Cmp(x64.RDX, x64.RAX)
	a.Jcc(x64.B, fHit)
	a.MovLoad(x64.R11, x64.R11, 0)
	a.Test(x64.R11, x64.R11)
	a.Jcc(x64.E, skip)
	a.Cmp(x64.R11, x64.R9)
	a.Jcc(x64.AE, skip) // past this section's stack: the chain was read too far, stop walking out
	a.Jmp(fHead)
	a.Mark(fHit)
	a.MovLoad(x64.R8, x64.R11, 0) // frame base of the frame where the throw happened
	a.MovImm(x64.RCX, DbgThrowID)
	a.AddImm(x64.RSP, -32) // the host side requires 32 bytes of shadow space under the Windows calling convention
	a.CallReg(x64.R10)
	a.AddImm(x64.RSP, 32)
	a.Mark(skip)
}

// @throw (rcx = code, rdx = message object): stores both into two cells of this thread's
// state block, stores the
// frame the throw happened in, builds the chain text on the spot (@trace_build), then hands over
// to @throw_walk to unwind. Store before walking because the walk goes frame by frame and each
// frame's padding calls out, so registers do not survive the first stop. The frame saved is the
// caller's rbp, and the text is laid out before the walk: one step further and the stack is
// rewound to the layer outside, so the frames the throw passed through get reused and reading
// them back would give someone else's return address.
func throw(b *rt) {
	a := b.a
	b.prologue()
	a.MovLoad(x64.RAX, x64.RBP, 0) // which frame the throw is in: this frame's rbp was laid down by the caller on entry
	b.storeState(x64.RAX, StTraceRbp)
	b.storeState(x64.RCX, StThrowCode)
	b.storeState(x64.RDX, StThrowMsg)
	b.call("@trace_build")
	dbgTrap(b)
	b.call("@throw_walk")
	b.epilogue()
}

// @rethrow (rcx = code, rdx = message object, r8 = position text): puts all three back into
// three cells of this thread's state block and hands them to @throw_walk. It walks the same road as @throw, except that all
// three have to be set again: every operation inside the `finally` stretch that might throw writes
// its own position into that slot, so the position taken at the catch has been overwritten - and
// the same goes for the code and the message, since one console.print in that stretch uses rax/rdx.
// The chain is laid out at this point too, outward from the frame the `finally` stretch lives in,
// with the position handed back for the innermost row.
func rethrow(b *rt) {
	a := b.a
	b.prologue()
	a.MovLoad(x64.RAX, x64.RBP, 0) // the frame where the rethrow happened, for the same reason as the @throw entry
	b.storeState(x64.RAX, StTraceRbp)
	b.storeState(x64.RCX, StThrowCode)
	b.storeState(x64.RDX, StThrowMsg)
	b.storeState(x64.R8, StThrowAt)
	b.call("@trace_build")
	dbgTrap(b)
	b.call("@throw_walk")
	b.epilogue()
}

// The throw-position slot is written by user code itself (the SetPos instruction in the
// intermediate code - two instructions, take the address and store it straight); the runtime only
// reads it. Who sets it, and to what, is described below: the six the language raises on the spot
// write their own node's position, a standard-library action writes that call site. A runtime
// routine never names a position of its own, so whatever this slot last held is what the catch
// block reads - "index out of range" and "no such key" therefore report the step that wrote the
// subscript, and a failed `net.connect` or a failed allocation reports that call. The one case
// that is explicitly written as 0 is the exhausted stack (10093): where it falls is the
// comparison at the top of every frame, not any particular action.

// @put_errline (rcx = code, rdx = message object): prints the "error (code): message"
// sentence with a trailing newline. Two paths share it: @throw_walk reaching the empty chain
// (the last attempt of the fallback with with no matching handler) and the top-level handler installed
// above nef.main catching it (an uncaught throw still has to run the the top-level exception handler).
func putErrline(b *rt) {
	a := b.a
	b.prologue()
	// Uncaught error lines write to stderr so redirecting stdout does not pollute output files.
	a.MovImm(x64.RAX, 1)
	b.storeState(x64.RAX, StOutErr)
	b.put(0, x64.RCX)
	b.put(1, x64.RDX)
	b.leaCell(x64.RCX, "sErrHead")
	a.MovImm(x64.RDX, int64(len(errHeadText)))
	b.call("@write")
	b.get(x64.RCX, 0)
	b.call("@put_int")
	b.leaCell(x64.RCX, "sErrMid")
	a.MovImm(x64.RDX, int64(len(errMidText)))
	b.call("@write")
	b.get(x64.RCX, 1)
	b.call("@put_str")
	// The position segment is only printed when @throw_at has placed a position: "(at rpn.nf 6:16)".
	at := b.label()
	b.loadState(x64.RCX, StThrowAt)
	a.Test(x64.RCX, x64.RCX)
	a.Jcc(x64.E, at)
	a.MovLoad(x64.RAX, x64.RCX, 0)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, at)
	b.put(2, x64.RCX)
	b.leaCell(x64.RCX, "sAtHead")
	a.MovImm(x64.RDX, int64(len(atHeadText)))
	b.call("@write")
	b.get(x64.RCX, 2)
	b.call("@put_str")
	b.leaCell(x64.RCX, "sAtTail")
	a.MovImm(x64.RDX, int64(len(atTailText)))
	b.call("@write")
	a.Mark(at)
	b.call("@put_nl")
	b.epilogue()
}

// Layout of one row of the call-trace table. Emission lays the table out (buildTrace in
// internal/codegen) and @trace_print here reads it, so both sides take these numbers from one
// place. The last three slots store byte differences measured from the start of the table rather
// than addresses - the data section has no pointer relocations, for the same reason the shape
// table gives: take the table's address once, then add the difference.
const (
	TraceRowSize = 32 // byte size of one entry
	TraceCode    = 0  // offset of the return address in user code
	TracePos     = 8  // location text of the call site, e.g. main.nf 12:9
	TraceCaller  = 16 // caller's name
	TraceCallee  = 24 // callee's name
)

// TebStackBase is the "stack base of this segment" position inside the thread control block
// (the second slot of NT_TIB, an 8-byte pointer). The step that sets the stack floor uses it
// (StackFloorSet in internal/codegen), and the runtime compares against it while walking the
// frame chain outward: a frame-pointer chain read past its end must not wander into someone
// else's memory.
const TebStackBase = 0x08

// StackSlack is how far above the stack floor execution stops before touching the boundary.
// Both users run the same formula: the per-frame stack check emitted at the start of each frame
// (stackSlack in internal/codegen) and the arithmetic that computes a thread's stack floor by
// subtracting this much from the reserved size (StackFloorSet in link.go, and @thread_begin in the
// runtime). The number is written once, here: two copies mean changing either one only leaves the
// formulas disagreeing, and no test turns red.
const StackSlack = 0x10000

// DbgThrowID is the number used when the throw asks the host. Checkpoint numbers start at 1
// and a program has at most a few thousand of them, so this one - two to the thirtieth - cannot
// collide; the host side (internal/debug) recognises that question by the same constant. It is
// defined here because both the emit path and the runtime take the single definition from this
// side. Fitting into 32 bits is deliberate: the host uses that number as an int.
const DbgThrowID = 1 << 30

// traceFind emits an inline scan of the table: rcx carries the return address taken off the
// stack, rax leaves with the matching row or 0 when the table has none (the walk has left user
// code). The scan is a straight comparison over every row: the table holds one row per call site,
// this is a cold path that runs once per uncaught throw, and a few hundred rows take microseconds
// - printing to the screen is far slower.
func traceFind(b *rt) {
	a := b.a
	b.loadCell(x64.RAX, "codeBase")
	a.Sub(x64.RCX, x64.RAX) // rcx = offset of the return address in user code
	b.loadCell(x64.RAX, "traceBase")
	a.Mov(x64.R8, x64.RAX)  // cursor: the entry currently being examined
	a.Mov(x64.R11, x64.RAX) // the position just past the end of the table
	b.loadCell(x64.RAX, "traceCount")
	a.ShlImm(x64.RAX, 5) // one entry is 32 bytes
	a.Add(x64.R11, x64.RAX)
	loop := b.label()
	miss := b.label()
	hit := b.label()
	a.Mark(loop)
	a.Cmp(x64.R8, x64.R11)
	a.Jcc(x64.AE, miss)
	a.MovLoad(x64.R10, x64.R8, TraceCode)
	a.Cmp(x64.R10, x64.RCX)
	a.Jcc(x64.E, hit)
	a.AddImm(x64.R8, TraceRowSize)
	a.Jmp(loop)
	a.Mark(miss)
	a.Xor(x64.R8, x64.R8)
	a.Mark(hit)
	a.Mov(x64.RAX, x64.R8)
}

// The frame slots the three call-trace routines work out of.
const (
	trRbp   = 0  // capture: which frame we are standing on
	trN     = 1  // capture: how many entries have been stored in that array of positions
	trCap   = 2  // capture: how many entries that array can hold
	trNew   = 3  // capture: the block grown
	trRow   = 4  // print and text layout: the entry currently read
	trIter  = 5  // print and text layout: how many entries read outward
	trBytes = 6  // text layout: measured total byte count
	trRunes = 7  // text layout: total code-point count
	trBlock = 8  // text layout: the block requested from the heap
	trPos   = 9  // location text for this line (0 means no location available)
	trName  = 10 // function name for this line
	trWiden = 11 // capture: how many entries the grown block can hold
	trFound = 12 // capture: the entry just looked up (growing the block calls out, so hold it first)
)

// tracePieces lays out the two texts one row needs - the position and the function name -
// into the trPos and trName slots; trRow must hold the captured row on entry. inner is used only
// for the innermost row: that row says who called INTO the throwing frame, while where inside
// that frame the throw landed is only in traceAt, noted down while capturing. The name follows the
// same split: the innermost row takes the callee (the function the throw happened in), every row
// outward takes the caller.
func tracePieces(b *rt, inner bool) {
	a := b.a
	if inner {
		b.loadState(x64.RAX, StTraceAt)
		b.put(trPos, x64.RAX)
	} else {
		b.get(x64.RAX, trRow)
		a.MovLoad(x64.RCX, x64.RAX, TracePos)
		b.loadCell(x64.RAX, "traceBase")
		a.Add(x64.RCX, x64.RAX)
		b.put(trPos, x64.RCX)
	}
	cell := int32(TraceCaller)
	if inner {
		cell = TraceCallee
	}
	b.get(x64.RAX, trRow)
	a.MovLoad(x64.RCX, x64.RAX, cell)
	b.loadCell(x64.RAX, "traceBase")
	a.Add(x64.RCX, x64.RAX)
	b.put(trName, x64.RCX)
}

// traceAddLen adds one text object's length - byte count or code point count, by cell -
// into the counter kept in another slot.
func traceAddLen(b *rt, objSlot, cell, accSlot int) {
	a := b.a
	b.get(x64.RAX, objSlot)
	a.MovLoad(x64.RDX, x64.RAX, int32(cell))
	b.get(x64.RAX, accSlot)
	a.Add(x64.RAX, x64.RDX)
	b.put(accSlot, x64.RAX)
}

// traceAddConst adds a fixed amount to the counter kept in a slot.
func traceAddConst(b *rt, accSlot, n int) {
	a := b.a
	b.get(x64.RAX, accSlot)
	a.AddImm(x64.RAX, int32(n))
	b.put(accSlot, x64.RAX)
}

// traceMeasureLine adds this row's length: the four indent spaces and the trailing newline
// are always five bytes, a position that can be named adds its own length plus the space between,
// and the name always adds its own length.
func traceMeasureLine(b *rt) {
	a := b.a
	traceAddConst(b, trBytes, 5)
	traceAddConst(b, trRunes, 5)
	noPos := b.label()
	b.get(x64.RAX, trPos)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, noPos)
	traceAddLen(b, trPos, StrBytes, trBytes)
	traceAddLen(b, trPos, StrCount, trRunes)
	traceAddConst(b, trBytes, 1)
	traceAddConst(b, trRunes, 1)
	a.Mark(noPos)
	traceAddLen(b, trName, StrBytes, trBytes)
	traceAddLen(b, trName, StrCount, trRunes)
}

// traceCopyRun emits a byte-by-byte copy loop: source in rsi, destination in rdi, remaining
// count in rcx, all three advanced as it goes. Same shape as the one inside @str_cat: no call
// happens in between, so the values can stay in registers.
func traceCopyRun(b *rt) {
	a := b.a
	one := b.label()
	done := b.label()
	a.Mark(one)
	a.Test(x64.RCX, x64.RCX)
	a.Jcc(x64.E, done)
	a.MovZX8(x64.RAX, x64.RSI, 0)
	a.MovStore8(x64.RDI, 0, x64.RAX)
	a.AddImm(x64.RSI, 1)
	a.AddImm(x64.RDI, 1)
	a.AddImm(x64.RCX, -1)
	a.Jmp(one)
	a.Mark(done)
}

// traceFillLine writes this row into the block: four spaces, "position name", a newline. The
// destination stays in rdi for the whole pass, which makes no call at all - the allocation
// happened before the copying started.
func traceFillLine(b *rt) {
	a := b.a
	b.leaCell(x64.RSI, "sTraceIndent")
	a.MovImm(x64.RCX, int64(len("    ")))
	traceCopyRun(b)
	skipPos := b.label()
	b.get(x64.RAX, trPos)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, skipPos)
	a.Mov(x64.RSI, x64.RAX)
	a.MovLoad(x64.RCX, x64.RSI, StrBytes)
	a.AddImm(x64.RSI, strHead)
	traceCopyRun(b)
	b.leaCell(x64.RSI, "sSpace")
	a.MovImm(x64.RCX, 1)
	traceCopyRun(b)
	a.Mark(skipPos)
	b.get(x64.RSI, trName)
	a.MovLoad(x64.RCX, x64.RSI, StrBytes)
	a.AddImm(x64.RSI, strHead)
	traceCopyRun(b)
	b.leaCell(x64.RSI, "sNL")
	a.MovImm(x64.RCX, 1)
	traceCopyRun(b)
}

// traceEachLine walks the captured rows once and calls body for every line. The line count is
// one more than the row count: the innermost line takes the first row's callee (its position is
// the one noted while capturing), and every line outward takes the call-site position and the
// caller name that row recorded, so each line reads "how far this function got". traceRowsN must
// be at least 1 on entry (@trace_print and @trace_text compare that slot first). body is the
// Go-side parameter: print the line, measure it, or copy it into the block.
func traceEachLine(b *rt, body func(inner bool)) {
	a := b.a
	b.loadState(x64.RAX, StTraceRows) // innermost line reads entry 0
	a.MovLoad(x64.RAX, x64.RAX, 0)
	b.put(trRow, x64.RAX)
	body(true)
	a.Xor(x64.RAX, x64.RAX)
	b.put(trIter, x64.RAX) // outward: entry iter
	loop := b.label()
	end := b.label()
	a.Mark(loop)
	b.get(x64.RDX, trIter)
	b.loadState(x64.RAX, StTraceRowsN)
	a.Cmp(x64.RDX, x64.RAX)
	a.Jcc(x64.AE, end)
	b.loadState(x64.RAX, StTraceRows)
	b.get(x64.RDX, trIter)
	a.ShlImm(x64.RDX, 3) // one position per entry, 8 bytes
	a.Add(x64.RAX, x64.RDX)
	a.MovLoad(x64.RAX, x64.RAX, 0)
	b.put(trRow, x64.RAX)
	body(false)
	b.get(x64.RDX, trIter)
	a.AddImm(x64.RDX, 1)
	b.put(trIter, x64.RDX)
	a.Jmp(loop)
	a.Mark(end)
}

// traceEmitLine prints this line: four spaces, the position when there is one to name, a
// space, the function name, a newline. Every value is re-loaded before each call, because the
// registers of the printing path do not survive one.
func traceEmitLine(b *rt) {
	a := b.a
	b.leaCell(x64.RCX, "sTraceIndent")
	a.MovImm(x64.RDX, int64(len("    ")))
	b.call("@write")
	skipPos := b.label()
	b.get(x64.RCX, trPos)
	a.Test(x64.RCX, x64.RCX)
	a.Jcc(x64.E, skipPos)
	b.call("@put_str")
	b.call("@put_space")
	a.Mark(skipPos)
	b.get(x64.RCX, trName)
	b.call("@put_str")
	b.call("@put_nl")
}

// @trace_build(): on the throw itself, walk outward along the frames and store the address of
// the table row found for every frame into a run of slots (the block traceRows points at), with
// the count in traceRowsN and the innermost line's position in traceAt. @trace_print (the screen)
// and @trace_text (the catch block's fourth name) both read that run.
//
// Why this happens inside @throw and @rethrow rather than at printing time: one step further and
// the stack is rewound to the layer outside, so the frames the throw passed through get reused by
// @throw_walk, @put_errline and the cleanup code of the frames in between - reading [rbp+8] then
// gives someone else's return address (measured: on a three-deep path, printing after the middle
// frame's ledger had been returned showed the position its cleanup code had called from). Only
// addresses are copied here; the positions and names are still read from the table in the data
// section, which cannot change.
//
// One block of slots serves the whole program: when it fills up a larger one takes its place, the
// rows already captured move over and the old block is returned on the spot, so a loop that throws
// once per round does not leak one block per round (pinned by the heap-usage test in
// internal/lower). When memory cannot be had nothing is forced: @alloc throws code 10091, that
// throw reaches here with the guard already up, returns immediately and leaves traceRowsN at 0 -
// the screen then shows only the "error" line, since reporting why the program stopped must not
// itself stop for want of memory.
//
// When the throw comes from one of the runtime's own routines (the index-out-of-range family)
// those frames are absent from the table - they cannot name a source line - so the walk skips
// outward past them and starts at the user-code layers. Every step outward is checked twice: the
// caller's rbp must be larger than the one inside (the stack grows downward) and must stay below
// this image's stack base, so a frame-pointer chain read past its end cannot wander into
// someone else's memory.
func traceBuild(b *rt) {
	a := b.a
	b.prologue()
	reentry := b.label()
	b.loadState(x64.RAX, StTraceBusy)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.NE, reentry)
	a.MovImm(x64.RAX, 1)
	b.storeState(x64.RAX, StTraceBusy)
	// Every throw captures from scratch: reset the count first, so if nothing can be named not a single line is printed
	a.Xor(x64.RAX, x64.RAX)
	b.storeState(x64.RAX, StTraceRowsN)
	b.put(trN, x64.RAX)
	b.loadState(x64.RAX, StTraceRowsCap)
	b.put(trCap, x64.RAX)
	b.loadState(x64.RAX, StThrowAt) // location of the innermost line: known only at this moment, replaced as we walk outward
	b.storeState(x64.RAX, StTraceAt)
	unbusy := b.label()
	// If none of the three positions was ever written (no user function call in the whole program) there is no chain to copy
	b.loadCell(x64.RAX, "traceCount")
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, unbusy)
	b.loadCell(x64.RAX, "traceBase")
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, unbusy)
	b.loadState(x64.RAX, StTraceRbp)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, unbusy)
	a.MovFromTeb(x64.RCX, TebStackBase)
	a.Cmp(x64.RAX, x64.RCX)
	a.Jcc(x64.AE, unbusy) // that cell is not in this section's stack: walking outward would read memory elsewhere
	b.put(trRbp, x64.RAX)
	frame := b.label()
	out := b.label()
	room := b.label()
	advance := b.label()
	a.Mark(frame)
	// the entry corresponding to this frame
	b.get(x64.RAX, trRbp)
	a.MovLoad(x64.RCX, x64.RAX, 8)
	traceFind(b)
	notFound := b.label()
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, notFound)
	b.put(trFound, x64.RAX) // hold it first: growing the block below calls out and registers do not survive that step
	// When full, swap in a larger one: get the new block first, move over what was captured, and return the old one on the spot
	b.get(x64.RDX, trCap)
	b.get(x64.RAX, trN)
	a.Cmp(x64.RAX, x64.RDX)
	a.Jcc(x64.B, room)
	b.get(x64.RAX, trCap)
	doubled := b.label()
	sized := b.label()
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.NE, doubled)
	a.MovImm(x64.RAX, 64) // first time: 64 entries, one position per entry
	a.Jmp(sized)
	a.Mark(doubled)
	a.Add(x64.RAX, x64.RAX) // double each later time
	a.Mark(sized)
	b.put(trWiden, x64.RAX)
	a.ShlImm(x64.RAX, 3) // one position per entry, 8 bytes
	a.Mov(x64.RCX, x64.RAX)
	a.MovImm(x64.RDX, 0) // this block holds only the runtime's own addresses, no language-level type
	b.call("@alloc")
	b.put(trNew, x64.RAX) // new block
	b.loadState(x64.RAX, StTraceRowsCap)
	a.Test(x64.RAX, x64.RAX)
	firstUse := b.label()
	a.Jcc(x64.E, firstUse) // old capacity 0: first block, nothing old to move
	b.loadState(x64.RSI, StTraceRows)
	b.get(x64.RDI, trNew)
	b.get(x64.RCX, trN)
	a.ShlImm(x64.RCX, 3)
	traceCopyRun(b) // captured entries moved into the new block
	b.loadState(x64.RCX, StTraceRows)
	b.call("@free") // old block returned on the spot: there is at most one such array of positions in the whole program
	a.Mark(firstUse)
	b.get(x64.RAX, trWiden)
	b.storeState(x64.RAX, StTraceRowsCap)
	b.get(x64.RDX, trNew)
	b.storeState(x64.RDX, StTraceRows)
	b.put(trCap, x64.RAX)
	a.Mark(room)
	b.loadState(x64.RDX, StTraceRows) // copy into the n-th position
	b.get(x64.RCX, trN)
	a.ShlImm(x64.RCX, 3)
	a.Add(x64.RDX, x64.RCX)
	b.get(x64.RAX, trFound)
	a.MovStore(x64.RDX, 0, x64.RAX)
	b.get(x64.RAX, trN)
	a.AddImm(x64.RAX, 1)
	b.put(trN, x64.RAX)
	a.Jmp(advance)
	// There is no entry for this frame in the table.
	// Nothing captured yet: those are runtime frames (@list_at, @print and similar calls are not in this table,
	// so they cannot name a source line), keep walking outward - even an out-of-bounds throw must give the user-code frames.
	// Already captured: that means we walked out of user code; the outermost frame was called directly by the runtime, so the chain ends here.
	a.Mark(notFound)
	b.get(x64.RAX, trN)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.NE, out)
	a.Mark(advance)
	b.get(x64.RDX, trRbp)
	a.MovLoad(x64.RAX, x64.RDX, 0) // rbp of the outer frame
	a.Cmp(x64.RDX, x64.RAX)
	a.Jcc(x64.AE, out) // the stack grows downward: an outer frame's position must be larger, anything not larger means we read too far
	a.MovFromTeb(x64.RCX, TebStackBase)
	a.Cmp(x64.RAX, x64.RCX)
	a.Jcc(x64.AE, out) // and it must not exceed this section's stack base
	b.put(trRbp, x64.RAX)
	a.Jmp(frame)
	a.Mark(out)
	b.get(x64.RAX, trN)
	b.storeState(x64.RAX, StTraceRowsN)
	a.Mark(unbusy)
	a.Xor(x64.RAX, x64.RAX)
	b.storeState(x64.RAX, StTraceBusy)
	b.epilogue()
	// The nested one (a throw of 10091 when growing the block cannot allocate) does not make a second copy. The guard must be dropped here:
	// the outer capture will not come back - the stack is parked elsewhere, and waiting for it to clear would leave a permanent 1.
	a.Mark(reentry)
	a.Xor(x64.RAX, x64.RAX)
	b.storeState(x64.RAX, StTraceBusy)
	b.epilogue()
}

// @trace_print(): prints the captured chain, one line per frame, to standard output. Nothing
// is emitted when nothing was captured (a program without a call of a user function, or a throw
// that did not come through @throw).
func tracePrint(b *rt) {
	a := b.a
	b.prologue()
	done := b.label()
	b.loadState(x64.RAX, StTraceRowsN)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, done)
	a.MovImm(x64.RAX, 1)
	b.storeState(x64.RAX, StOutErr)
	traceEachLine(b, func(inner bool) {
		tracePieces(b, inner)
		traceEmitLine(b)
	})
	a.Mark(done)
	b.epilogue()
}

// @trace_text(): lays the captured chain out as one text and hands back its handle (0 means
// there is no chain). This is what the catch block's fourth name `trace` uses, so only a catch
// block that actually names it calls here - a loop that throws and catches without that name
// never asks for a block per round. Two passes, measure then copy, because the text object's
// header must carry the exact byte count and code point count; the copying loop itself makes no
// call, so the destination can stay in rdi throughout.
func traceText(b *rt) {
	a := b.a
	b.prologue()
	done := b.label()
	a.Xor(x64.RAX, x64.RAX)
	b.put(trBlock, x64.RAX) // no chain returns empty
	b.loadState(x64.RAX, StTraceRowsN)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, done)
	a.Xor(x64.RAX, x64.RAX)
	b.put(trBytes, x64.RAX)
	b.put(trRunes, x64.RAX)
	traceEachLine(b, func(inner bool) {
		tracePieces(b, inner)
		traceMeasureLine(b)
	})
	// one text object: string header + body, with the same runtime type tag as @str_cat
	b.get(x64.RCX, trBytes)
	a.AddImm(x64.RCX, strHead)
	a.MovImm(x64.RDX, tagStringRC)
	b.call("@alloc")
	b.put(trBlock, x64.RAX)
	b.get(x64.RSI, trBlock)
	b.get(x64.RAX, trBytes)
	a.MovStore(x64.RSI, StrBytes, x64.RAX)
	b.get(x64.RAX, trRunes)
	a.MovStore(x64.RSI, StrCount, x64.RAX)
	a.Mov(x64.RDI, x64.RSI)
	a.AddImm(x64.RDI, strHead)
	traceEachLine(b, func(inner bool) {
		tracePieces(b, inner)
		traceFillLine(b)
	})
	a.Mark(done)
	b.get(x64.RAX, trBlock)
	b.epilogue()
}

// @throw_walk(): walks the handler chain from inside out. Reaching a catch block
// rewinds the stack to that layer, loads code and message into rax/rdx and enters it; reaching
// a frame-scope record jumps into that frame, whose own code (emitted by lowering, not here)
// finishes returning its registrations and calls back into this routine; reaching an empty
// chain with nobody having caught takes the fallback path: print one line, print the call
// trace, exit code 1. Each record is @free'd as soon as it is used: the normal path returns it
// via @pop_handler, a throw reaching it returns it here. Previously the chain was unlinked
// without returning, leaking thirty-two bytes per catch.
func throwWalk(b *rt) {
	a := b.a
	b.prologue()
	b.loadState(x64.RAX, StHTop)
	a.Test(x64.RAX, x64.RAX)
	none := b.label()
	a.Jcc(x64.E, none)
	a.MovStore(x64.RBP, -8, x64.RAX) // this one, returned at the end
	a.MovLoad(x64.R10, x64.RAX, hndNext)
	b.storeState(x64.R10, StHTop)
	// Landing point, the two stack pointers and the kind are each parked in this frame's slots first: the @free call below clobbers a bunch of registers,
	// so keeping a value in hand would keep something about to be wiped (found the hard way on the catch-block path).
	a.MovLoad(x64.RAX, x64.RBP, -8)
	a.MovLoad(x64.R11, x64.RAX, hndTarget)
	a.MovStore(x64.RBP, -16, x64.R11)
	a.MovLoad(x64.R11, x64.RAX, hndRbp)
	a.MovStore(x64.RBP, -24, x64.R11)
	a.MovLoad(x64.R11, x64.RAX, hndRsp)
	a.MovStore(x64.RBP, -32, x64.R11)
	a.MovLoad(x64.R11, x64.RAX, hndKind)
	a.MovStore(x64.RBP, -40, x64.R11)
	// Only the heap one gets @free: a frame-local cleanup record lives in the frame being unwound and goes away with it -
	// returning a frame address to the heap as a block would break the free list.
	a.MovLoad(x64.RCX, x64.RBP, -40)
	a.Test(x64.RCX, x64.RCX)
	noFree := b.label()
	a.Jcc(x64.NE, noFree)
	a.MovLoad(x64.RCX, x64.RBP, -8)
	b.call("@free")
	a.Mark(noFree)
	// Load the four values into registers before restoring that level's stack: after changing rbp, reading [rbp-16] reads somebody else's frame.
	a.MovLoad(x64.R8, x64.RBP, -16)  // landing point
	a.MovLoad(x64.R9, x64.RBP, -24)  // that level's rbp
	a.MovLoad(x64.R10, x64.RBP, -32) // that level's rsp
	a.MovLoad(x64.R11, x64.RBP, -40) // kind
	a.Mov(x64.RSP, x64.R10)
	a.Mov(x64.RBP, x64.R9)
	leave := b.label()
	a.Test(x64.R11, x64.R11)
	a.Jcc(x64.NE, leave)
	// Catch block: put the code, message and location in rax/rdx/r9; the catch block starts by storing them into three local slots.
	b.loadState(x64.RAX, StThrowCode)
	b.loadState(x64.RDX, StThrowMsg)
	b.loadState(x64.R9, StThrowAt)
	a.JmpReg(x64.R8)
	// Frame-local cleanup record: this frame is not a catch block; after returning its own item it calls back into @throw_walk, so nothing needs keeping here.
	a.Mark(leave)
	a.JmpReg(x64.R8)

	a.Mark(none)
	b.loadState(x64.RCX, StThrowCode)
	b.loadState(x64.RDX, StThrowMsg)
	b.call("@put_errline")
	// After printing that "error occurred..." line, print the call chain one frame per line. Reaching this step means even the default handler atop nef.main
	// is gone: this is where we land when a second throw happens during release.
	b.call("@trace_print")
	// Getting here means **not even the default one is left**: when the one atop nef.main is hit it has already removed itself,
	// so a second throw while returning the top-level held values comes here - it prints and leaves, without looping back (no cycle).
	a.MovImm(x64.RCX, 1)
	b.call("@exit")
	b.epilogue()
}

// A record on the handler chain: five slots, forty bytes. The one @push_handler places is
// on the HEAP (unlinking must release it); the one @push_abandon places lives INSIDE THE FRAME
// that attached it (the frame's end dissolves it, and nobody may @free it). Same chain, same
// fields, only the kind position differs - and @pop_handler reads that position to decide
// whether to return it.
const (
	hndTarget = 0  // landing point: start of a catch block, or start of this section's frame-local cleanup record
	hndRbp    = 8  // rbp of the frame that attached this entry
	hndRsp    = 16 // rsp of the same frame
	hndNext   = 24 // previous entry on the chain
	hndKind   = 32 // 0 = catch block (the heap one), 1 = frame-local cleanup record (the frame one)
	hndSize   = 40
)

const (
	hndCatch = 0 // catch block: a throw stops here, deliver
	hndLeave = 1 // frame-local cleanup record: this frame was thrown past, after returning its own item keep walking outward
)

// @push_handler (rcx = catch block address): hang this handler layer on the chain.
// The two frame pointers are copied here on the spot, because a throw needs them to rewind the
// stack to the catching layer's shape. It is returned when done: @pop_handler on the
// normal path, @throw_walk when a throw is caught.
func pushHandler(b *rt) {
	a := b.a
	b.prologue()
	a.MovStore(x64.RBP, -8, x64.RCX)
	a.MovImm(x64.RCX, hndSize)
	a.MovImm(x64.RDX, 0)
	b.call("@alloc")
	a.Mov(x64.RDX, x64.RAX) // this entry is on the heap and must be returned when unlinked
	a.MovLoad(x64.RAX, x64.RBP, -8)
	a.MovStore(x64.RDX, hndTarget, x64.RAX)
	a.MovLoad(x64.RAX, x64.RBP, 0) // caller's rbp: the one pushed on entry
	a.MovStore(x64.RDX, hndRbp, x64.RAX)
	a.LeaMem(x64.RAX, x64.RBP, 16) // caller's rsp: the return address pushed by call sits at this position
	a.MovStore(x64.RDX, hndRsp, x64.RAX)
	b.loadState(x64.RAX, StHTop)
	a.MovStore(x64.RDX, hndNext, x64.RAX)
	a.MovImm(x64.RAX, hndCatch)
	a.MovStore(x64.RDX, hndKind, x64.RAX)
	b.storeState(x64.RDX, StHTop)
	b.epilogue()
}

// @push_abandon (rcx = frame-scope record address, rdx = the five consecutive slots this
// frame reserved for that record): attach the "this frame is being thrown past" marker. When a
// throw leaves the frame that was called, the frames in between release nothing themselves -
// they are registered in lowering's ledger but never get to run their own cleanup. With this
// marker attached, @throw_walk jumps into that frame, releases what it registered, and
// continues outward. Two differences from @push_handler: the kind position is written 1, and
// the record lives on THE CALLER'S OWN FRAME - attached from the prologue until the frame ends
// and dissolved with it, so neither @alloc nor @free is needed (a function with registrations
// saves one heap get-and-return per call) and code 10091 cannot be thrown for want of memory.
// Those five slots are reserved by `ir.Func.Reserve(5)` on the lowering side.
func pushAbandon(b *rt) {
	a := b.a
	b.prologue()
	a.MovStore(x64.RBP, -8, x64.RCX)  // start of the frame-local cleanup record
	a.MovStore(x64.RBP, -16, x64.RDX) // that record (in the caller's frame)
	a.MovLoad(x64.RDX, x64.RBP, -16)
	a.MovLoad(x64.RAX, x64.RBP, -8)
	a.MovStore(x64.RDX, hndTarget, x64.RAX)
	a.MovLoad(x64.RAX, x64.RBP, 0) // caller's rbp
	a.MovStore(x64.RDX, hndRbp, x64.RAX)
	a.LeaMem(x64.RAX, x64.RBP, 16) // caller's rsp
	a.MovStore(x64.RDX, hndRsp, x64.RAX)
	b.loadState(x64.RAX, StHTop)
	a.MovStore(x64.RDX, hndNext, x64.RAX)
	a.MovImm(x64.RAX, hndLeave)
	a.MovStore(x64.RDX, hndKind, x64.RAX)
	b.storeState(x64.RDX, StHTop)
	b.epilogue()
}

// @pop_handler(): unlink the chain head and return it to the heap - the path where try
// completed normally, and a frame leaving through Ret removing its own frame-scope record.
// Previously the chain was unlinked without returning, leaking forty bytes per catch;
// now both ends collect (the throw path returns it in @throw_walk, this path here). ONLY THE
// HEAP RECORD IS @free'd: the frame-scope record lives inside the very frame being unlinked and
// dissolves with it, so returning it as a heap block would break the free list.
func popHandler(b *rt) {
	a := b.a
	b.prologue()
	b.loadState(x64.RAX, StHTop)
	done := b.label()
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, done) // chain is empty: no try ever attached a handler, return directly
	a.MovStore(x64.RBP, -8, x64.RAX)
	a.MovLoad(x64.RAX, x64.RAX, hndNext)
	b.storeState(x64.RAX, StHTop)
	a.MovLoad(x64.RAX, x64.RBP, -8)
	a.MovLoad(x64.R10, x64.RAX, hndKind)
	a.Test(x64.R10, x64.R10)
	freeIt := b.label()
	a.Jcc(x64.E, freeIt) // the frame-local cleanup record one: it lives on the frame, no return to the heap
	a.Jmp(done)
	a.Mark(freeIt)
	a.MovLoad(x64.RCX, x64.RBP, -8)
	b.call("@free")
	a.Mark(done)
	b.epilogue()
}

// @die (rcx = exit code, rdx = message object): this is `exit (code, text)`. The
// text is printed to the screen as written and the number in parentheses is what returns to the
// operating system - unlike @throw, which is an uncaught exception and always exits with code 1.
func die(b *rt) {
	a := b.a
	b.prologue()
	a.MovStore(x64.RBP, -8, x64.RCX)
	a.MovStore(x64.RBP, -16, x64.RDX)
	a.MovLoad(x64.RCX, x64.RBP, -16)
	b.call("@put_str")
	b.call("@put_nl")
	a.MovLoad(x64.RCX, x64.RBP, -8)
	b.call("@exit")
	b.epilogue()
}

// @die_stack(): the calls went too deep and the stack is exhausted (code 10093). Print
// the error sentence and exit with 1. This path does not use @throw_walk and does not run the top
// level's ledger: releasing a memory block itself needs stack, and stack is precisely what ran
// out. The comparison at the start of every frame is its only entry point (StackGuard in
// internal/codegen/link.go), and the floor keeps 64 KiB of headroom - enough to print the
// sentence.
//
// After printing there is one more step: exit. It must not run on the same stack - those 64 KiB
// only cover the sentence, and one more call frame (even a single push) crosses the boundary;
// measured, such a process dies with 0xC0000005 instead of the exit code 1 the rules promise.
// So before finishing, rsp moves to the top of this thread's aBuf: it is the scratch area for
// file/http transcoding, whatever used it has long returned (the exhaustion is only noticed at
// the next frame entry), and borrowing it costs the artifact not one byte.
func dieStack(b *rt) {
	a := b.a
	// StackGuard enters via `jb @die_stack` rather than `call`, so no return address was pushed;
	// align RSP to 16n+8 before prologue so Win64 calls (including ExitProcess/ExitThread) keep 16-byte alignment.
	a.AndImm(x64.RSP, -16)
	a.AddImm(x64.RSP, -8)
	b.prologue()
	// This stack-exhausted case cannot say "which step": the place we fell into is the comparison at each frame entry, not any particular action.
	// The rule says this spot prints only one sentence and ends, so clear the location first and the sentence does not get a "(at ...)" suffix.
	a.Xor(x64.RAX, x64.RAX)
	b.storeState(x64.RAX, StThrowAt)
	a.MovImm(x64.RCX, codeStack)
	b.leaCell(x64.RDX, "sStack")
	b.call("@put_errline")
	// After that line, branch on whether this thread is the program's own:
	// if so, end everything as before with exit code 1; if not, end only this one and leave 10093 for the waiting side to read,
	// same shape as the default handler atop @thread_begin. The test uses the "own table slot" in the state block;
	// this path does not go through the handler chain, so there is no other way to know which thread we are on.
	b.loadState(x64.RCX, StSelfEntry)
	fromMain := b.label()
	a.Test(x64.RCX, x64.RCX)
	a.Jcc(x64.E, fromMain)
	a.MovImm(x64.RCX, 1)         // this number only takes effect when the last thread exits
	a.MovImm(x64.RDX, codeStack) // error code: the waiting side throws 10094 when it reads non-zero
	b.call("@thread_exit")
	a.Mark(fromMain)
	// The program's own thread: switch to another stack before the tail. The stack is already against its lower bound, and any further nested call
	// (even just pushing one more frame) hits the edge - measured one extra frame gives 0xC0000005 rather than "a few more printed lines".
	// Use the emergency stack reserved by @state_init: aBuf is now a variable-size heap
	// block, so its old fixed 64 KiB tail is no longer guaranteed to exist.
	// First store the edge-hugging rsp in the frame: after handing over the line buffer we switch back before entering ExitProcess.
	// Without switching back, measured exit codes were sometimes odd values like 0xC00000FD - ntdll's tail checks this thread's stack limits,
	// and rsp points at the emergency buffer, outside the stack range. With the edge-hugging rsp restored,
	// ExitProcess pushes only one more frame and the 64 KiB headroom is enough.
	b.put(0, x64.RSP)
	b.loadCell(x64.RAX, "emergStack")
	a.AddImm(x64.RAX, strHead+lineCap)
	a.AndImm(x64.RAX, -16)
	a.Mov(x64.RSP, x64.RAX)
	// Switch stacks first, then hand over the line buffer: the call chain and WriteFile both run on the new stack, with enough room.
	b.call("@out_flush")
	b.get(x64.RSP, 0)
	a.MovImm(x64.RCX, 1)
	b.impCall("ExitProcess")
	b.epilogue()
}

// @str_cat (rcx = text a, rdx = text b): returns rax = a new block of "byte count 8 + code
// point count 8 + UTF-8". A concatenation is a used-and-done object, allocated the same way.
// Both lengths are read first: adding the code point counts gives the result's count
// (joining UTF-8 cannot change code point counts), so no recount. An empty handle is not
// checked here - that would be dereferencing to take a member or call a method, which lowering
// checks before the use.
func strCat(b *rt) {
	a := b.a
	b.prologue()
	b.put(0, x64.RCX)
	b.put(1, x64.RDX)

	// result byte count and code-point count
	b.get(x64.RAX, 0)
	a.MovLoad(x64.R8, x64.RAX, StrBytes)
	b.get(x64.RAX, 1)
	a.MovLoad(x64.R9, x64.RAX, StrBytes)
	a.Add(x64.R8, x64.R9) // total byte count
	b.put(2, x64.R8)
	b.get(x64.RAX, 0)
	a.MovLoad(x64.R8, x64.RAX, StrCount)
	b.get(x64.RAX, 1)
	a.MovLoad(x64.R9, x64.RAX, StrCount)
	a.Add(x64.R8, x64.R9) // total code-point count
	b.put(3, x64.R8)

	b.get(x64.RCX, 2)
	a.AddImm(x64.RCX, strHead)
	a.MovImm(x64.RDX, tagStringRC) // the runtime type tag of the text own itself
	b.call("@alloc")
	b.put(4, x64.RAX) // new object

	b.get(x64.RSI, 4)
	b.get(x64.RAX, 2)
	a.MovStore(x64.RSI, StrBytes, x64.RAX)
	b.get(x64.RAX, 3)
	a.MovStore(x64.RSI, StrCount, x64.RAX)
	a.AddImm(x64.RSI, strHead) // copy destination

	// Copy two runs, byte by byte. The lengths are in the object's own slots; fetch the next one after copying each run.
	for _, which := range []int{0, 1} {
		b.get(x64.RDI, which)
		a.MovLoad(x64.RCX, x64.RDI, StrBytes)
		a.AddImm(x64.RDI, strHead)
		one := b.label()
		skip := b.label()
		a.Mark(one)
		a.Test(x64.RCX, x64.RCX)
		a.Jcc(x64.E, skip)
		a.MovZX8(x64.RAX, x64.RDI, 0)
		a.MovStore8(x64.RSI, 0, x64.RAX)
		a.AddImm(x64.RDI, 1)
		a.AddImm(x64.RSI, 1)
		a.AddImm(x64.RCX, -1)
		a.Jmp(one)
		a.Mark(skip)
	}

	b.get(x64.RAX, 4) // return the first slot of the new object: the position holding the byte count
	b.epilogue()
}

// @list_new (rcx = element count, rdx = runtime type tag): returns rax = a new list handle. The
// shape is "how many 8 + capacity 8 + data block address 8 + mutation count 8" laid out in the
// data block, every slot 8 bytes (a narrow element still fills a slot, so a container has one
// and only one way to move). The runtime type tag comes from the caller: the numbering rule exists in
// one place only (the lowering side) and the runtime invents no second one. The data block's
// own header carries runtime type tag 0 - it is not an object, just a raw buffer.
func listNew(b *rt) {
	a := b.a
	b.prologue()
	b.put(0, x64.RCX) // count
	b.put(1, x64.RDX) // runtime type tag

	// The container header never carries the string producer tag: @alloc would stamp the
	// block RefTag and write a reference count into cData. A text list is tagString;
	// every other list passes tagList.
	b.get(x64.RDX, 1)
	a.MovImm(x64.R8, tagStringRC)
	notRC := b.label()
	a.Cmp(x64.RDX, x64.R8)
	a.Jcc(x64.NE, notRC)
	a.MovImm(x64.RDX, tagString)
	a.Mark(notRC)
	b.put(1, x64.RDX)

	// capacity first takes the larger of count and minCap: even an empty list needs somewhere writable.
	b.get(x64.RAX, 0)
	a.CmpImm(x64.RAX, minCap)
	big := b.label()
	a.Jcc(x64.AE, big)
	a.MovImm(x64.RAX, minCap)
	a.Mark(big)
	b.put(2, x64.RAX) // capacity

	a.MovImm(x64.R8, 8)
	a.Imul(x64.RAX, x64.R8)
	a.Mov(x64.RCX, x64.RAX)
	a.MovImm(x64.RDX, 0)
	b.call("@alloc")
	b.put(3, x64.RAX) // data block

	a.MovImm(x64.RCX, cObjSz)
	b.get(x64.RDX, 1)
	b.call("@alloc")
	b.put(4, x64.RAX) // container object

	b.get(x64.RDI, 4)
	b.get(x64.RAX, 0)
	a.MovStore(x64.RDI, cLen, x64.RAX)
	b.get(x64.RAX, 2)
	a.MovStore(x64.RDI, cCap, x64.RAX)
	b.get(x64.RAX, 3)
	a.MovStore(x64.RDI, cData, x64.RAX)
	a.Xor(x64.RAX, x64.RAX)
	a.MovStore(x64.RDI, cVer, x64.RAX)
	a.Mov(x64.RAX, x64.RDI)
	b.epilogue()
}

// @list_add (rcx = handle, rdx = the element): append one slot at the tail, doubling and
// moving first when capacity runs out. After the move the old data block is returned to the
// heap (@free), and a successful append advances the mutation counter so an iteration in
// progress meets code 10033 on its next round.
func listAdd(b *rt) {
	a := b.a
	b.prologue()
	b.put(0, x64.RCX)
	b.put(1, x64.RDX)

	have := b.label()
	b.get(x64.RDI, 0)
	a.MovLoad(x64.RAX, x64.RDI, cLen)
	a.MovLoad(x64.R8, x64.RDI, cCap)
	a.Cmp(x64.RAX, x64.R8)
	a.Jcc(x64.B, have)

	// Full: double the capacity, allocate a new block, move the whole old run across, and replace the two values in the handle.
	// the old run has no owner after the swap (a traversal in progress will throw 10033 on the next round via the "number of changes"),
	// so return it to the heap right after the tail - this used to be a known waste where it should have been returned.
	b.get(x64.RAX, 0)
	a.MovLoad(x64.RAX, x64.RAX, cData)
	b.put(4, x64.RAX) // old data block, returned at the end
	b.get(x64.RAX, 0)
	a.MovLoad(x64.RAX, x64.RAX, cCap)
	a.Add(x64.RAX, x64.RAX)
	b.put(2, x64.RAX)
	a.MovImm(x64.R8, 8)
	a.Imul(x64.RAX, x64.R8)
	a.Mov(x64.RCX, x64.RAX)
	a.MovImm(x64.RDX, 0)
	b.call("@alloc")
	b.put(3, x64.RAX)

	b.get(x64.R11, 0)
	a.MovLoad(x64.R9, x64.R11, cLen) // slots left to move
	a.MovLoad(x64.RSI, x64.R11, cData)
	b.get(x64.RDI, 3) // new block
	step := b.label()
	done := b.label()
	a.Mark(step)
	a.Test(x64.R9, x64.R9)
	a.Jcc(x64.E, done)
	a.MovLoad(x64.RAX, x64.RSI, 0)
	a.MovStore(x64.RDI, 0, x64.RAX)
	a.AddImm(x64.RSI, 8)
	a.AddImm(x64.RDI, 8)
	a.AddImm(x64.R9, -1)
	a.Jmp(step)
	a.Mark(done)

	b.get(x64.RDI, 0)
	b.get(x64.RAX, 2)
	a.MovStore(x64.RDI, cCap, x64.RAX)
	b.get(x64.RAX, 3)
	a.MovStore(x64.RDI, cData, x64.RAX)
	b.get(x64.RCX, 4)
	b.call("@free") // old data block returned to the heap: the next add in this bin can take it straight back

	a.Mark(have)
	// tail slot = data block + existing count*8, write into it, then push the count and the change count one position each.
	b.get(x64.RDI, 0)
	a.MovLoad(x64.RAX, x64.RDI, cLen)
	a.MovImm(x64.R8, 8)
	a.Imul(x64.RAX, x64.R8)
	a.MovLoad(x64.RSI, x64.RDI, cData)
	a.Add(x64.RSI, x64.RAX)
	b.get(x64.RDX, 1)
	a.MovStore(x64.RSI, 0, x64.RDX)
	a.MovLoad(x64.RAX, x64.RDI, cLen)
	a.AddImm(x64.RAX, 1)
	a.MovStore(x64.RDI, cLen, x64.RAX)
	a.MovLoad(x64.RAX, x64.RDI, cVer)
	a.AddImm(x64.RAX, 1)
	a.MovStore(x64.RDI, cVer, x64.RAX)
	b.epilogue()
}

// @list_at (rcx = handle, rdx = index): returns rax = the address of that position and
// throws code 10031 on the spot for out of range. Only an address is handed out, never
// a value, because reading, writing and taking out all three must pass the same bounds check:
// lowering emits Load/Store from that address, so the check is not written three times. A
// negative index and one past the length take the same code.
func listAt(b *rt) {
	a := b.a
	b.prologue()
	b.put(0, x64.RCX)
	b.put(1, x64.RDX)

	b.get(x64.RAX, 1)
	bad := b.label()
	ok := b.label()
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.S, bad)
	b.get(x64.RDI, 0)
	a.MovLoad(x64.R8, x64.RDI, cLen)
	a.Cmp(x64.RAX, x64.R8)
	a.Jcc(x64.B, ok)
	a.Mark(bad)
	b.throwWith(codeIndex, "sIndex")
	a.Mark(ok)
	a.MovImm(x64.R9, 8)
	a.Imul(x64.RAX, x64.R9)
	a.MovLoad(x64.RSI, x64.RDI, cData)
	a.Add(x64.RSI, x64.RAX)
	a.Mov(x64.RAX, x64.RSI)
	b.epilogue()
}

// @list_touch (rcx = handle): advance the mutation counter and return nothing. Writing into
// a position that already holds something now dismantles the value being replaced, and an
// iteration over this list holds a READ-ONLY BORROW - borrowed precisely from
// the old block in that position. Previously only @list_add advanced this counter (only add and
// remove counted as mutation); with the old value being dismantled, an overwrite became the
// kind of mutation that lets a live borrow read dismantled memory, so the counter advances here
// too: the loop in progress meets code 10033 on its next round instead of continuing after its
// borrow was dismantled.
func listTouch(b *rt) {
	a := b.a
	b.prologue()
	b.put(0, x64.RCX)
	b.get(x64.RDI, 0)
	a.MovLoad(x64.RAX, x64.RDI, cVer)
	a.AddImm(x64.RAX, 1)
	a.MovStore(x64.RDI, cVer, x64.RAX)
	b.epilogue()
}

// @str_eq (rcx = text a, rdx = text b): returns rax = 1 or 0, compared by CONTENT -
// string equality looks at content.
func strEq(b *rt) {
	a := b.a
	b.prologue()
	yes := b.label()
	no := b.label()
	differ := b.label()
	top := b.label()

	a.Cmp(x64.RCX, x64.RDX)
	a.Jcc(x64.NE, differ)
	// same handle; both null still counts as the same
	a.MovImm(x64.RAX, 1)
	b.epilogue()

	a.Mark(differ)
	a.Test(x64.RCX, x64.RCX)
	a.Jcc(x64.E, no)
	a.Test(x64.RDX, x64.RDX)
	a.Jcc(x64.E, no)

	a.MovLoad(x64.R9, x64.RCX, StrBytes)
	a.MovLoad(x64.R8, x64.RDX, StrBytes)
	a.Cmp(x64.R9, x64.R8)
	a.Jcc(x64.NE, no)

	a.LeaMem(x64.RSI, x64.RCX, strHead)
	a.LeaMem(x64.RDI, x64.RDX, strHead)
	a.Mark(top)
	a.Test(x64.R9, x64.R9)
	a.Jcc(x64.E, yes)
	a.MovZX8(x64.RAX, x64.RSI, 0)
	a.MovZX8(x64.RDX, x64.RDI, 0)
	a.Cmp(x64.RAX, x64.RDX)
	a.Jcc(x64.NE, no)
	a.AddImm(x64.RSI, 1)
	a.AddImm(x64.RDI, 1)
	a.AddImm(x64.R9, -1)
	a.Jmp(top)

	a.Mark(yes)
	a.MovImm(x64.RAX, 1)
	b.epilogue()
	a.Mark(no)
	a.Xor(x64.RAX, x64.RAX)
	b.epilogue()
}

// @list_remove (rcx = handle, rdx = the element, r8 = how equality is decided): delete the
// first position that compares equal and shift everything after it one slot left. Not finding
// it returns unchanged and throws nothing - the language rule only says "remove one element"
// and never defines what an absent one means. r8 is chosen by lowering from the element type: 0
// compares the 64 bits themselves (integer family, enums, handles by identity), 1 goes through
// @str_eq comparing text by content. A float cannot be a key, so it never reaches this. It
// returns the handle of the entry that was removed (0 if nothing was removed): that position is
// about to be overwritten by the one behind it, after which no name in the language points at
// it, and the runtime has no runtime type descriptor table to dismantle it, so lowering is handed it and
// dismantles by element shape. After the shift, the tail still holds a second handle to the
// last element: decrementing the length puts it off the books, but it points at the same block
// as an entry still on the books, and dismantling it would dismantle the live one - so it is
// only zeroed (a value has exactly one holder at any moment).
func listRemove(b *rt) {
	listRemoveCore(b, false)
}

// @list_remove_flag does exactly what @list_remove does, except that it answers 1/0
// (removed / not found). When the element is a value type (int, float, boolean, enum, unicode)
// the removed value itself may be 0, indistinguishable from "nothing removed"; such an element
// owns nothing to dismantle, so this entry point asks the question directly.
func listRemoveFlag(b *rt) {
	listRemoveCore(b, true)
}

func listRemoveCore(b *rt, wantFlag bool) {
	const kRemoved = 5 // the handle removed, kept for the return at the end
	a := b.a
	b.prologue()
	b.put(0, x64.RCX)
	b.put(1, x64.RDX)
	b.put(2, x64.R8)

	b.get(x64.RDI, 0)
	a.MovLoad(x64.R9, x64.RDI, cLen) // slots left to examine
	a.MovLoad(x64.RSI, x64.RDI, cData)
	find := b.label()
	found := b.label()
	notFound := b.label()
	numWay := b.label()
	step := b.label()
	a.Mark(find)
	a.Test(x64.R9, x64.R9)
	a.Jcc(x64.E, notFound)
	a.MovLoad(x64.RAX, x64.RSI, 0)
	b.get(x64.R8, 2)
	a.Test(x64.R8, x64.R8)
	// The mode follows the same rule as @key_eq: 0 compares the 64 bits, 1 compares text content (the lowering side sends keyMode/list.remove
	// this way). Previously this one had the direction backwards - a list comparing text took the numeric branch (hit only when handles were identical),
	// and a list comparing numbers went through @str_eq (reading an integer as a pointer, sometimes crashing, sometimes reading other bytes).
	a.Jcc(x64.E, numWay)
	// Compare text by content: the cursor and remaining count must survive a call, so park them in local slots first
	b.put(3, x64.RSI)
	b.put(4, x64.R9)
	a.Mov(x64.RCX, x64.RAX)
	b.get(x64.RDX, 1)
	b.call("@str_eq")
	b.get(x64.RSI, 3)
	b.get(x64.R9, 4)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.NE, found)
	a.Jmp(step)

	a.Mark(numWay)
	b.get(x64.RDX, 1)
	a.Cmp(x64.RAX, x64.RDX)
	a.Jcc(x64.E, found)

	a.Mark(step)
	a.AddImm(x64.RSI, 8)
	a.AddImm(x64.R9, -1)
	a.Jmp(find)

	a.Mark(found)
	// store the handle at the matched position first, to return at the end for lowering-side destruction
	a.MovLoad(x64.RAX, x64.RSI, 0)
	b.put(kRemoved, x64.RAX)
	// the match is in RSI, with R9-1 slots after it, each shifted one position forward.
	a.AddImm(x64.R9, -1)
	a.Mov(x64.RDI, x64.RSI)
	a.AddImm(x64.RSI, 8)
	shrink := b.label()
	nada := b.label()
	a.Test(x64.R9, x64.R9)
	a.Jcc(x64.E, nada)
	a.Mark(shrink)
	a.MovLoad(x64.RAX, x64.RSI, 0)
	a.MovStore(x64.RDI, 0, x64.RAX)
	a.AddImm(x64.RSI, 8)
	a.AddImm(x64.RDI, 8)
	a.AddImm(x64.R9, -1)
	a.Test(x64.R9, x64.R9)
	a.Jcc(x64.NE, shrink)
	a.Mark(nada)

	b.get(x64.RDI, 0)
	a.MovLoad(x64.RAX, x64.RDI, cLen)
	a.AddImm(x64.RAX, -1)
	// Before reducing the length, clear the tail position: that position and the new last position point at the same block
	b.get(x64.RSI, 0)
	a.MovLoad(x64.RSI, x64.RSI, cData)
	a.ShlImm(x64.RAX, 3)
	a.Add(x64.RSI, x64.RAX)
	a.Xor(x64.RCX, x64.RCX)
	a.MovStore(x64.RSI, 0, x64.RCX)

	b.get(x64.RDI, 0)
	a.MovLoad(x64.RAX, x64.RDI, cLen)
	a.AddImm(x64.RAX, -1)
	a.MovStore(x64.RDI, cLen, x64.RAX)
	a.MovLoad(x64.RAX, x64.RDI, cVer)
	a.AddImm(x64.RAX, 1)
	a.MovStore(x64.RDI, cVer, x64.RAX)
	if wantFlag {
		a.MovImm(x64.RAX, 1)
	} else {
		b.get(x64.RAX, kRemoved)
	}
	b.epilogue()

	a.Mark(notFound)
	a.Xor(x64.RAX, x64.RAX)
	b.epilogue()
}

// @state_init prepares this thread's runtime state block: it returns the block's start in
// rax and sets R12 to it. Three steps. TlsAlloc asks for a slot number, kept in the static
// `tlsIdx` - the operating system hands slot numbers out per program, not per thread, so that one
// cell needs no block. Then one block of stateBlock.bytes - the total stateCells computes - comes
// straight from the operating system, and finally the block is registered in that slot so this
// thread can find it again. Every cell starts at zero because freshly committed pages are zero.
//
// This block does not go through @alloc. It is a part of the thread, not an object in the nf
// program: no header, no free list, and it is not counted in the heap's two numbers
// (heapCur - heapFrom). The third reason is size: it is far bigger than the heap's first arena,
// and counting it would make every document about memory and every leak test carry a fixed
// 186,648 bytes. The case where VirtualAlloc cannot hand out the block is a case where this
// thread has no state block yet and the runtime has no sentence to print: that branch just sets
// exit code 1 and ends the process (the same code an uncaught 10091 gives), and measurement
// never reaches it.
//
// Only the opening step and segment 5's worker start call it. After one call R12 stays valid for
// the rest of that thread: no runtime routine or user function touches it, and the Windows calling
// convention has callees preserve it.
func stateInit(b *rt) {
	a := b.a
	b.prologue()
	b.impCall("TlsAlloc")
	a.MovZX32Reg(x64.RAX) // the slot number is a 32-bit unsigned value: clear the upper half before recording it
	b.storeCell(x64.RAX, "tlsIdx")
	a.Xor(x64.RCX, x64.RCX)              // start chosen by the system
	a.MovImm(x64.RDX, stateBlock.bytes)  // size
	a.MovImm(x64.R8, allocCommitReserve) // MEM_COMMIT | MEM_RESERVE
	a.MovImm(x64.R9, pageReadWrite)      // read/write
	b.impCall("VirtualAlloc")
	bare := b.label()
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, bare)
	a.Mov(x64.R12, x64.RAX)
	b.loadCell(x64.RCX, "tlsIdx")
	a.Mov(x64.RDX, x64.R12)
	b.impCall("TlsSetValue")
	// Reserve the emergency stack while there is still plenty of stack. Its layout matches
	// @buf_ensure (capacity before the data pointer) so @buf_release can return it too.
	a.Xor(x64.RCX, x64.RCX)
	a.MovImm(x64.RDX, strHead+lineCap+128)
	a.MovImm(x64.R8, allocCommitReserve)
	a.MovImm(x64.R9, pageReadWrite)
	b.impCall("VirtualAlloc")
	noEmergency := b.label()
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, noEmergency)
	a.MovImm(x64.RDX, strHead+lineCap+128)
	a.MovStore(x64.RAX, 0, x64.RDX)
	a.AddImm(x64.RAX, 8)
	b.storeCell(x64.RAX, "emergStack")
	// Preparing a state block means one more live thread: that slot is counted across threads, so it stays in the static section and its increment is atomic
	// (that is what @thread_exit decrements).
	b.leaCell(x64.RCX, "threadCount")
	a.MovImm(x64.RDX, 1)
	a.LockXadd(x64.RCX, 0, x64.RDX)
	a.Mov(x64.RAX, x64.R12)
	b.epilogue()

	// If that block cannot be obtained there is no state block and the runtime cannot produce its "message": same exit code as an uncaught 10091.
	a.Mark(bare)
	a.MovImm(x64.RCX, 1)
	b.impCall("ExitProcess")
	a.Mark(noEmergency)
	a.MovImm(x64.RCX, 1)
	b.impCall("ExitProcess")
}

// @release_begin sets this thread's "currently releasing" mark to 1 and returns the previous
// value in rax. Once that mark moved out of the static cell it guards one thread only:
// release_top puts it down on entry, and the default handler on top reads 1 to see that this pass
// threw while releasing - so it prints and ends without calling release_top a second time. Each
// thread reads its own cell, so one thread's release cannot make another skip its own share. The
// cell needs no atomic access: this thread is the only reader and writer.
func releaseBegin(b *rt) {
	a := b.a
	b.prologue()
	b.loadCell(x64.RAX, "releasing")
	a.MovImm(x64.RCX, 1)
	b.storeCell(x64.RCX, "releasing")
	b.epilogue()
}

// releaseThreadBuffers emits the fixed list of dynamic scratch cells owned by one thread.
// The borrow table is included: it is a heap block too, and after this point no frame of
// this thread can still be holding a borrow.
func releaseThreadBuffers(b *rt) {
	a := b.a
	for _, name := range []string{"wPath", "rdBuf", "aWide", "aBuf", "enumPat", "cvBuf", "procDir", "borrowTable", "emergStack"} {
		b.storageCell(x64.RCX, name)
		b.call("@buf_release")
	}
	// The regular-expression blocks come from @alloc, not @buf_ensure, so they need @free.
	// Leaving them out leaked the three blocks of every short-lived thread that ran a match.
	for _, name := range []string{"rxProg", "rxScr", "rxPar"} {
		b.loadCell(x64.RCX, name)
		b.call("@free")
		a.Xor(x64.RAX, x64.RAX)
		b.storeCell(x64.RAX, name)
	}
	a.Xor(x64.RAX, x64.RAX)
	b.storeCell(x64.RAX, "rxProgCap")
}

// @thread_exit (rcx = exit code, rdx = this thread's own error number) ends this thread.
// This is where "an uncaught throw ends one thread only" lands. Three steps: leave
// the error number in this thread's state block (the value segment 6's wait() reads; a normal end
// leaves 0); take one off the thread count and look at what it was; if others remain, hand over
// this thread's line buffer and ExitThread, while the last thread leaves the whole clean-up to
// @exit (the heap line, that one winsock close, ExitProcess) - so that winsock's clean-up waits
// for the last thread, which is what this branch does.
func threadExit(b *rt) {
	a := b.a
	b.prologue()
	a.MovStore(x64.RBP, -8, x64.RCX)
	b.storeCell(x64.RDX, "threadError")
	b.leaCell(x64.RCX, "threadCount")
	a.MovImm(x64.RDX, -1)
	a.LockXadd(x64.RCX, 0, x64.RDX) // rdx holds the count before exit
	a.MovLoad(x64.RCX, x64.RBP, -8)
	last := b.label()
	a.CmpImm(x64.RDX, 1)
	a.Jcc(x64.E, last)
	releaseThreadBuffers(b)
	b.call("@out_flush") // hand over this thread's unterminated line segment first
	b.impCall("ExitThread")
	a.Mark(last)
	b.call("@exit") // last thread: the one exit shared by all three exit routes
	b.epilogue()
}

// @alloc (rcx = byte count, rdx = runtime type tag): returns rax = the address of the block (its
// header sits before the address). Every allocation carries an 8-byte
// header, its low four bytes the type tag and its high four the size. The size is first rounded
// up to a multiple of 8 so the next object is also 8-byte aligned, and the header records the
// rounded figure. A second floor is applied - the data area is never smaller than 8 bytes -
// because returning a block to the chain writes the next pointer into the first 8 bytes of the
// data area (see freeHeads), and a smaller area has nowhere to hang it. Two sources are tried:
// a ready block in that band of the free list is unlinked and used, otherwise memory is carved
// outward from [heapCur, heapEnd), and if this request does not fit, a new region is asked for
// (at least 1 MiB per request, rounded up to a page; refusing is code 10091). When a
// region is replaced, whatever remains of the old one is wasted - bounded by one whole region -
// which is waste among blocks never returned, far less than the earlier grow-only-never-return
// behaviour. Returned memory is always clean: a new page is already all zero, and a block taken
// off the chain has its data area zeroed before it is handed over. `new C()`'s default values
// rely on exactly this: it came free when memory only grew, but with reuse wired up the zeroing
// has to happen explicitly. The one exception is a tagStringRC request from a real string
// producer: its header is stamped RefTag and [handle+16] is set to one reference, so
// @str_retain and @free can govern the block's lifetime atomically. The plain tagString
// value is also used as a container's "text-key" mode, so it must not trigger this path.
func alloc(b *rt) {
	a := b.a
	b.prologue()
	a.MovStore(x64.RBP, -8, x64.RCX)
	a.MovStore(x64.RBP, -16, x64.RDX)
	b.srwTake("heapLock") // take the lock on entry: everything touched below is part of the shared heap cells
	a.MovLoad(x64.RAX, x64.RBP, -8)
	a.AddImm(x64.RAX, 7)
	a.AndImm(x64.RAX, -8)
	a.CmpImm(x64.RAX, freeMinData)
	wide := b.label()
	a.Jcc(x64.AE, wide)
	a.MovImm(x64.RAX, freeMinData) // round requests under 8 up to 8 so the free list has room for the next cell
	a.Mark(wide)
	// a request that cannot be recorded in the header does not go any further: every later step computes from the number in the header.
	a.MovImm(x64.RDX, headerDataMax)
	over := b.label()
	a.Cmp(x64.RAX, x64.RDX)
	a.Jcc(x64.A, over) // unsigned greater: this request cannot be recorded in that header slot
	a.MovStore(x64.RBP, -8, x64.RAX)
	a.AddImm(x64.RAX, 8) // the 8-byte header is needed in addition to the data
	a.MovStore(x64.RBP, -24, x64.RAX)
	// -64 records whether this request is too large for freeHeads. It is cleared on every
	// entry so that the common tail can charge the oversize counters only for those blocks.
	a.Xor(x64.R8, x64.R8)
	a.MovStore(x64.RBP, -64, x64.R8)

	// Ask the list's bin first. Anything too big for the largest bin (over 512 KiB) goes straight down the bump path.
	a.MovLoad(x64.RAX, x64.RBP, -24)
	a.CmpImm(x64.RAX, freeMaxTotal)
	room := b.label()
	tooBig := b.label()
	a.Jcc(x64.A, tooBig) // unsigned greater: this request is too large, do not touch the list
	b.heapClass()        // r9 = which bin, r8 = that bin's upper bound
	a.ShlImm(x64.R9, 3)
	b.leaCell(x64.RDI, "freeHeads")
	a.Add(x64.RDI, x64.R9)
	a.MovLoad(x64.RDX, x64.RDI, 0)
	a.Test(x64.RDX, x64.RDX)
	a.Jcc(x64.E, room) // that bin is still empty: carve a new one
	// Unlink this position and make the list head its next position
	a.MovLoad(x64.RAX, x64.RDX, 0)
	a.MovStore(x64.RDI, 0, x64.RAX)
	// Clear it: this block's own data size is still in its header (if larger than the request, the excess is cleared too)
	a.MovZX32(x64.RCX, x64.RDX, -4)
	// Bins are bounded by powers of two, so a bin can contain a block smaller than this request (e.g. data 128 and 192 in one bin):
	// such a block could be linked back but cannot satisfy this request. Hang the small block and the whole list back unchanged for a small request, and send this request down the bump path.
	fit := b.label()
	a.MovLoad(x64.RSI, x64.RBP, -8)
	a.Cmp(x64.RCX, x64.RSI)
	a.Jcc(x64.AE, fit)
	a.MovStore(x64.RDI, 0, x64.RDX)
	a.Jmp(room)
	a.Mark(fit)
	// Gate-1: remember the data size actually written in this block's header. When the block is
	// too large to split, the whole block is handed out and that size is bigger than the request;
	// @free charges the whole block back, so @alloc must count the whole block too.
	a.MovStore(x64.RBP, -56, x64.RCX)
	// Split large blocks in two: when the block taken off the list is larger than the request, the old way was to hand over the whole block
	// with the header size unchanged - so when a bin was asked alternately for large and small blocks, the small request took the large block, and the next
	// large request found only a small one on the list, linked it back and bumped, **one extra whole block per round** (measured 32 bytes/round,
	// with no block leaked but the measured level rising each round). Now, if the remainder can hold "an 8-byte header + 8 bytes of data", split it; hang the remaining piece
	// in its own bin; if it cannot be split, hand over the whole block as before (waste <= 16 bytes).
	// Same rule as the check above: **do not hand out the small one, split the large one**.
	split := b.label()
	skip := b.label()
	a.Mov(x64.RAX, x64.RCX)
	a.Sub(x64.RAX, x64.RSI) // remainder = total size of the remaining piece (including its own header)
	a.CmpImm(x64.RAX, freeSplitMin)
	a.Jcc(x64.B, skip)
	a.MovStore(x64.RBP, -32, x64.RAX)
	a.MovStore(x64.RBP, -40, x64.RSI)
	a.Mov(x64.RCX, x64.RSI) // clearing only touches the used block: the remaining piece's header is sitting inside the data area and must not be cleared
	a.Jmp(split)
	a.Mark(skip)
	a.Xor(x64.RAX, x64.RAX)
	a.MovStore(x64.RBP, -32, x64.RAX) // 0 = no split this time, skip the tail section entirely
	a.Mark(split)
	a.Add(x64.RCX, x64.RDX)
	a.Mov(x64.RSI, x64.RDX)
	a.Xor(x64.R8, x64.R8)
	zero := b.label()
	zdone := b.label()
	a.Mark(zero)
	a.Cmp(x64.RSI, x64.RCX)
	a.Jcc(x64.AE, zdone)
	a.MovStore(x64.RSI, 0, x64.R8)
	a.AddImm(x64.RSI, 8)
	a.Jmp(zero)
	a.Mark(zdone)
	// After a split, write both headers properly: change the used block's size to this request's size, and file the remaining piece by its own size
	// into its own bin. A 0 in slot -32 means no split, skip this whole section.
	back := b.label()
	a.MovLoad(x64.RDI, x64.RBP, -32)
	a.Test(x64.RDI, x64.RDI)
	a.Jcc(x64.E, back)
	a.MovLoad(x64.RSI, x64.RBP, -40)   // requested data size
	a.MovStore32(x64.RDX, -4, x64.RSI) // used block: change the size in its header to its own
	a.MovStore(x64.RBP, -56, x64.RSI)  // charge the used half, not the block it was cut from
	a.Add(x64.RSI, x64.RDX)
	a.AddImm(x64.RSI, 8) // data start of the remaining piece (its header is at RSI-8)
	a.Mov(x64.RCX, x64.RDI)
	a.AddImm(x64.RCX, -8) // its data size = total size minus one header
	a.MovStore32(x64.RSI, -4, x64.RCX)
	a.MovImm(x64.RCX, FreeSentinel)
	a.MovStore32(x64.RSI, -8, x64.RCX) // runtime type tag = "on the list", same spelling as @free: a repeat return is a no-op
	a.Mov(x64.RAX, x64.RDI)            // heapClass takes the total size
	b.heapClass()                      // r9 = which bin (only r8/r9 change, other registers kept)
	a.ShlImm(x64.R9, 3)
	b.leaCell(x64.RDI, "freeHeads")
	a.Add(x64.RDI, x64.R9)
	a.MovLoad(x64.RCX, x64.RDI, 0)
	a.MovStore(x64.RSI, 0, x64.RCX) // the next cell is written in the first eight bytes of its data area
	a.MovStore(x64.RDI, 0, x64.RSI)
	a.Mark(back)
	a.MovLoad(x64.RCX, x64.RBP, -16)
	// A tagStringRC request becomes an RC-managed block: the header carries RefTag
	// instead of the plain tag, and the third string-header slot starts at one reference.
	// The data area has already been wiped above, so only the "1" needs writing.
	a.Mov(x64.R8, x64.RCX)
	reusedString := b.label()
	a.CmpImm(x64.RCX, tagStringRC)
	a.Jcc(x64.NE, reusedString)
	a.MovImm(x64.R8, RefTag)
	a.MovImm(x64.R9, 1)
	a.MovStore(x64.RDX, rcOff, x64.R9)
	a.Mark(reusedString)
	a.MovStore32(x64.RDX, -8, x64.R8) // runtime type tag of the used block (when split, the size slot was already set correctly)
	a.MovStore(x64.RBP, -48, x64.RDX) // the release step wipes rdx: park the block in hand in the frame first
	// Gate-1: one more live block, counted under the same lock that protects the list.
	// Both paths (reuse above, fresh bump below) count here, because taking a block off the
	// chain is an allocation just as carving one from the arena is.
	b.loadCell(x64.RAX, "liveBlocks")
	a.AddImm(x64.RAX, 1)
	b.storeCell(x64.RAX, "liveBlocks")
	b.loadCell(x64.RAX, "liveBytes")
	a.MovLoad(x64.RCX, x64.RBP, -56)
	a.Add(x64.RAX, x64.RCX)
	b.storeCell(x64.RAX, "liveBytes")
	b.srwGive("heapLock")
	a.MovLoad(x64.RAX, x64.RBP, -48)
	b.epilogue()

	a.Mark(tooBig)
	a.MovImm(x64.R8, 1)
	a.MovStore(x64.RBP, -64, x64.R8)
	// A block over the largest bin never enters freeHeads, but @free parks it on its own
	// list. Try that list before growing the arena: first fit, unlink, hand the whole
	// block over. Splitting is pointless here - the remainder would still be oversized.
	b.loadCell(x64.RDX, "bigFree")
	a.Xor(x64.RSI, x64.RSI) // predecessor, 0 for the head
	bigWalk := b.label()
	bigTake := b.label()
	bigUnlinked := b.label()
	a.Mark(bigWalk)
	a.Test(x64.RDX, x64.RDX)
	a.Jcc(x64.E, room) // empty, or nothing large enough
	a.MovZX32(x64.RCX, x64.RDX, -4)
	a.Mov(x64.R8, x64.RCX)
	a.AddImm(x64.R8, 8) // total size, header included
	a.MovLoad(x64.RAX, x64.RBP, -24)
	a.Cmp(x64.R8, x64.RAX)
	a.Jcc(x64.AE, bigTake)
	a.Mov(x64.RSI, x64.RDX)
	a.MovLoad(x64.RDX, x64.RDX, 0)
	a.Jmp(bigWalk)
	a.Mark(bigTake)
	a.MovLoad(x64.RAX, x64.RDX, 0)
	a.Test(x64.RSI, x64.RSI)
	bigHead := b.label()
	a.Jcc(x64.E, bigHead)
	a.MovStore(x64.RSI, 0, x64.RAX)
	a.Jmp(bigUnlinked)
	a.Mark(bigHead)
	b.storeCell(x64.RAX, "bigFree")
	a.Mark(bigUnlinked)
	a.MovStore(x64.RBP, -56, x64.RCX) // liveBytes is charged the block's own size
	a.Xor(x64.RAX, x64.RAX)
	a.MovStore(x64.RBP, -32, x64.RAX) // no split
	// The oversize lens counts this block as outstanding, like the bump path does.
	b.loadCell(x64.RAX, "oversizeBlocks")
	a.AddImm(x64.RAX, 1)
	b.storeCell(x64.RAX, "oversizeBlocks")
	b.loadCell(x64.RAX, "oversizeBytes")
	a.Add(x64.RAX, x64.RCX)
	b.storeCell(x64.RAX, "oversizeBytes")
	a.MovLoad(x64.RCX, x64.RBP, -8) // clear the requested part only
	a.Jmp(split)

	a.Mark(room)
	b.loadCell(x64.RSI, "heapCur")
	b.loadCell(x64.RDX, "heapEnd")
	a.MovLoad(x64.RAX, x64.RBP, -24)
	a.Add(x64.RAX, x64.RSI)
	a.Cmp(x64.RAX, x64.RDX)
	bump := b.label()
	a.Jcc(x64.BE, bump)

	// Existing block is not enough: this round needs max(1 MiB, request), then round up to a page.
	a.MovImm(x64.RAX, minChunk)
	a.MovLoad(x64.RDX, x64.RBP, -24)
	a.AddImm(x64.RDX, page-1)
	a.AndImm(x64.RDX, -page)
	a.Cmp(x64.RAX, x64.RDX)
	enough := b.label()
	a.Jcc(x64.AE, enough) // 1 MiB is already no smaller than the request, use it
	a.Mov(x64.RAX, x64.RDX)
	a.Mark(enough)
	a.MovStore(x64.RBP, -32, x64.RAX)

	a.Xor(x64.RCX, x64.RCX)
	a.MovLoad(x64.RDX, x64.RBP, -32)
	a.MovImm(x64.R8, allocCommitReserve)
	a.MovImm(x64.R9, pageReadWrite)
	b.impCall("VirtualAlloc")
	ok := b.label()
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.NE, ok)
	a.Mark(over) // the entry check also lands here: a request that cannot be recorded in the header takes the same exit as out-of-memory
	a.MovImm(x64.RCX, codeNoRoom)
	b.leaCell(x64.RDX, "sOOM")
	// Out of memory does not call @throw: @throw needs the capture chain, and growing that chain needs @alloc, so the two would form a cycle.
	// Put the code and message into this thread's state slots as before, zero the captured entry count, and walk out directly - the screen has only the "error occurred..." line.
	b.storeState(x64.RCX, StThrowCode)
	b.storeState(x64.RDX, StThrowMsg)
	a.Xor(x64.RAX, x64.RAX)
	b.storeState(x64.RAX, StTraceRowsN)
	b.srwGive("heapLock") // release the lock before walking out: @pop_handler on the way calls @free
	b.call("@throw_walk") // uncaught path: print one line, exit code 1
	a.Mark(ok)

	// New block: hand its start to rsi, record the end in heapEnd. heapCur is advanced by the common tail below.
	a.Mov(x64.RSI, x64.RAX)
	a.MovLoad(x64.RDX, x64.RBP, -32)
	a.Add(x64.RDX, x64.RSI)
	b.storeCell(x64.RDX, "heapEnd")
	// record the start of the first block separately: @heap_report's total is computed from it (see the heapFrom entry)
	b.loadCell(x64.RDX, "heapFrom")
	a.Test(x64.RDX, x64.RDX)
	known := b.label()
	a.Jcc(x64.NE, known)
	a.Mov(x64.RDX, x64.RSI)
	b.storeCell(x64.RDX, "heapFrom")
	a.Mark(known)
	a.Jmp(bump)

	a.Mark(bump)
	// rsi is this request's start: write the header, advance the heap pointer past "header + data", and return the address just after the header.
	// Same string initialization as on the reuse path: tagStringRC is replaced by RefTag and RC starts at 1.
	a.MovLoad(x64.RCX, x64.RBP, -16)
	a.Mov(x64.R8, x64.RCX)
	bumpedString := b.label()
	a.CmpImm(x64.RCX, tagStringRC)
	a.Jcc(x64.NE, bumpedString)
	a.MovImm(x64.R8, RefTag)
	a.MovImm(x64.R9, 1)
	a.MovStore(x64.RSI, 8+rcOff, x64.R9)
	a.Mark(bumpedString)
	a.MovStore32(x64.RSI, 0, x64.R8)
	a.MovLoad(x64.RCX, x64.RBP, -8)
	a.MovStore32(x64.RSI, 4, x64.RCX)
	a.MovLoad(x64.RDX, x64.RBP, -24)
	a.Add(x64.RDX, x64.RSI)
	b.storeCell(x64.RDX, "heapCur")
	// Gate-1: the bump path's block carries exactly the requested data size in its header,
	// so that is the figure charged to liveBytes (and later subtracted by @free).
	b.loadCell(x64.RAX, "liveBlocks")
	a.AddImm(x64.RAX, 1)
	b.storeCell(x64.RAX, "liveBlocks")
	b.loadCell(x64.RAX, "liveBytes")
	a.MovLoad(x64.RCX, x64.RBP, -8)
	a.Add(x64.RAX, x64.RCX)
	b.storeCell(x64.RAX, "liveBytes")
	// The oversize lens is charged only for requests that skipped freeHeads. It stays under
	// heapLock, exactly like the live pair above; the request's data size is the same one
	// already charged to liveBytes.
	a.MovLoad(x64.RDX, x64.RBP, -64)
	a.Test(x64.RDX, x64.RDX)
	notOversize := b.label()
	a.Jcc(x64.E, notOversize)
	b.loadCell(x64.RAX, "oversizeBlocks")
	a.AddImm(x64.RAX, 1)
	b.storeCell(x64.RAX, "oversizeBlocks")
	b.loadCell(x64.RAX, "oversizeBytes")
	a.MovLoad(x64.RCX, x64.RBP, -8)
	a.Add(x64.RAX, x64.RCX)
	b.storeCell(x64.RAX, "oversizeBytes")
	a.Mark(notOversize)
	b.srwGive("heapLock") // rsi is callee-saved, so computing the return address after the release works just as well
	a.LeaMem(x64.RAX, x64.RSI, 8)
	b.epilogue()
}

// heapClass folds the "total size including the 8-byte header" in rax into a band number:
// r9 = the band, r8 = that band's ceiling, which the caller compares once more to learn whether
// this allocation is too large for the chain at all. Twelve shift rounds instead of lzcnt/bsr:
// those two instructions' opcode and prefix are the class most likely to carry an encoding
// error on this machine (like ucomisd), and at most a dozen extra instructions per allocation
// buys a place that cannot be wrong.
func (b *rt) heapClass() {
	a := b.a
	power := b.label()
	done := b.label()
	a.CmpImm(x64.RAX, freeExactMax)
	a.Jcc(x64.A, power)
	a.Mov(x64.R8, x64.RAX) // low range: one size per bin, the bound is the size itself
	a.Mov(x64.R9, x64.RAX)
	a.ShrImm(x64.R9, 3)
	a.AddImm(x64.R9, -2) // total size 16 -> bin 0
	a.Jmp(done)
	a.Mark(power)
	a.Xor(x64.R9, x64.R9)
	a.MovImm(x64.R8, 1024)
	a.AddImm(x64.R9, freeExactClasses)
	top := b.label()
	a.Mark(top)
	a.Cmp(x64.R8, x64.RAX)
	a.Jcc(x64.AE, done) // once the bound is no smaller than the request, stop at that bin
	// Advancing past the top would put the bin number outside the freeHeads table,
	// which has only freeClasses entries, and the static cell right after it is the handler chain head - so returning a slightly larger text would overwrite
	// that head with the block address, and the next throw would jump through it (measured: returning a 600 KiB text and then throwing,
	// the OS killed the process with no output at all). Stop instead and let the caller's "too big for the list" case take it.
	a.CmpImm(x64.R9, freeClasses-1)
	a.Jcc(x64.AE, done)
	a.AddImm(x64.R9, 1)
	a.ShlImm(x64.R8, 1)
	a.Jmp(top)
	a.Mark(done)
}

// @free (rcx = the block's address): release one holder and return nothing. Four cases do
// nothing, all by design rather than omission: the handle is empty; the header's size is 0,
// meaning the block is not on the heap (the all-zero placeholder headers in front of each
// static text-pool literal, see internal/codegen/data.go); the header's runtime type tag is
// FreeSentinel, meaning it is already on the chain, so returning it twice is a no-op instead
// of breaking the chain; or the tag is the legacy SharedTag, whose blocks are never returned.
// A RefTag string takes a fifth path: its atomic count is decremented and only the release
// taking it from one to zero links the block back. A block larger than the biggest band
// goes to its own first-fit list. A returned block is NOT zeroed: zeroing is
// the acquiring side's job (@alloc wipes it after unlinking). The reason is that the block
// being released may be large, and writing zeroes into memory nobody will read is pure waste,
// while splitting the two duties also makes the code readable.
func free(b *rt) {
	a := b.a
	b.prologue()
	a.MovStore(x64.RBP, -8, x64.RCX)
	done := b.label()
	a.Test(x64.RCX, x64.RCX)
	a.Jcc(x64.E, done)              // null handle
	a.MovZX32(x64.RAX, x64.RCX, -4) // data size in the header
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, done)
	a.MovZX32(x64.R8, x64.RCX, -8) // runtime type tag in the header
	a.MovImm(x64.R9, FreeSentinel)
	a.Cmp(x64.R8, x64.R9)
	a.Jcc(x64.E, done)
	// A shared block is neither linked nor returned, so this sentence leaves before taking the heap lock.
	a.MovImm(x64.R9, SharedTag)
	a.Cmp(x64.R8, x64.R9)
	a.Jcc(x64.E, done)
	// An RC-managed string drops one reference here. Only the release that moves the
	// count from one to zero returns the block; any other holder's exit is a no-op.
	// The count lives inside the data area, so no heap lock is needed for the decrement.
	plainFree := b.label()
	a.MovImm(x64.R9, RefTag)
	a.Cmp(x64.R8, x64.R9)
	a.Jcc(x64.NE, plainFree)
	a.MovImm(x64.R9, -1)
	a.LockXadd(x64.RCX, rcOff, x64.R9)
	a.CmpImm(x64.R9, 1)
	a.Jcc(x64.NE, done)
	a.Mark(plainFree)
	// Gate-1: the payload size is what @alloc charged; keep it here for the decrement below.
	a.MovStore(x64.RBP, -24, x64.RAX)
	a.AddImm(x64.RAX, 8) // total size
	a.MovStore(x64.RBP, -16, x64.RAX)
	b.srwTake("heapLock")
	a.MovLoad(x64.RCX, x64.RBP, -8)
	a.MovLoad(x64.RAX, x64.RBP, -16)
	b.heapClass()
	a.Cmp(x64.R8, x64.RAX)
	give := b.label()
	overFree := b.label()
	a.Jcc(x64.B, overFree) // too-large bin: no list, cancel only the oversize lens
	a.ShlImm(x64.R9, 3)
	b.leaCell(x64.RDI, "freeHeads")
	a.Add(x64.RDI, x64.R9)
	a.MovLoad(x64.RSI, x64.RDI, 0)
	a.MovStore(x64.RCX, 0, x64.RSI) // the next cell is written in the first eight bytes of the data area; leave the two header slots alone
	a.MovStore(x64.RDI, 0, x64.RCX)
	a.MovImm(x64.R8, FreeSentinel)
	a.MovStore32(x64.RCX, -8, x64.R8)
	// Gate-1: only the release that really links the block cancels the allocation.
	// The early exits all leave the counters alone on purpose:
	//   null / size 0 (literal) / FreeSentinel (already chained, so the first free already
	//   cancelled it) / SharedTag (never owned by this allocator) / RC count > 0 (other
	//   holders remain). A block too large for the bins takes the `overFree` path, which
	//   links it on bigFree and cancels both the live and the oversize counters.
	// rdx/r10/r11 are the caller's values carried across this routine (see
	// TestAllocFreeKeepLockRegisters), so only rax/rcx - both dead here - are used.
	b.loadCell(x64.RAX, "liveBlocks")
	a.AddImm(x64.RAX, -1)
	b.storeCell(x64.RAX, "liveBlocks")
	b.loadCell(x64.RAX, "liveBytes")
	a.MovLoad(x64.RCX, x64.RBP, -24)
	a.Sub(x64.RAX, x64.RCX)
	b.storeCell(x64.RAX, "liveBytes")
	// `give` is the common tail: the chained path falls through here too. Only the
	// dedicated overFree branch is allowed to touch the oversize counters.
	a.Jmp(give)
	a.Mark(overFree)
	// Park the block on the oversized list. Before this list existed the block was dropped
	// here, so a loop that asked for large blocks grew without bound. The header keeps its
	// size and takes FreeSentinel, which makes a second release a no-op.
	a.MovLoad(x64.RAX, x64.RBP, -8)
	b.loadCell(x64.RCX, "bigFree")
	a.MovStore(x64.RAX, 0, x64.RCX)
	b.storeCell(x64.RAX, "bigFree")
	a.MovImm(x64.RCX, FreeSentinel)
	a.MovStore32(x64.RAX, -8, x64.RCX)
	// The oversize lens is no longer charged for it.
	b.loadCell(x64.RAX, "oversizeBlocks")
	a.AddImm(x64.RAX, -1)
	b.storeCell(x64.RAX, "oversizeBlocks")
	b.loadCell(x64.RAX, "oversizeBytes")
	a.MovLoad(x64.RCX, x64.RBP, -24)
	a.Sub(x64.RAX, x64.RCX)
	b.storeCell(x64.RAX, "oversizeBytes")
	// It is reusable now, so it is not live either.
	b.loadCell(x64.RAX, "liveBlocks")
	a.AddImm(x64.RAX, -1)
	b.storeCell(x64.RAX, "liveBlocks")
	b.loadCell(x64.RAX, "liveBytes")
	a.MovLoad(x64.RCX, x64.RBP, -24)
	a.Sub(x64.RAX, x64.RCX)
	b.storeCell(x64.RAX, "liveBytes")
	a.Mark(give)
	b.srwGive("heapLock")
	a.Mark(done)
	b.epilogue()
}

// @str_retain (rcx = a text's address): add one holder to a heap string and return nothing.
// A text is immutable, so a second position holding the same handle adds no second writer;
// the only question left is who releases the block. Each additional holder increments the
// atomic count in [handle+16], and each holder's exit decrements it through @free, so the
// last release is the one that actually returns the block. Three cases do nothing: the handle
// is empty; the header's size is 0 (a text-pool literal, never on the heap); or the header is
// not RefTag (a block whose lifetime is governed elsewhere). The routine throws nothing and
// takes no heap lock - it returns no memory at all.
func strRetain(b *rt) {
	a := b.a
	b.prologue()
	done := b.label()
	a.Test(x64.RCX, x64.RCX)
	a.Jcc(x64.E, done)              // null handle
	a.MovZX32(x64.RAX, x64.RCX, -4) // data size in the header: 0 means that literal
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, done)
	a.MovZX32(x64.R8, x64.RCX, -8) // runtime type tag in the header
	a.MovImm(x64.R9, RefTag)
	a.Cmp(x64.R8, x64.R9)
	a.Jcc(x64.NE, done)
	a.MovImm(x64.R9, 1)
	a.LockXadd(x64.RCX, rcOff, x64.R9)
	a.Mark(done)
	b.epilogue()
}

// @borrow_drop (rcx = entries this frame pushed) is called once at the frame tail and once on
// the unwind path, pulling the table back to where this frame left it. Going below zero cannot
// happen - the count comes from the function being lowered - but if the books were ever wrong the
// clamp keeps a negative index from being used, treating the table as empty.
func borrowDrop(b *rt) {
	a := b.a
	b.prologue()
	done := b.label()
	clamp := b.label()
	b.loadCell(x64.RAX, "borrowTop")
	a.Cmp(x64.RAX, x64.RCX)
	a.Jcc(x64.B, clamp) // fewer than this frame pushed: bad accounting, treat as an empty table
	a.Sub(x64.RAX, x64.RCX)
	b.storeCell(x64.RAX, "borrowTop")
	a.Jmp(done)
	a.Mark(clamp)
	a.Xor(x64.RAX, x64.RAX)
	b.storeCell(x64.RAX, "borrowTop")
	a.Mark(done)
	b.epilogue()
}

// @borrow_add (rcx = the handle handed out) records it in this thread's borrow table. The
// three places that create a borrow call it: an argument, a method receiver, a loop element. A
// null handle is skipped - releasing it is a no-op, so there is nothing to protect. A full table
// grows instead of skipping, because a skipped entry is a missed check. The frame tail subtracts
// the count this frame pushed, so unwinding cleans the table by itself.
//
// Each slot is 16 bytes: the handle, then the position text of the caller that borrowed it. The
// caller's `SetPos` already wrote that text into StThrowAt before the call, and nothing inside
// this frame has had a chance to overwrite it yet, so reading the cell here captures the borrow
// site rather than the later release. @free_guarded hands it to @rethrow on a hit, which makes
// code 10097 say where the loan came from.
func borrowAdd(b *rt) {
	const (
		xHandle = 0
		xFrom   = 1
		xTop    = 2
		xCell   = 3
	)
	a := b.a
	b.prologue()
	done := b.label()
	sized := b.label()
	a.Test(x64.RCX, x64.RCX)
	a.Jcc(x64.E, done)
	b.put(xHandle, x64.RCX)
	b.loadState(x64.RAX, StThrowAt)
	b.put(xFrom, x64.RAX)
	b.loadCell(x64.RAX, "borrowTop")
	b.put(xTop, x64.RAX)
	// @buf_ensure grows only when the request exceeds the recorded capacity, and it
	// stores the request as the new capacity. So ask for the exact size of one more
	// slot when the current capacity already covers it (no growth), and for twice the
	// capacity when the new slot would overflow it. Asking for the doubled size even
	// when the slot fits makes every borrow reallocate and copy the whole table.
	a.Mov(x64.RDX, x64.RAX)
	a.AddImm(x64.RDX, 1)
	a.ShlImm(x64.RDX, 4) // (top + 1) * 16: bytes needed for the new slot
	b.loadCell(x64.R8, "borrowCap")
	a.Test(x64.R8, x64.R8)
	a.Jcc(x64.E, sized)    // no table yet: the needed size is the first request
	a.ShlImm(x64.R8, 4)    // current capacity in bytes
	a.Cmp(x64.R8, x64.RDX) // current capacity vs needed
	a.Jcc(x64.AE, sized)   // capacity covers the slot: keep the exact request, no growth
	a.ShlImm(x64.R8, 1)    // slot does not fit: double the capacity
	a.Mov(x64.RDX, x64.R8)
	a.Mark(sized)
	b.storageCell(x64.RCX, "borrowTable")
	b.put(xCell, x64.RCX)
	b.call("@buf_ensure")
	// RAX is the (possibly new) table address. The cap cell is only a bookkeeping hint;
	// @buf_ensure's header is the authority for the actual capacity.
	b.get(x64.RCX, xCell)
	a.MovLoad(x64.R8, x64.RAX, -8)
	a.ShrImm(x64.R8, 4)
	b.storeCell(x64.R8, "borrowCap")
	b.get(x64.RCX, xTop)
	a.ShlImm(x64.RCX, 4) // borrowSlotBytes == 16 == 1 << 4
	a.Add(x64.RAX, x64.RCX)
	b.get(x64.RDX, xHandle)
	a.MovStore(x64.RAX, 0, x64.RDX)
	b.get(x64.RDX, xFrom)
	a.MovStore(x64.RAX, 8, x64.RDX)
	b.get(x64.RAX, xTop)
	a.AddImm(x64.RAX, 1)
	b.storeCell(x64.RAX, "borrowTop")
	a.Mark(done)
	b.epilogue()
}

// @free_guarded (rcx = the handle being returned) first scans this thread's borrow table and
// only then calls @free. The check cannot live inside @free: @throw_walk and the per-frame
// cleanup release the handler record they just popped, and that release calls @free - throwing
// from inside @free would re-enter the walk and the two would call each other forever. So the
// lowering side retargets the release points to this routine and @free itself stays as it is.
// On a hit the throw goes through @rethrow with the borrow site recorded in the slot, so the
// source position names the call that lent the block out.
// The size in the header is read before the scan: zero means the block is not on the heap at all
// - text baked into the program carries the all-zero placeholder header of the static data
// section. Such an address is never returned by @free, so it does not deserve a "still borrowed"
// complaint: the table can perfectly well hold the same address from a read-only borrow argument, and that is
// the same literal, not the same heap block.
func freeGuarded(b *rt) {
	a := b.a
	b.prologue()
	b.put(0, x64.RCX)
	give := b.label()
	a.Test(x64.RCX, x64.RCX)
	a.Jcc(x64.E, give)
	a.MovZX32(x64.RAX, x64.RCX, -4) // data size in the header: 0 means that literal segment, which is not returned anyway
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, give)
	b.loadCell(x64.RAX, "borrowTop")
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, give)
	b.leaCell(x64.RDI, "borrowTable")
	a.Mov(x64.RSI, x64.RDI)
	a.ShlImm(x64.RAX, 4)
	a.Add(x64.RSI, x64.RAX) // end of table: 16 bytes per slot
	scan := b.label()
	a.Mark(scan)
	a.MovLoad(x64.RDX, x64.RDI, 0)
	a.Cmp(x64.RDX, x64.RCX)
	keep := b.label()
	a.Jcc(x64.E, keep)
	a.AddImm(x64.RDI, borrowSlotBytes)
	a.Cmp(x64.RDI, x64.RSI)
	a.Jcc(x64.B, scan)
	a.Jmp(give)
	a.Mark(keep)
	// RDI is on the matching slot. Hand the recorded call site to @rethrow as the throw's
	// position, so code 10097 names who borrowed the block rather than where it was released.
	a.MovLoad(x64.R8, x64.RDI, 8)
	b.leaCell(x64.RDX, "sBorrowed")
	a.MovImm(x64.RCX, codeBorrowed)
	b.call("@rethrow")
	a.Mark(give)
	b.get(x64.RCX, 0)
	b.call("@free")
	b.epilogue()
}

// @json_shape_fail() throws code 10114 when a write hits a Json of the other shape - an
// array's action on an object, or an object's on an array. The throw lives on the runtime side
// rather than inside the emitted nef.json.* functions, because throwing walks the frame cleanup
// and that ledger is arranged by the lowering for the user's frames; the functions the compiler
// lays out itself hold only a few slots and have no books to unwind. The two borrow-table codes
// (10097, 10098) stay here for the same reason.
func jsonShapeFail(b *rt) {
	b.prologue()
	b.throwWith(codeJsonShape, "sJsonShape")
	b.epilogue()
}

// jsonEnter/jsonLeave wrap the emitted nef.json.* functions in a reentrant lock. Their
// nine shared static slots (cursor, fault position, identity chain) are program-wide, while
// text and class handles may be handed to another thread: two simultaneous parses would read
// each other's cursor and could double-allocate the identity chain. The underlying SRW lock
// stays non-reentrant (see srwTake); reentrancy is tracked in owner/depth so a thread recursing
// through value/object/array only bumps a count while another thread waits on the lock.
func jsonEnter(b *rt) {
	a := b.a
	b.prologue()
	b.srwTake("jsonLock")
	b.impCall("GetCurrentThreadId")
	zeroExtend32(b, 0)
	same, done := b.label(), b.label()
	b.loadCell(x64.RAX, "jsonOwner")
	b.get(x64.RCX, 0)
	a.Cmp(x64.RAX, x64.RCX)
	a.Jcc(x64.E, same)
	b.get(x64.RAX, 0)
	b.storeCell(x64.RAX, "jsonOwner")
	a.MovImm(x64.RAX, 1)
	b.storeCell(x64.RAX, "jsonDepth")
	a.Jmp(done)
	a.Mark(same)
	b.loadCell(x64.RAX, "jsonDepth")
	a.AddImm(x64.RAX, 1)
	b.storeCell(x64.RAX, "jsonDepth")
	a.Mark(done)
	b.srwGive("jsonLock")
	b.epilogue()
}

func jsonLeave(b *rt) {
	a := b.a
	b.prologue()
	b.srwTake("jsonLock")
	b.loadCell(x64.RAX, "jsonDepth")
	a.AddImm(x64.RAX, -1)
	b.storeCell(x64.RAX, "jsonDepth")
	owned := b.label()
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.NE, owned)
	a.Xor(x64.RAX, x64.RAX)
	b.storeCell(x64.RAX, "jsonOwner")
	a.Mark(owned)
	b.srwGive("jsonLock")
	b.epilogue()
}

// @copy_block (rcx = the source block, rdx = bytes to copy): returns rax = a new block. A
// `struct` is a value type but in memory is a whole block (the handle model), so "copy
// it wholesale" must allocate rather than duplicate the handle - two holders of one block would
// mean writing this field changes that one, and the only reason a value type exists would be
// gone. The tag is read off the source's header (the 8-byte header: low four bytes are the
// type tag), so the new block is still the same struct's type and `is`/`as` keep recognising
// it. One byte at a time is enough here: a struct is at most a few dozen bytes while the number
// of copies is what scales, so this is not where to save instructions.
func copyBlock(b *rt) {
	const (
		xSrc  = 0
		xSize = 1
		xNew  = 2
		xI    = 3
	)
	a := b.a
	b.prologue()
	b.put(xSrc, x64.RCX)
	b.put(xSize, x64.RDX)

	a.MovZX32(x64.RDX, x64.RCX, -8) // type tag of the source block
	b.put(4, x64.RDX)
	b.get(x64.RCX, xSize)
	b.get(x64.RDX, 4)
	b.call("@alloc")
	b.put(xNew, x64.RAX)

	a.MovImm(x64.RAX, 0)
	b.put(xI, x64.RAX)
	top := b.label()
	done := b.label()
	a.Mark(top)
	b.get(x64.RAX, xI)
	b.get(x64.RDX, xSize)
	a.Cmp(x64.RAX, x64.RDX)
	a.Jcc(x64.AE, done)
	b.get(x64.RSI, xSrc)
	a.Add(x64.RSI, x64.RAX)
	b.get(x64.RDI, xNew)
	a.Add(x64.RDI, x64.RAX)
	a.MovLoad8(x64.RDX, x64.RSI, 0)
	a.MovStore8(x64.RDI, 0, x64.RDX)
	b.get(x64.RAX, xI)
	a.AddImm(x64.RAX, 1)
	b.put(xI, x64.RAX)
	a.Jmp(top)

	a.Mark(done)
	b.get(x64.RAX, xNew)
	b.epilogue()
}

// @buf_ensure (rcx = address of a pointer cell, rdx = required data bytes) makes sure that
// cell points at a heap block with at least that many bytes. It is used by every former fixed
// scratch buffer: the old bytes are copied into the new block before the old one is returned,
// so a caller holding the pointer only across one call never sees a torn buffer. The pointer
// cell may live in the state block or in the static segment; only its address is needed.
func bufEnsure(b *rt) {
	const (
		xCell = 0
		xReq  = 1
		xOld  = 2
		xCap  = 3
		xBase = 4
		xDst  = 5
		xSrc  = 6
		xI    = 7
	)
	a := b.a
	b.prologue()
	b.put(xCell, x64.RCX)
	b.put(xReq, x64.RDX)
	b.get(x64.RDX, xCell)
	a.MovLoad(x64.RAX, x64.RDX, 0) // the current data pointer, zero before first use
	b.put(xOld, x64.RAX)
	fresh := b.label()
	grow := b.label()
	allocate := b.label()
	store := b.label()
	done := b.label()
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, fresh)

	// An existing block: its capacity is the eight bytes in front of the data.
	a.Mark(grow)
	a.MovLoad(x64.RCX, x64.RAX, -8)
	b.get(x64.RDX, xReq)
	a.Cmp(x64.RCX, x64.RDX)
	a.Jcc(x64.AE, done) // unsigned: enough room already
	b.put(xCap, x64.RCX)
	a.Xor(x64.RCX, x64.RCX)
	a.Jmp(allocate)

	a.Mark(fresh)
	a.Xor(x64.RCX, x64.RCX) // no old bytes to carry forward
	b.put(xCap, x64.RCX)

	a.Mark(allocate)
	// VirtualAlloc, not @alloc: these scratch blocks must not appear in the program's
	// heap bookkeeping, and the growth path must not take the heap lock. The first
	// eight bytes hold the capacity; the returned data pointer begins after them.
	b.get(x64.RDX, xReq)
	a.AddImm(x64.RDX, 8)
	a.MovImm(x64.R8, allocCommitReserve)
	a.MovImm(x64.R9, pageReadWrite)
	b.impCall("VirtualAlloc")
	a.Test(x64.RAX, x64.RAX)
	noMem := b.label()
	a.Jcc(x64.E, noMem)
	b.put(xBase, x64.RAX)
	// Independent scratch accounting: atomic, no heapLock. The growth path must never
	// reach for the allocator's lock, or a thread already holding it would deadlock.
	// The byte charge is the exact VirtualAlloc size: the 8-byte capacity slot plus data.
	b.get(x64.R9, xReq)
	a.AddImm(x64.R9, 8)
	b.leaCell(x64.RCX, "scratchBytes")
	a.LockXadd(x64.RCX, 0, x64.R9)
	a.MovImm(x64.R9, 1)
	b.leaCell(x64.RCX, "scratchBlocks")
	a.LockXadd(x64.RCX, 0, x64.R9)
	b.get(x64.RCX, xReq)
	a.MovStore(x64.RAX, 0, x64.RCX)
	a.AddImm(x64.RAX, 8)
	b.put(xDst, x64.RAX)

	// Copy the old bytes before releasing the old block. Byte-wise is fine: the
	// scratch buffers change size rarely and the largest copy is a long path.
	a.Xor(x64.RAX, x64.RAX)
	b.put(xI, x64.RAX)
	copyTop := b.label()
	copyDone := b.label()
	a.Mark(copyTop)
	b.get(x64.RAX, xI)
	b.get(x64.RDX, xCap)
	a.Cmp(x64.RAX, x64.RDX)
	a.Jcc(x64.AE, copyDone)
	b.get(x64.RSI, xOld)
	a.Add(x64.RSI, x64.RAX)
	b.get(x64.RDI, xDst)
	a.Add(x64.RDI, x64.RAX)
	a.MovLoad8(x64.RDX, x64.RSI, 0)
	a.MovStore8(x64.RDI, 0, x64.RDX)
	b.get(x64.RAX, xI)
	a.AddImm(x64.RAX, 1)
	b.put(xI, x64.RAX)
	a.Jmp(copyTop)
	a.Mark(copyDone)

	b.get(x64.RCX, xOld)
	a.Test(x64.RCX, x64.RCX)
	freeOld := b.label()
	a.Jcc(x64.E, freeOld)
	a.AddImm(x64.RCX, -8)
	a.Xor(x64.RDX, x64.RDX)
	a.MovImm(x64.R8, memRelease)
	b.impCall("VirtualFree")
	// Cancel the old block's charge with the same atomic discipline; the growth path
	// still holds no heap lock here.
	b.get(x64.R9, xCap)
	a.AddImm(x64.R9, 8)
	a.Neg(x64.R9)
	b.leaCell(x64.RCX, "scratchBytes")
	a.LockXadd(x64.RCX, 0, x64.R9)
	a.MovImm(x64.R9, -1)
	b.leaCell(x64.RCX, "scratchBlocks")
	a.LockXadd(x64.RCX, 0, x64.R9)
	a.Mark(freeOld)
	b.get(x64.RAX, xDst)

	a.Mark(store)
	b.get(x64.RCX, xCell)
	a.MovStore(x64.RCX, 0, x64.RAX)
	a.Mark(done)
	b.epilogue()

	a.Mark(noMem)
	a.MovImm(x64.RCX, 1)
	b.impCall("ExitProcess")
}

// @buf_release (rcx = address of a pointer cell) returns the heap block behind that cell and
// clears the cell. Threads call it on the way out; the process calls it for the main thread's
// cells before exiting, so the dynamic buffers do not become a per-thread leak.
func bufRelease(b *rt) {
	a := b.a
	b.prologue()
	a.MovLoad(x64.RDX, x64.RCX, 0)
	done := b.label()
	a.Test(x64.RDX, x64.RDX)
	a.Jcc(x64.E, done)
	// Recover the byte charge before VirtualFree wipes the registers. The emergency
	// stack uses the same capacity-header layout but was allocated by @state_init,
	// not @buf_ensure, so it was never charged and is skipped below by cell address.
	a.MovLoad(x64.R8, x64.RDX, -8)
	a.AddImm(x64.R8, 8)
	a.Neg(x64.R8)
	b.put(1, x64.R8)      // negative xadd delta for scratchBytes
	a.AddImm(x64.RDX, -8) // the VirtualAlloc base is just before the data pointer
	a.Xor(x64.R8, x64.R8)
	a.MovImm(x64.R9, memRelease)
	// RCX still holds the cell address; preserve it across the system call.
	b.put(0, x64.RCX)
	b.impCall("VirtualFree")
	b.get(x64.RCX, 0)
	a.Xor(x64.RDX, x64.RDX)
	a.MovStore(x64.RCX, 0, x64.RDX)
	b.leaState(x64.R9, int32(stateBlock.at["emergStack"]))
	a.Cmp(x64.RCX, x64.R9)
	uncounted := b.label()
	a.Jcc(x64.E, uncounted)
	// Atomic cancellation, no heapLock; pairs with the xadd in @buf_ensure.
	b.get(x64.R8, 1)
	b.leaCell(x64.R9, "scratchBytes")
	a.LockXadd(x64.R9, 0, x64.R8)
	a.MovImm(x64.R8, -1)
	b.leaCell(x64.R9, "scratchBlocks")
	a.LockXadd(x64.R9, 0, x64.R8)
	a.Mark(uncounted)
	a.Mark(done)
	b.epilogue()
}

// copySlot emits "copy one slot and advance the cursors": slot srcIdx of block src into
// slot dstIdx of block dst, then increment each slot named by adv (all three copying
// sites inside @list_sort use this). Only caller-saved registers are used and slot cursors do
// not survive a call, so they are reloaded from their slots before and after each call.
func (b *rt) copySlot(src, srcIdx, dst, dstIdx int, adv ...int) {
	a := b.a
	b.get(x64.RSI, src)
	b.get(x64.RAX, srcIdx)
	a.ShlImm(x64.RAX, 3)
	a.Add(x64.RSI, x64.RAX)
	a.MovLoad(x64.RDX, x64.RSI, 0)
	b.get(x64.RDI, dst)
	b.get(x64.RAX, dstIdx)
	a.ShlImm(x64.RAX, 3)
	a.Add(x64.RDI, x64.RAX)
	a.MovStore(x64.RDI, 0, x64.RDX)
	for _, slot := range adv {
		b.get(x64.RAX, slot)
		a.AddImm(x64.RAX, 1)
		b.put(slot, x64.RAX)
	}
}

// @list_index_of (rcx = handle, rdx = the element, r8 = how equality is decided): returns
// rax = the index of the first equal position, -1 when there is none. Equality follows
// @list_remove's rule: 0 compares the 64 bits themselves (integer family, enums, handles by
// identity), 1 goes through @str_eq comparing text by content. Lowering picks that
// number from the element type, and both routines use the same comparison.
func listIndexOf(b *rt) {
	const (
		qList = 0 // handle
		qVal  = 1 // the item to find
		qMode = 2 // how to compare for equality
		qCur  = 3 // cursor (must survive @str_eq)
		qLeft = 4 // slots remaining
		qBeg  = 5 // data block start, used to compute which slot on a match
	)
	a := b.a
	b.prologue()
	b.put(qList, x64.RCX)
	b.put(qVal, x64.RDX)
	b.put(qMode, x64.R8)

	b.get(x64.RDI, qList)
	a.MovLoad(x64.R9, x64.RDI, cLen)
	a.MovLoad(x64.RSI, x64.RDI, cData)
	b.put(qBeg, x64.RSI)

	find := b.label()
	found := b.label()
	gone := b.label()
	numWay := b.label()
	step := b.label()
	a.Mark(find)
	a.Test(x64.R9, x64.R9)
	a.Jcc(x64.E, gone)
	a.MovLoad(x64.RAX, x64.RSI, 0)
	b.get(x64.R8, qMode)
	a.Test(x64.R8, x64.R8)
	a.Jcc(x64.E, numWay)
	// Compare text by content: park the cursor and remaining count in local slots first, registers are dead after the call
	b.put(qCur, x64.RSI)
	b.put(qLeft, x64.R9)
	a.Mov(x64.RCX, x64.RAX)
	b.get(x64.RDX, qVal)
	b.call("@str_eq")
	b.get(x64.RSI, qCur)
	b.get(x64.R9, qLeft)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.NE, found)
	a.Jmp(step)

	a.Mark(numWay)
	b.get(x64.RDX, qVal)
	a.Cmp(x64.RAX, x64.RDX)
	a.Jcc(x64.E, found)

	a.Mark(step)
	a.AddImm(x64.RSI, 8)
	a.AddImm(x64.R9, -1)
	a.Jmp(find)

	a.Mark(found)
	b.get(x64.RAX, qBeg)
	a.Sub(x64.RSI, x64.RAX) // byte difference
	a.ShrImm(x64.RSI, 3)    // divide by 8 bytes per slot
	a.Mov(x64.RAX, x64.RSI)
	b.epilogue()

	a.Mark(gone)
	a.MovImm(x64.RAX, -1)
	b.epilogue()
}

// @list_sort (rcx = handle, rdx = how to compare): sort in place.
// Comparison has three settings, chosen by lowering from the element type: 0 by the 64 bits
// (int, byte, unicode, signed compare), 1 by text content (@str_cmp), 2 by float (the @f_order
// bit-pattern compare, where NaN is unordered and stays on the left). These three are exactly
// the three routes the language drew for "who may be ordered", so sorting invents no second
// notion of equality or precedence. Bottom-up merge sort: runs of width 1, 2, 4... merged round
// by round, each round copying the merged span back into the data block. One extra N-slot area
// is needed (if it cannot be had, @alloc throws 10091); it does not recurse, so it eats no
// stack. When sorted, the mutation counter advances so an iteration over this container meets
// code 10033 on its next round rather than continuing on the old order.
func listSort(b *rt) {
	const (
		sList  = 0  // handle
		sMode  = 1  // how to compare
		sN     = 2  // slot count
		sBuf   = 3  // N-slot scratch area for the data
		sWidth = 4  // width of the run being merged
		sI     = 5  // start of this round
		sL     = 6  // left-run cursor
		sR     = 7  // right-run cursor
		sLEnd  = 8  // end of the left run
		sREnd  = 9  // end of this merge segment
		sData  = 10 // data block start
		sK     = 11 // where to write into the scratch area, also used when copying back
	)
	a := b.a
	b.prologue()
	b.put(sList, x64.RCX)
	b.put(sMode, x64.RDX)
	b.get(x64.RAX, sList)
	a.MovLoad(x64.RAX, x64.RAX, cLen)
	b.put(sN, x64.RAX)
	a.CmpImm(x64.RAX, 2)
	touch := b.label()
	a.Jcc(x64.B, touch) // a list with fewer than one slot has nothing to sort
	b.get(x64.RAX, sList)
	a.MovLoad(x64.RAX, x64.RAX, cData)
	b.put(sData, x64.RAX)

	// Scratch area: N slots, eight bytes each; it is not an object, so its header's runtime type tag is 0
	b.get(x64.RCX, sN)
	a.MovImm(x64.R8, 8)
	a.Imul(x64.RCX, x64.R8)
	a.MovImm(x64.RDX, 0)
	b.call("@alloc")
	b.put(sBuf, x64.RAX)

	a.MovImm(x64.RAX, 1)
	b.put(sWidth, x64.RAX)

	outer := b.label()
	outerDone := b.label()
	run := b.label()
	runDone := b.label()
	merge := b.label()
	takeLeft := b.label()
	takeRight := b.label()
	copyLeft := b.label()
	copyRight := b.label()
	runNext := b.label()
	cpTop := b.label()
	cpDone := b.label()
	numCmp := b.label()
	fltCmp := b.label()

	a.Mark(outer)
	b.get(x64.RAX, sWidth)
	b.get(x64.RDX, sN)
	a.Cmp(x64.RAX, x64.RDX)
	a.Jcc(x64.AE, outerDone)
	a.Xor(x64.RAX, x64.RAX)
	b.put(sI, x64.RAX)

	// one segment of one round: left [i, min(i+width, n)), right [r, min(r+width, n))
	a.Mark(run)
	b.get(x64.RAX, sI)
	b.get(x64.RDX, sN)
	a.Cmp(x64.RAX, x64.RDX)
	a.Jcc(x64.AE, runDone)
	b.get(x64.RAX, sI)
	b.put(sL, x64.RAX)
	b.get(x64.RAX, sI)
	b.get(x64.RDX, sWidth)
	a.Add(x64.RAX, x64.RDX)
	b.get(x64.RDX, sN)
	a.Cmp(x64.RAX, x64.RDX)
	lessR := b.label()
	a.Jcc(x64.B, lessR)
	b.get(x64.RAX, sN)
	a.Mark(lessR)
	b.put(sR, x64.RAX)
	b.put(sLEnd, x64.RAX)
	b.get(x64.RDX, sWidth)
	a.Add(x64.RAX, x64.RDX)
	b.get(x64.RDX, sN)
	a.Cmp(x64.RAX, x64.RDX)
	lessE := b.label()
	a.Jcc(x64.B, lessE)
	b.get(x64.RAX, sN)
	a.Mark(lessE)
	b.put(sREnd, x64.RAX)
	b.get(x64.RAX, sI)
	b.put(sK, x64.RAX)

	// while both runs still have items, copy the smaller; on a tie copy the left one (this version uses a stable sort)
	a.Mark(merge)
	b.get(x64.RAX, sL)
	b.get(x64.RDX, sLEnd)
	a.Cmp(x64.RAX, x64.RDX)
	a.Jcc(x64.AE, copyRight)
	b.get(x64.RAX, sR)
	b.get(x64.RDX, sREnd)
	a.Cmp(x64.RAX, x64.RDX)
	a.Jcc(x64.AE, copyLeft)
	// RCX = current position in the right run, RDX = current position in the left run: take from the right only when "right < left"
	b.get(x64.RSI, sData)
	b.get(x64.RAX, sR)
	a.ShlImm(x64.RAX, 3)
	a.Add(x64.RSI, x64.RAX)
	a.MovLoad(x64.RCX, x64.RSI, 0)
	b.get(x64.RDI, sData)
	b.get(x64.RAX, sL)
	a.ShlImm(x64.RAX, 3)
	a.Add(x64.RDI, x64.RAX)
	a.MovLoad(x64.RDX, x64.RDI, 0)
	b.get(x64.R8, sMode)
	a.Test(x64.R8, x64.R8)
	a.Jcc(x64.E, numCmp)
	a.CmpImm(x64.R8, 1)
	a.Jcc(x64.NE, fltCmp)
	b.call("@str_cmp") // A=right, B=left: a return of -1 means the right-run item comes first
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.S, takeRight)
	a.Jmp(takeLeft)

	a.Mark(numCmp)
	a.Cmp(x64.RCX, x64.RDX)
	a.Jcc(x64.S, takeRight) // signed: right < left
	a.Jmp(takeLeft)

	a.Mark(fltCmp)
	b.call("@f_order") // mask 1=less, 2=equal, 4=greater, 0=unordered (NaN stays on the left)
	a.AndImm(x64.RAX, 1)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.NE, takeRight)
	a.Jmp(takeLeft)

	// Copy one into the scratch area: from slot S of the data block to slot K, then advance S one position
	a.Mark(takeLeft)
	b.copySlot(sData, sL, sBuf, sK, sL, sK)
	a.Jmp(merge)
	a.Mark(takeRight)
	b.copySlot(sData, sR, sBuf, sK, sR, sK)
	a.Jmp(merge)

	a.Mark(copyLeft)
	b.copySlot(sData, sL, sBuf, sK, sL, sK)
	b.get(x64.RAX, sL)
	b.get(x64.RDX, sLEnd)
	a.Cmp(x64.RAX, x64.RDX)
	a.Jcc(x64.B, copyLeft)
	a.Jmp(runNext)
	a.Mark(copyRight)
	b.copySlot(sData, sR, sBuf, sK, sR, sK)
	b.get(x64.RAX, sR)
	b.get(x64.RDX, sREnd)
	a.Cmp(x64.RAX, x64.RDX)
	a.Jcc(x64.B, copyRight)

	// this segment is merged: copy scratch [i, rend) back into the data block, the next segment starts at rend
	a.Mark(runNext)
	b.get(x64.RAX, sI)
	b.put(sK, x64.RAX)
	a.Mark(cpTop)
	b.get(x64.RAX, sK)
	b.get(x64.RDX, sREnd)
	a.Cmp(x64.RAX, x64.RDX)
	a.Jcc(x64.AE, cpDone)
	b.copySlot(sBuf, sK, sData, sK, sK)
	a.Jmp(cpTop)
	a.Mark(cpDone)
	b.get(x64.RAX, sREnd)
	b.put(sI, x64.RAX)
	a.Jmp(run)

	a.Mark(runDone)
	b.get(x64.RAX, sWidth)
	a.Add(x64.RAX, x64.RAX)
	b.put(sWidth, x64.RAX)
	a.Jmp(outer)

	a.Mark(outerDone)
	b.get(x64.RCX, sBuf)
	b.call("@free")
	a.Mark(touch)
	b.get(x64.RCX, sList)
	b.call("@list_touch")
	b.epilogue()
}

// @list_sort_by (rcx = handle, rdx = comparator address, r8 = whether the element is a
// float): sort in place by the comparator using stable bottom-up merge sort (O(N log N)).
// The comparator is fn(T,T):int: negative puts the first argument first, positive the second,
// zero keeps the original order. Every comparison crosses into user code, so cursors live in
// the frame and are reloaded after the call; an element occupies exactly 8 bytes in a slot -
// text, class, containers and Json hand over a handle, a value type hands over the value itself.
// For a float element the comparator's parameters travel in xmm0/xmm1 (the same placement as a
// direct call); the third argument is the switch for that. An abandon handler frees the scratch
// buffer if the comparator throws mid-sort. When done, the mutation counter advances for the
// same reason as @list_sort.
func listSortBy(b *rt) {
	const (
		gList  = 0  // handle
		gFn    = 1  // comparator address
		gFloat = 2  // 1 = elements are float values
		gN     = 3  // slot count
		gBuf   = 4  // N-slot scratch area
		gWidth = 5  // width of the run being merged
		gI     = 6  // start of this round
		gL     = 7  // left-run cursor
		gR     = 8  // right-run cursor
		gLEnd  = 9  // end of the left run
		gREnd  = 10 // end of this merge segment
		gData  = 11 // data block start
		gK     = 12 // scratch write / copy-back cursor
		// Slots 13..17 ([rbp-144 .. rbp-104]) hold the 40-byte abandon handler record.
		hndOff = -144
	)
	a := b.a
	b.prologue()
	b.put(gList, x64.RCX)
	b.put(gFn, x64.RDX)
	b.put(gFloat, x64.R8)
	b.get(x64.RAX, gList)
	a.MovLoad(x64.RAX, x64.RAX, cLen)
	b.put(gN, x64.RAX)
	a.CmpImm(x64.RAX, 2)
	touch := b.label()
	a.Jcc(x64.B, touch)
	b.get(x64.RAX, gList)
	a.MovLoad(x64.RAX, x64.RAX, cData)
	b.put(gData, x64.RAX)

	// Allocate N-slot scratch buffer (8 bytes per slot, type tag 0).
	b.get(x64.RCX, gN)
	a.MovImm(x64.R8, 8)
	a.Imul(x64.RCX, x64.R8)
	a.MovImm(x64.RDX, 0)
	b.call("@alloc")
	b.put(gBuf, x64.RAX)

	onThrow := b.label()
	a.LeaLabel(x64.RCX, onThrow)
	a.LeaMem(x64.RDX, x64.RBP, hndOff)
	b.call("@push_abandon")

	a.MovImm(x64.RAX, 1)
	b.put(gWidth, x64.RAX)

	outer := b.label()
	outerDone := b.label()
	run := b.label()
	runDone := b.label()
	merge := b.label()
	takeLeft := b.label()
	takeRight := b.label()
	copyLeft := b.label()
	copyRight := b.label()
	runNext := b.label()
	cpTop := b.label()
	cpDone := b.label()
	numCall := b.label()
	doCall := b.label()

	a.Mark(outer)
	b.get(x64.RAX, gWidth)
	b.get(x64.RDX, gN)
	a.Cmp(x64.RAX, x64.RDX)
	a.Jcc(x64.AE, outerDone)
	a.Xor(x64.RAX, x64.RAX)
	b.put(gI, x64.RAX)

	// One segment of one round: left [i, min(i+width, n)), right [r, min(r+width, n)).
	a.Mark(run)
	b.get(x64.RAX, gI)
	b.get(x64.RDX, gN)
	a.Cmp(x64.RAX, x64.RDX)
	a.Jcc(x64.AE, runDone)
	b.get(x64.RAX, gI)
	b.put(gL, x64.RAX)
	b.get(x64.RAX, gI)
	b.get(x64.RDX, gWidth)
	a.Add(x64.RAX, x64.RDX)
	b.get(x64.RDX, gN)
	a.Cmp(x64.RAX, x64.RDX)
	lessR := b.label()
	a.Jcc(x64.B, lessR)
	b.get(x64.RAX, gN)
	a.Mark(lessR)
	b.put(gR, x64.RAX)
	b.put(gLEnd, x64.RAX)
	b.get(x64.RDX, gWidth)
	a.Add(x64.RAX, x64.RDX)
	b.get(x64.RDX, gN)
	a.Cmp(x64.RAX, x64.RDX)
	lessE := b.label()
	a.Jcc(x64.B, lessE)
	b.get(x64.RAX, gN)
	a.Mark(lessE)
	b.put(gREnd, x64.RAX)
	b.get(x64.RAX, gI)
	b.put(gK, x64.RAX)

	// Merge left and right runs stably: take from right only when cmp(left, right) > 0.
	a.Mark(merge)
	b.get(x64.RAX, gL)
	b.get(x64.RDX, gLEnd)
	a.Cmp(x64.RAX, x64.RDX)
	a.Jcc(x64.AE, copyRight)
	b.get(x64.RAX, gR)
	b.get(x64.RDX, gREnd)
	a.Cmp(x64.RAX, x64.RDX)
	a.Jcc(x64.AE, copyLeft)

	b.get(x64.RSI, gData)
	b.get(x64.RAX, gL)
	a.ShlImm(x64.RAX, 3)
	a.Add(x64.RSI, x64.RAX)
	a.MovLoad(x64.RCX, x64.RSI, 0)
	b.get(x64.RDI, gData)
	b.get(x64.RAX, gR)
	a.ShlImm(x64.RAX, 3)
	a.Add(x64.RDI, x64.RAX)
	a.MovLoad(x64.RDX, x64.RDI, 0)
	b.get(x64.R8, gFloat)
	a.Test(x64.R8, x64.R8)
	a.Jcc(x64.E, numCall)
	a.MovsdFromGPR(0, x64.RCX)
	a.MovsdFromGPR(1, x64.RDX)
	a.Jmp(doCall)
	a.Mark(numCall)
	a.Mark(doCall)
	b.get(x64.R11, gFn)
	a.CallReg(x64.R11)
	a.CmpImm(x64.RAX, 0)
	a.Jcc(x64.G, takeRight)

	a.Mark(takeLeft)
	b.copySlot(gData, gL, gBuf, gK, gL, gK)
	a.Jmp(merge)
	a.Mark(takeRight)
	b.copySlot(gData, gR, gBuf, gK, gR, gK)
	a.Jmp(merge)

	a.Mark(copyLeft)
	b.copySlot(gData, gL, gBuf, gK, gL, gK)
	b.get(x64.RAX, gL)
	b.get(x64.RDX, gLEnd)
	a.Cmp(x64.RAX, x64.RDX)
	a.Jcc(x64.B, copyLeft)
	a.Jmp(runNext)
	a.Mark(copyRight)
	b.copySlot(gData, gR, gBuf, gK, gR, gK)
	b.get(x64.RAX, gR)
	b.get(x64.RDX, gREnd)
	a.Cmp(x64.RAX, x64.RDX)
	a.Jcc(x64.B, copyRight)

	// Copy merged segment [i, rend) from scratch back to data.
	a.Mark(runNext)
	b.get(x64.RAX, gI)
	b.put(gK, x64.RAX)
	a.Mark(cpTop)
	b.get(x64.RAX, gK)
	b.get(x64.RDX, gREnd)
	a.Cmp(x64.RAX, x64.RDX)
	a.Jcc(x64.AE, cpDone)
	b.copySlot(gBuf, gK, gData, gK, gK)
	a.Jmp(cpTop)
	a.Mark(cpDone)
	b.get(x64.RAX, gREnd)
	b.put(gI, x64.RAX)
	a.Jmp(run)

	a.Mark(runDone)
	b.get(x64.RAX, gWidth)
	a.Add(x64.RAX, x64.RAX)
	b.put(gWidth, x64.RAX)
	a.Jmp(outer)

	a.Mark(outerDone)
	b.call("@pop_handler")
	b.get(x64.RCX, gBuf)
	b.call("@free")
	a.Mark(touch)
	b.get(x64.RCX, gList)
	b.call("@list_touch")
	b.epilogue()

	a.Mark(onThrow)
	b.get(x64.RCX, gBuf)
	b.call("@free")
	b.call("@throw_walk")
}

// @dict_entries (rcx = table, rdx = which end, r8 = how to hand over, r9 = runtime type tag):
// returns rax = a new list. rdx: 0 keys, 1 values. r8: 0 moves the position's 64
// bits as they are (integer family, enums), 1 means text and copies one out through @str_sub -
// without copying, two positions would point at one block and either could dismantle it.
// Only those two kinds can reach this member after checking; everything else (class,
// containers, boxes, struct) was refused at check time. Order is unspecified, the same
// statement as iteration.
func dictEntries(b *rt) {
	const (
		eTab  = 0 // that dict
		eSide = 1 // 0 key, 1 value
		eWay  = 2 // 0 as is, 1 copy text
		eTag  = 3 // runtime type tag of the new list
		eOut  = 4 // list produced
		eCur  = 5 // address of the current bucket (next pass starts one slot after it)
		eOne  = 6 // the item taken this pass
	)
	a := b.a
	b.prologue()
	b.put(eTab, x64.RCX)
	b.put(eSide, x64.RDX)
	b.put(eWay, x64.R8)
	b.put(eTag, x64.R9)

	a.Xor(x64.RCX, x64.RCX)
	b.get(x64.RDX, eTag)
	b.call("@list_new")
	b.put(eOut, x64.RAX)

	b.get(x64.RDI, eTab)
	a.MovLoad(x64.RSI, x64.RDI, cData)
	b.put(eCur, x64.RSI)

	top := b.label()
	keyWay := b.label()
	gotOne := b.label()
	textWay := b.label()
	next := b.label()
	done := b.label()

	a.Mark(top)
	b.get(x64.RCX, eTab)
	b.get(x64.RDX, eCur)
	b.call("@map_next")
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, done)
	b.put(eCur, x64.RAX)
	a.Mov(x64.RSI, x64.RAX)
	b.get(x64.RAX, eSide)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, keyWay)
	a.MovLoad(x64.RAX, x64.RSI, bVal)
	a.Jmp(gotOne)
	a.Mark(keyWay)
	a.MovLoad(x64.RAX, x64.RSI, bKey)
	a.Mark(gotOne)
	b.put(eOne, x64.RAX)

	b.get(x64.RDX, eWay)
	a.Test(x64.RDX, x64.RDX)
	a.Jcc(x64.NE, textWay)
	b.get(x64.RCX, eOut)
	b.get(x64.RDX, eOne)
	b.call("@list_add")
	a.Jmp(next)

	a.Mark(textWay)
	// copy one: @str_sub(that block, start 0, its own byte count)
	b.get(x64.RCX, eOne)
	a.Xor(x64.RDX, x64.RDX)
	b.get(x64.R8, eOne)
	a.MovLoad(x64.R8, x64.R8, StrBytes)
	b.call("@str_sub")
	b.get(x64.RCX, eOut)
	a.Mov(x64.RDX, x64.RAX)
	b.call("@list_add")

	a.Mark(next)
	b.get(x64.RSI, eCur)
	a.AddImm(x64.RSI, stride)
	b.put(eCur, x64.RSI)
	a.Jmp(top)

	a.Mark(done)
	b.get(x64.RAX, eOut)
	b.epilogue()
}

// @list_pop_last (rcx = list): returns rax = the value in the last position, which is then
// emptied, the count drops and the version advances. When the list is empty it
// returns 0 and does NOT advance the version: `xs.clear()` pops until empty, and
// the "did the container change during iteration" question looks only at the version counter -
// nothing changed on an empty list, so nothing should be reported. The dismantling is left to
// lowering because the runtime type descriptor table is in the compiler's hands and the runtime
// side only sees those 64 bits.
func listPopLast(b *rt) {
	a := b.a
	b.prologue()
	b.put(0, x64.RCX)

	b.get(x64.RDI, 0)
	a.MovLoad(x64.RAX, x64.RDI, cLen)
	nada := b.label()
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, nada)
	a.AddImm(x64.RAX, -1)
	a.MovStore(x64.RDI, cLen, x64.RAX)
	a.MovLoad(x64.RSI, x64.RDI, cData)
	a.ShlImm(x64.RAX, 3) // which byte: 8 bytes per slot
	a.Add(x64.RSI, x64.RAX)
	a.MovLoad(x64.RDX, x64.RSI, 0) // the value returned
	a.Xor(x64.RAX, x64.RAX)
	a.MovStore(x64.RSI, 0, x64.RAX) // that position is now empty
	a.MovLoad(x64.RAX, x64.RDI, cVer)
	a.AddImm(x64.RAX, 1)
	a.MovStore(x64.RDI, cVer, x64.RAX)
	a.Mov(x64.RAX, x64.RDX)
	b.epilogue()

	a.Mark(nada)
	a.Xor(x64.RAX, x64.RAX)
	b.epilogue()
}

// @set_op (rcx = a, rdx = b, r8 = 0 union / 1 intersection / 2 difference, r9 = whether
// text elements are copied, fifth slot = the new table's runtime type tag): returns rax = a new table
// with both inputs untouched. A fresh block is returned for the same reason
// as `dict.keys`: moving b's handle straight into the new table would have two positions
// claiming one block, either able to dismantle it. Text elements are copied according to r9's
// flag; every other kind is a value type - handle-typed elements were refused at check time
// under the same scope, so only value types and text reach here. Order is unspecified:
// the walk follows bucket-array indices, the same order as `for (k in d)`. Union runs both
// sides, intersection and difference run only a (b is used just to ask "is this key there").
func setOp(b *rt) {
	const (
		sNew   = 0 // new table produced
		sA     = 1 // A
		sB     = 2 // B
		sWhich = 3 // 0 union, 1 intersection, 2 difference
		sWay   = 4 // 0 as is, 1 copy text
		sMode  = 5 // how to hash and compare keys, taken from table A
		sTag   = 6 // runtime type tag of the new table
		sCur   = 7 // current bucket
		sKey   = 8 // key of the current bucket
		sHit   = 9 // result of asking table B
	)
	a := b.a
	b.prologue()
	b.put(sA, x64.RCX)
	b.put(sB, x64.RDX)
	b.put(sWhich, x64.R8)
	b.put(sWay, x64.R9)
	a.MovLoad(x64.RAX, x64.RBP, arg5)
	b.put(sTag, x64.RAX)

	b.get(x64.RDI, sA)
	a.MovLoad(x64.RAX, x64.RDI, cMode)
	b.put(sMode, x64.RAX)

	a.Xor(x64.RCX, x64.RCX)
	b.get(x64.RDX, sTag)
	b.get(x64.R8, sMode)
	b.call("@map_new")
	b.put(sNew, x64.RAX)

	// Walk the bucket array at the tab slot: collect what should be kept into the new table, ending at after
	sweep := func(tab int, after x64.Label) {
		top := b.label()
		ask := b.label()
		take := b.label()
		raw := b.label()

		b.get(x64.RAX, tab)
		a.MovLoad(x64.RSI, x64.RAX, cData)
		b.put(sCur, x64.RSI)

		a.Mark(top)
		b.get(x64.RCX, tab)
		b.get(x64.RDX, sCur)
		b.call("@map_next")
		a.Test(x64.RAX, x64.RAX)
		a.Jcc(x64.E, after)
		a.Mov(x64.RSI, x64.RAX) // address of the current bucket
		a.AddImm(x64.RAX, stride)
		b.put(sCur, x64.RAX) // next pass starts at the position after it
		a.MovLoad(x64.RAX, x64.RSI, bKey)
		b.put(sKey, x64.RAX)

		b.get(x64.RAX, sWhich)
		a.Test(x64.RAX, x64.RAX)
		a.Jcc(x64.E, take) // union: always take this one
		b.get(x64.RCX, sB)
		b.get(x64.RDX, sKey)
		b.call("@map_contains")
		b.put(sHit, x64.RAX)
		b.get(x64.RAX, sWhich)
		a.CmpImm(x64.RAX, 1)
		a.Jcc(x64.NE, ask)
		b.get(x64.RAX, sHit)
		a.Test(x64.RAX, x64.RAX)
		a.Jcc(x64.E, top) // intersection and B lacks it: look at the next slot
		a.Jmp(take)
		a.Mark(ask)
		b.get(x64.RAX, sHit)
		a.Test(x64.RAX, x64.RAX)
		a.Jcc(x64.NE, top) // difference and B has it: look at the next slot

		a.Mark(take)
		// if the new table already holds this position, skip it - saves a wasted copy
		b.get(x64.RCX, sNew)
		b.get(x64.RDX, sKey)
		b.call("@map_contains")
		a.Test(x64.RAX, x64.RAX)
		a.Jcc(x64.NE, top)
		b.get(x64.RAX, sWay)
		a.Test(x64.RAX, x64.RAX)
		a.Jcc(x64.E, raw)
		b.get(x64.RCX, sKey)
		a.Xor(x64.RDX, x64.RDX)
		b.get(x64.R8, sKey)
		a.MovLoad(x64.R8, x64.R8, StrBytes)
		b.call("@str_sub")
		b.put(sKey, x64.RAX)
		b.get(x64.RCX, sNew)
		b.get(x64.RDX, sKey)
		a.Xor(x64.R8, x64.R8)
		b.call("@map_put")
		a.Jmp(top)
		a.Mark(raw)
		b.get(x64.RCX, sNew)
		b.get(x64.RDX, sKey)
		a.Xor(x64.R8, x64.R8)
		b.call("@map_put")
		a.Jmp(top)
	}

	afterA := b.label()
	afterB := b.label()
	out := b.label()

	sweep(sA, afterA)
	a.Mark(afterA)
	b.get(x64.RAX, sWhich)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.NE, out) // intersection and difference only need the pass over A
	sweep(sB, afterB)
	a.Mark(afterB)

	a.Mark(out)
	b.get(x64.RAX, sNew)
	b.epilogue()
}
