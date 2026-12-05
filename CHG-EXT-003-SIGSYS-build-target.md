# CHG-EXT-003：修复 GOOS=linux 导致的真机 SIGSYS 崩溃

| 字段 | 值 |
|---|---|
| 编号 | CHG-EXT-003 |
| 日期 | 2026-12-05 20:20–20:25 |
| 类型 | **致命缺陷修复** |
| 版本 | 0.1.0 → **0.1.1** |
| 发现人 | 规格方（真机端到端实测） |

## 一、现象

插件在主包里能正常拉起、菜单正常、`识别格式：tar.zst` 也正确，**一选“解压到目录”就当场死亡**：

```
SIGSYS: bad system call
PC=0x12f80 m=4 sigcode=1
syscall.Syscall6(0x1b7, 0xffffffffffffff9c, 0x400014e180, 0x1, 0x200, 0x0, 0x0)
```

没有报错文案，没有结果行，进程被内核直接杀掉。

## 二、根因

```
$ go version -m bin/filemanager-ext
build  GOOS=linux          ← 错
build  GOARCH=arm64
```

`0x1b7` = 439 = **`faccessat2`**。Android 的 seccomp 不放行这个系统调用，
Go 一调就 SIGSYS。`scripts/build-deb.sh` 原本写死：

```sh
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build ...   # ✗
```

## 三、修复

`scripts/build-deb.sh`：

```sh
# 必须 GOOS=android，不能写 linux：
# Android 的 seccomp 不放行 faccessat2（syscall 439），GOOS=linux 编出的二进制
# 在真机上第一次解压就会 SIGSYS 静默崩溃（连结果行都不输出）。
CGO_ENABLED=0 GOOS=android GOARCH=arm64 go build ...
```

## 四、验证

| 项 | 结果 |
|---|---|
| 重新打包 | `trux-toolbox-plugin-filemanager-ext_0.1.1-1_aarch64.deb`，698 KB |
| 二进制目标 | `go version -m` → `build GOOS=android` ✅ |
| 安装 | `pkg install ./xxx_0.1.1-1_aarch64.deb` → `Version: 0.1.1-1` |
| `.tar.zst` 解压 | 成功，`out3/sub/a.txt` = `hello-tar-zst` ✅ |

## 五、为何单测和「真机验证」都没发发现

1. `go test` 跑在 host（proot Ubuntu，GOOS=linux），解压逻辑完全正确，全绿。
2. 上一轮真机只验到「菜单能出现 / 灰项显示 / 按 n 不执行」，**从未跑完一次真解压**。
3. SIGSYS 不产生 Go 的 panic 栈（内核直接杀），日志里只看到一半菜单输出，很容易被当成“终端问题”。

## 六、预防措施

1. `BUILD-TARGET.md` — 构建目标铁律 + 自检命令 `go version -m ... | grep GOOS`
2. 真机冒烟必须走到「完成一次解压 → 看到结果行」
3. **主包 `bin/TruxToolbox` 当前也是 `GOOS=linux`**，同一隐患未解除（见主包 ENV E-12）
