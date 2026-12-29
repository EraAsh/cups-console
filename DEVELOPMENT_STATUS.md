# cups-console 开发进度

更新时间：2026-12-29
仓库：https://github.com/EraAsh/cups-console
当前分支：`main`
最新提交：`8bc9f88 fix: harden MVP file and print APIs`

## 1. 当前结论

项目已经完成“安全加固后的基础打印 MVP”阶段，可以在安装 CUPS 的 Linux 环境中启动并连接真实 CUPS 队列。

当前没有把扫描、OCR、身份证、照片、发票和 Office 转换标记为完成。当前开发重点是先保证基础打印链路的安全、可维护和可验证。

按完整需求估算，当前整体完成度约为 10%～15%；基础打印 MVP 已完成，完整打印扫描平台仍处于早期阶段。

## 2. 已完成的功能

### 基础服务

- Go 单体后端
- 内嵌 Web 静态资源
- 默认端口 `18767`
- 默认只监听 `127.0.0.1:18767`
- `/api/v1/health` 存活检查
- `/api/v1/readyz` CUPS 就绪检查
- HTTP 读超时、写超时、请求头超时和空闲超时
- SIGINT/SIGTERM 优雅退出

### CUPS 适配

- 使用 `lpstat -p -d -v` 查询打印机
- 使用 `lp` 提交打印任务
- 通过可注入命令执行器支持 Mock 测试
- 固定 `LC_ALL=C`，避免系统语言影响解析
- 解析 idle、printing、disabled、unknown 状态
- 解析 USB 和 IPP 设备 URI
- 保持设备输出顺序并去重
- 解析 `lp` 返回的真实任务 ID
- 查询和打印命令均有 context 超时
- 错误输出限制为 500 字符
- CUPS 不可用时返回明确错误，不伪造打印机或成功任务

### 文件上传

- 支持 PDF、PNG、JPG/JPEG、WEBP、BMP、TIFF、TXT
- 文件大小限制 50 MB
- 使用 `http.MaxBytesReader` 限制请求体
- 同时检查扩展名和实际 MIME
- 拒绝伪造扩展名文件
- 使用 `filepath.Base` 清理原始文件名
- 存储文件名使用 128 位随机 ID
- 文件权限为 `0600`
- 上传目录权限为 `0700`
- 原始文件名、大小、MIME、上传时间和过期时间写入文件索引
- 文件 24 小时后自动过期清理
- 打印提交成功或失败后删除临时文件

### 文件和任务安全

- 文件 ID 和任务 ID 使用 `crypto/rand` 生成
- 文件 ID 严格限制为 32 位小写十六进制
- 使用 `files.json` 保存文件索引
- 不再使用用户输入拼接 `filepath.Glob`
- 最终路径必须位于 `uploads` 目录内
- 拒绝 `../`、`*`、空 ID、超长 ID 等攻击输入
- 任务文件使用同目录原子写入，避免跨文件系统 rename 失败
- 任务记录保存在 `jobs.json`

### API 鉴权和参数校验

- 写接口需要 API Token
- 支持 `Authorization: Bearer <token>`
- 支持 `X-API-Token: <token>`
- Token 自动生成并持久化到 `data/api-token`
- `copies` 限制为 1～99
- `color` 只允许 `color`、`monochrome`
- `duplex` 只允许 `none`、`long-edge`、`short-edge`
- 创建打印任务前校验打印机是否存在
- JSON 请求拒绝未知字段
- JSON 请求体限制为 64 KB

### 发布工程

- MIT LICENSE
- Dockerfile
- docker-compose.yml
- GitHub Actions CI
- CI 执行 gofmt、go vet、go test、go build
- README 已补充鉴权、默认监听和部署说明

## 3. 已完成的测试

### Go 质量检查

以下命令已实际执行并通过：

```bash
GOTOOLCHAIN=local gofmt -w cmd/server/*.go
go vet ./...
go test ./... -count=1
go build -trimpath -o bin/cups-console ./cmd/server
```

测试结果：

```text
ok  cups-console/cmd/server
```

二进制已成功生成，大小约 10.7 MB。

### Mock CUPS 测试

已覆盖：

- `lpstat` idle 状态
- `lpstat` printing 状态
- `lpstat` disabled 状态
- USB 设备 URI
- IPP 设备 URI
- 无打印机
- Mock `lpstat` 成功
- Mock `lp` 成功
- Mock 命令失败
- 打印机离线错误
- 真实 CUPS 任务 ID 解析
- 设备输出顺序稳定

### 安全测试

已覆盖：

- 文件 ID 路径穿越
- `../jobs`
- `../../etc/passwd`
- `*` 通配符
- 空文件 ID
- 超长文件 ID
- 随机 ID 唯一性和格式
- 文件索引持久化
- 过期文件清理
- 文件权限 `0600`
- 不支持的扩展名
- 伪造 PDF
- 超大文件
- 未授权写接口返回 401

### HTTP 实测

在端口 `18767` 启动编译后的二进制后，已实际验证：

| 请求 | 结果 |
|---|---|
| `GET /api/v1/health` | HTTP 200 |
| 未带 Token 的写接口 | HTTP 401 |
| 带 Token 查询设备 | HTTP 503，正确提示 CUPS 未安装 |
| 伪造 PDF 上传 | HTTP 400，正确识别 MIME 不匹配 |
| 上传目录权限 | `0700` |

当前测试环境没有安装 CUPS，所以没有伪造真实打印结果。

## 4. 当前目录结构

```text
cups-console/
├── .github/workflows/ci.yml
├── cmd/server/
│   ├── cups.go
│   ├── cups_test.go
│   ├── http_test.go
│   ├── main.go
│   ├── security_test.go
│   ├── store.go
│   ├── store_test.go
│   ├── upload_test.go
│   └── static/
│       ├── app.js
│       ├── index.html
│       └── style.css
├── Dockerfile
├── docker-compose.yml
├── LICENSE
├── Makefile
├── README.md
├── docs/architecture.md
└── go.mod
```

## 5. 当前启动方式

### 本机启动

```bash
cd /opt/data/cups-console
make run
```

默认访问：

```text
http://127.0.0.1:18767
```

### 局域网启动

只有明确需要局域网访问时才开启：

```bash
CUPS_CONSOLE_ADDR=0.0.0.0:18767 \
CUPS_CONSOLE_DATA_DIR=./data \
make run
```

启动后把 `data/api-token` 填入页面。不要直接暴露到公网。

### Docker

```bash
docker compose up -d --build
```

当前 Docker 配置会：

- 构建 Go 二进制
- 安装 CUPS 和 cups-client
- 暴露 `18767`
- 持久化 `/data`
- 挂载宿主机 CUPS socket

Docker 真实启动和打印还没有在当前环境完成，因为当前 Hermes 容器只有 Docker 客户端，没有可连接的 Docker daemon。

## 6. 尚未完成的功能

### P0/P1 可靠性功能

- CUPS 任务状态轮询
- `queued`、`printing`、`paused`、`completed`、`cancelled` 状态同步
- 取消任务接口
- 暂停任务接口
- 继续任务接口
- 重试任务接口
- 服务重启后恢复未完成任务
- 真实 CUPS 任务消失后的状态判断
- 登录失败限流
- 多用户和角色权限

### 完整打印功能

- PDF 分页预览和缩略图
- 页码范围、奇数页、偶数页
- 纸张尺寸和纸张类型
- 纸盒选择
- DPI 和质量
- 缩放、适合页面、实际大小
- 多页拼版
- 页边距
- 文字水印和图片水印
- 打印预设
- 打印机能力动态读取
- Office 文档转换和预览

### 专用场景

- 照片打印
- 证件照排版
- 身份证正反面排版
- 身份证边缘识别和透视矫正
- 身份证用途水印
- 发票裁剪和排版

### 扫描和复印

- eSCL/AirScan
- SANE
- 平板扫描
- ADF 扫描
- 双面扫描
- 批量扫描
- 扫描预览
- PDF 合并
- OCR 和可搜索 PDF
- 扫描后打印
- 普通复印
- 一键身份证复印

### 多平台和客户端

- Vue 3 + TypeScript 前端工程
- SSE 或 WebSocket 实时状态推送
- SQLite 数据库
- Linux 安装脚本和 systemd
- OpenWrt 软件包和 LuCI 页面
- ESP32/ESP32-S3 代理
- 小程序接入示例
- 多架构镜像发布
- GitHub Release 自动打包

## 7. 当前已知限制

1. 当前环境没有 CUPS、`lpstat` 和 `lp`，无法验证真实打印机。
2. 当前环境无法连接 Docker daemon，Dockerfile 和 Compose 只完成静态配置，尚未实机启动验证。
3. 当前设备能力仍主要来自 `lpstat`，尚未接入 IPP `Get-Printer-Attributes`。
4. 双面、彩色、纸张和打印质量参数尚未根据打印机真实能力动态校验。
5. 任务提交后目前只记录 `queued`，尚未持续同步 CUPS 后续状态。
6. 当前仍使用 JSON 文件存储，暂未迁移 SQLite。
7. 当前前端仍是内嵌原生 HTML/CSS/JS，尚未迁移 Vue 3 + TypeScript。
8. API Token 是单管理员 Token，暂未实现用户登录、会话和角色权限。

## 8. 下一步开发顺序

### 下一步：任务状态和 CUPS 控制

1. 设计 CUPS 任务状态模型。
2. 增加 `lpstat -W not-completed` 或 IPP 查询适配器。
3. 增加任务同步后台循环。
4. 增加取消、暂停、继续、重试接口。
5. 用 Mock CUPS 覆盖状态变化。
6. 接入真实 CUPS 环境验证 PDF 和图片打印。

### 再下一步：Docker 真机验证

1. 在有 Docker daemon 的服务器上构建镜像。
2. 启动 CUPS 容器和 cups-console 容器。
3. 验证 CUPS socket 或内部 CUPS 服务连接。
4. 验证 health、ready、设备发现和真实任务提交。
5. 接入一台真实 USB 或 IPP 打印机。

### 后续：完整打印体验

1. Vue 3 + TypeScript 前端。
2. PDF 预览。
3. 打印参数和设备能力模型。
4. Office 转换。
5. 照片、身份证和发票入口。
6. 扫描和复印。

## 9. 重要提交记录

```text
8bc9f88 fix: harden MVP file and print APIs
 dc60142 chore: use dedicated default port 18767
7f99971 feat: add cups console MVP
```

## 10. 结论

当前版本已经从“能启动并提交基础打印”推进到“默认不暴露、写接口有鉴权、文件路径受控、上传内容校验、CUPS 命令有超时、具备 CI 和 Docker 基础配置”的安全 MVP。

在真实 CUPS、Docker 和打印机环境完成验证前，不把完整 MVP 或真机兼容性标记为完成。
