// Package fusion 实现 P-EXT-02「融合模式」：主包通过 request.argv 传入
// --op/--src/--dest/--algo，附加包无交互执行并把结果写成一行 JSON。
//
// 与交互模式的区别：
//   - 不打开 /dev/tty、不打印菜单/ANSI；
//   - stdout 只允许最后一行 JSON；
//   - 路径必须是绝对路径，目标已存在直接覆盖（主包已做过覆盖确认）。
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
)

// 融合模式支持的 --op 取值（P-EXT-02 / 主包 PACKAGING 4.4 PK-23）。
const (
	OpUnpack  = "unpack"
	OpPack    = "pack"
	OpHash    = "hash"
	OpStorage = "storage"
)

// Args 是解析后的融合模式参数。
type Args struct {
	Op   string
	Src  string
	Dest string
	Algo string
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

// Parse 解析 argv；路径必须是绝对路径，缺参数/未知参数/未知 op 都返回可展示错误。
func Parse(argv []string) (Args, error) {
	var args Args
	seen := make(map[string]bool, 4)
	for i := 0; i < len(argv); i++ {
		token := argv[i]
		key := token
		value := ""
		hasInlineValue := false
		if idx := strings.Index(token, "="); idx >= 0 && strings.HasPrefix(token, "--") {
			key = token[:idx]
			value = token[idx+1:]
			hasInlineValue = true
		}

		switch key {
		case "--op", "--src", "--dest", "--algo":
			if seen[key] {
				return Args{}, fmt.Errorf("重复参数：%s", key)
			}
			seen[key] = true
			if !hasInlineValue {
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
			}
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
		// storage 只进入 SAF 交互界面，不需要额外参数。
	default:
		return Args{}, fmt.Errorf("不支持的 --op：%s", args.Op)
	}
	return args, nil
}

// Execute 执行无交互任务（unpack/pack/hash），返回待输出的结果行。
//
// storage 由 main 走交互终端路径，不会传到这里。
func Execute(ctx context.Context, runner execx.Runner, args Args) protocol.Response {
	switch args.Op {
	case OpUnpack:
		if _, err := archivex.Extract(ctx, runner, args.Src, args.Dest); err != nil {
			return protocol.Failure(DescribeError(err, args.Src))
		}
		return protocol.Success()
	case OpPack:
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

// DescribeError 把内部错误转成「可直接给用户看的中文一句话」（P-EXT-02 第 3 节）。
//
// path 用于从格式不支持错误里取扩展名（unpack 传 src，pack 传 dest）。
func DescribeError(err error, path string) string {
	if err == nil {
		return ""
	}

	// 缺工具：MissingToolError 本身已是「缺少 X，请执行 pkg install Y」。
	var missing *archivex.MissingToolError
	if errors.As(err, &missing) {
		return missing.Error()
	}
	// 工具非零退出：取 stderr 最后一行（截 200 字符）；没有 stderr 时退化为工具名+退出码。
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

// requireAbsolute 校验路径参数必须是绝对路径。
func requireAbsolute(path string) error {
	if !filepath.IsAbs(path) {
		return fmt.Errorf("路径必须是绝对路径：%s", path)
	}
	return nil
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
