# FIX-02 — 主包热修：deb 附加包删除 + zip 解压权限

> 工作目录：`~/工作区集合/termux工具箱/trux-toolbox-core/`
> 前置：先读 `bugs/BUG-016-pkg-uninstall-missing-y.md` 与 `bugs/BUG-017-zip-umask-perm.md`（含实测证据）。
> 这两份缺陷是**外部复审在真机上实测出来的**，不是推测。

---

## 0. 铁律

| # | 要求 |
|---|---|
| A-13 | **禁止修改 `docs/`**。本轮不需要改 spec。 |
| A-15 | `gofmt -l .` 空、`go vet ./...` 空、`go test ./...` 全绿 |
| A-18 | **必须分别在 `umask 022` 和 `umask 077` 下各跑一遍 `go test ./...`**，两遍都要全绿，并把两段原始终端输出贴出来 |
| A-19 | 不得用「把测试里的断言改成 600」来让它变绿 |
| A-20 | 不得删除或弱化既有测试 |

> A-18 是本轮的重点。上一轮声称「12 包全绿」，但在本机 umask=0077 下 `TestExtractZipBasic` 是红的——说明那轮跑测试时 umask 被改过或换了环境。本轮不接受这种情况。

---

## 1. 任务 A（P1）：deb 附加包删不掉

### 改动

`internal/app/packmanager.go:313` 附近：

```go
// 之前
output, err := m.opts.RunCommand(ctx, "pkg", "uninstall", debName)

// 之后
output, err := m.opts.RunCommand(ctx, "pkg", "uninstall", "-y", debName)
```

### 连带要求

1. **确认框文案同步**：`internal/app/strings.go`（或文案所在处）里生成删除命令展示的那一段，必须输出 `pkg uninstall -y <包名>`，与真正执行的命令**逐字一致**（SPEC PN-06）。
2. 只改这一处调用。不要顺手把 `pkg` 换成 `apt-get`、不要加 `--purge`。
3. `pkg uninstall` 之外的 `pkg` 调用（如果有 install 相关）本轮不动。

### 测试（必须）

| 测试 | 断言内容 |
|---|---|
| `TestDeleteCommandPassesYesFlag` | 注入的 `RunCommand` 收到的参数切片**等于** `["pkg","uninstall","-y","<debName>"]`（顺序也要一致） |
| `TestDeleteConfirmTextHasYesFlag` | 确认框文案中包含子串 `pkg uninstall -y` |

---

## 2. 任务 B（P2）：zip 解压权限被 umask 削减

### 改动

`internal/archive/zip.go` 的 `writeZipFile`（line 199 附近）：

```go
if _, err := copyWithContext(ctx, writer, src); err != nil {
    out.Close()
    return err
}
if err := out.Close(); err != nil {
    return err
}
// 新增：OpenFile 的 perm 会被 umask 削减，Chmod 不会
return os.Chmod(target, mode)
```

目录那条路径**已经**有 `os.Chmod` 补正（line 92），不用动。

### 必须确认的点

- `mode` 变量必须是**已经算好默认值**之后的那个（`0` 时回退到 `defaultFileMode`），不能是原始的 `f.Mode().Perm()`
- 只修 zip。`.tar`/`.tar.gz`/`.7z`/`.rar` 走外部二进制，不归本任务
- `os.Chmod` 失败要**返回错误**，不能忽略（静黐失败会让用户以为成功了）

### 测试（必须）

```go
func TestExtractZipRespectsModeUnderUmask(t *testing.T) {
    old := syscall.Umask(0o077)
    defer syscall.Umask(old)
    // 解压一个 perm=0 的 zip 条目
    // 断言最终权限 == 0644（而不是 0600）
}
```

- 该测试**禁止** `t.Parallel()`（`syscall.Umask` 是进程级状态）
- 额外补一个目录用例：umask 077 下目录仍是 0755
- 原有 `TestExtractZipBasic` **不得修改断言**，它在本机 umask 077 下应该从此变绿

---

## 3. 任务 C（可选，P3）：`argv` 空切片

实测请求体里无参时 `argv` 序列化为 `null`：

```json
{"schema":1,"op":"invoke","argv":null,...}
```

文档写的是「可能为空数组」。严格 JSON 消费者（如 Python 的 `for arg in argv` 遇 `None` 会抛 TypeError）会崩。

修法：构造 `Request` 时把 `Argv` 初始化为 `[]string{}` 而不是 `nil`。

可以本一轮一起做（一行），也可以不做。做了要加测试：`TestRequestArgvEmptyArray`，断言 `"argv":[]` 而非 `"argv":null`。

---

## 4. 交付要求

### 4-1 必跑并贴原始输出

```sh
# 第一遍：默认 umask
umask
go test -count=1 ./...

# 第二遍：强制 077（C-18 关键）
(umask 077; umask; go test -count=1 ./...)

# 第三遍：强制 022（反向确认）
(umask 022; umask; go test -count=1 ./...)
```

三遍都要全绿。**任何一遍红都不算交付。**

### 4-2 真机验收（你在设备上做）

**任务 A**：

```sh
# 1. 造一个只装 packs/test/ 的空壳插件 deb
# 2. dpkg -i 装上
# 3. TUI：其他 → 附加包管理 → 选中它 → d → 确认
# 4. 期望：包目录消失、dpkg -l | grep <包名> 为空、屏内提示成功、不出现 Abort.
```

**任务 B**：

```sh
umask 077
# TUI 解压一个 .zip 到 $HOME
ls -l   # 期望 -rw-r--r--
```

### 4-3 交付说明必须写

1. `git diff --stat`
2. 三遍 go test 的**原始尾行**（不是「已通过」）
3. 一句「本轮我漏了什么 / 我拿不准什么」
4. 故意列出：你是否改过测试断言（应为「否」）

---

## 5. 不要做的

- ❌ 不要改 `docs/`
- ❌ 不要把 `TestExtractZipBasic` 的 `0644` 改成 `0600` 变绿
- ❌ 不要给所有 `os.OpenFile` 都加 Chmod（只改 zip 解压那一路）
- ❌ 不要动附加包管理界面布局（那是 O-2/O-3，本轮不管）
- ❌ 不要为了 umask 测试去改 `main.go` 的 umask（程序不应改用户 umask）

---

## 6. 交付后我会验什么

| # | 验法 |
|---|---|
| 1 | 读 `git diff`，确认只动了 packmanager + 文案 + zip.go + 测试 |
| 2 | 自己跑 `(umask 077; go test ./...)`，必须绿 |
| 3 | 造假 deb 装上，TUI 删一次，确认 dpkg 记录清空 |
| 4 | `grep -rn 'os.Chmod' internal/archive/zip.go` 有新增 |
| 5 | 确认 `TestExtractZipBasic` 的 `0o644` 断言**仍在**（未被降级） |
