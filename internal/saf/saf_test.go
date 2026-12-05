// saf_test.go 覆盖 termux-saf-* 封装：fake 命令注入、stderr 噪声、取消、rm 退出码、
// 目录 Size 与本地列表持久化。
package saf

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ddtftx1/trux-toolbox-plugin-filemanager-ext/internal/execx"
	"github.com/ddtftx1/trux-toolbox-plugin-filemanager-ext/internal/safpath"
)

type call struct {
	name  string
	args  []string
	stdin []byte
}

type fakeRunner struct {
	lookPath func(name string) (string, error)
	run      func(ctx context.Context, name string, args []string, stdin []byte) (execx.Result, error)

	calls     []call
	deadlines map[string]time.Duration
}

func (f *fakeRunner) LookPath(name string) (string, error) {
	if f.lookPath != nil {
		return f.lookPath(name)
	}
	return "/fake/" + name, nil
}

func (f *fakeRunner) Run(ctx context.Context, name string, args []string, stdin []byte) (execx.Result, error) {
	if f.deadlines == nil {
		f.deadlines = map[string]time.Duration{}
	}
	if deadline, ok := ctx.Deadline(); ok {
		f.deadlines[name] = time.Until(deadline)
	}
	f.calls = append(f.calls, call{name: name, args: args, stdin: stdin})
	if f.run != nil {
		return f.run(ctx, name, args, stdin)
	}
	return execx.Result{}, nil
}

func (f *fakeRunner) find(name string) (call, bool) {
	for _, c := range f.calls {
		if c.name == name {
			return c, true
		}
	}
	return call{}, false
}

func TestAvailable(t *testing.T) {
	client := New(&fakeRunner{lookPath: func(string) (string, error) { return "/fake/ls", nil }}, t.TempDir())
	if !client.Available() {
		t.Error("LookPath 成功时 Available 应为 true")
	}
	missing := New(&fakeRunner{lookPath: func(string) (string, error) { return "", errors.New("not found") }}, t.TempDir())
	if missing.Available() {
		t.Error("LookPath 失败时 Available 应为 false")
	}
}

// TestDirsParsesDirectorySizeAndModTime 覆盖目录无 length → Size=-1。
func TestDirsParsesDirectorySizeAndModTime(t *testing.T) {
	runner := &fakeRunner{run: func(ctx context.Context, name string, args []string, stdin []byte) (execx.Result, error) {
		return execx.Result{Stdout: []byte(`[
			{"name":"ubuntu","type":"vnd.android.document/directory","uri":"content://x/tree/%2F","last_modified":1795358911000},
			{"name":"a.txt","type":"text/plain","uri":"content://x/document/a","last_modified":1795358912000,"length":123}
		]`)}, nil
	}}
	client := New(runner, t.TempDir())

	entries, err := client.Dirs(context.Background())
	if err != nil {
		t.Fatalf("Dirs 失败：%v", err)
	}
	if len(entries) != 2 {
		t.Fatalf("entries = %d", len(entries))
	}
	dir := entries[0]
	if !dir.IsDir {
		t.Error("目录 IsDir = false")
	}
	if dir.Size != -1 {
		t.Errorf("目录 Size = %d，期望 -1", dir.Size)
	}
	if dir.ModTime.UnixMilli() != 1795358911000 {
		t.Errorf("目录 ModTime = %v", dir.ModTime)
	}
	file := entries[1]
	if file.IsDir {
		t.Error("文件 IsDir = true")
	}
	if file.Size != 123 {
		t.Errorf("文件 Size = %d，期望 123", file.Size)
	}
}

// TestListIgnoresStderrNoise 覆盖「stderr 噪声但 stdout 合法 → 成功」。
func TestListIgnoresStderrNoise(t *testing.T) {
	runner := &fakeRunner{run: func(ctx context.Context, name string, args []string, stdin []byte) (execx.Result, error) {
		return execx.Result{
			Stdout: []byte(`[{"name":"f","type":"text/plain","uri":"u","length":1}]`),
			Stderr: []byte("Unsupported argument type: --el api_server_starttime 123\n"),
		}, nil
	}}
	client := New(runner, t.TempDir())
	entries, err := client.List(context.Background(), "content://dir")
	if err != nil {
		t.Fatalf("stderr 噪声不应导致失败：%v", err)
	}
	if len(entries) != 1 || entries[0].Name != "f" {
		t.Errorf("entries = %+v", entries)
	}
}

func TestListEmptyStdoutIsEmpty(t *testing.T) {
	runner := &fakeRunner{run: func(context.Context, string, []string, []byte) (execx.Result, error) {
		return execx.Result{Stdout: []byte("  \n")}, nil
	}}
	client := New(runner, t.TempDir())
	entries, err := client.List(context.Background(), "u")
	if err != nil || entries != nil {
		t.Errorf("空 stdout 应返回空列表：%+v, %v", entries, err)
	}
}

func TestListMalformedJSON(t *testing.T) {
	runner := &fakeRunner{run: func(context.Context, string, []string, []byte) (execx.Result, error) {
		return execx.Result{Stdout: []byte("not json")}, nil
	}}
	client := New(runner, t.TempDir())
	if _, err := client.List(context.Background(), "u"); err == nil {
		t.Fatal("非法 JSON 应报错")
	}
}

// TestAddCanceledOnEmptyStdout 覆盖「stdout 空 + exit 0 → 取消」。
func TestAddCanceledOnEmptyStdout(t *testing.T) {
	runner := &fakeRunner{run: func(context.Context, string, []string, []byte) (execx.Result, error) {
		return execx.Result{Stdout: []byte(""), ExitCode: 0}, nil
	}}
	client := New(runner, t.TempDir())
	_, err := client.Add(context.Background())
	if !errors.Is(err, ErrCanceled) {
		t.Fatalf("应返回 ErrCanceled，得到 %v", err)
	}
}

// TestAddTimeoutIs180s 覆盖 managedir 的超时是 180s。
func TestAddTimeoutIs180s(t *testing.T) {
	runner := &fakeRunner{run: func(context.Context, string, []string, []byte) (execx.Result, error) {
		return execx.Result{Stdout: []byte("")}, nil // 取消，避免继续调 Dirs
	}}
	client := New(runner, t.TempDir())
	_, _ = client.Add(context.Background())
	remaining, ok := runner.deadlines[cmdManagedir]
	if !ok {
		t.Fatal("没有记录 managedir 的 deadline")
	}
	if remaining < 170*time.Second || remaining > 180*time.Second {
		t.Errorf("managedir 超时剩余 = %v，期望约 180s", remaining)
	}
}

// TestDefaultTimeoutIs20s 覆盖普通 SAF 操作超时 20s。
func TestDefaultTimeoutIs20s(t *testing.T) {
	runner := &fakeRunner{run: func(context.Context, string, []string, []byte) (execx.Result, error) {
		return execx.Result{Stdout: []byte("[]")}, nil
	}}
	client := New(runner, t.TempDir())
	if _, err := client.List(context.Background(), "u"); err != nil {
		t.Fatal(err)
	}
	remaining := runner.deadlines[cmdLS]
	if remaining <= 0 || remaining > 20*time.Second {
		t.Errorf("ls 超时剩余 = %v，期望约 20s", remaining)
	}
}

// TestRemoveExitCodesDifferentMessages 覆盖 rm 退出码 1/2 不同提示。
func TestRemoveExitCodesDifferentMessages(t *testing.T) {
	code := 0
	runner := &fakeRunner{run: func(ctx context.Context, name string, args []string, stdin []byte) (execx.Result, error) {
		return execx.Result{ExitCode: code}, nil
	}}
	client := New(runner, t.TempDir())

	code = 0
	if err := client.Remove(context.Background(), "u"); err != nil {
		t.Fatalf("退出码 0 应成功：%v", err)
	}

	code = 1
	err1 := client.Remove(context.Background(), "u")
	if err1 == nil || !errors.Is(err1, ErrRemoveFailed) || !strings.Contains(err1.Error(), "退出码 1") {
		t.Fatalf("退出码 1 错误 = %v", err1)
	}

	code = 2
	err2 := client.Remove(context.Background(), "u")
	if err2 == nil || !errors.Is(err2, ErrRemoveFailed) || !strings.Contains(err2.Error(), "退出码 2") {
		t.Fatalf("退出码 2 错误 = %v", err2)
	}
	if err1.Error() == err2.Error() {
		t.Errorf("退出码 1/2 的提示不应相同：%q", err1.Error())
	}
}

// TestReadWriteCreateMkdirArguments 覆盖命令与参数/ stdin 透传。
func TestReadWriteCreateMkdirArguments(t *testing.T) {
	runner := &fakeRunner{run: func(ctx context.Context, name string, args []string, stdin []byte) (execx.Result, error) {
		switch name {
		case cmdRead:
			return execx.Result{Stdout: []byte("file-body")}, nil
		case cmdWrite, cmdCreate, cmdMkdir:
			return execx.Result{}, nil
		default:
			return execx.Result{}, nil
		}
	}}
	client := New(runner, t.TempDir())

	data, err := client.Read(context.Background(), "content://f")
	if err != nil || string(data) != "file-body" {
		t.Fatalf("Read = %q, %v", data, err)
	}
	if err := client.Write(context.Background(), "content://f", []byte("new")); err != nil {
		t.Fatalf("Write 失败：%v", err)
	}
	writeCall, _ := runner.find(cmdWrite)
	if string(writeCall.stdin) != "new" || len(writeCall.args) != 1 || writeCall.args[0] != "content://f" {
		t.Errorf("Write 调用 = %+v", writeCall)
	}

	if err := client.Create(context.Background(), "content://dir", "a.txt"); err != nil {
		t.Fatalf("Create 失败：%v", err)
	}
	createCall, _ := runner.find(cmdCreate)
	if strings.Join(createCall.args, "|") != "content://dir|a.txt" {
		t.Errorf("Create 参数 = %v", createCall.args)
	}

	if err := client.Mkdir(context.Background(), "content://dir", "sub"); err != nil {
		t.Fatalf("Mkdir 失败：%v", err)
	}
	mkdirCall, _ := runner.find(cmdMkdir)
	if strings.Join(mkdirCall.args, "|") != "content://dir|sub" {
		t.Errorf("Mkdir 参数 = %v", mkdirCall.args)
	}
}

func TestStatParsesObject(t *testing.T) {
	runner := &fakeRunner{run: func(context.Context, string, []string, []byte) (execx.Result, error) {
		return execx.Result{Stdout: []byte(`{"name":"x","type":"vnd.android.document/directory","uri":"u","last_modified":1000}`)}, nil
	}}
	client := New(runner, t.TempDir())
	entry, err := client.Stat(context.Background(), "u")
	if err != nil {
		t.Fatalf("Stat 失败：%v", err)
	}
	if !entry.IsDir || entry.Size != -1 {
		t.Errorf("entry = %+v", entry)
	}
}

// TestAddUsesDirsName 覆盖新增目录优先用 termux-saf-dirs 返回的名字，并写入本地列表。
func TestAddUsesDirsName(t *testing.T) {
	home := t.TempDir()
	fixedNow := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	runner := &fakeRunner{run: func(ctx context.Context, name string, args []string, stdin []byte) (execx.Result, error) {
		switch name {
		case cmdManagedir:
			return execx.Result{Stdout: []byte("content://tree/downloads\n")}, nil
		case cmdDirs:
			return execx.Result{Stdout: []byte(`[{"name":"下载","type":"vnd.android.document/directory","uri":"content://tree/downloads"}]`)}, nil
		default:
			return execx.Result{}, nil
		}
	}}
	client := New(runner, home)
	client.Now = func() time.Time { return fixedNow }

	entry, err := client.Add(context.Background())
	if err != nil {
		t.Fatalf("Add 失败：%v", err)
	}
	if entry.Name != "下载" || entry.URI != "content://tree/downloads" {
		t.Errorf("entry = %+v", entry)
	}
	if !entry.AddedAt.Equal(fixedNow) {
		t.Errorf("AddedAt = %v", entry.AddedAt)
	}
	stored := client.StorePath()
	if want := filepath.Join(home, ".config", "trux-toolbox", "plugins", "filemanager-ext", "storage.json"); stored != want {
		t.Errorf("StorePath = %q，期望 %q", stored, want)
	}
	data, err := os.ReadFile(stored)
	if err != nil {
		t.Fatalf("storage.json 未写入：%v", err)
	}
	if !strings.Contains(string(data), "content://tree/downloads") {
		t.Errorf("storage.json = %s", data)
	}
}

func TestStoredDirsRoundTrip(t *testing.T) {
	home := t.TempDir()
	client := New(&fakeRunner{}, home)
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)

	first := StoredDir{Name: "A", URI: "content://a", AddedAt: now}
	if err := client.AddStored(first); err != nil {
		t.Fatalf("AddStored 失败：%v", err)
	}
	if err := client.AddStored(StoredDir{Name: "B", URI: "content://b", AddedAt: now}); err != nil {
		t.Fatalf("AddStored 失败：%v", err)
	}
	// 同 URI 再添加应替换而不是重复。
	if err := client.AddStored(StoredDir{Name: "A2", URI: "content://a", AddedAt: now}); err != nil {
		t.Fatalf("AddStored 失败：%v", err)
	}

	stored, err := client.LoadStored()
	if err != nil {
		t.Fatalf("LoadStored 失败：%v", err)
	}
	if len(stored) != 2 {
		t.Fatalf("stored = %+v，期望 2 项", stored)
	}
	if stored[0].Name != "A2" {
		t.Errorf("同 URI 应替换：%+v", stored[0])
	}

	if err := client.RemoveStored("content://b"); err != nil {
		t.Fatalf("RemoveStored 失败：%v", err)
	}
	stored, err = client.LoadStored()
	if err != nil || len(stored) != 1 || stored[0].URI != "content://a" {
		t.Errorf("移除后 stored = %+v, err = %v", stored, err)
	}
}

func TestLoadStoredMissingFile(t *testing.T) {
	client := New(&fakeRunner{}, t.TempDir())
	stored, err := client.LoadStored()
	if err != nil {
		t.Fatalf("文件不存在不应报错（PK：干净安装）：%v", err)
	}
	if len(stored) != 0 {
		t.Errorf("stored = %+v", stored)
	}
}

func TestCommandFailureMessage(t *testing.T) {
	runner := &fakeRunner{run: func(context.Context, string, []string, []byte) (execx.Result, error) {
		return execx.Result{ExitCode: 5}, nil
	}}
	client := New(runner, t.TempDir())
	if _, err := client.Dirs(context.Background()); err == nil || !strings.Contains(err.Error(), "退出码 5") {
		t.Fatalf("Dirs 非零退出错误 = %v", err)
	}
}

// TestAddLabelDedupe 覆盖 label 重名自动加后缀（P-EXT-04 §2.2）。
func TestAddLabelDedupe(t *testing.T) {
	home := t.TempDir()
	next := 0
	runner := &fakeRunner{run: func(ctx context.Context, name string, args []string, stdin []byte) (execx.Result, error) {
		switch name {
		case cmdManagedir:
			next++
			return execx.Result{Stdout: []byte("content://root/download" + string(rune('0'+next)))}, nil
		case cmdDirs:
			// 让 displayName 始终返回 Download
			uri := "content://root/download" + string(rune('0'+next))
			return execx.Result{Stdout: []byte(`[{"name":"Download","type":"vnd.android.document/directory","uri":"` + uri + `"}]`)}, nil
		}
		return execx.Result{}, nil
	}}
	client := New(runner, home)

	first, err := client.Add(context.Background())
	if err != nil {
		t.Fatalf("第一次 Add 失败：%v", err)
	}
	if first.Name != "Download" {
		t.Errorf("first.Name = %q", first.Name)
	}
	second, err := client.Add(context.Background())
	if err != nil {
		t.Fatalf("第二次 Add 失败：%v", err)
	}
	if second.Name != "Download (2)" {
		t.Errorf("重名应加后缀，得到 %q", second.Name)
	}
	stored, err := client.LoadStored()
	if err != nil || len(stored) != 2 {
		t.Fatalf("stored = %+v, err = %v", stored, err)
	}
	if stored[0].Name != "Download" || stored[1].Name != "Download (2)" {
		t.Errorf("持久化 label = %+v", stored)
	}
}

// storeDir 返回插件私有配置目录（FIX-05）。
func storeDir(home string) string {
	return filepath.Join(home, ".config", "trux-toolbox", "plugins", "filemanager-ext")
}

func writeRawStorage(t *testing.T, home, content string) {
	t.Helper()
	dir := storeDir(home)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("创建配置目录失败：%v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "storage.json"), []byte(content), 0o644); err != nil {
		t.Fatalf("写 storage.json 失败：%v", err)
	}
}

func readRawStorage(t *testing.T, home string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(storeDir(home), "storage.json"))
	if err != nil {
		t.Fatalf("读 storage.json 失败：%v", err)
	}
	return string(data)
}

// writeLegacyStorage 写 0.3.2 及更早的旧路径文件（FIX-05 迁移源）。
func writeLegacyStorage(t *testing.T, home, content string) {
	t.Helper()
	dir := filepath.Join(home, ".config", "trux-toolbox")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("创建旧配置目录失败：%v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "storage.json"), []byte(content), 0o644); err != nil {
		t.Fatalf("写旧 storage.json 失败：%v", err)
	}
}

// TestLoadMigratesLegacyStore 覆盖 FIX-05：旧路径自动迁移到插件私有目录。
func TestLoadMigratesLegacyStore(t *testing.T) {
	home := t.TempDir()
	legacy := `{"directories":[{"name":"Download","uri":"content://tree/dl","added_at":"2026-12-05T00:00:00Z"}]}`
	writeLegacyStorage(t, home, legacy)

	client := New(&fakeRunner{}, home)
	dirs, err := client.LoadStored()
	if err != nil {
		t.Fatalf("LoadStored 失败：%v", err)
	}
	if len(dirs) != 1 || dirs[0].Name != "Download" {
		t.Fatalf("迁移后内容 = %+v", dirs)
	}
	if data := readRawStorage(t, home); !strings.Contains(data, "content://tree/dl") {
		t.Errorf("新路径内容 = %s", data)
	}
	if _, err := os.Stat(filepath.Join(home, ".config", "trux-toolbox", "storage.json")); !os.IsNotExist(err) {
		t.Errorf("旧文件应已删除，err = %v", err)
	}
}

// TestLoadKeepsNewStoreWhenBothExist 覆盖 FIX-05：新旧同时存在时以新为准，不覆盖。
func TestLoadKeepsNewStoreWhenBothExist(t *testing.T) {
	home := t.TempDir()
	writeLegacyStorage(t, home, `{"directories":[{"name":"Legacy","uri":"content://legacy","added_at":"2026-12-05T00:00:00Z"}]}`)
	writeRawStorage(t, home, `{"directories":[{"name":"New","uri":"content://new","added_at":"2026-12-05T00:00:00Z"}]}`)

	client := New(&fakeRunner{}, home)
	dirs, err := client.LoadStored()
	if err != nil {
		t.Fatalf("LoadStored 失败：%v", err)
	}
	if len(dirs) != 1 || dirs[0].Name != "New" {
		t.Fatalf("应使用新路径内容，得到 %+v", dirs)
	}
}

// TestLoadNormalizesOldSlashLabel 覆盖真实旧配置 name="/" → 存储根、持久化、并可用 saf:/存储根 解析。
func TestLoadNormalizesOldSlashLabel(t *testing.T) {
	home := t.TempDir()
	writeRawStorage(t, home, `{"directories":[{"name":"/","uri":"content://root/","added_at":"2026-12-05T00:00:00Z"}]}`)

	runner := &fakeRunner{run: func(ctx context.Context, name string, args []string, stdin []byte) (execx.Result, error) {
		if name == cmdLS {
			return execx.Result{Stdout: []byte(`[{"name":"a.txt","type":"text/plain","uri":"content://root/a.txt","length":1}]`)}, nil
		}
		return execx.Result{}, nil
	}}
	client := New(runner, home)

	stored, err := client.LoadStored()
	if err != nil {
		t.Fatalf("LoadStored 失败：%v", err)
	}
	if len(stored) != 1 || stored[0].Name != fallbackLabel {
		t.Fatalf("stored = %+v，期望 name=%q", stored, fallbackLabel)
	}
	if stored[0].URI != "content://root/" {
		t.Errorf("URI 不应被改：%q", stored[0].URI)
	}
	if raw := readRawStorage(t, home); !strings.Contains(raw, `"name": "存储根"`) {
		t.Errorf("应持久化归一化后的 name：%s", raw)
	}

	roots, err := client.RootsList()
	if err != nil || len(roots) != 1 || roots[0].Label != fallbackLabel {
		t.Fatalf("roots = %+v, err = %v", roots, err)
	}

	path, err := safpath.Parse("saf:/" + fallbackLabel)
	if err != nil {
		t.Fatal(err)
	}
	entries, err := client.ListPath(context.Background(), path)
	if err != nil {
		t.Fatalf("saf:/%s 解析失败：%v", fallbackLabel, err)
	}
	if len(entries) != 1 || entries[0].Name != "a.txt" {
		t.Errorf("entries = %+v", entries)
	}
}

// TestLoadNormalizesDuplicatesAndPersists 覆盖多个非法 label 的重名后缀与稳定性。
func TestLoadNormalizesDuplicatesAndPersists(t *testing.T) {
	home := t.TempDir()
	writeRawStorage(t, home, `{"directories":[
		{"name":"/","uri":"content://a","added_at":"2026-12-05T00:00:00Z"},
		{"name":"//","uri":"content://b","added_at":"2026-12-05T00:00:01Z"},
		{"name":"","uri":"content://c","added_at":"2026-12-05T00:00:02Z"},
		{"name":"   ","uri":"content://d","added_at":"2026-12-05T00:00:03Z"},
		{"name":"a/b","uri":"content://e","added_at":"2026-12-05T00:00:04Z"}
	]}`)
	client := New(&fakeRunner{}, home)

	stored, err := client.LoadStored()
	if err != nil {
		t.Fatalf("LoadStored 失败：%v", err)
	}
	want := []string{"存储根", "存储根 (2)", "存储根 (3)", "存储根 (4)", "存储根 (5)"}
	if len(stored) != len(want) {
		t.Fatalf("stored = %+v", stored)
	}
	for i, name := range want {
		if stored[i].Name != name {
			t.Errorf("stored[%d].Name = %q，期望 %q", i, stored[i].Name, name)
		}
	}
	if stored[4].URI != "content://e" || stored[4].AddedAt.IsZero() {
		t.Errorf("URI/added_at 应保留：%+v", stored[4])
	}

	firstPersisted := readRawStorage(t, home)
	again, err := client.LoadStored()
	if err != nil {
		t.Fatalf("二次 LoadStored 失败：%v", err)
	}
	for i, name := range want {
		if again[i].Name != name {
			t.Errorf("二次加载 stored[%d].Name = %q", i, again[i].Name)
		}
	}
	if secondPersisted := readRawStorage(t, home); secondPersisted != firstPersisted {
		t.Errorf("二次加载不应再改写文件：\nfirst=%s\nsecond=%s", firstPersisted, secondPersisted)
	}
}

// TestAddSlashDisplayName 覆盖添加目录时 termux-saf-managedir 返回 name="/" → 存储根 (2)。
func TestAddSlashDisplayName(t *testing.T) {
	home := t.TempDir()
	currentURI := ""
	runner := &fakeRunner{run: func(ctx context.Context, name string, args []string, stdin []byte) (execx.Result, error) {
		switch name {
		case cmdManagedir:
			if currentURI == "" {
				currentURI = "content://root"
			} else {
				currentURI = "content://root2"
			}
			return execx.Result{Stdout: []byte(currentURI + "\n")}, nil
		case cmdDirs:
			return execx.Result{Stdout: []byte(`[{"name":"/","type":"vnd.android.document/directory","uri":"` + currentURI + `"}]`)}, nil
		}
		return execx.Result{}, nil
	}}
	client := New(runner, home)

	first, err := client.Add(context.Background())
	if err != nil || first.Name != fallbackLabel {
		t.Fatalf("first add = %+v, err = %v", first, err)
	}
	second, err := client.Add(context.Background())
	if err != nil || second.Name != fallbackLabel+" (2)" {
		t.Fatalf("second add = %+v, err = %v", second, err)
	}
	stored, err := client.LoadStored()
	if err != nil || len(stored) != 2 || stored[0].Name != fallbackLabel || stored[1].Name != fallbackLabel+" (2)" {
		t.Fatalf("stored = %+v, err = %v", stored, err)
	}
}

// TestNormalizeSafeLabel 覆盖 safeLabel 的边界输入。
func TestNormalizeSafeLabel(t *testing.T) {
	cases := map[string]string{
		"":         fallbackLabel,
		"   ":      fallbackLabel,
		"/":        fallbackLabel,
		"//":       fallbackLabel,
		"a/b":      fallbackLabel,
		"a\\b":     fallbackLabel,
		"Download": "Download",
		"存储根":      "存储根",
	}
	for input, want := range cases {
		if got := safeLabel(input); got != want {
			t.Errorf("safeLabel(%q) = %q，期望 %q", input, got, want)
		}
	}
}
