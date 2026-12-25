# qBittorrent Admin for fnOS 测试报告

- 日期：2026-12-25（Asia/Shanghai）
- 版本：最终交付 **v1.0.4**（应用图标替换为新 `图标.png`，含 favicon/启动标志；v1.0.3 的双端口验收仍然有效）
- 测试设备：`192.168.1.111`，fnOS `1.2.1202`，Debian 12 x86_64，2 vCPU / 3.8 GiB RAM
- 管理入口：`http://192.168.1.111:25111/app/qbittorrent-admin/`（仅已登录飞牛管理员）
- 引擎：官方 `qbittorrent-nox` v5.3.1（官方 Docker 镜像 `qbittorrentofficial/qbittorrent-nox:latest-linux-amd64`，digest `sha256:73e661c8…a2044`）
- 最终包：[`../dist/qbittorrent-admin-1.0.4-x86.fpk`](../dist/qbittorrent-admin-1.0.4-x86.fpk)
  - 大小：125,620,141 字节
  - SHA-256：`dc67e82fdc2625c913880121443774f21793bc671b4920b6c18dfb9125c14958`
  - 包内含 `META-INF/signature.json`（RSA-SHA256，证书指纹 `a5691720…5993b8`，有效期 2026-12-02 至 2027-12-02）、`checksums.json`、`developer.crt`
  - 外层 25 个条目（含 `wizard/install`、`wizard/config`）；内层 `app.tgz` 72 个条目、解压约 157.3 MB；其中 `bin/qbittorrent-nox` SHA-256 为 `6a2acce31e35e574319603dc67f6fcbc55bad8aea8b6b68790147b8190dcaf38`；**不含 `transmission-daemon`、`rpc.go`、Transmission COPYING**。
- 最终 NAS 安装状态：`appcenter-cli list` 显示 `qbittorrent-admin / 1.0.4 / running`；安装目录服务器二进制 SHA-256 `58af4e8e7f894da1147bb22ada5ea2db9e6677b9c2bfaf10ce20d379fbbbc2d9`（因内嵌新图标/UI 而更新）；qBittorrent 二进制 SHA-256 仍为官方值 `6a2acce3…af38`。
- 最终交付运行实例（测试结束观测）：`qbittorrent-nox` PID `683683`、`qbittorrent-admin-server` PID `683703`，两者均为包用户 `qbittorrent-admin`；最终使用安装向导默认端口 `webui=19090`、`peer=51416`（`webui_port` / `peer_port` 文件值一致）。
- 旧应用未受影响：`transmission-admin` 的 `transmission-daemon` PID `546005`、网关 PID `546015` 以及 `Transmission-SeedArk` 的 PID `395555` 在整个测试期间未变化、未重启。

## 1. 自动化测试

| 项目 | 结果 |
| --- | --- |
| `cd src/backend && go test -v ./...` | **PASS**，29 个顶层测试全部通过，另有 `TestQBTorrentActionMapsToExpectedEndpoint` 的 6 个子用例通过；`ok qbittorrent-admin` |
| `go vet ./...` | 通过，无告警 |
| `node --check`（app.js 作为 ESM） | 通过 |
| `bash -n cmd/main` | 通过，LF 行尾 |
| `tools/build-package.ps1` | `go test` → Linux amd64 静态编译 → 官方二进制哈希校验 → fnpack 签名打包成功 |
| 源码品牌残留检查 | 管理 UI（排除官方未修改的 vendor SDK）无 `Transmission/transmission`；Go 运行时代码无 `a.rpc`/Transmission RPC 调用 |

单元测试覆盖：

- **配置初始化**：首次生成只绑定 `127.0.0.1`、`LocalHostAuth=false`、`/usr`/下载回退目录、无 qB 账号密码字段的 `qBittorrent.conf`；
  已有配置只更新强制安全项和端口，保留 `DefaultSavePath`、队列开关、旧用户名/哈希等非目标值；二次执行幂等；拒绝 `0.0.0.0`、0/超界端口、WebUI 与 peer 同端口；损坏非文本配置备份为 `.corrupt-*` 后重建；权限 `0600`（Linux）。
- **qBittorrent 客户端**：
  - `app/version` 去 `v` 前缀；`app/preferences` 全字段到 UI `SessionInfo` 的映射；`sync/maindata.server_state` 到速度/累计统计/备用模式的映射；自动保留 qB 回环会话 Cookie。
  - `normalizeQBState` 覆盖 `error/missingFiles/stoppedDL/stoppedUP/pausedDL/pausedUP/checking*/queued*/downloading/forcedDL/metaDL/forcedMetaDL/allocating/moving/stalledDL/uploading/forcedUP/stalledUP/unknown`。
  - `normalizeQBTorrent` 的 hash ID、进度、大小、速度、分享率、ETA、peer、时间、错误、stalled 字段。
  - `.torrent` v1 info-hash 的 bencode 解析、magnet 40 位 hex/base32 解析、`dn` 提取；畸形输入拒绝。
  - `SetDownloadDir` 发送 `save_path` 并回读，回读不一致时报错。
  - `SetSpeedLimits` KB/s→bytes/s 持久化与回读；禁用常规限速写 0；备用模式先读后写、相同状态重复保存不反转（幂等）。
  - `.torrent` multipart 上传字段与文件字节完整性；magnet `urls` 路径；重复添加 HTTP 409→`duplicate`；qB 400→类型化 `QBAPIError`。
  - HTTP(S) `.torrent` 异步添加：添加前快照列表、pending 响应后轮询发现新 hash/name 并回填引用。
  - start/stop/recheck/reannounce/delete 端点与 `deleteFiles=true/false` 映射；非法 hash、未知动作拒绝；非 2xx 类型化错误。
- **网关与静态资源**：`/app/qbittorrent-admin` 前缀、assets 类型、CSP、目录穿越拒绝；无网关身份 401、非管理员 403；缺 `X-Requested-With` 或使用旧 `transmission-admin` 标记均 403；非 JSON 写请求 415；`/healthz` 返回 `qbittorrent:"5.3.1"`、引擎不可用返回 503。
- **飞牛客户端（沿用旧测试）**：响应 envelope、`convertPath` 文档/实机两种形状、共享目录数组/`{paths}` 形状。

## 2. 构建与官方主程序

- 从 Docker Hub 官方组织拉取 `qbittorrentofficial/qbittorrent-nox:latest-linux-amd64`；镜像 label 版本 `5.3.1-1`，基于 Alpine 3.24.4。
- 官方二进制在容器内 `qbittorrent-nox --version` → `qBittorrent v5.3.1`；`app/buildInfo`：Qt 6.11.1、libtorrent 2.1.3.0、OpenSSL 3.5.9、Boost 1.92.0。
- 从该镜像提取未修改二进制及依赖闭包（musl loader、Qt6 Core/Network/Sql/Xml/DBus、SQLite/TLS/networkinformation 插件、ICU 数据、OpenSSL 等）到 `app/bin/runtime/`；补入镜像内 ICU `icudt78l.dat` 后在本机 fnOS 环境直接运行 `--version` 无告警。
- 通过显式 `ld-musl-x86_64.so.1 --library-path …` 启动，不安装系统库、不修改 ELF、不依赖 NAS Docker 常驻。构建脚本强制校验官方二进制 SHA-256。
- 项目 `legal/` 已换为 qBittorrent COPYING、GPLv2、GPLv3 及官方运行时第三方声明；本项目代码仍为 MIT。

## 3. 真实 NAS 安装、升级与生命周期

1. **首次安装 v1.0.0**：上传包 SHA-256 与本地一致 → `appcenter-cli install-fpk` 成功；应用自动启动；`appcenter-cli list` 显示 `1.0.0 running`。
2. **实际启动链路**：`app.log` 显示 `Starting qbittorrent-admin 1.0.0` → `qbittorrent-nox is ready` → `gateway listening … version 1.0.0` → `started`；未出现 `Node.js` 依赖、未出现 qB 登录提示失败。
3. **测试发现并修复两点**（进入 v1.0.1）：
   - 真实桌面 iframe 中取消飞牛目录选择器时 SDK 以 `Error: Operation failed` 拒绝 Promise，旧逻辑显示红色“打开目录选择器失败”。v1.0.1 在 `app.js` 将该宿主取消语义映射为 info Toast「已取消目录选择」；v1.0.1 真机重测无 console error，Toast 显示正确。
   - 通过 HTTP `.torrent` URL 添加时 qBittorrent 为异步 pending，原返回 id 空、名称退回 host。v1.0.1 的快照差分逻辑回填新任务 id/name；单测与最终 v1.0.1 真机重测均返回 `id=5f0e7b6c…386a`、`name=qbittorrent-admin-e2e.bin`。
4. **升级/重装 v1.0.1**：实测 `install-fpk` 即使包版本更高也不会替换已安装文件（服务器哈希仍为旧的 `7d731c1c…`、清单仍显示 1.0.0）。按标准流程
   `stop → uninstall → install-fpk v1.0.1 → start` 后服务器哈希变为 `20ec0202…`，状态 `1.0.1 running`。
   重装后 `start` 曾打印瞬时 `code 10500`，但 `appcenter-cli list`、进程、`app.log` 均确认新版本已 running，与旧版文档描述一致。
5. **数据保留与 ACL 回收**：卸载后 `/vol2/@appdata/qbittorrent-admin`（约 9.7 MB）完整保留，qBittorrent 中保存的 `save_path=/vol1/1000/下载` 与默认限速值仍在；
   fnOS 回收应用共享目录 ACL，重装后 `/api/state` 一开始显示 `downloadDirAuthorized:false`、`directories:[]`，页面正确提示“需要重新授权”。重新走目录选择器后恢复 authorized=true、writable=true。
6. **停止/启动**：`appcenter-cli stop` 后两个进程均退出、`app.sock` 与 PID 文件清理；`start` 后 qB 在约 3 秒内就绪、网关启动完成，旧 Transmission PID 不变。
7. **重启持久化**：设置自定义限速 2048/512、备用 100/50、备用启用后重启应用，页面与 qB 真实偏好仍分别为 `dl_limit=2097152`、`up_limit=524288`、`alt_dl_limit=102400`、`alt_up_limit=51200`、备用模式 `1`，下载目录、已授权状态、已完成任务均保留。测试结束通过 UI 恢复默认（常规 0/0 关闭，备用 10/10 关闭，`speedLimitsMode=0`）。

## 4. 打开方式与界面

- 真实 Chrome（Playwright 驱动，全新浏览器上下文 + fnOS 登录态）双击飞牛桌面 **qBittorrent 下载**：
  - 顶栏页出现独立应用窗口/子 Frame `http://192.168.1.111:25111/app/qbittorrent-admin/`；Frame 内完整渲染管理界面，`data` 来自网关 API。
  - 顶层 fnOS 导航栏出现“qBittorrent 下载”，图标与应用名称正确。
  - 截图 [`screenshots/07-desktop-iframe.png`](screenshots/07-desktop-iframe.png) 为真实桌面 iframe 打开画面（非拼图/非旧 Transmission 截图）。
- 直接访问 `http://192.168.1.111:25111/app/qbittorrent-admin/` 同样渲染，标题 `qBittorrent 下载管理`，页脚 `v1.0.2`、`官方 qBittorrent 5.3.1 内核 · GPL-3.0+`。
- 四路由与标题：概览 / 下载任务 / 下载目录 / 速度与设置；UI 无横向溢出，`scrollWidth=1440`，390×844 移动端 `scrollWidth=innerWidth=390`、`scrollHeight=844`；深浅主题沿用。
- 管理界面所有 Transmission 品牌文案、Transmission 版本字段、RPC 文案、旧许可名均已替换；状态、ID、qB 版本字段显示真实值。
- 截图（均为最终 v1.0.2）：
  - [`01-overview.png`](screenshots/01-overview.png)：概览（当前目录 下载、v1.0.2）
  - [`02-torrents.png`](screenshots/02-torrents.png)：下载任务空状态
  - [`03-download-folders.png`](screenshots/03-download-folders.png)：目录授权状态与当前目录
  - [`04-settings.png`](screenshots/04-settings.png)：恢复默认后的限速页、运行与安全、关于
  - [`05-mobile-torrents.png`](screenshots/05-mobile-torrents.png)：390px 移动端
  - [`07-desktop-iframe.png`](screenshots/07-desktop-iframe.png)：飞牛桌面 iframe 窗口

## 5. 目录选择器与默认下载位置

**真实 fnOS 宿主选目录、回调、后端授权校验、设置 qB 保存路径全链路通过。**

- 独立浏览器打开应用点击「选择下载目录」：SDK 走 `openAppAuth('pickSharedFile', {appName:'qbittorrent-admin', redirectUri:'/app/qbittorrent-admin/', state, sidebarGroup…}, {target:'_self'})`；真实跳转 `/app-auth/pick-shared-file?...`；选择目录后回调
  `/app/qbittorrent-admin/?status=success&method=pickSharedFile&appName=qbittorrent-admin&state=…&path=["/vol1/1000/…"]`；前端校验 state → `POST /api/settings/download-dir` → 200。
- 真实桌面 iframe 内点击「选择下载目录」：宿主页面在应用窗口上方弹出 `.semi-modal`「选择下载保存位置」；已授权目录在宿主内显示为禁用（不可重复授权），未授权目录可选，确认按钮由禁用变可用；点击“授权并设为下载位置”后 iframe 立即刷新并显示成功 Toast。测试中于 iframe 授权测试目录 `qb-downloads` → 当前目录切换为该目录 → 在“下载目录”页点 `下载` 行的「设为下载位置」→ 当前目录切回 `下载`；两次 POST 均 200。
- 取消：宿主内点击“取消”/关闭 → SDK 拒绝 `Operation failed`，v1.0.1 显示蓝色 info Toast「已取消目录选择」，控制台无错误，目录状态不变。
- fnOS 权限/授权：选中后 `getSharedAccessibleFolders` 返回路径；`checkUserACL(uid=1000,path)` 返回 writable=true；`qa` 以包用户对所选目录 `test -r/-w/-x` 均通过。
- 后端设置：`SetDownloadDir` → qB `app/setPreferences {"save_path":target}` → `app/preferences` 回读一致。实际 qBittorrent `api/v2/app/preferences` 返回 `save_path` 与 UI 当前目录一致。
- 授权只影响之后新任务；测试中已有任务仍保持原 `downloadDir`（任务映射读取每任务 `save_path`）。
- 清除测试授权：用应用自身 `TRIM_API_TOKEN` 调 `trim.file.delSharedAccessibleFolder` 删除 `/vol1/1000/qb-downloads`，返回 `code:0, data.suc:true`；空目录已删除。最终 `/api/state`：`downloadDir=/vol1/1000/下载`、authorized=true、writable=true、`directories=[下载]`、`warnings=[]`。

## 6. 下载与任务操作（真实 qBittorrent）

测试资源仅为 NAS 本机临时 mini tracker / HTTP webseed 与 2 个 256 KiB 确定性测试文件；不含任何公网素材。fixture 在 `tests/e2e/generated`，测试结束临时服务、脚本与生成数据均已清除。

| 场景 | 操作 | 结果 |
| --- | --- | --- |
| `.torrent` 文件上传 | UI 添加弹窗切到 `.torrent 文件`，上传 `qbittorrent-admin-webseed.torrent`，保存目录选授权测试目录 `qb-downloads` | `POST /api/torrents/add` 200 `status=added`，返回 hashString `5f0e7b6c8a8a7d4e556aef76bfb63cd5fbce386a`、真实名称；任务出现在列表 |
| 真实下载/落盘 | qB 通过 HTTP webseed `http://192.168.1.111:18089/…` 拉取 | 列表由“排队下载”到“做种中 100%”；`/vol1/1000/qb-downloads/qbittorrent-admin-e2e.bin` 存在，`262144` 字节，SHA-256 `625d8ffe332e03f7cbd20d7afbd889cba48fe2009066bfccc3d30ad6a9c66313`，与源一致；qB 日志 `Torrent download finished`；webseed 日志 HEAD 200、GET 206 |
| 单任务暂停/开始 | 真实 UI 行内按钮，请求体 `ids` 为字符串 hash | Pause → 状态归一化 `0` 显示“已暂停”，按钮变开始；Start → `6`“做种中”；Toast 与计数正确 |
| 批量暂停/开始 | 勾选行 `.row-check`（Set 存字符串 ID）→ 批量暂停/开始 | “已选择 1 项”，批量按钮启用；两次 POST 200，状态与单任务一致；确认无 `Number()` 导致的 NaN/选择失效 |
| 仅移除任务 | UI 移除确认弹窗点「仅移除任务」 | 200；任务列表清空、Toast“下载文件保留”；磁盘文件仍在且 SHA-256 不变 |
| 再添加已存在数据 | 再次上传同一 `.torrent`（数据文件仍在） | 200 added，qB 校验已有数据后回到“做种中 100%”，不重复下载 |
| 同时删除文件 | UI 移除确认弹窗点「同时删除文件」 | 200 `remove-data`；任务清空、Toast“已移除 1 个任务并删除本地文件”；磁盘文件被删除；目录恢复空 |
| HTTP `.torrent` URL | UI 磁力/URL 页签填 `http://192.168.1.111:18089/qbittorrent-admin-webseed.torrent` | v1.0.1：200 `added`，回填 `id/name/hashString` 正确；webseed 日志先 GET `.torrent` 再 GET 文件 206；自动完成，SHA 一致 |
| magnet 真 P2P | 临时第二官方 qB 实例作为 seeder（独立 profile/端口 19091/51417）做种 `qbittorrent-admin-seeded.torrent`；主应用 UI 粘贴含 `xt=urn:btih:51a57968…` 与本地 tracker 的 magnet | 200 `added`；自动获取元数据并跑完：状态 “做种中 100%”，落盘 `qbittorrent-admin-seeded-e2e.bin` 262144 字节，SHA-256 同上；主 qB 日志 `Added new torrent` → 3 秒后 `Torrent download finished`；tracker 记录 peers `[51416, 51417]`，证明真实 peer 连接与元数据交换 |
| 重复添加 | 同一源再次添加（适配器/API 级单测） | qB HTTP 409 → 后端返回 `status=duplicate`，保留已有 ref；单测覆盖 magnet 重复 |
| 无任务/空列表 | 删除全部后刷新 | 列表计数 0、空状态引导正常，qB API 与后端状态一致 |

最终 v1.0.1 重装后再次在真实授权目录 `/vol1/1000/下载` 上复测了 HTTP `.torrent` URL 添加：返回真实名称/hash、任务完成 100%、文件 262144 字节 SHA-256 一致；随后通过 UI「同时删除文件」移除，测试文件确认不存在，原目录其余 9 个用户文件保持不变，最终任务数 0。

> 旧的 `tests/e2e/make_torrent.py` 已改为生成本项目命名的 `qbittorrent-admin-*` fixtures，并支持 `--host`；tracker/webseed 支持 `--bind`。这些只是测试工具，不进入 `.fpk`。

## 7. 限速设置真实 UI 验证

1. 初始：常规下载/上传均未启用 0 KB/s；备用 10/10 KB/s 未启用。
2. UI 勾选并填：下载 `2048` KB/s、上传 `512` KB/s、备用下载 `100` KB/s、备用上传 `50` KB/s，勾选备用限速启用，保存。
   - `POST /api/settings/speed` 200 `{ok:true}`，Toast“速度设置已保存并立即生效”。
   - 页面立即回显 2048/512/100/50 且状态全启用；`/api/state` 同值。
   - qBittorrent 真实 `app/preferences`：`dl_limit=2097152`、`up_limit=524288`、`alt_dl_limit=102400`、`alt_up_limit=51200`（bytes/s，×1024 正确）；`transfer/speedLimitsMode=1`（备用模式）。
3. 重复保存相同表单/重启应用后值仍保持，备用模式不反转（单测幂等 + 重启后真实 qB 偏好仍为 `1`）。
4. UI 恢复：取消下载/上传启用并值 0，备用 10/10，关闭备用启用，保存 → 200；页面与 qB 真实偏好恢复 `dl_limit=0`、`up_limit=0`、`alt_dl_limit=10240`、`alt_up_limit=10240`、`speedLimitsMode=0`。最终交付为该默认状态。

## 8. 安全与边界测试

| 检查 | 观测 |
| --- | --- |
| `app.sock` 权限与属主 | `srw-rw---- qbittorrent-admin:qbittorrent-admin` |
| root（fnuOS 网关）直连 `healthz` | `{"ok":true,"qbittorrent":"5.3.1","startedAt":…}` |
| 直连 `/api/state` 无网关 Header | HTTP 401 |
| root 直连带 `X-Trim-Isadmin:false` | HTTP 403，仅管理员 |
| 以普通 `brian` 身份直连 `app.sock` 并伪造 `X-Trim-*` | 服务器 peer UID 校验 HTTP 403 `仅允许飞牛统一网关访问` |
| 写请求缺 `X-Requested-With` / 使用 `transmission-admin` | HTTP 403 |
| 写请求非 `application/json` | HTTP 415 |
| 未授权目录 `/vol1/1000/not-authorized-qb` | HTTP 403 未授权 |
| 路径穿越 `/vol1/1000/qb-downloads/../secret`、`/vol1/1000/tr/../secret` | 规范化后不在授权列表 → HTTP 403 |
| 未登录直接访问网关应用页/API | 响应 `invalid token`，无法进入应用或得到 API JSON |
| 从 Windows 访问 `http://192.168.1.111:19090/api/v2/app/version` | 连接失败；`ss` 仅见 `127.0.0.1:19090` 监听（非 `0.0.0.0`） |
| qB 自身认证配置 | `web_ui_address=127.0.0.1`、`bypass_local_auth=true`、`web_ui_port=19090`；无 `Password_PBKDF2`、无 API Key；回环 curl 无凭据可读 API，保持 csrf/host header 校验默认开启 |
| 认证模型边界 | 本机同主机进程可访问回环 WebUI 是“QB 本体免密”的固有范围；LAN/远程不可达 19090，只能经飞牛网关且必须管理员登录 |
| 旧应用隔离 | 新 appname/数据目录/端口/本地存储 key/请求头均独立；旧 Transmission 进程未受影响 |

## 9. 交付清理

- NAS 上已停止并删除：临时第二 qB seeder、mini tracker、webseed、`/vol1/1000/tr/qb-e2e`、`/vol1/1000/tr/qb-seeder`、测试目录 `/vol1/1000/qb-downloads`、运行时导出 staging、`/tmp` 下的测试 fpk/JSON。
- 授权目录仅保留用户实际目录 `/vol1/1000/下载`；最终任务数 0，测试文件已从该目录删除，其余用户文件未改动。
- 最终应用仍 running；日志保留在 `/vol2/@appdata/qbittorrent-admin/logs/` 供排障。
- Windows 侧构建工作目录 `D:\coding\fnqb-work` 仅用于测试脚本与临时运行时解包，不属于项目/交付包。

## 10. v1.0.2 端口可配置与占用避让验证

依据的飞牛开发文档（`developer.fnnas.com`）：`/docs/core-concepts/manifest`（`service_port`、`checkport`、向导变量、fnOS 1.2.1200 要求）、
`/docs/core-concepts/wizard`（`wizard/install`、`wizard/config`、字段变环境变量、校验规则）、
`/docs/core-concepts/environment-variables`（向导值以同名字段作为环境变量）、`/docs/cli/appcentercli`（`install-fpk --env`）。

### 实现

- `manifest`：`os_min_version=1.2.1200`，新增 `service_port=${wizard_qb_webui_port}`、`checkport=true`；入口仍是 gateway iframe，无对外 `port`。
- `wizard/install` 与 `wizard/config`：同一字段 `wizard_qb_webui_port`，默认 `19090`，正则校验 `1024–65535`，提示仅绑定回环、被占用时改填其他空闲端口；安装时可由用户在安装向导修改，安装后可在应用设置继续修改。
- `cmd/main`：端口解析优先级 `wizard_qb_webui_port` 环境变量 → 开发者变量 `QB_ADMIN_WEBUI_PORT` → `$TRIM_PKGVAR/webui_port` → 默认 `19090`；校验范围/去前导零、拒绝等于 P2P 端口 51416；有效值原子写入 `webui_port`（`0600`）；`init-config --webui-port`、qBittorrent 回环监听、Go 网关的 `QB_ADMIN_WEBUI_TARGET` 和健康检查均使用同一解析值。
- `cmd/install_callback`：安装向导值到达后调用 `main save-port` 持久化，随后系统自动启动可直接采用。
- `cmd/config_callback`：保存 `wizard/config` 新值；若应用在运行则 `main restart`，qBittorrent 与 Go 网关同时切换新端口。
- `tools/build-package.ps1`：打包前断言两个 wizard 文件存在、manifest 含 `service_port=${wizard_qb_webui_port}` 与 `checkport=true`。
- 单元测试、`go vet`、三份 bash 脚本 `bash -n`、两个 wizard JSON 解析均通过；`go test` 仍为 29 top-level + 6 subtests 全部通过。v1.0.2 未改 Go 业务代码（server 二进制哈希仍 `20ec0202…`）。

### 真机验证

1. **默认端口被占用时，安装时改选自定义端口成功**
   - 卸载 v1.0.1 后在 NAS 上以 `python3 -m http.server 19090 --bind 127.0.0.1` 占用默认端口；`ss` 确认 `127.0.0.1:19090` 由 python 持有。
   - 写入 `/tmp/qb-admin-custom.env`：`wizard_qb_webui_port=19190`；执行
     `appcenter-cli install-fpk /tmp/qbittorrent-admin-1.0.2-x86.fpk --env /tmp/qb-admin-custom.env`。
   - 安装输出 `Installation in progress with /tmp/qb-admin-custom.env`、`Installation complete`；自动启动后 `appcenter-cli list` 为 **1.0.2 running**。
   - `/vol2/@appdata/qbittorrent-admin/webui_port` 为 `19190`，权限 `-rw------- qbittorrent-admin:qbittorrent-admin`；`app.log` 明确记录
     `port preference saved: 19190 (source: wizard)`、`Starting … internal API 127.0.0.1:19190, port source: wizard`、`qbittorrent-nox is ready … loopback WebUI port 19190`。
   - `ss` 仅见 qB 监听 `127.0.0.1:19190`，占位 python 仍监听 `127.0.0.1:19090`；qBittorrent 配置 `[WebUI] Address=127.0.0.1 / LocalHostAuth=false / Port=19190`。
   - 通过 app.sock `/healthz` 返回 `{"ok":true,"qbittorrent":"5.3.1"}`；`/api/state` 的 `app.version=1.0.2`；包用户直连 `http://127.0.0.1:19190/api/v2/app/version` 返回 `v5.3.1`，**未使用默认 19090**。
2. **fnOS `checkport` 对已占用端口的避让**
   - 保持已配置端口为 `19190`，`appcenter-cli stop` 使应用停止；再以 python 占位 `127.0.0.1:19190`。
   - 执行 `appcenter-cli start qbittorrent-admin`：输出 `[Error]Something wrong with appcenter: code 11000` / `Failed to launch app. error code 11000`，返回后 `appcenter-cli list` 为 **stopped**，`ps` 无任何 `qbittorrent-nox` / `qbittorrent-admin-server` 进程；没有覆盖占位进程、没有半启动残留。
   - 释放 19190 占位后再次 `appcenter-cli start`：成功，日志继续显示 `port source: wizard` / `loopback WebUI port 19190`，qB 重新只绑定 127.0.0.1:19190。
3. **最终恢复默认端口并验证重启持久化**
   - 杀掉两个 python 占位进程，卸装自定义端口实例后写入 `/tmp/qb-admin-default.env`：`wizard_qb_webui_port=19090`，安装同一 v1.0.2 签名包并自动启动。
   - 最终 `webui_port` 内容 `19090`、模式 0600；`ss` 仅见 qB 监听 `127.0.0.1:19090`；无任何 python 占位；`app.log` 记录 `port source: wizard`。
   - 再执行 `appcenter-cli stop` → `start`，端口保持 `19090`，健康检查 `qbittorrent:"5.3.1"`，说明安装向导值被 fnOS 保存并在后续启动传递/持久化。
4. **最终目录授权与界面**
   - 因重装 fnOS 回收了 ACL，重新用飞牛目录选择器授权 `/vol1/1000/下载`（`POST /api/settings/download-dir` 200），最终 `/api/state`：`version=1.0.2`、`downloadDir=/vol1/1000/下载`、authorized=true、writable=true、`directories=[下载]`、torrents=0。
   - 重新登录 fnOS，用真实 Chrome 重拍全部截图；页脚均为 `v1.0.2`。桌面双击图标仍进入 iframe（`07-desktop-iframe.png`）；390px 移动端 `scrollWidth=innerWidth=390`。全部截图已替换到 `docs/screenshots/`。

> `wizard/config` 在应用设置中的修改路径已按文档接入同一字段和 `config_callback` 重启逻辑；本轮真机重点验证了安装时选择、启动前端口占用检查与跨重启持久化。手工模拟修改前已确认脚本语法通过，未把 `wizard/config` UI 点击列为本轮真机已验收项。

## 11. v1.0.3 P2P 对等端口可配置与占用避让验证

### 实现

- `wizard/install` 与 `wizard/config` 新增第二字段 `wizard_qb_peer_port`（「qBittorrent P2P 对等端口（TCP+UDP）」），默认 `51416`，与 `wizard_qb_webui_port` 同样的 `1024–65535` 校验；提示两者不能相同、均会被飞牛启动前检查。
- `manifest` 更新为 `service_port=${wizard_qb_webui_port},${wizard_qb_peer_port}`、`checkport=true`、`os_min_version=1.2.1200`；飞牛文档说明 1.2.1200+ 支持多个端口且检查声明的全部端口。
- `cmd/main` 新增 `peer_port` 解析：`wizard_qb_peer_port` → `QB_ADMIN_PEER_PORT` → `$TRIM_PKGVAR/peer_port` → 默认 `51416`；与 WebUI 端口分别校验数字范围，校验两者不能相同，原子写入两个 `0600` 端口文件；启动日志同时记录 `internal API … [source]` 与 `peer port … [source]`。
- `src/backend/qbconfig.go` 的 `runInitConfig` 现有 profile 分支现在同步 `Session\Port` 为向导解析出的 peer 端口（新 profile 本就写入）；而 `DefaultSavePath`、用户目录授权、WebUI 免密等继续保留。对应单测 `TestInitConfigUpdatesExistingProfilePreservingPrefs` 的输入为旧 `Session\Port=51416`、参数 `--peer-port 51417`，断言已改为 `51417` 且其他设置/用户名/哈希保持。
- `cmd/install_callback` / `cmd/config_callback` 两个向导变量任一到达都会调用 `main save-port` 同时持久化两端口；配置变更时运行中的实例重启后 qBittorrent 的 TCP/UDP 与 Go 网关目标同时切换。
- `tools/build-package.ps1` 断言 manifest 的双端口服务声明与 checkport 存在。`go test ./...`（29 top-level + 6 subtests）、`go vet`、三份 bash `-n`、两个 wizard JSON 解析通过。

### 真机验证

1. **默认 P2P 端口 51416 被占时，安装向导改为 51418 成功**
   - 卸载 v1.0.2 后，以 `python3 -m http.server 51416 --bind 0.0.0.0` 占用默认 P2P TCP 端口；`ss` 确认 `0.0.0.0:51416` 属 python。
   - 环境文件：`wizard_qb_webui_port=19090`、`wizard_qb_peer_port=51418`；`appcenter-cli install-fpk /tmp/qbittorrent-admin-1.0.3-x86.fpk --env /tmp/qb-admin-peer.env` 安装后自动启动，`appcenter-cli list` 为 **1.0.3 running**。
   - `/vol2/@appdata/qbittorrent-admin/webui_port=19090`、`peer_port=51418`，二者均 `0600 qbittorrent-admin:qbittorrent-admin`；`app.log` 记录
     `port preferences saved: webui=19090 (wizard), peer=51418 (wizard)` 与 `peer port 51418/TCP+UDP [wizard]`。
   - `qBittorrent.conf`：`[BitTorrent] Session\Port=51418`、`[WebUI] Port=19090 Address=127.0.0.1 LocalHostAuth=false`。
   - `/api/state.session.peerPort=51418`，`app.version=1.0.3`；`ss` 显示 qB 进程在 **TCP 与 UDP 51418** 各接口监听（127.0.0.1、192.168.1.111、IPv6 回环等），**没有 qB 监听 51416**；python 占位仍在 51416。
2. **已配置 P2P 端口被占时 fnOS 预检拒绝启动**
   - `appcenter-cli stop` 后，用 python 占住已配置的 `0.0.0.0:51418`（同时保留 51416 的占位）。
   - `appcenter-cli start qbittorrent-admin` → `code 11000` / `Failed to launch app`，`appcenter-cli list` 为 stopped，`ps` 无 qB/网关进程。
   - 只释放 51418、**继续保持默认 51416 被占**，再次 `start` 成功；日志仍显示 `peer port 51418 … [wizard]`，qB 重新在 51418 TCP/UDP 监听并启动 gateway。证明系统检查的是实际配置的两个端口，不依赖默认端口空闲，也不会误用被占默认端口。
3. **恢复默认端口并跨重启持久化**
   - 杀掉占位进程，卸载自定义端口实例，安装同一 v1.0.3 签名包并写 `wizard_qb_webui_port=19090`、`wizard_qb_peer_port=51416`。
   - 最终状态 `1.0.3 running`；`webui_port=19090`、`peer_port=51416`，均 0600；`qBittorrent.conf` 的 `Session\Port=51416`、`WebUI Port=19090`；`ss` 只有 qB 在 `127.0.0.1:19090` 与 `51416/TCP+UDP`，无任何 python 占位。
   - 再 `appcenter-cli stop → start` 后仍为 `webui=19090, peer=51416`；日志 `port source wizard` 说明 fnOS 保存并传递两个向导值。最终 `/api/state`：`version=1.0.3`、`peerPort=51416`、目录 `/vol1/1000/下载` authorized=true、writable=true、`torrents=0`、限速默认值。重新走目录选择器授权，所有截图重拍为页脚 `v1.0.3`（桌面 iframe、4 页与 390px 移动端）。
4. **兼容性**
   - 该版本未改下载/限速等业务代码，仅改向导、生命周期端口解析与 `qbconfig.go` 的 `Session\Port` 同步；原有 v1.0.1/v1.0.2 功能测试保持有效，相关 Go 单测回归全部通过。

## 12. v1.0.4 新应用图标验证

- 输入：`D:\coding\qb\图标.png`，224×224 RGBA PNG，71,486 字节，SHA-256 `83ced96020c552fa546df176efca2b7cdbdbcca9fd5459c49d50e80bf8dd17b4`；与旧 `assets/app-icon-source.png` 不同（旧 71,618 字节 / `bd54007e…`）。
- `assets/app-icon-source.png` 已替换为该文件副本；`tools/make_icons.py` 新增生成 `src/backend/web/assets/icon.png`，重跑 `make_icons.py` 后四份 fnOS PNG 全部更新：
  - `ICON.PNG` 与 `app/ui/images/icon_64.png`：64×64 RGBA，8,558 字节，SHA-256 `93f3736e1f7ed7260617c3cdf022faeccd5402fb48c08c16d15f20d84cbbb235`
  - `ICON_256.PNG`、`app/ui/images/icon_256.png`、`web/assets/icon.png`：256×256 RGBA，90,524 字节，SHA-256 `353753b387b74bd485fc1e3ca31d11e8e937700355984ddc9c611ff3d6fbab38`
- `index.html` favicon 从旧 `assets/icon.svg` 改为 `assets/icon.png`（PNG）；启动覆盖层 `.boot-mark` 的旧 SVG 底图替换为 `<img src="assets/icon.png">`，CSS 对应更新；旧 `icon.svg` 已删除，无旧箭头图残留。
- 构建：`go test ./...` 通过（29 top-level + 6 subtests），`node --check` 通过，签名包 v1.0.4 生成，SHA-256 `dc67e82f…c14958`；包内根 `ICON.PNG`/`ICON_256.PNG` 与内层 `app.tgz` 的 `ui/images/icon_64.png`、`icon_256.png` 逐一核对 SHA-256 与新生成文件一致；`META-INF/signature.json` 存在。
- NAS 安装：卸载 v1.0.3，使用 `--env` 默认 `wizard_qb_webui_port=19090` / `wizard_qb_peer_port=51416` 安装 v1.0.4；`appcenter-cli list` 为 **1.0.4 running**，安装目录四份图标 SHA-256 与新文件一致。安装后 fnOS 回收 ACL，已再次通过真实飞牛目录选择器授权 `/vol1/1000/下载`；最终 `/api/state` 为 `version=1.0.4`、`peerPort=51416`、authorized=true、writable=true、torrents=0。
- 真实 Chrome 验证内嵌 UI：`link[rel=icon]` href=`assets/icon.png` type=`image/png`；`.boot-mark img` src=`assets/icon.png`、naturalWidth=256；实际取回 favicon 内容的 SHA-256 为 `353753b3…fbab38`，与新图标一致（内网 HTTP 无 SubtleCrypto，用 Playwright 读取字节后本地计算）。
- 真实 fnOS 桌面：桌面入口 `qBittorrent 下载` 的图片 URL 指向 `/app-center-static/serviceicon/qbittorrent-admin/ui/images/icon_%7B0%7D.png?size=256`（已加载新图）；截图 `docs/screenshots/06-desktop-new-icon.png` 显示新 qBittorrent 图标；打开应用后的 `07-desktop-iframe.png` 标题栏图标也为新图。四页与移动端截图重拍，页脚 `v1.0.4`。
