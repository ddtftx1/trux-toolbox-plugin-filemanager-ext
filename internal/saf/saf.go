// Package saf 封装 Termux 的 termux-saf-* 命令（Android SAF 本地存储，CHG-EXT-002/M7）。
//
// 关键实测约束：
//   - termux-api 每次调用都会往 stderr 打一条无害噪声（Unsupported argument type ...），
//     所以判定成败只看 stdout + exit code，stderr 一律忽略；
//   - termux-saf-managedir 会弹系统选择器，必须前台调用，超时 180s；其它操作 20s；
//   - 目录条目没有 length 字段 → Size = -1（不是 0）。
//
// 所有命令通过 execx.Runner 注入，测试使用 fake，不依赖真实 termux-api。
package saf

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/ddtftx1/trux-toolbox-plugin-filemanager-ext/internal/execx"
)

const (
	// managedirTimeout 是弹系统目录选择器的超时（必须够长，用户要操作 UI）。
	managedirTimeout = 180 * time.Second
	// defaultTimeout 是普通 SAF 操作的超时。
	defaultTimeout = 20 * time.Second
	// storageRelPath 是本地列表相对 $HOME 的路径（PK-09：用户配置不写 $PREFIX）。
	storageRelPath = ".config/trux-toolbox/storage.json"

	cmdManagedir = "termux-saf-managedir"
	cmdDirs      = "termux-saf-dirs"
	cmdLS        = "termux-saf-ls"
	cmdStat      = "termux-saf-stat"
	cmdRead      = "termux-saf-read"
	cmdWrite     = "termux-saf-write"
	cmdCreate    = "termux-saf-create"
	cmdMkdir     = "termux-saf-mkdir"
	cmdRemove    = "termux-saf-rm"
)

// ErrCanceled 表示用户在系统选择器里取消了（managedir 输出空 URI）。
var ErrCanceled = errors.New("已取消")

// ErrRemoveFailed 表示删除失败（退出码 1/2 的提示文案不同）。
var ErrRemoveFailed = errors.New("删除失败")

// Entry 是 SAF 目录项（CHG-EXT-002：字段 name/type/uri/last_modified/length）。
type Entry struct {
	Name    string
	URI     string
	IsDir   bool
	Size    int64 // 仅文件；目录为 -1
	ModTime time.Time
}

// StoredDir 是本地列表里保存的一项（显示名 + URI + 添加时间）。
type StoredDir struct {
	Name    string    `json:"name"`
	URI     string    `json:"uri"`
	AddedAt time.Time `json:"added_at"`
}

// storageFile 是 ~/.config/trux-toolbox/storage.json 的结构。
type storageFile struct {
	Directories []StoredDir `json:"directories"`
}

// rawEntry 是 termux-saf-dirs/ls/stat 的原始 JSON 条目。
type rawEntry struct {
	Name         string `json:"name"`
	Type         string `json:"type"`
	URI          string `json:"uri"`
	LastModified int64  `json:"last_modified"`
	Length       *int64 `json:"length"`
}

// Client 是 SAF 客户端；命令与 HOME 均可注入。
type Client struct {
	Runner  execx.Runner
	HomeDir string
	// Now 可注入时钟（测试添加时间）。
	Now func() time.Time
}

// New 创建 SAF 客户端。
func New(runner execx.Runner, homeDir string) *Client {
	return &Client{Runner: runner, HomeDir: homeDir, Now: time.Now}
}

// Available 报告 termux-api 的 SAF 命令是否可用。
func (c *Client) Available() bool {
	if c == nil || c.Runner == nil {
		return false
	}
	_, err := c.Runner.LookPath(cmdLS)
	return err == nil
}

// Add 弹出系统目录选择器并保存到本地列表；用户取消返回 ErrCanceled。
func (c *Client) Add(ctx context.Context) (StoredDir, error) {
	result, err := c.run(ctx, managedirTimeout, cmdManagedir, nil, nil)
	if err != nil {
		return StoredDir{}, err
	}
	uri := strings.TrimSpace(string(result.Stdout))
	if uri == "" {
		return StoredDir{}, ErrCanceled
	}
	name := c.displayName(ctx, uri)
	entry := StoredDir{Name: name, URI: uri, AddedAt: c.now()}
	if err := c.AddStored(entry); err != nil {
		return StoredDir{}, err
	}
	return entry, nil
}

// Dirs 返回已授权的目录列表。
func (c *Client) Dirs(ctx context.Context) ([]Entry, error) {
	result, err := c.run(ctx, defaultTimeout, cmdDirs, nil, nil)
	if err != nil {
		return nil, err
	}
	return parseEntries(cmdDirs, result.Stdout)
}

// List 列出目录 uri 的子项。
func (c *Client) List(ctx context.Context, uri string) ([]Entry, error) {
	result, err := c.run(ctx, defaultTimeout, cmdLS, []string{uri}, nil)
	if err != nil {
		return nil, err
	}
	return parseEntries(cmdLS, result.Stdout)
}

// Stat 返回单条详情。
func (c *Client) Stat(ctx context.Context, uri string) (Entry, error) {
	result, err := c.run(ctx, defaultTimeout, cmdStat, []string{uri}, nil)
	if err != nil {
		return Entry{}, err
	}
	trimmed := strings.TrimSpace(string(result.Stdout))
	if trimmed == "" {
		return Entry{}, errors.New("termux-saf-stat 没有输出")
	}
	var raw rawEntry
	if err := json.Unmarshal([]byte(trimmed), &raw); err != nil {
		return Entry{}, fmt.Errorf("termux-saf-stat 输出不是合法 JSON：%w", err)
	}
	return raw.toEntry(), nil
}

// Read 读取文件内容。
func (c *Client) Read(ctx context.Context, uri string) ([]byte, error) {
	result, err := c.run(ctx, defaultTimeout, cmdRead, []string{uri}, nil)
	if err != nil {
		return nil, err
	}
	return result.Stdout, nil
}

// Write 覆盖写文件内容（通过 stdin）。
func (c *Client) Write(ctx context.Context, uri string, data []byte) error {
	_, err := c.run(ctx, defaultTimeout, cmdWrite, []string{uri}, data)
	return err
}

// Create 在目录 folderURI 下新建文件。
func (c *Client) Create(ctx context.Context, folderURI, name string) error {
	_, err := c.run(ctx, defaultTimeout, cmdCreate, []string{folderURI, name}, nil)
	return err
}

// Mkdir 在目录 parentURI 下新建子目录。
func (c *Client) Mkdir(ctx context.Context, parentURI, name string) error {
	_, err := c.run(ctx, defaultTimeout, cmdMkdir, []string{parentURI, name}, nil)
	return err
}

// Remove 删除 URI；退出码 1/2 给出不同提示。
func (c *Client) Remove(ctx context.Context, uri string) error {
	result, err := c.runRaw(ctx, defaultTimeout, cmdRemove, []string{uri}, nil)
	if err != nil {
		return err
	}
	switch result.ExitCode {
	case 0:
		return nil
	case 1:
		return fmt.Errorf("%w：目标不存在或无法删除（termux-saf-rm 退出码 1）", ErrRemoveFailed)
	case 2:
		return fmt.Errorf("%w：URI 无效或未授权（termux-saf-rm 退出码 2）", ErrRemoveFailed)
	default:
		return fmt.Errorf("%w：termux-saf-rm 退出码 %d", ErrRemoveFailed, result.ExitCode)
	}
}

// StorePath 返回本地列表文件路径。
func (c *Client) StorePath() string {
	home := c.HomeDir
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	return filepath.Join(home, storageRelPath)
}

// LoadStored 读取本地列表；文件不存在返回空且不报错。
func (c *Client) LoadStored() ([]StoredDir, error) {
	data, err := os.ReadFile(c.StorePath())
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("读取本地存储列表失败：%w", err)
	}
	if strings.TrimSpace(string(data)) == "" {
		return nil, nil
	}
	var file storageFile
	if err := json.Unmarshal(data, &file); err != nil {
		return nil, fmt.Errorf("本地存储列表 JSON 损坏：%w", err)
	}
	return file.Directories, nil
}

// AddStored 添加或更新（按 URI 去重）本地列表项。
func (c *Client) AddStored(entry StoredDir) error {
	dirs, err := c.LoadStored()
	if err != nil {
		return err
	}
	replaced := false
	for i := range dirs {
		if dirs[i].URI == entry.URI {
			dirs[i] = entry
			replaced = true
			break
		}
	}
	if !replaced {
		dirs = append(dirs, entry)
	}
	return c.saveStored(dirs)
}

// RemoveStored 只从本地列表移除，不撤销系统授权（CHG-EXT-002 边界）。
func (c *Client) RemoveStored(uri string) error {
	dirs, err := c.LoadStored()
	if err != nil {
		return err
	}
	kept := dirs[:0]
	for _, dir := range dirs {
		if dir.URI != uri {
			kept = append(kept, dir)
		}
	}
	return c.saveStored(kept)
}

// saveStored 原子写入本地列表（临时文件 + rename）。
func (c *Client) saveStored(dirs []StoredDir) error {
	path := c.StorePath()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("创建配置目录失败：%w", err)
	}
	encoded, err := json.MarshalIndent(storageFile{Directories: dirs}, "", "  ")
	if err != nil {
		return fmt.Errorf("编码本地存储列表失败：%w", err)
	}
	encoded = append(encoded, '\n')

	temp, err := os.CreateTemp(filepath.Dir(path), ".storage-*.tmp")
	if err != nil {
		return fmt.Errorf("创建临时文件失败：%w", err)
	}
	tempName := temp.Name()
	defer func() { _ = os.Remove(tempName) }()
	if _, err := temp.Write(encoded); err != nil {
		_ = temp.Close()
		return fmt.Errorf("写入本地存储列表失败：%w", err)
	}
	if err := temp.Close(); err != nil {
		return fmt.Errorf("写入本地存储列表失败：%w", err)
	}
	if err := os.Rename(tempName, path); err != nil {
		return fmt.Errorf("保存本地存储列表失败：%w", err)
	}
	return nil
}

// run 在指定超时内执行 SAF 命令；非零退出码转成 error；stderr 一律忽略。
func (c *Client) run(ctx context.Context, timeout time.Duration, name string, args []string, stdin []byte) (execx.Result, error) {
	result, err := c.runRaw(ctx, timeout, name, args, stdin)
	if err != nil {
		return result, err
	}
	if result.ExitCode != 0 {
		return result, fmt.Errorf("%s 失败（退出码 %d）", name, result.ExitCode)
	}
	return result, nil
}

// runRaw 与 run 相同，但把非零退出码留给调用方判断（rm 需要区分 1/2）。
func (c *Client) runRaw(ctx context.Context, timeout time.Duration, name string, args []string, stdin []byte) (execx.Result, error) {
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	result, err := c.Runner.Run(runCtx, name, args, stdin)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return result, fmt.Errorf("%s 超时（%s）", name, timeout)
		}
		return result, fmt.Errorf("执行 %s 失败：%w", name, err)
	}
	return result, nil
}

// displayName 为新增目录取显示名：优先查 termux-saf-dirs，取不到再从 URI 推导。
func (c *Client) displayName(ctx context.Context, uri string) string {
	dirs, err := c.Dirs(ctx)
	if err == nil {
		for _, dir := range dirs {
			if dir.URI == uri && dir.Name != "" {
				return dir.Name
			}
		}
	}
	return deriveName(uri)
}

// deriveName 从 SAF URI 推导可读名称（解码 %2F 等）。
func deriveName(uri string) string {
	trimmed := strings.TrimRight(uri, "/")
	for _, marker := range []string{"/document/", "/tree/"} {
		if idx := strings.LastIndex(trimmed, marker); idx >= 0 {
			segment := trimmed[idx+len(marker):]
			if decoded, err := url.PathUnescape(segment); err == nil {
				segment = decoded
			}
			segment = strings.Trim(strings.TrimSpace(segment), "/")
			if segment != "" {
				return filepath.Base(segment)
			}
		}
	}
	segment := trimmed[strings.LastIndex(trimmed, "/")+1:]
	if decoded, err := url.PathUnescape(segment); err == nil && decoded != "" {
		return filepath.Base(decoded)
	}
	return "本地存储"
}

// now 返回当前时间（可注入）。
func (c *Client) now() time.Time {
	if c.Now != nil {
		return c.Now()
	}
	return time.Now()
}

// parseEntries 解析 termux-saf-dirs/ls 的 JSON 数组输出；空输出视为空列表。
func parseEntries(command string, stdout []byte) ([]Entry, error) {
	trimmed := strings.TrimSpace(string(stdout))
	if trimmed == "" {
		return nil, nil
	}
	var raws []rawEntry
	if err := json.Unmarshal([]byte(trimmed), &raws); err != nil {
		return nil, fmt.Errorf("%s 输出不是合法 JSON：%w", command, err)
	}
	entries := make([]Entry, 0, len(raws))
	for _, raw := range raws {
		entries = append(entries, raw.toEntry())
	}
	return entries, nil
}

// toEntry 把原始 JSON 条目规范化为 Entry（目录 Size=-1，last_modified 为毫秒）。
func (r rawEntry) toEntry() Entry {
	entry := Entry{
		Name:  r.Name,
		URI:   r.URI,
		IsDir: strings.Contains(strings.ToLower(r.Type), "directory"),
		Size:  -1,
	}
	if !entry.IsDir {
		if r.Length != nil {
			entry.Size = *r.Length
		} else {
			entry.Size = 0
		}
	}
	if r.LastModified > 0 {
		entry.ModTime = time.UnixMilli(r.LastModified)
	}
	return entry
}
