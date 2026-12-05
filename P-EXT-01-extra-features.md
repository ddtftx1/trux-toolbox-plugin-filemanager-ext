# P-EXT-01：文件扩展附加包——三项功能落地提示词

> 目标包：`trux-toolbox-plugin-filemanager-ext`（manifest `name: filemanager-ext`）
> 主包对应事实源：`../trux-toolbox-core/docs/PACKAGING.md`（协议）、`docs/SPEC.md`（AR / VF / PK）
> **主包仓库不改**。本包只写 code + manifest + deb 封装。

## 0 先读

1. `../trux-toolbox-core/docs/PACKAGING.md` 第 4 节 — manifest 字段、JSON over stdio 协议、PK-18~PK-22
2. `../trux-toolbox-core/docs/PACKAGING.md` **PK-12 / L-4** — 附加包可以自己画全屏 TUI（主包用 `tea.ExecProcess` 让出真实终端）
3. 本目录 `CHG-EXT-001-archive-formats.md`、`CHG-EXT-002-local-storage.md`
4. `../trux-toolbox-core/docs/SPEC.md` — 读懂主包 AR 为何只有 4 种、VF 为何只有 SHA-256

## 1 本包要交付的三项

| # | 功能 | 入口 | 依赖 |
|---|---|---|---|
| 1 | **扩展归档格式**解压/压缩 | 主菜单独立栏目 + 文件管理器「扩展…」 | `7zz` `unrar` `tar` `bzip2` `xz` `zstd` `lz4` |
| 2 | **扩展校验算法**（MD5 / SHA-1 / SHA-512） | 主菜单独立栏目 | 无（Go 标准库） |
| 3 | **本地存储**（SAF） | 主菜单独立栏目 | `termux-saf-*`（termux-api） |

> 三项都是**纯 Go + 系统命令**，不引入新语言运行时，但因定位在附加包，不得刷回主包。

## 2 关键协议事实（别自作主张）

| 项 | 事实 |
|---|---|
| 入口 | manifest `extra_menu: true` → 主菜单一级独立栏目 |
| 前端交互 | 主包把**真实 TTY** 交给本包（`tea.ExecProcess`），本包可以自己画全屏 TUI、自己处理 raw mode |
| 退出约束 | **退出前必须输出最后一行 JSON 结果行**（PK-12） |
| 终端恢复 | 必须自己恢复终端状态（raw mode / 光标 / 清屏），否则主包重绘错乱（L-4） |
| 不装 bin | 不得往 `$PREFIX/bin` 装任何命令 |
| 安装位置 | deb 只允许写 `share/trux-toolbox/packs/filemanager-ext/` |

## 3 任务拆分

### 任务 1：扩展归档格式

支持矩阵见 `CHG-EXT-001` 第一节。要点：

- `.tar.bz2` / `.tar.xz` / `.tar.zst` **必须最长后缀优先匹配**（否则被当成单文件处理）
- 单文件 `gz`/`bz2`/`xz`/`zst`/`lz4` 压缩产出的是单文件流，解压输出名 = 去扩展名
- `cab` `iso` `arj` `lzh` `cpio` `xar` `wim` `rpm` `deb` 全部走 `7zz x`
- **`rar` 只解不压**（RARLAB 无 Linux ARM CLI，见主包 AR-07）
- 缺工具：manifest `requires` 里声明，主包会灰显；**本包不自己跑 `pkg install`**

### 任务 2：扩展校验算法

- 算法：MD5 / SHA-1 / SHA-512（SHA-256 主包已有，这里只补充其它三种）
- 粘贴期望值按长度自动识别：32→MD5、40→SHA-1、128→SHA-512
- 128 字符必须折行，不截断
- 大文件要可中断

### 任务 3：本地存储（SAF）

完整规格见 `CHG-EXT-002`（LS-01 ~ LS-12 编号保留，本包内有效）。要点复述：

- 命令：`termux-saf-managedir` / `dirs` / `ls` / `stat` / `read` / `write` / `create` / `mkdir` / `rm`
- **stderr 噪声** `Unsupported argument type: --el api_server_starttime <n>` → 忽略
- `managedir` 必须**前台**调用，超时 180s
- JSON 字段：`name` / `type` / `uri` / `last_modified`（毫秒）/ `length`（仅文件）
- 目录大小与权限列固定显示 `—`
- **不支持重命名**（无 rename 命令）、**不支持压缩解压到该路径**
- 移除授权 = 只删本地列表，系统授权保留在系统设置里

## 4 目录结构建议

```
trux-toolbox-plugin-filemanager-ext/
├── manifest.json
├── main.go
├── internal/saf/          # termux-saf-* 封装
├── internal/archivex/     # 扩展格式
├── internal/hashx/        # 扩展算法
├── bin/                   # 构建产物（entry 指向这里）
└── debian/
```

## 5 测试

- SAF：全部用 **fake 命令注入**（CI 无 termux-api）
- 必须覆盖：stderr 有噪声但 stdout 合法 → 成功；stdout 空 + exit 0 → 取消；`rm` 退出码 1 / 2 不同提示
- 归档：`.tar.zst` vs `.zst` 必须有独立用例
- 哈希：MD5 / SHA-1 / SHA-512 各一个已知向量；长度识别 32/40/128/63 四组

## 6 完成定义

- [ ] manifest 能被主包 `Scan()` 正确识别，主菜单出现独立栏目
- [ ] 退出时输出合法结果行，主包不报错
- [ ] 三项功能均在真机可跑
- [ ] 未往 `$PREFIX/bin` 装任何文件
