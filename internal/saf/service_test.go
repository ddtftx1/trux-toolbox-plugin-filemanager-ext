// service_test.go 覆盖 saf-* 服务层的路径解析、流式读写、递归删除与错误映射。
package saf

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ddtftx1/trux-toolbox-plugin-filemanager-ext/internal/execx"
	"github.com/ddtftx1/trux-toolbox-plugin-filemanager-ext/internal/safpath"
)

// newServiceTestClient 创建带本地列表的 legacy 客户端。
func newServiceTestClient(t *testing.T, roots map[string]string, run func(ctx context.Context, name string, args []string, stdin []byte) (execx.Result, error)) (*Client, string) {
	t.Helper()
	home := t.TempDir()
	runner := &fakeRunner{run: run}
	client := New(runner, home)
	for label, uri := range roots {
		if err := client.AddStored(StoredDir{Name: label, URI: uri}); err != nil {
			t.Fatalf("AddStored 失败：%v", err)
		}
	}
	return client, home
}

func TestRootsListAndRootEntries(t *testing.T) {
	client, _ := newServiceTestClient(t, map[string]string{
		"Download":  "content://root/download",
		"Documents": "content://root/documents",
	}, nil)

	roots, err := client.RootsList()
	if err != nil {
		t.Fatalf("RootsList 失败：%v", err)
	}
	if len(roots) != 2 || roots[0].Label == "" || roots[0].URI == "" {
		t.Fatalf("roots = %+v", roots)
	}

	entries, err := client.ListPath(context.Background(), safpath.Path{Raw: "saf:/"})
	if err != nil {
		t.Fatalf("ListPath(根) 失败：%v", err)
	}
	if len(entries) != 2 || !entries[0].IsDir {
		t.Fatalf("根 entries = %+v", entries)
	}
}

func TestRootsListEmpty(t *testing.T) {
	home := t.TempDir()
	client := New(&fakeRunner{}, home)
	roots, err := client.RootsList()
	if err != nil || len(roots) != 0 {
		t.Fatalf("空列表 = %+v, %v", roots, err)
	}
}

func TestListPathResolvesNested(t *testing.T) {
	var listedURIs []string
	client, _ := newServiceTestClient(t, map[string]string{"D": "content://root/D"}, func(ctx context.Context, name string, args []string, stdin []byte) (execx.Result, error) {
		if name != cmdLS {
			return execx.Result{}, nil
		}
		listedURIs = append(listedURIs, args[0])
		switch args[0] {
		case "content://root/D":
			return execx.Result{Stdout: []byte(`[{"name":"sub","type":"vnd.android.document/directory","uri":"content://root/D/sub"}]`)}, nil
		case "content://root/D/sub":
			return execx.Result{Stdout: []byte(`[{"name":"a.txt","type":"text/plain","uri":"content://root/D/sub/a.txt","length":3,"last_modified":1700000000000}]`)}, nil
		}
		return execx.Result{Stdout: []byte("[]")}, nil
	})

	path, err := safpath.Parse("saf:/D/sub")
	if err != nil {
		t.Fatal(err)
	}
	entries, err := client.ListPath(context.Background(), path)
	if err != nil {
		t.Fatalf("ListPath 失败：%v", err)
	}
	if len(entries) != 1 || entries[0].Name != "a.txt" || entries[0].IsDir || entries[0].Size != 3 {
		t.Fatalf("entries = %+v", entries)
	}
	if got := strings.Join(listedURIs, ","); got != "content://root/D,content://root/D/sub" {
		t.Errorf("解析顺序 = %s", got)
	}
}

func TestListPathErrors(t *testing.T) {
	client, _ := newServiceTestClient(t, map[string]string{"D": "content://root/D"}, func(ctx context.Context, name string, args []string, stdin []byte) (execx.Result, error) {
		return execx.Result{Stdout: []byte("[]")}, nil
	})
	missing := safpath.Path{Raw: "saf:/D/nope", Root: "D", Segments: []string{"nope"}}
	if _, err := client.ListPath(context.Background(), missing); !errors.Is(err, ErrPathNotFound) {
		t.Errorf("err = %v，期望 ErrPathNotFound", err)
	}
	unknown := safpath.Path{Raw: "saf:/X", Root: "X"}
	if _, err := client.ListPath(context.Background(), unknown); !errors.Is(err, ErrUnknownRoot) {
		t.Errorf("err = %v，期望 ErrUnknownRoot", err)
	}
}

func TestListPathInvalidURIWrapsReauth(t *testing.T) {
	client, _ := newServiceTestClient(t, map[string]string{"D": "bogus-uri"}, nil)
	path := safpath.Path{Raw: "saf:/D", Root: "D"}
	_, err := client.ListPath(context.Background(), path)
	if !errors.Is(err, ErrNeedsReauth) {
		t.Fatalf("err = %v，期望 ErrNeedsReauth", err)
	}
	if !strings.Contains(err.Error(), "需重新授权") {
		t.Errorf("错误文案应含「需重新授权」：%v", err)
	}
}

func TestReadPathStreamsToFile(t *testing.T) {
	client, _ := newServiceTestClient(t, map[string]string{"D": "content://root/D"}, func(ctx context.Context, name string, args []string, stdin []byte) (execx.Result, error) {
		switch name {
		case cmdLS:
			return execx.Result{Stdout: []byte(`[{"name":"a.txt","type":"text/plain","uri":"content://root/D/a.txt","length":5}]`)}, nil
		case cmdRead:
			return execx.Result{Stdout: []byte("hello")}, nil
		}
		return execx.Result{}, nil
	})
	dest := filepath.Join(t.TempDir(), "out.txt")
	path := safpath.Path{Raw: "saf:/D/a.txt", Root: "D", Segments: []string{"a.txt"}}
	if err := client.ReadPath(context.Background(), path, dest); err != nil {
		t.Fatalf("ReadPath 失败：%v", err)
	}
	data, err := os.ReadFile(dest)
	if err != nil || string(data) != "hello" {
		t.Fatalf("dest = %q, %v", data, err)
	}
}

func TestReadPathDirectoryError(t *testing.T) {
	client, _ := newServiceTestClient(t, map[string]string{"D": "content://root/D"}, func(ctx context.Context, name string, args []string, stdin []byte) (execx.Result, error) {
		return execx.Result{Stdout: []byte(`[{"name":"sub","type":"vnd.android.document/directory","uri":"content://root/D/sub"}]`)}, nil
	})
	path := safpath.Path{Raw: "saf:/D/sub", Root: "D", Segments: []string{"sub"}}
	if err := client.ReadPath(context.Background(), path, filepath.Join(t.TempDir(), "x")); !errors.Is(err, ErrIsDirectory) {
		t.Errorf("err = %v，期望 ErrIsDirectory", err)
	}
}

func TestWritePathCreatesThenWrites(t *testing.T) {
	var created bool
	var written []byte
	client, _ := newServiceTestClient(t, map[string]string{"D": "content://root/D"}, func(ctx context.Context, name string, args []string, stdin []byte) (execx.Result, error) {
		switch name {
		case cmdLS:
			return execx.Result{Stdout: []byte("[]")}, nil
		case cmdCreate:
			created = true
			if strings.Join(args, "|") != "content://root/D|a.txt" {
				t.Errorf("create 参数 = %v", args)
			}
			return execx.Result{Stdout: []byte("content://root/D/a.txt")}, nil
		case cmdWrite:
			written = append([]byte(nil), stdin...)
			return execx.Result{}, nil
		}
		return execx.Result{}, nil
	})
	src := filepath.Join(t.TempDir(), "a.txt")
	if err := os.WriteFile(src, []byte("payload"), 0o644); err != nil {
		t.Fatal(err)
	}
	path := safpath.Path{Raw: "saf:/D/a.txt", Root: "D", Segments: []string{"a.txt"}}
	if err := client.WritePath(context.Background(), src, path); err != nil {
		t.Fatalf("WritePath 失败：%v", err)
	}
	if !created {
		t.Error("目标不存在时应先 create")
	}
	if string(written) != "payload" {
		t.Errorf("写入内容 = %q", written)
	}
}

func TestWritePathExistingFile(t *testing.T) {
	var created bool
	client, _ := newServiceTestClient(t, map[string]string{"D": "content://root/D"}, func(ctx context.Context, name string, args []string, stdin []byte) (execx.Result, error) {
		switch name {
		case cmdLS:
			return execx.Result{Stdout: []byte(`[{"name":"a.txt","type":"text/plain","uri":"content://root/D/a.txt","length":1}]`)}, nil
		case cmdCreate:
			created = true
			return execx.Result{}, nil
		case cmdWrite:
			return execx.Result{}, nil
		}
		return execx.Result{}, nil
	})
	src := filepath.Join(t.TempDir(), "a.txt")
	if err := os.WriteFile(src, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	path := safpath.Path{Raw: "saf:/D/a.txt", Root: "D", Segments: []string{"a.txt"}}
	if err := client.WritePath(context.Background(), src, path); err != nil {
		t.Fatalf("WritePath 失败：%v", err)
	}
	if created {
		t.Error("目标已存在时不应再 create")
	}
}

func TestWritePathLocalSourceMissing(t *testing.T) {
	client, _ := newServiceTestClient(t, map[string]string{"D": "content://root/D"}, nil)
	path := safpath.Path{Raw: "saf:/D/a.txt", Root: "D", Segments: []string{"a.txt"}}
	err := client.WritePath(context.Background(), "/abs/not-exist", path)
	if err == nil || !strings.Contains(err.Error(), "源文件不存在") {
		t.Errorf("err = %v", err)
	}
}

func TestMkdirPath(t *testing.T) {
	var mkdirArgs []string
	client, _ := newServiceTestClient(t, map[string]string{"D": "content://root/D"}, func(ctx context.Context, name string, args []string, stdin []byte) (execx.Result, error) {
		switch name {
		case cmdLS:
			return execx.Result{Stdout: []byte("[]")}, nil
		case cmdMkdir:
			mkdirArgs = args
			return execx.Result{Stdout: []byte("content://root/D/new")}, nil
		}
		return execx.Result{}, nil
	})
	path := safpath.Path{Raw: "saf:/D/new", Root: "D", Segments: []string{"new"}}
	if err := client.MkdirPath(context.Background(), path); err != nil {
		t.Fatalf("MkdirPath 失败：%v", err)
	}
	if strings.Join(mkdirArgs, "|") != "content://root/D|new" {
		t.Errorf("mkdir 参数 = %v", mkdirArgs)
	}

	// 已存在 → ErrAlreadyExists
	existingClient, _ := newServiceTestClient(t, map[string]string{"D": "content://root/D"}, func(ctx context.Context, name string, args []string, stdin []byte) (execx.Result, error) {
		return execx.Result{Stdout: []byte(`[{"name":"new","type":"vnd.android.document/directory","uri":"content://root/D/new"}]`)}, nil
	})
	if err := existingClient.MkdirPath(context.Background(), path); !errors.Is(err, ErrAlreadyExists) {
		t.Errorf("err = %v，期望 ErrAlreadyExists", err)
	}
}

func TestRemovePathRecursive(t *testing.T) {
	var removed []string
	client, _ := newServiceTestClient(t, map[string]string{"D": "content://root/D"}, func(ctx context.Context, name string, args []string, stdin []byte) (execx.Result, error) {
		switch name {
		case cmdLS:
			switch args[0] {
			case "content://root/D":
				return execx.Result{Stdout: []byte(`[{"name":"dir","type":"vnd.android.document/directory","uri":"content://root/D/dir"}]`)}, nil
			case "content://root/D/dir":
				return execx.Result{Stdout: []byte(`[
					{"name":"a.txt","type":"text/plain","uri":"content://root/D/dir/a.txt","length":1},
					{"name":"sub","type":"vnd.android.document/directory","uri":"content://root/D/dir/sub"}
				]`)}, nil
			case "content://root/D/dir/sub":
				return execx.Result{Stdout: []byte(`[{"name":"b.txt","type":"text/plain","uri":"content://root/D/dir/sub/b.txt","length":1}]`)}, nil
			}
			return execx.Result{Stdout: []byte("[]")}, nil
		case cmdRemove:
			removed = append(removed, args[0])
			return execx.Result{}, nil
		}
		return execx.Result{}, nil
	})
	path := safpath.Path{Raw: "saf:/D/dir", Root: "D", Segments: []string{"dir"}}
	if err := client.RemovePath(context.Background(), path); err != nil {
		t.Fatalf("RemovePath 失败：%v", err)
	}
	want := []string{
		"content://root/D/dir/a.txt",
		"content://root/D/dir/sub/b.txt",
		"content://root/D/dir/sub",
		"content://root/D/dir",
	}
	if strings.Join(removed, ",") != strings.Join(want, ",") {
		t.Errorf("删除顺序 = %v，期望子项先删（%v）", removed, want)
	}
}

func TestRemovePathExit2NeedsReauth(t *testing.T) {
	client, _ := newServiceTestClient(t, map[string]string{"D": "content://root/D"}, func(ctx context.Context, name string, args []string, stdin []byte) (execx.Result, error) {
		switch name {
		case cmdLS:
			return execx.Result{Stdout: []byte(`[{"name":"a.txt","type":"text/plain","uri":"content://root/D/a.txt","length":1}]`)}, nil
		case cmdRemove:
			return execx.Result{ExitCode: 2}, nil
		}
		return execx.Result{}, nil
	})
	path := safpath.Path{Raw: "saf:/D/a.txt", Root: "D", Segments: []string{"a.txt"}}
	err := client.RemovePath(context.Background(), path)
	if !errors.Is(err, ErrNeedsReauth) || !strings.Contains(err.Error(), "需重新授权") {
		t.Fatalf("err = %v", err)
	}
}

func TestDetectMode(t *testing.T) {
	legacy := &fakeRunner{run: func(ctx context.Context, name string, args []string, stdin []byte) (execx.Result, error) {
		return execx.Result{ExitCode: 1, Stderr: []byte("too many arguments")}, nil
	}}
	if got := DetectMode(context.Background(), legacy); got != ModeLegacy {
		t.Errorf("DetectMode = %v，期望 legacy", got)
	}
	managedir := &fakeRunner{run: func(ctx context.Context, name string, args []string, stdin []byte) (execx.Result, error) {
		return execx.Result{Stdout: []byte("Usage: termux-saf-managedir <command>\n  dirs\n  ls\n")}, nil
	}}
	if got := DetectMode(context.Background(), managedir); got != ModeManagedir {
		t.Errorf("DetectMode = %v，期望 managedir", got)
	}
}
