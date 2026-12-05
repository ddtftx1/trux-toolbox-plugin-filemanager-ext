// main_test.go 覆盖入口分流：融合模式无交互、结果行只输出一次、无 --op 仍进交互菜单。
package main

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ddtftx1/trux-toolbox-plugin-filemanager-ext/internal/protocol"
)

func requestJSON(t *testing.T, argv []string) string {
	t.Helper()
	request := map[string]any{
		"schema": 1,
		"op":     "invoke",
		"argv":   argv,
		"env":    map[string]string{"TERM": "xterm-256color"},
		"cwd":    "/tmp",
	}
	data, err := json.Marshal(request)
	if err != nil {
		t.Fatalf("编码请求失败：%v", err)
	}
	return string(data) + "\n"
}

func parseResult(t *testing.T, output string) protocol.Response {
	t.Helper()
	lines := strings.Split(strings.TrimRight(output, "\n"), "\n")
	var resp protocol.Response
	if err := json.Unmarshal([]byte(lines[len(lines)-1]), &resp); err != nil {
		t.Fatalf("最后一行不是合法结果 JSON：%v（输出：%q）", err, output)
	}
	return resp
}

// TestEmitterWritesOnlyOnce 覆盖异常路径下结果行不重复。
func TestEmitterWritesOnlyOnce(t *testing.T) {
	var output bytes.Buffer
	emitter := &emitter{out: &output}

	if !emitter.finish(protocol.Success()) {
		t.Fatal("第一次 finish 应返回 true")
	}
	if emitter.finish(protocol.Failure("重复")) {
		t.Fatal("第二次 finish 应返回 false")
	}

	lines := strings.Split(strings.TrimRight(output.String(), "\n"), "\n")
	if len(lines) != 1 {
		t.Fatalf("结果行数量 = %d，期望 1：%q", len(lines), output.String())
	}
	if resp := parseResult(t, output.String()); !resp.OK {
		t.Errorf("结果 = %+v，期望成功", resp)
	}
}

func TestRunWithInvalidRequest(t *testing.T) {
	var output bytes.Buffer
	if code := runWith(strings.NewReader("not json\n"), &output); code != 1 {
		t.Fatalf("exit = %d，期望 1", code)
	}
	resp := parseResult(t, output.String())
	if resp.OK || resp.Exit != 1 || !strings.Contains(resp.Error, "请求无效") {
		t.Errorf("resp = %+v", resp)
	}
	if strings.Count(output.String(), "\n") != 1 {
		t.Errorf("stdout 只允许一行结果 JSON：%q", output.String())
	}
}

// TestRunWithHashFusion 覆盖 request.argv 驱动的 --op hash + data 字段。
func TestRunWithHashFusion(t *testing.T) {
	path := filepath.Join(t.TempDir(), "abc.txt")
	if err := os.WriteFile(path, []byte("abc"), 0o644); err != nil {
		t.Fatal(err)
	}
	request := requestJSON(t, []string{"--op", "hash", "--algo", "MD5", "--src", path})

	var output bytes.Buffer
	if code := runWith(strings.NewReader(request), &output); code != 0 {
		t.Fatalf("exit = %d，stderr/stdout=%q", code, output.String())
	}
	resp := parseResult(t, output.String())
	if !resp.OK || resp.Exit != 0 {
		t.Fatalf("resp = %+v", resp)
	}
	data, ok := resp.Data.(map[string]any)
	if !ok {
		t.Fatalf("Data 类型 = %T", resp.Data)
	}
	if data["algo"] != "MD5" || data["value"] != "900150983cd24fb0d6963f7d28e17f72" {
		t.Errorf("data = %+v", data)
	}
	if strings.Count(output.String(), "\n") != 1 {
		t.Errorf("融合模式 stdout 只能有结果行：%q", output.String())
	}
}

func TestRunWithRelativePathRejected(t *testing.T) {
	request := requestJSON(t, []string{"--op", "unpack", "--src", "rel.tar", "--dest", "/abs/out"})
	var output bytes.Buffer
	if code := runWith(strings.NewReader(request), &output); code != 1 {
		t.Fatalf("exit = %d，期望 1", code)
	}
	resp := parseResult(t, output.String())
	if !strings.Contains(resp.Error, "绝对路径") {
		t.Errorf("resp = %+v", resp)
	}
}

func TestRunWithUnsupportedFormat(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "x.foo")
	if err := os.WriteFile(src, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	request := requestJSON(t, []string{"--op", "unpack", "--src", src, "--dest", filepath.Join(dir, "out")})
	var output bytes.Buffer
	if code := runWith(strings.NewReader(request), &output); code != 1 {
		t.Fatalf("exit = %d，期望 1", code)
	}
	resp := parseResult(t, output.String())
	if resp.OK || !strings.Contains(resp.Error, "不支持的文件格式：.foo") {
		t.Errorf("resp = %+v", resp)
	}
}

// fakeTTYFile 写入 "0\n" 并返回可读写的临时文件，用于模拟 /dev/tty。
func fakeTTYFile(t *testing.T, input string) *os.File {
	t.Helper()
	file, err := os.CreateTemp(t.TempDir(), "fake-tty-*")
	if err != nil {
		t.Fatalf("创建 fake tty 失败：%v", err)
	}
	if _, err := file.WriteString(input); err != nil {
		t.Fatal(err)
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	return file
}

// TestRunWithoutOpKeepsInteractiveMenu 覆盖无 --op 时仍进入旧交互菜单。
func TestRunWithoutOpKeepsInteractiveMenu(t *testing.T) {
	tty := fakeTTYFile(t, "0\n")
	original := openTTYFunc
	openTTYFunc = func() (*os.File, error) { return tty, nil }
	t.Cleanup(func() {
		openTTYFunc = original
		_ = tty.Close()
	})

	var output bytes.Buffer
	if code := runWith(strings.NewReader(requestJSON(t, nil)), &output); code != 0 {
		t.Fatalf("exit = %d，期望 0；result=%q", code, output.String())
	}
	resp := parseResult(t, output.String())
	if !resp.OK {
		t.Errorf("resp = %+v", resp)
	}

	ttyContent, err := os.ReadFile(tty.Name())
	if err != nil {
		t.Fatalf("读取 fake tty 失败：%v", err)
	}
	if !strings.Contains(string(ttyContent), "扩展解压") {
		t.Errorf("无 --op 应进入交互菜单，tty 输出 = %q", ttyContent)
	}
}

// TestRunStorageOpUsesTTY 覆盖 --op storage 允许进入 SAF 交互界面。
func TestRunStorageOpUsesTTY(t *testing.T) {
	tty := fakeTTYFile(t, "0\n")
	original := openTTYFunc
	openTTYFunc = func() (*os.File, error) { return tty, nil }
	t.Cleanup(func() {
		openTTYFunc = original
		_ = tty.Close()
	})

	var output bytes.Buffer
	if code := runWith(strings.NewReader(requestJSON(t, []string{"--op", "storage"})), &output); code != 0 {
		t.Fatalf("exit = %d，期望 0；result=%q", code, output.String())
	}
	resp := parseResult(t, output.String())
	if !resp.OK {
		t.Errorf("resp = %+v", resp)
	}
}
