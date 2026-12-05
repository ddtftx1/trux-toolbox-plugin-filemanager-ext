## FIX-06：manifest 测试不再硬编码版本号

| 字段 | 值 |
|---|---|
| 编号 | FIX-06 |
| 日期 | 2026-12-05 23:05 |
| 类型 | 测试设计缺陷（导致 CI 失败）|

## 一、现象

`v0.3.3` 的 tag CI 在 `Test` 步失败：

```
--- FAIL: TestManifestFusionFields
    manifest_test.go:57: manifest version = "0.3.3"，期望 0.3.0
    manifest_test.go:60: main.version = "0.3.3"，期望 0.3.0
```

## 二、根因

`manifest_test.go` 把版本号写死成字面量：

```go
if doc.Version != "0.3.2" { ... }
if version != "0.3.2" { ... }
```

于是“改版本号”变成“还要记得改测试”，漏一处 CI 就红。
这个测试本来要验证的是 **两处版本一致**，不是验证等于某个历史值。

## 三、改法

```go
// 只校两处一致 + 形如 x.y.z
if doc.Version != version {
	t.Errorf("manifest version = %q，main.version = %q，两者必须一致", doc.Version, version)
}
if !semverShape.MatchString(doc.Version) {
	t.Errorf("version = %q，应为 x.y.z 形式", doc.Version)
}
```

新增：`var semverShape = regexp.MustCompile(^\d+\.\d+\.\d+$)`

这样版本号只在 `manifest.json` 与 `main.go` 两处维护，测试跟着走。

## 四、后果

`v0.3.3` tag 已推送且 CI 失败、无 Release。按 FIX-03 铁律**不移动 tag**，
由 **`v0.3.4`** 承接。
