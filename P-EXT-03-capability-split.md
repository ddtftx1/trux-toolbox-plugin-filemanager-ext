# P-EXT-03：capabilities 按 op 拆分（解压/压缩格式分离）

> 前置：P-EXT-02 已完成（0.2.0 融合模式）。
> 主包侧**不需要任何改动**（已按每条 capability 的 `ops` 过滤）。
> 契约：主包 `docs/PACKAGING.md` 4.4 节「同一 kind 可声明多条 capability」。

## 0 问题

当前 manifest 是：

```json
{ "kind": "archive", "ops": ["unpack", "pack"], "formats": [ 23 项全量 ] }
```

后果：主包「压缩文件」的格式屏会列出 `.cab` `.iso` `.arj` `.lzh` `.wim` 这种**只能解压**的项，
用户选中后才收到「不支持压缩」。真机已复现。

## 1 任务 A：拆成两条 capability

```json
"capabilities": [
  {
    "kind": "archive",
    "ops": ["unpack"],
    "formats": [
      ".tar", ".tar.bz2", ".tbz2", ".tbz", ".tar.xz", ".txz",
      ".tar.zst", ".tzst", ".gz", ".bz2", ".xz", ".zst", ".lz4",
      ".cab", ".iso", ".arj", ".lzh", ".lha", ".cpio", ".xar",
      ".wim", ".rpm", ".deb"
    ]
  },
  {
    "kind": "archive",
    "ops": ["pack"],
    "formats": [
      ".tar", ".tar.bz2", ".tbz2", ".tbz",
      ".tar.xz", ".txz", ".tar.zst", ".tzst",
      ".gz", ".bz2", ".xz", ".zst"
    ]
  },
  { "kind": "hash", "algos": ["MD5", "SHA-1", "SHA-512"] },
  { "kind": "storage" }
]
```

### 压缩白名单只放 12 项的理由

| 格式 | 为什么能压 |
|---|---|
| `.tar` `.tar.bz2` `.tbz2` `.tbz` `.tar.xz` `.txz` `.tar.zst` `.tzst` | `tar` 打包 + `bzip2/xz/zstd` 压缩，或 `7zz` 直接写 |
| `.gz` `.bz2` `.xz` `.zst` | 单文件流压缩，工具原生支持写 |

以下**不进压缩屏**（要么工具不支持写、要么写出来没人能解）：

`.lz4`（需额外 lz4 二进制，本机装不上，见主包 ENV E-11）、
`.cab`（7zz 26.04 不能创建）、`.iso` `.arj` `.lzh` `.lha` `.cpio` `.xar` `.wim` `.rpm` `.deb`。

> 如果后续确认某个格式真的能写（例如 `.iso`），再单独加回压缩白名单，**不要图省事把 23 项全塞进 pack**。

## 2 任务 B：运行时防御

即使 manifest 写错（某格式只在 unpack 里），`--op pack --src x.cab` 也必须返回：

```json
{"schema":1,"ok":false,"error":"不支持压缩：.cab","exit":1}
```

不能静默成功，也不能 panic。

## 3 任务 C：版本与发布

1. `manifest.json` 与 `main.go` 的版本号同步改为 **0.2.1**
2. 打 tag `v0.2.1`（**不要**动 `v0.2.0`，它是已发布的）
3. CI 会自动构建并发布 Release（已就绪）

## 4 测试要求

| 类型 | 必测 |
|---|---|
| 单测 | 解析自身 manifest：`unpack` 集合含 23 项、`pack` 集合恰好 12 项 |
| 单测 | `unpack` 与 `pack` 集合的差集包含 `.cab` `.iso` `.wim` `.lz4` |
| 单测 | `--op pack` 对 `.cab` → `ok:false` + `error` 含「不支持压缩」 |
| 单测 | `--op unpack` 对 `.cab` 仍正常（不被误杀） |
| 回归 | 现有 82 PASS / 2 SKIP 保持全绿 |

## 5 完成定义

- [ ] 主包「压缩文件」格式屏**不再出现** `.cab` `.iso` `.arj` `.lzh` `.wim` 等
- [ ] 主包「解压」仍能选 `.cab` 等全部 23 项
- [ ] `go version -m bin/filemanager-ext | grep GOOS` = `GOOS=android`
- [ ] tag `v0.2.1` 已推送，Release 资产可 `dpkg-deb -c` 完整解包
