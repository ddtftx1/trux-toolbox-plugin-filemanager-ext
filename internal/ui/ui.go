// Package ui 提供行式菜单交互，输入输出全部注入，便于测试（不依赖真实 /dev/tty）。
//
// 附加包拿到的是主包让出的真实终端（tea.ExecProcess），但本包 v0.1 只做行式菜单：
// 每个屏输入编号或整行路径，回车确认，不需要 raw mode / 方向键，退出时终端状态
// 天然一致（L-4）。
package ui

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
)

// Session 是一次交互会话：从 in 读整行，向 out 写菜单与提示。
type Session struct {
	reader *bufio.Reader
	out    io.Writer
}

// New 创建交互会话。
func New(in io.Reader, out io.Writer) *Session {
	return &Session{reader: bufio.NewReaderSize(in, 16*1024), out: out}
}

// Printf 输出格式化文本。
func (s *Session) Printf(format string, args ...any) {
	fmt.Fprintf(s.out, format, args...)
}

// Println 输出一行文本。
func (s *Session) Println(args ...any) {
	fmt.Fprintln(s.out, args...)
}

// ReadLine 读取一整行（去掉行尾 \r\n）；EOF 边界返回已读内容。
func (s *Session) ReadLine() (string, error) {
	line, err := s.reader.ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return "", err
	}
	line = strings.TrimRight(line, "\r\n")
	if errors.Is(err, io.EOF) && line == "" {
		return "", io.EOF
	}
	return line, nil
}

// Prompt 提示输入一行；空输入返回默认值 def（def 为空则返回空串）。
func (s *Session) Prompt(label, def string) (string, error) {
	if def != "" {
		s.Printf("%s [%s]: ", label, def)
	} else {
		s.Printf("%s: ", label)
	}
	line, err := s.ReadLine()
	if err != nil {
		return "", err
	}
	line = strings.TrimSpace(line)
	if line == "" {
		return def, nil
	}
	return line, nil
}

// Menu 显示编号菜单并返回选择：1..len(items) 对应各项，0 表示退出/返回。
//
// 输入非法时重试；EOF 视为退出（返回 0）。
func (s *Session) Menu(title string, items []string) (int, error) {
	s.Printf("\n== %s ==\n", title)
	for i, item := range items {
		s.Printf("  %d) %s\n", i+1, item)
	}
	s.Println("  0) 退出/返回")
	for {
		s.Printf("请选择: ")
		line, err := s.ReadLine()
		if err != nil {
			if errors.Is(err, io.EOF) {
				return 0, nil
			}
			return 0, err
		}
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		choice, convErr := strconv.Atoi(line)
		if convErr != nil || choice < 0 || choice > len(items) {
			s.Println("无效选择，请重新输入。")
			continue
		}
		return choice, nil
	}
}

// Pause 等待用户按回车继续；EOF 直接返回 nil（不让进程卡死）。
func (s *Session) Pause() error {
	s.Printf("按回车继续...")
	_, err := s.ReadLine()
	if err != nil && !errors.Is(err, io.EOF) {
		return err
	}
	s.Println()
	return nil
}
