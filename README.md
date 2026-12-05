# trux-toolbox-plugin-filemanager-ext

这个目录是**文件管理器扩展附加包**的工作区。已完成第一版实现（扩展归档 / 扩展校验 / 本地存储），可构建 deb。

## 当前状态

| 项 | 值 |
|---|---|
| name（manifest） | `filemanager-ext` |
| display | `文件扩展` |
| deb 包名 | `trux-toolbox-plugin-filemanager-ext` |
| GitHub 仓库名 | `trux-toolbox-plugin-filemanager-ext` |
| 版本 | `0.1.0`（已实现，本地提交 `7e91901`）|

## 目录约定

```
.├── README.md                       本文件
├── FIX-02-main-hotfix.md           主包热修提示词（BUG-016 / BUG-017）
├── main.go / manifest.json / go.mod   附加包本体
```

**这个目录里放两类东西：**

1. **针对本附加包的提示词**（开发、修复、复审）
2. 附加包代码本身（进入实现阶段后）

主包的提示词不放这里（在 `../prompts/`），除非它跟本附加包直接相关——`FIX-02` 属于后者：虽然改的是主包代码，但它是为了附加包能正常安装/卸载/解压才修的。

## 归属关系

本包不是独立工具。它**只能**由主包 `TruxToolbox` 发现并调用（SPEC PK-22）：

- 不装任何 `$PREFIX/bin` 命令
- deb 只允许安装 `share/trux-toolbox/packs/filemanager-ext/` 下的文件
- 入口有两个（由 manifest 决定）：主菜单独立栏目（`extra_menu`）/ 文件管理器「扩展…」（`accepts`）

## 计划包含的功能（16 项）

来源：`../trux-toolbox-core/changes/CHG-005-filemanager-ext-architecture.md`

十六进制编辑、文本对比、Linux 脚本、翻译模式、播放音乐、APK 信息、Apks、安装包提取、Smali 指令查询、XML/AXml 编辑搜索、Dex 功能、Arsc 功能、Smali 转 Java、导入签名、APK 签名。

**暂缓**：Dex 编辑器++、Arsc 编辑器++（等 TUI 显示方案定稿）。

**不在本包**：FTP/SMB/WebDAV（依赖重，单独 `net-storage` 包）。

## 文档事实源

实现前必读（都在主包仓库里，本包不改它们）：

- `../trux-toolbox-core/docs/PACKAGING.md` 第 4 节（manifest / 协议 / PK-18~PK-22）
- `../trux-toolbox-core/docs/SPEC.md` 第 13 节（PK）与 13.1（PN）
