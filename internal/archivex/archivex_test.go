// archivex_test.go 覆盖扩展格式识别、最长后缀、缺工具提示与真实工具 round-trip。
package archivex

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ddtftx1/trux-toolbox-plugin-filemanager-ext/internal/execx"
)

// fakeRunner 是可注入的 execx.Runner。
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
	return execx.Result{}, fmt.Errorf("fakeRunner 未预期执行 %s", name)
}

func requireRealTools(t *testing.T, tools ...string) {
	t.Helper()
	for _, tool := range tools {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("本机缺少 %s，跳过真实工具用例：%v", tool, err)
		}
	}
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("创建目录失败：%v", err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("写文件失败：%v", err)
	}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("读文件失败：%v", err)
	}
	return string(data)
}

func TestDetectFormats(t *testing.T) {
	cases := []struct {
		path   string
		name   string
		err    error
		canZip bool
	}{
		{path: "a.tar.zst", name: "tar.zst", canZip: true},
		{path: "A.TAR.ZST", name: "tar.zst", canZip: true},
		{path: "a.tar.bz2", name: "tar.bz2", canZip: true},
		{path: "a.tar.xz", name: "tar.xz", canZip: true},
		{path: "a.tar", name: "tar", canZip: true},
		{path: "a.tbz2", name: "tar.bz2", canZip: true},
		{path: "a.tbz", name: "tar.bz2", canZip: true},
		{path: "a.txz", name: "tar.xz", canZip: true},
		{path: "a.tzst", name: "tar.zst", canZip: true},
		{path: "a.gz", name: "gz", canZip: true},
		{path: "a.bz2", name: "bz2", canZip: true},
		{path: "a.xz", name: "xz", canZip: true},
		{path: "a.zst", name: "zst", canZip: true},
		{path: "a.lz4", name: "lz4", canZip: true},
		{path: "a.cab", name: "cab"},
		{path: "a.iso", name: "iso"},
		{path: "a.arj", name: "arj"},
		{path: "a.lzh", name: "lzh"},
		{path: "a.lha", name: "lha"},
		{path: "a.cpio", name: "cpio"},
		{path: "a.xar", name: "xar"},
		{path: "a.wim", name: "wim"},
		{path: "a.rpm", name: "rpm"},
		{path: "a.deb", name: "deb"},
		{path: "a.rar", name: "rar"},
		{path: "a.zip", err: ErrMainPackage},
		{path: "a.7z", err: ErrMainPackage},
		{path: "a.tar.gz", err: ErrMainPackage},
		{path: "a.tgz", err: ErrMainPackage},
		{path: "a.docx", err: ErrUnsupported},
		{path: "README", err: ErrUnsupported},
	}
	for _, tc := range cases {
		format, err := Detect(tc.path)
		if tc.err != nil {
			if !errors.Is(err, tc.err) {
				t.Errorf("Detect(%q) err = %v，期望 %v", tc.path, err, tc.err)
			}
			continue
		}
		if err != nil {
			t.Errorf("Detect(%q) 失败：%v", tc.path, err)
			continue
		}
		if format.Name != tc.name {
			t.Errorf("Detect(%q) = %s，期望 %s", tc.path, format.Name, tc.name)
		}
		if format.Compressible != tc.canZip {
			t.Errorf("Detect(%q).Compressible = %v，期望 %v", tc.path, format.Compressible, tc.canZip)
		}
	}
}

// TestLongestSuffixPriority 覆盖 .tar.zst 不能被当成 .zst 单文件。
func TestLongestSuffixPriority(t *testing.T) {
	cases := map[string]string{
		"x.tar.zst": "tar.zst",
		"x.tzst":    "tar.zst",
		"x.zst":     "zst",
		"x.tar.xz":  "tar.xz",
		"x.xz":      "xz",
	}
	for path, want := range cases {
		format, err := Detect(path)
		if err != nil {
			t.Fatalf("Detect(%q) 失败：%v", path, err)
		}
		if format.Name != want {
			t.Errorf("Detect(%q) = %s，期望 %s（最长后缀必须优先）", path, format.Name, want)
		}
	}
}

func TestExtractTarRoundTrips(t *testing.T) {
	src := t.TempDir()
	writeFile(t, filepath.Join(src, "hello.txt"), "hello")
	writeFile(t, filepath.Join(src, "sub", "nested.txt"), "nested")
	sourceBase := filepath.Base(src)

	cases := []struct {
		suffix string
		tools  []string
	}{
		{suffix: ".tar", tools: []string{"tar"}},
		{suffix: ".tar.bz2", tools: []string{"tar", "bzip2"}},
		{suffix: ".tar.xz", tools: []string{"tar", "xz"}},
		{suffix: ".tar.zst", tools: []string{"tar", "zstd"}},
	}
	for _, tc := range cases {
		t.Run(tc.suffix, func(t *testing.T) {
			requireRealTools(t, tc.tools...)
			output := filepath.Join(t.TempDir(), "bundle"+tc.suffix)
			format, err := Compress(context.Background(), execx.OS{}, src, output)
			if err != nil {
				t.Fatalf("Compress 失败：%v", err)
			}
			if format.Name != strings.TrimPrefix(tc.suffix, ".") {
				t.Errorf("Compress format = %s", format.Name)
			}
			dest := t.TempDir()
			extracted, err := Extract(context.Background(), execx.OS{}, output, dest)
			if err != nil {
				t.Fatalf("Extract 失败：%v", err)
			}
			if extracted.Name != format.Name {
				t.Errorf("Extract format = %s，期望 %s", extracted.Name, format.Name)
			}
			if got := readFile(t, filepath.Join(dest, sourceBase, "hello.txt")); got != "hello" {
				t.Errorf("hello.txt = %q", got)
			}
			if got := readFile(t, filepath.Join(dest, sourceBase, "sub", "nested.txt")); got != "nested" {
				t.Errorf("nested.txt = %q", got)
			}
		})
	}
}

func TestSingleFileGzRoundTrip(t *testing.T) {
	requireRealTools(t, "gzip")
	src := filepath.Join(t.TempDir(), "note.txt")
	writeFile(t, src, "single file payload")
	output := src + ".gz"

	format, err := Compress(context.Background(), execx.OS{}, src, output)
	if err != nil {
		t.Fatalf("Compress 失败：%v", err)
	}
	if format.Name != "gz" {
		t.Errorf("format = %s，期望 gz", format.Name)
	}

	dest := t.TempDir()
	if _, err := Extract(context.Background(), execx.OS{}, output, dest); err != nil {
		t.Fatalf("Extract 失败：%v", err)
	}
	if got := readFile(t, filepath.Join(dest, "note.txt")); got != "single file payload" {
		t.Errorf("解压内容 = %q", got)
	}
}

func TestSingleFileLz4RoundTrip(t *testing.T) {
	requireRealTools(t, "lz4")
	src := filepath.Join(t.TempDir(), "note.txt")
	writeFile(t, src, "lz4 payload")
	output := src + ".lz4"
	if _, err := Compress(context.Background(), execx.OS{}, src, output); err != nil {
		t.Fatalf("Compress 失败：%v", err)
	}
	dest := t.TempDir()
	if _, err := Extract(context.Background(), execx.OS{}, output, dest); err != nil {
		t.Fatalf("Extract 失败：%v", err)
	}
	if got := readFile(t, filepath.Join(dest, "note.txt")); got != "lz4 payload" {
		t.Errorf("解压内容 = %q", got)
	}
}

func TestSevenZipCabRoundTrip(t *testing.T) {
	requireRealTools(t, "7zz")
	srcDir := t.TempDir()
	src := filepath.Join(srcDir, "hello.txt")
	writeFile(t, src, "cab payload")
	archive := filepath.Join(t.TempDir(), "box.cab")

	result, err := (execx.OS{}).Run(context.Background(), "7zz", []string{"a", "-y", archive, src}, nil)
	if err != nil || result.ExitCode != 0 {
		t.Skipf("7zz 创建 cab 失败（exit=%d, stderr=%s）", result.ExitCode, execx.StderrTail(result.Stderr, 3))
	}

	format, err := Detect(archive)
	if err != nil || format.Name != "cab" {
		t.Fatalf("Detect(cab) = %+v, %v", format, err)
	}

	dest := t.TempDir()
	if _, err := Extract(context.Background(), execx.OS{}, archive, dest); err != nil {
		t.Fatalf("Extract cab 失败：%v", err)
	}
	found := ""
	_ = filepath.Walk(dest, func(path string, info os.FileInfo, walkErr error) error {
		if walkErr != nil || info.IsDir() {
			return nil
		}
		if info.Name() == "hello.txt" {
			found = path
		}
		return nil
	})
	if found == "" {
		t.Fatalf("cab 解压后未找到 hello.txt（dest=%s）", dest)
	}
	if got := readFile(t, found); got != "cab payload" {
		t.Errorf("cab 内容 = %q", got)
	}
}

func TestMissingToolFriendlyError(t *testing.T) {
	dir := t.TempDir()
	input := filepath.Join(dir, "x.cab")
	writeFile(t, input, "not a real cab")
	runner := fakeRunner{lookPath: func(name string) (string, error) { return "", errors.New("not found") }}

	_, err := Extract(context.Background(), runner, input, t.TempDir())
	if err == nil {
		t.Fatal("缺工具应返回错误")
	}
	var missing *MissingToolError
	if !errors.As(err, &missing) {
		t.Fatalf("错误类型 = %T，期望 MissingToolError：%v", err, err)
	}
	if missing.Cmd != "7zz" || missing.Pkg != "7zip" {
		t.Errorf("MissingToolError = %+v", missing)
	}
	if !strings.Contains(err.Error(), "pkg install 7zip") {
		t.Errorf("文案 = %q，应包含 pkg install 7zip", err.Error())
	}
}

func TestCompressUnsupported(t *testing.T) {
	dir := t.TempDir()
	input := filepath.Join(dir, "x.txt")
	writeFile(t, input, "data")
	for _, suffix := range []string{".cab", ".iso", ".rar", ".deb"} {
		if _, err := Compress(context.Background(), fakeRunner{}, input, filepath.Join(dir, "out"+suffix)); !errors.Is(err, ErrCompressUnsupported) {
			t.Errorf("Compress 到 %s 应返回 ErrCompressUnsupported，得到 %v", suffix, err)
		}
	}
}

func TestMainPackageFormatsRejected(t *testing.T) {
	dir := t.TempDir()
	input := filepath.Join(dir, "x.txt")
	writeFile(t, input, "data")
	for _, suffix := range []string{".zip", ".7z", ".tar.gz"} {
		if _, err := Compress(context.Background(), fakeRunner{}, input, filepath.Join(dir, "out"+suffix)); !errors.Is(err, ErrMainPackage) {
			t.Errorf("Compress 到 %s 应返回 ErrMainPackage，得到 %v", suffix, err)
		}
	}
}

func TestExtractMissingInput(t *testing.T) {
	_, err := Extract(context.Background(), fakeRunner{}, filepath.Join(t.TempDir(), "nope.tar"), t.TempDir())
	if !errors.Is(err, ErrInputNotExist) {
		t.Fatalf("应返回 ErrInputNotExist，得到 %v", err)
	}
}

func TestExtractCommandErrorIncludesStderr(t *testing.T) {
	dir := t.TempDir()
	input := filepath.Join(dir, "x.tar")
	writeFile(t, input, "not a real tar")
	runner := fakeRunner{run: func(ctx context.Context, name string, args []string, stdin []byte) (execx.Result, error) {
		return execx.Result{ExitCode: 2, Stderr: []byte("tar: bad archive\nline2")}, nil
	}}
	_, err := Extract(context.Background(), runner, input, t.TempDir())
	if err == nil {
		t.Fatal("命令失败应返回错误")
	}
	var cmdErr *CommandError
	if !errors.As(err, &cmdErr) {
		t.Fatalf("错误类型 = %T，期望 CommandError：%v", err, err)
	}
	if cmdErr.ExitCode != 2 || !strings.Contains(cmdErr.Error(), "tar: bad archive") {
		t.Errorf("CommandError = %+v", cmdErr)
	}
}
