# cups-console 完整开发进度

更新时间：2026-12-29 18:52
仓库：https://github.com/EraAsh/cups-console
当前分支：`main`
最新提交：`433ca47 fix: deploy integrated CUPS with Brother USB support`

## 1. 项目目标

`cups-console` 是一个面向家庭、小型办公室和打印店的本地 CUPS 打印 Web 控制台。

当前阶段只聚焦基础打印链路：

- CUPS 打印机发现
- 文件上传
- PDF、图片和 TXT 打印
- 份数、黑白/彩色、单双面参数
- 打印任务持久化
- CUPS 任务状态同步
- 取消、暂停、继续、重试
- Docker 一体化部署
- USB 打印机真实验证

本阶段明确暂停：

- 扫描
- OCR
- 身份证
- 照片
- Office 文档转换
- OpenWrt
- ESP32
- 小程序

## 2. 当前总体结论

基础打印 MVP 已经完成安全加固、任务状态闭环、Docker 一体化部署，并在 NAS 上接入 Brother MFC-7360 完成真实 USB 打印。

当前已经验证到：

```text
上传文件 → 创建 CUPS 任务 → 获得真实 CUPS Job ID
→ 后台轮询任务 → queued → completed
```

当前没有把以下内容标记为完成：

- 真实取消
- 真实暂停
- 真实继续
- 真实双面打印
- 真实彩色打印
- 真实 IPP/IPPS 打印机
- 扫描和复印

## 3. 已完成的功能

### 3.1 基础 HTTP 服务

- Go 单体服务
- 前端静态资源嵌入 Go 二进制
- 默认监听 `127.0.0.1:18767`
- 局域网访问需要手动设置监听地址
- HTTP `ReadHeaderTimeout`
- HTTP `ReadTimeout`
- HTTP `WriteTimeout`
- HTTP `IdleTimeout`
- SIGINT/SIGTERM 优雅退出
- `/api/v1/health` 存活检查
- `/api/v1/readyz` CUPS 就绪检查

### 3.2 API Token 鉴权

- 写接口需要 API Token
- 支持：
  - `Authorization: Bearer <token>`
  - `X-API-Token: <token>`
- Token 使用 `crypto/subtle.ConstantTimeCompare`
- Token 首次启动自动生成
- Token 持久化到 `data/api-token`
- 前端暂时把 Token 保存在浏览器 `localStorage`

localStorage 只适合本地单用户 MVP 使用。多人共用浏览器或页面存在恶意脚本时，Token 可能泄露。正式版本需要改为服务端会话、会话过期和 CSRF 防护。

### 3.3 文件上传安全

支持：

- PDF
- PNG
- JPG/JPEG
- WEBP
- BMP
- TIFF
- TXT

已实现：

- 50 MB 文件大小限制
- `http.MaxBytesReader`
- 扩展名白名单
- 实际 MIME 检查
- 拒绝伪造扩展名
- `filepath.Base` 清理原始文件名
- 128 位随机文件 ID
- 文件 ID 严格限制为 32 位小写十六进制
- 文件索引 `files.json`
- 文件权限 `0600`
- 上传目录权限 `0700`
- 上传文件 24 小时过期清理
- 打印成功或失败后清理临时文件
- 最终路径限制在 `uploads` 目录内
- 禁止 `../`、`*`、空 ID、超长 ID

### 3.4 CUPS 设备发现

当前通过 CUPS CLI 适配：

```text
lpstat -p -d -v
```

已实现：

- idle 状态解析
- printing 状态解析
- disabled 状态解析
- unknown 状态
- USB 设备 URI
- IPP 设备 URI
- 设备顺序稳定
- 设备去重
- 固定 `LC_ALL=C`
- CUPS 命令 context 超时
- 错误输出截断

### 3.5 打印提交

当前通过：

```text
lp -d <printer> -n <copies> [options] <file>
```

已实现：

- 份数
- 黑白
- 彩色参数保留
- 双面长边
- 双面短边
- 解析真实 CUPS Job ID
- CUPS 不可用时明确失败
- 不伪造成功打印

### 3.6 参数校验

- 份数限制 1～99
- `color` 只接受 `color` 或 `monochrome`
- `duplex` 只接受 `none`、`long-edge`、`short-edge`
- 创建任务前校验打印机存在
- JSON 请求体限制 64 KB
- JSON 拒绝未知字段
- 任务 ID 严格校验
- 操作前校验任务存在
- 操作前校验当前状态

## 4. 任务状态模型

持久化状态包括：

- `uploaded`
- `submitting`
- `queued`
- `printing`
- `paused`
- `completed`
- `cancelled`
- `failed`
- `unknown`

任务记录保存：

- 内部任务 ID
- 文件 ID
- 原始文件名
- CUPS Job ID
- 打印机名
- 份数
- 当前状态
- 错误信息
- 创建时间
- 提交时间
- 更新时间

任务记录保存到：

```text
jobs.json
```

### 4.1 CUPS 状态查询

当前使用：

```text
lpstat -W not-completed -o <printer>
lpstat -W completed -o <printer>
```

状态规则：

- 未完成队列中的普通任务：`queued`
- 输出包含 printing：`printing`
- 输出包含 paused/hold：`paused`
- 输出包含 cancel：`cancelled`
- 已完成队列中找到：`completed`
- CUPS 中查不到且无法确认结果：`unknown`

任务从 CUPS 消失时不会直接标记为 completed，避免误报成功。

### 4.2 后台同步

- 服务启动时同步一次
- 默认每 4 秒同步一次
- 只同步未完成任务
- 使用互斥锁避免同步并发修改同一任务
- 状态变化立即写入 `jobs.json`
- 服务退出时停止同步循环
- 服务重启后从任务文件恢复未完成任务

## 5. 任务控制 API

所有接口都需要 Token。

### 查询任务

```text
GET /api/v1/print-jobs/{id}
```

### 取消任务

```text
POST /api/v1/print-jobs/{id}/cancel
```

底层调用：

```text
cancel <cups-job-id>
```

### 暂停任务

```text
POST /api/v1/print-jobs/{id}/pause
```

底层调用：

```text
lp -i <cups-job-id> -H hold
```

### 继续任务

```text
POST /api/v1/print-jobs/{id}/resume
```

底层调用：

```text
lp -i <cups-job-id> -H release
```

### 重试任务

```text
POST /api/v1/print-jobs/{id}/retry
```

重试规则：

- 已完成任务不能重试
- 当前状态不允许时拒绝
- 原文件不存在时明确失败
- 成功重试后生成新的 CUPS Job ID
- 重试状态写回任务文件

## 6. readyz 行为

```text
GET /api/v1/readyz
```

当前区分：

- CUPS 客户端未安装：HTTP 503
- CUPS 服务不可用或命令失败：HTTP 503
- CUPS 正常但没有打印机：HTTP 200，返回 `no_printers`
- CUPS 正常且有打印机：HTTP 200，返回 `ready`

曾经发现并修复一个问题：CUPS 正常但没有队列时，`lpstat` 会返回非零退出码；旧逻辑误判为服务异常。现在会识别 `No destinations added` 和 `no system default destination`，正确返回空打印机状态。

## 7. Docker 一体化部署

### 7.1 设计

同一个容器内运行：

- CUPS daemon
- cups-console

不依赖宿主机 CUPS socket。

容器启动流程：

1. entrypoint 创建数据目录
2. 启动 `cupsd`
3. 等待 CUPS 可响应
4. 使用非 root 用户 `cupsconsole` 启动 cups-console

CUPS daemon 以 root 运行是系统服务的正常要求；cups-console 子进程使用非 root 用户运行。

### 7.2 Dockerfile

镜像包含：

- CUPS
- cups-client
- curl
- util-linux
- `printer-driver-brlaser`
- Go 编译出来的 cups-console

非 root 用户：

```text
cupsconsole
```

用户加入：

```text
lp
```

### 7.3 Compose

默认端口：

```text
127.0.0.1:18767:18767
```

CUPS Web 端口：

```text
631:631
```

数据使用 Docker volume 或部署目录持久化：

- 控制台数据
- CUPS 配置
- CUPS spool
- 上传文件
- 打印机驱动数据

## 8. NAS 部署记录

### 8.1 NAS 环境

NAS：

```text
192.168.5.15
```

Docker 容器原来是：

```text
cups
```

原镜像：

```text
hanxi/cups-web:latest
```

原服务端口：

```text
631
1180
```

### 8.2 原 CUPS 服务

替换前已确认原 CUPS 正常运行，并发现：

```text
Brother MFC-7360
```

原队列：

```text
MFC-7360
```

USB URI：

```text
usb://Brother/MFC-7360?serial=000G01234567890
```

原部署配置已备份：

```text
/volume2/B盘/docker/cups-web/docker-compose.yaml.bak_cups_console_20261229
```

原配置、驱动、上传目录和 CUPS 队列数据均保留，没有删除。

### 8.3 新一体化容器

新容器仍使用：

```text
cups
```

新镜像：

```text
cups-console:nas-v2
```

部署目录：

```text
/volume2/B盘/docker/cups-console
```

复用的原目录：

```text
/volume2/B盘/docker/cups-web/.etc
/volume2/B盘/docker/cups-web/.data
/volume2/B盘/docker/cups-web/.uploads
/volume2/B盘/docker/cups-web/.drivers
```

USB 映射：

```text
/dev/bus/usb
```

额外映射：

```text
/run/udev
/run/dbus/system_bus_socket
```

### 8.4 NAS 实测结果

真实验证通过：

```text
health：HTTP 200
readyz：HTTP 200
设备发现：HTTP 200
```

设备结果：

```json
{
  "name": "MFC-7360",
  "display_name": "MFC-7360",
  "device_uri": "usb://Brother/MFC-7360?serial=000G01234567890",
  "state": "idle"
}
```

驱动验证：

```text
/usr/lib/cups/filter/rastertobrlaser
```

cups-console 子进程验证：

```text
cupscon+ /usr/local/bin/cups-console
```

说明控制台进程确实不是 root。

### 8.5 真实打印任务

测试文件：

```text
cups-console-test-page.txt
```

测试打印机：

```text
MFC-7360
```

提交结果：

```text
上传：成功
提交：成功
CUPS Job ID：MFC-7360-1
初始状态：queued
最终状态：completed
```

这是真实 NAS USB 打印结果，不是 Mock。

## 9. 测试结果

### 9.1 Go 质量门禁

已单独执行并通过：

```text
gofmt：通过
go vet ./...：通过
go test ./... -count=1：通过
go build -trimpath -o bin/cups-console ./cmd/server：通过
```

当前共有 19 个 Go 测试。

### 9.2 Mock 覆盖

覆盖：

- idle、printing、disabled
- 无打印机
- USB 和 IPP URI
- Mock `lpstat` 成功
- Mock `lpstat` 失败
- Mock `lp` 成功
- Mock `lp` 失败
- 任务提交失败
- queued → printing → completed
- queued → paused → unknown
- printing → cancelled
- 已完成任务禁止重试
- 非法状态禁止控制
- 非法任务路径
- 不存在任务
- readyz 客户端未安装
- readyz CUPS 命令失败
- readyz 无打印机
- readyz 正常打印机
- 服务重启后任务恢复
- 路径穿越
- 随机 ID
- MIME 校验
- 上传权限
- 过期清理
- Token 鉴权

### 9.3 前端检查

```text
node --check cmd/server/static/task-controls.js：通过
```

前端已增加：

- 取消按钮
- 暂停按钮
- 继续按钮
- 重试按钮
- 根据任务状态动态显示按钮
- 每 4 秒刷新任务列表

## 10. 当前已验证和未验证内容

### 已验证

- Go 编译
- Go vet
- Go 测试
- 文件上传安全
- Token 鉴权
- 任务状态 Mock
- 任务控制 Mock
- 服务重启恢复 Mock
- Docker 一体化镜像构建
- Docker 一体化容器启动
- 容器内 CUPS 启动
- 容器内 readyz
- 容器内设备查询
- 非 root cups-console
- NAS USB 打印机发现
- Brother MFC-7360 真实打印
- queued → completed 真实状态变化

### 未验证

- 真实取消
- 真实暂停
- 真实继续
- 真实重试
- 真实双面打印
- 真实彩色打印
- 真实 IPP/IPPS 打印机
- ADF 扫描
- 平板扫描
- OCR
- 复印
- Docker volume 重启持久化专项测试
- 多用户登录
- SQLite
- SSE/WebSocket

## 11. 当前已知问题

### 11.1 CUPS 查询使用 CLI

当前没有接入 IPP 原生 `Get-Job-Attributes`，仍依赖 `lpstat` 输出格式。

后续可能需要处理不同 CUPS 版本、驱动和语言环境的输出差异。

### 11.2 控制操作还没有真实打印机验证

Mock 已覆盖 cancel、pause、resume，但尚未在 MFC-7360 上实际执行这些操作。

### 11.3 前端仍是原生 HTML/CSS/JS

当前没有迁移到 Vue 3 + TypeScript，也没有 PDF 预览和复杂打印排版。

### 11.4 JSON 文件存储

当前使用：

```text
jobs.json
files.json
```

适合当前单进程 MVP，长期需要迁移 SQLite。

### 11.5 Token 仍存 localStorage

当前方便本地使用，但存在浏览器端泄露风险，正式登录阶段需要改会话机制。

### 11.6 NAS 当前只验证了 USB 打印

MFC-7360 的 USB 打印已经成功，IPP/IPPS 和网络打印机还没有验证。

## 12. 启动和 API 示例

### 本机启动

```bash
cd /opt/data/cups-console
make run
```

默认地址：

```text
http://127.0.0.1:18767
```

### API Token

```bash
TOKEN=$(cat ./data/api-token)
```

健康检查：

```bash
curl http://127.0.0.1:18767/api/v1/health
```

CUPS 就绪检查：

```bash
curl -H "Authorization: Bearer $TOKEN" \
  http://127.0.0.1:18767/api/v1/readyz
```

设备查询：

```bash
curl -H "Authorization: Bearer $TOKEN" \
  http://127.0.0.1:18767/api/v1/devices
```

文件上传：

```bash
curl -H "Authorization: Bearer $TOKEN" \
  -F file=@example.pdf \
  http://127.0.0.1:18767/api/v1/files
```

任务查询：

```bash
curl -H "Authorization: Bearer $TOKEN" \
  http://127.0.0.1:18767/api/v1/print-jobs
```

任务控制：

```bash
curl -X POST -H "Authorization: Bearer $TOKEN" \
  http://127.0.0.1:18767/api/v1/print-jobs/<job-id>/cancel

curl -X POST -H "Authorization: Bearer $TOKEN" \
  http://127.0.0.1:18767/api/v1/print-jobs/<job-id>/pause

curl -X POST -H "Authorization: Bearer $TOKEN" \
  http://127.0.0.1:18767/api/v1/print-jobs/<job-id>/resume

curl -X POST -H "Authorization: Bearer $TOKEN" \
  http://127.0.0.1:18767/api/v1/print-jobs/<job-id>/retry
```

## 13. 重要提交记录

```text
433ca47 fix: deploy integrated CUPS with Brother USB support
a6d233b feat: run CUPS and console in one container
16ef834 feat: close CUPS job lifecycle loop
ca52e6e docs: add development status
8bc9f88 fix: harden MVP file and print APIs
dc60142 chore: use dedicated default port 18767
7f99971 feat: add cups console MVP
```

## 14. 下一阶段建议

下一步按这个顺序：

1. 在 NAS 上验证真实 cancel；
2. 在 NAS 上验证真实 pause/resume；
3. 验证失败任务 retry；
4. 验证 Docker volume 重启后队列和任务记录；
5. 接入一台 IPP 网络打印机；
6. 评估 IPP 原生任务属性查询；
7. 迁移 SQLite；
8. 再做正式登录和 Vue 前端；
9. 最后再开发扫描、OCR、身份证、照片和复印。

## 15. 最终判断

当前基础打印 MVP 已经完成：

- 代码质量门禁通过
- 安全加固完成
- 任务状态同步完成
- 任务控制代码和 Mock 完成
- Docker 一体化完成
- NAS USB 打印机真实打印完成

当前不能声称所有打印场景都完成。真实取消、暂停、继续、双面、彩色、IPP 和扫描功能仍需要后续验证和开发。