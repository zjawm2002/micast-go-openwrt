# SPDX-License-Identifier: MIT
#
# luci-app-micast-go — MiCast Go 的 LuCI 管理界面（OpenWrt 25.12 / apk）
#
# SDK 编译:
#   cp -r openwrt/package/luci-app-micast-go <sdk>/package/luci-app-micast-go
#   cd <sdk> && make package/luci-app-micast-go/compile V=s

include $(TOPDIR)/rules.mk

LUCI_TITLE:=LuCI support for MiCast Go
LUCI_DESCRIPTION:=管理 MiCast Go：米家扫码登录、音箱与全屋入口、DLNA/AirPlay 状态与链接播放
LUCI_DEPENDS:=+luci-base +micast-go
LUCI_PKGARCH:=all

PKG_NAME:=luci-app-micast-go
PKG_VERSION:=0.1.2
PKG_RELEASE:=3
PKG_LICENSE:=MIT
PKG_MAINTAINER:=MiCast-Go OpenWrt port contributors

include $(TOPDIR)/feeds/luci/luci.mk

# call BuildPackage - OpenWrt buildroot signature
