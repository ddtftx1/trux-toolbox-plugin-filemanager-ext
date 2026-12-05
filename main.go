// filemanager-ext 是 TruxToolbox 的「文件扩展」附加包入口。
//
// 支持两种模式（主包 PACKAGING 4 节 + 4.4 PK-23 / P-EXT-02）：
//   - 交互模式（argv 无 --op）：打开 /dev/tty 画行式菜单（手工调试/旧行为）；
//   - 融合模式（argv 带 --op）：无交互执行 unpack/pack/hash，stdout 只输出最后一行
//     JSON；--op storage 例外，允许打开 /dev/tty 进入 SAF 界面。
//
// 两种模式都必须先读 stdin 的一行请求 JSON，退出前向 stdout 输出结果行；进程退出码
// 0 成功 / 1 失败。
package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/ddtftx1/trux-toolbox-plugin-filemanager-ext/internal/app"
	"github.com/ddtftx1/trux-toolbox-plugin-filemanager-ext/internal/execx"
	"github.com/ddtftx1/trux-toolbox-plugin-filemanager-ext/internal/fusion"
	"github.com/ddtftx1/trux-toolbox-plugin-filemanager-ext/internal/protocol"
	"github.com/ddtftx1/trux-toolbox-plugin-filemanager-ext/internal/saf"
	"github.com/ddtftx1/trux-toolbox-plugin-filemanager-ext/internal/storageui"
	"github.com/ddtftx1/trux-toolbox-plugin-filemanager-ext/internal/ui"
)

// version 是包版本（与 manifest.json 保持一致）。
const version = "0.3.0"

// ttyPath 是交互界面使用的终端设备；主包已把真实终端交给附加包。
const ttyPath = "/dev/tty"

// openTTYFunc 可被测试替换，避免依赖真实 /dev/tty。
var openTTYFunc = openTTY

// commandRunner / userHomeDir 可被测试替换，便于不依赖真实 termux-api/HOME。
var (
	commandRunner execx.Runner = execx.OS{}
	userHomeDir                = os.UserHomeDir
)

func main() {
	os.Exit(runWith(os.Stdin, os.Stdout))
}

// runWith 执行附加包主流程，返回进程退出码；stdin/stdout 可注入以便测试。
func runWith(stdin io.Reader, stdout io.Writer) int {
	emitter := &emitter{out: stdout}

	request, err := protocol.ReadRequest(stdin)
	if err != nil {
		emitter.finish(protocol.Failure("请求无效：" + err.Error()))
		return 1
	}

	// 融合模式：有 --op 就不进交互菜单、不打印任何非 JSON 行。
	if fusion.HasOp(request.Argv) {
		return runFusion(request, emitter)
	}
	return runInteractive(request, emitter)
}

// runFusion 执行无交互的融合模式任务（storage 走交互终端路径）。
func runFusion(request protocol.Request, emitter *emitter) int {
	args, err := fusion.Parse(request.Argv)
	if err != nil {
		emitter.finish(protocol.Failure(err.Error()))
		return 1
	}
	if args.Op == fusion.OpStorage {
		// --op storage 允许拿 TTY 画 SAF 界面（PACKAGING 4.4）。
		return runStorage(request, emitter, args.NoTUI)
	}

	installNoTTYSignalHandler(emitter)
	ctx := context.Background()
	var response protocol.Response
	if fusion.IsSAFOp(args.Op) {
		home, _ := userHomeDir()
		mode := saf.DetectMode(ctx, commandRunner)
		client := saf.NewWithMode(commandRunner, home, mode)
		response = fusion.ExecuteSAF(ctx, client, args)
	} else {
		response = fusion.Execute(ctx, commandRunner, args)
	}
	emitter.finish(response)
	if response.OK {
		return 0
	}
	return 1
}

// runInteractive 是旧的交互菜单模式（argv 无 --op，手工调试用）。
func runInteractive(request protocol.Request, emitter *emitter) int {
	tty, err := openTTYFunc()
	if err != nil {
		emitter.finish(protocol.Failure("无法打开 /dev/tty：" + err.Error()))
		return 1
	}
	defer func() { _ = tty.Close() }()

	application := newApplication(tty, request)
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

// runStorage 处理 --op storage：只进入本地存储（SAF）界面。
//
// P-EXT-04：默认用 bubbletea 管理界面；`--no-tui` 或 TERM 为空时降级为行式菜单
// （CI/脚本调试用）。
func runStorage(request protocol.Request, emitter *emitter, noTUI bool) int {
	tty, err := openTTYFunc()
	if err != nil {
		emitter.finish(protocol.Failure("无法打开 /dev/tty：" + err.Error()))
		return 1
	}
	defer func() { _ = tty.Close() }()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	installSignalHandler(tty, cancel, emitter)

	if !noTUI && strings.TrimSpace(os.Getenv("TERM")) != "" {
		home, _ := userHomeDir()
		mode := saf.DetectMode(ctx, commandRunner)
		client := saf.NewWithMode(commandRunner, home, mode)
		if err := storageui.Run(ctx, tty, storageui.ClientManager{Client: client}); err != nil {
			fmt.Fprintf(tty, "\n出错：%v\n", err)
			emitter.finish(protocol.Failure(err.Error()))
			return 1
		}
		emitter.finish(protocol.Success())
		return 0
	}

	application := newApplication(tty, request)
	if err := application.RunStorage(ctx); err != nil {
		fmt.Fprintf(tty, "\n出错：%v\n", err)
		emitter.finish(protocol.Failure(err.Error()))
		return 1
	}
	emitter.finish(protocol.Success())
	return 0
}

// openTTY 打开主包让出的真实终端。
func openTTY() (*os.File, error) {
	return os.OpenFile(ttyPath, os.O_RDWR, 0)
}

// newApplication 构造交互 App（交互菜单与 --op storage 共用）。
func newApplication(tty *os.File, request protocol.Request) *app.App {
	home, _ := userHomeDir()
	session := ui.New(tty, tty)
	session.Printf("文件扩展 v%s\n", version)
	return app.New(session, app.Options{
		Runner:  commandRunner,
		HomeDir: home,
		Now:     time.Now,
		Context: request.Context,
	})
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

// installNoTTYSignalHandler 用于无交互模式：没有终端可恢复，只保证输出结果行。
func installNoTTYSignalHandler(emitter *emitter) {
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM)
	go func() {
		<-signals
		if emitter.finish(protocol.Failure("操作已取消")) {
			os.Exit(1)
		}
		os.Exit(0)
	}()
}
