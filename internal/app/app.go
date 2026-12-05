// Package app 实现 filemanager-ext 的行式菜单交互：扩展解压 / 扩展压缩 / 扩展校验 /
// 本地存储（SAF）。UI 输入输出与外部命令全部注入，便于无 /dev/tty 环境下测试。
package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/ddtftx1/trux-toolbox-plugin-filemanager-ext/internal/archivex"
	"github.com/ddtftx1/trux-toolbox-plugin-filemanager-ext/internal/execx"
	"github.com/ddtftx1/trux-toolbox-plugin-filemanager-ext/internal/hashx"
	"github.com/ddtftx1/trux-toolbox-plugin-filemanager-ext/internal/protocol"
	"github.com/ddtftx1/trux-toolbox-plugin-filemanager-ext/internal/saf"
	"github.com/ddtftx1/trux-toolbox-plugin-filemanager-ext/internal/ui"
)

// Options 是 App 的依赖注入项。
type Options struct {
	// Runner 用于执行外部命令（archivex / saf）。
	Runner execx.Runner
	// HomeDir 用于本地存储列表（~/.config/trux-toolbox/plugins/filemanager-ext/storage.json）。
	HomeDir string
	// Now 可注入时钟。
	Now func() time.Time
	// Context 是主包请求里的 context（可能 nil）。
	Context *protocol.Context
}

// App 是附加包的交互入口。
type App struct {
	session *ui.Session
	runner  execx.Runner
	saf     *saf.Client
	reqCtx  *protocol.Context
}

// New 创建 App。
func New(session *ui.Session, opts Options) *App {
	home := opts.HomeDir
	return &App{
		session: session,
		runner:  opts.Runner,
		saf:     saf.New(opts.Runner, home),
		reqCtx:  opts.Context,
	}
}

// Run 运行入口菜单直到用户退出；返回 nil 表示正常退出。
func (a *App) Run(ctx context.Context) error {
	for {
		choice, err := a.session.Menu("文件扩展", []string{
			"扩展解压",
			"扩展压缩",
			"扩展校验（MD5 / SHA-1 / SHA-512）",
			"本地存储（SAF）",
		})
		if err != nil {
			if isEOF(err) {
				return nil
			}
			return err
		}
		switch choice {
		case 0:
			return nil
		case 1:
			a.extractScreen(ctx)
		case 2:
			a.compressScreen(ctx)
		case 3:
			a.hashScreen(ctx)
		case 4:
			a.safScreen(ctx)
		}
	}
}

// RunStorage 只进入「本地存储（SAF）」界面（融合模式 --op storage 用），
// 不显示本包入口菜单。
func (a *App) RunStorage(ctx context.Context) error {
	a.safScreen(ctx)
	return nil
}

// extractScreen 是「扩展解压」界面。
func (a *App) extractScreen(ctx context.Context) {
	input, err := a.session.Prompt("要解压的文件路径", a.defaultPath())
	if err != nil {
		return
	}
	if input == "" {
		a.session.Println("未输入路径。")
		a.pause()
		return
	}
	format, err := archivex.Detect(input)
	if err != nil {
		a.printArchiveDetectError(err)
		a.pause()
		return
	}
	a.session.Printf("识别格式：%s\n", format.Name)
	dest, err := a.session.Prompt("解压到目录", filepath.Dir(input))
	if err != nil {
		return
	}
	if dest == "" {
		dest = "."
	}
	if _, err := archivex.Extract(ctx, a.runner, input, dest); err != nil {
		a.session.Printf("解压失败：%v\n", err)
	} else {
		a.session.Printf("已解压到：%s\n", dest)
	}
	a.pause()
}

// compressScreen 是「扩展压缩」界面。
func (a *App) compressScreen(ctx context.Context) {
	input, err := a.session.Prompt("要压缩的文件/目录路径", a.defaultPath())
	if err != nil {
		return
	}
	if input == "" {
		a.session.Println("未输入路径。")
		a.pause()
		return
	}
	output, err := a.session.Prompt("输出文件路径（后缀决定格式）", archivex.DefaultOutput(input))
	if err != nil {
		return
	}
	if output == "" {
		a.session.Println("未输入输出路径。")
		a.pause()
		return
	}
	if _, err := archivex.Compress(ctx, a.runner, input, output); err != nil {
		a.printArchiveDetectError(err)
	} else {
		a.session.Printf("已生成：%s\n", output)
	}
	a.pause()
}

// hashScreen 是「扩展校验」界面。
func (a *App) hashScreen(ctx context.Context) {
	path, err := a.session.Prompt("要校验的文件路径", a.defaultPath())
	if err != nil {
		return
	}
	if path == "" {
		a.session.Println("未输入路径。")
		a.pause()
		return
	}
	expected, err := a.session.Prompt("期望值（可空，按 32/40/128 自动识别算法）", "")
	if err != nil {
		return
	}
	if strings.TrimSpace(expected) == "" {
		results, sumErr := hashx.SumAll(ctx, path)
		if sumErr != nil {
			a.session.Printf("计算失败：%v\n", sumErr)
		} else {
			for _, result := range results {
				a.session.Printf("%s: %s\n", result.Algorithm.Name, result.Actual)
			}
		}
		a.pause()
		return
	}
	result, err := hashx.Verify(ctx, path, expected)
	if err != nil {
		a.session.Printf("校验失败：%v\n", err)
		a.pause()
		return
	}
	a.session.Printf("算法：%s\n", result.Algorithm.Name)
	a.session.Printf("期望值：%s\n", result.Expected)
	a.session.Printf("实际值：%s\n", result.Actual)
	if result.Match {
		a.session.Println("结果：匹配")
	} else {
		a.session.Println("结果：不匹配")
	}
	a.pause()
}

// safScreen 是「本地存储（SAF）」入口。
func (a *App) safScreen(ctx context.Context) {
	if !a.saf.Available() {
		a.session.Println("缺少 termux-api：请执行 pkg install termux-api（并安装 Termux:API app）。")
		a.pause()
		return
	}
	for {
		choice, err := a.session.Menu("本地存储（SAF）", []string{
			"添加目录（系统选择器，超时 180 秒）",
			"已授权目录列表",
			"浏览已添加目录",
			"进入目录（输入 URI）",
			"新建目录",
			"删除条目",
			"移除本地列表（不撤销系统授权）",
			"重命名 / 压缩解压到 SAF（不支持说明）",
		})
		if err != nil || choice == 0 {
			return
		}
		switch choice {
		case 1:
			a.safAdd(ctx)
		case 2:
			a.safDirs(ctx)
		case 3:
			a.safBrowseStored(ctx)
		case 4:
			a.safEnterURI(ctx)
		case 5:
			a.safMkdir(ctx)
		case 6:
			a.safRemove(ctx)
		case 7:
			a.safRemoveStored(ctx)
		case 8:
			a.session.Println("不支持重命名（termux-saf 无 rename 命令）、不支持压缩/解压到 SAF（需 open(2)，请先复制到本地）。")
			a.pause()
		}
	}
}

// safAdd 处理「添加目录」。
func (a *App) safAdd(ctx context.Context) {
	entry, err := a.saf.Add(ctx)
	if err != nil {
		if errors.Is(err, saf.ErrCanceled) {
			a.session.Println("已取消。")
		} else {
			a.session.Printf("添加失败：%v\n", err)
		}
		a.pause()
		return
	}
	a.session.Printf("已添加：%s\nURI：%s\n", entry.Name, entry.URI)
	a.pause()
}

// safDirs 展示系统已授权目录。
func (a *App) safDirs(ctx context.Context) {
	entries, err := a.saf.Dirs(ctx)
	if err != nil {
		a.session.Printf("读取失败：%v\n", err)
		a.pause()
		return
	}
	a.printEntries(entries)
	a.pause()
}

// safBrowseStored 从本地列表选择一项进入浏览。
func (a *App) safBrowseStored(ctx context.Context) {
	stored, err := a.saf.LoadStored()
	if err != nil {
		a.session.Printf("读取本地列表失败：%v\n", err)
		a.pause()
		return
	}
	if len(stored) == 0 {
		a.session.Println("本地列表为空，请先用「添加目录」。")
		a.pause()
		return
	}
	items := make([]string, len(stored))
	for i, dir := range stored {
		items[i] = fmt.Sprintf("%s  %s", dir.Name, dir.URI)
	}
	choice, err := a.session.Menu("已添加目录", items)
	if err != nil || choice == 0 {
		return
	}
	a.browseURI(ctx, stored[choice-1].URI)
}

// safEnterURI 直接输入 URI 进入浏览。
func (a *App) safEnterURI(ctx context.Context) {
	uri, err := a.session.Prompt("目录 URI", "")
	if err != nil || strings.TrimSpace(uri) == "" {
		return
	}
	a.browseURI(ctx, strings.TrimSpace(uri))
}

// safMkdir 处理「新建目录」。
func (a *App) safMkdir(ctx context.Context) {
	parent, err := a.session.Prompt("父目录 URI", "")
	if err != nil || strings.TrimSpace(parent) == "" {
		return
	}
	name, err := a.session.Prompt("新目录名", "")
	if err != nil || strings.TrimSpace(name) == "" {
		return
	}
	if err := a.saf.Mkdir(ctx, strings.TrimSpace(parent), strings.TrimSpace(name)); err != nil {
		a.session.Printf("新建目录失败：%v\n", err)
	} else {
		a.session.Println("已新建目录。")
	}
	a.pause()
}

// safRemove 处理「删除条目」。
func (a *App) safRemove(ctx context.Context) {
	uri, err := a.session.Prompt("要删除的 URI", "")
	if err != nil || strings.TrimSpace(uri) == "" {
		return
	}
	if err := a.saf.Remove(ctx, strings.TrimSpace(uri)); err != nil {
		a.session.Printf("删除失败：%v\n", err)
	} else {
		a.session.Println("已删除。")
	}
	a.pause()
}

// safRemoveStored 只移除本地列表项。
func (a *App) safRemoveStored(ctx context.Context) {
	stored, err := a.saf.LoadStored()
	if err != nil {
		a.session.Printf("读取本地列表失败：%v\n", err)
		a.pause()
		return
	}
	if len(stored) == 0 {
		a.session.Println("本地列表为空。")
		a.pause()
		return
	}
	items := make([]string, len(stored))
	for i, dir := range stored {
		items[i] = fmt.Sprintf("%s  %s", dir.Name, dir.URI)
	}
	choice, err := a.session.Menu("移除本地列表（不撤销系统授权）", items)
	if err != nil || choice == 0 {
		return
	}
	if err := a.saf.RemoveStored(stored[choice-1].URI); err != nil {
		a.session.Printf("移除失败：%v\n", err)
		a.pause()
		return
	}
	a.session.Println("已从本地列表移除。系统授权仍保留，可在系统设置中撤销。")
	a.pause()
}

// browseURI 浏览一个 SAF 目录：编号进入子目录，d<编号> 删除，m 新建目录，0 返回。
func (a *App) browseURI(ctx context.Context, uri string) {
	for {
		entries, err := a.saf.List(ctx, uri)
		if err != nil {
			a.session.Printf("列目录失败：%v\n", err)
			a.pause()
			return
		}
		a.session.Printf("\n目录：%s\n", uri)
		a.printEntries(entries)
		a.session.Println("（重命名、压缩/解压到 SAF 不支持；请先复制到本地）")
		command, err := a.session.Prompt("编号进入目录；d<编号> 删除；m 新建目录；0 返回", "")
		if err != nil {
			return
		}
		command = strings.TrimSpace(command)
		switch {
		case command == "", command == "0":
			if command == "0" {
				return
			}
		case command == "m":
			name, nameErr := a.session.Prompt("新目录名", "")
			if nameErr != nil || strings.TrimSpace(name) == "" {
				continue
			}
			if err := a.saf.Mkdir(ctx, uri, strings.TrimSpace(name)); err != nil {
				a.session.Printf("新建目录失败：%v\n", err)
			} else {
				a.session.Println("已新建目录。")
			}
		case strings.HasPrefix(command, "d"):
			index, convErr := strconv.Atoi(strings.TrimSpace(strings.TrimPrefix(command, "d")))
			if convErr != nil || index < 1 || index > len(entries) {
				a.session.Println("删除编号无效。")
				continue
			}
			if err := a.saf.Remove(ctx, entries[index-1].URI); err != nil {
				a.session.Printf("删除失败：%v\n", err)
			} else {
				a.session.Println("已删除。")
			}
		default:
			index, convErr := strconv.Atoi(command)
			if convErr != nil || index < 1 || index > len(entries) {
				a.session.Println("编号无效。")
				continue
			}
			if !entries[index-1].IsDir {
				a.session.Println("该条目不是目录。")
				continue
			}
			uri = entries[index-1].URI
		}
	}
}

// printEntries 打印 SAF 条目（目录大小显示 —）。
func (a *App) printEntries(entries []Entry) {
	if len(entries) == 0 {
		a.session.Println("（空目录）")
		return
	}
	for i, entry := range entries {
		kind := "文件"
		size := formatSize(entry.Size)
		if entry.IsDir {
			kind = "目录"
			size = "—"
		}
		a.session.Printf("%d) %s  [%s]  %s\n", i+1, entry.Name, kind, size)
	}
}

// printArchiveDetectError 把归档识别错误转成可展示文案。
func (a *App) printArchiveDetectError(err error) {
	switch {
	case errors.Is(err, archivex.ErrMainPackage):
		a.session.Println("不支持：该格式由主包本身处理（zip / tar.gz / 7z / rar），无需「文件扩展」。")
	case errors.Is(err, archivex.ErrUnsupported):
		a.session.Printf("不支持：%v\n支持的扩展名：%s\n", err, strings.Join(archivex.Names(), " "))
	default:
		a.session.Printf("操作失败：%v\n", err)
	}
}

// defaultPath 返回主包 context 提供的默认路径（selected[0] 优先，否则 dir）。
func (a *App) defaultPath() string {
	if a.reqCtx == nil {
		return ""
	}
	if len(a.reqCtx.Selected) > 0 {
		return a.reqCtx.Selected[0]
	}
	return a.reqCtx.Dir
}

// pause 等待回车继续（忽略 EOF）。
func (a *App) pause() { _ = a.session.Pause() }

// isEOF 判断是否是输入 EOF。
func isEOF(err error) bool {
	return errors.Is(err, io.EOF)
}

// Entry 是包内使用的类型别名，避免测试/调用方重复导入 saf。
type Entry = saf.Entry

// formatSize 格式化字节数（目录由调用方显示 —）。
func formatSize(size int64) string {
	if size < 0 {
		return "—"
	}
	const (
		kb = 1024
		mb = 1024 * kb
		gb = 1024 * mb
	)
	switch {
	case size < kb:
		return fmt.Sprintf("%d B", size)
	case size < mb:
		return fmt.Sprintf("%.1f KB", float64(size)/kb)
	case size < gb:
		return fmt.Sprintf("%.1f MB", float64(size)/mb)
	default:
		return fmt.Sprintf("%.1f GB", float64(size)/gb)
	}
}
