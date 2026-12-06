# BUG-004：插件授权文件占用主包配置命名空间

| 字段 | 值 |
|---|---|
| 编号 | BUG-004 |
| 级别 | P2（结构/归属违规，卸载后残留）|
| 发现 | 2026-12-05 规范复核（FIX-05）|
| 影响 | 主包配置目录混入插件私有数据；卸载插件后残留 `content://` URI |
| 版本 | 0.3.2 → **0.3.3** |
| 状态 | ✅ 已修 / 2026-12-05 |

## 现象

插件把本地存储的授权列表写在：

```
~/.config/trux-toolbox/storage.json          ← 主包配置目录的根下
```

旁边就是主包自己的 `config.json` / `packs.json`。
用户卸载插件后，主包配置目录里还留着一条 `content://` URI，无从解释。

## 根因

动机本身合理：插件目录 `$PREFIX/share/...` 被 dpkg 卸载会整目录删掉，只有 `$HOME` 能保住授权。
但落点错了——**附加包的功能数据占了主包的配置命名空间**，违背 V-04（功能归附加包）。

## 修复

改到插件专属子目录：

```
~/.config/trux-toolbox/plugins/filemanager-ext/storage.json
```

规则：插件私有数据一律放 `plugins/<包名>/`，不与主包的 `config.json` / `packs.json` 同级。

迁移 `migrateLegacyStore()`（在 `LoadStored` 开头调用）：

| 条件 | 行为 |
|---|---|
| 新文件已存在 | 不动（以新为准）|
| 新不存在 + 旧存在 | 读旧 → 写新（目录 `0700` / 文件 `0600`）→ 删旧 |
| 新、旧都不存在 | 不动 |
| 迁移失败（权限等） | 静默放弃，旧文件保留（下次再试），不阻断加载 |

幂等，可重复执行。

## 验证

| 用例 | 覆盖 |
|---|---|
| `TestLoadMigratesLegacyStore` | 旧文件 → 新路径内容一致 + 旧文件已删 |
| `TestLoadKeepsNewStoreWhenBothExist` | 新旧共存时以新为准，不覆盖 |
| `TestRunWithSAFRootsNormalizesSlashLabel`（改） | 写旧路径 → 迁移 → 新路径已持久化归一化 label |
| `StorePath` 断言 | `plugins/filemanager-ext/storage.json` |

验收：`gofmt` 空、`go vet` 空、11 包全绿。

## 预防

- V-12 铁律：附加包配置只能写 `plugins/<包名>/`；
- 新增持久化路径时，在 `docs/PACKAGING.md` 与 `AGENTS.md` 的白名单里对照一遍。

## 备注

- 老用户升级：第一次跑自动迁移，授权目录不丢；
- 卸载插件：主包配置目录干净了，授权记录仍在 `plugins/filemanager-ext/`（要清需手动删，这是有意的）；
- 主包无需改动（主包从不读这个文件）。
