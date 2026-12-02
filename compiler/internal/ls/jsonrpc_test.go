// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

// jsonrpc_test.go pins the framing layer on stdio: an LSP message is "Content-Length: byte
// count" plus a blank line plus a JSON segment. One message may arrive split across several
// reads, or two may arrive squeezed into one read.
// The correctness of this layer determines whether the editor side receives replies, so it is
// pinned separately first.
package ls

import (
	"bytes"
	"encoding/json"
	"strconv"
	"strings"
	"testing"
)

func TestReadOneFrame(t *testing.T) {
	body := `{"jsonrpc":"2.0","id":1,"method":"initialize"}`
	in := "Content-Length: " + strconv.Itoa(len(body)) + "\r\n\r\n" + body

	c := NewConn(strings.NewReader(in), &bytes.Buffer{})
	got, err := c.Read()
	if err != nil {
		t.Fatalf("failed to read one message: %v", err)
	}
	if string(got) != body {
		t.Errorf("message content is wrong\nwant: %s\ngot: %s", body, string(got))
	}
}

func TestReadTwoFramesBackToBack(t *testing.T) {
	a := `{"id":1}`
	b := `{"id":2,"method":"exit"}`
	in := "Content-Length: " + strconv.Itoa(len(a)) + "\r\n\r\n" + a +
		"Content-Length: " + strconv.Itoa(len(b)) + "\r\n\r\n" + b

	c := NewConn(strings.NewReader(in), &bytes.Buffer{})
	first, err := c.Read()
	if err != nil {
		t.Fatalf("failed to read the first one: %v", err)
	}
	second, err := c.Read()
	if err != nil {
		t.Fatalf("failed to read the second one: %v", err)
	}
	if string(first) != a || string(second) != b {
		t.Errorf("the two messages got mixed up\nwant: %s / %s\ngot: %s / %s", a, b, first, second)
	}
}

// The case of the header field name does not matter, and Content-Type is allowed (some clients
// include it).
func TestReadFrameHeaderVariants(t *testing.T) {
	body := `{"id":3}`
	in := "content-length: 8\r\nContent-Type: application/vscode-jsonrpc; charset=utf-8\r\n\r\n" + body

	c := NewConn(strings.NewReader(in), &bytes.Buffer{})
	got, err := c.Read()
	if err != nil {
		t.Fatalf("读报文失败：%v", err)
	}
	if string(got) != body {
		t.Errorf("message body is wrong: want %s, got %s", body, string(got))
	}
}

// Without Content-Length, there is no way to know where a message ends; at this point it must
// not silently wait.
func TestReadFrameNeedsContentLength(t *testing.T) {
	in := "Content-Type: application/vscode-jsonrpc\r\n\r\n{}"

	c := NewConn(strings.NewReader(in), &bytes.Buffer{})
	if _, err := c.Read(); err == nil {
		t.Fatal("a message missing Content-Length should not be readable")
	}
}

// When a message body contains UTF-8 CJK text, Content-Length counts bytes rather than characters.
func TestReadFrameCountsBytesNotRunes(t *testing.T) {
	body := `{"message":"这里要一个表达式"}`
	in := "Content-Length: " + strconv.Itoa(len([]byte(body))) + "\r\n\r\n" + body

	c := NewConn(strings.NewReader(in), &bytes.Buffer{})
	got, err := c.Read()
	if err != nil {
		t.Fatalf("读报文失败：%v", err)
	}
	if string(got) != body {
		t.Errorf("中文报文被切断了\n想要：%s\n得到：%s", body, string(got))
	}
}

func TestWriteNotification(t *testing.T) {
	var out bytes.Buffer
	c := NewConn(strings.NewReader(""), &out)

	if err := c.Notify("textDocument/publishDiagnostics", map[string]any{
		"uri":         "file:///a.nf",
		"diagnostics": []any{},
	}); err != nil {
		t.Fatalf("写通知失败：%v", err)
	}

	text := out.String()
	if !strings.HasPrefix(text, "Content-Length: ") {
		t.Fatalf("写出来的报文没有 Content-Length 头：%s", text)
	}
	header, body, ok := strings.Cut(text, "\r\n\r\n")
	if !ok {
		t.Fatalf("头与体之间少了空行：%s", text)
	}
	length := strings.TrimPrefix(header, "Content-Length: ")
	if length != strconv.Itoa(len(body)) {
		t.Errorf("Content-Length 写的数是 %s，体实际 %d 字节", length, len(body))
	}
	var msg struct {
		JSONRPC string `json:"jsonrpc"`
		Method  string `json:"method"`
		ID      *int   `json:"id"`
	}
	if err := json.Unmarshal([]byte(body), &msg); err != nil {
		t.Fatalf("体不是合法 JSON：%v", err)
	}
	if msg.JSONRPC != "2.0" || msg.Method != "textDocument/publishDiagnostics" {
		t.Errorf("通知的形状不对：%+v", msg)
	}
	if msg.ID != nil {
		t.Errorf("通知不该带 id：%s", body)
	}
}

// A reply must echo the id unchanged: clients use it to pair responses, and it may be a number or a string.
func TestReplyEchoesID(t *testing.T) {
	var out bytes.Buffer
	c := NewConn(strings.NewReader(""), &out)

	if err := c.Reply(json.RawMessage(`"7"`), map[string]any{"ok": true}); err != nil {
		t.Fatalf("写答复失败：%v", err)
	}
	_, body, ok := strings.Cut(out.String(), "\r\n\r\n")
	if !ok {
		t.Fatal("答复没有分帧头")
	}
	if !strings.Contains(body, `"id":"7"`) {
		t.Errorf("字符串 id 被改写了：%s", body)
	}
	if !strings.Contains(body, `"result"`) {
		t.Errorf("答复里少了 result：%s", body)
	}
}

// An unrecognised method replies with JSON-RPC -32601; the editor uses that code to decide whether to report an error to the user.
func TestReplyErrorUsesMethodNotFoundCode(t *testing.T) {
	var out bytes.Buffer
	c := NewConn(strings.NewReader(""), &out)

	if err := c.ReplyError(json.RawMessage(`4`), ErrMethodNotFound, "没有这个方法"); err != nil {
		t.Fatalf("写错误答复失败：%v", err)
	}
	_, body, ok := strings.Cut(out.String(), "\r\n\r\n")
	if !ok {
		t.Fatal("错误答复没有分帧头")
	}
	var msg struct {
		Error struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal([]byte(body), &msg); err != nil {
		t.Fatalf("错误答复不是合法 JSON：%v", err)
	}
	if msg.Error.Code != -32601 {
		t.Errorf("错误码不对：想要 -32601，得到 %d（%s）", msg.Error.Code, body)
	}
}
