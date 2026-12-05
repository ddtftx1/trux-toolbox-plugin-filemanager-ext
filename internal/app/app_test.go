// app_test.go 覆盖行式 UI 接线（注入输入输出与 fake 命令，不依赖 /dev/tty）。
package app

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ddtftx1/trux-toolbox-plugin-filemanager-ext/internal/execx"
	"github.com/ddtftx1/trux-toolbox-plugin-filemanager-ext/internal/protocol"
	"github.com/ddtftx1/trux-toolbox-plugin-filemanager-ext/internal/saf"
	"github.com/ddtftx1/trux-toolbox-plugin-filemanager-ext/internal/ui"
)

type fakeRunner struct {
	lookPath func(name string) (string, error)
	run      func(ctx context.Context, name string, args []string, stdin []byte) (execx.Result, error)
}

func (f fakeRunner) LookPath(name string) (string, error) {
	if f.lookPath != nil {
		return f.lookPath(name)
	}
	return "/fake/" + name, nil
}

func (f fakeRunner) Run(ctx context.Context, name string, args []string, stdin []byte) (execx.Result, error) {
	if f.run != nil {
		return f.run(ctx, name, args, stdin)
	}
	return execx.Result{}, nil
}

func newTestApp(t *testing.T, input string, runner execx.Runner, home string, reqCtx *protocol.Context) (*App, *bytes.Buffer) {
	t.Helper()
	var out bytes.Buffer
	session := ui.New(strings.NewReader(input), &out)
	return New(session, Options{
		Runner:  runner,
		HomeDir: home,
		Now:     func() time.Time { return time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC) },
		Context: reqCtx,
	}), &out
}

func TestEntryMenuExit(t *testing.T) {
	application, out := newTestApp(t, "0\n", nil, t.TempDir(), nil)
	if err := application.Run(context.Background()); err != nil {
		t.Fatalf("Run 失败：%v", err)
	}
	text := out.String()
	for _, want := range []string{"文件扩展", "扩展解压", "扩展压缩", "扩展校验", "本地存储"} {
		if !strings.Contains(text, want) {
			t.Errorf("输出缺少 %q：%q", want, text)
		}
	}
}

// TestHashScreenUsesContextDefault 覆盖 context.selected[0] 作为默认路径 + 匹配显示。
func TestHashScreenUsesContextDefault(t *testing.T) {
	path := filepath.Join(t.TempDir(), "abc.txt")
	if err := os.WriteFile(path, []byte("abc"), 0o644); err != nil {
		t.Fatal(err)
	}
	reqCtx := &protocol.Context{Source: "fm", Dir: filepath.Dir(path), Selected: []string{path}}
	// 主菜单 3 -> 校验；路径回车用默认；期望值 MD5；回车继续；0 退出。
	input := "3\n\n900150983cd24fb0d6963f7d28e17f72\n\n0\n"
	application, out := newTestApp(t, input, nil, t.TempDir(), reqCtx)
	if err := application.Run(context.Background()); err != nil {
		t.Fatalf("Run 失败：%v", err)
	}
	text := out.String()
	if !strings.Contains(text, "算法：MD5") || !strings.Contains(text, "结果：匹配") {
		t.Errorf("输出 = %q", text)
	}
	if !strings.Contains(text, "900150983cd24fb0d6963f7d28e17f72") {
		t.Errorf("应显示实际值：%q", text)
	}
}

func TestHashScreenInvalidExpected(t *testing.T) {
	path := filepath.Join(t.TempDir(), "abc.txt")
	if err := os.WriteFile(path, []byte("abc"), 0o644); err != nil {
		t.Fatal(err)
	}
	input := "3\n" + path + "\nabc\n\n0\n"
	application, out := newTestApp(t, input, nil, t.TempDir(), nil)
	if err := application.Run(context.Background()); err != nil {
		t.Fatalf("Run 失败：%v", err)
	}
	if !strings.Contains(out.String(), "期望值长度") {
		t.Errorf("应提示期望值长度无效：%q", out.String())
	}
}

func TestHashScreenNoExpectedShowsAll(t *testing.T) {
	path := filepath.Join(t.TempDir(), "abc.txt")
	if err := os.WriteFile(path, []byte("abc"), 0o644); err != nil {
		t.Fatal(err)
	}
	input := "3\n" + path + "\n\n\n0\n"
	application, out := newTestApp(t, input, nil, t.TempDir(), nil)
	if err := application.Run(context.Background()); err != nil {
		t.Fatalf("Run 失败：%v", err)
	}
	text := out.String()
	for _, want := range []string{"MD5:", "SHA-1:", "SHA-512:"} {
		if !strings.Contains(text, want) {
			t.Errorf("缺少 %q：%q", want, text)
		}
	}
}

// TestExtractMainPackageHint 覆盖主包 4 种格式的提示，不尝试解压。
func TestExtractMainPackageHint(t *testing.T) {
	input := "1\na.zip\n\n0\n"
	application, out := newTestApp(t, input, nil, t.TempDir(), nil)
	if err := application.Run(context.Background()); err != nil {
		t.Fatalf("Run 失败：%v", err)
	}
	if !strings.Contains(out.String(), "由主包本身处理") {
		t.Errorf("输出 = %q", out.String())
	}
}

// TestSAFUnavailableHint 覆盖缺少 termux-api 时的降级提示。
func TestSAFUnavailableHint(t *testing.T) {
	runner := fakeRunner{lookPath: func(string) (string, error) { return "", errors.New("not found") }}
	input := "4\n\n0\n"
	application, out := newTestApp(t, input, runner, t.TempDir(), nil)
	if err := application.Run(context.Background()); err != nil {
		t.Fatalf("Run 失败：%v", err)
	}
	if !strings.Contains(out.String(), "pkg install termux-api") {
		t.Errorf("输出 = %q", out.String())
	}
}

// TestSAFAddCanceled 覆盖系统选择器取消时的提示。
func TestSAFAddCanceled(t *testing.T) {
	runner := fakeRunner{run: func(ctx context.Context, name string, args []string, stdin []byte) (execx.Result, error) {
		// termux-saf-managedir 输出空表示取消；其它命令返回空。
		return execx.Result{}, nil
	}}
	// 主菜单 4 -> SAF；1 添加；回车继续；SAF 菜单 0；主菜单 0。
	input := "4\n1\n\n0\n0\n"
	application, out := newTestApp(t, input, runner, t.TempDir(), nil)
	if err := application.Run(context.Background()); err != nil {
		t.Fatalf("Run 失败：%v", err)
	}
	if !strings.Contains(out.String(), "已取消") {
		t.Errorf("输出 = %q", out.String())
	}
}

// TestSAFBrowseStoredDirectory 覆盖浏览本地列表 → 列目录（目录大小显示 —）。
func TestSAFBrowseStoredDirectory(t *testing.T) {
	home := t.TempDir()
	runner := fakeRunner{run: func(ctx context.Context, name string, args []string, stdin []byte) (execx.Result, error) {
		if name == "termux-saf-ls" {
			return execx.Result{Stdout: []byte(`[
				{"name":"sub","type":"vnd.android.document/directory","uri":"content://dir/sub"},
				{"name":"note.txt","type":"text/plain","uri":"content://dir/note","length":42}
			]`)}, nil
		}
		return execx.Result{}, nil
	}}
	client := saf.New(runner, home)
	if err := client.AddStored(saf.StoredDir{Name: "下载", URI: "content://dir", AddedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}

	// 主菜单 4 -> SAF；3 浏览已添加；1 选第一项；浏览命令 0 返回；SAF 0；主菜单 0。
	input := "4\n3\n1\n0\n0\n0\n"
	application, out := newTestApp(t, input, runner, home, nil)
	if err := application.Run(context.Background()); err != nil {
		t.Fatalf("Run 失败：%v", err)
	}
	text := out.String()
	if !strings.Contains(text, "sub") || !strings.Contains(text, "note.txt") {
		t.Errorf("应列出目录条目：%q", text)
	}
	if !strings.Contains(text, "—") {
		t.Errorf("目录大小应显示 —：%q", text)
	}
	if !strings.Contains(text, "不支持") {
		t.Errorf("应提示不支持重命名/压缩到 SAF：%q", text)
	}
}

// TestCompressScreenWithFakeGzip 覆盖压缩 UI 接线（fake 工具，不依赖真实 gzip）。
func TestCompressScreenWithFakeGzip(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "a.txt")
	if err := os.WriteFile(src, []byte("payload"), 0o644); err != nil {
		t.Fatal(err)
	}
	output := filepath.Join(dir, "a.txt.gz")
	runner := fakeRunner{run: func(ctx context.Context, name string, args []string, stdin []byte) (execx.Result, error) {
		return execx.Result{Stdout: []byte("fake-compressed")}, nil
	}}
	// 主菜单 2 -> 压缩；输入路径；输出路径；回车继续；0 退出。
	input := "2\n" + src + "\n" + output + "\n\n0\n"
	application, out := newTestApp(t, input, runner, t.TempDir(), nil)
	if err := application.Run(context.Background()); err != nil {
		t.Fatalf("Run 失败：%v", err)
	}
	if !strings.Contains(out.String(), "已生成") {
		t.Errorf("输出 = %q", out.String())
	}
	data, err := os.ReadFile(output)
	if err != nil {
		t.Fatalf("输出文件未生成：%v", err)
	}
	if string(data) != "fake-compressed" {
		t.Errorf("输出内容 = %q", data)
	}
}

// TestExtractScreenWithFakeTar 覆盖解压 UI 接线（fake tar 成功）。
func TestExtractScreenWithFakeTar(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "a.tar")
	if err := os.WriteFile(src, []byte("fake"), 0o644); err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(dir, "out")
	runner := fakeRunner{run: func(ctx context.Context, name string, args []string, stdin []byte) (execx.Result, error) {
		return execx.Result{}, nil
	}}
	input := "1\n" + src + "\n" + dest + "\n\n0\n"
	application, out := newTestApp(t, input, runner, t.TempDir(), nil)
	if err := application.Run(context.Background()); err != nil {
		t.Fatalf("Run 失败：%v", err)
	}
	if !strings.Contains(out.String(), "已解压到") {
		t.Errorf("输出 = %q", out.String())
	}
}

// TestRunStorageOnly 覆盖 --op storage：直接进本地存储界面，不显示本包入口菜单。
func TestRunStorageOnly(t *testing.T) {
	runner := fakeRunner{lookPath: func(string) (string, error) { return "", errors.New("not found") }}
	application, out := newTestApp(t, "0\n", runner, t.TempDir(), nil)
	if err := application.RunStorage(context.Background()); err != nil {
		t.Fatalf("RunStorage 失败：%v", err)
	}
	text := out.String()
	if strings.Contains(text, "扩展解压") {
		t.Errorf("RunStorage 不应显示入口菜单：%q", text)
	}
	if !strings.Contains(text, "termux-api") {
		t.Errorf("缺少 termux-api 时应提示：%q", text)
	}
}
