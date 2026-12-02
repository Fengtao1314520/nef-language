// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

// webtest_test.go covers the two layers of `webtest/libs/web_test`: the lower layer down to the
// browser process (spawning the process, establishing the connection, frame send/receive pairing,
// one number per command), and the upper layer up to pages and elements (five locating methods,
// clicking and filling, assertions, waiting).
//
// Seven self-tests are written in .nf and live under webtest/selftest at the repo root:
// frame_check.nf     no browser: frame encoding and decoding, byte-by-byte against fixed values
// socket_check.nf    no browser: own listen, own connect, verify until received, two segments join into one, ping back pong, reply follows notification
// page_check.nf      no browser: verify field reads against the four real reply texts in selftest/data, and screenshot written as png
// error_check.nf     no browser: program not found (10111) and port file not arriving (200)
// live_check.nf      spawns a headless browser: two commands, open a page, read title, take a screenshot
// element_check.nf   spawns a headless browser: open the two local pages in webtest/fixtures, locate, act, assert, wait, close a page - 39 items
// site_check.nf      spawns a headless browser visiting a real site: the eight items at https://example.com (needs network, not skipped on failure)
//
// One more is not under selftest: webtest/cases/login.nf is a human-readable "script run layer"
// case, pinned in TestWebTestRunCheck (six result lines: pass, pass, pass, skip, fail, pass after
// retry, two reports and one screenshot).
//
// The three that spawn a browser use the Chrome or Edge installed on this machine (fail if not
// found, no skipping).
// Can only actually spawn subprocesses (same reason as other tests here): the artifact's exit is
// ExitProcess.
package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// webtestDir is the webtest location at the repo root.
func webtestDir(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(repoRoot(t), "webtest")
	if _, err := os.Stat(dir); err != nil {
		t.Fatalf("cannot find %s: %v", dir, err)
	}
	return dir
}

// runSelftest runs a self-test, requiring exit code 0 and the last line to be "all passed".
// Does not compare the full output: the "pass  …" sequence in those files changes as checks are
// added; when red, look at the last line and the tail.
func runSelftest(t *testing.T, nf string, script string, args ...string) string {
	t.Helper()
	argv := append([]string{filepath.Join(webtestDir(t), "selftest", script)}, args...)
	out, code := runNf(t, nf, argv...)
	if code != 0 {
		t.Fatalf("%s did not pass: exit code %d, output %q", script, code, out)
	}
	if !strings.HasSuffix(out, "all passed\n") {
		t.Fatalf("%s last line is not \"all passed\": %q", script, out)
	}
	if strings.Contains(out, "\nfail") || strings.HasPrefix(out, "fail") {
		t.Fatalf("%s output has a failing line: %q", script, out)
	}
	return out
}

// passedCount counts the "pass  " sequence; one fewer means a check was not executed.
func passedCount(out string) int {
	return strings.Count(out, "通过  ")
}

// TestWebTestFrameCheck pins frame encoding and decoding: fixed values must match on both ends,
// and in-memory run and product must also match.
// The source of the fixed values is written in the header of frame_check.nf (the three length
// tiers and mask examples from RFC 6455 section 5, plus the shape of reply frames actually
// received from local Edge 155).
func TestWebTestFrameCheck(t *testing.T) {
	nf := nfExe(t)
	out := runSelftest(t, nf, "frame_check.nf")
	if got := passedCount(out); got != 24 {
		t.Fatalf("frame self-test ran %d items, want 24", got)
	}
	src := filepath.Join(webtestDir(t), "selftest", "frame_check.nf")
	exe := filepath.Join(t.TempDir(), "frame_check.exe")
	if _, code := runNf(t, nf, "build", src, "-o", exe); code != 0 {
		t.Fatalf("nf build exit code is %d", code)
	}
	built, err := exec.Command(exe).Output()
	if err != nil {
		t.Fatalf("running product failed: %v", err)
	}
	if string(built) != out {
		t.Fatalf("the product differs from the in-memory direct run: product %q, direct run %q", tail(string(built)), tail(out))
	}
}

// TestWebTestSocketCheck: does not start a browser; uses a pair of loopback sockets to verify
// four things: twenty thousand bytes sent out come back exactly the same on the other end; a
// message split into two segments can be reassembled; when the other end sends a ping, this side
// replies with a pong; when a notification without an id arrives before the reply, it still
// recognizes its own one.
func TestWebTestSocketCheck(t *testing.T) {
	nf := nfExe(t)
	out := runSelftest(t, nf, "socket_check.nf")
	if got := passedCount(out); got != 8 {
		t.Fatalf("the send/receive group ran %d items, want 8", got)
	}
}

// TestWebTestPageCheck: takes the four real reply originals from selftest/data (captured from
// local Chrome 155) to verify field extraction and screenshot saved as png: even without a
// browser, it pins the fact that "sessionId is in that position in result".
func TestWebTestPageCheck(t *testing.T) {
	nf := nfExe(t)
	dataDir := filepath.Join(webtestDir(t), "selftest", "data")
	shot := filepath.Join(t.TempDir(), "shot.png")
	out := runSelftest(t, nf, "page_check.nf", dataDir, shot)
	if got := passedCount(out); got != 10 {
		t.Fatalf("the field extraction and screenshot group ran %d items, want 10", got)
	}
}

// TestWebTestErrorCheck: pins two situations where it cannot start: the program does not exist at
// all (language side 10111), the program exists but is not a browser and never writes that port
// file (library side 200).
// The latter also walks through the "the failed pass cleans up the started process" rule (when
// missed, 9 processes were left behind in testing; after the fix, 0).
func TestWebTestErrorCheck(t *testing.T) {
	nf := nfExe(t)
	profile := filepath.Join(t.TempDir(), "profiles")
	out := runSelftest(t, nf, "error_check.nf", profile)
	if got := passedCount(out); got != 2 {
		t.Fatalf("the two cannot-start situations ran %d items, want 2", got)
	}
}

// browserPath finds one of the two default installation locations on this machine.
// If not found, fail; do not skip: a test at this location that is not actually run is the same
// as not verified; a silent skip is most easily mistaken for a pass.
func browserPath(t *testing.T) string {
	t.Helper()
	candidates := []string{
		`C:/Program Files/Google/Chrome/Application/chrome.exe`,
		`C:/Program Files (x86)/Microsoft/Edge/Application/msedge.exe`,
	}
	for _, one := range candidates {
		if _, err := os.Stat(one); err == nil {
			return one
		}
	}
	t.Fatalf("这台机器上找不到 Chrome 也找不到 Edge，那两条默认路径是 %q", candidates)
	return ""
}

// fileURL turns a page in the repository into a URL the browser accepts. Backslashes must become forward slashes:
// both Chrome and Edge accept the file:///C:/... spelling, but not one containing backslashes.
func fileURL(t *testing.T, name string) string {
	t.Helper()
	return "file:///" + filepath.ToSlash(filepath.Join(webtestDir(t), "fixtures", name))
}

// TestWebTestLiveCheck actually launches a browser: start the process, wait for it to write its debug port, connect,
// handshake without an Origin header, match replies by sequence number for the two browser-level commands, open and attach to a page,
// read its title, capture a screenshot as png, and tear down the process it started.
func TestWebTestLiveCheck(t *testing.T) {
	browser := browserPath(t)
	nf := nfExe(t)
	profile := filepath.Join(t.TempDir(), "profile")
	out, code := runNf(t, nf, filepath.Join(webtestDir(t), "selftest", "live_check.nf"), browser, profile, fileURL(t, "form.html"))
	if code != 0 {
		t.Fatalf("真起浏览器那一条没跑过：退出码 %d，输出 %q", code, out)
	}
	if !strings.Contains(out, "过  起浏览器、连上、两条命令、开一页、截一张图，全收干净\n") {
		t.Fatalf("没看见收干净那一行：%q", out)
	}
}

// TestWebTestElementCheck launches a browser to exercise pages and elements: three locators plus the plural form,
// clicks, hover and scroll, fill and read, attributes and boxes, visibility and disabled state, five assertions and two not-found error codes,
// two pages open at once, screenshots, reload, waiting for a notification, and closing a page - thirty-nine checks.
// It also serves as the inventory proving that every member exported by the library is actually called.
func TestWebTestElementCheck(t *testing.T) {
	browser := browserPath(t)
	nf := nfExe(t)
	profile := filepath.Join(t.TempDir(), "profile")
	out := runSelftest(t, nf, "element_check.nf", browser, profile, filepath.ToSlash(filepath.Join(webtestDir(t), "fixtures")))
	if got := passedCount(out); got != 39 {
		t.Fatalf("页面与元素那一组跑了 %d 项，要 39 项，输出尾巴 %q", got, tail(out))
	}
}

// TestWebTestExamples launches a browser to run the two programs in webtest/examples.
// They show what it looks like to drive a browser with code written in this language itself; an example that cannot run is no example.
func TestWebTestExamples(t *testing.T) {
	browser := browserPath(t)
	nf := nfExe(t)
	fixtures := filepath.ToSlash(filepath.Join(webtestDir(t), "fixtures"))
	for _, name := range []string{"form_login.nf", "list_rows.nf"} {
		profile := filepath.Join(t.TempDir(), "profile")
		out, code := runNf(t, nf, filepath.Join(webtestDir(t), "examples", name), browser, profile, fixtures)
		if code != 0 {
			t.Fatalf("%s 没跑过：退出码 %d，输出 %q", name, code, tail(out))
		}
		if !strings.HasSuffix(out, "例子跑完\n") {
			t.Fatalf("%s 的最后一行不是\"例子跑完\"：%q", name, tail(out))
		}
	}
}

// TestWebTestSiteCheck visits a real site (https://example.com): read the title and full page text,
// count links by CSS, read that link's href, click it to navigate elsewhere, and capture a screenshot on the resulting page.
//
// This check needs network access and is not skipped on failure. It is also evidence for the change that mouse actions must
// scroll an element into view first: a headless browser has an 800x600 viewport and that page's link sits at y=657,
// so a mouse event sent without scrolling does nothing (both local pages fit on one screen and cannot show this).
func TestWebTestSiteCheck(t *testing.T) {
	browser := browserPath(t)
	nf := nfExe(t)
	profile := filepath.Join(t.TempDir(), "profile")
	out := runSelftest(t, nf, "site_check.nf", browser, profile)
	if got := passedCount(out); got != 8 {
		t.Fatalf("真网站那一条跑了 %d 项，要 8 项，输出尾巴 %q", got, tail(out))
	}
}

// TestWebTestRunCheck launches a browser to run the suite in webtest/cases/login.nf (the test-runner layer).
// Five cases produce six result lines: pass, pass, pass, skip, fail, pass after retry; both reports are written,
// and the failed case carries a screenshot and the full page text. A failing run must exit 1 (the case deliberately waits 20 ms and cannot pass), not crash.
//
// The second half runs a filtered pass: give one title on the command line, and only that line remains in the report, with exit 0.
func TestWebTestRunCheck(t *testing.T) {
	browser := browserPath(t)
	nf := nfExe(t)
	fixtures := filepath.ToSlash(filepath.Join(webtestDir(t), "fixtures"))
	script := filepath.Join(webtestDir(t), "cases", "login.nf")
	profile := filepath.Join(t.TempDir(), "profile")
	outDir := filepath.Join(t.TempDir(), "out")

	out, code := runNf(t, nf, script, browser, profile, outDir, fixtures)
	if code != 1 {
		t.Fatalf("那一组该退 1（有一条故意挂）：实际退出码 %d，输出 %q", code, tail(out))
	}
	for _, want := range []string{"表单登录", "  -- 空账号也点", "  x 等那块后出来的", "→ 6 条：通过 4，失败 1，跳过 1"} {
		if !strings.Contains(out, want) {
			t.Fatalf("终端那份里没有 %q，输出尾巴 %q", want, tail(out))
		}
	}
	record, err := os.ReadFile(filepath.Join(outDir, "report.jsonl"))
	if err != nil {
		t.Fatalf("读不到 report.jsonl：%v", err)
	}
	lines := strings.Split(strings.TrimRight(string(record), "\n"), "\n")
	if len(lines) != 6 {
		t.Fatalf("report.jsonl 是 %d 行，要 6 行：%q", len(lines), record)
	}
	states := []string{"pass", "pass", "pass", "skip", "fail", "pass"}
	for i, one := range states {
		if !strings.Contains(lines[i], "\"state\":\""+one+"\"") {
			t.Fatalf("第 %d 行的状态是 %q，要 %q", i+1, one, lines[i])
		}
	}
	if !strings.Contains(lines[4], "\"code\":205") || !strings.Contains(lines[4], "case-5.png") {
		t.Fatalf("失败的那一行要带上错误号与那张截图：%q", lines[4])
	}
	shot, err := os.Stat(filepath.Join(outDir, "case-5.png"))
	if err != nil || shot.Size() < 1000 {
		t.Fatalf("那一张截图不在或太小：%v，尺寸 %+v", err, shot)
	}
	if _, err := os.Stat(filepath.Join(outDir, "case-5.txt")); err != nil {
		t.Fatalf("失败的那一条没留下整页文字：%v", err)
	}
	text, err := os.ReadFile(filepath.Join(outDir, "report.txt"))
	if err != nil || !strings.Contains(string(text), "表单登录") {
		t.Fatalf("report.txt 不对：%q，err %v", text, err)
	}

	// The filtered pass: give a single title and only that line appears in the report, exiting 0 when it passes.
	pickDir := filepath.Join(t.TempDir(), "out")
	pickProfile := filepath.Join(t.TempDir(), "profile")
	picked, pickCode := runNf(t, nf, script, browser, pickProfile, pickDir, fixtures, "错密码进不去")
	if pickCode != 0 {
		t.Fatalf("挑跑那一条该退 0：实际 %d，输出 %q", pickCode, tail(picked))
	}
	oneRecord, err := os.ReadFile(filepath.Join(pickDir, "report.jsonl"))
	if err != nil {
		t.Fatalf("挑跑那一份读不到 report.jsonl：%v", err)
	}
	oneLines := strings.Split(strings.TrimRight(string(oneRecord), "\n"), "\n")
	if len(oneLines) != 1 || !strings.Contains(oneLines[0], "错密码进不去") {
		t.Fatalf("挑跑那一份该只有一行：给 %q", oneRecord)
	}
}

// TestWebTestRunAllCheck pins the layer above: webtest/run_all.nf scans the cases directory, runs each case in its own
// nf.exe, reads every report.jsonl back and combines them into all.jsonl and all.txt. That layer is itself written in this language
// (file.list_names, process.start/wait, file.read plus json.parse, exit), so it also demonstrates running a batch of cases
// in the language itself.
//
// The first pass runs everything: two files, nine cases, exit code 1 (one case in login.nf is deliberately unpassable), ten lines in the overall report
// (nine cases plus a summary), with each file's own report and screenshot present. The second pass filters with the fifth argument: one file, three cases, exit 0.
func TestWebTestRunAllCheck(t *testing.T) {
	browser := browserPath(t)
	nf := nfExe(t)
	root := repoRoot(t)
	cases := filepath.ToSlash(filepath.Join(root, "webtest", "cases"))
	outDir := filepath.ToSlash(filepath.Join(t.TempDir(), "all"))

	out, code := runNf(t, nf, filepath.Join(root, "webtest", "run_all.nf"), browser, cases, outDir, filepath.ToSlash(nf))
	if code != 1 {
		t.Fatalf("全跑那一趟该退 1：实际 %d，输出 %q", code, tail(out))
	}
	if !strings.Contains(out, "→ 2 份，9 条：通过 7，失败 1，跳过 1") {
		t.Fatalf("没看见合起来那一句总结：%q", tail(out))
	}
	merged, err := os.ReadFile(filepath.Join(outDir, "all.jsonl"))
	if err != nil {
		t.Fatalf("读不到 all.jsonl：%v", err)
	}
	mergedLines := strings.Split(strings.TrimRight(string(merged), "\n"), "\n")
	if len(mergedLines) != 10 {
		t.Fatalf("all.jsonl 是 %d 行，要 10 行（九条加一行总结）", len(mergedLines))
	}
	for _, want := range []string{`"file":"login"`, `"file":"list_page"`, `"state":"skip"`, `"state":"fail"`} {
		if !strings.Contains(string(merged), want) {
			t.Fatalf("all.jsonl 里没有 %s：%q", want, merged)
		}
	}
	if !strings.Contains(mergedLines[9], "通过 7，失败 1，跳过 1") {
		t.Fatalf("最后一行不是那一句总结：%q", mergedLines[9])
	}
	if _, err := os.Stat(filepath.Join(outDir, "all.txt")); err != nil {
		t.Fatalf("没有 all.txt：%v", err)
	}
	for _, one := range []string{"login", "list_page"} {
		for _, name := range []string{"report.jsonl", "report.txt"} {
			if _, err := os.Stat(filepath.Join(outDir, one, name)); err != nil {
				t.Fatalf("%s/%s 不在：%v", one, name, err)
			}
		}
	}
	shot, err := os.Stat(filepath.Join(outDir, "login", "case-5.png"))
	if err != nil || shot.Size() < 1000 {
		t.Fatalf("失败的那一条的截图不对：%v，尺寸 %+v", err, shot)
	}

	// The filtered pass: the fifth argument is a file name (without .nf), comma-separated.
	pickedDir := filepath.ToSlash(filepath.Join(t.TempDir(), "picked"))
	picked, pickCode := runNf(t, nf, filepath.Join(root, "webtest", "run_all.nf"), browser, cases, pickedDir, filepath.ToSlash(nf), "list_page")
	if pickCode != 0 {
		t.Fatalf("挑跑那一趟该退 0：实际 %d，输出 %q", pickCode, tail(picked))
	}
	oneMerged, err := os.ReadFile(filepath.Join(pickedDir, "all.jsonl"))
	if err != nil {
		t.Fatalf("挑跑那一趟读不到 all.jsonl：%v", err)
	}
	oneLines := strings.Split(strings.TrimRight(string(oneMerged), "\n"), "\n")
	if len(oneLines) != 4 {
		t.Fatalf("挑跑那一趟的 all.jsonl 是 %d 行，要 4 行（三条加一行总结）：%q", len(oneLines), oneMerged)
	}
	if strings.Contains(string(oneMerged), `"file":"login"`) {
		t.Fatalf("挑跑了 list_page 却把 login 也跑了：%q", oneMerged)
	}
	if _, err := os.Stat(filepath.Join(pickedDir, "login")); !os.IsNotExist(err) {
		t.Fatalf("没挑中的那一份不该有输出目录，实际在：%v", err)
	}
}

// TestWebTestFromContainer pins the "for others" path: `nf pack` turns the package into one container,
// and another project drops it into its own libs/ and can import and run it.
// A missing facade export or a file not absorbed into the container makes this test fail.
func TestWebTestFromContainer(t *testing.T) {
	nf := nfExe(t)
	proj := t.TempDir()
	libs := filepath.Join(proj, "libs")
	if err := os.MkdirAll(libs, 0o755); err != nil {
		t.Fatalf("备料失败：%v", err)
	}
	packed := filepath.Join(libs, "web_test.nfpack")
	out, code := runNf(t, nf, "pack", filepath.Join(webtestDir(t), "libs", "web_test", "web_test.nf"), "-o", packed)
	if code != 0 {
		t.Fatalf("nf pack 没成：退出码 %d，输出 %q", code, out)
	}
	main := "import wt from \"libs/web_test\"\n" +
		"let key:Bytes = bytes.allocate(4)\n" +
		"key[0] = 0x37\nkey[1] = 0xFA\nkey[2] = 0x21\nkey[3] = 0x58\n" +
		"console.print(wt.build_frame(\"Hi\", key))\n" +
		"console.print(wt.reply_field(\"{\\\"id\\\":1,\\\"result\\\":{\\\"targetId\\\":\\\"ABC\\\"}}\", \"targetId\"))\n" +
		"console.print(wt.first_chars(\"abcdef\", 3))\n"
	mainPath := filepath.Join(proj, "main.nf")
	if err := os.WriteFile(mainPath, []byte(main), 0o644); err != nil {
		t.Fatalf("写主文件失败：%v", err)
	}
	// With mask key 37 FA 21 58, the "Hi" frame is 81 82 + key + 7F 93 by the RFC 6455 algorithm.
	ran, ranCode := runNf(t, nf, mainPath)
	if ranCode != 0 {
		t.Fatalf("用容器里那份包没跑过：退出码 %d，输出 %q", ranCode, ran)
	}
	want := "[129, 130, 55, 250, 33, 88, 127, 147]\nABC\nabc\n"
	if ran != want {
		t.Fatalf("容器里那几个成员返回的不是这个：给 %q，要 %q", ran, want)
	}
}

// tail takes the last 200 bytes so a failure report carries only the end: the start of the full output is a long run of "pass" lines,
// and what matters when something breaks is the final few lines.
func tail(s string) string {
	if len(s) <= 200 {
		return s
	}
	return "…" + s[len(s)-200:]
}
