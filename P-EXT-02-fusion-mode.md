# P-EXT-02：改造为「融合式」附加包（插件侧）

> 目标：本包不再出现在主菜单 / 文件管理器「扩展…」，**只能在「附加包管理」里看到它**。
> 它的能力直接叠加进主包的「校验文件」「解压缩文件」，用户感知不到包的存在。
> 主包契约：`../trux-toolbox-core/docs/PACKAGING.md` **4.4（PK-23）**。

## 0 现状（要改掉的）

| 现状 | 问题 |
|---|---|
| `manifest.json` 里 `extra_menu: true` | 主菜单多一个「文件扩展」栏目 |
| `accepts` 列了 20 项后缀 | 文件管理器「扩展…」多一项 |
| 入口只有交互菜单（`Run` 循环） | 主包无法无交互调用 |

## 1 任务 A：manifest 改造

```json
{
  "schema": 1,
  "name": "filemanager-ext",
  "display": "文件扩展",
  "version": "0.2.0",
  "entry": "bin/filemanager-ext",
  "args": [],
  "timeout_sec": 300,
  "order": 100,
  "requires": ["7zz", "unrar", "tar"],
  "accepts": [],
  "extra_menu": false,
  "summary": "扩展格式解压、MD5/SHA 校验与本地存储",
  "capabilities": [
    {
      "kind": "archive",
      "ops": ["unpack", "pack"],
      "formats": [".tar", ".tar.bz2", ".tbz2", ".tbz", ".tar.xz", ".txz",
                  ".tar.zst", ".tzst", ".gz", ".bz2", ".xz", ".zst", ".lz4",
                  ".cab", ".iso", ".arj", ".lzh", ".lha", ".cpio", ".xar",
                  ".wim", ".rpm", ".deb"]
    },
    { "kind": "hash", "algos": ["MD5", "SHA-1", "SHA-512"] },
    { "kind": "storage" }
  ]
}
```

要点：

- `accepts` **清空**，`extra_menu` **改 false**（MM-01 硬约束）
- `formats` 里 **不得**出现 `.zip` / `.7z` / `.tar.gz` / `.rar`（主包内置）
- `algos` 里 **不得**出现 `SHA-256`（主包内置）

## 2 任务 B：入口支持无交互模式

`main.go` 当前只读请求后直接进 `app.Run()` 交互循环。改成：

```
读请求 → 解析 argv →
  有 --op ？
    是 → 执行对应无交互任务，输出结果行，退出（不碰 /dev/tty）
    否 → 保留现有交互菜单（仅 --op storage 与调试用）
```

### argv 契约

| argv | 行为 | stdout 最后一行 |
|---|---|---|
| `--op unpack --src <abs> --dest <abs>` | 解压，**不弹任何交互** | `{"schema":1,"ok":true,"exit":0}` |
| `--op pack --src <abs> --dest <abs>` | 压缩 | 同上 |
| `--op hash --algo MD5 --src <abs>` | 算哈希 | `+ "data":{"algo":"MD5","value":"..."}` |
| `--op storage` | 进入现有 SAF 交互界面（**要 /dev/tty**） | 同上 |
| 无 `--op` | 现有交互菜单（建议保留，便于手工调试） | 同上 |

### 硬约束

1. **无交互模式下 stdout 只允许输出结果 JSON 一行**（不得打菜单、不得 ANSI）
2. 错误也必须给结果行：`{"schema":1,"ok":false,"error":"中文一句话","exit":1}`
3. 无交互模式**不得打开 `/dev/tty`**（主包没给）
4. 路径参数必须是绝对路径；相对路径 → 报错
5. 目标已存在 → 直接覆盖（主包已做过覆盖确认），**不再二次询问**

## 3 任务 C：错误文案要可读

解压失败时 `error` 字段必须能直接给用户看：

| 情况 | error |
|---|---|
| 缺工具 | `缺少 zstd，请执行 pkg install zstd` |
| 格式不支持 | `不支持的文件格式：.foo` |
| 源不存在 | `源文件不存在` |
| 工具返回非 0 | 工具 stderr 最后一行（截 200 字符） |

## 4 任务 D：构建（已修，勿回退）

```sh
CGO_ENABLED=0 GOOS=android GOARCH=arm64 go build -trimpath -ldflags="-s -w" -o bin/filemanager-ext .
```

`GOOS=linux` 会让真机解压直接 SIGSYS 崩溃（见 `CHG-EXT-003` / `BUILD-TARGET.md`）。
自检：`go version -m bin/filemanager-ext | grep GOOS` 必须是 android。

## 5 测试要求

| 类型 | 必测 |
|---|---|
| 单测 | `--op unpack` 参数解析：缺 `--src` / 缺 `--dest` / 相对路径 → 各自报错 |
| 单测 | 无 `--op` → 仍进交互菜单（旧测试继续绿） |
| 单测 | 结果行只输出一次（异常路径也不重复） |
| 单测 | `--op hash --algo MD5` 的 `data.value` = `md5sum` 结果 |
| 回归 | 现有 69 个测试全绿 |

## 6 完成定义

- [ ] 主菜单**没有**「文件扩展」栏目
- [ ] 文件管理器「扩展…」菜单**没有**本包
- [ ] 附加包管理里能看到、能停用、能卸载
- [ ] 停用后：主包格式屏变回 3 种 + 底部灰字
- [ ] `echo '<json>' | ./bin/filemanager-ext` 无 `--op` 仍能出菜单
- [ ] 二进制 `GOOS=android`
