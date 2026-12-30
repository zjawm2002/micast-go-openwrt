# SPDX-License-Identifier: MIT
#
# micast-go — 小米音箱 DLNA / AirPlay 投送服务（OpenWrt 25.12，aarch64 Cortex-A53）
#
# 本包分发由 scripts/build.sh 交叉编译的静态二进制（prebuilt/）以及随包的静态
# FFmpeg 音频运行时，不依赖 OpenWrt 的 golang 包（上游 go.mod 要求 Go 1.26）。
#
# SDK 编译:
#   cp -r openwrt/package/micast-go           <sdk>/package/micast-go
#   cp -r openwrt/package/luci-app-micast-go  <sdk>/package/luci-app-micast-go
#   # 如需从源码重新生成二进制: ./scripts/build.sh --sdk-prepare
#   cd <sdk> && make package/micast-go/compile V=s
#
# 无 SDK 直接生成 .apk: ./scripts/build.sh

include $(TOPDIR)/rules.mk

PKG_NAME:=micast-go
PKG_VERSION:=0.1.2
PKG_RELEASE:=3
PKG_LICENSE:=MIT
PKG_LICENSE_FILES:=LICENSE
PKG_MAINTAINER:=MiCast-Go OpenWrt port contributors

PKG_BUILD_DIR:=$(BUILD_DIR)/$(PKG_NAME)-$(PKG_VERSION)
PREBUILT_DIR:=$(CURDIR)/prebuilt
TARGET_ARCH:=$(ARCH)

include $(INCLUDE_DIR)/package.mk

define Package/micast-go
  SECTION:=multimedia
  CATEGORY:=Multimedia
  TITLE:=MiCast Go — DLNA/AirPlay bridge for Xiaomi smart speakers
  URL:=https://github.com/DyMode/MiCast-Go
  DEPENDS:=
endef

define Package/micast-go/description
  MiCast Go 把手机、电脑的 DLNA / 经典 AirPlay 投送桥接到小米智能音箱：
  米家扫码登录、逐台音箱独立入口、全屋播放、MP3/FLAC/WAV/PCM 输出。
  本包为 OpenWrt 25.12（apk）aarch64 Cortex-A53 预编译移植版，附带 procd
  服务脚本与静态音频运行时；LuCI 管理界面见 luci-app-micast-go。
endef

define Build/Prepare
	rm -rf $(PKG_BUILD_DIR)
	mkdir -p $(PKG_BUILD_DIR)
	$(CP) $(PREBUILT_DIR)/. $(PKG_BUILD_DIR)/
endef

define Build/Compile
endef

define Package/micast-go/conffiles
/etc/config/micast-go
endef

define Package/micast-go/install
	$(INSTALL_DIR) $(1)/usr/bin
	$(INSTALL_BIN) $(PKG_BUILD_DIR)/usr/bin/micast-go $(1)/usr/bin/micast-go
	$(INSTALL_DIR) $(1)/usr/libexec/micast-go
	$(INSTALL_BIN) $(PKG_BUILD_DIR)/usr/libexec/micast-go/ffmpeg $(1)/usr/libexec/micast-go/ffmpeg
	$(INSTALL_DIR) $(1)/etc/init.d $(1)/etc/config
	$(INSTALL_BIN) ./files/etc/init.d/micast-go $(1)/etc/init.d/micast-go
	$(INSTALL_CONF) ./files/etc/config/micast-go $(1)/etc/config/micast-go
	$(INSTALL_DIR) $(1)/lib/upgrade/keep.d
	$(INSTALL_DATA) ./files/lib/upgrade/keep.d/micast-go $(1)/lib/upgrade/keep.d/micast-go
	$(INSTALL_DIR) $(1)/usr/share/micast-go/licenses
	$(CP) ./files/licenses/. $(1)/usr/share/micast-go/licenses/
endef

define Package/micast-go/postinst
#!/bin/sh
[ -n "$${IPKG_INSTROOT}" ] || {
	/etc/init.d/micast-go enable >/dev/null 2>&1
	/etc/init.d/micast-go start >/dev/null 2>&1
}
exit 0
endef

define Package/micast-go/prerm
#!/bin/sh
[ -n "$${IPKG_INSTROOT}" ] || {
	/etc/init.d/micast-go stop >/dev/null 2>&1 || true
	/etc/init.d/micast-go disable >/dev/null 2>&1 || true
}
exit 0
endef

$(eval $(call BuildPackage,micast-go))
