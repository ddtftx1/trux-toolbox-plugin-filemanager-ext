// execx_test.go 覆盖外部命令封装的退出码/stderr 尾部。
package execx

import (
	"context"
	"os/exec"
	"strings"
	"testing"
)

func requireTools(t *testing.T, tools ...string) {
	t.Helper()
	for _, tool := range tools {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("需要 %s：%v", tool, err)
		}
	}
}

func TestOSRunExitCode(t *testing.T) {
	requireTools(t, "sh")
	result, err := OS{}.Run(context.Background(), "sh", []string{"-c", "exit 3"}, nil)
	if err != nil {
		t.Fatalf("Run 失败：%v", err)
	}
	if result.ExitCode != 3 {
		t.Errorf("ExitCode = %d，期望 3", result.ExitCode)
	}
}

func TestOSRunStdinStdout(t *testing.T) {
	requireTools(t, "cat")
	result, err := OS{}.Run(context.Background(), "cat", nil, []byte("hello"))
	if err != nil {
		t.Fatalf("Run 失败：%v", err)
	}
	if result.ExitCode != 0 {
		t.Errorf("ExitCode = %d", result.ExitCode)
	}
	if string(result.Stdout) != "hello" {
		t.Errorf("Stdout = %q", result.Stdout)
	}
}

func TestOSRunKeepsStderrSeparate(t *testing.T) {
	requireTools(t, "sh")
	result, err := OS{}.Run(context.Background(), "sh", []string{"-c", "printf out; printf err >&2"}, nil)
	if err != nil {
		t.Fatalf("Run 失败：%v", err)
	}
	if string(result.Stdout) != "out" {
		t.Errorf("Stdout = %q", result.Stdout)
	}
	if string(result.Stderr) != "err" {
		t.Errorf("Stderr = %q", result.Stderr)
	}
}

func TestOSRunCanceled(t *testing.T) {
	requireTools(t, "sh")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := (OS{}).Run(ctx, "sh", []string{"-c", "sleep 5"}, nil); err == nil {
		t.Fatal("ctx 已取消时应返回错误")
	}
}

func TestStderrTail(t *testing.T) {
	lines := strings.Join([]string{"1", "2", "3", "4"}, "\n")
	if got := StderrTail([]byte(lines), 2); got != "3\n4" {
		t.Errorf("StderrTail = %q", got)
	}
	if got := StderrTail([]byte("  \n"), 2); got != "" {
		t.Errorf("空白 stderr 应返回空：%q", got)
	}
	if got := StderrTail([]byte("a\r\nb\r\n"), 5); got != "a\nb" {
		t.Errorf("应去掉 \\r：%q", got)
	}
}
