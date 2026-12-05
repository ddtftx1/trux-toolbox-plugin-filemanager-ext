# 构建目标铁律：必须 GOOS=android

> 2026-12-05 真机实测发现：`GOOS=linux` 编出的二进制在 Android 上解压时
> `SIGSYS: bad system call`（`faccessat2` 被 seccomp 拦截）直接崩，连结果行都不输出。

## 正确构建

```sh
GOOS=android GOARCH=arm64 CGO_ENABLED=0 go build -trimpath -o bin/filemanager-ext .
```

## 错误构建（曾导致真机崩溃）

```sh
GOOS=linux go build -o bin/filemanager-ext .   # ✗ 会在解压时 SIGSYS 崩
```

## 如何自检

```sh
go version -m bin/filemanager-ext | grep GOOS
# 必须是 GOOS=android；出现 GOOS=linux 就是错的
```

## build-deb.sh 必须改

`scripts/build-deb.sh` 里如果直接 `go build`，需要显式加上
`GOOS=android GOARCH=arm64 CGO_ENABLED=0`（否则沿用 host 默认，host 是 linux 就中招）。

## 为什么单测看不出来

`go test` 在 host（proot Ubuntu，GOOS=linux）跑，`.tar.zst` 的解压逻辑全部正确，
测试全绿；但真机运行时才碰 seccomp 差异。**必须有真机冒烟：装包 → 调起 → 完成一次解压 → 看到结果行。**
