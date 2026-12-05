// filemanager-ext 是 TruxToolbox 的「文件扩展」附加包入口。
//
// 协议（主包 docs/PACKAGING.md 第 4 节）：
//   - 从 stdin 读一行请求 JSON（随后 stdin 关闭）；
//   - UI 必须打开 /dev/tty（stdin 已被请求占用）；
//   - 退出前向 stdout 输出最后一行 JSON 结果；进程退出码 0 成功 / 1 失败。
package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/ddtftx1/trux-toolbox-plugin-filemanager-ext/internal/app"
	"github.com/ddtftx1/trux-toolbox-plugin-filemanager-ext/internal/execx"
	"github.com/ddtftx1/trux-toolbox-plugin-filemanager-ext/internal/protocol"
	"github.com/ddtftx1/trux-toolbox-plugin-filemanager-ext/internal/ui"
)

// version 是包版本（与 manifest.json 保持一致）。
const version = "0.1.1"

// ttyPath 是交互界面使用的终端设备；主包已把真实终端交给附加包。
const ttyPath = "/dev/tty"

func main() {
	os.Exit(run())
}

// run 执行附加包主流程，返回进程退出码。
func run() int {
	emitter := &emitter{out: os.Stdout}

	request, err := protocol.ReadRequest(os.Stdin)
	if err != nil {
		emitter.finish(protocol.Failure("请求无效：" + err.Error()))
		return 1
	}

	tty, err := os.OpenFile(ttyPath, os.O_RDWR, 0)
	if err != nil {
		// 打不开 /dev/tty 也必须给出结果行（不静默退出）。
		emitter.finish(protocol.Failure("无法打开 /dev/tty：" + err.Error()))
		return 1
	}
	defer func() { _ = tty.Close() }()

	home, _ := os.UserHomeDir()
	session := ui.New(tty, tty)
	session.Printf("文件扩展 v%s\n", version)
	application := app.New(session, app.Options{
		Runner:  execx.OS{},
		HomeDir: home,
		Now:     time.Now,
		Context: request.Context,
	})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	installSignalHandler(tty, cancel, emitter)

	if err := application.Run(ctx); err != nil {
		fmt.Fprintf(tty, "\n出错：%v\n", err)
		emitter.finish(protocol.Failure(err.Error()))
		return 1
	}
	emitter.finish(protocol.Success())
	return 0
}

// emitter 保证结果行只写一次（正常退出与 Ctrl+C 竞争时不会重复/丢失）。
type emitter struct {
	mu   sync.Mutex
	done bool
	out  io.Writer
}

// finish 写结果行；返回是否是本次调用写入的（false 表示已经写过）。
func (e *emitter) finish(resp protocol.Response) bool {
	e.mu.Lock()
	if e.done {
		e.mu.Unlock()
		return false
	}
	e.done = true
	e.mu.Unlock()

	_ = protocol.WriteResponse(e.out, resp)
	if file, ok := e.out.(*os.File); ok {
		_ = file.Sync()
	}
	return true
}

// installSignalHandler 捕获 Ctrl+C/SIGTERM：尽力恢复终端显示（本包是行式 UI，无 raw
// mode），输出结果行后退出，避免主包只看到「被信号杀死且无结果行」。
func installSignalHandler(tty *os.File, cancel context.CancelFunc, emitter *emitter) {
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM)
	go func() {
		<-signals
		cancel()
		fmt.Fprint(tty, "\n")
		if emitter.finish(protocol.Failure("操作已取消")) {
			os.Exit(1)
		}
		os.Exit(0)
	}()
}
