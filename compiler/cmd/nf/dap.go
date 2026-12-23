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

// dap.go is the entry point of `nf dap`. It has two roles: with no file it is the side that
// talks to the editor; with a .nf plus --debuggee and a port it is the debugged child process
// (that role lives in dap_windows.go). Two processes because a finished program itself calls
// exit and asks the operating system to end the whole process: inside one process, the moment
// the program ends the conversation with the editor dies with it, and even "program ended"
// never gets sent.
package main

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"

	"neflang.org/nf/internal/dap"
)

func cmdDAP(args []string) int {
	if len(args) > 0 && strings.HasSuffix(args[0], ".nf") {
		return cmdDebuggee(args)
	}
	p, err := parseCLI(args, nil, false)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 2
	}
	if p.Help {
		return printSubHelp("dap")
	}
	if err := dap.Serve(os.Stdin, os.Stdout, startDebuggee); err != nil {
		return 1
	}
	return 0
}

// startDebuggee launches the very same executable, only in the other role. The text the
// program writes to the screen and to standard error is forwarded chunk by chunk to this side,
// which reports it as Debug Adapter Protocol output events. throwStop is launch.json's
// breakOnThrow switch: it becomes an argument of the child process itself (--break-on-throw)
// and never joins the program's own arguments.
func startDebuggee(program string, progArgs []string, port string, throwStop bool, onOutput func(category, text string)) (func() int, error) {
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	argv := []string{"dap", program, "--debuggee", port}
	if throwStop {
		argv = append(argv, "--break-on-throw")
	}
	argv = append(argv, progArgs...)
	cmd := exec.Command(exe, argv...)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	go pumpPipe(stdout, "stdout", onOutput)
	go pumpPipe(stderr, "stderr", onOutput)
	done := make(chan int, 1)
	go func() {
		err := cmd.Wait()
		switch e := err.(type) {
		case nil:
			done <- 0
		case *exec.ExitError:
			done <- e.ExitCode()
		default:
			done <- -1
		}
	}()
	return func() int { return <-done }, nil
}

func pumpPipe(r io.Reader, category string, onOutput func(string, string)) {
	buf := make([]byte, 4096)
	for {
		n, err := r.Read(buf)
		if n > 0 {
			onOutput(category, string(buf[:n]))
		}
		if err != nil {
			return
		}
	}
}
