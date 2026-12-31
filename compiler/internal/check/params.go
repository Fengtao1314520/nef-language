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

// Display parameter names and signature formatting for built-in functions and members.
//
// Built-in arguments are positional, so type checking and code generation do not inspect
// these names; they exist solely for editor completion, hover, and signature help.
// params_test.go verifies 1-to-1 alignment with stdFuncs and stdMember.
package check

import (
	"strings"

	"neflang.org/nf/internal/ast"
)

// stdParamNames maps each built-in callable's dotted key (e.g. "console.print" or
// "list.add") to its ordered display parameter names.
var stdParamNames = map[string][]string{
	// Console I/O
	"console.print":       {"values"},
	"console.print_error": {"values"},
	"console.read":        {},

	// Text, numbers, and length
	"text.to_int":              {"text"},
	"text.to_int_in_base":      {"text", "base"},
	"text.to_float":            {"text"},
	"text.join":                {"parts", "separator"},
	"text.to_base64":           {"text"},
	"text.from_base64":         {"encoded"},
	"text.escape_json":         {"text"},
	"text.from_bytes":          {"data"},
	"number.to_string":         {"value"},
	"number.to_string_in_base": {"value", "base"},
	"length":                   {"value"},

	// Math
	"math.absolute_value": {"number"},
	"math.arctangent":     {"x"},
	"math.ceiling":        {"x"},
	"math.cosine":         {"x"},
	"math.exponential":    {"x"},
	"math.floor":          {"x"},
	"math.log_base_10":    {"x"},
	"math.larger":         {"a", "b"},
	"math.smaller":        {"a", "b"},
	"math.natural_log":    {"x"},
	"math.pi":             {},
	"math.power":          {"base", "exponent"},
	"math.power_int":      {"base", "exponent"},
	"math.random":         {"low", "high"},
	"math.random_float":   {},
	"math.round":          {"x"},
	"math.set_seed":       {"seed"},
	"math.sign":           {"x"},
	"math.sine":           {"x"},
	"math.square_root":    {"x"},
	"math.tangent":        {"x"},

	// Time and calendar
	"time.calendar":   {"seconds"},
	"time.format_utc": {"seconds", "pattern"},
	"time.elapsed":    {},
	"time.now":        {},
	"time.sleep":      {"milliseconds"},
	"time.utc_offset": {},

	// File system
	"file.append":             {"path", "text"},
	"file.copy":               {"source", "target"},
	"file.ensure_directories": {"path"},
	"file.make_directory":     {"path"},
	"file.exists":             {"path"},
	"file.is_directory":       {"path"},
	"file.list_names":         {"dir"},
	"file.list_names_paths":   {"dir"},
	"file.modified":           {"path"},
	"file.read":               {"path"},
	"file.read_bytes":         {"path"},
	"file.open_lines":         {"path"},
	"file.read_bytes_from":    {"path", "at", "count"},
	"file.is_readonly":        {"path"},
	"file.remove":             {"path"},
	"file.remove_directory":   {"path"},
	"file.remove_tree":        {"root"},
	"file.rename":             {"source", "target"},
	"file.size":               {"path"},
	"file.list_names_tree":    {"root"},
	"file.write":              {"path", "text"},
	"file.write_at":           {"path", "at", "text"},
	"file.write_bytes":        {"path", "data"},

	// Paths
	"path.directory_name": {"path"},
	"path.exists":         {"path"},
	"path.extension":      {"path"},
	"path.file_name":      {"path"},
	"path.is_absolute":    {"path"},
	"path.join":           {"dir", "name"},

	// Process environment
	"environment.current_directory": {},
	"environment.get":               {"name"},
	"environment.set":               {"name", "value"},
	"environment.change_directory":  {"path"},
	"environment.unset":             {"name"},
	"environment.names":             {},

	// Regular expressions
	"regular_expression.find":    {"text", "pattern"},
	"regular_expression.matches": {"text", "pattern"},
	"regular_expression.replace": {"text", "pattern", "replacement"},
	"regular_expression.split":   {"text", "pattern"},

	// JSON module functions (node operations are methods on Json)
	"json.parse":        {"text"},
	"json.explain":      {"text"},
	"json.empty_object": {},
	"json.empty_array":  {},
	"json.from_value":   {"value"},
	"json.to_value":     {"doc"},
	"json.schema":       {},

	// Bytes module functions
	"bytes.from_base64":        {"encoded"},
	"bytes.join":               {"parts"},
	"bytes.allocate":           {"size"},
	"bytes.deflate_compress":   {"data"},
	"bytes.deflate_decompress": {"data"},
	"bytes.gzip_compress":      {"data"},
	"bytes.gzip_decompress":    {"data"},

	// Networking and HTTP
	"net.connect": {"host", "port", "timeout_ms"},
	"net.listen":  {"port", "address"},
	"http.get":    {"url", "headers", "timeout_ms"},
	"http.post":   {"url", "body", "headers", "timeout_ms"},
	"http.request": {"method", "url", "body", "headers", "timeout_ms",
		"ignore_cert_error", "max_body_bytes"},
	"http.stream":           {"url", "headers", "timeout_ms"},
	"httpstream.read":       {"max_bytes"},
	"httpstream.header":     {"name"},
	"httpstream.header_all": {"name"},
	"httpstream.close":      {},
	"response.header":       {"name"},
	"response.header_all":   {"name"},

	// Child processes
	"process.start": {"command_line"},
	"process.run":   {"command_line", "working_dir"},
	"process.exec":  {"path", "args", "timeout_ms"},

	// Threads
	"thread.start":  {"worker", "argument"},
	"channel.new":   {"cap"},
	"channel.clone": {},
	"channel.send":  {"val"},
	"channel.recv":  {},
	"channel.close": {},

	// Container, string, Bytes, Json, and system handle methods
	"list.add":       {"value"},
	"list.add_all":   {"other"},
	"list.clear":     {},
	"list.contains":  {"value"},
	"list.first":     {},
	"list.index_of":  {"value"},
	"list.insert_at": {"index", "value"},
	"list.last":      {},
	"list.remove":    {"value"},
	"list.remove_at": {"index"},
	"list.reverse":   {},
	"list.slice":     {"start", "end"},
	"list.sort":      {},
	"list.sort_by":   {"by"},
	"list.to_set":    {},

	"dict.set":      {"key", "value"},
	"dict.clear":    {},
	"dict.contains": {"key"},
	"dict.get":      {"key", "fallback"},
	"dict.keys":     {},
	"dict.remove":   {"key"},
	"dict.take":     {"key"},
	"dict.values":   {},

	"hashset.add":        {"value"},
	"hashset.clear":      {},
	"hashset.contains":   {"value"},
	"hashset.difference": {"other"},
	"hashset.intersect":  {"other"},
	"hashset.remove":     {"value"},
	"hashset.union":      {"other"},

	"string.contains":      {"needle"},
	"string.ends_with":     {"suffix"},
	"string.index_of":      {"needle"},
	"string.last_index_of": {"needle"},
	"string.pad_end":       {"width", "padding"},
	"string.pad_start":     {"width", "padding"},
	"string.repeat":        {"count"},
	"string.replace":       {"from", "to"},
	"string.slice":         {"start", "end"},
	"string.split":         {"separator"},
	"string.starts_with":   {"prefix"},
	"string.to_bytes":      {},
	"string.to_list":       {},
	"string.to_lower":      {},
	"string.to_upper":      {},
	"string.trim":          {},
	"string.trim_end":      {},
	"string.trim_start":    {},

	"bytes.slice":     {"start", "end"},
	"bytes.to_base64": {},

	// Json read methods (indexing uses `node[key]` and `node[index]`)
	"json.kind":       {},
	"json.keys":       {},
	"json.contains":   {"key"},
	"json.take":       {"key"},
	"json.take_at":    {"index"},
	"json.to_text":    {},
	"json.to_int":     {"fallback"},
	"json.to_float":   {"fallback"},
	"json.to_boolean": {"fallback"},
	"json.to_json":    {},

	// Json mutation methods
	"json.set":       {"key", "value"},
	"json.add":       {"value"},
	"json.insert_at": {"index", "value"},
	"json.remove":    {"key"},
	"json.remove_at": {"index"},
	"json.clear":     {},

	"socket.send":         {"data"},
	"socket.send_all":     {"data"},
	"socket.recv_into":    {"buffer", "offset"},
	"socket.peer_address": {},
	"socket.close":        {},

	"listener.accept": {},
	"listener.close":  {},

	"process.wait":  {},
	"process.close": {},

	"filereader.read_line": {},
	"filereader.close":     {},

	"thread.wait":         {},
	"thread.number":       {},
	"thread.wait_timeout": {"timeout_ms"},
}

// stdParamName returns the i-th display parameter name for dotName, or "" if unregistered.
func stdParamName(dotName string, i int) string {
	names, ok := stdParamNames[dotName]
	if !ok || i >= len(names) {
		return ""
	}
	return names[i]
}

// placeholderType returns a display placeholder type (T, K, or V) when formatting
// generic container signatures without a concrete receiver.
func placeholderType(group string, i int) Type {
	name := "T"
	switch {
	case group == "dict" && i == 1:
		name = "V"
	case group == "dict":
		name = "K"
	}
	return Type{Kind: Struct, Name: name}
}

// SigText formats a callable signature as `head(p1: T1, p2: T2): Ret` (or `(...values)`
// for variadic functions). Polymorphic parameters without a single fixed type emit only
// their parameter name, and void/unresolved return types omit the `: Ret` suffix.
func SigText(head, key string, params []Param, ret Type, vararg bool) string {
	var b strings.Builder
	b.WriteString(head)
	b.WriteByte('(')
	b.WriteString(strings.Join(ParamLabels(key, params, vararg), ", "))
	b.WriteByte(')')
	if ret.Kind != NoRet && ret.Kind != ErrT {
		b.WriteString(": " + ret.String())
	}
	return b.String()
}

// ParamLabels formats each parameter in order for signature display and editor parameter hints.
func ParamLabels(key string, params []Param, vararg bool) []string {
	if vararg {
		name := ""
		if len(params) > 0 {
			name = params[0].Name
		}
		if name == "" {
			name = stdParamName(key, 0)
		}
		if name == "" {
			name = "values"
		}
		return []string{"..." + name}
	}
	out := make([]string, 0, len(params))
	for i, p := range params {
		out = append(out, paramLabel(key, i, p))
	}
	return out
}

// paramLabel formats a single parameter label (`[take ]name: type = default`).
func paramLabel(key string, i int, p Param) string {
	name := p.Name
	if name == "" {
		name = stdParamName(key, i)
	}
	text := ""
	if p.Typ.Kind != ErrT {
		text = p.Typ.String()
	}
	switch {
	case name != "" && text != "":
		text = name + ": " + text
	case name != "":
		text = name
	}
	if p.Take && text != "" {
		text = "take " + text
	}
	if p.Default != nil {
		text += " = " + defaultText(p.Default)
	}
	return text
}

// defaultText renders a default parameter expression back into source notation.
func defaultText(e ast.Expr) string {
	switch v := e.(type) {
	case *ast.Lit:
		switch v.Kind {
		case "string":
			return `"` + v.Text + `"`
		case "char":
			return "'" + v.Text + "'"
		case "int", "float":
			return v.Text
		default:
			return v.Kind // true, false, null
		}
	case *ast.Name:
		return v.Text
	case *ast.ListLit:
		return "[]" // Empty list default, e.g. `headers` in `http.get` and `http.post`.
	case *ast.Binary:
		return defaultText(v.Left) + " " + v.Op + " " + defaultText(v.Right)
	case *ast.Unary:
		return v.Op + defaultText(v.What)
	}
	return ""
}
