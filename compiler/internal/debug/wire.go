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

// wire.go holds the few messages between the side that runs the program and the side that
// talks to the editor. They are split in two because a finished program asks the operating
// system to end the whole process (exit): if that lived in the same process as the debug
// protocol, the protocol would end with it. So the debugged program runs in a separate child
// process and the two sides speak over a local loopback connection, one JSON message per line.
package debug

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
)

// Message is one line on that wire. Whichever field is relevant is filled, the rest stay
// empty.
type Message struct {
	Event  string `json:"event,omitempty"`  // ready | stopped | exit
	Cmd    string `json:"cmd,omitempty"`    // start｜continue｜step｜stack｜locals｜globals｜expand｜breakpoints｜terminate
	Reply  bool   `json:"reply,omitempty"`  // true: this is a reply, not a spontaneously reported event
	Reason string `json:"reason,omitempty"` // breakpoint｜step｜exit

	Mode  string `json:"mode,omitempty"`  // the three step modes: over | in | out
	Frame int    `json:"frame,omitempty"` // which frame to inspect

	Name    string `json:"name,omitempty"`  // the name asked about by hover
	Type    string `json:"type,omitempty"`  // the type annotation of the value an expand request wants to open
	Value   string `json:"value,omitempty"` // the current value at that position (the reply to an evaluate request)
	Found   bool   `json:"found,omitempty"` // whether that frame has this name
	Address uint64 `json:"addr,omitempty"`  // the address of that position in memory
	Count   int    `json:"count,omitempty"` // how many bytes a memory request wants to copy
	Data    string `json:"data,omitempty"`  // the copied bytes, base64

	File     string      `json:"file,omitempty"`
	Line     int         `json:"line,omitempty"` // the line and column of the stopped position in the source
	Col      int         `json:"col,omitempty"`
	Lines    []int       `json:"lines,omitempty"`
	Verified []int       `json:"verified,omitempty"`
	Frames   []FrameInfo `json:"frames,omitempty"`
	Vars     []VarInfo   `json:"vars,omitempty"`
	Code     int         `json:"code,omitempty"` // the program's exit code
}

// FrameInfo is one position in the call stack. ID is issued by this side and used to find
// that frame when it comes back.
type FrameInfo struct {
	ID   int
	Name string
	File string
	Line int
	Col  int
}

// VarInfo 是一个位置变量。值已解码成可读文本，编辑器直接显示；Address 是那个位置在内存里的位置，
// 编辑器的内存视图拿它当起点。
//
// en: VarInfo is one named position. Its value is already decoded into human-readable text, so
// the editor only prints it; Address is where that position lives in memory, which is where the
// editor's memory view starts.
type VarInfo struct {
	Name    string
	Type    string
	Value   string
	Address uint64
	// Compound 为真表示这个值可以展开（容器、struct、class、Json）：编辑器据此让
	// variablesReference 非 0，点开时再发一条 expand 请求取它的子项。
	Compound bool `json:"compound,omitempty"`
}

// WriteMessage 写一条：一行一条，末尾一个换行。
//
// en: WriteMessage writes one message: one per line, ending with a newline.
func WriteMessage(w io.Writer, m Message) error {
	b, err := json.Marshal(m)
	if err != nil {
		return err
	}
	_, err = w.Write(append(b, '\n'))
	return err
}

// ReadMessage 读一条。对端关闭时返回 io.EOF。
//
// en: ReadMessage reads one message, and returns io.EOF when the other end closes.
func ReadMessage(r *bufio.Reader) (Message, error) {
	var m Message
	line, err := r.ReadBytes('\n')
	if err != nil {
		return m, err
	}
	if len(line) == 0 {
		return m, io.EOF
	}
	if err := json.Unmarshal(line, &m); err != nil {
		return m, fmt.Errorf("这一条话读不成：%w", err)
	}
	return m, nil
}
