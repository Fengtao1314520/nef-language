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

// Package exetest shares the routine of writing a build product into a temporary
// directory, running it for real, and checking what it printed. Every backend layer uses it to
// accept its own work: pe checks the container, the runtime checks the routines, codegen checks
// the whole chain. This logic used to exist once in the pe tests and once in the runtime tests,
// and one of the two forgot to check the exit code.
package exetest

import (
	"bytes"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Write puts the exe bytes into a temporary directory that only this test touches, and
// returns the path.
func Write(t *testing.T, exe []byte, name string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, exe, 0o755); err != nil {
		t.Fatalf("failed to write %s: %v", name, err)
	}
	return path
}

// Run executes a built product and returns its standard output, standard error and exit
// code. A non-zero exit code is not a failure: the backend uses it to check `exit (code, msg)`
// and an uncaught exception, so only a process that cannot start counts as a test error.
func Run(t *testing.T, exe []byte, name string, args ...string) Result {
	t.Helper()
	r := RunPath(t, Write(t, exe, name), args...)
	return r
}

// RunPath is Run, but for a path that is already on disk.
func RunPath(t *testing.T, path string, args ...string) Result {
	t.Helper()
	return goRun(t, path, nil, args...)
}

// RunStdin is Run, but it also feeds the given bytes to the product's standard input.
// `console.read` can only be checked this way: a test has no real keyboard waiting for Enter.
func RunStdin(t *testing.T, exe []byte, name string, stdin string, args ...string) Result {
	t.Helper()
	return goRun(t, Write(t, exe, name), strings.NewReader(stdin), args...)
}

// goRun is the part both paths share: start the process, collect the two streams, and treat
// a non-zero exit code as a result rather than an error.
func goRun(t *testing.T, path string, stdin io.Reader, args ...string) Result {
	t.Helper()
	var stdout, stderr bytes.Buffer
	cmd := exec.Command(path, args...)
	cmd.Stdin = stdin
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	if err == nil {
		return Result{Stdout: stdout.String(), Stderr: stderr.String(), Code: 0}
	}
	ee, ok := err.(*exec.ExitError)
	if !ok {
		t.Fatalf("failed to start %s: %v (stdout=%q stderr=%q)", path, err, stdout.String(), stderr.String())
	}
	return Result{Stdout: stdout.String(), Stderr: stderr.String(), Code: ee.ExitCode()}
}

// Result is the outcome of one run.
type Result struct {
	Stdout string
	Stderr string
	Code   int
}

// Want checks the standard output and the exit code, and prints both sides when they
// disagree.
func (r Result) Want(t *testing.T, stdout string, code int) {
	t.Helper()
	if r.Stdout != stdout {
		t.Fatalf("output mismatch:\n got %q\nwant %q", r.Stdout, stdout)
	}
	if r.Code != code {
		t.Fatalf("exit code is %d, want %d (output %q)", r.Code, code, r.Stdout)
	}
}
