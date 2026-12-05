# P-EXT-04：SAF 服务化 + UI 统一为 bubbletea

> 前置：P-EXT-02（融合模式）已完成，P-EXT-03（capability 拆 ops）可一并做。
> 主包契约：**SPEC 第 17 章 V-06**、**PACKAGING 4.5（PK-24）**。
> 主包侧会以 `--op saf-*` 无交互调用本包 —— **这是本轮最重要的交付**。

## 1 两个问题

| 问题 | 现状 | 期望 |
|---|---|---|
| 本地存储无法被文件管理器使用 | 只能主菜单进去自己画界面 | 提供 `saf-*` 无交互服务，主包把 `saf:/` 当普通路径用 |
| 界面不是 TUI | 行式菜单（打数字 + 回车） | bubbletea + lipgloss，与主包同款 |

## 2 任务 A：实现 `saf-*` 无交互服务（优先）

### 2.1 argv 与输出（严格对齐 PK-24）

| argv | `data` 字段 |
|---|---|
| `--op saf-roots` | `{"roots":[{"label":"Download","uri":"content://..."}]}` |
| `--op saf-list --path saf:/Download` | `{"entries":[{"name":"a.txt","dir":false,"size":123,"mtime":1700000000}]}` |
| `--op saf-read --src saf:/D/a.txt --dest /abs/x` | `{}` |
| `--op saf-write --src /abs/x --dest saf:/D/a.txt` | `{}` |
| `--op saf-mkdir --path saf:/D/new` | `{}` |
| `--op saf-rm --path saf:/D/a.txt` | `{}` |

### 2.2 路径解析

```
saf:/Download/a.txt        → root=Download, sub=/a.txt
saf:/                      → 根（只有 saf-roots 用）
```

- 插件内部把 `label` ↔ `content://...` 映射表存自己配置里（主包不接触 URI，V-11）
- **`label` 重名**：添加时自动加后缀 `Download (2)`，并持久化

### 2.3 底层命令

现在用的是 `termux-saf-managedir` 系列。**先探测真实输出格式再写代码**：

```
termux-saf-managedir dirs
termux-saf-managedir ls <uri>
termux-saf-managedir read <uri>      # 输出到 stdout
termux-saf-managedir write <uri> <file>
termux-saf-managedir mkdir <uri>
termux-saf-managedir rm <uri>
```

> 本机实际可用子命令以 `termux-saf-managedir help` 为准；
> 若 `ls` 只输出名称不输出 size/mtime，则 `size` 填 0、`mtime` 填 0，**不要编造**。

### 2.4 硬约束

1. `saf-*` 模式 **stdout 只有结果行**，不碰 `/dev/tty`
2. 失败必须 `ok:false` + `error`（中文一句），不得 panic
3. URI 失效 → `error` 含「需重新授权」
4. `saf-rm` 对目录**递归删除**
5. 单文件 >100MB 的 read/write 要能流式处理（不要一次性 `ReadFile` 进内存）

## 3 任务 B：UI 统一为 bubbletea

### 3.1 替换范围

| 屏 | 现在 | 改后 |
|---|---|---|
| 已添加目录列表 | 行式菜单 | bubbletea 列表，键位与主包文件管理器一致 |
| 添加目录（调系统选择器） | 数字项 | 列表项 + 确认 |
| 删除确认 | 文字提示 | 与主包 FM-06 同款的弹窗（`y/Enter` 确认，`n/Esc` 取消） |

### 3.2 复用主包观感

| 元素 | 规格 |
|---|---|
| 顶栏 1 行 | `TruxToolbox 本地存储` + 右侧当前操作 |
| 底栏 1 行 | `⏎ 添加/进入  d 删除  esc 返回` |
| 颜色 | 与主包一致（主色/灰显/错误红） |
| 键位 | `↑↓` 移动、`Enter` 确认、`Esc` 返回、`q` 退出 |

> 依赖：`github.com/charmbracelet/bubbletea` + `lipgloss`（与主包同版本）。

### 3.3 保留行式菜单的降级路径

若 `TERM` 为空或 `--no-tui`：退回行式菜单。理由：CI / 脚本调试。

## 4 任务 C：顺手把 P-EXT-03 做了

capabilities 拆两条（unpack 23 项 / pack 12 项），详见 `P-EXT-03-capability-split.md`。
版本一并升到 **0.3.0**。

## 5 测试要求

| 类型 | 必测 |
|---|---|
| 单测 | 路径解析：`saf:/D/a.txt`、`saf:/D`、`saf:/`、非法 `saf:foo` |
| 单测 | `saf-roots` 空列表 → `ok:true` + `roots:[]` |
| 单测 | `saf-list` fake 底层输出 → entries 字段正确 |
| 单测 | `saf-rm` 目录 → 底层收到递归删除参数 |
| 单测 | 失败路径 → `ok:false`，stdout 仍只有一行
| 单测 | TUI 模型：`d` 弹确认、`y` 删除、`n` 取消 |
| 回归 | 现有 82 PASS 继续保持绿 |

## 6 完成定义

- [ ] `echo '{"schema":1,"op":"invoke","argv":["--op","saf-roots"]}' | filemanager-ext` 返回 `ok:true` + `roots`
- [ ] 主包位置屏进入 `本地存储` 能看到已添加目录
- [ ] 在 `saf:/Download` 能看文件、复制到 `~/` 成功
- [ ] `--op storage` 进去是 bubbletea 界面，与主包观感一致
- [ ] 版本 0.3.0，tag `v0.3.0`（**不动** `v0.2.0`）
- [ ] 构建 `GOOS=android`
