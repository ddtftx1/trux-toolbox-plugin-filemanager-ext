# M7 — 本地存储（SAF via termux-api）（CHG-008，仅主包）

> 前置：M0–M5 + FIX-01 + FIX-02 + CHG-006 已完成。
> 本包**纯 Go**：只 `os/exec` 调 `termux-saf-*`，不引入任何非 Go 依赖，因此属主包。

## 0 先读

1. `docs/SPEC.md` **第 17 章 本地存储（LS）** — LS-01 ～ LS-12（全部是硬约束）
2. `docs/KEYMAP.md` **K-LS** 两屏键位
3. `changes/CHG-008-local-storage-saf.md` — 实测数据 + 三个坑
4. `docs/SPEC.md` MM-01（主菜单已含「本地存储」）

## 1 三个必背的坑（实测踩过，别再踩）

| # | 现象 | 处理 |
|---|---|---|
| 1 | 每次调用 stderr 都有 `Unsupported argument type: --el api_server_starttime <n>` | **忽略**。只看 stdout + exit code |
| 2 | `nohup ... &` 后台调 `managedir` 弹不出选择器 | 必须**前台**调用；超时给 180s |
| 3 | 提前 Ctrl+C 会在通知栏报 `Connection refused` | 超时给足，**不主动杀进程** |

## 2 命令清单（全部已实测可用）

```
termux-saf-managedir              # 授权，返回 URI（空串=取消）
termux-saf-dirs                   # 已授权目录列表
termux-saf-ls <uri>               # 列子项（JSON 数组）
termux-saf-stat <uri>             # 单条（JSON object）
termux-saf-read <uri>             # 读，stdout
termux-saf-write <uri>            # 写，stdin（覆盖）
termux-saf-create <folder-uri> <name>
termux-saf-mkdir <parent-uri> <name>
termux-saf-rm <uri>               # 0 成功 / 1 删不掉 / 2 其它
```

## 3 任务

### 任务 A：新建 `internal/ls`

```go
type Entry struct {
    Name    string
    URI     string
    IsDir   bool
    Size    int64 // 仅文件；目录为 -1
    ModTime time.Time
}
```

1. `Dirs() ([]Entry, error)` → `termux-saf-dirs`
2. `List(uri string) ([]Entry, error)` → `termux-saf-ls`
3. `Add() (string, error)` → `termux-saf-managedir`（180s）
4. `Read(uri) ([]byte, error)` / `Write(uri, data)` / `Mkdir` / `Create` / `Remove`
5. **所有调用**：`cmd.Stderr = io.Discard`（或 debug 日志），超时用 `context.WithTimeout`
6. `Available() bool` → `executil.LookPath("termux-saf-ls")`

### 任务 B：两屏 UI

按 `K-LS` 实现列表屏 / 浏览屏。要点：

- 目录大小时显示 `—`（不是 0）
- 权限列显示 `—`（不得伪造 `rwxr-xr-x`）
- 路径栏显示 `saf://<显示名>/<相对路径>`
- 操作菜单中 `重命名`、`压缩`、`解压` 三项**灰显**
- `d` 移除只改 `~/.config/trux-toolbox/storage.json`，**不撤销系统授权**，提示文案见 LS-06

### 任务 C：接入文件管理器

- FM-15 选择模式需支持 `saf://` 虚拟路径
- 打开文件：`termux-saf-read` → `$TMPDIR/trux-saf/<随机>` → 交给预览/编辑器 → 若修改过再 `termux-saf-write` 回写

### 任务 D：依赖缺失

`Available()` 为 false → 主菜单「本地存储」灰显 + `Enter` 提示 `pkg install termux-api`（需同时安装 Termux:API app）。
按 CHG-007 的 AR-05 同款代装流程，**先 y/n 再执行**。

## 4 测试

- 全部用 **fake 命令注入**（参考 `executil` 注入方式），CI 环境没有 termux-api
- 必须覆盖：
  1. stderr 有噪声但 stdout 合法 → **成功**
  2. stdout 为空 + exit 0 → 视为取消
  3. `rm` 退出码 1 与 2 分别对应不同提示
  4. 目录条目无 `length` 字段 → `Size = -1`

## 5 真机验收

照 `CHG-008` 第六节 12 条逐条走。重点：

```sh
# 先手动确认命令可用
termux-saf-dirs
# 期望：[] 或已授权目录列表
```

## 6 完成定义

- [ ] `go test ./...` 全绿（含 fake 注入用例）
- [ ] 真机 12 条验收通过
- [ ] `ls /storage/emulated/0/Android/data` 仍被拒也能通过 SAF 访问（这是本功能的存在意义）
