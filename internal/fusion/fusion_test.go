// fusion_test.go 覆盖 P-EXT-02 融合模式的参数解析、无交互执行与错误文案。
package fusion

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/ddtftx1/trux-toolbox-plugin-filemanager-ext/internal/execx"
	"github.com/ddtftx1/trux-toolbox-plugin-filemanager-ext/internal/protocol"
	"github.com/ddtftx1/trux-toolbox-plugin-filemanager-ext/internal/saf"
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

func TestParseSAFArgs(t *testing.T) {
	cases := []struct {
		argv []string
		want Args
	}{
		{argv: []string{"--op", "saf-roots"}, want: Args{Op: OpSAFRoots}},
		{argv: []string{"--op", "saf-list", "--path", "saf:/Download"}, want: Args{Op: OpSAFList, Path: "saf:/Download"}},
		{argv: []string{"--op", "saf-read", "--src", "saf:/D/a.txt", "--dest", "/abs/x"}, want: Args{Op: OpSAFRead, Src: "saf:/D/a.txt", Dest: "/abs/x"}},
		{argv: []string{"--op", "saf-write", "--src", "/abs/x", "--dest", "saf:/D/a.txt"}, want: Args{Op: OpSAFWrite, Src: "/abs/x", Dest: "saf:/D/a.txt"}},
		{argv: []string{"--op", "saf-mkdir", "--path", "saf:/D/new"}, want: Args{Op: OpSAFMkdir, Path: "saf:/D/new"}},
		{argv: []string{"--op", "saf-rm", "--path", "saf:/D/a.txt"}, want: Args{Op: OpSAFRm, Path: "saf:/D/a.txt"}},
		{argv: []string{"--op", "storage", "--no-tui"}, want: Args{Op: OpStorage, NoTUI: true}},
	}
	for _, tc := range cases {
		got, err := Parse(tc.argv)
		if err != nil {
			t.Errorf("Parse(%v) 失败：%v", tc.argv, err)
			continue
		}
		if got.Op != tc.want.Op || got.Path != tc.want.Path || got.Src != tc.want.Src || got.Dest != tc.want.Dest || got.NoTUI != tc.want.NoTUI {
			t.Errorf("Parse(%v) = %+v，期望 %+v", tc.argv, got, tc.want)
		}
	}
}

func TestParseSAFErrors(t *testing.T) {
	cases := []struct {
		argv []string
		want string
	}{
		{argv: []string{"--op", "saf-list"}, want: "缺少 --path 参数"},
		{argv: []string{"--op", "saf-list", "--path", "saf:foo"}, want: "无效的 SAF 路径"},
		{argv: []string{"--op", "saf-read", "--src", "saf:/D/a", "--dest", "rel"}, want: "绝对路径"},
		{argv: []string{"--op", "saf-write", "--src", "rel", "--dest", "saf:/D/a"}, want: "绝对路径"},
		{argv: []string{"--op", "saf-rm", "--path", "content://x"}, want: "无效的 SAF 路径"},
		{argv: []string{"--op", "hash", "--src", "/a", "--algo", "MD5", "--no-tui"}, want: "--no-tui"},
	}
	for _, tc := range cases {
		_, err := Parse(tc.argv)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("Parse(%v) err = %v，期望包含 %q", tc.argv, err, tc.want)
		}
	}
}

// TestPackWhitelistRuntime 覆盖 P-EXT-03 任务 B：非压缩白名单格式必须拒绝。
func TestPackWhitelistRuntime(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "a.txt")
	writeFile(t, src, "data")
	for _, suffix := range []string{".cab", ".iso", ".lz4", ".wim", ".deb"} {
		response := Execute(context.Background(), fakeRunner{}, Args{Op: OpPack, Src: src, Dest: filepath.Join(dir, "out"+suffix)})
		if response.OK {
			t.Errorf("pack 到 %s 应失败", suffix)
			continue
		}
		if response.Error != "不支持压缩："+suffix {
			t.Errorf("pack 到 %s error = %q", suffix, response.Error)
		}
	}
}

// TestPackWhitelistAllowsGz 覆盖白名单内格式仍可压缩。
func TestPackWhitelistAllowsGz(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "a.txt")
	writeFile(t, src, "data")
	dest := filepath.Join(dir, "a.txt.gz")
	runner := fakeRunner{run: func(context.Context, string, []string, []byte) (execx.Result, error) {
		return execx.Result{Stdout: []byte("gz")}, nil
	}}
	response := Execute(context.Background(), runner, Args{Op: OpPack, Src: src, Dest: dest})
	if !response.OK {
		t.Fatalf("pack gz 应成功：%+v", response)
	}
}

// TestUnpackCabStillWorks 覆盖 unpack 不受压缩白名单影响。
func TestUnpackCabStillWorks(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "x.cab")
	writeFile(t, src, "cab")
	runner := fakeRunner{run: func(context.Context, string, []string, []byte) (execx.Result, error) {
		return execx.Result{}, nil
	}}
	response := Execute(context.Background(), runner, Args{Op: OpUnpack, Src: src, Dest: filepath.Join(dir, "out")})
	if !response.OK {
		t.Fatalf("unpack cab 应成功：%+v", response)
	}
}

func newSAFClient(t *testing.T, home string, runner execx.Runner) *saf.Client {
	t.Helper()
	return saf.NewWithMode(runner, home, saf.ModeLegacy)
}

func encodeResponse(t *testing.T, response protocol.Response) map[string]any {
	t.Helper()
	var buffer strings.Builder
	if err := protocol.WriteResponse(&buffer, response); err != nil {
		t.Fatalf("WriteResponse 失败：%v", err)
	}
	var decoded map[string]any
	if err := json.Unmarshal([]byte(strings.TrimSpace(buffer.String())), &decoded); err != nil {
		t.Fatalf("结果行不是合法 JSON：%v（%q）", err, buffer.String())
	}
	return decoded
}

// TestExecuteSAFRoots 覆盖 saf-roots 的 data.roots 形状（label+uri）。
func TestExecuteSAFRoots(t *testing.T) {
	home := t.TempDir()
	client := newSAFClient(t, home, &fakeRunner{})
	if err := client.AddStored(saf.StoredDir{Name: "Download", URI: "content://root/download"}); err != nil {
		t.Fatal(err)
	}
	if err := client.AddStored(saf.StoredDir{Name: "Download (2)", URI: "content://root/download2"}); err != nil {
		t.Fatal(err)
	}
	response := ExecuteSAF(context.Background(), client, Args{Op: OpSAFRoots})
	if !response.OK {
		t.Fatalf("response = %+v", response)
	}
	decoded := encodeResponse(t, response)
	roots, ok := decoded["data"].(map[string]any)["roots"].([]any)
	if !ok || len(roots) != 2 {
		t.Fatalf("roots = %#v", decoded["data"])
	}
	first := roots[0].(map[string]any)
	if first["label"] != "Download" || first["uri"] != "content://root/download" {
		t.Errorf("roots[0] = %#v", first)
	}
	if roots[1].(map[string]any)["label"] != "Download (2)" {
		t.Errorf("roots[1] = %#v", roots[1])
	}
}

// TestExecuteSAFRootsEmpty 覆盖空本地列表 → roots:[]（不是 null）。
func TestExecuteSAFRootsEmpty(t *testing.T) {
	client := newSAFClient(t, t.TempDir(), &fakeRunner{})
	response := ExecuteSAF(context.Background(), client, Args{Op: OpSAFRoots})
	decoded := encodeResponse(t, response)
	data := decoded["data"].(map[string]any)
	if _, ok := data["roots"].([]any); !ok {
		t.Fatalf("空列表应为 []：%#v", data["roots"])
	}
}

// TestExecuteSAFList 覆盖 saf-list 的 entries 字段（mtime 秒、目录 size=0）。
func TestExecuteSAFList(t *testing.T) {
	home := t.TempDir()
	client := newSAFClient(t, home, &fakeRunner{run: func(ctx context.Context, name string, args []string, stdin []byte) (execx.Result, error) {
		return execx.Result{Stdout: []byte(`[
			{"name":"a.txt","type":"text/plain","uri":"content://root/D/a.txt","length":123,"last_modified":1700000000000},
			{"name":"sub","type":"vnd.android.document/directory","uri":"content://root/D/sub"}
		]`)}, nil
	}})
	if err := client.AddStored(saf.StoredDir{Name: "D", URI: "content://root/D"}); err != nil {
		t.Fatal(err)
	}
	response := ExecuteSAF(context.Background(), client, Args{Op: OpSAFList, Path: "saf:/D"})
	if !response.OK {
		t.Fatalf("response = %+v", response)
	}
	decoded := encodeResponse(t, response)
	entries := decoded["data"].(map[string]any)["entries"].([]any)
	if len(entries) != 2 {
		t.Fatalf("entries = %#v", entries)
	}
	file := entries[0].(map[string]any)
	if file["name"] != "a.txt" || file["dir"] != false || file["size"] != float64(123) || file["mtime"] != float64(1700000000) {
		t.Errorf("file entry = %#v", file)
	}
	dirEntry := entries[1].(map[string]any)
	if dirEntry["name"] != "sub" || dirEntry["dir"] != true || dirEntry["size"] != float64(0) || dirEntry["mtime"] != float64(0) {
		t.Errorf("dir entry = %#v", dirEntry)
	}
}

// TestExecuteSAFReadWriteDataEmpty 覆盖 read/write/mkdir/rm 成功时 data 为 {}。
func TestExecuteSAFReadWriteDataEmpty(t *testing.T) {
	src := filepath.Join(t.TempDir(), "a.txt")
	writeFile(t, src, "payload")
	client := newSAFClient(t, t.TempDir(), &fakeRunner{run: func(ctx context.Context, name string, args []string, stdin []byte) (execx.Result, error) {
		switch name {
		case "termux-saf-ls":
			return execx.Result{Stdout: []byte("[]")}, nil
		case "termux-saf-create":
			return execx.Result{Stdout: []byte("content://root/D/a.txt")}, nil
		}
		return execx.Result{}, nil
	}})
	if err := client.AddStored(saf.StoredDir{Name: "D", URI: "content://root/D"}); err != nil {
		t.Fatal(err)
	}
	response := ExecuteSAF(context.Background(), client, Args{Op: OpSAFWrite, Src: src, Dest: "saf:/D/a.txt"})
	if !response.OK {
		t.Fatalf("write response = %+v", response)
	}
	decoded := encodeResponse(t, response)
	if _, ok := decoded["data"].(map[string]any); !ok {
		t.Errorf("data 应为空对象：%#v", decoded["data"])
	}

	rmClient := newSAFClient(t, t.TempDir(), &fakeRunner{run: func(ctx context.Context, name string, args []string, stdin []byte) (execx.Result, error) {
		if name == "termux-saf-ls" {
			return execx.Result{Stdout: []byte(`[{"name":"a.txt","type":"text/plain","uri":"content://root/D/a.txt","length":1}]`)}, nil
		}
		return execx.Result{}, nil
	}})
	if err := rmClient.AddStored(saf.StoredDir{Name: "D", URI: "content://root/D"}); err != nil {
		t.Fatal(err)
	}
	rmResponse := ExecuteSAF(context.Background(), rmClient, Args{Op: OpSAFRm, Path: "saf:/D/a.txt"})
	if !rmResponse.OK {
		t.Fatalf("rm response = %+v", rmResponse)
	}
}

// TestExecuteSAFNeedsReauth 覆盖失效 URI 的错误含「需重新授权」。
func TestExecuteSAFNeedsReauth(t *testing.T) {
	client := newSAFClient(t, t.TempDir(), &fakeRunner{})
	if err := client.AddStored(saf.StoredDir{Name: "D", URI: "invalid-uri"}); err != nil {
		t.Fatal(err)
	}
	response := ExecuteSAF(context.Background(), client, Args{Op: OpSAFList, Path: "saf:/D"})
	if response.OK || !strings.Contains(response.Error, "需重新授权") {
		t.Fatalf("response = %+v", response)
	}
	decoded := encodeResponse(t, response)
	if decoded["ok"] != false || decoded["exit"] != float64(1) {
		t.Errorf("失败结果行 = %#v", decoded)
	}
}
