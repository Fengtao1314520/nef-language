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

// docs.go holds the English hover documentation for built-in actions. Actions such as
// `console.print` and `list.add` have no declaration line in the language - they live in
// stdFuncs and stdMember - so a hover cannot read a comment by position. StdDoc keys are the
// same dotted names used by the signature and parameter tables. En is a concise English API
// description, Throws records the error-code contract, and Eg is nf source that passes checking
// (TestEveryStdExampleCompiles in docs_test.go). Examples only need to compile; network, process
// and file actions would need a sandbox to run.
package check

import (
	"regexp"
	"strings"
)

var errorCodeRE = regexp.MustCompile(`\b10[0-9]{3}\b`)

var stdDocs = map[string]StdDoc{
	// console: screen output and input
	"console.print": {
		En: "Prints any number of values to standard output, separated by a space and followed by a newline. It is variadic and that parameter carries no declared type, so a bare null with no type cannot be passed: the compiler refuses it, it is not a runtime error.",
		Eg: `console.print("共 ", length("甲乙"), " 个码点")`,
	},
	"console.print_error": {
		En: "Same format as console.print, but written to standard error.",
		Eg: `console.print_error("这一行只是给人看")`,
	},
	"console.read": {
		En: "Waits for one line of input without the trailing newline. An empty line returns a zero-length text; when nothing is left to read it returns null, so `a == null` ends the loop.",
		Eg: "let name: string = console.read()\nconsole.print(\"你好，\", name)",
	},

	// text: text
	"text.to_int": {
		En: "Parses an integer; throws 10012 when the text does not parse and 10013 when it does not fit in an int.",
		Eg: `let n: int = text.to_int("42")`,
	},
	"text.to_int_in_base": {
		En: "Reads an integer in the given base: ff in base 16 is 255. The base must be a literal 2, 8, 10 or 16.",
		Eg: `let v: int = text.to_int_in_base("ff", 16)`,
	},
	"text.to_float": {
		En: "Parses a float: optional sign, one decimal point, and an optional e/E exponent with a sign.",
		Eg: `let f: float = text.to_float("1.5e3")`,
	},
	"text.join": {
		En: "The inverse of split: joins a list into a text. The argument must be a list<string>, checked at compile time.",
		Eg: `let line: string = text.join(["甲", "乙", "丙"], ", ")`,
	},
	"text.to_base64": {
		En: "Base64-encodes the text's UTF-8 bytes: four characters per three bytes, padded with = at the end.",
		Eg: `let code: string = text.to_base64("甲乙")`,
	},
	"text.from_base64": {
		En: "Decodes back to a text. A length that is not a multiple of four, an = in the middle, or a character outside the alphabet each throw 10014.",
		Eg: `let back: string = text.from_base64("5Li55Li6")`,
	},
	"text.escape_json": {
		En: "Writes a text as the content between quotes in JSON: quote and backslash each get a backslash in front, \\b, \\t, \\n, \\f and \\r take their two-character short form, other control characters below 0x20 become \\u00xx with lowercase digits, and everything else stays as it is. Non-ASCII is not turned into \\u: \"甲\" is already valid JSON on its own. Neither end gets quotes: this converts the content itself.",
		Eg: `let quoted: string = text.escape_json("他说\"甲\"")`,
	},
	"text.from_bytes": {
		En: "The inverse of to_bytes. Bytes that are not valid UTF-8 throw 10044.",
		Eg: "let b: bytes = bytes.allocate(3)\nlet s: string = text.from_bytes(b)",
	},

	// number and length: numeric output and length
	"number.to_string": {
		En: "Formats a basic value by its own rules: int, byte and enum as decimal, boolean as true or false, a code point as that character, a float in its shortest round-trip form and always with a decimal point. struct and class give Type { field: value, … } with the fields in the order they were declared, one level of nesting splices straight in, text fields keep their quotes and a field pointing at nothing gives null. The three containers and object come out exactly as console.print prints them. A string needs no help from it: passing one in only makes another copy.",
		Eg: `let tag: string = number.to_string(42)`,
	},
	"number.to_string_in_base": {
		En: "Writes a number in the given base: number.to_string_in_base(255, 16) yields ff. The base follows the same rule as text.to_int_in_base.",
		Eg: `let hex: string = number.to_string_in_base(255, 16)`,
	},
	"length": {
		En: "Returns the number of Unicode code points in a text, elements in a container, or bytes in a byte block. It is a bare function, not a member.",
		Eg: `let n: int = length("甲乙")`,
	},

	// math: math
	"math.absolute_value": {
		En: "Returns int for an int and float for a float; taking the absolute value of the smallest int overflows and throws 10021.",
		Eg: `let d: int = math.absolute_value(-7)`,
	},
	"math.arctangent": {
		En: "Arctangent, returned in radians, between -pi/2 and pi/2.",
		Eg: `let a: float = math.arctangent(1.0)`,
	},
	"math.ceiling": {
		En: "Rounds up to the next integer and returns an int.",
		Eg: `let up: int = math.ceiling(1.2)`,
	},
	"math.cosine": {
		En: "Cosine; the argument is radians, not degrees.",
		Eg: `let c: float = math.cosine(0.0)`,
	},
	"math.exponential": {
		En: "e raised to the argument. Above 709.782712893384 it returns +Inf, below -745.1332191019411 it returns 0.0.",
		Eg: `let g: float = math.exponential(1.0)`,
	},
	"math.floor": {
		En: "Rounds down to the previous integer and returns an int.",
		Eg: `let dn: int = math.floor(1.8)`,
	},
	"math.log_base_10": {
		En: "Base-10 logarithm. 0.0 returns -Inf, a negative argument returns NaN.",
		Eg: `let t: float = math.log_base_10(100.0)`,
	},
	"math.larger": {
		En: "Both arguments must have the same type, with no implicit conversion; returns the larger one.",
		Eg: `let big: int = math.larger(3, 7)`,
	},
	"math.smaller": {
		En: "Both arguments must have the same type, with no implicit conversion; returns the smaller one.",
		Eg: `let small: int = math.smaller(3, 7)`,
	},
	"math.natural_log": {
		En: "Natural logarithm. 0.0 returns -Inf, a negative argument returns NaN.",
		Eg: `let l: float = math.natural_log(2.718281828459045)`,
	},
	"math.pi": {
		En: "Pi, 3.141592653589793. It is a function with no arguments: members under a group name only come in function form.",
		Eg: `let half: float = math.pi() / 2.0`,
	},
	"math.power": {
		En: "Both arguments and the result are float: the base raised to the exponent. A negative base yields NaN without throwing. Two rounding steps mean the last few ulp may differ. For integer powers use power_int.",
		Eg: `let v: float = math.power(2.0, 10.0)`,
	},
	"math.power_int": {
		En: "Both arguments and the result are int. A negative exponent throws 10012 and a result too large for int throws 10021. For float powers use power.",
		Eg: `let v: int = math.power_int(2, 10)`,
	},
	"math.random": {
		En: "A random integer from low up to but not including high. Without math.set_seed the seed comes from the system's high-resolution clock.",
		Eg: `let pick: int = math.random(0, 6)`,
	},
	"math.random_float": {
		En: "A float in [0, 1). It shares one seed with math.random.",
		Eg: `let r: float = math.random_float()`,
	},
	"math.round": {
		En: "Rounds to the nearest integer; .5 carries toward the positive end of the axis. The result is an int.",
		Eg: `let n: int = math.round(2.5)`,
	},
	"math.set_seed": {
		En: "Sets the random seed; after it, two runs of the same program produce the same sequence.",
		Eg: "math.set_seed(2026)\nlet pick: int = math.random(0, 6)",
	},
	"math.sign": {
		En: "Positive, negative or zero: 1, -1, 0. Accepts int and float and always returns int; -0.0 counts as zero. NaN returns 0 as well, since it is neither positive nor negative: to test for NaN write x != x.",
		Eg: `let s: int = math.sign(-3)`,
	},
	"math.sine": {
		En: "Sine; the argument is radians. For degrees compute degrees * math.pi() / 180.0 first.",
		Eg: `let v: float = math.sine(1.5707963267948966)`,
	},
	"math.square_root": {
		En: "Square root. A negative input returns NaN instead of throwing.",
		Eg: `let root: float = math.square_root(9.0)`,
	},
	"math.tangent": {
		En: "Tangent in radians. Where the cosine is 0 it returns +/-Inf.",
		Eg: `let t: float = math.tangent(0.0)`,
	},

	// time: time
	"time.calendar": {
		En: "Splits seconds since the 1970-01-01 UTC epoch into seven integers: year, month, day, hour, minute, second, weekday.",
		Eg: `let stamp: Calendar = time.calendar(time.now())`,
	},
	"time.elapsed": {
		En: "How many seconds this program has been running, with the fraction.",
		Eg: `let took: float = time.elapsed()`,
	},
	"time.now": {
		En: "Seconds since the 1970-01-01 UTC epoch.",
		Eg: `let at: int = time.now()`,
	},
	"time.sleep": {
		En: "Waits the given duration before continuing. A negative value counts as 0, and 0 yields the current time slice.",
		Eg: `time.sleep(20)`,
	},
	"time.utc_offset": {
		En: "How many minutes the local timezone is ahead of UTC: 480 for UTC+8, -300 for UTC-5. A timezone that observes summer time reports the offset in effect right now, so the same program can answer differently in summer and winter. When the timezone cannot be read it returns 0 and throws nothing.",
		Eg: `let offset: int = time.utc_offset()`,
	},
	"time.format_utc": {
		En: "Lays out seconds since 1970 as UTC text. The pattern recognizes six tokens: yyyy (4-digit year), MM, dd, HH, mm, ss; every other byte is copied through and short fields get a leading zero.",
		Eg: `let stamp: string = time.format_utc(0, "yyyy-MM-dd HH:mm:ss")`,
	},

	// ---- file: reading and writing files
	"file.append": {
		En: "Appends at the end, creating the file when it does not exist; a failure is 10042 as well.",
		Eg: `file.append("note.txt", "第二行\n")`,
	},
	"file.copy": {
		En: "Copies the whole file, overwriting an existing target. An unreadable source is 10041, a failed write is 10042.",
		Eg: `file.copy("a.txt", "b.txt")`,
	},
	"file.ensure_directories": {
		En: "Creates every missing level at once. True means the path's directories now exist, false means they could not be created; it never throws. UNC paths return false.",
		Eg: `let made: boolean = file.ensure_directories("out/report/2026")`,
	},
	"file.make_directory": {
		En: "Creates one directory. True when it was created now, false when it already existed. A missing parent throws 10046.",
		Eg: `let one: boolean = file.make_directory("out")`,
	},
	"file.exists": {
		En: "Asks without throwing; a path the system cannot take still throws 51 — malformed, not missing.",
		Eg: `let here: boolean = file.exists("a.txt")`,
	},
	"file.is_directory": {
		En: "Tells whether the path is a directory; a path that does not exist returns false, and it never throws.",
		Eg: `let isDir: boolean = file.is_directory("out")`,
	},
	"file.list_names": {
		En: "Lists the names inside a directory, without . and .., in no guaranteed order.",
		Eg: `let names: list<string> = file.list_names(".")`,
	},
	"file.list_names_paths": {
		En: "Same listing, but each name carries the directory in front, so a result can be opened directly.",
		Eg: `let paths: list<string> = file.list_names_paths(".")`,
	},
	"file.modified": {
		En: "The last write time, counted in seconds from 1970-01-01, the same basis as time.now().",
		Eg: `let when: int = file.modified("a.txt")`,
	},
	"file.read": {
		En: "Reads a whole file: 10041 when the read fails, 10051 when the path cannot be given to the system, 10044 when the content is not valid UTF-8.",
		Eg: `let body: string = file.read("a.txt")`,
	},
	"file.read_bytes": {
		En: "Reads a whole file as bytes, with no encoding check and no BOM stripped; a directory is 10041 too.",
		Eg: `let raw: bytes = file.read_bytes("a.bin")`,
	},
	"file.open_lines": {
		En: "Opens a UTF-8 text file for streaming line-by-line reading and returns a single-owner FileReader handle. Throws 10041 when opening fails or 10051 for an unusable path; releases the handle automatically at scope exit unless close() was called first.",
		Eg: `let r: FileReader = file.open_lines("a.txt")` + "\n" + `let line: string = r.read_line()`,
	},
	"filereader.read_line": {
		En: "Reads the next line from the file (stripping \\n or \\r\\n, and stripping a leading UTF-8 BOM on the first read), returning an empty string for blank lines and null at end of file. Throws 10044 on invalid UTF-8, 10041 on a read failure, or 10124 if the handle is closed or invalid.",
		Eg: `let r: FileReader = file.open_lines("a.txt")` + "\n" + `let line: string = r.read_line()`,
	},
	"filereader.close": {
		En: "Closes the underlying file handle and releases the read buffer. Calling close() more than once is a no-op; subsequent read_line() calls give 10124.",
		Eg: `let r: FileReader = file.open_lines("a.txt")` + "\n" + `r.close()`,
	},
	"file.read_bytes_from": {
		En: "Reads from byte at, at most count bytes; a position past the end returns an empty text.",
		Eg: `let head: string = file.read_bytes_from("a.txt", 0, 16)`,
	},
	"file.is_readonly": {
		En: "The operating system's read-only flag, asked for as the flag itself.",
		Eg: `let ro: boolean = file.is_readonly("a.txt")`,
	},
	"file.remove": {
		En: "Deletes a file; a failed delete throws 10041.",
		Eg: `file.remove("a.txt")`,
	},
	"file.remove_directory": {
		En: "Deletes an empty directory; if anything is inside it throws 10041 saying the directory could not be removed.",
		Eg: `file.remove_directory("out")`,
	},
	"file.remove_tree": {
		En: "Deletes the contents along with the tree: files first, then directories against the order they were found, so each parent is already empty when its turn comes, and the root itself last. A failed delete inside throws: files and directories both give 10041, the same sentences file.remove and file.remove_directory use, while a root that does not exist or is not a directory gives 10043.",
		Eg: `file.remove_tree("out")`,
	},
	"file.rename": {
		En: "Renames, or moves within the same volume; an occupied target or a missing source is 10047.",
		Eg: `file.rename("old.txt", "new.txt")`,
	},
	"file.size": {
		En: "How many bytes the file holds. A missing path is 10045, a directory is 10043.",
		Eg: `let bytes_of_a: int = file.size("a.txt")`,
	},
	"file.list_names_tree": {
		En: "Lists every entry under a directory, the directory itself counted once, each one a path that can be opened as returned. . and .. are left out, and so is the root a second time (it is already the argument); the order follows what the system hands back. The walk stops 64 levels down: link points and mount points can describe a walk that never ends, and a depth limit is preferred over a program that walks forever.",
		Eg: `let every: list<string> = file.list_names_tree(".")`,
	},
	"file.write": {
		En: "Writes a whole file, replacing whatever was there; a failed write throws 10042.",
		Eg: `file.write("a.txt", "第一行\n")`,
	},
	"file.write_at": {
		En: "Overwrites starting at byte at, leaving the rest untouched; it does not create a missing file.",
		Eg: `file.write_at("a.txt", 0, "甲")`,
	},
	"file.write_bytes": {
		En: "Writes a whole bytes block, replacing existing content and creating the file when it is missing.",
		Eg: `file.write_bytes("a.bin", bytes.allocate(4))`,
	},

	// ---- path: paths
	"path.directory_name": {
		En: "Takes the parent directory without its trailing separator; a path with no separator yields an empty text.",
		Eg: `let parent: string = path.directory_name("C:/work/demo.nf")`,
	},
	"path.exists": {
		En: "Tells whether a file or directory exists without throwing; a path the system cannot take, such as an empty string, throws 51.",
		Eg: `let there: boolean = path.exists("C:/work")`,
	},
	"path.extension": {
		En: "Takes what follows the last dot, or an empty text when there is none.",
		Eg: `let ext: string = path.extension("demo.nf")`,
	},
	"path.file_name": {
		En: "Takes the last segment, extension included; a path made only of separators yields an empty text.",
		Eg: `let leaf: string = path.file_name("C:/work/demo.nf")`,
	},
	"path.is_absolute": {
		En: "Tells whether a path is absolute. A leading slash of either kind always is; so is a letter followed by a colon in the first two characters, where F:/a, F: and F:a all count and F:a on this machine means from the current directory of that drive. Only the spelling is looked at, never whether the drive exists: that is what path.exists and file.exists are for.",
		Eg: `let absolute: boolean = path.is_absolute("F:/a")`,
	},
	"path.join": {
		En: "Joins a path, adding separators as this machine writes them; it only touches strings, not the system.",
		Eg: `let full: string = path.join("C:/work", "demo.nf")`,
	},

	// ---- environment: environment variables and the current directory
	"environment.current_directory": {
		En: "Returns the directory the program runs in, written the way this machine does it; throws 10060 when it cannot be read.",
		Eg: `let here: string = environment.current_directory()`,
	},
	"environment.get": {
		En: "Reads an environment variable. A variable that does not exist throws 10061 rather than giving an empty text or null.",
		Eg: `let windir: string = environment.get("SystemRoot")`,
	},
	"environment.set": {
		En: "Sets an environment variable, for this program only; throws 10060 for a name that is too long or contains =.",
		Eg: `environment.set("NEF_DEMO", "甲")`,
	},
	"environment.change_directory": {
		En: "Changes the current directory. True when it changed, false when it did not; an invalid path throws 10051.",
		Eg: `let moved: boolean = environment.change_directory("F:/")`,
	},
	"environment.unset": {
		En: "Removes an environment variable, again for this program only; removing one that is not there does nothing and throws nothing.",
		Eg: `environment.unset("NEF_DEMO")`,
	},
	"environment.names": {
		En: "Lists the names of all environment variables in this process as a list<string>. Names only, no values; the order is whatever the system gives, not sorted.",
		Eg: `let names:list<string> = environment.names()`,
	},

	// ---- regular_expression: regular expressions
	"regular_expression.find": {
		En: "Every match, in the order they appear.",
		Eg: `let hits: list<string> = regular_expression.find("甲1乙2", "[0-9]")`,
	},
	"regular_expression.matches": {
		En: "Whether the pattern matches anywhere in the text.",
		Eg: `let ok: boolean = regular_expression.matches("甲1乙", "[0-9]")`,
	},
	"regular_expression.replace": {
		En: "Replaces every match with the given text and returns a new text.",
		Eg: `let out: string = regular_expression.replace("甲1乙2", "[0-9]", "_")`,
	},
	"regular_expression.split": {
		En: "Splits the text wherever the pattern matches.",
		Eg: `let parts: list<string> = regular_expression.split("甲,乙;丙", "[,;]")`,
	},

	// ---- json: parsing JSON. Taking a position is written `tree[key]` or `tree[index]`, and the count is `length(tree)`.
	"json.take": {
		En: "Takes the value under a key off the tree and hands it to the caller: that position reads null afterwards while the key stays. Use this one to bind the value to a name.",
		Eg: `let tree: Json = json.parse("{\"a\": 1}")` + "\n" + `let one: Json = tree.take("a")`,
	},
	"json.explain": {
		En: "One sentence with the line and column, such as line 1 column 15: a value belongs here. An empty text when the text is fine.",
		Eg: `let why: string = json.explain("{")`,
	},
	"json.contains": {
		En: "Whether an object has that key.",
		Eg: `let tree: Json = json.parse("{\"a\": 1}")` + "\n" + `let seen: boolean = tree.contains("a")`,
	},
	"json.take_at": {
		En: "Takes the element at a position off the tree and hands it to the caller: that position reads null afterwards while the count stays. Use this one to bind the value to a name.",
		Eg: `let tree: Json = json.parse("[1, 2]")` + "\n" + `let second: Json = tree.take_at(1)`,
	},
	"json.keys": {
		En: "Returns every key of an object, in the order they appear in the text; a node that is not an object returns an empty list. The result is a copy: the keys stay where they are in the tree.",
		Eg: `let tree: Json = json.parse("{\"a\": 1}")` + "\n" + `let names: list<string> = tree.keys()`,
	},
	"json.kind": {
		En: "Returns which kind this value is, one of the six words null, boolean, number, string, array, object.",
		Eg: `let tree: Json = json.parse("[]")` + "\n" + `let which: string = tree.kind()`,
	},
	"json.parse": {
		En: "Returns the tree root when the text parses and null when it does not. To learn why, call json.explain with the same text right after.",
		Eg: `let tree: Json = json.parse("{\"a\": 1}")`,
	},
	"json.to_boolean": {
		En: "Reads the node as a boolean, falling back to the second argument when it is not a boolean.",
		Eg: `let tree: Json = json.parse("true")` + "\n" + `let flag: boolean = tree.to_boolean(false)`,
	},
	"json.to_int": {
		En: "Reads the node as an integer, falling back to the second argument when it is not an integer.",
		Eg: `let tree: Json = json.parse("7")` + "\n" + `let n: int = tree.to_int(0)`,
	},
	"json.to_float": {
		En: "Reads the node as a float, falling back to the second argument when it is not a float.",
		Eg: `let tree: Json = json.parse("7")` + "\n" + `let f: float = tree.to_float(0.0)`,
	},
	"json.to_text": {
		En: "Reads the node as text and returns a copy; a node of any other kind returns null.",
		Eg: `let tree: Json = json.parse("\"甲\"")` + "\n" + `let s: string = tree.to_text()`,
	},
	"json.to_json": {
		En: "Renders this node and everything under it as one JSON text, byte for byte what console.print shows for a Json; a position that was read out comes back as null.",
		Eg: `let tree: Json = json.parse("{\"a\": 1}")` + "\n" + `let printed: string = tree.to_json()`,
	},
	"json.empty_object": {
		En: "Makes an empty tree shaped like an object: no members yet, and set(key, value) or tree[key] = value puts them in.",
		Eg: `let body: Json = json.empty_object()`,
	},
	"json.empty_array": {
		En: "Makes an empty tree shaped like an array: add(value) appends, insert_at(index, value) puts one in the middle.",
		Eg: `let row: Json = json.empty_array()`,
	},
	"json.from_value": {
		En: "Converts a program value into a JSON tree: scalar values become nodes, a list becomes an array, and a dict, struct or class becomes an object, recursively. The source value is only read and keeps its ownership; the result is a new tree. Bytes, handles and hashsets have no JSON representation and are rejected during checking.",
		Eg: `let scores: list<int> = [90, 92]` + "\n" + `let tree: Json = json.from_value(scores)`,
	},
	"json.to_value": {
		En:     "Reads a JSON tree into a value of the explicitly named type T, written json.to_value<T>(doc). Int, byte, float, boolean, string, enum, list, string-keyed dict, struct and class are supported; types are checked strictly with no implicit conversions. A struct or class reads object fields by name and a list reads array elements in order. The source tree is only read and keeps its ownership. On a missing field or a shape mismatch, code 10115 is thrown with the full path, such as $.items[2].name, and everything built so far is released.",
		Throws: "10115 if the tree does not match T, including a missing field or a wrong value kind",
		Eg:     `struct Point { x: int }` + "\n" + `let tree: Json = json.parse("{\"x\":1}")` + "\n" + `let p: Point = json.to_value<Point>(tree)`,
	},
	"json.schema": {
		En: "Returns a compile-time JSON Schema (Draft 2020-12) string describing type T, written json.schema<T>(). Folded to a constant string at compile time with zero runtime reflection, honoring @json wire names, @json(skip), @json(allow_extra), optional/nullable fields, and strict enum member values.",
		Eg: `struct Point { x: int }` + "\n" + `let s: string = json.schema<Point>()`,
	},
	"json.set": {
		En: "Inserts a key-value pair into an object. An existing key is replaced; a new key is appended. Keys and values are copied or moved into the tree, so the caller keeps ownership except when a Json tree is moved.",
		Eg: `let body: Json = json.empty_object()` + "\n" + `body.set("name", "nef")`,
	},
	"json.add": {
		En: "Appends one value to an array. Doing it to an object throws code 10114 on the spot.",
		Eg: `let row: Json = json.empty_array()` + "\n" + `row.add(3)`,
	},
	"json.insert_at": {
		En: "Puts one value into an array before that position; a position equal to the length appends. A position outside the range throws code 10031, the same boundary as xs.insert_at.",
		Eg: `let row: Json = json.empty_array()` + "\n" + `row.insert_at(0, 3)`,
	},
	"json.remove": {
		En: "Takes that key and its value off the tree, answering true when the key was there and false when it was not. The value taken off is dismantled.",
		Eg: `let tree: Json = json.parse("{\"a\": 1}")` + "\n" + `let gone: boolean = tree.remove("a")`,
	},
	"json.remove_at": {
		En: "Takes the element at a position off the array and hands it to the caller while the rest shift forward. The node taken off belongs to the name that receives it; a position outside the range throws code 10031.",
		Eg: `let row: Json = json.parse("[1, 2]")` + "\n" + `let last: Json = row.remove_at(1)`,
	},
	"json.clear": {
		En: "Dismantles everything under this node and keeps the object or array itself for further use. The length is 0 afterwards, and a block still on loan is caught (code 10097).",
		Eg: `let row: Json = json.parse("[1, 2]")` + "\n" + `row.clear()`,
	},

	// ---- bytes: byte blocks
	"bytes.from_base64": {
		En: "The inverse of b.to_base64(). The three shape checks match the text side exactly; the decoded bytes are kept as they are, with no encoding check.",
		Eg: `let raw: bytes = bytes.from_base64("5Li55Li6")`,
	},
	"bytes.join": {
		En: "Concatenates the blocks in a list into one new block, inserting nothing between them. The length is settled once, and data received off the network piece by piece has to be kept contiguous: this is how two blocks become one. An element that is a null handle throws 10092, the same sentence text.join uses, and an empty list gives an empty block. To insert a separator, make the separator a block of its own and put it in the list.",
		Eg: `let whole: bytes = bytes.join([bytes.allocate(2), bytes.allocate(2)])`,
	},
	"bytes.allocate": {
		En: "Creates a block of the given length, zero-filled. A negative length throws 10030.",
		Eg: `let buf: bytes = bytes.allocate(64)`,
	},
	"bytes.deflate_compress": {
		En: "Writes a raw RFC 1951 deflate stream using fixed-Huffman coding and a 32 KiB LZ77 window. The input is only read; the result is a new byte block.",
		Eg: `let packed: bytes = bytes.deflate_compress(bytes.allocate(8))`,
	},
	"bytes.deflate_decompress": {
		En:     "Reads a raw RFC 1951 deflate stream, also accepting a zlib (RFC 1950) wrapper. The input is only read; the result is a new byte block.",
		Throws: "10119 if the stream is not valid deflate data",
		Eg:     `let raw: bytes = bytes.allocate(8)` + "\n" + `let back: bytes = bytes.deflate_decompress(bytes.deflate_compress(raw))`,
	},
	"bytes.gzip_compress": {
		En: "Writes an RFC 1952 gzip container: a ten-byte header, a deflate stream, then CRC32 and the original length. Timestamps and file names are left empty.",
		Eg: `let data: bytes = bytes.allocate(8)` + "\n" + `let gz: bytes = bytes.gzip_compress(data)`,
	},
	"bytes.gzip_decompress": {
		En:     "Reads an RFC 1952 gzip container, skips optional header fields, and verifies both CRC32 and the stored length. The input is only read; the result is a new byte block.",
		Throws: "10119 if the header, deflate stream, CRC32 or length is wrong",
		Eg:     `let raw: bytes = bytes.allocate(8)` + "\n" + `let data: bytes = bytes.gzip_decompress(bytes.gzip_compress(raw))`,
	},
	"bytes.slice": {
		En: "Takes [start, end) into a new block, with the same boundary rules as list.slice and string.slice.",
		Eg: `let head: bytes = bytes.allocate(8).slice(0, 4)`,
	},
	"bytes.to_base64": {
		En: "Writes the block as Base64 text using RFC 4648's standard alphabet.",
		Eg: `let code: string = bytes.allocate(3).to_base64()`,
	},

	// ---- net and http: networking
	"net.connect": {
		En:     "Opens a TCP connection to a host name or an IP address. The port and the timeout in milliseconds are integers.",
		Throws: "10101 if the connection fails, 10102 on timeout, 10103 if the host name cannot be resolved, or 10104 for an invalid address or port",
		Eg:     `let sock: Socket = net.connect("127.0.0.1", 8080, 1000)`,
	},
	"net.listen": {
		En: "Listens on a local port for incoming connections. The optional second argument is the bind address in IPv4 dotted-decimal form, defaulting to 0.0.0.0 (all interfaces); pass 127.0.0.1 to accept loopback only. A port already in use or a bad address throws 10104.",
		Eg: `let gate: Listener = net.listen(8080, "127.0.0.1")`,
	},
	"http.get": {
		En: "Sends a GET request and returns its status, headers and body; omitting headers appends none. A wrapper over http.request with the method fixed to GET and the last two switches left default; pass your list of \"name: value\" lines as headers to send custom headers such as an Authorization line.",
		Eg: `let page: Response = http.get("https://example.com/", ["Authorization: Bearer abc123"])`,
	},
	"http.post": {
		En: "Sends a POST request with the given bytes as the body, unchanged; a Json works in the same slot and goes out as the text it renders to. Omitting headers appends none. A wrapper over http.request with the method fixed to POST; pass your list of \"name: value\" lines as headers to send custom headers.",
		Eg: `let page: Response = http.post("https://example.com/", bytes.allocate(2), ["Content-Type: application/octet-stream"])`,
	},
	"http.request": {
		En: "Sends one request and returns its status, headers and body. The method is one of GET, POST, PUT, DELETE, PATCH, HEAD, OPTIONS (case-insensitive); anything else throws 10108. Each header is one \"name: value\" line; an empty name, a missing colon or an embedded CR/LF throws 10109 naming the line. A true ignore_cert_error skips all five certificate checks, for controlled test environments only. max_body_bytes caps the body: 0 means no cap, a negative value throws 10107, exceeding it throws 10106. Supplying Authorization, Cookie or Proxy-Authorization turns off automatic redirects for that one request. Compressed responses are unpacked before body is returned: gzip by the system, deflate by the library itself (both zlib-wrapped and raw); a body that will not unpack throws 10113, and max_body_bytes is measured on the unpacked size.",
		Eg: `let r: Response = http.request("GET", "https://example.com/", null, ["Accept: application/json"])`,
	},
	"response.header": {
		En: "Looks up one response header by name, ignoring letter case and trimming spaces around its name and value. Returns the first matching value, or null when there is no such header.",
		Eg: `let r: Response = http.get("https://example.com/")` + "\n" + `console.print(r.header("Content-Type"))`,
	},
	"response.header_all": {
		En: "Looks up every response header with this name, ignoring letter case and trimming spaces around the names and values. Returns a new list of values in response order, empty when there is no such header.",
		Eg: `let r: Response = http.get("https://example.com/")` + "\n" + `console.print(r.header_all("Set-Cookie"))`,
	},
	"http.stream": {
		En: "Opens a GET request and returns a single-owner HttpStream handle. The response body is not read here: call read(max_bytes) repeatedly until it returns an empty block. An omitted headers list appends no request headers; timeout_ms covers the system's resolve, connect, send and receive phases. The handle closes itself at the end of its scope unless close() was called first; an invalid or already closed handle gives 10120, a read failure gives 10121, and a full handle table gives 10122.",
		Eg: `let s: HttpStream = http.stream("https://example.com/", [], 5000)`,
	},
	"httpstream.read": {
		En: "Reads at most max_bytes of the response body and returns them as a new Bytes block; an empty block means the response is over. The value is clamped to the range 1..4096 (one WinHTTP read round). A closed or stale handle gives 10120; a system read failure gives 10121.",
		Eg: `let s: HttpStream = http.stream("https://example.com/")` + "\n" + `let chunk: Bytes = s.read(4096)`,
	},
	"httpstream.header": {
		En: "Looks up one response header case-insensitively on an open stream, returning the first trimmed value or null. A closed or stale handle gives 10120.",
		Eg: `let s: HttpStream = http.stream("https://example.com/")` + "\n" + `console.print(s.header("Content-Type"))`,
	},
	"httpstream.header_all": {
		En: "Looks up all response headers with this name case-insensitively on an open stream, returning a new list of trimmed values in response order. A closed or stale handle gives 10120.",
		Eg: `let s: HttpStream = http.stream("https://example.com/")` + "\n" + `console.print(s.header_all("Set-Cookie"))`,
	},
	"httpstream.close": {
		En: "Closes the session, connection and request held by this stream and makes the name a null handle right away. A second close on the same name gives 10120.",
		Eg: `let s: HttpStream = http.stream("https://example.com/")` + "\n" + `s.close()`,
	},

	// ---- process: processes
	"process.start": {
		En: "Starts a program. The command line is handed to the system as written: the language neither splits arguments nor adds quotes.",
		Eg: `let child: Process = process.start("cmd /c ver")`,
	},
	"process.run": {
		En: "Runs a program to completion and returns its exit code together with everything it wrote to stdout and stderr. The command line is handed to the system as written (no splitting and no added quotes). An omitted or empty working_dir inherits the caller's current directory. Both streams are drained concurrently, so a child that fills one pipe while writing nothing to the other cannot deadlock. Start failures keep code 10111 with the system number; pipe failures are 10116 (\"failed to start process\" with the system number), a failed output reader is 10117 (\"cannot start this thread\") and a capture buffer that cannot get memory is 10118 (\"cannot get memory from the operating system\").",
		Eg: `let r:ProcessResult = process.run("cmd /c ver", "")` + "\n" + `console.print(r.exit_code, length(r.stdout), length(r.stderr))`,
	},
	"process.exec": {
		En: "Runs an executable path with a separate list of arguments (escaped per platform rules without shell interpretation) and optional timeout_ms (0 or negative waits indefinitely). Returns a ProcessResult even on non-zero exit codes; throws 10111 on start failure and 10123 on timeout (terminating the child and closing all pipes).",
		Eg: `let r: ProcessResult = process.exec("cmd.exe", ["/c", "echo", "hello"], 5000)`,
	},
	"process.wait": {
		En: "Waits until the child exits and returns its own exit code. The language does not decide for you that 0 means success: write if (p.wait() != 0) to make that judgement. A wait that fails, or an exit code that cannot be read, is 10110 (cannot wait for that program, cannot read that program's exit code) and carries the system's number too. A name that is no longer a handle gives 10092.",
		Eg: `let child: Process = process.start("cmd /c ver")` + "\n" + `let code: int = child.wait()`,
	},
	"process.close": {
		En: "Stops waiting: a running child is terminated, the handle is closed, and the name becomes a null handle right there.",
		Eg: `let child: Process = process.start("cmd /c ver")` + "\n" + `child.close()`,
	},

	// ---- thread: threads
	"thread.start": {
		En: "Starts a thread running that function and hands back a handle (Thread<int>, Thread<string> - the argument in brackets is the started function's return type). The first parameter is either a written top-level function name or an fn name; that function takes exactly one 'take' parameter and must return a value, and the second parameter is what it receives. The value handed in transfers ownership via 'take': the old name is void from that moment. Only types whose release does not recurse may cross - the value types, text and class handles; containers, bytes, Json, boxes, system handles and function values (the first parameter aside) are refused at compile time because their release point has not been settled per thread. A hundred and twenty-eight live threads give 10095; when the system cannot start the thread the code is 10096 with the system's number attached.",
		Eg: "method worker(take n:int):int {\n    return n * 2\n}\nlet t: Thread<int> = thread.start(worker, 21)\nconsole.print(t.wait())",
	},
	"thread.wait": {
		En: "Waits for the thread to finish and returns the value its function produced. When the thread ended on an uncaught throw, this raises code 10094 - that thread's own error line and call chain were printed first. After one wait the name is an empty handle, and waiting again gives 10092. Nothing needs writing when the name reaches the end of its scope: the language waits once and releases that thread's runtime state, and that automatic wait does not raise 10094.",
		Eg: "method worker(take n:int):int {\n    return n * 2\n}\nlet t: Thread<int> = thread.start(worker, 21)\nlet half: int = t.wait()",
	},
	"thread.number": {
		En: "Returns this thread's position in the thread table. It is a number for people to read (debugging, printing), not something to wait with - waiting goes through wait().",
		Eg: "method worker(take n:int):int {\n    return n\n}\nlet t: Thread<int> = thread.start(worker, 1)\nconsole.print(t.number())",
	},
	"thread.wait_timeout": {
		En: "Waits up to timeout_ms milliseconds for the thread to finish, returning true if finished or false on timeout. Negative timeouts are treated as 0 (non-blocking poll). Does not consume the handle: call wait() afterwards to retrieve the result and release the slot. Throws 10092 if the handle is null or already waited.",
		Eg: "method worker(take n:int):int {\n    return n\n}\nlet t: Thread<int> = thread.start(worker, 1)\nlet done: boolean = t.wait_timeout(1000)",
	},
	"channel.new": {
		En: "Creates a bounded channel with capacity cap for elements of type T. A non-positive capacity throws 10030; the channel's reference count starts at 1.",
		Eg: "let ch: Channel<int> = channel.new<int>(4)",
	},
	"channel.clone": {
		En: "Returns another handle to the same channel with the reference count increased by one, so the copy can be moved to another thread. Every clone must be released once.",
		Eg: "let ch: Channel<int> = channel.new<int>(4)\nlet copy: Channel<int> = ch.clone()",
	},
	"channel.send": {
		En: "Hands ownership of val to the channel, blocking while the buffer is full. Throws 10126 if the channel is closed; when closed the value is destroyed.",
		Eg: "let ch: Channel<int> = channel.new<int>(4)\nlet v:int = 7\nch.send(take v)",
	},
	"channel.recv": {
		En: "Takes the next element out of the channel, blocking while the buffer is empty. Throws 10126 if the channel is closed and empty.",
		Eg: "let ch: Channel<int> = channel.new<int>(4)\nlet v:int = 7\nch.send(take v)\nlet got:int = ch.recv()",
	},
	"channel.close": {
		En: "Marks the channel closed and wakes all waiting senders and receivers. Idempotent; the handle still releases its reference on scope exit.",
		Eg: "let ch: Channel<int> = channel.new<int>(4)\nch.close()",
	},

	// ---- list: lists
	"list.add": {
		En: "Appends one element at the end.",
		Eg: "let xs: list<int> = [1, 2]\nxs.add(3)",
	},
	"list.add_all": {
		En: "Appends another list at the end; the source list is unchanged.",
		Eg: "let xs: list<int> = [1, 2]\nxs.add_all([3, 4])",
	},
	"list.clear": {
		En: "Empties the list; the elements taken out are destroyed at the end of the statement.",
		Eg: "let xs: list<int> = [1, 2]\nxs.clear()",
	},
	"list.contains": {
		En: "Asks whether the list holds an equal element.",
		Eg: "let xs: list<int> = [1, 2]\nlet has: boolean = xs.contains(2)",
	},
	"list.first": {
		En: "Takes the first element; on an empty list it throws 10031.",
		Eg: "let xs: list<int> = [1, 2]\nlet head: int = xs.first()",
	},
	"list.index_of": {
		En: "Searches by value and returns the position of the first equal element, or -1 when there is none.",
		Eg: "let xs: list<int> = [1, 2]\nlet at: int = xs.index_of(2)",
	},
	"list.insert_at": {
		En: "Inserts at a position, shifting that element and everything after it one place back.",
		Eg: "let xs: list<int> = [1, 2]\nxs.insert_at(0, 9)",
	},
	"list.last": {
		En: "Takes the last element; on an empty list it throws 10031.",
		Eg: "let xs: list<int> = [1, 2]\nlet tail: int = xs.last()",
	},
	"list.remove": {
		En: "Removes the first element equal to it and answers whether it was there: true when removed, false when not. The removed element is destroyed on the spot.",
		Eg: "let xs: list<int> = [1, 2]\nxs.remove(2)",
	},
	"list.sort_by": {
		En: "Orders by a comparator: by takes two elements and returns an int - negative puts the first first, positive the second, zero keeps the original order. The sort is in place and any element type is accepted.",
		Eg: "method by_length(a: string, b: string): int { return length(a) - length(b) }\nlet xs: list<string> = [\"甲乙\", \"丙\"]\nxs.sort_by(by_length)",
	},
	"list.remove_at": {
		En: "Removes the element at a position and returns it.",
		Eg: "let xs: list<int> = [1, 2]\nlet taken: int = xs.remove_at(0)",
	},
	"list.reverse": {
		En: "Reverses the list in place.",
		Eg: "let xs: list<int> = [1, 2]\nxs.reverse()",
	},
	"list.slice": {
		En: "Takes [start, end) into a new list.",
		Eg: "let xs: list<int> = [1, 2, 3]\nlet part: list<int> = xs.slice(1, 3)",
	},
	"list.sort": {
		En: "Sorts in place using the elements' own ordering.",
		Eg: "let xs: list<int> = [2, 1]\nxs.sort()",
	},
	"list.to_set": {
		En: "Deduplicates and returns a new hashset.",
		Eg: "let xs: list<int> = [1, 1]\nlet only: hashset<int> = xs.to_set()",
	},

	// ---- dict: dictionaries
	"dict.set": {
		En: "Adds a key with its value; an existing key is a compile error — write d[key] = value to change it.",
		Eg: "let d: dict<string, int> = {}\nd.set(\"甲\", 1)",
	},
	"dict.clear": {
		En: "Empties the dictionary; every entry is removed and owned keys and values are destroyed.",
		Eg: "let d: dict<string, int> = {\"甲\": 1}\nd.clear()",
	},
	"dict.contains": {
		En: "Asks whether a key is present, without throwing.",
		Eg: "let d: dict<string, int> = {}\nlet has: boolean = d.contains(\"甲\")",
	},
	"dict.get": {
		En: "Reads a key, returning the fallback when it is absent; the fallback is handed over even when it is not used.",
		Eg: "let d: dict<string, int> = {}\nlet n: int = d.get(\"甲\", 0)",
	},
	"dict.keys": {
		En: "Returns a new list<K> of every key.",
		Eg: "let d: dict<string, int> = {}\nlet names: list<string> = d.keys()",
	},
	"dict.remove": {
		En: "Removes a key and answers whether it was there: true when removed, false when not. A key that is not there throws nothing and leaves the container as it was. The record removed is destroyed on the spot.",
		Eg: "let d: dict<string, int> = {}\nd.set(\"甲\", 1)\nd.remove(\"甲\")",
	},
	"dict.take": {
		En: "Takes the value under a key out for the name that receives it. That bucket position then reads back as null while the entry stays in the container (contains is still true and length does not drop); a missing key throws 10032. A value type, which is a copy, has no take: read it once and it is yours, use remove to drop the entry.",
		Eg: "class Note { body:string }\nlet d: dict<string, Note> = {}\nd.set(\"甲\", new Note(body: \"第一段\"))\nlet one: Note = d.take(\"甲\")",
	},
	"dict.values": {
		En: "Returns a new list<V> of every value.",
		Eg: "let d: dict<string, int> = {}\nlet all: list<int> = d.values()",
	},

	// ---- hashset: sets
	"hashset.add": {
		En: "Adds an element; one already in the set leaves that spot alone.",
		Eg: "let s: hashset<int> = {}\ns.add(1)",
	},
	"hashset.clear": {
		En: "Empties the set; every element is removed and owned elements are destroyed.",
		Eg: "let s: hashset<int> = {1}\ns.clear()",
	},
	"hashset.contains": {
		En: "Asks whether the set holds that element.",
		Eg: "let s: hashset<int> = {}\nlet has: boolean = s.contains(1)",
	},
	"hashset.difference": {
		En: "Difference: the elements in this set but not the other, as a new set.",
		Eg: "let a: hashset<int> = {}\nlet b: hashset<int> = {}\nlet rest: hashset<int> = a.difference(b)",
	},
	"hashset.intersect": {
		En: "Intersection: the elements both sets have, as a new set.",
		Eg: "let a: hashset<int> = {}\nlet b: hashset<int> = {}\nlet both: hashset<int> = a.intersect(b)",
	},
	"hashset.remove": {
		En: "Removes an element and answers whether it was there: true when removed, false when not. One that is not there throws nothing and leaves the set alone.",
		Eg: "let s: hashset<int> = {}\ns.add(1)\ns.remove(1)",
	},
	"hashset.union": {
		En: "Union: both sets' elements together, as a new set.",
		Eg: "let a: hashset<int> = {}\nlet b: hashset<int> = {}\nlet all: hashset<int> = a.union(b)",
	},

	// ---- string: members on text
	"string.contains": {
		En: "Whether the text contains what you are looking for.",
		Eg: `let hit: boolean = "甲乙".contains("乙")`,
	},
	"string.ends_with": {
		En: "Whether the text ends with the given content; an empty argument counts as a match.",
		Eg: `let ok: boolean = "甲乙".ends_with("乙")`,
	},
	"string.index_of": {
		En: "The code point of the first match, or -1 when there is none; an empty needle is taken at position 0.",
		Eg: `let at: int = "甲乙丙".index_of("乙")`,
	},
	"string.last_index_of": {
		En: "Searches from the end backwards and returns the first match it finds that way, or -1.",
		Eg: `let at: int = "甲乙甲".last_index_of("甲")`,
	},
	"string.pad_end": {
		En: "Pads at the end up to the given width, counted in code points exactly like length.",
		Eg: `let cell: string = "7".pad_end(3, "0")`,
	},
	"string.pad_start": {
		En: "Pads at the start up to the given width, counted in code points exactly like length.",
		Eg: `let cell: string = "7".pad_start(3, "0")`,
	},
	"string.repeat": {
		En: "Repeats the text that many times; 0 or a negative count returns an empty text. A result too large to size throws code 10013.",
		Eg: `let line: string = "-".repeat(3)`,
	},
	"string.replace": {
		En: "Replaces and returns a new text.",
		Eg: `let out: string = "甲乙".replace("乙", "丙")`,
	},
	"string.slice": {
		En: "Takes [start, end); a negative index, start above end, or end past the length all throw 10031.",
		Eg: `let part: string = "甲乙丙".slice(1, 3)`,
	},
	"string.split": {
		En: "Splits on the separator.",
		Eg: `let parts: list<string> = "甲,乙".split(",")`,
	},
	"string.starts_with": {
		En: "Whether the text starts with the given content; an empty argument counts as a match.",
		Eg: `let ok: boolean = "甲乙".starts_with("甲")`,
	},
	"string.to_bytes": {
		En: "Returns the text's UTF-8 bytes as a block, without a BOM; an empty text gives an empty block.",
		Eg: `let raw: bytes = "甲乙".to_bytes()`,
	},
	"string.to_list": {
		En: "Splits the text into a list of code points.",
		Eg: `let chars: list<unicode> = "甲乙".to_list()`,
	},
	"string.to_lower": {
		En: "Lowercases the text, handling ASCII characters only.",
		Eg: `let low: string = "ABC".to_lower()`,
	},
	"string.to_upper": {
		En: "Uppercases the text, handling ASCII characters only.",
		Eg: `let up: string = "abc".to_upper()`,
	},
	"string.trim": {
		En: "Strips whitespace at both ends.",
		Eg: `let clean: string = "  甲  ".trim()`,
	},
	"string.trim_end": {
		En: "Strips trailing whitespace only, with the same definition of whitespace as trim.",
		Eg: `let clean: string = "甲  ".trim_end()`,
	},
	"string.trim_start": {
		En: "Strips leading whitespace only, with the same definition of whitespace as trim.",
		Eg: `let clean: string = "  甲".trim_start()`,
	},

	// ---- socket and listener: sockets and listeners
	"socket.send": {
		En: "Sends the block and returns how many bytes actually went out; if the system takes only part of it the real number is reported and the rest is not retried.",
		Eg: `let sock: Socket = net.connect("127.0.0.1", 8080, 1000)` + "\n" + `let sent: int = sock.send(bytes.allocate(4))`,
	},
	"socket.send_all": {
		En: "Sends the whole block, retrying until every byte is out, and returns the total byte count (the size of the block). A failure throws 10105.",
		Eg: `let sock: Socket = net.connect("127.0.0.1", 8080, 1000)` + "\n" + `let sent: int = sock.send_all(bytes.allocate(4))`,
	},
	"socket.recv_into": {
		En: "Fills the given block with what arrives and returns the byte count; 0 once the peer has closed. The optional offset defaults to 0; a negative or past-the-end offset throws 10031.",
		Eg: `let sock: Socket = net.connect("127.0.0.1", 8080, 1000)` + "\n" + `let buf: bytes = bytes.allocate(16)` + "\n" + `let got: int = sock.recv_into(buf, 4)`,
	},
	"socket.peer_address": {
		En: "Returns the peer's address as dotted-decimal text such as 127.0.0.1; throws 10105 if it cannot be read.",
		Eg: `let gate: Listener = net.listen(8080)` + "\n" + `let peer: Socket = gate.accept()` + "\n" + `let who: string = peer.peer_address()`,
	},
	"socket.close": {
		En: "Closes early; the handle is closed anyway when the name reaches the end of its scope.",
		Eg: `let sock: Socket = net.connect("127.0.0.1", 8080, 1000)` + "\n" + `sock.close()`,
	},
	"listener.accept": {
		En: "Waits for the next connection and returns it.",
		Eg: `let gate: Listener = net.listen(8080)` + "\n" + `let peer: Socket = gate.accept()`,
	},
	"listener.close": {
		En: "Stops listening: the handle closes and the port can be bound again immediately.",
		Eg: `let gate: Listener = net.listen(8080)` + "\n" + `gate.close()`,
	},
}

// StdDoc is the English documentation of one built-in action. En is the API description,
// Throws is the optional error-code contract, and Eg is nf source that passes checking.
type StdDoc struct {
	En     string
	Throws string
	Eg     string
}

// errorCodes lists the numeric error codes mentioned in a description, in order of first
// appearance, so the hover card can show a dedicated Throws line.
func errorCodes(text string) string {
	seen := map[string]bool{}
	var codes []string
	for _, m := range errorCodeRE.FindAllString(text, -1) {
		if !seen[m] {
			seen[m] = true
			codes = append(codes, "`"+m+"`")
		}
	}
	return strings.Join(codes, ", ")
}

// raw lays out the English body of a hover card: description, error contract, then a fenced
// nf example. The hover layer prepends the nf signature block and the horizontal rule.
func (d StdDoc) raw() string {
	parts := []string{}
	if d.En != "" {
		parts = append(parts, d.En)
	}
	throws := d.Throws
	if throws == "" {
		throws = errorCodes(d.En)
	}
	if throws != "" {
		parts = append(parts, "Throws "+throws+".")
	}
	if d.Eg != "" {
		// The marker lets the hover layer separate prose from the example; it wraps the
		// example in its own nf fence. A second fence here used to leak through and leave an
		// empty code block at the end of every built-in action's card.
		parts = append(parts, "例：\n"+d.Eg)
	}
	return strings.Join(parts, "\n\n")
}

// StdDocCard returns the full hover card for a built-in action: an nf signature block, a
// horizontal rule, the English description, the error contract, and a fenced example.
func StdDocCard(dotName string) string {
	d, ok := stdDocs[dotName]
	if !ok {
		return ""
	}
	body := d.raw()
	if body == "" {
		return ""
	}
	sig := StdSignature(dotName)
	if sig == "" {
		return body
	}
	return "```nf\n" + sig + "\n```\n\n---\n\n" + body
}

// StdDocRaw returns the English body of one built-in action's hover card, looked up by dotted
// name (`console.print`, `list.add`). An unknown name returns an empty string.
func StdDocRaw(dotName string) string {
	d, ok := stdDocs[dotName]
	if !ok {
		return ""
	}
	return d.raw()
}

// groupDoc is the short English description of a standard-library group, shown when hover
// rests on a group name (a group name has no declaration line, so no signature exists).
type groupDoc struct{ En string }

var groupDocs = map[string]groupDoc{
	"console":            {"Writes to the screen and reads one line from the keyboard."},
	"text":               {"Creating, searching, splitting, joining and converting text."},
	"bytes":              {"A whole block of bytes: creation, slicing, Base64 and joining."},
	"number":             {"Writing numbers as text, in any of the four bases."},
	"math":               {"Rounding, powers, logarithms, trigonometry and random numbers."},
	"file":               {"Reading and writing whole files, appending, listing, copying, moving and deleting."},
	"path":               {"Manipulating path text only, without touching the system."},
	"environment":        {"Environment variables and the current directory."},
	"process":            {"Starting a program, waiting for it and releasing the handle."},
	"thread":             {"Starting a thread to run a function, waiting for it and taking the result back."},
	"channel":            {"Bounded channels for handing values between threads."},
	"time":               {"Current time, elapsed time, sleeping, calendar breakdown and the UTC offset."},
	"regular_expression": {"Matching, finding, replacing and splitting."},
	"json":               {"Parsing JSON, reading and writing the tree, and taking values of each kind."},
	"net":                {"The TCP client and server."},
	"http":               {"The HTTP client, backed by the system's winhttp."},
}

// GroupDoc returns the English description of one standard-library group. The first return
// value is kept empty for compatibility with existing hover callers.
func GroupDoc(group string) (zh, en string) {
	d, ok := groupDocs[group]
	if !ok {
		return "", ""
	}
	return "", d.En
}

// StdDocKeys is every key of this table; the tests compare it both ways against the real
// tables stdFuncs and stdMember.
func StdDocKeys() []string {
	out := make([]string, 0, len(stdDocs))
	for k := range stdDocs {
		out = append(out, k)
	}
	return out
}

// StdExample returns only the usage example, for the test that requires every example to
// compile.
func StdExample(dotName string) string {
	return stdDocs[dotName].Eg
}

// StdDocFor finds the documentation text by receiver name plus member name. It tries all three
// dotted-name forms: on a type (list.add, string.slice), on a module name (console.print), and
// a bare name (length). User types and package contents are not in this table and return "".
func StdDocFor(recvName string, recv Type, name string) string {
	if recv.Kind == Struct && recv.Name == "Response" {
		if d, ok := stdDocs["response."+name]; ok {
			return d.raw()
		}
	}
	if g := containerGroup(recv.Kind); g != "" {
		if d, ok := stdDocs[g+"."+name]; ok {
			return d.raw()
		}
	}
	if d, ok := stdDocs[recvName+"."+name]; ok {
		return d.raw()
	}
	if d, ok := stdDocs[name]; ok {
		return d.raw()
	}
	return ""
}
