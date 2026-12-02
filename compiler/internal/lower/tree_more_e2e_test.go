// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

package lower_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// tree_more_e2e_test.go covers the two members for traversing directory trees:
// file.list_names_tree returns all full paths of the entire tree (the directory itself also counts
// as one entry), file.remove_tree recursively deletes a directory and its contents. Both members
// actually create and delete in a temporary directory.
// Also pins the pattern string used for enumeration: `*` must be immediately followed by a 0,
// otherwise the leftover name tail from the previous round will continue, and the second
// enumeration will become "filter by that tail".

// buildTree constructs the following directory tree:
//
//	root/a.txt
//	root/b/c.txt
//	root/b/d/e.txt
func buildTree(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "乙", "丁"), 0o755); err != nil {
		t.Fatalf("setup failed: %v", err)
	}
	for name, body := range map[string]string{
		"甲.txt":                          "一",
		filepath.Join("乙", "丙.txt"):      "二二",
		filepath.Join("乙", "丁", "戊.txt"): "三三三",
	} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(body), 0o644); err != nil {
			t.Fatalf("setup failed: %v", err)
		}
	}
	return filepath.ToSlash(root)
}

func TestFileWalkPathsTree(t *testing.T) {
	d := buildTree(t)
	// Root path passed in with a trailing separator: the returned separator follows it, no mixing
	// of two kinds of slashes in the expected string
	got, code := run(t, `
let root:string = "`+d+`/"
let xs:list<string> = file.list_names_tree(root)
xs.sort()
console.print(length(xs))
for (i:int from 0 until length(xs)) {
    console.print(xs[i])
}
`)
	// When the root path ends with a separator, the first level uses that separator; deeper level
	// names themselves no longer carry a separator, what is added is the local `\` - these two
	// points follow the convention already established by file.list_names_paths.
	want := "5\n" +
		d + "/乙\n" +
		d + "/乙\\丁\n" +
		d + "/乙\\丁\\戊.txt\n" +
		d + "/乙\\丙.txt\n" +
		d + "/甲.txt\n"
	if got != want || code != 0 {
		t.Fatalf("full paths of the entire tree are wrong:\n got %q code %d\nwant %q", got, code, want)
	}

	// Root does not exist and root is a file: both report 10043, consistent with file.list_names_paths' reply
	for _, probe := range []string{d + "/没有这一层", d + "/甲.txt"} {
		got, code = run(t, `console.print(length(file.list_names_tree("`+probe+`")))`)
		if code != 1 || !strings.Contains(got, "10043): cannot open this directory") {
			t.Fatalf("%q got %q code %d, want the 10043 message", probe, got, code)
		}
	}
	// Empty directory: contains only . and .., returns an empty list
	empty := filepath.ToSlash(t.TempDir())
	got, code = run(t, `console.print(length(file.list_names_tree("`+empty+`")))`)
	if got != "0\n" || code != 0 {
		t.Fatalf("empty directory got %q code %d, want 0", got, code)
	}
}

// TestFileWalkDepthCap checks the depth limit: a seventy-level chain would never terminate if walked all at once, and level 64 is the newly set bound.
// On reaching the cap it returns the levels already enumerated - neither hanging nor raising.
func TestFileWalkDepthCap(t *testing.T) {
	root := t.TempDir()
	p := root
	for i := 0; i < 70; i++ {
		p = filepath.Join(p, "a")
	}
	if err := os.MkdirAll(p, 0o755); err != nil {
		t.Fatalf("备料失败：%v", err)
	}
	d := filepath.ToSlash(root)
	got, code := run(t, `
let root:string = "`+d+`/"
let xs:list<string> = file.list_names_tree(root)
console.print(length(xs))
console.print(file.is_directory("`+d+`/a/a"))
`)
	// The entry at level 64 is still recorded in the list, only recursion stops there, so there are 65 entries rather than 70 in the result.
	if got != "65\ntrue\n" || code != 0 {
		t.Fatalf("七十层的链得到 %q 码 %d，要 65 条与上一层还在", got, code)
	}
}

func TestFileRemoveTree(t *testing.T) {
	d := buildTree(t)
	got, code := run(t, `
let root:string = "`+d+`/"
file.remove_tree(root + "乙")
console.print(file.exists(root + "乙"), file.exists(root + "甲.txt"))
let left:list<string> = file.list_names_tree(root)
left.sort()
console.print(length(left), left[0])
file.remove_tree(root)
console.print(file.exists(root))
`)
	want := "false true\n1 " + d + "/甲.txt\nfalse\n"
	if got != want || code != 0 {
		t.Fatalf("连里面一起删不对：\n got %q 码 %d\nwant %q", got, code, want)
	}
	if _, err := os.Stat(filepath.FromSlash(d)); !os.IsNotExist(err) {
		t.Fatalf("程序说根删掉了，磁盘上还在：%v", err)
	}

	// A missing root: 10043, consistent with file.list_names_tree (it calls the same routine internally)
	got, code = run(t, `file.remove_tree("`+d+`/没有这一层")`)
	if code != 1 || !strings.Contains(got, "10043): cannot open this directory") {
		t.Fatalf("根不在得到 %q 码 %d，要 10043 那一句", got, code)
	}
	// A root that is a file: also 10043, since it is not a directory that can be walked
	fileSide := filepath.ToSlash(t.TempDir())
	if err := os.WriteFile(filepath.Join(fileSide, "乙.txt"), []byte("一"), 0o644); err != nil {
		t.Fatalf("备料失败：%v", err)
	}
	got, code = run(t, `file.remove_tree("`+fileSide+`/乙.txt")`)
	if code != 1 || !strings.Contains(got, "10043): cannot open this directory") {
		t.Fatalf("根是文件得到 %q 码 %d，要 10043 那一句", got, code)
	}
}

// TestEnumerationPatternNotSticky pins the end of the pattern string: the trailing 0 after `*` must be written.
// Querying the same directory three times in a row for full paths must return the same two entries each time; after a full-path
// query, a name-only query must still return two. In v0.2.0 this was broken: from the second query on, only the one entry matching a leftover suffix was returned.
func TestEnumerationPatternNotSticky(t *testing.T) {
	d := buildTree(t)
	got, code := run(t, `
let root:string = "`+d+`"
for (round:int from 0 until 3) {
    let p:list<string> = file.list_names_paths(root)
    p.sort()
    console.print(round, length(p))
}
let names:list<string> = file.list_names(root)
names.sort()
console.print(length(names))
let again:list<string> = file.list_names_paths(root + "/乙")
again.sort()
console.print(length(again))
`)
	want := "0 2\n1 2\n2 2\n2\n2\n"
	if got != want || code != 0 {
		t.Fatalf("连着问三次全路径不对：\n got %q 码 %d\nwant %q", got, code, want)
	}

	// After walking one tree, querying another directory must still return everything: the pattern is one shared buffer that was filled with names during the walk.
	other := filepath.ToSlash(t.TempDir())
	if err := os.WriteFile(filepath.Join(other, "丙.txt"), []byte("一"), 0o644); err != nil {
		t.Fatalf("备料失败：%v", err)
	}
	got, code = run(t, `
let deep:string = "`+d+`/"
let xs:list<string> = file.list_names_tree(deep)
console.print(length(xs))
console.print(length(file.list_names_paths("`+other+`")))
console.print(length(file.list_names_tree("`+other+`")))
`)
	if got != "5\n1\n1\n" || code != 0 {
		t.Fatalf("钻完再问得到 %q 码 %d，要 5／1／1", got, code)
	}
}

// TestWalkHeap walks a three-entry tree 20,000 times: the list, each text in it, and the stack nodes must all be released.
func TestWalkHeap(t *testing.T) {
	d := buildTree(t)
	if used := heapAt(t, `
let root:string = "`+d+`/"
for (i:int from 0 until 20000) {
    let xs:list<string> = file.list_names_tree(root)
}
`); used > 4000 {
		t.Fatalf("两万圈各钻一次，峰值 %d 字节：那只 list、里面的文本或栈上的节点大概没拆", used)
	}
}
