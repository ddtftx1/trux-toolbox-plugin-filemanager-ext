// Package saf 封装 Termux 的 termux-saf-* 命令（Android SAF 本地存储）。
//
// 本机实测（termux-api 0.60.1 / Termux:API 0.53.0）SAF 是一组**独立命令**，
// 不存在 `termux-saf-managedir <子命令>` 接口：
//   - termux-saf-dirs                    无参，stdout JSON 数组
//   - termux-saf-ls <uri>                stdout JSON 数组
//   - termux-saf-stat <uri>              stdout JSON 对象
//   - termux-saf-read <uri>              stdout 文件内容
//   - termux-saf-write <uri>             stdin 写入（覆盖已存在文件，本机脚本无文件参数）
//   - termux-saf-create <parent> <name>  stdout 新文件 URI
//   - termux-saf-mkdir <parent> <name>   stdout 新目录 URI
//   - termux-saf-rm <uri>                exit 0/1/2
//   - termux-saf-managedir               无参：弹系统选择器（仅 UI「添加目录」使用，服务路径禁止调用）
//
// 严格禁止用 `help` 子命令探测（本机脚本会报 too many argument count / Illegal number）。
//
// 关键约束：
//   - termux-api 每次调用都会往 stderr 打无害噪声，判定成败只看 stdout + exit code；
//   - managedir（弹系统选择器）必须前台调用、超时 180s；其它操作 20s；
//   - 目录条目没有 length 字段 → Size = -1（不是 0）。
//
// 所有命令通过 execx.Runner 注入，测试用 fake，不依赖真实 termux-api。
package saf

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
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
	//
	// 路径归属（FIX-05）：插件私有数据一律放 plugins/<包名>/ 子目录，
	// 不占用 ~/.config/trux-toolbox/ 的根命名空间（那里只属于主包的
	// config.json / packs.json）。附加包功能数据混在主包配置目录根下，
	// 语义上违背 V-04「功能归附加包」。
	storageRelPath = ".config/trux-toolbox/plugins/filemanager-ext/storage.json"
	// legacyStorageRelPath 是 0.3.2 及更早版本的路径，加载时一次性迁移（FIX-05）。
	legacyStorageRelPath = ".config/trux-toolbox/storage.json"
	// fallbackLabel 是 SAF 目录名不可用时的安全显示名（v0.3.2）。
	//
	// termux-saf-managedir 选择容器根目录时会返回 name="/"，直接作为 label 会让主包
	// 拼出 saf:// 这种非法路径，因此空/仅空白/含 "/" 的名字统一映射为「存储根」。
	fallbackLabel = "存储根"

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

// ErrRemoveFailed 表示删除失败（旧 API 的退出码 1/2）。
var ErrRemoveFailed = errors.New("删除失败")

// ErrNeedsReauth 表示 SAF URI 失效/未授权，需要用户重新添加目录授权。
var ErrNeedsReauth = errors.New("SAF 目录需重新授权")

// 服务层错误哨兵（saf-* 无交互调用用）。
var (
	// ErrUnknownRoot 表示本地列表里没有这个根目录 label。
	ErrUnknownRoot = errors.New("本地存储目录不存在")
	// ErrPathNotFound 表示 SAF 目录内找不到该路径。
	ErrPathNotFound = errors.New("路径不存在")
	// ErrNotDirectory 表示目标不是目录。
	ErrNotDirectory = errors.New("不是目录")
	// ErrIsDirectory 表示目标意外是目录。
	ErrIsDirectory = errors.New("目标是目录")
	// ErrAlreadyExists 表示新建目标已存在。
	ErrAlreadyExists = errors.New("目标已存在")
)

// Entry 是 SAF 目录项（name/type/uri/last_modified/length）。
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

// Root 是 saf-roots 返回给主包的根目录（URI 只在插件内部使用）。
type Root struct {
	Label string `json:"label"`
	URI   string `json:"uri"`
}

// storageFile 是 storage.json 的结构（路径见 storageRelPath）。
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

// New 创建 SAF 客户端（本机实测的独立 termux-saf-* 命令接口）。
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

// backend 返回底层命令实现（独立 termux-saf-* 命令，本机实测的唯一接口）。
func (c *Client) backend() commandBackend {
	return legacyBackend{client: c}
}

// commandBackend 抽象两代 termux-api 的底层命令。
type commandBackend interface {
	Roots(ctx context.Context) ([]Entry, error)
	List(ctx context.Context, uri string) ([]Entry, error)
	Stat(ctx context.Context, uri string) (Entry, error)
	ReadTo(ctx context.Context, uri string, dst io.Writer) error
	WriteFrom(ctx context.Context, uri string, src io.Reader) error
	Create(ctx context.Context, parentURI, name string) (string, error)
	Mkdir(ctx context.Context, parentURI, name string) (string, error)
	Remove(ctx context.Context, uri string) (int, error)
}

// CommandError 是 SAF 底层命令执行失败（退出码 + stderr 尾部）。
type CommandError struct {
	Command  string
	ExitCode int
	Stderr   string
}

// Error 实现 error。
func (e *CommandError) Error() string {
	if e.Stderr == "" {
		return fmt.Sprintf("%s 执行失败（退出码 %d）", e.Command, e.ExitCode)
	}
	return fmt.Sprintf("%s 执行失败（退出码 %d）：%s", e.Command, e.ExitCode, e.Stderr)
}

// legacyBackend 使用独立 termux-saf-* 命令（本机实测）。
type legacyBackend struct{ client *Client }

func (b legacyBackend) Roots(ctx context.Context) ([]Entry, error) {
	result, err := b.client.runCommand(ctx, defaultTimeout, cmdDirs, nil)
	if err != nil {
		return nil, err
	}
	if result.ExitCode != 0 {
		return nil, commandFailure(cmdDirs, result)
	}
	return parseEntries(cmdDirs, result.Stdout)
}

func (b legacyBackend) List(ctx context.Context, uri string) ([]Entry, error) {
	result, err := b.client.runCommand(ctx, defaultTimeout, cmdLS, []string{uri})
	if err != nil {
		return nil, err
	}
	if result.ExitCode != 0 {
		return nil, commandFailure(cmdLS, result)
	}
	return parseEntries(cmdLS, result.Stdout)
}

func (b legacyBackend) Stat(ctx context.Context, uri string) (Entry, error) {
	result, err := b.client.runCommand(ctx, defaultTimeout, cmdStat, []string{uri})
	if err != nil {
		return Entry{}, err
	}
	if result.ExitCode != 0 {
		return Entry{}, commandFailure(cmdStat, result)
	}
	return parseEntryObject(cmdStat, result.Stdout)
}

func (b legacyBackend) ReadTo(ctx context.Context, uri string, dst io.Writer) error {
	result, err := b.client.runStream(ctx, defaultTimeout, cmdRead, []string{uri}, nil, dst)
	if err != nil {
		return err
	}
	if result.ExitCode != 0 {
		return commandFailure(cmdRead, result)
	}
	return nil
}

func (b legacyBackend) WriteFrom(ctx context.Context, uri string, src io.Reader) error {
	result, err := b.client.runStream(ctx, defaultTimeout, cmdWrite, []string{uri}, src, nil)
	if err != nil {
		return err
	}
	if result.ExitCode != 0 {
		return commandFailure(cmdWrite, result)
	}
	return nil
}

func (b legacyBackend) Create(ctx context.Context, parentURI, name string) (string, error) {
	result, err := b.client.runCommand(ctx, defaultTimeout, cmdCreate, []string{parentURI, name})
	if err != nil {
		return "", err
	}
	if result.ExitCode != 0 {
		return "", commandFailure(cmdCreate, result)
	}
	return strings.TrimSpace(string(result.Stdout)), nil
}

func (b legacyBackend) Mkdir(ctx context.Context, parentURI, name string) (string, error) {
	result, err := b.client.runCommand(ctx, defaultTimeout, cmdMkdir, []string{parentURI, name})
	if err != nil {
		return "", err
	}
	if result.ExitCode != 0 {
		return "", commandFailure(cmdMkdir, result)
	}
	return strings.TrimSpace(string(result.Stdout)), nil
}

func (b legacyBackend) Remove(ctx context.Context, uri string) (int, error) {
	result, err := b.client.runCommand(ctx, defaultTimeout, cmdRemove, []string{uri})
	if err != nil {
		return -1, err
	}
	return result.ExitCode, nil
}

// runCommand 在指定超时内执行命令（stdout/stderr 捕获）。
func (c *Client) runCommand(ctx context.Context, timeout time.Duration, name string, args []string) (execx.Result, error) {
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	result, err := c.Runner.Run(runCtx, name, args, nil)
	if err != nil {
		return result, commandTransportError(ctx, name, timeout, err)
	}
	return result, nil
}

// runStream 在指定超时内流式执行命令（大文件 read/write 不驻留内存）。
func (c *Client) runStream(ctx context.Context, timeout time.Duration, name string, args []string, stdin io.Reader, stdout io.Writer) (execx.Result, error) {
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	result, err := execx.RunTo(runCtx, c.Runner, name, args, stdin, stdout)
	if err != nil {
		return result, commandTransportError(ctx, name, timeout, err)
	}
	return result, nil
}

// commandTransportError 把 ctx 超时/启动失败转成中文错误。
func commandTransportError(parent context.Context, name string, timeout time.Duration, err error) error {
	if errors.Is(err, context.DeadlineExceeded) || (parent.Err() == nil && errors.Is(err, context.DeadlineExceeded)) {
		return fmt.Errorf("%s 超时（%s）", name, timeout)
	}
	if errors.Is(parent.Err(), context.DeadlineExceeded) {
		return fmt.Errorf("%s 超时（%s）", name, timeout)
	}
	return fmt.Errorf("执行 %s 失败：%w", name, err)
}

// commandFailure 把非零退出码转成 CommandError。
func commandFailure(command string, result execx.Result) error {
	return &CommandError{
		Command:  command,
		ExitCode: result.ExitCode,
		Stderr:   execx.StderrTail(result.Stderr, 3),
	}
}

// Add 弹出系统目录选择器并保存到本地列表；用户取消返回 ErrCanceled。
//
// 注意：这是唯一调用 `termux-saf-managedir`（无参，会弹系统选择器）的地方，只允许
// 来自交互式「添加目录」，saf-* 无交互服务路径禁止调用；测试必须注入 fake。
// label 重名时自动加后缀（Download (2)）并持久化。
func (c *Client) Add(ctx context.Context) (StoredDir, error) {
	result, err := c.runCommand(ctx, managedirTimeout, cmdManagedir, nil)
	if err != nil {
		return StoredDir{}, err
	}
	if result.ExitCode != 0 {
		return StoredDir{}, commandFailure(cmdManagedir, result)
	}
	uri := strings.TrimSpace(string(result.Stdout))
	if uri == "" {
		return StoredDir{}, ErrCanceled
	}
	name := c.displayName(ctx, uri)
	label, err := c.uniqueLabel(name)
	if err != nil {
		return StoredDir{}, err
	}
	entry := StoredDir{Name: label, URI: uri, AddedAt: c.now()}
	if err := c.AddStored(entry); err != nil {
		return StoredDir{}, err
	}
	return entry, nil
}

// Dirs 返回系统已授权的目录列表（UI 的「已授权目录」用）。
func (c *Client) Dirs(ctx context.Context) ([]Entry, error) {
	entries, err := c.backend().Roots(ctx)
	if err != nil {
		return nil, describeBackendError("读取已授权目录失败", err)
	}
	return entries, nil
}

// List 列出目录 uri 的子项。
func (c *Client) List(ctx context.Context, uri string) ([]Entry, error) {
	entries, err := c.backend().List(ctx, uri)
	if err != nil {
		return nil, describeBackendError("列出目录失败", err)
	}
	return entries, nil
}

// Stat 返回单条详情。
func (c *Client) Stat(ctx context.Context, uri string) (Entry, error) {
	entry, err := c.backend().Stat(ctx, uri)
	if err != nil {
		return Entry{}, describeBackendError("读取条目信息失败", err)
	}
	return entry, nil
}

// Read 读取文件内容（旧行式 UI/兼容 API；大文件请用服务层 ReadPath 流式接口）。
func (c *Client) Read(ctx context.Context, uri string) ([]byte, error) {
	var buffer bytes.Buffer
	if err := c.backend().ReadTo(ctx, uri, &buffer); err != nil {
		return nil, describeBackendError("读取文件失败", err)
	}
	return buffer.Bytes(), nil
}

// Write 覆盖写文件内容（旧兼容 API）。
func (c *Client) Write(ctx context.Context, uri string, data []byte) error {
	if err := c.backend().WriteFrom(ctx, uri, bytes.NewReader(data)); err != nil {
		return describeBackendError("写入文件失败", err)
	}
	return nil
}

// Create 在目录 folderURI 下新建文件（旧兼容 API）。
func (c *Client) Create(ctx context.Context, folderURI, name string) error {
	if _, err := c.backend().Create(ctx, folderURI, name); err != nil {
		return describeBackendError("新建文件失败", err)
	}
	return nil
}

// Mkdir 在目录 parentURI 下新建子目录（旧兼容 API）。
func (c *Client) Mkdir(ctx context.Context, parentURI, name string) error {
	if _, err := c.backend().Mkdir(ctx, parentURI, name); err != nil {
		return describeBackendError("新建目录失败", err)
	}
	return nil
}

// Remove 删除 URI（旧兼容 API；服务层 saf-rm 会递归删目录）。
func (c *Client) Remove(ctx context.Context, uri string) error {
	code, err := c.backend().Remove(ctx, uri)
	if err != nil {
		return describeBackendError("删除失败", err)
	}
	switch code {
	case 0:
		return nil
	case 1:
		return fmt.Errorf("%w：目标不存在或无法删除（退出码 1）", ErrRemoveFailed)
	case 2:
		return fmt.Errorf("%w：URI 无效或未授权（退出码 2）", ErrRemoveFailed)
	default:
		return fmt.Errorf("%w：退出码 %d", ErrRemoveFailed, code)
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

// migrateLegacyStore 把 0.3.2 及更早的 ~/.config/trux-toolbox/storage.json
// 迁移到插件私有路径（FIX-05）。幂等：新文件已存在或旧文件不存在时不动。
//
// 迁移失败时静默放弃，不阻断加载（旧文件仍在，下次还能再试）；
// 迁移成功后删除旧文件，避免主包配置目录残留插件数据。
func (c *Client) migrateLegacyStore() {
	home := c.HomeDir
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	oldPath := filepath.Join(home, legacyStorageRelPath)
	newPath := filepath.Join(home, storageRelPath)
	if _, err := os.Stat(newPath); err == nil {
		return
	}
	data, err := os.ReadFile(oldPath)
	if err != nil {
		return
	}
	if err := os.MkdirAll(filepath.Dir(newPath), 0o700); err != nil {
		return
	}
	if err := os.WriteFile(newPath, data, 0o600); err != nil {
		return
	}
	_ = os.Remove(oldPath)
}

// LoadStored 读取本地列表；文件不存在返回空且不报错。
//
// v0.3.2：加载时归一化 label（空、仅空白、"//"、含 "/" → "存储根"，重名加 (2)），
// 并把归一化结果持久化，保证 saf-roots 输出的 label 与 saf:/<label> 解析一致。
func (c *Client) LoadStored() ([]StoredDir, error) {
	c.migrateLegacyStore()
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
		return nil, fmt.Errorf("本地存储列表 JSON 损坏（可删除 %s 重建）：%w", c.StorePath(), err)
	}
	dirs, changed := normalizeStoredDirs(file.Directories)
	if changed {
		if err := c.saveStored(dirs); err != nil {
			return nil, fmt.Errorf("持久化归一化后的本地存储列表失败：%w", err)
		}
	}
	return dirs, nil
}

// normalizeStoredDirs 把历史/异常 label 归一化为可安全拼进 saf:/<label> 的显示名。
//
// 规则（task-59）：
//   - 空、仅空白、"/"、"//"、含 "/"（以及防御性的 "\\"）→ fallbackLabel；
//   - 归一化后重名按顺序追加 " (2)"、" (3)"…；
//   - 返回是否发生了变化，调用方据此持久化（保留 URI/added_at）。
func normalizeStoredDirs(dirs []StoredDir) ([]StoredDir, bool) {
	if len(dirs) == 0 {
		return dirs, false
	}
	normalized := make([]StoredDir, len(dirs))
	copy(normalized, dirs)
	used := make(map[string]struct{}, len(normalized))
	changed := false
	for i := range normalized {
		base := safeLabel(normalized[i].Name)
		label := base
		if _, exists := used[label]; exists {
			for suffix := 2; suffix <= 999; suffix++ {
				candidate := fmt.Sprintf("%s (%d)", base, suffix)
				if _, exists := used[candidate]; !exists {
					label = candidate
					break
				}
			}
		}
		used[label] = struct{}{}
		if label != normalized[i].Name {
			normalized[i].Name = label
			changed = true
		}
	}
	return normalized, changed
}

// safeLabel 返回可安全作为 saf:/<label> 段使用的显示名；不可用时回退「存储根」。
func safeLabel(name string) string {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" || strings.Contains(trimmed, "/") || strings.Contains(trimmed, "\\") {
		return fallbackLabel
	}
	return trimmed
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

// uniqueLabel 生成不冲突的安全显示名：不可用名字回退「存储根」，重名追加 " (2)"…
func (c *Client) uniqueLabel(base string) (string, error) {
	base = safeLabel(base)
	stored, err := c.LoadStored()
	if err != nil {
		return "", err
	}
	used := make(map[string]struct{}, len(stored))
	for _, dir := range stored {
		used[dir.Name] = struct{}{}
	}
	if _, exists := used[base]; !exists {
		return base, nil
	}
	for suffix := 2; suffix <= 999; suffix++ {
		candidate := fmt.Sprintf("%s (%d)", base, suffix)
		if _, exists := used[candidate]; !exists {
			return candidate, nil
		}
	}
	return "", fmt.Errorf("同名目录过多，无法生成唯一显示名：%s", base)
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
	return fallbackLabel
}

// now 返回当前时间（可注入）。
func (c *Client) now() time.Time {
	if c.Now != nil {
		return c.Now()
	}
	return time.Now()
}

// describeBackendError 给旧 API 错误加一行中文前缀；需要重新授权的错误保留哨兵。
func describeBackendError(prefix string, err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, ErrNeedsReauth) {
		return err
	}
	return fmt.Errorf("%s：%w", prefix, err)
}

// parseEntries 解析 termux-saf-dirs/ls 的 JSON 数组输出；空输出视为空列表。
func parseEntries(command string, stdout []byte) ([]Entry, error) {
	trimmed := strings.TrimSpace(string(stdout))
	if trimmed == "" {
		return nil, nil
	}
	var raws []rawEntry
	if err := json.Unmarshal([]byte(trimmed), &raws); err != nil {
		return nil, fmt.Errorf("%w：%s 输出不是合法 JSON：%v", ErrNeedsReauth, command, err)
	}
	entries := make([]Entry, 0, len(raws))
	for _, raw := range raws {
		entries = append(entries, raw.toEntry())
	}
	return entries, nil
}

// parseEntryObject 解析 termux-saf-stat 的单个 JSON 对象。
func parseEntryObject(command string, stdout []byte) (Entry, error) {
	trimmed := strings.TrimSpace(string(stdout))
	if trimmed == "" {
		return Entry{}, fmt.Errorf("%w：%s 没有输出", ErrNeedsReauth, command)
	}
	var raw rawEntry
	if err := json.Unmarshal([]byte(trimmed), &raw); err != nil {
		return Entry{}, fmt.Errorf("%w：%s 输出不是合法 JSON：%v", ErrNeedsReauth, command, err)
	}
	return raw.toEntry(), nil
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
