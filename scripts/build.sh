#!/bin/sh
# SPDX-License-Identifier: MIT
#
# 一键构建 MiCast Go OpenWrt 25.12 移植版：
#   1. 交叉编译 Go 服务（默认 linux/arm64，对应 Cortex-A53 的 aarch64 用户态）
#   2. 校验随包静态 FFmpeg 音频运行时
#   3. 调用 scripts/build-apk.sh 生成 .apk 安装包
#
# 用法: scripts/build.sh [--arch arm64] [--version 0.1.2] [--release 3] [--skip-apk]
# 环境变量: GO 指定 Go 1.26+ 可执行文件（否则使用 .toolchain/go/bin/go 或 PATH）

set -eu

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
ARCH="arm64"
VERSION="0.1.2"
RELEASE="3"
SKIP_APK=0

while [ $# -gt 0 ]; do
	case "$1" in
		--arch) ARCH="$2"; shift 2 ;;
		--version) VERSION="$2"; shift 2 ;;
		--release) RELEASE="$2"; shift 2 ;;
		--skip-apk) SKIP_APK=1; shift ;;
		-h|--help) sed -n '2,12p' "$0"; exit 0 ;;
		*) echo "未知参数: $1" >&2; exit 1 ;;
	esac
done

case "$ARCH" in
	arm64|armv7) ;;
	*) echo "仅支持 arm64（aarch64）或 armv7；当前: $ARCH" >&2; exit 1 ;;
esac

die() { echo "错误: $*" >&2; exit 1; }

# ---------------------------------------------------------------- Go 工具链
GO_BIN="${GO:-}"
if [ -z "$GO_BIN" ]; then
	for c in "$ROOT/.toolchain/go/bin/go" "$(command -v go 2>/dev/null || true)"; do
		if [ -n "$c" ] && [ -x "$c" ]; then GO_BIN="$c"; break; fi
	done
fi
[ -n "$GO_BIN" ] || die "未找到 Go。请安装 Go 1.26+ 并设置 GO=/path/to/go，或准备 .toolchain/go"
GO_VERSION="$("$GO_BIN" version | awk '{print $3}')"
echo "== Go: $GO_VERSION ($GO_BIN)"

# ---------------------------------------------------------------- 编译 Go 服务
PREBUILT="$ROOT/openwrt/package/micast-go/prebuilt"
mkdir -p "$PREBUILT/usr/bin" "$PREBUILT/usr/libexec/micast-go"

case "$ARCH" in
	arm64)
		GOARCH=arm64; GOARM=""
		;;
	armv7)
		GOARCH=arm; GOARM=7
		;;
esac

echo "== 编译 micast-go (linux/$GOARCH, 静态, CGO_ENABLED=0)"
(
	cd "$ROOT/micast-go"
	CGO_ENABLED=0 GOOS=linux GOARCH="$GOARCH" ${GOARM:+GOARM="$GOARM"} \
		"$GO_BIN" build -trimpath -buildvcs=false -ldflags "-s -w" \
		-o "$PREBUILT/usr/bin/micast-go" ./cmd/micast-go
)
file "$PREBUILT/usr/bin/micast-go" | sed 's/^/   /'
ls -lh "$PREBUILT/usr/bin/micast-go" | awk '{print "   大小:", $5}'

if [ "$ARCH" = "armv7" ]; then
	echo "!! 注意: 随包的静态 FFmpeg 仅有 aarch64 版本。armv7 目标需要在设备上另行安装 OpenWrt 的 ffmpeg 包，"
	echo "   并把 /etc/config/micast-go 的 ffmpeg 选项指向该二进制（需包含 libmp3lame 编码器）。"
fi

# ---------------------------------------------------------------- 音频运行时
FFMPEG="$PREBUILT/usr/libexec/micast-go/ffmpeg"
if [ ! -x "$FFMPEG" ]; then
	die "缺少静态音频运行时: $FFMPEG（应来自 MiCast-Go v0.1.2 的 macOS/Linux arm64 发布包 audio/ffmpeg）"
fi
EXPECTED="655d6aabcc4544fae49f3ee512580b3a0e0b623123e1f2a558453ecfc423b5ce"
ACTUAL="$(sha256sum "$FFMPEG" | awk '{print $1}')"
[ "$ACTUAL" = "$EXPECTED" ] || die "音频运行时 SHA-256 不匹配: $ACTUAL"
echo "== 音频运行时: $FFMPEG (sha256 ok)"

# ---------------------------------------------------------------- apk-tools
APK_BIN="${APK_BIN:-$ROOT/.toolchain/apk/apk.static}"
if [ ! -x "$APK_BIN" ]; then
	APK_BIN="$(command -v apk 2>/dev/null || true)"
fi
if [ -z "$APK_BIN" ] || [ ! -x "$APK_BIN" ]; then
	echo "== 未找到 apk-tools v3，尝试下载 apk-tools-static 3.0.15-r1"
	HOST_ARCH="$(uname -m)"
	case "$HOST_ARCH" in
		aarch64|arm64) ALPINE_ARCH=aarch64 ;;
		x86_64|amd64) ALPINE_ARCH=x86_64 ;;
		*) die "不支持的构建机架构: $HOST_ARCH" ;;
	esac
	mkdir -p "$ROOT/.toolchain/apk"
	APK_TMP="$ROOT/.toolchain/apk/apk-tools-static.apk"
	curl -fL --retry 3 --max-time 180 -o "$APK_TMP" \
		"https://dl-cdn.alpinelinux.org/alpine/edge/main/$ALPINE_ARCH/apk-tools-static-3.0.15-r1.apk" \
		|| die "下载 apk-tools-static 失败，请手动设置 APK_BIN"
	python3 - "$APK_TMP" "$ROOT/.toolchain/apk" <<'PY'
import os, sys, tarfile
src, dst = sys.argv[1], sys.argv[2]
with tarfile.open(src) as tf:
    member = tf.getmember('sbin/apk.static')
    with tf.extractfile(member) as fin, open(os.path.join(dst, 'apk.static'), 'wb') as fout:
        fout.write(fin.read())
os.chmod(os.path.join(dst, 'apk.static'), 0o755)
PY
	APK_BIN="$ROOT/.toolchain/apk/apk.static"
fi
echo "== apk-tools: $("$APK_BIN" --version 2>&1 | head -1)"

# ---------------------------------------------------------------- 打包
if [ "$SKIP_APK" = "1" ]; then
	echo "== 已跳过 apk 打包"
	exit 0
fi

ARCH_MICAST="aarch64_cortex-a53"
[ "$ARCH" = "armv7" ] && ARCH_MICAST="arm_cortex-a7_neon-vfpv4"
ARCH_MICAST="$ARCH_MICAST" APK_BIN="$APK_BIN" exec "$ROOT/scripts/build-apk.sh" "$VERSION" "$RELEASE"
