# MiCast Go for OpenWrt 25.12（aarch64 / ARM Cortex-A53）

> 将 [DyMode/MiCast-Go](https://github.com/DyMode/MiCast-Go) 移植到 **OpenWrt 25.12**（apk / apk-tools v3）的第三方移植项目，面向 **ARM64 aarch64（Cortex-A53 等）** 路由器，提供 **LuCI 管理界面**，并针对小内存路由器做了流式播放与内存优化。

[![License: MIT](https://img.shields.io/badge/license-MIT-blue.svg)](LICENSE)
[![OpenWrt](https://img.shields.io/badge/OpenWrt-25.12-00b5e2.svg)](https://openwrt.org/)
[![Arch](https://img.shields.io/badge/arch-aarch64%20%2F%20cortex--a53-orange.svg)](#1-产物与架构)

---

## 上游项目与致谢

- **上游项目**：[**DyMode/MiCast-Go**](https://github.com/DyMode/MiCast-Go)（v0.1.2，MIT License）
- **上游作者与贡献者**：感谢 [DyMode](https://github.com/DyMode) 及 MiCast-Go 的所有贡献者。MiCast-Go 实现了 DLNA / 经典 AirPlay 投送、米家扫码登录、小米音箱发现与全屋播放、音频转码与流式输出等全部核心能力；本项目只是在其基础上完成了 OpenWrt 25.12 适配、LuCI 集成与小内存设备优化，**所有核心功能均来自上游**。
- 上游发布的 ARM64 版本中的静态 `ffmpeg` 音频运行时也被本项目直接复用（见 [第 11 节](#11-许可与致谢)）。
- 本项目为社区第三方移植，非上游官方发布；如遇上游核心功能问题，建议同时反馈给上游项目。
- 本人不会编程，项目为AI移植，仅在自己的路由器上测试通过，不保证可用性。
---

## 相对上游的修改内容

本项目基于上游 **MiCast-Go v0.1.2**（commit `8bb27f9`）源码。以下按模块列出相对上游的**全部新增与修改**，未提到的上游文件均保持原样。

### 1. 服务端 Go 源码（`micast-go/`）

| 文件 | 类型 | 修改说明 |
| --- | --- | --- |
| `cmd/micast-go/main.go` | 修改 | 识别 `micast-go ctl ...` 子命令；新增 `--cache-dir`（缓存目录，适配 OpenWrt `/tmp` tmpfs）与 `--log-file`（日志文件输出）参数 |
| `cmd/micast-go/logging.go` | 新增 | 日志同时写 stderr 与日志文件，超过 5 MiB 轮转为 `.1`，供 LuCI 日志页读取 |
| `cmd/micast-go/ctl.go` | 新增 | **本机管理 CLI**：读取 `access.key` 作为 Bearer token 调用上游管理 API，只输出单个 JSON，供 procd、脚本与 LuCI rpcd 插件调用（不重新实现任何协议） |
| `cmd/micast-go/ctl_test.go` | 新增 | `ctl` 命令映射、参数校验、密码生命周期、错误透传的单元测试 |
| `internal/playback/media.go` | 修改 | **流式解码**：MP3/FLAC/WAV/OGG/AAC 等直接使用 HTTP 响应流送入 FFmpeg 标准输入，不再整首下载到缓存目录；仅对需要随机定位的 MP4/M4A 容器临时落盘；新增 WAV 头时长推导；移除额外 probe 进程相关代码 |
| `internal/playback/start.go` | 修改 | 解码进程通过 `pipe:0` 读取媒体流（`-protocol_whitelist pipe`）；流式输入时 `-ss` 放在 `-i` 之后；解码固定 `-threads 1`；时长来自 WAV 头或解码进程 stderr，不再启动单独的探测进程 |
| `internal/playback/prefetch.go` | 修改 | 禁用下一曲预取（保留接口与队列/自动切歌逻辑），避免当前曲目与下一曲两份媒体同时占用内存盘 |
| `internal/playback/engine.go` | 修改 | 移除预取状态字段与调用；引擎初始化时清理缓存目录中上次异常退出遗留的 `media-*` 文件 |
| `internal/playback/lifecycle.go` | 修改 | 移除预取清理调用 |
| `internal/playback/media_test.go` | 新增 | 流式不落盘、MP4 落盘、失败请求不留缓存、WAV 时长推导等测试 |
| `internal/playback/prefetch_test.go` | 修改 | 验证预取不再发起 HTTP 请求 |

`micast-go ctl` 支持的命令：

```
micast-go ctl [--runtime runtime.json] [--addr host:port] [--data-dir dir] <命令> [参数]
```

- 只读：`ping`、`status`、`access`、`routes`、`playback [--route]`、`diagnostics`、`diagnostics-export`
- 米家登录：`qr-start`、`qr-image --id`、`qr-poll --id`、`logout`
- 设备：`devices-refresh`、`devices-clear`、`device-update --id [--joined 0|1 --whole-house --volume --delay --format --muted]`
- 设置：`settings [--name --format --mode --selected --volume-mode]`
- 播放控制：`control --action play_url|play|pause|stop|volume [--route --url --volume --audio-id]`
- 访问密码：`password --enabled 0|1 [--password --current]`

### 2. OpenWrt 服务包（`openwrt/package/micast-go/`，新增）

- `Makefile`：OpenWrt SDK 包定义（分发 `prebuilt/` 二进制与 FFmpeg，安装 init 脚本、默认配置、keep.d、许可证）。
- `files/etc/init.d/micast-go`：**procd** 启动脚本
  - 通过 `ubus call network.interface.<iface> status` + `jsonfilter` 解析 LAN IPv4（失败回退 UCI），接口未就绪时由 interface trigger 自动重载；
  - 写入 `/var/run/micast-go/runtime.json`（不含凭据）供 `ctl` 与 LuCI 定位服务；
  - 启动前清理异常退出遗留的 `media-*` 临时文件；
  - 环境变量 `GOGC=50`、`GOMEMLIMIT` 默认 `24MiB`，`respawn 3600 5 0`。
- `files/etc/config/micast-go`：UCI 默认配置（`enabled/interface/listen/airplay_listen/advertise_ip/data_dir/cache_dir/ffmpeg/log_file/gomemlimit`）。
- `files/lib/upgrade/keep.d/micast-go`：`sysupgrade` 时保留 `/etc/micast-go`（米家登录凭据与播放设置）。
- `files/licenses/`：上游 MIT 许可证及 FFmpeg/LAME/musl/Zig/Go 依赖等上游组件许可证。
- `prebuilt/usr/bin/micast-go`：静态编译的 aarch64 Go 二进制。
- `prebuilt/usr/libexec/micast-go/ffmpeg`：复用上游 ARM64 发布包中的静态 FFmpeg 7.1.5 音频运行时（构建时校验 sha256）。

### 3. LuCI 应用（`openwrt/package/luci-app-micast-go/`，新增）

- `Makefile`：标准 `luci.mk` 应用包（`LUCI_DEPENDS:=+luci-base +micast-go`，`LUCI_PKGARCH:=all`）。
- `root/usr/share/luci/menu.d/luci-app-micast-go.json`：菜单 **服务 → 小米音箱投屏**，子页面：概览 / 设置 / 日志。
- `root/usr/share/rpcd/acl.d/luci-app-micast-go.json`：最小权限 ACL（仅 `luci.micast` 与 `uci` 的 `micast-go`）。
- `root/usr/share/rpcd/ucode/micast.uc`：**rpcd ucode 插件**，注册 `luci.micast` ubus 对象，所有方法通过 `micast-go ctl` 调用本机管理 API；提供 `overview / qr_start / qr_image / qr_poll / logout / refresh_devices / clear_devices / update_device / update_settings / control / password / service / log / log_clear`。
- 前端视图（`htdocs/luci-static/resources/view/micast-go/`）：
  - `common.js`：共享 RPC 声明与辅助函数（以 `baseclass.extend` 形式导出，兼容 LuCI `require ... as ...` 类加载机制）；
  - `overview.js`：服务状态与启停、米家扫码登录弹窗、投送入口、音箱逐项设置（投送开关/全屋/格式/静音/延迟/音量）、链接播放；
  - `settings.js`：UCI 选项表单、播放设置（全屋名称/默认格式/音量模式）、独立管理页访问密码；
  - `log.js`：日志查看（自动刷新）与清空。
  - 所有动态文本均以文本节点数组形式渲染，避免注入。
- `root/etc/uci-defaults/80_luci-app-micast-go`：安装后清理 LuCI 缓存并重载 rpcd。

### 4. 构建与打包脚本（`scripts/`，新增）

- `scripts/build.sh`：检查 Go 1.26+ → 静态编译 aarch64 `micast-go` → 校验 FFmpeg sha256 → 调用打包脚本。
- `scripts/build-apk.sh`：无需 OpenWrt SDK，使用 apk-tools v3（`apk mkpkg`）直接生成 `aarch64_cortex-a53`、`aarch64_generic` 两个服务包与一个 `noarch` LuCI 包；写入 `depends: libc`、安装/卸载脚本、以及 `/lib/apk/packages/micast-go.conffiles_static`（使 OpenWrt 25.12 `sysupgrade` 保留 `/etc/config/micast-go`）；非 root 构建时通过 `unshare -r` 保证包内属主为 `root:root`。

### 5. 低内存优化（r3）

针对 128–256 MiB 内存路由器投屏时内存突增被 OOM kill 的问题：

1. **流式解码**：不再把整首媒体下载到 `/tmp`（tmpfs）后再交给 FFmpeg，改为 HTTP → 管道 → FFmpeg 标准输入；只有 MP4/M4A 临时落盘。
2. **取消预取**：不再预取下一曲，峰值不同时持有两首媒体。
3. **限制 Go 运行时内存**：默认 `GOMEMLIMIT` 从早期版本的 `96MiB` 降为 `24MiB`，并增加 `GOGC=50`；升级脚本自动把旧默认值迁移为 `24MiB`（不覆盖用户自定义值）。
4. **清理与精简**：启动时清理遗留临时文件；解码进程固定单线程；不再启动额外 probe 进程（WAV 从头部计算时长，其他格式解析解码进程 stderr）。

### 6. 真机修复记录（r2）

在真实 OpenWrt 25.12 路由器的 LuCI 中验证并修复：

- `common.js` 改为 `baseclass.extend(...)` 导出，修复 `"view.micast-go.common" factory yields invalid constructor`；
- 修正 `ui.showModal` 按钮用法（LuCI 25.12 第三参数为 CSS 类名）；
- 恢复设置页默认“保存并应用”按钮；
- 修正 rpcd ucode 参数类型校验问题（布尔/数字参数统一按字符串传递，`log` 的 `lines` 声明为数字）。

---

## 1. 产物与架构

构建产物在 `dist/`，也会随 GitHub Release 发布：

| 文件 | 适用固件 | 说明 |
| --- | --- | --- |
| `micast-go_0.1.2-r3_aarch64_cortex-a53.apk` | `aarch64_cortex-a53`（mediatek/filogic、qualcommax、bcm27xx/bcm2710、sunxi/cortexa53 等，常见于 ARM Cortex-A53 路由器） | 服务端 + 静态 FFmpeg 音频运行时 |
| `micast-go_0.1.2-r3_aarch64_generic.apk` | `aarch64_generic`（armsr/armv8、rockchip/armv8 等） | 同上，仅包架构字段不同 |
| `luci-app-micast-go_0.1.2-r3_noarch.apk` | 任意架构 | LuCI 应用（依赖 `luci-base`、`micast-go`） |

两个 `micast-go` 包内的二进制完全相同（纯静态 aarch64 ELF，不依赖 OpenWrt libc 版本），按路由器固件的包架构选用其一即可：

```sh
apk --print-arch
```

- 输出 `aarch64_cortex-a53` → 使用 `..._aarch64_cortex-a53.apk`
- 输出 `aarch64_generic` → 使用 `..._aarch64_generic.apk`

> OpenWrt 25.12 的包管理器是 **apk（apk-tools v3，ADB 格式 `.apk`）**，不再是 opkg 的 `.ipk`，本项目不提供 `.ipk`。

---

## 2. 安装

### 2.1 命令行安装

把两个 apk 传到路由器（如 `/tmp`），然后：

```sh
apk add --allow-untrusted /tmp/micast-go_0.1.2-r3_aarch64_cortex-a53.apk
apk add --allow-untrusted /tmp/luci-app-micast-go_0.1.2-r3_noarch.apk
```

（`aarch64_generic` 固件把第一个文件名中的架构替换为 `aarch64_generic`。）

也可以直接在路由器上从 Release 下载：

```sh
cd /tmp
wget https://github.com/zjawm2002/micast-go-openwrt/releases/latest/download/micast-go_0.1.2-r3_aarch64_cortex-a53.apk
wget https://github.com/zjawm2002/micast-go-openwrt/releases/latest/download/luci-app-micast-go_0.1.2-r3_noarch.apk
apk add --allow-untrusted ./micast-go_0.1.2-r3_aarch64_cortex-a53.apk ./luci-app-micast-go_0.1.2-r3_noarch.apk
```

安装 `micast-go` 后会自动 `enable` 并尝试 `start` 服务；若安装时 LAN 接口尚未就绪，服务会在接口上线后自动启动。也可以手动控制：

```sh
/etc/init.d/micast-go enable
/etc/init.d/micast-go start
```

### 2.2 通过 LuCI 安装

在 LuCI 的“系统 → 软件包”页面上传并安装两个 `.apk` 文件（先装 `micast-go`，再装 `luci-app-micast-go`）。安装完成后刷新 LuCI 页面。

### 2.3 打开界面

- **LuCI**：左侧菜单“服务（Services）→ 小米音箱投屏”
- **独立管理页**：`http://<路由器IP>:42310`（可在“设置”页开启访问密码）

---

## 3. 配置

配置文件：`/etc/config/micast-go`（sysupgrade 时保留；已通过 `/lib/apk/packages/micast-go.conffiles_static` 纳入 OpenWrt 配置备份机制）。

| 选项 | 默认值 | 说明 |
| --- | --- | --- |
| `enabled` | `1` | 是否随系统启动服务 |
| `interface` | `lan` | 用于解析对外通告 IPv4、绑定 SSDP 组播的 LAN 逻辑接口 |
| `listen` | `0.0.0.0:42310` | 管理页、音频流 `/stream/...`、DLNA 描述所在 HTTP 服务监听地址 |
| `airplay_listen` | `0.0.0.0:42510` | 经典 AirPlay（RAOP）监听地址 |
| `advertise_ip` | 空（自动） | 手动指定通告给音箱/手机的 IPv4；留空取 `interface` 的地址 |
| `data_dir` | `/etc/micast-go` | 配置 `config.json` 与米家登录凭据（`account.enc`/`account.key`、`access.key`）存放目录，权限 0700 |
| `cache_dir` | `/tmp/micast-go/cache` | 媒体缓存目录。MP3/FLAC/WAV/OGG/AAC 直接流式解码不落盘；只有需要随机定位的 MP4/M4A 容器会临时落盘，播放结束/下次启动自动清理 |
| `ffmpeg` | `/usr/libexec/micast-go/ffmpeg` | 随包提供的静态 FFmpeg 音频运行时 |
| `log_file` | `/var/log/micast-go.log` | 日志文件，同时写入 syslog（`logread -e micast-go`） |
| `gomemlimit` | `24MiB` | Go 运行时 `GOMEMLIMIT` 软内存上限（同时启用 `GOGC=50`）。128–256 MiB 内存路由器建议 16–32 MiB |

修改 `/etc/config/micast-go` 后：

```sh
/etc/init.d/micast-go reload
```

（在 LuCI“设置”页保存并应用会自动触发重载。）

**播放与访问设置**（全屋名称、默认输出格式、手机音量模式、管理页密码）保存在 `data_dir/config.json` 中，在 LuCI“设置”页或独立管理页中修改并立即生效，无需重启服务。

---

## 4. LuCI 界面说明

### 概览（`/cgi-bin/luci/admin/services/micast-go/overview`）

- **服务状态**：运行状态、版本、管理地址、监听地址、LAN 接口、日志文件；启动 / 停止 / 重启 / 刷新。
- **米家账号**：登录状态、账号（脱敏）、发现音箱数量；“扫码登录”（弹出二维码，每 2.5 秒轮询，确认后自动刷新设备）、“刷新设备”、“退出账号”。
- **投送入口**：全屋入口与各音箱入口的名称、类型（DLNA / AirPlay）、DLNA 设备描述 URL（可复制）、播放状态、错误信息，以及暂停 / 继续 / 停止控制。
- **音箱**：每台音箱的发现状态、音箱回报、启用投送入口、加入全屋播放、输出格式（默认 / MP3 / FLAC / WAV / PCM）、静音、延迟（0～5000 ms）、音量滑块。修改即时下发。
- **链接播放**：输入音频 URL 选择投送入口播放，并可暂停 / 继续 / 停止。

### 设置（`/cgi-bin/luci/admin/services/micast-go/settings`）

- UCI 选项表单（`enabled`、`interface`、`advertise_ip`、`listen`、`airplay_listen`、`data_dir`、`cache_dir`、`ffmpeg`、`log_file`、`gomemlimit`），保存并应用后自动重载服务。
- 播放与访问设置：全屋播放名称、默认输出格式、手机音量模式、独立管理页访问密码（开启/关闭/修改）。

### 日志（`/cgi-bin/luci/admin/services/micast-go/log`）

- 显示 `log_file` 末尾内容（默认 300 行），支持手动刷新、每 5 秒自动刷新、清空日志。
- 若日志文件尚不存在，回退读取 `logread` 中包含 `micast` 的日志。

### 命令行（`micast-go ctl`）

新增的 `micast-go ctl` 用于本机脚本与 LuCI 集成，例如：

```sh
micast-go ctl status
micast-go ctl control --action play_url --route <route> --url <音频URL>
micast-go ctl settings --name "客厅" --format mp3
micast-go ctl devices-refresh
micast-go ctl password --enabled 1 --password '<新密码>'
```

执行结果输出单个 JSON 对象；失败时输出 `{"error":"..."}` 且退出码为 1。完整命令清单与参数见 `micast-go/cmd/micast-go/ctl.go`。

---

## 5. 运行机制与目录

- 启动脚本：`/etc/init.d/micast-go`（procd，`USE_PROCD=1`）
  - 读取 UCI 配置，通过 `ubus call network.interface.<iface> status` + `jsonfilter` 解析 LAN IPv4（失败回退 `uci get network.<iface>.ipaddr`）；接口未就绪时返回失败，并由 procd interface trigger 在接口上线/地址变化时 `reload`。
  - 写入 `/var/run/micast-go/runtime.json`（不含凭据），供 `micast-go ctl` 与管理插件定位服务；`ctl` 的通配监听地址自动映射到回环地址 `127.0.0.1:<port>`。
  - 启动前清理缓存目录中上次异常退出遗留的 `media-*` 临时文件；通过 `procd_set_param env "GOGC=50" "GOMEMLIMIT=..."` 限制 Go 运行时内存，配置 `respawn 3600 5 0` 与日志重定向。
- 运行文件：
  - `/usr/bin/micast-go`：静态 Go 二进制（含 `micast-go ctl` 子命令）
  - `/usr/libexec/micast-go/ffmpeg`：静态仅音频版 FFmpeg（来自上游 ARM64 发布包，sha256 固定校验）
  - `/etc/micast-go/`：配置与米家凭据（`/lib/upgrade/keep.d/micast-go` 在 sysupgrade 时保留）
  - `/var/run/micast-go/runtime.json`、`/var/run/micast-go.pid`、`/var/log/micast-go.log`
- rpcd 插件：`/usr/share/rpcd/ucode/micast.uc`，注册 ubus 对象 `luci.micast`。所有方法通过 `micast-go ctl --runtime /var/run/micast-go/runtime.json ...` 调用本机管理 API，不在插件里直接读写凭据文件。
- ACL：`/usr/share/rpcd/acl.d/luci-app-micast-go.json` 限定登录用户仅可访问 `luci.micast` 与 `uci` 的 `micast-go` 配置。
- 管理 API 监听在 `listen`（默认 `0.0.0.0:42310`），使用 `access.key`（32 字节随机值）作为 Bearer token。

---

## 6. 网络与防火墙注意事项

- 手机 / 电脑与路由器需在同一可互访网段（或已放通相关端口的 VLAN）。
- 需要放通的入站：
  - **UDP 1900**（SSDP 组播 `239.255.255.250:1900`）：OpenWrt 默认 `lan` 区域为 `ACCEPT`，一般无需额外配置；若启用了自定义防火墙或客户端在访客网络，请放行 UDP 1900 与组播。
  - **TCP 42310**（默认 `listen`）与 **TCP 42510**（AirPlay）：供 DLNA 描述、`/stream/...` 拉流、AirPlay 控制与音频传输。
- `advertise_ip` 必须是**手机与音箱都能访问到**的路由器 IPv4。若路由器有多个 LAN/桥接/VLAN，或使用了 Docker/旁路由等，请在配置中显式指定。
- 若使用访客网络或开启了客户端隔离，DLNA/AirPlay 将无法被发现。

---

## 7. 低内存路由器优化（r3）

部分路由器（例如 128–256 MiB 内存的 IPQ 平台）在投屏时会出现内存突然升高并被 OOM killer 杀死，r3 从四个方面处理：

1. **不再整首缓存到 tmpfs**：r2 及更早版本会先把整首媒体下载到 `cache_dir`（默认 `/tmp`，即内存盘）再由 FFmpeg 解码，同时还会预取下一曲，遇到 FLAC/WAV 等大文件时等于把几十 MB 媒体放进内存。r3 改为把 HTTP 响应直接通过管道送入 FFmpeg 标准输入解码（`-i pipe:0`），内存中只保留当前几秒的 PCM 缓冲；只有 MP4/M4A 这类需要随机定位的容器才临时落盘，且不再预取下一曲。
2. **限制 Go 运行时内存**：默认 `GOMEMLIMIT` 从 `96MiB` 下调为 `24MiB`，并在 procd 环境变量中增加 `GOGC=50`，让 Go 堆在投屏时更早回收、不会无界增长。升级时若检测到配置仍是旧默认值 `96MiB`，会自动迁移为 `24MiB`（不覆盖手动设置的值）。
3. **清理异常遗留文件**：服务启动时清理 `cache_dir` 下可能由上次 OOM 遗留的 `media-*` 文件，避免剩余内存越来越少。
4. **降低解码进程开销**：解码 FFmpeg 固定 `-threads 1`；容器时长改由解码进程的 stderr 输出解析（WAV 从头部计算），不再额外启动一个 probe FFmpeg 进程。

建议：内存 128–256 MiB 的设备保持默认 `gomemlimit '24MiB'`；如果仍偏紧可降至 `16MiB`。若主要播放 M4A/MP4 且文件较大，可把 `cache_dir` 指向外置存储/U 盘，避免临时文件占用内存盘。

---

## 8. 构建

### 8.1 使用本仓库脚本（无需 OpenWrt SDK）

适用于 Linux aarch64 主机（本仓库在 UOS aarch64 上验证）：

```sh
./scripts/build.sh
```

前置条件：Go ≥ 1.26（位于 PATH，或通过环境变量 `GO=/path/to/go` 指定，脚本也会查找 `.toolchain/go/bin/go`）、`python3`、`curl`；若主机没有 apk-tools v3，脚本会尝试自动下载 `apk-tools-static` 到 `.toolchain/apk/apk.static`。

脚本会：

1. 静态编译 `micast-go/`（`CGO_ENABLED=0 GOOS=linux GOARCH=arm64`，`-trimpath -ldflags "-s -w"`）到 `openwrt/package/micast-go/prebuilt/usr/bin/micast-go`。
2. 校验随包 FFmpeg 的 sha256（与上游 `packaging/fnos/audio-runtime-lock.json` 一致）。
3. 调用 `scripts/build-apk.sh` 生成 3 个 `.apk` 到 `dist/`。

仅打包（二进制已存在时）：

```sh
./scripts/build-apk.sh [版本号] [发行号]
# 例如: ./scripts/build-apk.sh 0.1.2 3
```

可用环境变量：`ARCH_LIST="aarch64_cortex-a53 aarch64_generic"`、`APK_BIN=/path/to/apk`。

> 非 root 用户构建时，打包脚本通过 `unshare -r` 使包内文件属主为 `root:root`；若系统不支持无特权 user namespace，包内属主会是当前用户，建议在 root 或支持 user namespace 的环境打包。

### 8.2 使用 OpenWrt SDK / 源码树

`openwrt/package/` 下提供标准 OpenWrt 包定义：

- `openwrt/package/micast-go/Makefile`：直接分发 `prebuilt/` 中的二进制与 FFmpeg（`DEPENDS` 为空，包架构随 SDK 目标架构），安装 init 脚本、默认配置、keep.d、许可证；`postinst` 启用并启动服务，`prerm` 停止并禁用。
- `openwrt/package/luci-app-micast-go/Makefile`：`luci.mk` 风格，`LUCI_DEPENDS:=+luci-base +micast-go`，`LUCI_PKGARCH:=all`。

将这两个目录复制到 OpenWrt 25.12 源码树的 `package/`（或 SDK 的 `package/`），选择目标架构（如 `mediatek/filogic` 的 `aarch64_cortex-a53`）后编译即可：

```sh
make package/micast-go/compile V=s
make package/luci-app-micast-go/compile V=s
```

（这两个 Makefile 按 OpenWrt 25.12 / LuCI 约定编写，尚未在真实 SDK 中编译；脚本构建的 `.apk` 已在真实 OpenWrt 25.12 设备与 25.12.7 rootfs 中安装验证。）

---

## 9. 目录结构

```
.
├── dist/                         # 构建好的 .apk 安装包（r3）
├── docs/
│   └── OPENWRT_PORT.md           # 移植说明、接口与验证记录
├── micast-go/                    # 移植后的 Go 源码（基于上游 MiCast-Go v0.1.2）
│   ├── cmd/micast-go/            # main、ctl 子命令、日志轮转
│   ├── internal/                 # 上游核心（dlna、raop、playback、audio、xiaomi、server 等）
│   └── ...
├── openwrt/package/
│   ├── micast-go/                # 服务包定义、init/config、prebuilt 二进制与 FFmpeg、许可证
│   └── luci-app-micast-go/       # LuCI 应用：menu.d、acl.d、rpcd ucode 插件、JS 视图
├── scripts/
│   ├── build.sh                  # 编译 + 校验 + 打包入口
│   └── build-apk.sh              # apk-tools v3 打包脚本
├── LICENSE
└── README.md
```

---

## 10. 验证情况与已知限制

已验证：

- `micast-go` 全部 Go 单元测试通过（`go test ./...`，含新增 `ctl_test.go`、`media_test.go` 等）。
- 使用本地编译的 `ucode` 加载 rpcd 插件逻辑，与真实服务端联调 `overview / update_settings / update_device / control / log / service / password / qr_image` 通过。
- 生成的 `.apk` 在 OpenWrt 25.12.7 `armsr/armv8` rootfs 中通过 apk-tools 3.0.15 安装成功，文件、权限、`depends`、`conffiles_static` 均正确。
- **真机验证**：在 OpenWrt 25.12-SNAPSHOT（`qualcommax/ipq50xx`，`aarch64_cortex-a53`，约 173 MiB 内存）上安装 r1→r2→r3，服务运行正常；使用 jsdom 加载路由器真实 LuCI 页面（概览/设置/日志）并模拟交互，无 JS 错误，扫码弹窗、保存播放设置、日志显示均正常。
- **内存优化验证**：`go test ./...` 全部通过；随包静态 FFmpeg 实测解码峰值约 3 MB、MP3 编码约 3 MB、FLAC 编码约 10 MB；31 MB WAV 与 FLAC 样本经流式接口完整解码且缓存目录为空；真机 `GOGC=50`、`GOMEMLIMIT=24MiB` 生效，旧配置 `96MiB` 自动迁移为 `24MiB`，空闲 RSS 约 13 MB。

尚未验证 / 已知限制：

- 未在多种 ARM Cortex-A53 路由器固件上广泛测试；投送链路依赖米家账号与局域网设备，不同小米音箱固件的表现可能与上游一致地存在差异。
- LuCI 页面通过 jsdom 加载真实页面验证，但未在真实桌面/手机浏览器中逐项点击验证。
- 语音/带屏音箱的歌曲信息显示由小米曲库与固件决定，与上游一致。
- MP4/M4A 容器仍需临时落盘（默认在 `/tmp`），播放大体积 M4A 时建议将 `cache_dir` 改到外置存储。
- 非 aarch64（如 armv7）目标未提供随包 FFmpeg，需自行安装 OpenWrt 的 ffmpeg 并指向 `ffmpeg` 配置项。

---

## 11. 许可与致谢

- 上游项目：[**DyMode/MiCast-Go**](https://github.com/DyMode/MiCast-Go)（MIT License），感谢上游作者与所有贡献者。
- 本移植新增的 OpenWrt 打包、LuCI 集成、`ctl` 子命令与内存优化代码：MIT License（见 [LICENSE](LICENSE)）。
- 随包 FFmpeg 音频运行时来自上游 ARM64 发布包（FFmpeg 7.1.5，LGPL-2.1-or-later，含 LAME/musl/Zig 等组件），许可证原文随包安装至 `/usr/share/micast-go/licenses/`；对应源码与构建材料见包内 `FFMPEG-SOURCES.txt` 及上游发布页。
- Go 依赖模块许可证见 `/usr/share/micast-go/licenses/upstream/go-modules/`。
