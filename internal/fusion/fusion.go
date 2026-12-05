// Package fusion 实现主包 P-EXT-02/P-EXT-04 的融合调用：
//   - archive/hash：无交互执行并返回一行 JSON（hash 带 data）；
//   - saf-*：SAF 无交互服务（saf-roots/list/read/write/mkdir/rm，PK-24）；
//   - storage：由 main 决定进 TUI 或行式界面（本包只做参数解析）。
//
// 融合模式不打开 /dev/tty、不打印菜单/ANSI，stdout 只允许最后一行 JSON；
// 路径参数必须是绝对路径（本地）或 saf:/ 虚拟路径（SAF），目标已存在直接覆盖。
package fusion

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/ddtftx1/trux-toolbox-plugin-filemanager-ext/internal/archivex"
	"github.com/ddtftx1/trux-toolbox-plugin-filemanager-ext/internal/execx"
	"github.com/ddtftx1/trux-toolbox-plugin-filemanager-ext/internal/hashx"
	"github.com/ddtftx1/trux-toolbox-plugin-filemanager-ext/internal/protocol"
	"github.com/ddtftx1/trux-toolbox-plugin-filemanager-ext/internal/saf"
	"github.com/ddtftx1/trux-toolbox-plugin-filemanager-ext/internal/safpath"
)

// 融合模式支持的操作（P-EXT-02 / P-EXT-04）。
const (
	OpUnpack   = "unpack"
	OpPack     = "pack"
	OpHash     = "hash"
	OpStorage  = "storage"
	OpSAFRoots = "saf-roots"
	OpSAFList  = "saf-list"
	OpSAFRead  = "saf-read"
	OpSAFWrite = "saf-write"
	OpSAFMkdir = "saf-mkdir"
	OpSAFRm    = "saf-rm"
)

// packWhitelist 是 CHG-EXT-001 / P-EXT-03 允许压缩的 12 种格式。
// 其它扩展格式（.cab/.iso/.lz4 等）即使能解压，也不能出现在压缩请求里。
var packWhitelist = map[string]bool{
	".tar":     true,
	".tar.bz2": true,
	".tbz2":    true,
	".tbz":     true,
	".tar.xz":  true,
	".txz":     true,
	".tar.zst": true,
	".tzst":    true,
	".gz":      true,
	".bz2":     true,
	".xz":      true,
	".zst":     true,
}

// Args 是解析后的融合模式参数。
type Args struct {
	Op    string
	Src   string
	Dest  string
	Algo  string
	Path  string
	NoTUI bool
}

// HasOp 判断 argv 里是否带 --op（含 --op=value 形式）。
func HasOp(argv []string) bool {
	for _, arg := range argv {
		if arg == "--op" || strings.HasPrefix(arg, "--op=") {
			return true
		}
	}
	return false
}

// IsSAFOp 判断 op 是否属于 SAF 无交互服务。
func IsSAFOp(op string) bool {
	switch op {
	case OpSAFRoots, OpSAFList, OpSAFRead, OpSAFWrite, OpSAFMkdir, OpSAFRm:
		return true
	}
	return false
}

// Parse 解析 argv；本地路径必须绝对、SAF 路径必须 saf:/ 形式，非法参数返回可展示错误。
func Parse(argv []string) (Args, error) {
	var args Args
	seen := make(map[string]bool, 6)
	for i := 0; i < len(argv); i++ {
		token := argv[i]
		key := token
		value := ""
		inline := false
		if idx := strings.Index(token, "="); idx >= 0 && strings.HasPrefix(token, "--") {
			key = token[:idx]
			value = token[idx+1:]
			inline = true
		}

		switch key {
		case "--op", "--src", "--dest", "--algo", "--path":
			if seen[key] {
				return Args{}, fmt.Errorf("重复参数：%s", key)
			}
			seen[key] = true
			if !inline {
				if i+1 >= len(argv) {
					return Args{}, fmt.Errorf("缺少 %s 的值", key)
				}
				i++
				value = argv[i]
			}
			switch key {
			case "--op":
				args.Op = value
			case "--src":
				args.Src = value
			case "--dest":
				args.Dest = value
			case "--algo":
				args.Algo = value
			case "--path":
				args.Path = value
			}
		case "--no-tui":
			if seen[key] {
				return Args{}, errors.New("重复参数：--no-tui")
			}
			seen[key] = true
			args.NoTUI = true
		default:
			return Args{}, fmt.Errorf("未知参数：%s", token)
		}
	}

	if args.Op == "" {
		return Args{}, errors.New("缺少 --op 参数")
	}
	switch args.Op {
	case OpUnpack, OpPack:
		if args.Src == "" {
			return Args{}, errors.New("缺少 --src 参数")
		}
		if args.Dest == "" {
			return Args{}, errors.New("缺少 --dest 参数")
		}
		if err := requireAbsolute(args.Src); err != nil {
			return Args{}, err
		}
		if err := requireAbsolute(args.Dest); err != nil {
			return Args{}, err
		}
	case OpHash:
		if args.Src == "" {
			return Args{}, errors.New("缺少 --src 参数")
		}
		if args.Algo == "" {
			return Args{}, errors.New("缺少 --algo 参数")
		}
		if err := requireAbsolute(args.Src); err != nil {
			return Args{}, err
		}
		if _, err := hashAlgorithm(args.Algo); err != nil {
			return Args{}, err
		}
	case OpStorage:
		// 无参数；--no-tui 允许。
	case OpSAFRoots:
		if args.NoTUI {
			return Args{}, errors.New("--no-tui 只能用于 --op storage")
		}
	case OpSAFList, OpSAFMkdir, OpSAFRm:
		if args.NoTUI {
			return Args{}, errors.New("--no-tui 只能用于 --op storage")
		}
		if args.Path == "" {
			return Args{}, errors.New("缺少 --path 参数")
		}
		normalized, err := parseSAFPath(args.Path)
		if err != nil {
			return Args{}, err
		}
		args.Path = normalized
	case OpSAFRead:
		if args.NoTUI {
			return Args{}, errors.New("--no-tui 只能用于 --op storage")
		}
		if args.Src == "" {
			return Args{}, errors.New("缺少 --src 参数")
		}
		if args.Dest == "" {
			return Args{}, errors.New("缺少 --dest 参数")
		}
		normalized, err := parseSAFPath(args.Src)
		if err != nil {
			return Args{}, fmt.Errorf("--src %v", err)
		}
		args.Src = normalized
		if err := requireAbsolute(args.Dest); err != nil {
			return Args{}, fmt.Errorf("--dest %v", err)
		}
	case OpSAFWrite:
		if args.NoTUI {
			return Args{}, errors.New("--no-tui 只能用于 --op storage")
		}
		if args.Src == "" {
			return Args{}, errors.New("缺少 --src 参数")
		}
		if args.Dest == "" {
			return Args{}, errors.New("缺少 --dest 参数")
		}
		if err := requireAbsolute(args.Src); err != nil {
			return Args{}, fmt.Errorf("--src %v", err)
		}
		normalized, err := parseSAFPath(args.Dest)
		if err != nil {
			return Args{}, fmt.Errorf("--dest %v", err)
		}
		args.Dest = normalized
	default:
		return Args{}, fmt.Errorf("不支持的 --op：%s", args.Op)
	}
	if args.NoTUI && args.Op != OpStorage {
		return Args{}, errors.New("--no-tui 只能用于 --op storage")
	}
	return args, nil
}

// Execute 执行无交互的 archive/hash 任务（saf-* 走 ExecuteSAF；storage 由 main 处理）。
func Execute(ctx context.Context, runner execx.Runner, args Args) protocol.Response {
	switch args.Op {
	case OpUnpack:
		if _, err := archivex.Extract(ctx, runner, args.Src, args.Dest); err != nil {
			return protocol.Failure(DescribeError(err, args.Src))
		}
		return protocol.Success()
	case OpPack:
		// P-EXT-03 运行时防御：即使 manifest/capability 写错，也拒绝非压缩白名单格式。
		if format, err := archivex.Detect(args.Dest); err == nil && !packWhitelist[format.Suffix] {
			return protocol.Failure("不支持压缩：" + format.Suffix)
		}
		if _, err := archivex.Compress(ctx, runner, args.Src, args.Dest); err != nil {
			return protocol.Failure(DescribeError(err, args.Dest))
		}
		return protocol.Success()
	case OpHash:
		algo, err := hashAlgorithm(args.Algo)
		if err != nil {
			return protocol.Failure(err.Error())
		}
		value, err := hashx.Sum(ctx, args.Src, algo)
		if err != nil {
			return protocol.Failure(DescribeError(err, args.Src))
		}
		return protocol.Response{
			Schema: protocol.SchemaVersion,
			OK:     true,
			Exit:   0,
			Data:   map[string]string{"algo": algo.Name, "value": value},
		}
	default:
		return protocol.Failure("不支持的 --op：" + args.Op)
	}
}

// safRootJSON 是 saf-roots 的 data.roots 元素。
type safRootJSON struct {
	Label string `json:"label"`
	URI   string `json:"uri"`
}

type safRootsData struct {
	Roots []safRootJSON `json:"roots"`
}

type safEntryJSON struct {
	Name  string `json:"name"`
	Dir   bool   `json:"dir"`
	Size  int64  `json:"size"`
	Mtime int64  `json:"mtime"`
}

type safEntriesData struct {
	Entries []safEntryJSON `json:"entries"`
}

// ExecuteSAF 执行 saf-* 无交互服务（PK-24）；client 由 main 按探测到的 Mode 构造。
func ExecuteSAF(ctx context.Context, client *saf.Client, args Args) protocol.Response {
	failure := func(err error) protocol.Response {
		return protocol.Failure(describeSAFError(err))
	}
	switch args.Op {
	case OpSAFRoots:
		roots, err := client.RootsList()
		if err != nil {
			return failure(err)
		}
		data := safRootsData{Roots: make([]safRootJSON, 0, len(roots))}
		for _, root := range roots {
			data.Roots = append(data.Roots, safRootJSON{Label: root.Label, URI: root.URI})
		}
		return protocol.Response{Schema: protocol.SchemaVersion, OK: true, Exit: 0, Data: data}
	case OpSAFList:
		path, err := safpath.Parse(args.Path)
		if err != nil {
			return failure(err)
		}
		entries, err := client.ListPath(ctx, path)
		if err != nil {
			return failure(err)
		}
		data := safEntriesData{Entries: make([]safEntryJSON, 0, len(entries))}
		for _, entry := range entries {
			size := entry.Size
			if entry.IsDir || size < 0 {
				size = 0
			}
			mtime := int64(0)
			if !entry.ModTime.IsZero() {
				mtime = entry.ModTime.Unix()
			}
			data.Entries = append(data.Entries, safEntryJSON{
				Name:  entry.Name,
				Dir:   entry.IsDir,
				Size:  size,
				Mtime: mtime,
			})
		}
		return protocol.Response{Schema: protocol.SchemaVersion, OK: true, Exit: 0, Data: data}
	case OpSAFRead:
		path, err := safpath.Parse(args.Src)
		if err != nil {
			return failure(err)
		}
		if err := client.ReadPath(ctx, path, args.Dest); err != nil {
			return failure(err)
		}
		return safEmptySuccess()
	case OpSAFWrite:
		path, err := safpath.Parse(args.Dest)
		if err != nil {
			return failure(err)
		}
		if err := client.WritePath(ctx, args.Src, path); err != nil {
			return failure(err)
		}
		return safEmptySuccess()
	case OpSAFMkdir:
		path, err := safpath.Parse(args.Path)
		if err != nil {
			return failure(err)
		}
		if err := client.MkdirPath(ctx, path); err != nil {
			return failure(err)
		}
		return safEmptySuccess()
	case OpSAFRm:
		path, err := safpath.Parse(args.Path)
		if err != nil {
			return failure(err)
		}
		if err := client.RemovePath(ctx, path); err != nil {
			return failure(err)
		}
		return safEmptySuccess()
	default:
		return protocol.Failure("不支持的 --op：" + args.Op)
	}
}

// safEmptySuccess 返回 data:{} 的成功结果（PK-24 要求这些 op 的 data 是空对象）。
func safEmptySuccess() protocol.Response {
	return protocol.Response{Schema: protocol.SchemaVersion, OK: true, Exit: 0, Data: map[string]any{}}
}

// describeSAFError 把 SAF 错误转成一行中文；需要重新授权时保留固定提示。
func describeSAFError(err error) string {
	if err == nil {
		return ""
	}
	if errors.Is(err, saf.ErrNeedsReauth) {
		message := err.Error()
		if !strings.Contains(message, "需重新授权") {
			message = "SAF 目录访问失败，需重新授权：" + message
		}
		return message
	}
	return err.Error()
}

// DescribeError 把 archive/hash 内部错误转成「可直接给用户看的中文一句话」。
func DescribeError(err error, path string) string {
	if err == nil {
		return ""
	}
	var missing *archivex.MissingToolError
	if errors.As(err, &missing) {
		return missing.Error()
	}
	var command *archivex.CommandError
	if errors.As(err, &command) {
		if line := command.LastStderrLine(); line != "" {
			return line
		}
		return fmt.Sprintf("%s 执行失败（退出码 %d）", command.Tool, command.ExitCode)
	}
	switch {
	case errors.Is(err, archivex.ErrInputNotExist), errors.Is(err, os.ErrNotExist):
		return "源文件不存在"
	case errors.Is(err, archivex.ErrUnsupported), errors.Is(err, archivex.ErrMainPackage):
		return "不支持的文件格式：" + formatSuffix(path)
	case errors.Is(err, archivex.ErrCompressUnsupported):
		return err.Error()
	case errors.Is(err, context.Canceled):
		return "操作已取消"
	case errors.Is(err, context.DeadlineExceeded):
		return "操作超时"
	}
	return err.Error()
}

// requireAbsolute 校验本地路径参数必须是绝对路径。
func requireAbsolute(path string) error {
	if !filepath.IsAbs(path) {
		return fmt.Errorf("路径必须是绝对路径：%s", path)
	}
	return nil
}

// parseSAFPath 校验并规范化 saf:/ 路径参数。
func parseSAFPath(raw string) (string, error) {
	path, err := safpath.Parse(raw)
	if err != nil {
		return "", err
	}
	return path.String(), nil
}

// hashAlgorithm 把 --algo 名称映射到标准库算法（大小写不敏感，兼容 SHA1/SHA512 写法）。
func hashAlgorithm(name string) (hashx.Algorithm, error) {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "md5":
		return hashx.MD5, nil
	case "sha-1", "sha1":
		return hashx.SHA1, nil
	case "sha-512", "sha512":
		return hashx.SHA512, nil
	default:
		return hashx.Algorithm{}, fmt.Errorf("不支持的算法：%s（可选 MD5 / SHA-1 / SHA-512）", name)
	}
}

// formatSuffix 返回路径的小写扩展名；没有扩展名时返回「（未知）」。
func formatSuffix(path string) string {
	ext := strings.ToLower(filepath.Ext(path))
	if ext == "" {
		return "（未知）"
	}
	return ext
}
