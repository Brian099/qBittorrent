# qBittorrent Admin for fnOS

为飞牛 fnOS 开发的 qBittorrent 管理应用：复用原 Transmission 版的管理 UI、飞牛统一网关和目录授权流程，
下载引擎改为**未修改的官方 `qbittorrent-nox` 5.3.1**。qBittorrent 只在本机回环地址提供内部 API，
不设置自定义账号密码；管理页面与 API 仍只能通过飞牛统一网关访问，并使用飞牛管理员账号鉴权。

![概览](docs/screenshots/01-overview.png)

## 当前部署状态（2026-12-25）

- NAS：`192.168.1.111`，fnOS `1.2.1202`，Debian 12 / x86_64。
- 应用：`qbittorrent-admin`，显示名 **qBittorrent 下载**，当前运行版本 **v1.0.4**，独立于仍在运行的 `transmission-admin`。
- 打开方式：登录飞牛后从桌面 **qBittorrent 下载** 图标打开（独立 iframe 应用窗口）；或访问
  `http://192.168.1.111:25111/app/qbittorrent-admin/`（需已登录飞牛）。
- 引擎：官方 `qbittorrent-nox` v5.3.1，运行在包用户 `qbittorrent-admin` 下。
- 当前默认下载目录：`存储空间 1/brian 的文件/下载`（`/vol1/1000/下载`），已通过飞牛目录选择器授权给本应用，包用户可读/写/进入。
- 两个监听的端口均由安装时向导字段决定（当前部署使用默认值）：
  - 内部 qBittorrent WebUI 端口 `wizard_qb_webui_port`：`19090`，只监听 `127.0.0.1:<端口>`；
  - BitTorrent P2P 对等端口 `wizard_qb_peer_port`：`51416/TCP+UDP`，用于 BT 下载/做种连接。
  - 管理入口不注册任何外部端口。
- 交付时状态：任务 0 个、测试文件已清理、常规限速关闭、备用限速 10/10 KB/s 且未启用。
- 最终安装包：[`dist/qbittorrent-admin-1.0.4-x86.fpk`](dist/qbittorrent-admin-1.0.4-x86.fpk)，已签名，
  大小 125,620,141 字节，SHA-256：
  `dc67e82fdc2625c913880121443774f21793bc671b4920b6c18dfb9125c14958`。
- 本应用不构建或修改官方 qBittorrent 源码；工作区根目录的 qBittorrent 源码树仅作参考。
  旧 Transmission 参照目录已清理，不参与本应用的构建或运行。

## 功能

- **飞牛统一入口**：`app/ui/config` 使用 `type: iframe`、`gatewayPrefix: /app/qbittorrent-admin`、
  `gatewaySocket: app.sock`，无 `port`。`allUsers=false`、`accessPerm=readonly`。`manifest` 只把
  `service_port=${wizard_qb_webui_port},${wizard_qb_peer_port}` 同时用于两个监听端口的启动前占用检查（`checkport=true`），不会把内部 WebUI 变成对外入口。
- **飞牛账号鉴权**：Go 网关校验网关注入的 `X-Trim-Userid` / `X-Trim-Username` / `X-Trim-Isadmin`。
  只有飞牛管理员可访问管理页面和 API。没有 qBittorrent 登录框，也不需要输入 qBittorrent 用户名或密码。
- **qBittorrent 本体免密边界**：
  - 启动配置强制 `WebUI\Address=127.0.0.1`、`WebUI\Port=<安装时选择的端口>`、`WebUI\LocalHostAuth=false`。
  - 不写入 `WebUI\Username` / `WebUI\Password_PBKDF2` / API Key。qBittorrent 默认的 WebUI 用户名 `admin`
    没有任何密码可登录；只有来自回环地址的 Go 管理服务能免密调用 API。
- qBittorrent 从不出现在飞牛网关入口或任何 LAN 端口上；`http://192.168.1.111:<内部端口>` 不可达。
- **端口安装时可修改并对占用预检**：
  - `wizard/install` 提供两个字段：
    - `wizard_qb_webui_port`：内部 WebUI 端口，默认 `19090`，仅 127.0.0.1；
    - `wizard_qb_peer_port`：BitTorrent P2P 对等端口，默认 `51416`，TCP+UDP。
    两者均只接受 `1024–65535` 的整数，且不能相同；默认值被占用时可改填其他空闲端口。
  - `manifest` 声明 `service_port=${wizard_qb_webui_port},${wizard_qb_peer_port}`、`checkport=true`、`os_min_version=1.2.1200`。飞牛在每次启动前检查**全部声明端口**，任一被占用时拒绝启动（实测错误码 `11000`），不会发生端口冲突。
  - `wizard/config` 以同名字段支持安装后在应用设置中修改；`cmd/config_callback` 保存新值并重启 qBittorrent 与网关使新端口生效。
  - `cmd/main` 分别从 `wizard_qb_webui_port` / `wizard_qb_peer_port` 解析（其次读取 `$TRIM_PKGVAR/webui_port`、`$TRIM_PKGVAR/peer_port`，最后回退默认 `19090` / `51416`），拒绝无效端口、前导零和两个端口相同；qBittorrent 的 `WebUI\Port` 与 `Session\Port`、Go 网关目标同步更新，重启持久保留。
- **目录选择器授权并设为下载位置**：
  - 桌面 iframe 内直接调用 `sdk.pickSharedFile()`；独立浏览器页走 `sdk.openAppAuth('pickSharedFile', …, {target:'_self'})` 回调。
  - 授权后 Go 网关调用 `qBittorrent app/setPreferences` 写入 `save_path` 并回读确认；已有任务不移动。
  - 目录列表、当前目录、可写性、空间均来自飞牛开放 API（`getSharedAccessibleFolders`、`checkUserACL`、`convertPath`）与 qBittorrent 实时状态。
  - 支持在宿主目录选择器内取消（提示“已取消目录选择”，不再误报失败）。
- **下载任务管理（沿用原 UI 交互）**：
  - 添加：磁力链接、HTTP(S) `.torrent` URL（异步拉取后回填名称/hash）、上传 `.torrent` 文件（前端 base64 → Go multipart）。
  - 列表：名称、保存目录、添加时间、进度、状态、大小、上下行速度、分享率；搜索；按全部/下载中/做种中/已暂停筛选。
  - 操作：单任务与批量开始、暂停、移除；移除弹窗区分“仅移除任务”与“同时删除文件”。
  - qBittorrent 字符串状态在适配层归一化为原 UI 的数字状态与错误字段；任务 ID 升级为 info-hash 字符串。
- **速度设置**：
  - UI 保持 KB/s；网关与 qBittorrent 的 bytes/s 之间 ×1024/÷1024 转换并在保存后回读校验。
  - 常规下载/上传限速：启用→写入所填字节值，禁用→写 0（qBittorrent 表示不限速）。
  - 备用限速：写入 `alt_dl_limit` / `alt_up_limit`；启用状态通过 `transfer/setSpeedLimitsMode` 幂等设置（先读当前模式，不重复反转）。
  - 设置写入 `qBittorrent.conf` 并由 qBittorrent 持久化，重启应用后保留。
- **界面**：保留原 AdminLTE 风格单页应用、四个 hash 路由（概览/下载任务/下载目录/速度与设置）、深浅主题、移动端适配；
  品牌、版本字段、状态说明、目录与限速文案更新为 qBittorrent；图标已按用户提供的 `图标.png` 重新生成，
  同步用于包图标、桌面/应用中心入口、页内 favicon 与启动标志；布局沿用旧版。
  无 npm 构建步骤、无前端运行时依赖。

## 架构与安全边界

```text
飞牛桌面 / 浏览器（仅管理员）
  │  iframe 窗口 /app/qbittorrent-admin/
  ▼
fnOS 统一网关 ── 校验飞牛登录态，注入 X-Trim-* Header
  │  Unix Socket: /vol2/@appcenter/qbittorrent-admin/app.sock (0660)
  ▼
qbittorrent-admin-server（Go，包用户 qbittorrent-admin）
  ├─ 内嵌静态 UI：index.html / app.js / app.css / 官方 trimapp.js SDK
  ├─ SO_PEERCRED：只信任 root（网关）或本应用 euid
  ├─ API：要求 X-Trim-Userid + X-Trim-Isadmin=true；写请求要求 application/json + X-Requested-With: qbittorrent-admin
  ├─ 飞牛开放 API：共享目录 / 路径转换 / 用户 ACL / 删除测试授权
  └─ qBittorrent WebUI API v2 → http://127.0.0.1:<wizard_qb_webui_port>/api/v2/…（默认 19090）
       │  本机回环免密；Cookie Jar 保存 qBittorrent 自动生成的本地会话 Cookie
       ▼
qbittorrent-nox 5.3.1（官方原版，包用户 qbittorrent-admin）
  ├─ P2P peer <wizard_qb_peer_port>/TCP+UDP（默认 51416）
  ├─ 数据/配置：/vol2/@appdata/qbittorrent-admin/qb（qBittorrent profile）
  └─ 下载保存：/vol1/1000/下载（当前，经飞牛目录选择器授权）
```

### 主要安全控制

- `app.sock` 为 `0660`，Go 网关对每个连接检查对端 UID；普通进程即使能连上也得到 403。
- `/api/*` 缺少网关身份 → 401；`X-Trim-Isadmin` 非 `true` → 403。
- 写请求必须带 `application/json` 与 `X-Requested-With: qbittorrent-admin`，旧 Transmission 标记无效。
- 下载目录仅接受规范化后位于飞牛已授权共享目录列表中的绝对路径；`/vol1/1000/qb-downloads/../secret` 等穿越尝试返回 403。
- 静态资源仅来自内嵌 `web`，拒绝 `..`、反斜杠、未知扩展名；HTML 带 CSP、`no-store`、`nosniff`、`no-referrer`。
- qBittorrent 配置文件 `0600`（首次写入）位于 `0700` profile 目录；qBittorrent 自身重写配置后仍在 `0700` 目录内且不含自定义密码/API Key。
  `TRIM_API_TOKEN` 仅在服务进程环境中，由 `TrimClient` 每次调用时读取，从不写入配置、日志或前端。
- LAN 访问内部 WebUI 端口连接失败；未登录访问网关应用 URL 返回 `invalid token`，无法到达 Go API。

### 鉴权模型的边界

按需求，qBittorrent 本体不使用自定义账号密码，而是让本机回环客户端免密。也就是说 **NAS 本机上能访问
`127.0.0.1:<内部端口>` 的任意进程都具备 qBittorrent WebUI API 权限**，这是“QB 本体免密”的固有含义；
本应用不把该端口发布到 LAN，也不允许通过 fnOS 网关代理到该 WebUI。对局域网/远程用户，唯一边界是飞牛统一网关 + 管理员校验。

## 目录结构

```text
fn-qbittorrent-admin/
├── manifest                         fnOS 元数据：appname=qbittorrent-admin，version=1.0.4，upstream_version=5.3.1，service_port/checkport
├── ICON.PNG / ICON_256.PNG          应用图标（64 / 256）
├── LICENSE                          本项目 MIT
├── assets/app-icon-source.png       用户新提供的图标源图（D:\coding\qb\图标.png 的副本，224×224 RGBA）
├── app/
│   ├── bin/
│   │   ├── qbittorrent-nox          官方 qBittorrent v5.3.1 ELF，116,281,616 字节，未修改
│   │   └── runtime/                 官方镜像提取的自包含运行时（musl loader、Qt/OpenSSL 等库、Qt TLS/SQLite 插件、ICU 数据、CA）
│   ├── server/qbittorrent-admin-server  Go 网关 Linux x86_64 静态 ELF（构建产物，内嵌 UI）
│   └── ui/
│       ├── config                   iframe + gatewayPrefix/gatewaySocket
│       └── images/icon_64.png、icon_256.png
├── cmd/                             飞牛生命周期脚本（main / install_* / uninstall_* / upgrade_* / config_*）
├── config/privilege、resource       run-as=package；api-scope：sharedAccess / userAcl / path
├── src/backend/
│   ├── main.go                      环境配置、静态服务、app.sock、/healthz、/api 路由入口
│   ├── engine.go                    Engine 接口、归一化 Session/Stats/Torrent 视图
│   ├── qbittorrent.go               qBittorrent API v2 客户端、状态/字段/单位映射、hash 与 magnet 解析
│   ├── qbconfig.go                  init-config：创建/修复 qBittorrent.conf（仅回环、免密、端口、初始目录）
│   ├── handlers.go                  state / 目录设置 / 限速 / 添加任务 / 任务操作 + 网关鉴权与目录校验
│   ├── trim.go、trim_test.go        飞牛开放 API 客户端（沿用）
│   ├── peercred_linux.go、_other.go Unix Socket 对端 UID（沿用）
│   ├── freespace_linux.go、_other.go 按授权目录读取可用空间
│   ├── *_test.go                    Go 单元测试
│   └── web/                         index.html、assets/app.js、app.css、icon.png、vendor/trimapp.js（官方 SDK）
├── tests/e2e/                       本地 mini tracker、webseed、造种脚本与 generated 测试种子
├── wizard/install、wizard/config    安装时/安装后可修改的 WebUI 端口 + P2P 端口表单
├── tools/build-package.ps1          Go 测试/交叉编译 → 校验官方 QB 二进制 → stage → fnpack 签名
├── legal/                           qBittorrent COPYING、GPLv2/GPLv3 与第三方声明（随包）
├── docs/                            TEST-REPORT、截图
├── wizard/.gitkeep
└── dist/                            qbittorrent-admin-1.0.4-x86.fpk 与 .sha256
```

### 官方 qBittorrent 运行时来源

- 镜像：`qbittorrentofficial/qbittorrent-nox:latest-linux-amd64`（Docker Hub 官方组织 `qbittorrentofficial`）。
- 拉取日期：2026-12-25；镜像 RepoDigest：`sha256:73e661c89d1871ec134ce2d2bdcd139b15f8b5c071638815674cf167a2044`。
- 镜像标签版本：`5.3.1-1`，`org.opencontainers.image.version=5.3.1-1`，revision `715c012f24e53f8847c6c44d78146f8ebb35b181`。
- 运行时 `qbittorrent-nox --version` → `qBittorrent v5.3.1`；`app/buildInfo` → Qt 6.11.1、libtorrent 2.1.3.0、OpenSSL 3.5.9、Boost 1.92.0。
- 官方 `qbittorrent-nox` 文件 SHA-256：`6a2acce31e35e574319603dc67f6fcbc55bad8aea8b6b68790147b8190dcaf38`，构建脚本会校验该值拒绝被替换的二进制。
- 镜像是 Alpine 3.24/musl 构建；`app/bin/runtime/` 仅提取该镜像内运行所需的动态加载器、共享库、Qt 插件、ICU 数据与 CA，不安装或修改 NAS 系统库。
  运行时无需 Docker 常驻，运行时不联网下载任何组件。

## 本地构建

前置：Windows PowerShell、Go ≥ 1.22（当前机器 `C:\Program Files\Go\bin\go.exe`，Go 1.26.2）、
`fnpack.exe` 已导入开发者证书。Node.js 仅用于可选 `node --check`，Pillow 仅用于重新生成图标，不是应用运行时依赖。
本机 `fnpack.exe` 与证书材料已移至 `D:\coding\fnpack-tools\`（不在应用项目中），已导入的证书在 `%APPDATA%\fnpack\certificates`。

```powershell
cd D:\coding\qb\fn-qbittorrent-admin
powershell -ExecutionPolicy Bypass -File .\tools\build-package.ps1 `
  -Fnpack 'D:\coding\fnpack-tools\fnpack.exe' `
  -Go 'C:\Program Files\Go\bin\go.exe'
```

脚本流程：
1. 校验 `app/bin/qbittorrent-nox` 是 ELF 且 SHA-256 等于官方值，检查运行时关键文件存在。
2. `go test ./...`（`-SkipTests` 可跳过）并交叉编译 `GOOS=linux GOARCH=amd64 CGO_ENABLED=0`、`-trimpath -ldflags "-s -w"`，输出 `app/server/qbittorrent-admin-server`。
3. 在干净的 `dist/stage` 组装 manifest、双图标、cmd、config、wizard、legal、app（含整个官方 runtime + Go 服务）。
4. `fnpack build` 签名（`-NoSign` 仅调试生成未签名包）；输出 `dist/qbittorrent-admin-<version>-x86.fpk` 与 `.sha256`，清理 stage。
5. 归档中出现 `META-INF/signature.json`、`checksums.json`、`developer.crt`；内层 `app.tgz` 不应包含任何 Transmission 二进制或 RPC 源码。

> 不要将 `developer.key`、证书私钥、浏览器登录态或 NAS 密码放入项目目录或交给他人。它们不属于应用包。

## 安装、升级与卸载

在应用中心“手动安装”选择 `.fpk` 时，安装向导会显示 **qBittorrent 内部 WebUI 端口**（默认 `19090`）；
若默认端口已被占用，在这个安装向导里改成其他空闲端口（`1024–65535`）即可。安装后也可在应用设置中修改。
上传到 NAS 后使用命令行安装：

```bash
cat >/tmp/qb-admin.env <<'EOF'
wizard_qb_webui_port=19090
wizard_qb_peer_port=51416
EOF
sudo appcenter-cli install-fpk /tmp/qbittorrent-admin-1.0.4-x86.fpk --env /tmp/qb-admin.env
sudo appcenter-cli start qbittorrent-admin
```

`--env` 中的 `wizard_qb_webui_port` 与 `wizard_qb_peer_port` 均可改为任意空闲端口（两者不能相同）。最终部署实测使用默认
`19090 / 51416`；另已实测默认 WebUI 端口被占时以 `19190` 安装成功、默认 P2P 端口被占时以 `51418` 安装成功；
任一已配置端口被占时 fnOS 端口检查（`checkport`）以错误码 `11000` 拒绝启动、释放后正常启动。

本次实测注意点（与旧项目文档一致）：

- `appname` 必须是全新的 `qbittorrent-admin`。旧 `transmission-admin` 可继续运行，两者数据目录、PID、端口、localStorage key 完全独立。
- 对已安装应用再次 `install-fpk`（即使新包版本更高）不会原地替换文件，仍显示旧版本/旧二进制。可靠更新顺序：
  ```bash
  sudo appcenter-cli stop qbittorrent-admin
  sudo appcenter-cli uninstall qbittorrent-admin
  sudo appcenter-cli install-fpk /tmp/qbittorrent-admin-1.0.4-x86.fpk --env /tmp/qb-admin.env
  sudo appcenter-cli start qbittorrent-admin
  ```
- 卸载保留 `/vol2/@appdata/qbittorrent-admin`（qBittorrent 配置、resume、日志、页面设置），但 fnOS 会回收该应用的目录 ACL。
  重装后页面会显示“需要重新授权”，需用“选择下载目录”重新走一次飞牛目录选择器；配置里的下载路径会保留，但未重新授权前没有访问权限。
- 安装后 fnOS 可能自动启动应用；刚安装完立即 `appcenter-cli start` 可能瞬时返回 `10500`，随后 `appcenter-cli list`、进程和日志显示 running。本次重装 1.0.1/1.0.2/1.0.3/1.0.4 时观察到该现象。
- 配置向导修改端口后，`cmd/config_callback` 会保存新值并重启本应用；若新端口已被占用，飞牛启动前检查会阻止启动，请改回空闲端口。
- 安装时选择的两个端口保存在 `/vol2/@appdata/qbittorrent-admin/webui_port` 与 `peer_port`（均 `0600`），作为向导环境变量之外的回退；向导值优先。
- `appcenter-cli list` 的版本列可能滞后；以页面页脚 `v1.0.4`、`/healthz`、`manifest` 和安装目录中二进制 SHA-256 为准。
- 本地手动安装的签名包，CLI 会打印 "Accepting package signature risk for local application"，这是本地手动安装提示；包内签名文件已生成并随包。

数据位置：

- 运行数据：`/vol2/@appdata/qbittorrent-admin`
  - `qb/qBittorrent/config/qBittorrent.conf`、`qb/qBittorrent/data/…`：qBittorrent profile
  - `downloads/`：应用自有默认下载目录（初始回退，目录授权后使用用户在飞牛上选择的共享目录）
  - `logs/app.log`、`logs/qbittorrent-nox.log`、`qb/qBittorrent/data/logs/qbittorrent.log`
  - `webui_port`、`peer_port`：安装向导/配置向导选择的内部 WebUI 端口与 P2P 端口回退记录（均 `0600`）
- 安装文件：`/vol2/@appcenter/qbittorrent-admin`（`/var/apps/qbittorrent-admin/target` 指向它）
- 入口 Socket：`/var/apps/qbittorrent-admin/target/app.sock`（实际 `/vol2/@appcenter/qbittorrent-admin/app.sock`）
- 应用临时/PID：`/vol2/@apptemp/qbittorrent-admin`（`qbittorrent-nox.pid`、`server.pid`）

## 使用说明

1. 使用飞牛管理员登录 fnOS。从桌面点击 **qBittorrent 下载**，或打开上面的网关 URL。
2. 在“下载目录”点击“选择下载目录”，在飞牛目录选择器中选择文件夹并点击“授权并设为下载位置”。页面返回后当前下载位置立即更新；
   初始状态曾使用测试目录，交付时已恢复为用户的 `/vol1/1000/下载` 并撤销测试目录授权。
3. 在“下载任务”或“概览”点击“添加任务”：粘贴 magnet/HTTP(S) `.torrent` 地址，或切换到 `.torrent 文件` 上传；
   “保存到”只列出已授权目录与当前目录，后端仍会再次校验。
4. 任务行可开始/暂停/移除；勾选任务后可批量开始、暂停、移除。移除时可选择保留或删除本地文件。
5. “速度与设置”修改常规/备用限速并保存，立即生效并持久化。备用限速开关是模式切换，可反复保存而不会翻转错乱。

更多验收数据见 [docs/TEST-REPORT.md](docs/TEST-REPORT.md)，截图见 `docs/screenshots/`。

## 已知边界

- 仅构建与验证 `platform=x86`（Linux x86_64），ARM 未支持。
- 官方 `qbittorrent-nox` 是 Alpine 3.24/musl 二进制，通过随包 musl loader 和同镜像提取的库运行在 Debian 12 fnOS 上；
  不属于 fnOS 系统库，也不依赖 NAS 上 Docker 运行。完整运行时约 157 MB，签名 fpk 约 125.5 MB。
- qBittorrent 是 GPLv3+（二进制约）及若干第三方许可；随包 `legal/` 提供 qBittorrent COPYING、GPLv2、GPLv3 与组件声明，本项目自身 MIT。
- qBittorrent 内部 API 在回环地址免密，依赖 fnOS 对本机账号与文件权限的隔离；应用入口本身仍只允许飞牛管理员。
- 由于 qBittorrent 不提供与 Transmission 完全相同的“限速开关并保留数值”模型，UI 中关闭常规限速会写入并显示 0（不限速）；
  这是有意映射到 qBittorrent 的持久化设置语义。
- 不迁移旧 Transmission 的任务/resume；两者可并行运行。需要在新应用重新添加任务（已有数据可被 qBittorrent 校验复用）。
- 未改动或重启旧 `transmission-admin`、`Transmission-SeedArk` 进程；本项目测试期间旧 Transmission 进程 PID 保持不变。
