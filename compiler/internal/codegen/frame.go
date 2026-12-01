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

// Package codegen lowers platform-independent IR into Windows x86-64 machine code.
//
// Values reside in stack frame slots rather than being register-allocated across
// instructions: operands are loaded into scratch registers (RAX/RCX or XMM0/XMM1)
// per instruction and stored back to frame or global slots immediately.
package codegen

import (
	"neflang.org/nf/internal/runtime"
	"neflang.org/nf/internal/x64"
)

// Stack frame layout (Windows x64 ABI):
//
//	High address
//	  [rbp+0x30+8*k]  incoming stack arguments (5th and beyond)
//	  [rbp+0x10..2F]  caller's 32-byte home/shadow space
//	  [rbp+0x08]      return address
//	  [rbp+0x00]      saved caller RBP
//	  [rbp-8]         frame slot 0
//	  ...             frame slots 1..slots-1 (8 bytes each)
//	  [rbp-8*slots]
//	  ...             alignment padding + outgoing stack argument slots
//	  [rsp+0x20]      outgoing 5th and later call arguments
//	  [rsp+0x00..1F]  32-byte shadow space reserved for callees
//	Low address
//
// Frame size is computed dynamically from `slots` and `maxOut` so local frame
// slots never overlap outgoing stack arguments or callee shadow space.
const (
	shadowBytes = 0x20 // 32-byte Windows x64 callee shadow space
	stackAlign  = 16   // Windows x64 requires 16-byte RSP alignment before `call`

	// tebStackBase is the TEB offset of NT_TIB.StackBase on Windows x64.
	tebStackBase = runtime.TebStackBase
	// stackSlack is the guard margin reserved above the stack limit so `@die_stack`
	// and Win32 error reporting have headroom to format and write diagnostics.
	stackSlack = runtime.StackSlack
)

// outArgBytes returns the byte size reserved for outgoing stack arguments (5th and beyond),
// allocating at least one 8-byte slot so outgoing calls never overwrite local frame slots.
func outArgBytes(maxOut int) int {
	if maxOut < 1 {
		maxOut = 1
	}
	return 8 * maxOut
}

// frameSize returns the 16-byte-aligned stack allocation size for `slots` frame
// slots, 32 bytes of shadow space, and `maxOut` outgoing stack argument slots.
func frameSize(slots, maxOut int) int32 {
	n := 8*slots + shadowBytes + outArgBytes(maxOut)
	if n%stackAlign != 0 {
		n += stackAlign - n%stackAlign
	}
	return int32(n)
}

// slotOff returns the RBP-relative byte displacement of frame slot i.
func slotOff(i int) int32 { return -8 * int32(i+1) }

// arg5Off returns the RBP-relative displacement of outgoing stack argument 5 (`[rsp+0x20]`).
func arg5Off(slots, maxOut int) int32 { return -frameSize(slots, maxOut) + shadowBytes }

// outArgOff returns the caller's RBP-relative displacement for outgoing argument n (1-based, n >= 5).
func outArgOff(slots, maxOut, n int) int32 {
	if n < 5 {
		panic("outgoing stack slot requested for register argument (< 5)")
	}
	return arg5Off(slots, maxOut) + int32(8*(n-5))
}

// inArgOff returns the callee's RBP-relative displacement for incoming argument n (1-based, n >= 5).
// Because `call` pushes the return address and Prologue pushes RBP, the caller's `[rsp+0x20]`
// lands at `[rbp+0x30]` in the callee.
func inArgOff(n int) int32 {
	if n < 5 {
		panic("incoming stack slot requested for register argument (< 5)")
	}
	return 0x30 + int32(8*(n-5))
}

// Prologue emits a standard function prologue. On entry after `call`, RSP is 8 mod 16;
// pushing RBP aligns RSP to 16 bytes, and subtracting a multiple-of-16 frameSize preserves alignment.
func Prologue(a *x64.Asm, slots, maxOut int) {
	a.Push(x64.RBP)
	a.Mov(x64.RBP, x64.RSP)
	a.AddImm(x64.RSP, -frameSize(slots, maxOut))
}

// Epilogue tears down the stack frame established by Prologue.
func Epilogue(a *x64.Asm, slots, maxOut int) {
	a.AddImm(x64.RSP, frameSize(slots, maxOut))
	a.Pop(x64.RBP)
}

// EntryPrologue aligns RSP at the OS process entry point (where no caller return
// address has been pushed) before establishing the initial stack frame.
func EntryPrologue(a *x64.Asm, slots, maxOut int) {
	a.AndImm(x64.RSP, -16) // align RSP to a 16-byte boundary regardless of loader entry alignment
	a.AddImm(x64.RSP, -8)  // match post-`call` RSP parity (8 mod 16) expected by Prologue
	Prologue(a, slots, maxOut)
}

// EntryStart emits the process entry sequence: aligning RSP and opening the entry
// frame, initializing the main thread's runtime state block in R12, and recording
// the thread stack floor before the first stack-overflow guard executes.
func (l *Linker) EntryStart(slots, maxOut int) {
	EntryPrologue(l.a, slots, maxOut)
	l.StateInit()
	l.StackFloorSet()
}
