#!/bin/sh
# build-deb.sh —— 构建 filemanager-ext 附加包 deb。
#
# 用法: ./scripts/build-deb.sh <version>
#
# deb 只安装：
#   data/data/com.termux/files/usr/share/trux-toolbox/packs/filemanager-ext/
#     ├── manifest.json
#     └── bin/filemanager-ext（0755）
# 不安装 $PREFIX/bin 下任何命令（附加包不是独立工具，PK-22）。
set -eu

# dpkg-deb 要求 DEBIAN 目录 0755..0775；package-data 目录也必须 0755。
umask 022

usage() {
	echo "用法: $0 <version>（例如 0.1.0）" >&2
	exit 2
}

[ $# -eq 1 ] || usage
VERSION=$1
case "$VERSION" in
'' | *[!0-9A-Za-z.+~-]*) usage ;;
esac
# Debian Policy：upstream_version 必须以数字开头。
case "$VERSION" in
[0-9]*) : ;;
*)
	echo "错误: 版本号必须以数字开头（当前 '$VERSION'），例如 0.1.0" >&2
	exit 2
	;;
esac

# 解析脚本自身真实路径（跟随符号链接），避免经软链调用时构建/删除到错误目录。
SELF=$0
case "$SELF" in
*/*) ;;
*)
	if [ -f "$SELF" ]; then
		SELF=$(pwd)/$SELF
	else
		SELF=$(command -v -- "$SELF" 2>/dev/null || printf '%s' "$SELF")
	fi
	;;
esac
while [ -L "$SELF" ]; do
	LINK=$(readlink -- "$SELF") || {
		echo "错误: 无法解析符号链接 $SELF" >&2
		exit 1
	}
	case "$LINK" in
	/*) SELF=$LINK ;;
	*) SELF=$(dirname -- "$SELF")/$LINK ;;
	esac
done

ROOT=$(CDPATH= cd -- "$(dirname -- "$SELF")/.." && pwd)
case "$ROOT" in
'' | /)
	echo "错误: 无法确定仓库根目录（脚本：$0）" >&2
	exit 1
	;;
esac
[ -f "$ROOT/manifest.json" ] || {
	echo "错误: 找不到 $ROOT/manifest.json，拒绝继续" >&2
	exit 1
}

PKGNAME="trux-toolbox-plugin-filemanager-ext"
BUILD="$ROOT/build"
case "$BUILD" in
"$ROOT"/build) : ;;
*)
	echo "错误: 构建目录异常（$BUILD），拒绝执行 rm -rf" >&2
	exit 1
	;;
esac
BIN="$BUILD/bin/filemanager-ext"
PKGROOT="$BUILD/pkgroot"
DEST="data/data/com.termux/files/usr/share/trux-toolbox/packs/filemanager-ext"
DEB="$BUILD/${PKGNAME}_${VERSION}-1_aarch64.deb"

command -v go >/dev/null 2>&1 || {
	echo "错误: 找不到 go，无法编译（需要 Go 1.22+）" >&2
	exit 1
}
command -v dpkg-deb >/dev/null 2>&1 || {
	echo "错误: 找不到 dpkg-deb" >&2
	exit 1
}

# 1. 交叉编译 aarch64 静态二进制到 build/bin。
mkdir -p "$BUILD/bin"
(
	cd "$ROOT"
# 必须 GOOS=android，不能写 linux：
# Android 的 seccomp 不放行 faccessat2（syscall 439），GOOS=linux 编出的二进制
# 在真机上第一次解压就会 SIGSYS 静默崩溃（连结果行都不输出）。
# 2026-12-05 真机实测复现 + 修复验证，详见 BUILD-TARGET.md 与主包 docs/ENV.md E-12。
	CGO_ENABLED=0 GOOS=android GOARCH=arm64 \
		go build -trimpath -ldflags="-s -w" -o "$BIN" .
)
chmod 0755 "$BIN"

# 2. 重建 deb 文件树，只放 manifest + 二进制。
rm -rf "$BUILD/pkgroot"
mkdir -p "$PKGROOT/DEBIAN" "$PKGROOT/$DEST/bin"
cp "$BIN" "$PKGROOT/$DEST/bin/filemanager-ext"
chmod 0755 "$PKGROOT/$DEST/bin/filemanager-ext"
cp "$ROOT/manifest.json" "$PKGROOT/$DEST/manifest.json"
chmod 0644 "$PKGROOT/$DEST/manifest.json"

# 3. 生成 control（包名/架构按附加包约定）。
INSTALLED_SIZE=$(du -sk "$PKGROOT" | cut -f1)
cat > "$PKGROOT/DEBIAN/control" <<EOF
Package: $PKGNAME
Version: ${VERSION}-1
Architecture: aarch64
Maintainer: AdroitHare8579 <ddtftx1@outlook.com>
Homepage: https://github.com/ddtftx1
Section: utils
Priority: optional
Recommends: 7zip, unrar, termux-api
Installed-Size: $INSTALLED_SIZE
Description: TruxToolbox filemanager-ext plugin
 文件扩展附加包：扩展格式解压压缩、MD5/SHA-1/SHA-512 校验、SAF 本地存储。
EOF

# 4. 打包：-Zxz 与 --root-owner-group 缺一不可（主包 PACKAGING PK-15）。
dpkg-deb --root-owner-group -Zxz --build "$PKGROOT" "$DEB"
echo "已生成: $DEB"
