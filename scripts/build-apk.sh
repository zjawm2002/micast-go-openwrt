#!/bin/sh
# SPDX-License-Identifier: MIT
#
# 生成 OpenWrt 25.12 可安装的 .apk 包（apk-tools v3 / ADB 格式，不是 opkg 的 .ipk）。
#
# 用法: scripts/build-apk.sh [版本号] [发行号]
#   PKG_VERSION=0.1.2 PKG_RELEASE=3 默认值
# 环境变量:
#   APK_BIN  指定 apk 可执行文件；默认依次查找 .toolchain/apk/apk.static、PATH 中的 apk
#
# 产物:
#   dist/micast-go_<版本>-r<发行号>_aarch64_cortex-a53.apk
#   dist/luci-app-micast-go_<版本>-r<发行号>_noarch.apk

set -eu

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
VERSION="${1:-${PKG_VERSION:-0.1.2}}"
RELEASE="${2:-${PKG_RELEASE:-3}}"
ARCH_MICAST="${ARCH_MICAST:-aarch64_cortex-a53}"
BUILD="$ROOT/.build"
DIST="$ROOT/dist"
STAGE_ROOT="$BUILD/stage"

die() { echo "错误: $*" >&2; exit 1; }
note() { echo "== $*"; }

find_apk() {
	if [ -n "${APK_BIN:-}" ] && [ -x "$APK_BIN" ]; then
		echo "$APK_BIN"; return 0
	fi
	for c in "$ROOT/.toolchain/apk/apk.static" "$(command -v apk 2>/dev/null || true)"; do
		if [ -n "$c" ] && [ -x "$c" ]; then
			echo "$c"; return 0
		fi
	done
	return 1
}

APK="$(find_apk)" || die "找不到 apk（apk-tools v3）。请设置 APK_BIN，或先运行 scripts/build.sh 自动准备 .toolchain/apk/apk.static"

# apk mkpkg 按构建机当前 uid/gid 记录包内文件属主。在非 root 用户下构建时，
# 用无特权 user namespace 把当前用户映射为 0:0，让包内属主保持 root:root。
MKPKG_PREFIX=""
if [ "$(id -u)" != "0" ] && unshare -r true >/dev/null 2>&1; then
	MKPKG_PREFIX="unshare -r"
fi
run_mkpkg() {
	if [ -n "$MKPKG_PREFIX" ]; then
		# shellcheck disable=SC2086
		$MKPKG_PREFIX "$APK" mkpkg "$@"
	else
		"$APK" mkpkg "$@"
	fi
}

MICAST_PKG="$ROOT/openwrt/package/micast-go"
LUCI_PKG="$ROOT/openwrt/package/luci-app-micast-go"

# ---------------------------------------------------------------- 检查输入
note "检查打包输入"
[ -x "$MICAST_PKG/prebuilt/usr/bin/micast-go" ] || die "缺少预编译二进制 $MICAST_PKG/prebuilt/usr/bin/micast-go，请先运行 scripts/build.sh"
[ -x "$MICAST_PKG/prebuilt/usr/libexec/micast-go/ffmpeg" ] || die "缺少音频运行时 $MICAST_PKG/prebuilt/usr/libexec/micast-go/ffmpeg"
for f in \
	"$MICAST_PKG/files/etc/init.d/micast-go" \
	"$MICAST_PKG/files/etc/config/micast-go" \
	"$MICAST_PKG/files/lib/upgrade/keep.d/micast-go" \
	"$LUCI_PKG/root/usr/share/luci/menu.d/luci-app-micast-go.json" \
	"$LUCI_PKG/root/usr/share/rpcd/acl.d/luci-app-micast-go.json" \
	"$LUCI_PKG/root/usr/share/rpcd/ucode/micast.uc" \
	"$LUCI_PKG/root/etc/uci-defaults/80_luci-app-micast-go" \
	"$LUCI_PKG/htdocs/luci-static/resources/view/micast-go/common.js" \
	"$LUCI_PKG/htdocs/luci-static/resources/view/micast-go/overview.js" \
	"$LUCI_PKG/htdocs/luci-static/resources/view/micast-go/settings.js" \
	"$LUCI_PKG/htdocs/luci-static/resources/view/micast-go/log.js"; do
	[ -f "$f" ] || die "缺少文件: $f"
done
echo "  ok"

# 校验随包 FFmpeg 与上游发布一致（audio-runtime-lock.json）
FFMPEG_SHA="655d6aabcc4544fae49f3ee512580b3a0e0b623123e1f2a558453ecfc423b5ce"
ACTUAL_SHA="$(sha256sum "$MICAST_PKG/prebuilt/usr/libexec/micast-go/ffmpeg" | awk '{print $1}')"
[ "$ACTUAL_SHA" = "$FFMPEG_SHA" ] || die "FFmpeg 音频运行时校验失败: $ACTUAL_SHA"
echo "  ffmpeg sha256 ok"

rm -rf "$BUILD"
mkdir -p "$STAGE_ROOT" "$DIST"

# ---------------------------------------------------------------- 服务包
note "组装 micast-go"
S="$STAGE_ROOT/micast-go"
mkdir -p "$S/usr/bin" "$S/usr/libexec/micast-go" "$S/etc/init.d" "$S/etc/config" \
	"$S/lib/upgrade/keep.d" "$S/lib/apk/packages" "$S/usr/share/micast-go/licenses"

cp "$MICAST_PKG/prebuilt/usr/bin/micast-go" "$S/usr/bin/micast-go"
cp "$MICAST_PKG/prebuilt/usr/libexec/micast-go/ffmpeg" "$S/usr/libexec/micast-go/ffmpeg"
cp "$MICAST_PKG/files/etc/init.d/micast-go" "$S/etc/init.d/micast-go"
cp "$MICAST_PKG/files/etc/config/micast-go" "$S/etc/config/micast-go"
cp "$MICAST_PKG/files/lib/upgrade/keep.d/micast-go" "$S/lib/upgrade/keep.d/micast-go"
cp -r "$MICAST_PKG/files/licenses/." "$S/usr/share/micast-go/licenses/"

# OpenWrt 25.12 的 sysupgrade 通过 /lib/apk/packages/<包>.conffiles_static 识别配置文件，
# 以便升级时保存用户修改过的 /etc/config/micast-go。
CONFFILE_HASH="$(sha256sum "$S/etc/config/micast-go" | awk '{print $1}')"
printf '/etc/config/micast-go\n' > "$S/lib/apk/packages/micast-go.conffiles"
printf '/etc/config/micast-go %s\n' "$CONFFILE_HASH" > "$S/lib/apk/packages/micast-go.conffiles_static"

find "$S" -type d -exec chmod 0755 {} +
find "$S" -type f -exec chmod 0644 {} +
chmod 0755 "$S/usr/bin/micast-go" "$S/usr/libexec/micast-go/ffmpeg" "$S/etc/init.d/micast-go"

SERVICE_SCRIPTS="$BUILD/scripts-micast-go"
mkdir -p "$SERVICE_SCRIPTS"
cat > "$SERVICE_SCRIPTS/post-install" <<'EOF'
#!/bin/sh
# r2 及更早版本默认把 GOMEMLIMIT 设为 96MiB，在 128–256 MiB 内存的路由器上过高；
# 仅当值仍是旧默认值时迁移到 24MiB，不覆盖用户自定义值。
if [ -z "${IPKG_INSTROOT}" ] && [ -x /sbin/uci ]; then
	if [ "$(uci -q get micast-go.main.gomemlimit 2>/dev/null)" = "96MiB" ]; then
		uci -q set micast-go.main.gomemlimit='24MiB'
		uci -q commit micast-go
	fi
fi
[ -n "${IPKG_INSTROOT}" ] || {
	/etc/init.d/micast-go enable >/dev/null 2>&1
	/etc/init.d/micast-go start >/dev/null 2>&1
}
exit 0
EOF
cat > "$SERVICE_SCRIPTS/pre-deinstall" <<'EOF'
#!/bin/sh
[ -n "${IPKG_INSTROOT}" ] || {
	/etc/init.d/micast-go stop >/dev/null 2>&1 || true
	/etc/init.d/micast-go disable >/dev/null 2>&1 || true
}
exit 0
EOF
chmod 0755 "$SERVICE_SCRIPTS/post-install" "$SERVICE_SCRIPTS/pre-deinstall"

# OpenWrt 25.12 的 aarch64 目标按 CPU 分为 aarch64_cortex-a53（mediatek/filogic、
# qualcommax、bcm27xx/bcm2710、sunxi/cortexa53 等）与 aarch64_generic（armsr/armv8、
# rockchip/armv8 等）。二进制本身是通用 aarch64，因此两种架构包都生成，按设备固件的
# 包架构选用其一即可。
ARCH_LIST="${ARCH_LIST:-aarch64_cortex-a53 aarch64_generic}"
OUT_SERVICES=""
for ARCH_MICAST in $ARCH_LIST; do
	OUT_SERVICE="$DIST/micast-go_${VERSION}-r${RELEASE}_${ARCH_MICAST}.apk"
	rm -f "$OUT_SERVICE"
	run_mkpkg \
		--info "name:micast-go" \
		--info "version:${VERSION}-r${RELEASE}" \
		--info "arch:${ARCH_MICAST}" \
		--info "description:MiCast Go - DLNA/AirPlay bridge for Xiaomi smart speakers (OpenWrt procd service)" \
		--info "license:MIT AND LGPL-2.1-or-later" \
		--info "origin:micast-go" \
		--info "maintainer:MiCast-Go OpenWrt port contributors" \
		--info "url:https://github.com/DyMode/MiCast-Go" \
		--info "depends:libc" \
		--script "post-install:$SERVICE_SCRIPTS/post-install" \
		--script "pre-deinstall:$SERVICE_SCRIPTS/pre-deinstall" \
		--files "$S" --output "$OUT_SERVICE" --no-xattrs
	OUT_SERVICES="$OUT_SERVICES $OUT_SERVICE"
done

# ---------------------------------------------------------------- LuCI 应用包
note "组装 luci-app-micast-go"
L="$STAGE_ROOT/luci-app-micast-go"
mkdir -p "$L"
cp -r "$LUCI_PKG/root/." "$L/"
mkdir -p "$L/www"
cp -r "$LUCI_PKG/htdocs/." "$L/www/"

find "$L" -type d -exec chmod 0755 {} +
find "$L" -type f -exec chmod 0644 {} +
chmod 0755 "$L/usr/share/rpcd/ucode/micast.uc" "$L/etc/uci-defaults/80_luci-app-micast-go"

LUCI_SCRIPTS="$BUILD/scripts-luci"
mkdir -p "$LUCI_SCRIPTS"
cat > "$LUCI_SCRIPTS/post-install" <<'EOF'
#!/bin/sh
[ -n "${IPKG_INSTROOT}" ] || {
	rm -f /tmp/luci-indexcache* 2>/dev/null
	rm -rf /tmp/luci-modulecache 2>/dev/null
	[ -x /etc/init.d/rpcd ] && /etc/init.d/rpcd reload >/dev/null 2>&1
}
exit 0
EOF
chmod 0755 "$LUCI_SCRIPTS/post-install"

OUT_LUCI="$DIST/luci-app-micast-go_${VERSION}-r${RELEASE}_noarch.apk"
rm -f "$OUT_LUCI"
run_mkpkg \
	--info "name:luci-app-micast-go" \
	--info "version:${VERSION}-r${RELEASE}" \
	--info "arch:noarch" \
	--info "description:LuCI support for MiCast Go - Mijia QR login, speakers, DLNA/AirPlay entries and playback" \
	--info "license:MIT" \
	--info "origin:luci-app-micast-go" \
	--info "maintainer:MiCast-Go OpenWrt port contributors" \
	--info "url:https://github.com/DyMode/MiCast-Go" \
	--info "depends:luci-base micast-go" \
	--script "post-install:$LUCI_SCRIPTS/post-install" \
	--files "$L" --output "$OUT_LUCI" --no-xattrs

note "完成"
# shellcheck disable=SC2086
ls -lh $OUT_SERVICES "$OUT_LUCI"
echo
# shellcheck disable=SC2086
sha256sum $OUT_SERVICES "$OUT_LUCI"
