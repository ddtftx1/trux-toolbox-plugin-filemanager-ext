# CHG-008：本地存储（SAF via termux-api）

| 字段 | 值 |
|---|---|
| 编号 | CHG-008 |
| 日期 | 2026-12-05 |
| 状态 | **已拍板** |
| 来源 | 用户：添加本地存储，调系统文件管理，参照 MT 管理器 |
| 影响 | 新 `internal/ls` 包、主菜单 MM-01、`internal/files` 选择模式 |

## 一、结论先行

**不需要 companion APK。** 我最初判断「纯 Go 无法用 SAF，必须写 Java 组件」是错的——`termux-api` 包已经提供了整套 `termux-saf-*` 命令：

```
termux-saf-managedir  授权（弹 DocumentsUI 选目录）
termux-saf-dirs       已授权目录列表
termux-saf-ls         列目录（JSON）
termux-saf-stat       单条详情（JSON）
termux-saf-read       读（stdout）
termux-saf-write      覆盖写（stdin）
termux-saf-create     新建文件
termux-saf-mkdir      新建目录
termux-saf-rm         删除
```

主包只需 `os/exec` + `encoding/json`。

## 二、本机实测（2026-12-05 19:26–19:28）

环境：Termux:API app **0.53.0** / termux-api **0.60.1** / Termux **0.119.0-beta.3** / Android 12 (SDK 31)

| 测试 | 结果 |
|---|---|
| `command -v termux-storage-get` | 存在 |
| `ls /storage/emulated/0/Android/data` | **Permission denied**（Android 11+ 屏蔽） |
| `termux-saf-managedir` | ✅ 弹窗出现，返回 `content://com.ai.assistance.operit.documents.ubuntu/tree/%2F` |
| `termux-saf-dirs` | ✅ `[{"name":"ubuntu","type":"vnd.android.document/directory","uri":".../document/%2F","last_modified":1795358911000}]` |
| `termux-saf-ls` | ✅ 返回子项数组 |
| `termux-saf-stat` | ✅ 单条 JSON |
| `termux-saf-rm <不存在>` | 退出码 **2** |

**JSON 字段**：`name` / `type` / `uri` / `last_modified`（epoch 毫秒）/ `length`（仅文件，目录无此字段）

## 三、两个必须处理的坑（实测踩到）

### 坑 1：stderr 噪声

每次调用都会打印：

```
Unsupported argument type: --el api_server_starttime <n>
```

这是客户端 0.60.1 与 app 0.53.0 对 `extra long` 类型的协商差异。**不影响功能**。
→ 判定成败只看 **stdout + exit code**，绝不能把 stderr 非空当失败。

### 坑 2：后台调用 managedir 弹不出来

第一尝试用 `nohup ... &` 后台跑，选择器没出现（Android 10+ 禁止后台启动 Activity）。
改用**前台 PTY** 后正常弹出。
→ 必须在 Termux 前台运行，超时给 180s。

### 坑 3（操作失误，非 bug）

我在 dialog 等待中按了 Ctrl+C，随后通知栏出现三条：

```
java.io.IOException: Connection refused
  at ResultReturner.returnData
  at DialogAPI$DialogActivity.postResult
```

时间戳都是 `11:28:20`——正是 Ctrl+C 那一刻。客户端退出后 app 回传结果连不上 socket。
→ 超时给足，不主动杀进程。

## 四、能力边界（写进 SPEC LS 章）

| 操作 | 支持 |
|---|---|
| 浏览 / 排序 / 详情 | ✅ |
| 新建文件 / 目录 | ✅ |
| 删除 | ✅ |
| 打开（拷到 `$TMPDIR` 再开） | ✅ |
| **重命名** | ❌ 无 rename 命令，灰显 |
| **压缩 / 解压到该路径** | ❌ 需要 `open(2)`，灰显提示先复制到本地 |
| 撤销授权 | ❌ 无 release 命令，只能到系统设置关 |

## 五、实现要点

1. 新包 `internal/ls`：封装 `termux-saf-*` 调用，输出结构化 `Entry{Name, URI, IsDir, Size, ModTime}`。
2. 所有调用 `cmd.Output()` 只取 stdout；`cmd.Stderr` 丢弃（或仅在 debug 记录）。
3. `timeout` 统一封装：普通操作 20s，`managedir` 180s。
4. `internal/files` 的 FM-15 选择模式需要支持 `saf://` 前缀的虚拟路径。
5. 本地列表 `~/.config/trux-toolbox/storage.json` 只存显示名 + URI + 添加时间；**与系统授权不是一回事**。
6. 权限列必须显示 `—`，不能伪造 POSIX 权限位。

## 六、验收（真机）

| # | 用例 | 期望 |
|---|---|---|
| 1 | 本地存储 → `a` | 弹出系统文件选择器 |
| 2 | 选一个目录 → 使用此文件夹 | 列表出现该目录 |
| 3 | `Enter` 进入 | 正确列出子项，中文名不乱码 |
| 4 | 目录条目的大小列 | 显示 `—`，不是 0 或 4.0K |
| 5 | 权限列 | 显示 `—` |
| 6 | 打开一个 .txt | 拷到本地后正常打开 |
| 7 | 新建目录 | 系统文件管理器里能看到 |
| 8 | 删除 | 成功；删不存在返回 2 并提示 |
| 9 | 操作菜单里的「重命名」 | 灰显 |
| 10 | 操作菜单里的「压缩」 | 灰显 + 提示先复制到本地 |
| 11 | `d` 移除 | 从列表消失，但系统设置里授权仍在（提示文案正确） |
| 12 | 后台运行（非前台）时按 `a` | 给出「需要 Termux 在前台」提示，不静默挂死 |