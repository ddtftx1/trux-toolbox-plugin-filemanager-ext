// Package storageui 是 `--op storage` 的 bubbletea + lipgloss 管理界面（P-EXT-04 §3）：
// 已添加目录列表、添加（系统选择器）、删除确认。键位与主包文件管理器一致：
// ↑↓ 移动、Enter 添加/进入提示、d 删除、Esc/q 返回。
package storageui

import (
	"context"
	"fmt"
	"os"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/ddtftx1/trux-toolbox-plugin-filemanager-ext/internal/saf"
)

// Manager 是界面需要的 SAF 管理能力（测试可注入 fake）。
type Manager interface {
	Available() bool
	Load() ([]saf.StoredDir, error)
	Add(ctx context.Context) (saf.StoredDir, error)
	Remove(uri string) error
}

// ClientManager 把 saf.Client 适配成 Manager。
type ClientManager struct{ Client *saf.Client }

// Available 实现 Manager。
func (m ClientManager) Available() bool { return m.Client.Available() }

// Load 实现 Manager。
func (m ClientManager) Load() ([]saf.StoredDir, error) { return m.Client.LoadStored() }

// Add 实现 Manager。
func (m ClientManager) Add(ctx context.Context) (saf.StoredDir, error) { return m.Client.Add(ctx) }

// Remove 实现 Manager（只移除本地列表，不撤销系统授权）。
func (m ClientManager) Remove(uri string) error { return m.Client.RemoveStored(uri) }

// 颜色与主包一致的 256 色风格。
var (
	styleTitle  = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("12"))
	styleDim    = lipgloss.NewStyle().Foreground(lipgloss.Color("8"))
	styleError  = lipgloss.NewStyle().Foreground(lipgloss.Color("9"))
	styleSelect = lipgloss.NewStyle().Background(lipgloss.Color("12")).Foreground(lipgloss.Color("15"))
	styleBox    = lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(lipgloss.Color("12")).Padding(0, 1)
)

// 消息类型。
type loadedMsg struct {
	items []saf.StoredDir
	err   error
}

type addedMsg struct {
	entry saf.StoredDir
	err   error
}

type removedMsg struct {
	uri string
	err error
}

// Model 是管理界面模型。
type Model struct {
	mgr    Manager
	ctx    context.Context
	items  []saf.StoredDir
	cursor int
	width  int
	height int

	confirm      bool
	confirmURI   string
	confirmLabel string

	status string
	err    error
	done   bool
}

// New 创建模型；ctx 用于系统选择器（managedir 180s）。
func New(ctx context.Context, mgr Manager) Model {
	return Model{mgr: mgr, ctx: ctx, width: 80, height: 24}
}

// Init 加载本地列表并检查 termux-api。
func (m Model) Init() tea.Cmd { return m.loadCmd() }

// loadCmd 异步读取本地列表。
func (m Model) loadCmd() tea.Cmd {
	mgr := m.mgr
	return func() tea.Msg {
		if !mgr.Available() {
			return loadedMsg{err: fmt.Errorf("缺少 termux-api，请执行 pkg install termux-api（并安装 Termux:API app）")}
		}
		items, err := mgr.Load()
		return loadedMsg{items: items, err: err}
	}
}

// addCmd 异步打开系统目录选择器。
func (m Model) addCmd() tea.Cmd {
	mgr := m.mgr
	ctx := m.ctx
	return func() tea.Msg {
		entry, err := mgr.Add(ctx)
		return addedMsg{entry: entry, err: err}
	}
}

// removeCmd 异步从本地列表删除。
func (m Model) removeCmd(uri string) tea.Cmd {
	mgr := m.mgr
	return func() tea.Msg {
		return removedMsg{uri: uri, err: mgr.Remove(uri)}
	}
}

// Update 处理键盘与异步消息。
func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		return m, nil
	case loadedMsg:
		if msg.err != nil {
			m.err = msg.err
			return m, nil
		}
		m.items = msg.items
		m.err = nil
		m.clampCursor()
		return m, nil
	case addedMsg:
		if msg.err != nil {
			if msg.err == saf.ErrCanceled {
				m.status = "已取消"
			} else {
				m.err = msg.err
			}
			return m, nil
		}
		m.items = append(m.items, msg.entry)
		m.err = nil
		m.status = "已添加：" + msg.entry.Name
		m.cursor = len(m.items) - 1
		return m, nil
	case removedMsg:
		if msg.err != nil {
			m.err = msg.err
			return m, nil
		}
		kept := m.items[:0]
		for _, item := range m.items {
			if item.URI != msg.uri {
				kept = append(kept, item)
			}
		}
		m.items = kept
		m.err = nil
		m.status = "已从本地列表移除（系统授权仍保留，可在系统设置中撤销）"
		m.clampCursor()
		return m, nil
	case tea.KeyMsg:
		return m.handleKey(msg)
	}
	return m, nil
}

// handleKey 处理按键（删除确认态优先）。
func (m Model) handleKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	key := msg.String()
	if m.confirm {
		switch key {
		case "y", "enter":
			uri := m.confirmURI
			m.confirm = false
			m.confirmURI = ""
			m.confirmLabel = ""
			return m, m.removeCmd(uri)
		case "n", "esc":
			m.confirm = false
			m.confirmURI = ""
			m.confirmLabel = ""
			m.status = "已取消删除"
		}
		return m, nil
	}

	switch key {
	case "up", "k":
		if m.cursor > 0 {
			m.cursor--
		}
	case "down", "j":
		if m.cursor < len(m.items) {
			m.cursor++
		}
	case "enter":
		if m.cursor >= len(m.items) {
			m.status = "正在打开系统目录选择器（最长等待 180 秒）…"
			return m, m.addCmd()
		}
		item := m.items[m.cursor]
		m.status = fmt.Sprintf("在主包文件管理器进入 saf:/%s", item.Name)
	case "d":
		if m.cursor < len(m.items) {
			item := m.items[m.cursor]
			m.confirm = true
			m.confirmURI = item.URI
			m.confirmLabel = item.Name
		}
	case "esc", "q", "ctrl+c":
		m.done = true
		return m, tea.Quit
	}
	return m, nil
}

// View 渲染界面。
func (m Model) View() string {
	width := m.width
	if width < 20 {
		width = 20
	}
	var lines []string
	top := styleTitle.Render("TruxToolbox") + "  " + styleDim.Render("本地存储")
	right := styleDim.Render("SAF 管理")
	lines = append(lines, joinLR(top, right, width))
	lines = append(lines, styleDim.Render(strings.Repeat("─", clampWidth(width))))

	if m.err != nil {
		lines = append(lines, styleError.Render(truncate(m.err.Error(), width)))
	}
	if len(m.items) == 0 {
		lines = append(lines, styleDim.Render("  尚无已添加目录；按 ⏎ 添加系统目录授权"))
	}
	for index, item := range m.items {
		marker := "  "
		row := fmt.Sprintf("%s%s", marker, item.Name)
		if index == m.cursor {
			row = "› " + item.Name
			lines = append(lines, styleSelect.Render(padRight(row, width)))
			continue
		}
		lines = append(lines, truncate(row, width))
	}
	addRow := "＋ 添加目录（系统选择器）"
	if m.cursor == len(m.items) {
		lines = append(lines, styleSelect.Render(padRight("› "+addRow, width)))
	} else {
		lines = append(lines, styleDim.Render("  "+addRow))
	}
	if m.status != "" {
		lines = append(lines, styleDim.Render(truncate(m.status, width)))
	}

	body := strings.Join(lines, "\n")
	if m.confirm {
		box := styleBox.Render(fmt.Sprintf("确认从本地列表删除？\n\n%s\n\n[y/⏎] 删除    [n/esc] 取消", m.confirmLabel))
		body = overlayCenter(body, box, width)
	}

	footer := styleDim.Render("⏎ 添加/进入   d 删除   esc 返回")
	return body + "\n" + footer
}

// Run 在真实终端上运行管理界面。
func Run(ctx context.Context, tty *os.File, mgr Manager) error {
	program := tea.NewProgram(New(ctx, mgr), tea.WithInput(tty), tea.WithOutput(tty), tea.WithAltScreen())
	_, err := program.Run()
	return err
}

// clampCursor 保证光标落在 [0, len(items)]（末位是「添加目录」行）。
func (m *Model) clampCursor() {
	if m.cursor < 0 {
		m.cursor = 0
	}
	if m.cursor > len(m.items) {
		m.cursor = len(m.items)
	}
}

// joinLR 左右对齐一行（右栏不占用过多宽度）。
func joinLR(left, right string, width int) string {
	gap := width - lipgloss.Width(left) - lipgloss.Width(right)
	if gap < 1 {
		return truncate(left, width)
	}
	return left + strings.Repeat(" ", gap) + right
}

// padRight 用空格补齐显示宽度（用于选中行整行反色）。
func padRight(text string, width int) string {
	text = truncate(text, width)
	gap := width - lipgloss.Width(text)
	if gap <= 0 {
		return text
	}
	return text + strings.Repeat(" ", gap)
}

// truncate 按显示宽度截断（中文按 2 列算），超出加 …。
func truncate(text string, width int) string {
	if width <= 0 {
		return ""
	}
	if lipgloss.Width(text) <= width {
		return text
	}
	var builder strings.Builder
	used := 0
	for _, r := range text {
		runeWidth := lipgloss.Width(string(r))
		if used+runeWidth > width-1 {
			break
		}
		builder.WriteRune(r)
		used += runeWidth
	}
	return builder.String() + "…"
}

// overlayCenter 把浮层简单叠加到正文中（居中显示）。
func overlayCenter(body, box string, width int) string {
	lines := strings.Split(body, "\n")
	boxLines := strings.Split(box, "\n")
	start := len(lines) / 3
	for index, boxLine := range boxLines {
		position := start + index
		if position < 0 {
			position = 0
		}
		if position >= len(lines) {
			lines = append(lines, boxLine)
			continue
		}
		pad := (width - lipgloss.Width(boxLine)) / 2
		if pad < 0 {
			pad = 0
		}
		lines[position] = strings.Repeat(" ", pad) + boxLine
	}
	return strings.Join(lines, "\n")
}

// clampWidth 返回可用的分隔线宽度。
func clampWidth(width int) int {
	if width < 2 {
		return 2
	}
	return width
}
