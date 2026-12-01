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
//	root/甲.txt
//	root/乙/丙.txt
//	root/乙/丁/戊.txt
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

// TestFileWalkDepthCap 验证深度上限：七十层的链条若一次钻到底不会终止，第 64 层是刚设定的上限。
// 触顶后返回已枚举的层级——既不挂住，也不抛出。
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
	// 第 64 层的条目仍会被记入名单，只是不再继续递归，所以结果有 65 条而不是 70 条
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

	// 根不存在：10043，与 file.list_names_tree 一致（它内部调用的就是同一条例程）
	got, code = run(t, `file.remove_tree("`+d+`/没有这一层")`)
	if code != 1 || !strings.Contains(got, "10043）：打不开这个目录") {
		t.Fatalf("根不在得到 %q 码 %d，要 10043 那一句", got, code)
	}
	// 根是一个文件：同样报 10043，它不是可遍历的目录
	fileSide := filepath.ToSlash(t.TempDir())
	if err := os.WriteFile(filepath.Join(fileSide, "乙.txt"), []byte("一"), 0o644); err != nil {
		t.Fatalf("备料失败：%v", err)
	}
	got, code = run(t, `file.remove_tree("`+fileSide+`/乙.txt")`)
	if code != 1 || !strings.Contains(got, "10043）：打不开这个目录") {
		t.Fatalf("根是文件得到 %q 码 %d，要 10043 那一句", got, code)
	}
}

// TestEnumerationPatternNotSticky 固定模式串的结尾：`*` 后面的那个 0 必须写。
// 对同一目录连续查询三次全路径，每次应返回同样的两条；查询过全路径形式之后
// 再查询只含名字的形式，也仍是两条。v0.2.0 版本这里行为错误：第二次起只返回按残留尾巴筛选出的一条。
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

	// 遍历完一棵树后再查询另一目录：模式串是同一块缓冲区，遍历期间写入过名字，这里仍应全量返回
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

// TestWalkHeap 两万圈各遍历一棵三个条目的树：list、其中每一份文本、栈上的节点都应完整释放。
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
