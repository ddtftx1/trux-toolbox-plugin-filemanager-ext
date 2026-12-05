// storageui_test.go 覆盖管理界面模型：加载、添加、删除确认（y/n）、退出。
package storageui

import (
	"context"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/ddtftx1/trux-toolbox-plugin-filemanager-ext/internal/saf"
)

type fakeManager struct {
	items      []saf.StoredDir
	available  bool
	loadErr    error
	addEntry   saf.StoredDir
	addErr     error
	removeErr  error
	added      bool
	removedURI []string
}

func (f *fakeManager) Available() bool { return f.available }
func (f *fakeManager) Load() ([]saf.StoredDir, error) {
	return f.items, f.loadErr
}
func (f *fakeManager) Add(ctx context.Context) (saf.StoredDir, error) {
	f.added = true
	return f.addEntry, f.addErr
}
func (f *fakeManager) Remove(uri string) error {
	f.removedURI = append(f.removedURI, uri)
	return f.removeErr
}

func keyRune(r rune) tea.KeyMsg {
	return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}}
}

func loadedModel(t *testing.T) (Model, *fakeManager) {
	t.Helper()
	manager := &fakeManager{
		available: true,
		items: []saf.StoredDir{
			{Name: "Download", URI: "content://root/download"},
			{Name: "Documents", URI: "content://root/documents"},
		},
	}
	model := New(context.Background(), manager)
	msg := model.Init()()
	updated, _ := model.Update(msg)
	return updated.(Model), manager
}

func TestModelLoadsItems(t *testing.T) {
	model, _ := loadedModel(t)
	view := model.View()
	if !strings.Contains(view, "Download") || !strings.Contains(view, "Documents") {
		t.Errorf("View 缺少目录项：%q", view)
	}
	if !strings.Contains(view, "TruxToolbox") || !strings.Contains(view, "本地存储") {
		t.Errorf("View 缺少顶栏：%q", view)
	}
	if !strings.Contains(view, "esc 返回") {
		t.Errorf("View 缺少底栏：%q", view)
	}
}

func TestDeleteConfirmYes(t *testing.T) {
	model, manager := loadedModel(t)

	updated, _ := model.Update(keyRune('d'))
	model = updated.(Model)
	if !model.confirm {
		t.Fatal("按 d 应进入删除确认")
	}
	if view := model.View(); !strings.Contains(view, "确认从本地列表删除") {
		t.Errorf("确认弹窗缺失：%q", view)
	}

	updated, cmd := model.Update(keyRune('y'))
	model = updated.(Model)
	if cmd == nil {
		t.Fatal("y 应返回删除命令")
	}
	updated, _ = model.Update(cmd())
	model = updated.(Model)
	if len(manager.removedURI) != 1 || manager.removedURI[0] != "content://root/download" {
		t.Fatalf("removed = %v", manager.removedURI)
	}
	if strings.Contains(model.View(), "› Download") {
		t.Errorf("删除后不应再显示 Download：%q", model.View())
	}
	if !strings.Contains(model.status, "系统授权仍保留") {
		t.Errorf("status = %q，应提示系统授权保留", model.status)
	}
}

func TestDeleteConfirmNo(t *testing.T) {
	model, manager := loadedModel(t)
	updated, _ := model.Update(keyRune('d'))
	model = updated.(Model)
	updated, _ = model.Update(keyRune('n'))
	model = updated.(Model)
	if model.confirm {
		t.Error("n 应取消确认")
	}
	if len(manager.removedURI) != 0 {
		t.Errorf("取消后不应删除：%v", manager.removedURI)
	}
	if !strings.Contains(model.status, "已取消删除") {
		t.Errorf("status = %q", model.status)
	}
}

func TestAddRowEnter(t *testing.T) {
	model, manager := loadedModel(t)
	manager.addEntry = saf.StoredDir{Name: "Photos", URI: "content://root/photos"}

	// 移动到「＋ 添加目录」行（items 有两项 → 光标 2）。
	updated, _ := model.Update(tea.KeyMsg{Type: tea.KeyDown})
	model = updated.(Model)
	updated, _ = model.Update(tea.KeyMsg{Type: tea.KeyDown})
	model = updated.(Model)
	updated, cmd := model.Update(tea.KeyMsg{Type: tea.KeyEnter})
	model = updated.(Model)
	if cmd == nil {
		t.Fatal("Enter 添加行应返回命令")
	}
	updated, _ = model.Update(cmd())
	model = updated.(Model)
	if !manager.added {
		t.Error("未调用 Add")
	}
	if len(model.items) != 3 || model.items[2].Name != "Photos" {
		t.Fatalf("items = %+v", model.items)
	}
	if !strings.Contains(model.status, "已添加") {
		t.Errorf("status = %q", model.status)
	}
}

func TestAddCanceled(t *testing.T) {
	model, manager := loadedModel(t)
	manager.addEntry = saf.StoredDir{}
	manager.addErr = saf.ErrCanceled
	updated, _ := model.Update(tea.KeyMsg{Type: tea.KeyDown})
	model = updated.(Model)
	updated, _ = model.Update(tea.KeyMsg{Type: tea.KeyDown})
	model = updated.(Model)
	updated, cmd := model.Update(tea.KeyMsg{Type: tea.KeyEnter})
	model = updated.(Model)
	updated, _ = model.Update(cmd())
	model = updated.(Model)
	if !strings.Contains(model.status, "已取消") || model.err != nil {
		t.Errorf("status=%q err=%v", model.status, model.err)
	}
}

func TestUnavailableShowsError(t *testing.T) {
	manager := &fakeManager{available: false}
	model := New(context.Background(), manager)
	msg := model.Init()()
	updated, _ := model.Update(msg)
	model = updated.(Model)
	if model.err == nil || !strings.Contains(model.err.Error(), "termux-api") {
		t.Fatalf("err = %v", model.err)
	}
}

func TestEscQuits(t *testing.T) {
	model, _ := loadedModel(t)
	updated, cmd := model.Update(tea.KeyMsg{Type: tea.KeyEsc})
	model = updated.(Model)
	if !model.done || cmd == nil {
		t.Fatalf("Esc 应退出：done=%v cmd=%v", model.done, cmd)
	}
	if _, ok := cmd().(tea.QuitMsg); !ok {
		t.Errorf("cmd() = %T，期望 tea.QuitMsg", cmd())
	}
}

func TestWindowResizeAndTruncate(t *testing.T) {
	model, _ := loadedModel(t)
	updated, _ := model.Update(tea.WindowSizeMsg{Width: 30, Height: 12})
	model = updated.(Model)
	if model.width != 30 || model.height != 12 {
		t.Fatalf("size = %dx%d", model.width, model.height)
	}
	if got := truncate("中文中文中文中文", 6); lipglossWidth(got) > 6 {
		t.Errorf("truncate 超宽：%q", got)
	}
}

// lipglossWidth 是测试内的小工具，避免直接依赖 lipgloss 细节。
func lipglossWidth(text string) int {
	width := 0
	for _, r := range text {
		if r == '…' {
			width++
			continue
		}
		if r > 0x2E80 {
			width += 2
		} else {
			width++
		}
	}
	return width
}
