// fusion_test.go 覆盖 P-EXT-02 融合模式的参数解析、无交互执行与错误文案。
package fusion

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/ddtftx1/trux-toolbox-plugin-filemanager-ext/internal/execx"
	"github.com/ddtftx1/trux-toolbox-plugin-filemanager-ext/internal/protocol"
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

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("写文件失败：%v", err)
	}
}

func TestHasOp(t *testing.T) {
	cases := []struct {
		argv []string
		want bool
	}{
		{argv: nil, want: false},
		{argv: []string{"--src", "/a"}, want: false},
		{argv: []string{"--op", "hash"}, want: true},
		{argv: []string{"--op=unpack"}, want: true},
	}
	for _, tc := range cases {
		if got := HasOp(tc.argv); got != tc.want {
			t.Errorf("HasOp(%v) = %v，期望 %v", tc.argv, got, tc.want)
		}
	}
}

func TestParseErrors(t *testing.T) {
	cases := []struct {
		name string
		argv []string
		want string
	}{
		{name: "缺 op", argv: []string{"--src", "/a"}, want: "缺少 --op 参数"},
		{name: "op 缺值", argv: []string{"--op"}, want: "缺少 --op 的值"},
		{name: "未知 op", argv: []string{"--op", "zip"}, want: "不支持的 --op：zip"},
		{name: "unpack 缺 src", argv: []string{"--op", "unpack"}, want: "缺少 --src 参数"},
		{name: "unpack 缺 dest", argv: []string{"--op", "unpack", "--src", "/a"}, want: "缺少 --dest 参数"},
		{name: "相对 src", argv: []string{"--op", "unpack", "--src", "rel", "--dest", "/a"}, want: "路径必须是绝对路径：rel"},
		{name: "相对 dest", argv: []string{"--op", "pack", "--src", "/a", "--dest", "rel"}, want: "路径必须是绝对路径：rel"},
		{name: "hash 缺 algo", argv: []string{"--op", "hash", "--src", "/a"}, want: "缺少 --algo 参数"},
		{name: "hash 相对 src", argv: []string{"--op", "hash", "--src", "rel", "--algo", "MD5"}, want: "路径必须是绝对路径：rel"},
		{name: "hash 内建 SHA-256", argv: []string{"--op", "hash", "--src", "/a", "--algo", "SHA-256"}, want: "不支持的算法"},
		{name: "未知参数", argv: []string{"--op", "unpack", "--src", "/a", "--dest", "/b", "--foo", "x"}, want: "未知参数：--foo"},
		{name: "重复参数", argv: []string{"--op", "hash", "--src", "/a", "--src", "/b", "--algo", "MD5"}, want: "重复参数：--src"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Parse(tc.argv)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v，期望包含 %q", err, tc.want)
			}
		})
	}
}

func TestParseValid(t *testing.T) {
	unpack, err := Parse([]string{"--op", "unpack", "--src", "/a.tar.zst", "--dest", "/out"})
	if err != nil {
		t.Fatalf("unpack 解析失败：%v", err)
	}
	if unpack.Op != OpUnpack || unpack.Src != "/a.tar.zst" || unpack.Dest != "/out" {
		t.Errorf("unpack = %+v", unpack)
	}

	hash, err := Parse([]string{"--op=hash", "--src=/a.txt", "--algo=md5"})
	if err != nil {
		t.Fatalf("hash 解析失败：%v", err)
	}
	if hash.Op != OpHash || hash.Algo != "md5" {
		t.Errorf("hash = %+v", hash)
	}

	storage, err := Parse([]string{"--op", "storage"})
	if err != nil || storage.Op != OpStorage {
		t.Errorf("storage = %+v, err = %v", storage, err)
	}
}

// TestExecuteHashData 覆盖 --op hash 的 data 字段。
func TestExecuteHashData(t *testing.T) {
	path := filepath.Join(t.TempDir(), "abc.txt")
	writeFile(t, path, "abc")

	response := Execute(context.Background(), fakeRunner{}, Args{Op: OpHash, Src: path, Algo: "MD5"})
	if !response.OK || response.Exit != 0 {
		t.Fatalf("response = %+v", response)
	}
	data, ok := response.Data.(map[string]string)
	if !ok {
		t.Fatalf("Data 类型 = %T", response.Data)
	}
	if data["algo"] != "MD5" {
		t.Errorf("algo = %q", data["algo"])
	}
	if data["value"] != "900150983cd24fb0d6963f7d28e17f72" {
		t.Errorf("value = %q", data["value"])
	}
}

func TestExecuteUnpackFake(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "a.tar")
	writeFile(t, src, "fake tar")
	dest := filepath.Join(dir, "out")
	runner := fakeRunner{run: func(context.Context, string, []string, []byte) (execx.Result, error) {
		return execx.Result{ExitCode: 0}, nil
	}}
	response := Execute(context.Background(), runner, Args{Op: OpUnpack, Src: src, Dest: dest})
	if !response.OK {
		t.Fatalf("response = %+v", response)
	}
}

func TestExecutePackFake(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "a.txt")
	writeFile(t, src, "payload")
	dest := filepath.Join(dir, "a.txt.gz")
	runner := fakeRunner{run: func(context.Context, string, []string, []byte) (execx.Result, error) {
		return execx.Result{ExitCode: 0, Stdout: []byte("fake-gzip")}, nil
	}}
	response := Execute(context.Background(), runner, Args{Op: OpPack, Src: src, Dest: dest})
	if !response.OK {
		t.Fatalf("response = %+v", response)
	}
	data, err := os.ReadFile(dest)
	if err != nil || string(data) != "fake-gzip" {
		t.Errorf("输出文件 = %q, err = %v", data, err)
	}
}

// TestErrorMessages 覆盖 P-EXT-02 第 3 节要求的四类错误文案。
func TestErrorMessages(t *testing.T) {
	t.Run("缺工具", func(t *testing.T) {
		dir := t.TempDir()
		src := filepath.Join(dir, "x.cab")
		writeFile(t, src, "fake")
		runner := fakeRunner{lookPath: func(string) (string, error) { return "", errors.New("not found") }}
		response := Execute(context.Background(), runner, Args{Op: OpUnpack, Src: src, Dest: filepath.Join(dir, "out")})
		if response.OK || response.Error != "缺少 7zz，请执行 pkg install 7zip" {
			t.Errorf("response = %+v", response)
		}
	})
	t.Run("格式不支持", func(t *testing.T) {
		dir := t.TempDir()
		src := filepath.Join(dir, "x.foo")
		writeFile(t, src, "fake")
		response := Execute(context.Background(), fakeRunner{}, Args{Op: OpUnpack, Src: src, Dest: filepath.Join(dir, "out")})
		if !strings.Contains(response.Error, "不支持的文件格式：.foo") {
			t.Errorf("response = %+v", response)
		}
	})
	t.Run("源不存在", func(t *testing.T) {
		response := Execute(context.Background(), fakeRunner{}, Args{Op: OpUnpack, Src: "/abs/not-exist.tar", Dest: "/abs/out"})
		if response.Error != "源文件不存在" {
			t.Errorf("response = %+v", response)
		}
	})
	t.Run("工具 stderr 最后一行", func(t *testing.T) {
		dir := t.TempDir()
		src := filepath.Join(dir, "x.tar")
		writeFile(t, src, "fake")
		runner := fakeRunner{run: func(context.Context, string, []string, []byte) (execx.Result, error) {
			return execx.Result{ExitCode: 2, Stderr: []byte("first line\nlast error line\n")}, nil
		}}
		response := Execute(context.Background(), runner, Args{Op: OpUnpack, Src: src, Dest: filepath.Join(dir, "out")})
		if response.Error != "last error line" {
			t.Errorf("error = %q", response.Error)
		}
	})
	t.Run("工具 stderr 截 200 字符", func(t *testing.T) {
		dir := t.TempDir()
		src := filepath.Join(dir, "x.tar")
		writeFile(t, src, "fake")
		longLine := strings.Repeat("错", 300)
		runner := fakeRunner{run: func(context.Context, string, []string, []byte) (execx.Result, error) {
			return execx.Result{ExitCode: 2, Stderr: []byte(longLine + "\n")}, nil
		}}
		response := Execute(context.Background(), runner, Args{Op: OpUnpack, Src: src, Dest: filepath.Join(dir, "out")})
		if got := utf8.RuneCountInString(response.Error); got != 200 {
			t.Errorf("error 字符数 = %d，期望 200", got)
		}
	})
}

func TestExecuteStorageNotSupportedHere(t *testing.T) {
	response := Execute(context.Background(), fakeRunner{}, Args{Op: OpStorage})
	if response.OK {
		t.Fatal("storage 不应在 Execute 中成功")
	}
}

func TestDescribeErrorCanceled(t *testing.T) {
	if got := DescribeError(context.Canceled, "/x"); got != "操作已取消" {
		t.Errorf("DescribeError = %q", got)
	}
	if got := DescribeError(context.DeadlineExceeded, "/x"); got != "操作超时" {
		t.Errorf("DescribeError = %q", got)
	}
}

func TestResponseSerializationHasData(t *testing.T) {
	path := filepath.Join(t.TempDir(), "abc.txt")
	writeFile(t, path, "abc")
	response := Execute(context.Background(), fakeRunner{}, Args{Op: OpHash, Src: path, Algo: "SHA-1"})

	var encoded strings.Builder
	if err := protocol.WriteResponse(&encoded, response); err != nil {
		t.Fatalf("WriteResponse 失败：%v", err)
	}
	line := strings.TrimSpace(encoded.String())
	if strings.Contains(line, "\n") {
		t.Fatalf("结果行不应多次换行：%q", line)
	}
	if !strings.Contains(line, `"data":{"algo":"SHA-1","value":"a9993e364706816aba3e25717850c26c9cd0d89d"}`) {
		t.Errorf("结果行 = %s", line)
	}
}
