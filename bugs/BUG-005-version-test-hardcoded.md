# BUG-005：manifest 测试硬编码版本号，改版本即 CI 红

| 字段 | 值 |
|---|---|
| 编号 | BUG-005 |
| 级别 | **P1**（阻塞发布：tag CI 失败、无 Release）|
| 发现 | 2026-12-05，`v0.3.3` tag CI 的 `Test` 步 |
| 影响 | 每次改版本号都可能 CI 失败；v0.3.3 因此未发布 |
| 版本 | 0.3.3 → **0.3.4**（v0.3.3 tag 不移动）|
| 状态 | ✅ 已修 / 2026-12-05 |

## 现象

`v0.3.3` 的 tag CI 在 `Test` 步失败：

```
--- FAIL: TestManifestFusionFields
    manifest_test.go:57: manifest version = "0.3.3"，期望 0.3.0
    manifest_test.go:60: main.version = "0.3.3"，期望 0.3.0
```

## 根因

`manifest_test.go` 把版本号写死成字面量（不同轮次残留过 `0.3.0` / `0.3.2`）：

```go
if doc.Version != "0.3.2" { ... }
if version != "0.3.2" { ... }
```

于是“改版本号”变成“还要记得改测试”，漏一处 CI 就红。
而这个测试本来要验证的是 **两处版本一致**，不是验证等于某个历史值。

## 修复

```go
// 只校两处一致 + 形如 x.y.z
if doc.Version != version {
	t.Errorf("manifest version = %q，main.version = %q，两者必须一致", doc.Version, version)
}
if !semverShape.MatchString(doc.Version) {
	t.Errorf("version = %q，应为 x.y.z 形式", doc.Version)
}
```

新增 `var semverShape = regexp.MustCompile(`^\d+\.\d+\.\d+$`)`。
这样版本号只在 `manifest.json` 与 `main.go` 两处维护，测试跟着走。

## 验证

| 项 | 结果 |
|---|---|
| 本地 `go test ./...` | 全绿（测试不再依赖具体版本值）|
| CI | `v0.3.4` 重新触发 tag 流程 |

## 后续（tag 铁律）

`v0.3.3` tag 已推送且 CI 失败、无 Release。按 FIX-03 铁律**不移动 tag**，由 **`v0.3.4`** 承接。

## 预防

- 测试只断言**关系**（两处一致、格式合法），不断言历史值；
- 版本号的事实源固定为 `manifest.json` + `main.go`，不在第三处重复；
- 发布失败时用新版本号承接，不改历史 tag。
