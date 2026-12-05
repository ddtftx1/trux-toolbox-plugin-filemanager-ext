// ui_test.go 覆盖行式菜单/输入注入（不依赖 /dev/tty）。
package ui

import (
	"bytes"
	"io"
	"strings"
	"testing"
)

func newSession(input string) (*Session, *bytes.Buffer) {
	var out bytes.Buffer
	return New(strings.NewReader(input), &out), &out
}

func TestMenuChoices(t *testing.T) {
	session, out := newSession("2\n")
	choice, err := session.Menu("标题", []string{"A", "B"})
	if err != nil || choice != 2 {
		t.Fatalf("choice = %d, err = %v", choice, err)
	}
	if !strings.Contains(out.String(), "== 标题 ==") || !strings.Contains(out.String(), "2) B") {
		t.Errorf("菜单输出缺失：%q", out.String())
	}
}

func TestMenuInvalidThenValid(t *testing.T) {
	session, out := newSession("9\nabc\n1\n")
	choice, err := session.Menu("标题", []string{"A"})
	if err != nil || choice != 1 {
		t.Fatalf("choice = %d, err = %v", choice, err)
	}
	if !strings.Contains(out.String(), "无效选择") {
		t.Errorf("应提示无效选择：%q", out.String())
	}
}

func TestMenuZeroExits(t *testing.T) {
	session, _ := newSession("0\n")
	choice, err := session.Menu("标题", []string{"A"})
	if err != nil || choice != 0 {
		t.Fatalf("choice = %d, err = %v", choice, err)
	}
}

func TestMenuEOFExits(t *testing.T) {
	session, _ := newSession("")
	choice, err := session.Menu("标题", []string{"A"})
	if err != nil || choice != 0 {
		t.Fatalf("EOF 应视为退出：choice = %d, err = %v", choice, err)
	}
}

func TestPromptDefaultAndValue(t *testing.T) {
	session, _ := newSession("\nabc\n")
	if got, err := session.Prompt("路径", "/tmp/x"); err != nil || got != "/tmp/x" {
		t.Errorf("空输入应返回默认值：%q, %v", got, err)
	}
	if got, err := session.Prompt("路径", "/tmp/x"); err != nil || got != "abc" {
		t.Errorf("输入值 = %q, %v", got, err)
	}
}

func TestPromptEOF(t *testing.T) {
	session, _ := newSession("")
	if _, err := session.Prompt("路径", ""); err != io.EOF {
		t.Errorf("EOF 应返回 io.EOF，得到 %v", err)
	}
}

func TestPauseEOFIsNil(t *testing.T) {
	session, _ := newSession("")
	if err := session.Pause(); err != nil {
		t.Errorf("Pause EOF 应返回 nil，得到 %v", err)
	}
}

func TestPauseConsumesLine(t *testing.T) {
	session, _ := newSession("\nnext\n")
	if err := session.Pause(); err != nil {
		t.Fatalf("Pause 失败：%v", err)
	}
	if got, _ := session.ReadLine(); got != "next" {
		t.Errorf("Pause 后剩余输入 = %q", got)
	}
}
