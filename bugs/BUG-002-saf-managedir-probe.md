# BUG-002：SAF 按不存在的 `managedir` 子命令实现，服务化路径不可用

| 字段 | 值 |
|---|---|
| 编号 | BUG-002 |
| 级别 | **P1**（功能不可用）|
| 发现 | 2026-12-05 真机实测纠正 |
| 影响 | SAF 无交互服务路径（`saf-*`）无法工作；`DetectMode` 结果错误 |
| 版本 | 0.3.0 → **0.3.1**（v0.3.0 已发布，tag 不移动）|
| 状态 | ✅ 已修 / 2026-12-05 |

## 现象

按“存在 `termux-saf-managedir` 子命令、可先用 help 探测能力”的思路实现后，真机上的 SAF 服务路径走不通；
能力探测（`DetectMode`）与实际可用命令集不一致。

## 根因

把 Termux:API 的 SAF 当成了**单一多路复用命令**（期望 `termux-saf-managedir <子命令>`），
而真实接口是一组**独立命令**：

```
termux-saf-dirs  termux-saf-ls  termux-saf-stat  termux-saf-read
termux-saf-write termux-saf-create termux-saf-mkdir termux-saf-rm
```

不存在 `managedir` 子命令；help 探测因此也不可靠。

## 证据

真机实测（按提交 `a191dc1` 记录）：

- `termux-saf-*` 为独立命令，无 `managedir` 子命令接口；
- `write` 的真实形式是 `termux-saf-write <uri>`，内容走 **stdin**；
- `mkdir` / `create` 的参数为 **parent + name**。

## 修复

1. 删除 `DetectMode` 与 `managedirBackend`；
2. `saf-*` 服务路径不再调用 `termux-saf-managedir`，也不做 help 探测；
3. `termux-saf-managedir` 仅保留在交互式「添加目录」（无参弹系统选择器，超时 180s，测试一律 fake）；
4. 各命令按真机口径重写（`write` 用 stdin、`mkdir/create` 用 parent+name）。

## 验证

| 项 | 结果 |
|---|---|
| 真机六命令闭环 | ✅（主包 FIX-04 / M9 复核记录：SAF 六命令实测闭环）|
| 单测 | 全绿（命令拼接与 stdin 写入均有断言）|

## 预防

- 外部命令接口以**真机实测**为准，不按文档/名字推测；
- 能力探测不做事先 help 探测（额外进程 + 输出不稳定，且探测结果可能与实际不符）；
- 命令拼接集中在单一后端，改接口只改一处。

## 备注

GUI 选目录仍依赖 `termux-saf-managedir`，但它只负责“弹出系统选择器并返回 URI”，
不承担日常文件操作；测试中必须 fake，不能真弹窗。
