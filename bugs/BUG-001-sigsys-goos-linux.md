# BUG-001：GOOS=linux 编出的二进制在真机解压时 SIGSYS（faccessat2）

| 字段 | 值 |
|---|---|
| 编号 | BUG-001 |
| 级别 | **P0**（崩溃，功能完全不可用）|
| 发现 | 2026-12-05 真机端到端实测 |
| 影响 | 附加包所有需要读文件的路径（解压/校验）100% 崩溃 |
| 版本 | 0.1.0 → **0.1.1** |
| 状态 | ✅ 已修 / 2026-12-05 |

## 现象

插件在主包里能正常拉起、菜单正常、`识别格式：tar.zst` 也正确，**一选“解压到目录”就当场死亡**：

```
SIGSYS: bad system call
PC=0x12f80 m=4 sigcode=1
syscall.Syscall6(0x1b7, 0xffffffffffffff9c, 0x400014e180, 0x1, 0x200, 0x0, 0x0)
```

没有报错文案，没有结果行，进程被内核直接杀掉；终端里只看到一半菜单输出。

## 根因

```
$ go version -m bin/filemanager-ext
build  GOOS=linux          ← 错
build  GOARCH=arm64
```

`0x1b7` = 439 = **`faccessat2`**。Android 的 seccomp 不放行这个系统调用，Go 一调就 SIGSYS。
`scripts/build-deb.sh` 原本写死：

```sh
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build ...   # ✗
```

## 证据

- 崩溃地址中的 syscall 号 `0x1b7` = 439 = `faccessat2`。
- `go version -m` 显示构建目标为 `GOOS=linux`。
- host 是 proot Ubuntu，`go test` 里同样的 API 正常，所以单测全绿。

## 修复

`scripts/build-deb.sh` 改为强制 Android 目标，并加注释说明原因：

```sh
# 必须 GOOS=android，不能写 linux：
# Android 的 seccomp 不放行 faccessat2（syscall 439）。
CGO_ENABLED=0 GOOS=android GOARCH=arm64 go build ...
```

新增 `BUILD-TARGET.md` 把“必须 `GOOS=android`”写成铁律，含错误构建示例与自检命令。

## 验证

| 项 | 结果 |
|---|---|
| 重新打包 | `trux-toolbox-plugin-filemanager-ext_0.1.1-1_aarch64.deb`，698 KB |
| 二进制目标 | `go version -m` → `build GOOS=android` ✅ |
| 安装 | `pkg install ./xxx_0.1.1-1_aarch64.deb` → `Version: 0.1.1-1` |
| `.tar.zst` 解压 | 成功，`out3/sub/a.txt` = `hello-tar-zst` ✅ |

## 预防

1. 构建后自检：`go version -m bin/filemanager-ext | grep GOOS` 必须是 `android`。
2. 真机冒烟必须走完一次真实解压并看到结果行，不能只验到“菜单能出现”。
3. CI 的 `build-deb` workflow 里同样校验 GOOS（见 `.github/`）。

## 备注

主包 `bin/TruxToolbox` 当时也是 `GOOS=linux`，同一隐患未解除（见主包 `docs/ENV.md` E-12）。
本包只能保证自己的构建；主包的修复不在本台账范围。
