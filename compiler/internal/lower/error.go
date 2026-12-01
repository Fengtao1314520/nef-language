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

// Structured diagnostics for the IR lowering pass.
//
// Like check.Error, every lowering error records a source file, line, and column
// when available so CLI output and language-server diagnostics can report precise
// source locations.
package lower

import (
	"errors"
	"fmt"
	"sort"
	"strings"

	"neflang.org/nf/internal/ast"
)

// Error represents a single diagnostic emitted during IR lowering.
//
// Line == 0 denotes a file- or program-level error without a specific source
// location; language-server diagnostics attach such errors to line 1 of the file.
type Error struct {
	File string
	Line int
	Col  int
	Msg  string
}

func (e Error) Error() string {
	if e.Line <= 0 || e.File == "" {
		return e.Msg
	}
	return fmt.Sprintf("%s:%d:%d: error: %s", e.File, e.Line, e.Col, e.Msg)
}

// Errors is a sorted slice of lowering diagnostics.
type Errors []Error

func (e Errors) Error() string {
	if len(e) == 1 {
		return e[0].Error()
	}
	parts := make([]string, len(e))
	for i, one := range e {
		parts[i] = one.Error()
	}
	return fmt.Sprintf("lowering failed with %d errors:\n  %s", len(e), strings.Join(parts, "\n  "))
}

// atError constructs a positioned Error using c.filePath when at.Line > 0, or
// falls back to an unpositioned message otherwise.
func (c *fc) atError(at ast.Pos, format string, args ...any) error {
	e := Error{File: c.filePath, Msg: fmt.Sprintf(format, args...)}
	if at.Line > 0 {
		e.Line, e.Col = at.Line, at.Col
	}
	return e
}

// asError extracts a structured Error from err, unwrapping %w chains via errors.As.
func asError(err error, dst *Error) bool {
	return errors.As(err, dst)
}

// sortErrors sorts diagnostics by file, line, column, and message. Deduplication
// is performed separately by the caller.
func sortErrors(errs []Error) []Error {
	sort.Slice(errs, func(i, j int) bool {
		a, b := errs[i], errs[j]
		if a.File != b.File {
			return a.File < b.File
		}
		if a.Line != b.Line {
			return a.Line < b.Line
		}
		if a.Col != b.Col {
			return a.Col < b.Col
		}
		return a.Msg < b.Msg
	})
	return errs
}
