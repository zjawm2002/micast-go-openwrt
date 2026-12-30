# OpenWrt 25.12 移植说明

本文记录从上游 [DyMode/MiCast-Go](https://github.com/DyMode/MiCast-Go) v0.1.2 移植到 OpenWrt 25.12（aarch64）的改动、接口与验证过程。

## 1. 移植目标与约束

- 目标系统：OpenWrt 25.12，包管理为 **apk-tools v3**（ADB 格式 `.apk`），init 为 procd，Web 管理为 LuCI（现代 JS 视图 + rpcd ucode 插件）。
- 目标 CPU：ARMv8-A aarch64（Cortex-A53）。OpenWrt aarch64 的包架构分为 `aarch64_cortex-a53` 与 `aarch64_generic`，两者运行的二进制相同，因此网络包同时生成两种架构的 apk。
- 约束：无 root 构建环境、无 OpenWrt SDK。采用「静态交叉编译 + 复用上游静态音频运行时 + 直接用 apk-tools v3 mkpkg 打包」的方案。

## 2. 上游源码改动（`micast-go/`）

上游代码来自 [DyMode/MiCast-Go](https://github.com/DyMode/MiCast-Go) v0.1.2（commit `8bb27f9`，模块名 `micastgo`，Go 1.26），不含上游 `.git` 目录。新增/修改如下：

### 2.1 `cmd/micast-go/main.go`

- `main()` 开头识别子命令：

  ```go
  if len(os.Args) > 1 && os.Args[1] == "ctl" {
      os.Exit(runCtl(os.Args[2:]))
  }
  ```

- 新增参数：
  - `--cache-dir`（默认 `data-dir/cache`）：对齐 OpenWrt 上缓存目录放在 tmpfs 的做法，传入 `receivers.Options.CacheDir`。
  - `--log-file`：配置日志文件输出（`setupLogFile`）。

### 2.2 `cmd/micast-go/logging.go`（新增）

- 日志同时写入 `stderr` 与 `--log-file` 指定的文件；文件超过 5 MiB 时轮转为 `.1`。
- 使用 `slog.NewTextHandler(io.MultiWriter(os.Stderr, file))`。这样 procd 的 `stdout/stderr` 重定向与 `/var/log/micast-go.log` 都有日志，LuCI 日志页也能读取文件。

### 2.3 `cmd/micast-go/ctl.go`（新增）与 `ctl_test.go`（新增）

`micast-go ctl` 是本机管理 CLI，供 procd/脚本与 LuCI 的 rpcd 插件调用。它读取 `access.key` 作为 Bearer token 调用管理 API，只输出单个 JSON：

```
micast-go ctl [--runtime runtime.json] [--addr host:port] [--data-dir dir] <命令> [参数]
```

- `--runtime` 默认 `/var/run/micast-go/runtime.json`（init 脚本写入）；从中读取 `addr`、`data_dir` 等，缺失时才用默认值（`127.0.0.1:42310`、`/etc/micast-go`）。通配监听地址回环化。
- 支持命令：
  - 只读：`ping`、`status`、`access`、`routes`、`playback [--route]`、`diagnostics`、`diagnostics-export`
  - 米家登录：`qr-start`、`qr-image --id`（返回 `{"image":"data:image/png;base64,..."}`）、`qr-poll --id`、`logout`
  - 设备：`devices-refresh`、`devices-clear`、`device-update --id [--joined 0|1 --whole-house --volume --delay --format --muted]`
  - 设置：`settings [--name --format --mode --selected --volume-mode]`（先 GET `/api/status` 取全量再 PUT，因为上游 PUT 是整体替换）
  - 播放控制：`control --action play_url|play|pause|stop|volume [--route --url --volume --audio-id]`
  - 访问密码：`password --enabled 0|1 [--password --current]`
- 失败输出 `{"error":"..."}` 且退出码 1。单元测试使用上游 `testsupport.Cloud` + 真实 `server.NewAccessControl` + `httptest`，覆盖命令映射、参数校验、密码生命周期与错误透传。

### 2.4 未改动部分

上游的 DLNA/RAOP 发现与协议实现、播放管线、米家云端协议、音频转码、管理 Web 页等保持原样。OpenWrt 的 LuCI 视图调用 `ctl`，而不是重新实现任何协议逻辑。

## 3. OpenWrt 服务包（`openwrt/package/micast-go`）

### 3.1 文件

- `Makefile`：OpenWrt SDK 包定义。由于二进制与 FFmpeg 以 `prebuilt/` 分发，`DEPENDS` 为空；安装 `files/` 下的 init/config/keep.d/licenses，`prebuilt/usr/bin/micast-go` → `/usr/bin/`，`prebuilt/usr/libexec/micast-go/ffmpeg` → `/usr/libexec/micast-go/`；`postinst` 启用并启动服务，`prerm` 停止并禁用；`/etc/config/micast-go` 标记为 conffile。
- `files/etc/init.d/micast-go`：procd 脚本
  - `USE_PROCD=1`，`START=90`。
  - 读取 UCI `micast-go.main` 的 `enabled/interface/listen/airplay_listen/advertise_ip/data_dir/cache_dir/ffmpeg/log_file/gomemlimit`。
  - `lan_ip_for`：优先 `ubus call network.interface.<iface> status | jsonfilter '@["ipv4-address"][0].address'`，失败回退 `uci get network.<iface>.ipaddr`。
  - 接口尚无 IPv4 时记录警告并返回失败，由 `procd_add_interface_trigger 'interface.*' "$iface" /etc/init.d/micast-go reload` 在接口就绪后自动重载。
  - 写 `/var/run/micast-go/runtime.json`（`addr/url/listen/airplay_listen/advertise_ip/interface/data_dir/cache_dir/ffmpeg/log_file`，不含凭据）。
  - 启动前清理 `cache_dir` 中遗留的 `media-*` 临时文件；`procd_set_param command ... --pid-file /var/run/micast-go.pid`、`env GOGC=50 GOMEMLIMIT=...`（默认 `24MiB`）、`respawn 3600 5 0`、`stdout/stderr 1`、`file /etc/config/micast-go`；`procd_add_reload_trigger 'micast-go'`。
  - `reload_service(){ stop; start; }`。
- `files/etc/config/micast-go`：默认配置，见 README 第 3 节。
- `files/lib/upgrade/keep.d/micast-go`：`/etc/micast-go`（登录凭据与 `config.json` 在 sysupgrade 时保留）。
- `files/licenses/`：上游 `LICENSE` 与 `licenses/upstream/`（FFmpeg/LAME/musl/Zig、Go 依赖模块许可证等），来自官方 ARM64 包。
- `prebuilt/usr/bin/micast-go`：由 `scripts/build.sh` 编译（aarch64 静态，stripped，约 8.4 MB）。
- `prebuilt/usr/libexec/micast-go/ffmpeg`：上游 ARM64 发布包中的静态 FFmpeg 7.1.5 音频运行时（2,373,320 字节，sha256 `655d6aabcc4544fae49f3ee512580b3a0e0b623123e1f2a558453ecfc423b5ce`），构建时强制校验。

### 3.2 apk 元数据（由 `scripts/build-apk.sh` 写入）

- `name: micast-go`，`version: 0.1.2-r3`（当前 Release 版本），`arch: aarch64_cortex-a53 | aarch64_generic`，`depends: libc`，`license: MIT AND LGPL-2.1-or-later`。
- 包内文件属主 `root:root`（非 root 环境通过 `unshare -r` 完成）。
- 配置文件登记：包内附带 `/lib/apk/packages/micast-go.conffiles` 与 `micast-go.conffiles_static`（`/etc/config/micast-go <sha256>`），使 OpenWrt 25.12 的 `sysupgrade` 能识别并保存用户修改过的配置（`sbin/sysupgrade` 的 `list_conffiles()` 读取该目录）。
- 安装脚本：`post-install` 启用并启动服务（`IPKG_INSTROOT` 非空时跳过，兼容离线 rootfs 构建）；`pre-deinstall` 停止并禁用服务。

## 4. LuCI 应用（`openwrt/package/luci-app-micast-go`）

### 4.1 菜单与权限

- `root/usr/share/luci/menu.d/luci-app-micast-go.json`：
  - `admin/services/micast-go`（标题“小米音箱投屏”，order 62，alias 到 overview；依赖 ACL `luci-app-micast-go` 与 uci `micast-go`）
  - 子项：`overview`（概览）、`settings`（设置）、`log`（日志），视图 `micast-go/overview|settings|log`。
- `root/usr/share/rpcd/acl.d/luci-app-micast-go.json`：
  - read：ubus `luci.micast` 的 `overview, qr_image, log`；write：`qr_start, qr_poll, logout, refresh_devices, clear_devices, update_device, update_settings, control, password, service, log_clear`；uci `micast-go` 读写。
- `root/etc/uci-defaults/80_luci-app-micast-go`：清理 LuCI 缓存并重载 rpcd。

### 4.2 rpcd ucode 插件（`root/usr/share/rpcd/ucode/micast.uc`）

- 每个方法调用 `micast-go ctl --runtime <RUNTIME_FILE> ...`（可用环境变量 `MICAST_GO_CTL`、`MICAST_GO_INIT`、`MICAST_RUNTIME_FILE` 覆盖路径，便于测试）。
- 参数经 shell 单引号转义；`ctl` 的 stdout JSON 用 `json()` 解析，空/非法输出包装为 `{"error": ...}`。
- `service` 仅接受 `start/stop/restart/reload`；`log` 读取 `runtime.log_file` 末尾 N 行，缺失时回退 `logread | grep -i micast | tail`；`log_clear` 清空日志文件。

### 4.3 前端视图

- `common.js`：`rpc.declare` 声明、`call()` 统一把 rpc 拒绝转为 `{error}`、通知/时间格式化/复制/状态标签等辅助函数；以 `'require baseclass'; return baseclass.extend({...})` 导出，符合 LuCI `require ... as ...` 的类加载方式。
- `overview.js`：概览页，3 秒轮询；包含服务状态、米家账号与扫码弹窗（2.5 秒轮询）、投送入口、音箱逐项设置、链接播放。
- `settings.js`：`form.Map('micast-go')` 渲染 UCI 选项，附加播放与访问设置区块（调用 `update_settings` / `password`）。
- `log.js`：日志页，5 秒自动刷新可开关、清空日志。
- 安全渲染：所有来自服务端/用户的数据均以**数组形式**传给 LuCI 的 `E()`（作为文本节点），避免 `dom.append` 对字符串子节点使用 `innerHTML` 导致注入；`href` 仅用于服务端运行时生成的 `rt.url`。

## 5. 构建流水线

### 5.1 `scripts/build.sh`

- `--arch arm64|armv7`、`--version`、`--release`、`--skip-apk`。
- 准备/检查 Go（`.toolchain/go`，Go 1.26.12）、静态编译 `micast-go`、校验 FFmpeg sha256、准备 apk-tools（`.toolchain/apk/apk.static`），最后 `exec scripts/build-apk.sh`。
- Go 构建参数：`CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -buildvcs=false -ldflags "-s -w"`。

### 5.2 `scripts/build-apk.sh`

- 组装 stage 目录 → `apk mkpkg --info ... --script post-install/pre-deinstall --files --output --no-xattrs`。
- 一次生成 `aarch64_cortex-a53`、`aarch64_generic` 两个服务包与一个 `noarch` LuCI 包。
- 校验打包输入文件存在、FFmpeg sha256 正确。

## 6. 验证记录

以下验证均在本工作区完成（主机为 aarch64 UOS，非 root）：

1. **Go 测试**：`go test ./...` 全部通过（新增 `cmd/micast-go/ctl_test.go`）。
2. **ctl 联调**：宿主机直接运行本次构建的 aarch64 二进制（`--listen 127.0.0.1:42399 --no-receivers --no-discovery`），`ctl status/settings/control/...` 返回预期 JSON 与中文错误信息（如 `{"error":"请先连接米家账号"}`）。
3. **rpcd 插件联调**：本地编译 `ucode` + `libjson-c`，加载转换后的插件模块，调用 `overview`（`running=true version=0.1.2`）、`update_settings`（持久化 `name`/`format`）、`update_device`（缺失设备报“音箱不存在”）、`control`、`log`、`service`（非法动作报“无效的服务操作”）、`password` 开关、`qr_image`（无效 id 报二维码过期）均符合预期。
4. **apk 安装验证**：在 OpenWrt 25.12.7 `armsr/armv8` rootfs（`/tmp/owrt_test`）中，用 apk-tools 3.0.15 安装本次构建的 `aarch64_generic` 服务包与 `noarch` LuCI 包成功：
   - `adbdump` 确认 `depends: libc`、`arch`、`installed-size`、`conffiles_static`、安装/卸载脚本与文件权限（二进制/FFmpeg/init/ucode 0755，配置/JS 0644）。
   - 文件落盘位置正确（`/usr/bin/micast-go`、`/usr/libexec/micast-go/ffmpeg`、`/etc/config/micast-go`、`/etc/init.d/micast-go`、`/usr/share/rpcd/ucode/micast.uc`、`/www/luci-static/resources/view/micast-go/*`）。
   - 包内 LuCI 文件与工作区源码一致（`diff -q` 通过）。
5. **JS 语法检查**：`common.js`、`overview.js`、`settings.js`、`log.js` 均通过 `node --check`。

## 7. 已知限制与后续事项

- 已在真实 aarch64 Cortex-A53 路由器（OpenWrt 25.12-SNAPSHOT）上安装并验证服务、LuCI 页面（jsdom 加载真实页面 + 模拟交互）与内存配置；完整投送链路仍依赖米家账号与局域网内的小米音箱，未在多种固件/音箱型号上广泛测试。
- LuCI 页面通过 jsdom 加载真实页面验证，但未在真实桌面/手机浏览器中逐项点击验证；如遇显示或交互问题请反馈。
- `openwrt/package/*/Makefile` 仅按 OpenWrt 25.12/LuCI 约定编写，未在真实 SDK 中编译；发布的 `.apk` 由 `scripts/build-apk.sh` 直接打包。
- 若路由器 `lan` 接口为静态地址、桥接或存在多网段，请显式设置 `advertise_ip`；SSDP 依赖 UDP 1900 组播可达。
- MP3/FLAC/WAV/OGG/AAC 已改为流式解码，不再把整首媒体写入 `/tmp`；但 MP4/M4A 容器仍需要临时文件（默认在 `/tmp`），播放大体积 M4A 时需注意内存，可将 `cache_dir` 改到外置存储。
- 语音/带屏音箱的歌曲信息显示由小米曲库与固件决定，与上游一致。

## 7.1 r2 修复记录（真机验证）

在 OpenWrt 25.12-SNAPSHOT（`qualcommax/ipq50xx`，`aarch64_cortex-a53`）真机上安装 r1 后出现 LuCI 报错
`TypeError: "view.micast-go.common" factory yields invalid constructor`，r2 修复如下：

- `common.js`：LuCI 的 `require X as Y` 会把模块工厂返回值当作类并执行 `new`，因此共享模块必须继承 LuCI 类系统（`'require baseclass'; return baseclass.extend({ ... })`），不能返回普通对象。
- `overview.js`：LuCI 25.12 的 `ui.showModal(title, children, ...classes)` 第三参数是 CSS 类名而非按钮数组，将“关闭”按钮放入 `children` 的 `.button-row` 中；下拉选项文本改为数组文本节点。
- `settings.js`：移除误加的 `handleSave/handleSaveApply/handleReset = null`，恢复页面底部“保存并应用”按钮；密码 `enabled` 以字符串 `'1'/'0'` 传给 rpcd。
- rpcd 参数类型：rpcd ucode 插件按 `args` 中的默认值类型做校验（字符串参数不接受 JSON 布尔/数字）。`update_device` 的布尔与数字字段在 JS 侧统一转为字符串；`log` 的 `lines` 声明为数字 `0`。修复前 `log` 传入数字 300 会被 rpcd 以 `Invalid argument` 拒绝，日志页显示为空。
- 升级到 `0.1.2-r2` 后在路由器上通过 `apk add --allow-untrusted` 安装成功；服务运行正常；使用 jsdom 加载真实 LuCI 页面（概览/设置/日志）执行视图与交互（打开扫码弹窗获取二维码、保存播放设置、日志显示）均无 JS 错误。

## 7.2 r3 低内存优化记录（真机验证）

真机环境：OpenWrt 25.12-SNAPSHOT，`qualcommax/ipq50xx`（`aarch64_cortex-a53`），`MemTotal` 约 173 MiB，`/tmp` 为 86 MiB tmpfs，空闲可用内存约 40–45 MiB；安装 r1/r2 后用户反馈投屏时内存突然升高并被 kill。r3 修改如下：

- **流式解码（`internal/playback/media.go`、`start.go`）**
  - 新增 `openMedia`：HTTP 200 且非 MP4 容器时直接返回响应体，`decodeFile` 将 `media.stream` 接到 FFmpeg 的 stdin（`-protocol_whitelist pipe -i pipe:0`），不再 `os.CreateTemp` 整首下载。
  - 仅当响应头出现 `ftyp/moov/mdat/free/wide/skip` 或 URL 扩展名为 `.mp4/.m4a/.m4v/.m4b/.mov/.3gp/.3g2/.mj2` 时走 `spoolMedia` 落盘，以兼容 moov 在文件尾的 MP4/M4A。
  - 流式输入时 `-ss` 放在 `-i` 之后（解码并丢弃到目标位置）；文件输入仍使用输入侧 `-ss` 快速定位。
  - WAV 从 RIFF `fmt `/`data` 块和 `Content-Length` 计算时长（FFmpeg 对 WAV 管道输出 `Duration: N/A`）；其他格式从解码 FFmpeg 的 stderr 解析 `Duration:`（仅在缺少曲目元数据时开启 `-loglevel info`），不再启动额外的 probe 进程；解码进程固定 `-threads 1`。
  - `playback.New` 创建引擎时删除本引擎缓存目录中遗留的 `media-*` 文件。
- **禁用预取（`prefetch.go`）**：`PrefetchNext` 保留接口但不再下载，避免当前曲目 + 下一曲两份文件同时占用 tmpfs。`SetNextAVTransportURI` 的队列状态与自动切歌逻辑保持不变，下一曲在真正开始时再流式打开。
- **内存参数**：procd 环境变量 `GOGC=50`、默认 `GOMEMLIMIT=24MiB`；`post-install` 在检测到 `micast-go.main.gomemlimit` 仍为 r2 旧默认值 `96MiB` 时迁移为 `24MiB`。
- **验证**
  - `go test ./...` 全部通过（playback/dlna/audio 同时用系统 FFmpeg 与随包静态 FFmpeg 运行）。
  - 新增测试：流式 WAV 不产生缓存文件、MP4 魔数/扩展名触发落盘、失败请求不留缓存、WAV 时长推导、预取不发起 HTTP 请求。
  - 随包静态 FFmpeg 内存实测（3 分钟 44.1 kHz 立体声样本）：解码 FLAC 峰值约 3.0 MB，PCM→MP3 编码约 3.0 MB，PCM→FLAC 编码约 10.0 MB，说明 OOM 主因是整首媒体缓存进 tmpfs 与 Go 堆上限过高，而非 FFmpeg 本身。
  - 在真机上安装 `0.1.2-r3`：`/etc/init.d/micast-go restart` 后进程环境为 `GOGC=50`、`GOMEMLIMIT=24MiB`；`uci get micast-go.main.gomemlimit` 自动迁移为 `24MiB`；服务空闲 RSS 约 13 MB；jsdom 加载 LuCI 概览/设置页正常、无 JS 错误。

## 8. 上游与许可证

- 上游：<https://github.com/DyMode/MiCast-Go>（v0.1.2，MIT）。
- 本移植新增文件（`openwrt/`、`scripts/`、LuCI 视图、`ctl` 子命令、流式播放优化等）：MIT。
- 随包 FFmpeg 音频运行时（FFmpeg 7.1.5，LGPL-2.1-or-later，含 LAME/musl/Zig 等）来自上游 ARM64 发布包；许可证位于安装后的 `/usr/share/micast-go/licenses/`，源码与构建材料见 `FFMPEG-SOURCES.txt` 与上游发布页。
