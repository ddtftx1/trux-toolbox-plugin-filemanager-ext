// Package archivex 实现附加包负责的扩展归档格式（CHG-EXT-001）。
//
// 主包只做 zip / tar.gz / 7z / rar（rar 仅解）；本包补充：
//   - tar / tar.bz2 / tar.xz / tar.zst（含 tbz2/tbz/txz/tzst 别名）解压与压缩；
//   - 单文件 gz/bz2/xz/zst/lz4 解压与压缩（走对应工具 stdout）；
//   - cab/iso/arj/lzh/lha/cpio/xar/wim/rpm/deb 解压（7zz）；
//   - rar 仅解压（unrar）。
//
// 约定：
//   - 后缀匹配必须最长优先（.tar.zst 不能被当成 .zst 单文件）；
//   - 缺工具返回 MissingToolError（文案带 pkg install <pkg>），本包不自己装包；
//   - 所有命令通过 execx.Runner 注入，测试可 fake 或使用真实工具（缺失则 skip）。
package archivex

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/ddtftx1/trux-toolbox-plugin-filemanager-ext/internal/execx"
)

// Kind 是归档处理方式。
type Kind int

const (
	// KindTar 是用 tar 处理的归档。
	KindTar Kind = iota
	// KindSingle 是单文件压缩流（gz/bz2/xz/zst/lz4）。
	KindSingle
	// KindSevenZip 是用 7zz 解压的格式。
	KindSevenZip
	// KindRar 是用 unrar 解压的格式。
	KindRar
)

// Format 描述一种扩展名对应的处理方式。
type Format struct {
	// Name 是展示名，如 "tar.zst"、"gz"、"cab"。
	Name string
	// Suffix 是小写扩展名（含点）。
	Suffix string
	// Kind 是处理方式。
	Kind Kind
	// Compressible 表示是否支持压缩（CHG-EXT-001 中 7zz 类与 rar 为 false）。
	Compressible bool

	// tar 用法
	extractFlags []string
	createFlags  []string
	// compressors 是 tar 解/压时需要的压缩工具（用于缺工具提示）。
	compressors []string
	// tool 是单文件/7zz/unrar 的工具名。
	tool string
}

// 主包已支持、本包必须拒绝的格式（避免用户误以为扩展包能处理）。
var mainPackageSuffixes = []string{".tar.gz", ".tgz", ".zip", ".7z"}

// formats 按「最长后缀优先」显式排序；Detect 顺序遍历，因此顺序即优先级。
var formats = []Format{
	{Name: "tar.zst", Suffix: ".tar.zst", Kind: KindTar, Compressible: true,
		extractFlags: []string{"--zstd", "-xf"}, createFlags: []string{"--zstd", "-cf"}, compressors: []string{"zstd"}},
	{Name: "tar.bz2", Suffix: ".tar.bz2", Kind: KindTar, Compressible: true,
		extractFlags: []string{"-xjf"}, createFlags: []string{"-cjf"}, compressors: []string{"bzip2"}},
	{Name: "tar.xz", Suffix: ".tar.xz", Kind: KindTar, Compressible: true,
		extractFlags: []string{"-xJf"}, createFlags: []string{"-cJf"}, compressors: []string{"xz"}},
	{Name: "tar", Suffix: ".tar", Kind: KindTar, Compressible: true,
		extractFlags: []string{"-xf"}, createFlags: []string{"-cf"}},
	{Name: "tar.zst", Suffix: ".tzst", Kind: KindTar, Compressible: true,
		extractFlags: []string{"--zstd", "-xf"}, createFlags: []string{"--zstd", "-cf"}, compressors: []string{"zstd"}},
	{Name: "tar.bz2", Suffix: ".tbz2", Kind: KindTar, Compressible: true,
		extractFlags: []string{"-xjf"}, createFlags: []string{"-cjf"}, compressors: []string{"bzip2"}},
	{Name: "tar.bz2", Suffix: ".tbz", Kind: KindTar, Compressible: true,
		extractFlags: []string{"-xjf"}, createFlags: []string{"-cjf"}, compressors: []string{"bzip2"}},
	{Name: "tar.xz", Suffix: ".txz", Kind: KindTar, Compressible: true,
		extractFlags: []string{"-xJf"}, createFlags: []string{"-cJf"}, compressors: []string{"xz"}},

	{Name: "gz", Suffix: ".gz", Kind: KindSingle, Compressible: true, tool: "gzip"},
	{Name: "bz2", Suffix: ".bz2", Kind: KindSingle, Compressible: true, tool: "bzip2"},
	{Name: "xz", Suffix: ".xz", Kind: KindSingle, Compressible: true, tool: "xz"},
	{Name: "zst", Suffix: ".zst", Kind: KindSingle, Compressible: true, tool: "zstd"},
	{Name: "lz4", Suffix: ".lz4", Kind: KindSingle, Compressible: true, tool: "lz4"},

	{Name: "cab", Suffix: ".cab", Kind: KindSevenZip, tool: "7zz"},
	{Name: "iso", Suffix: ".iso", Kind: KindSevenZip, tool: "7zz"},
	{Name: "arj", Suffix: ".arj", Kind: KindSevenZip, tool: "7zz"},
	{Name: "lzh", Suffix: ".lzh", Kind: KindSevenZip, tool: "7zz"},
	{Name: "lha", Suffix: ".lha", Kind: KindSevenZip, tool: "7zz"},
	{Name: "cpio", Suffix: ".cpio", Kind: KindSevenZip, tool: "7zz"},
	{Name: "xar", Suffix: ".xar", Kind: KindSevenZip, tool: "7zz"},
	{Name: "wim", Suffix: ".wim", Kind: KindSevenZip, tool: "7zz"},
	{Name: "rpm", Suffix: ".rpm", Kind: KindSevenZip, tool: "7zz"},
	{Name: "deb", Suffix: ".deb", Kind: KindSevenZip, tool: "7zz"},
	{Name: "rar", Suffix: ".rar", Kind: KindRar, tool: "unrar"},
}

// 工具 -> pkg install 包名（P-EXT-01：缺工具提示，不自己装包）。
var pkgByTool = map[string]string{
	"7zz":   "7zip",
	"unrar": "unrar",
	"tar":   "tar",
	"gzip":  "gzip",
	"bzip2": "bzip2",
	"xz":    "xz",
	"zstd":  "zstd",
	"lz4":   "lz4",
}

// ErrUnsupported 表示本包不支持的格式。
var ErrUnsupported = errors.New("不支持的文件格式")

// ErrMainPackage 表示该格式由主包本身处理。
var ErrMainPackage = errors.New("该格式由主包处理，无需文件扩展")

// ErrCompressUnsupported 表示该格式不支持压缩。
var ErrCompressUnsupported = errors.New("该格式不支持压缩")

// ErrInputNotExist 表示输入路径不存在。
var ErrInputNotExist = errors.New("输入路径不存在")

// MissingToolError 表示缺少外部工具（文案直接展示给用户）。
type MissingToolError struct {
	Cmd string
	Pkg string
}

// Error 实现 error。
func (e *MissingToolError) Error() string {
	return fmt.Sprintf("缺少 %s，请执行 pkg install %s", e.Cmd, e.Pkg)
}

// CommandError 表示外部工具执行失败（含 stderr 尾部）。
type CommandError struct {
	Tool     string
	ExitCode int
	Stderr   string
}

// Error 实现 error。
func (e *CommandError) Error() string {
	if e.Stderr == "" {
		return fmt.Sprintf("%s 执行失败（退出码 %d）", e.Tool, e.ExitCode)
	}
	return fmt.Sprintf("%s 执行失败（退出码 %d）：\n%s", e.Tool, e.ExitCode, e.Stderr)
}

// LastStderrLine 返回 stderr 最后一行（最多 200 个字符），供融合模式（P-EXT-02）
// 用一行中文 error 展示工具错误；没有 stderr 时返回空串。
func (e *CommandError) LastStderrLine() string {
	if strings.TrimSpace(e.Stderr) == "" {
		return ""
	}
	lines := strings.Split(strings.TrimRight(e.Stderr, "\r\n"), "\n")
	line := strings.TrimSpace(lines[len(lines)-1])
	runes := []rune(line)
	if len(runes) > 200 {
		line = string(runes[:200])
	}
	return line
}

// Detect 按最长后缀优先识别 path 的归档格式。
func Detect(path string) (Format, error) {
	lower := strings.ToLower(path)
	for _, suffix := range mainPackageSuffixes {
		if strings.HasSuffix(lower, suffix) {
			return Format{}, ErrMainPackage
		}
	}
	for _, format := range formats {
		if strings.HasSuffix(lower, format.Suffix) {
			return format, nil
		}
	}
	return Format{}, ErrUnsupported
}

// Names 返回支持的扩展名（展示用）。
func Names() []string {
	names := make([]string, 0, len(formats))
	for _, format := range formats {
		names = append(names, format.Suffix)
	}
	return names
}

// Extract 解压 input 到 destDir；返回命中的格式。
func Extract(ctx context.Context, runner execx.Runner, input, destDir string) (Format, error) {
	format, err := Detect(input)
	if err != nil {
		return Format{}, err
	}
	if _, err := os.Stat(input); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return Format{}, fmt.Errorf("%w：%s", ErrInputNotExist, input)
		}
		return Format{}, fmt.Errorf("读取输入路径失败：%w", err)
	}
	if err := os.MkdirAll(destDir, 0o755); err != nil {
		return Format{}, fmt.Errorf("创建目标目录失败：%w", err)
	}

	switch format.Kind {
	case KindTar:
		if err := requireTools(runner, append([]string{"tar"}, format.compressors...)); err != nil {
			return Format{}, err
		}
		args := append(append([]string{}, format.extractFlags...), input, "-C", destDir)
		if err := runTool(ctx, runner, "tar", args, nil); err != nil {
			return Format{}, err
		}
	case KindSingle:
		if err := requireTools(runner, []string{format.tool}); err != nil {
			return Format{}, err
		}
		result, err := runToolResult(ctx, runner, format.tool, []string{"-dc", input}, nil)
		if err != nil {
			return Format{}, err
		}
		outputName := strippedName(input, format.Suffix)
		target := filepath.Join(destDir, outputName)
		if err := os.WriteFile(target, result.Stdout, 0o644); err != nil {
			return Format{}, fmt.Errorf("写入解压文件失败：%w", err)
		}
	case KindSevenZip:
		if err := requireTools(runner, []string{"7zz"}); err != nil {
			return Format{}, err
		}
		args := []string{"x", "-y", "-o" + destDir, input}
		if err := runTool(ctx, runner, "7zz", args, nil); err != nil {
			return Format{}, err
		}
	case KindRar:
		if err := requireTools(runner, []string{"unrar"}); err != nil {
			return Format{}, err
		}
		args := []string{"x", "-o+", input, destDir + string(os.PathSeparator)}
		if err := runTool(ctx, runner, "unrar", args, nil); err != nil {
			return Format{}, err
		}
	default:
		return Format{}, fmt.Errorf("%w：%s", ErrUnsupported, input)
	}
	return format, nil
}

// Compress 压缩 input 为 output（格式由 output 后缀决定）；返回命中的格式。
//
// CHG-EXT-001：7zz 类格式（cab/iso/...）与 rar 不支持压缩。
func Compress(ctx context.Context, runner execx.Runner, input, output string) (Format, error) {
	format, err := Detect(output)
	if err != nil {
		return Format{}, err
	}
	if !format.Compressible {
		return Format{}, fmt.Errorf("%w：%s（CHG-EXT-001 标注该格式仅解压）", ErrCompressUnsupported, format.Name)
	}
	if _, err := os.Stat(input); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return Format{}, fmt.Errorf("%w：%s", ErrInputNotExist, input)
		}
		return Format{}, fmt.Errorf("读取输入路径失败：%w", err)
	}
	if err := os.MkdirAll(filepath.Dir(output), 0o755); err != nil {
		return Format{}, fmt.Errorf("创建输出目录失败：%w", err)
	}

	switch format.Kind {
	case KindTar:
		if err := requireTools(runner, append([]string{"tar"}, format.compressors...)); err != nil {
			return Format{}, err
		}
		args := append(append([]string{}, format.createFlags...), output, "-C", filepath.Dir(input), filepath.Base(input))
		if err := runTool(ctx, runner, "tar", args, nil); err != nil {
			return Format{}, err
		}
	case KindSingle:
		if err := requireTools(runner, []string{format.tool}); err != nil {
			return Format{}, err
		}
		data, err := os.ReadFile(input)
		if err != nil {
			return Format{}, fmt.Errorf("读取输入文件失败：%w", err)
		}
		result, err := runToolResult(ctx, runner, format.tool, []string{"-c"}, data)
		if err != nil {
			return Format{}, err
		}
		if err := os.WriteFile(output, result.Stdout, 0o644); err != nil {
			return Format{}, fmt.Errorf("写入压缩文件失败：%w", err)
		}
	default:
		return Format{}, fmt.Errorf("%w：%s", ErrCompressUnsupported, format.Name)
	}
	return format, nil
}

// DefaultOutput 给出压缩时的默认输出路径（供 UI 提示用）。
func DefaultOutput(input string) string {
	info, err := os.Stat(input)
	if err == nil && info.IsDir() {
		return input + ".tar.zst"
	}
	return input + ".gz"
}

// requireTools 检查工具是否存在，缺一个就返回 MissingToolError。
func requireTools(runner execx.Runner, tools []string) error {
	for _, tool := range tools {
		if tool == "" {
			continue
		}
		if _, err := runner.LookPath(tool); err != nil {
			return &MissingToolError{Cmd: tool, Pkg: pkgForTool(tool)}
		}
	}
	return nil
}

// runTool 执行命令并丢弃 stdout（tar/7zz/unrar 直接写文件系统）。
func runTool(ctx context.Context, runner execx.Runner, tool string, args []string, stdin []byte) error {
	_, err := runToolResult(ctx, runner, tool, args, stdin)
	return err
}

// runToolResult 执行命令并返回成功结果；非零退出码转成 CommandError。
func runToolResult(ctx context.Context, runner execx.Runner, tool string, args []string, stdin []byte) (execx.Result, error) {
	result, err := runner.Run(ctx, tool, args, stdin)
	if err != nil {
		return result, fmt.Errorf("执行 %s 失败：%w", tool, err)
	}
	if result.ExitCode != 0 {
		return result, &CommandError{
			Tool:     tool,
			ExitCode: result.ExitCode,
			Stderr:   execx.StderrTail(result.Stderr, 5),
		}
	}
	return result, nil
}

// pkgForTool 返回工具对应的 Termux 包名；未知工具回退为工具名。
func pkgForTool(tool string) string {
	if pkg, ok := pkgByTool[tool]; ok {
		return pkg
	}
	return tool
}

// strippedName 去掉文件名的本包后缀；结果为空时回退 "out"。
func strippedName(path, suffix string) string {
	base := filepath.Base(path)
	name := strings.TrimSuffix(strings.ToLower(base), suffix)
	if name == "" {
		return "out"
	}
	// 保留原始大小写：按 base 长度裁掉后缀长度。
	if len(base) >= len(suffix) {
		name = base[:len(base)-len(suffix)]
	}
	if name == "" || name == "." {
		return "out"
	}
	return name
}
