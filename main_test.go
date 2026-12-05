// main_test.go 覆盖入口分流：融合模式无交互、结果行只输出一次、无 --op 仍进交互菜单。
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ddtftx1/trux-toolbox-plugin-filemanager-ext/internal/execx"
	"github.com/ddtftx1/trux-toolbox-plugin-filemanager-ext/internal/protocol"
	"github.com/ddtftx1/trux-toolbox-plugin-filemanager-ext/internal/saf"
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

// TestRunStorageOpNoTUI 覆盖 --op storage --no-tui 降级到行式界面（不依赖真实终端）。
func TestRunStorageOpNoTUI(t *testing.T) {
	t.Setenv("TERM", "xterm-256color")
	tty := fakeTTYFile(t, "0\n")
	original := openTTYFunc
	openTTYFunc = func() (*os.File, error) { return tty, nil }
	t.Cleanup(func() {
		openTTYFunc = original
		_ = tty.Close()
	})

	var output bytes.Buffer
	if code := runWith(strings.NewReader(requestJSON(t, []string{"--op", "storage", "--no-tui"})), &output); code != 0 {
		t.Fatalf("exit = %d，期望 0；result=%q", code, output.String())
	}
	resp := parseResult(t, output.String())
	if !resp.OK {
		t.Errorf("resp = %+v", resp)
	}
}

// runtimeFakeRunner 实现 execx.Runner，用于 main 层 saf-* 接线测试。
type runtimeFakeRunner struct {
	run func(ctx context.Context, name string, args []string, stdin []byte) (execx.Result, error)
}

func (f runtimeFakeRunner) LookPath(name string) (string, error) { return "/fake/" + name, nil }

func (f runtimeFakeRunner) Run(ctx context.Context, name string, args []string, stdin []byte) (execx.Result, error) {
	if f.run != nil {
		return f.run(ctx, name, args, stdin)
	}
	return execx.Result{}, nil
}

func withFakeRuntime(t *testing.T, runner execx.Runner, home string) {
	t.Helper()
	originalRunner, originalHome := commandRunner, userHomeDir
	commandRunner = runner
	userHomeDir = func() (string, error) { return home, nil }
	t.Cleanup(func() {
		commandRunner = originalRunner
		userHomeDir = originalHome
	})
}

// TestRunWithSAFRoots 覆盖 main 层 --op saf-roots 接线（注入 fake termux-api）。
func TestRunWithSAFRoots(t *testing.T) {
	home := t.TempDir()
	runner := runtimeFakeRunner{}
	withFakeRuntime(t, runner, home)

	client := saf.New(runner, home)
	if err := client.AddStored(saf.StoredDir{Name: "Download", URI: "content://root/download"}); err != nil {
		t.Fatal(err)
	}

	var output bytes.Buffer
	request := requestJSON(t, []string{"--op", "saf-roots"})
	if code := runWith(strings.NewReader(request), &output); code != 0 {
		t.Fatalf("exit = %d，result=%q", code, output.String())
	}
	resp := parseResult(t, output.String())
	if !resp.OK {
		t.Fatalf("resp = %+v", resp)
	}
	data, ok := resp.Data.(map[string]any)
	if !ok {
		t.Fatalf("Data 类型 = %T", resp.Data)
	}
	roots := data["roots"].([]any)
	if len(roots) != 1 || roots[0].(map[string]any)["label"] != "Download" {
		t.Fatalf("roots = %#v", roots)
	}
	if strings.Count(output.String(), "\n") != 1 {
		t.Errorf("saf-* stdout 只能有一行：%q", output.String())
	}
}

// TestRunWithSAFList 覆盖 main 层 --op saf-list 接线。
func TestRunWithSAFList(t *testing.T) {
	home := t.TempDir()
	runner := runtimeFakeRunner{run: func(ctx context.Context, name string, args []string, stdin []byte) (execx.Result, error) {
		if name == "termux-saf-ls" {
			return execx.Result{Stdout: []byte(`[{"name":"a.txt","type":"text/plain","uri":"content://root/D/a.txt","length":7,"last_modified":1700000000000}]`)}, nil
		}
		return execx.Result{}, nil
	}}
	withFakeRuntime(t, runner, home)

	client := saf.New(runner, home)
	if err := client.AddStored(saf.StoredDir{Name: "D", URI: "content://root/D"}); err != nil {
		t.Fatal(err)
	}

	var output bytes.Buffer
	request := requestJSON(t, []string{"--op", "saf-list", "--path", "saf:/D"})
	if code := runWith(strings.NewReader(request), &output); code != 0 {
		t.Fatalf("exit = %d，result=%q", code, output.String())
	}
	resp := parseResult(t, output.String())
	data := resp.Data.(map[string]any)
	entries := data["entries"].([]any)
	if len(entries) != 1 {
		t.Fatalf("entries = %#v", entries)
	}
	entry := entries[0].(map[string]any)
	if entry["name"] != "a.txt" || entry["dir"] != false || entry["size"] != float64(7) || entry["mtime"] != float64(1700000000) {
		t.Errorf("entry = %#v", entry)
	}
}

// TestRunWithSAFRootsNormalizesSlashLabel 覆盖 task-59：旧 storage.json name="/"
// 经 main 层 saf-roots 输出「存储根」，且 saf:/存储根 可列目录、配置已持久化。
func TestRunWithSAFRootsNormalizesSlashLabel(t *testing.T) {
	home := t.TempDir()
	configDir := filepath.Join(home, ".config", "trux-toolbox")
	if err := os.MkdirAll(configDir, 0o755); err != nil {
		t.Fatal(err)
	}
	// 旧路径（0.3.2 及更早），用于验证 FIX-05 迁移 + task-59 归一化。
	legacyPath := filepath.Join(configDir, "storage.json")
	oldConfig := `{"directories":[{"name":"/","uri":"content://root/","added_at":"2026-12-05T00:00:00Z"}]}`
	if err := os.WriteFile(legacyPath, []byte(oldConfig), 0o644); err != nil {
		t.Fatal(err)
	}
	// 迁移后的新路径（FIX-05）。
	storagePath := filepath.Join(configDir, "plugins", "filemanager-ext", "storage.json")

	runner := runtimeFakeRunner{run: func(ctx context.Context, name string, args []string, stdin []byte) (execx.Result, error) {
		if name == "termux-saf-ls" {
			return execx.Result{Stdout: []byte(`[{"name":"a.txt","type":"text/plain","uri":"content://root/a.txt","length":1}]`)}, nil
		}
		return execx.Result{}, nil
	}}
	withFakeRuntime(t, runner, home)

	var rootsOut bytes.Buffer
	if code := runWith(strings.NewReader(requestJSON(t, []string{"--op", "saf-roots"})), &rootsOut); code != 0 {
		t.Fatalf("saf-roots exit = %d，result=%q", code, rootsOut.String())
	}
	resp := parseResult(t, rootsOut.String())
	roots := resp.Data.(map[string]any)["roots"].([]any)
	if len(roots) != 1 || roots[0].(map[string]any)["label"] != "存储根" {
		t.Fatalf("roots = %#v", roots)
	}

	var listOut bytes.Buffer
	if code := runWith(strings.NewReader(requestJSON(t, []string{"--op", "saf-list", "--path", "saf:/存储根"})), &listOut); code != 0 {
		t.Fatalf("saf-list saf:/存储根 exit = %d，result=%q", code, listOut.String())
	}
	entries := parseResult(t, listOut.String()).Data.(map[string]any)["entries"].([]any)
	if len(entries) != 1 || entries[0].(map[string]any)["name"] != "a.txt" {
		t.Fatalf("entries = %#v", entries)
	}

	persisted, err := os.ReadFile(storagePath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(persisted), "存储根") || strings.Contains(string(persisted), `"name": "/"`) {
		t.Errorf("storage.json 应持久化归一化 name：%s", persisted)
	}
}
