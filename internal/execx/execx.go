// Package execx 抽象外部命令执行，便于注入 fake 以便测试（归档/SAF 都依赖它）。
//
// 设计要点：
//   - stderr 单独返回但由调用方决定是否使用：SAF 只看 stdout + exit code（termux-api
//     会稳定打印一条无害的 stderr 噪声），归档错误则需要 stderr 尾部做可展示信息；
//   - 非零退出码不当作 Go error 返回，而是放在 Result.ExitCode 里，由业务决定语义；
//   - 只有命令启动失败/ctx 取消才返回 error。
package execx

import (
	"bytes"
	"context"
	"errors"
	"os/exec"
	"strings"
)

// Result 是一次外部命令的执行结果。
type Result struct {
	Stdout   []byte
	Stderr   []byte
	ExitCode int
}

// Runner 抽象外部命令，测试注入 fake 实现。
type Runner interface {
	// LookPath 与 exec.LookPath 语义一致。
	LookPath(name string) (string, error)
	// Run 执行命令；stdin 为 nil 表示不写标准输入。非零退出码通过 Result.ExitCode 返回。
	Run(ctx context.Context, name string, args []string, stdin []byte) (Result, error)
}

// OS 是 Runner 的真实实现。
type OS struct{}

// LookPath 实现 Runner。
func (OS) LookPath(name string) (string, error) { return exec.LookPath(name) }

// Run 实现 Runner：捕获 stdout/stderr，非零退出码不算 error。
func (OS) Run(ctx context.Context, name string, args []string, stdin []byte) (Result, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	if stdin != nil {
		cmd.Stdin = bytes.NewReader(stdin)
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	err := cmd.Run()
	result := Result{Stdout: stdout.Bytes(), Stderr: stderr.Bytes()}
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			if ctx.Err() != nil {
				return result, ctx.Err()
			}
			result.ExitCode = exitErr.ExitCode()
			return result, nil
		}
		return result, err
	}
	return result, nil
}

// StderrTail 返回 stderr 文本末尾最多 lines 行（错误提示用）。
func StderrTail(stderr []byte, lines int) string {
	text := strings.TrimRight(string(stderr), "\r\n")
	if strings.TrimSpace(text) == "" || lines <= 0 {
		return ""
	}
	all := strings.Split(text, "\n")
	if len(all) > lines {
		all = all[len(all)-lines:]
	}
	for i := range all {
		all[i] = strings.TrimSuffix(all[i], "\r")
	}
	return strings.Join(all, "\n")
}
