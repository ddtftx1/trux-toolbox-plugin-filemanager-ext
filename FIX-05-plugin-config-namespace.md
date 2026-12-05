## FIX-05：插件配置迁出主包命名空间

| 字段 | 值 |
|---|---|
| 编号 | FIX-05 |
| 日期 | 2026-12-05 23:00 |
| 类型 | 归属修正 |
| 涉及 | 插件 0.3.2 → **0.3.3** |

## 一、问题

插件把本地存储的授权列表写在了：

```
~/.config/trux-toolbox/storage.json          ← 主包配置目录的根下
```

旁边就是主包自己的：

```
~/.config/trux-toolbox/config.json
~/.config/trux-toolbox/packs.json
```

动机是合理的（插件目录 `$PREFIX/share/...` 被 dpkg 卸载会整目录删掉，只有 `$HOME` 能保住授权），
但落点不对：**附加包的功能数据占了主包的配置命名空间**，违背 V-04「功能归附加包」。

一个具体后果：用户卸载插件后，主包配置目录里还留着一条 `content://` URI，无从解释。

## 二、改法

```
~/.config/trux-toolbox/plugins/filemanager-ext/storage.json
```

规则：**插件私有数据放 `plugins/<包名>/` 子目录**，不与主包的 `config.json` / `packs.json` 同级。

## 三、迁移（不能丢用户授权）

`LoadStored` 开头调用 `migrateLegacyStore()`：

| 条件 | 行为 |
|---|---|
| 新文件已存在 | 不动（以新为准）|
| 新不存在 + 旧存在 | 读旧 → 写新（`0700` 目录 / `0600` 文件）→ 删旧 |
| 新不存在 + 旧不存在 | 不动 |
| 迁移失败（权限等） | 静默放弃，旧文件保留（下次再试），不阻断加载 |

幂等，可重复执行。

## 四、测试

| 用例 | 覆盖 |
|---|---|
| `TestLoadMigratesLegacyStore` | 旧文件 → 新路径内容一致 + 旧文件已删 |
| `TestLoadKeepsNewStoreWhenBothExist` | 新旧同时存在时以新为准，不覆盖 |
| `TestRunWithSAFRootsNormalizesSlashLabel`（改） | 改为：写旧路径 → 迁移 → 新路径已持久化归一化 label |
| `TestAdd...`（StorePath 断言改） | `StorePath` = `plugins/filemanager-ext/storage.json` |

验收：`gofmt` 空、`go vet` 空、**11 包全绿**。

## 五、副作用

| 项 | 说明 |
|---|---|
| 老用户升级 | 第一次跑自动迁移，**授权目录不丢** |
| 卸载插件 | 主包配置目录干净了；授权记录仍在 `plugins/filemanager-ext/`（要清需手动删，这是有意的）|
| 主包 | **无需任何改动**（主包从不读这个文件）|
