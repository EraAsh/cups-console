# 印桥 PrintBridge

**自托管的 CUPS 打印、扫描与任务控制台。** 支持 Docker 完整版、OpenWrt 轻量代理与实验性 ESP32 代理；仓库沿用 `EraAsh/cups-console` 地址，旧名仅用于说明仓库/历史兼容。

[![版本](https://img.shields.io/badge/release-开发中-blue)](https://github.com/EraAsh/cups-console/releases) [![许可证](https://img.shields.io/badge/license-MIT-green)](LICENSE) [![Docker](https://img.shields.io/badge/docker-self--hosted-2496ED?logo=docker&logoColor=white)](Dockerfile) [![架构](https://img.shields.io/badge/OpenWrt-amd64%20%7C%20arm64%20%7C%20armv7%20%7C%20mipsle-orange)](docs/openwrt.md)

## 能做什么

- **普通打印**：PDF、图片、文本上传与预览；纸张、纸盒、方向、缩放、页码、边距、份数、颜色、双面、水印与任务控制。
- **证件**：正反面上传、A4 排版预览、确认后打印。
- **扫描/复印**：SANE 扫描、状态、预览和下载；扫描完成并经用户确认后复印。
- **照片与发票**：图片排版预览；发票裁边与 A4/A5 排版，OCR 可选。
- **Office**：DOC/DOCX、XLS/XLSX、PPT/PPTX 转 PDF 预览与打印；Excel 打印区域及适应页面。
- **轻量端**：OpenWrt 轻量网页、任务与预设；ESP32 固件当前为实验性代理。
- **微信小程序**：六页原生源码和直连 API Mock 已提交；当前是 HTTPS 控制台直连版，云端中继尚未完成。

## 界面预览

以下截图来自已部署的旧版本 UI；品牌名切换后的截图和云端接入卡片尚未验收。

| 桌面浅色 | 手机浅色 |
|---|---|
| ![桌面浅色](docs/images/desktop-light.png) | ![手机浅色](docs/images/mobile-light.png) |
| 桌面深色见 [报告截图](https://github.com/EraAsh/cups-console/releases) | 手机深色见 [报告截图](https://github.com/EraAsh/cups-console/releases) |

## 架构

```mermaid
flowchart LR
  MP[微信小程序] -->|待实现：HTTPS API| CLOUD[云端中继]
  CLOUD -->|待实现：WSS 长连接| AGENT[本地 PrintBridge Docker]
  WEB[浏览器控制台] --> AGENT
  ESP[实验性 ESP32 代理] -.可配置上游.-> AGENT
  AGENT --> CUPS[CUPS]
  CUPS --> PRINTER[打印机]
  AGENT -.SANE.-> SCANNER[扫描仪]
```

云端中继目前是设计目标，**还没有可部署的云端服务或稳定协议**。小程序现阶段直连用户配置的控制台地址。不要把 NINGE 的第三方云服务误认为本项目组件。

## 部署方式

### Docker 完整版（NAS/服务器）

要求 Docker Compose、可访问的 CUPS 打印队列；本地 USB 打印机还需要映射设备和对应驱动。配置好 CUPS 共享数据目录后：

```bash
git clone https://github.com/EraAsh/cups-console.git
cd cups-console
docker compose up -d --build
curl http://127.0.0.1:18767/api/v1/health
```

Compose 默认 Web `127.0.0.1:18767`、CUPS `127.0.0.1:631` 只绑定本机。公网使用请放在自行管理的 HTTPS 反代后面；不要直接公开 CUPS。默认管理员账号/密码由环境配置提供，首次登录后必须修改。更完整准备步骤见 [Docker 部署说明](docs/deployment.md)。

### OpenWrt 轻量版

IPK 面向 x86-64、通用 arm64、armv7、mipsle；需要 opkg、CUPS 客户端，LuCI 需要相应兼容组件。轻量版不含 LibreOffice/OCR/OpenCV。先核对路由器架构和可用空间。见 [安装说明](docs/openwrt.md)。**尚未路由器实机验收。**

### ESP32 代理

ESP32/ESP32-S3 固件是实验性构建，目标是 Wi-Fi 配网后用受限缓冲代理文件到配置的控制台。刷机、分区和接口见 [ESP32 文档](docs/esp32.md)。**尚未实机烧录、接打印机或验证公网 TLS/OTA。**

### 微信小程序与云端中继

当前源码在 `miniprogram/`，需开发者填写自有 AppID 和 HTTPS 服务器地址，并在微信公众平台配置合法域名。现在通过 HTTPS 直连控制台 API；云端中继、设备扫码绑定、WSS 隧道和云托管部署文档尚未实现。见 [小程序接入](docs/miniprogram.md)。

## 配置、端口与数据

| 配置 | 默认/用途 |
|---|---|
| `CUPS_CONSOLE_ADDR` | 容器内监听地址，Compose 为 `0.0.0.0:18767` |
| `CUPS_CONSOLE_DATA_DIR` | 应用持久目录，Compose 为 `/data` |
| `CUPS_CONSOLE_API_TOKEN` | 可选 API 兼容令牌；不应写入公开仓库 |
| `CUPS_CONSOLE_ADMIN_USER` / `CUPS_CONSOLE_ADMIN_PASSWORD` | 管理员账户配置；密码需妥善保管并首次登录后修改 |

| 端口 | 默认用途 |
|---|---|
| 18767/tcp | Web/API，Compose 默认仅 NAS 本机 |
| 631/tcp | CUPS，Compose 默认仅 NAS 本机 |

| Compose 数据卷 | 内容 |
|---|---|
| `../cups-web/.data:/data` | 任务、索引、上传和应用令牌数据 |
| `../cups-web/.etc:/etc/cups` | CUPS 配置、队列及 PPD |
| `./.spool:/var/spool/cups` | CUPS spool |
| `../cups-web/.drivers:/opt/cups-drivers/data` | 驱动数据 |
| `/dev/bus/usb:/dev/bus/usb` | USB 设备访问（按实际部署收紧） |

启动前确认 Compose 引用的是已有且非空的 CUPS 配置目录，避免新容器看到空队列。完整运行形态以当前 `docker-compose.yml`、`Dockerfile` 和代码为准。

## 设备绑定

**云端设备 ID/二维码绑定尚未实现。** 当前本地控制台使用现有管理员登录和 API 鉴权；ESP32 自有令牌由开发配置流程提供。计划中的 UUID、二维码和重新生成/撤销语义尚未发布，不要按本文预期部署或扫码。

## 安全与隐私

- 管理界面应限制在可信局域网或经过身份验证的 HTTPS 反代后面。
- 不要将 API Token、管理员密码、设备密钥、二维码校验码提交 Git 或分享给无关人员。
- 上传文件用于用户发起的工作流；避免把敏感证件/票据交给未经信任的云服务。云中继未上线。
- 临时文件由服务端清理逻辑管理；手工部署/卸载前请备份并核对数据目录。不要在未备份时清目录。
- 黑白打印机的照片功能只做排版预览，不代表支持彩色纸面输出。

## 已知限制

- ESP32 与 OpenWrt 都没有真实硬件验收。
- 微信小程序未通过微信开发者工具或手机真机验收，仍为直连控制台版本。
- 公网合法域名、HTTPS 上传/下载、设备绑定及 WSS 云中继尚未验证/实现。
- 纸张、颜色、双面和扫描能力受 CUPS 队列、驱动及 SANE 实际能力限制。

## 常见问题

- **看不到打印机**：先在 CUPS 环境确认 `lpstat -p` 有队列；检查 `.etc` 挂载是否正确，USB 使用时检查宿主机和容器设备映射及对应过滤器。
- **扫描一直转圈**：确认 SANE 后端、USB 权限和 `scanimage -L`；检查任务状态和服务端日志，不要重复启动多个扫描任务。
- **USB 被 `usblp` 占用**：先按内核日志和设备实际占用排查；不要在没有确认时卸载宿主机驱动或重启 NAS。
- **小程序连接失败**：确认用户填写的地址可达、登录有效且 HTTPS 证书有效；发布版需在微信公众平台配置 request/uploadFile/downloadFile 合法域名。云端中继还未实现。
- **ESP32 云端不在线**：当前实验固件需要显式配置上游地址和设备令牌；项目没有 NINGE 云端兼容承诺。

## 开发与测试

Go 1.24+、Node.js 及 web lockfile 所需依赖：

```bash
npm --prefix web ci
npm --prefix web run typecheck
npm --prefix web run test
npm --prefix web run build
gofmt -w cmd/server/*.go
go vet ./...
go test ./... -count=1
go test -race ./cmd/server -count=1
go build -trimpath -o bin/cups-console ./cmd/server
node miniprogram/tests/structure.test.js
node miniprogram/tests/api.test.js
```

小程序目前只有 Node Mock/结构测试，不等于微信 DevTools 编译。

```text
cmd/server/   Go API、CUPS、IPP、扫描和嵌入式轻量页面
web/          Vue 完整版控制台
miniprogram/  微信原生六页和 Mock 测试
openwrt/      OpenWrt Makefile、LuCI、procd、UCI 与 IPK 打包
esp32/        ESP-IDF 实验代理固件
Dockerfile    完整版镜像
```

## API 与协议

基础 Web API 见 [OpenAPI 3.0.3](docs/openapi.json)。小程序 API 见 [小程序文档](docs/miniprogram.md)。云端中继协议尚未冻结，后续发布时会新增单独规范并同步 OpenAPI。

## 许可证与致谢

本项目按 [MIT License](LICENSE) 发布。感谢 CUPS、OpenWrt、ESP-IDF 及其开源社区。

## 旧名称迁移说明

本项目品牌从 cups-console 迁移到 **印桥 PrintBridge**。GitHub 仓库 URL、Go module 兼容路径及现有部署路径暂时保持不变，避免破坏现有 clone、Compose 和链接；本说明是 README 中唯一使用旧项目名的地方。
