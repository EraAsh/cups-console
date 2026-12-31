# 架构设计

微信小程序通过 `/api/v1/miniprogram` 前缀和轮换的短期 Bearer 会话调用完整版；原有 Web、OpenWrt 与 ESP32 接口保持独立。上传限制、限流和请求范围见 [小程序接入部署文档](miniprogram.md) 与 [OpenAPI](openapi.json)。

ESP32 仅做流式 HTTP 代理：配网持久化到 NVS；设备独立令牌和打印任务所有权在 Go 服务校验；注册持久化，在线状态由短期心跳决定。CUPS 队列仍在服务端。详见 [ESP32 接入](esp32.md)。

## OpenWrt 轻量版

轻量版以构建标签切换入口、资源和 API 白名单，复用 Go 任务与预设存储，浏览器本地身份证排版。LuCI 使用白名单助手查询状态，UCI 经 procd 传入配置。Docker 版通过无桌面 OpenCV、无 GUI Office 和同层清缓存精简，OpenCV wheel 和 Brother 驱动限定 amd64。

## Office 文档

普通上传按扩展名分流至 LibreOffice 无界面转换，独立临时配置、禁止宏及链接更新、串行执行，输入最多 20 MiB、输出最多 200 页、转换限时 50 秒。源文件请求结束时清理，PDF 30 分钟到期，沿用普通打印权限、预览及能力校验。

## 照片和发票打印

认证后向 `/api/v1/photos/prepare` 或 `/api/v1/invoices/prepare` 发送 multipart：重复 `file` 加单个 `options` JSON。Go 限制字节和并发，照片由 Pillow 解码、Go 写入 PDF；发票由隔离的短期进程使用 Pillow、Poppler 和受限 OFD 解析器，按需调用 Tesseract。返回 file_id 与 preview_url，OCR 结果仅随响应返回。预览和 `/api/v1/print-jobs` 共用同一文件，后端锁定版式并核验设备能力。原件请求结束即清理，生成文件使用通用名称、私有权限，保留期 30 分钟，定期清理。

## Vue 控制台

Vite 产物由 Go 嵌入，新版使用同源 `/api/v1` 与 HttpOnly Cookie；旧页通过 `/legacy*` 保留。扫描先生成任务，再轮询、预览；复印在用户确认后调用该扫描任务的 `/copy`。证件只允许使用 `/idcards` 的专用打印端点。

针对已证实的 USB 接口抢占问题，只对目标扫描一体机的 USB VID/PID 和 usb_interface 写入 udev add/bind 匹配。只有当接口实际绑定到 usblp 时才对该接口解除绑定；不要全局 blacklist。修改前备份规则，回滚时恢复备份或删除新增规则，再重新加载 udev；使用合成事件及后续真实设备测试分开记录。

## 总体架构

```mermaid
flowchart LR
  Browser[Vue/TS Web UI] --> API[Go HTTP API]
  API --> Store[Job Store]
  API --> CUPS[CUPS Adapter]
  CUPS --> LP[lp/lpstat]
  API --> Files[Local Files]
  CUPS --> Printer[IPP/USB/LPR/9100 via CUPS]
```

MVP 使用模块化单体，HTTP、业务模型、文件存储和 CUPS 适配分层。CUPS 命令只存在于适配层，API 层不解析命令细节，后续可以替换为 IPP 原生客户端。

## 后端目录

```text
cmd/server/
  main.go       HTTP 路由、上传、任务提交、静态资源
  cups.go       CUPS 发现和打印适配
  store.go      任务持久化
  static/       内嵌 Web 控制台
internal/       后续拆分领域服务和基础设施
```

下一阶段会拆出 `internal/device`、`internal/print`、`internal/preview`、`internal/storage` 和 `internal/httpapi`，当前规模保持单体便于快速验证真实 CUPS 链路。

## 前端目录

```text
cmd/server/static/
  index.html    页面结构
  style.css     响应式样式
  app.js        API 调用和交互
```

正式前端迁移到 Vue 3 + TypeScript 后使用 `web/src/pages`、`web/src/components`、`web/src/api`，构建产物复制到 `cmd/server/static` 并由 Go embed 发布。

## 设备能力模型

```text
Device {
  id, name, displayName, kind, connection, uri, state,
  color: unknown|true|false,
  duplex: unknown|true|false,
  paperSizes[], mediaTypes[], trays[], resolutions[],
  scanSources[], tonerLevels[], capabilitiesUpdatedAt
}
```

设备不确认的能力必须是 `unknown`，前端不能把未知当作支持。CUPS 的 PPD/IPP 属性会在完整打印阶段填充该模型。

## 任务状态机

```mermaid
stateDiagram-v2
  [*] --> uploaded
  uploaded --> submitting
  submitting --> submitted
  submitting --> failed
  submitted --> queued
  queued --> printing
  queued --> paused
  queued --> cancelled
  printing --> completed
  printing --> paused
  printing --> cancelled
  printing --> failed
  paused --> printing
  paused --> cancelled
  failed --> submitting: retry
```

实现中的持久化状态为 `uploaded`、`submitting`、`queued`、`printing`、`paused`、`completed`、`cancelled`、`failed`、`unknown`。后台同步默认每 4 秒查询未完成任务和已完成任务；CUPS 中查不到任务时记录 `unknown`，不直接推断为 `completed`。

扫描任务：`created -> preparing -> scanning -> processing -> completed`，异常进入 `failed`，设备占用时可 `waiting` 后重试。

## MVP API

- `GET /api/v1/health`
- `GET /api/v1/devices`
- `GET /api/v1/printers/{name}/capabilities`
- `POST /api/v1/files`
- `GET /api/v1/print-jobs`
- `POST /api/v1/print-jobs`
- `GET /api/v1/print-jobs/{id}`
- `POST /api/v1/print-jobs/{id}/cancel`
- `POST /api/v1/print-jobs/{id}/pause`
- `POST /api/v1/print-jobs/{id}/resume`
- `POST /api/v1/print-jobs/{id}/retry`
- `GET /api/v1/readyz`

完整版本统一使用 `/api/v1`、JSON 错误格式、鉴权中间件、大小限制和过期清理。

## 打印机能力模型

能力接口优先向 CUPS 的 `/printers/{name}` 资源发送 IPP `Get-Printer-Attributes`，请求使用一个 `printer-uri` 和重复的 `requested-attributes` 属性。IPP 失败时使用 `lpoptions -p {name} -l` 回退，响应的 `source` 分别为 `ipp`、`cups-cli-fallback` 或 `unknown`，不会把回退结果标成 IPP。

能力中的未知值保持 `null`、`unknown` 或空数组。纸张保留 IPP 原始 media 名称，同时对已知标准纸张提供毫米尺寸。设备 URI 会移除查询参数。

能力结果按打印机名称缓存最多 30 秒，`refresh=1` 强制刷新。创建任务时后端重新查询或使用短缓存校验颜色、双面模式和份数；未知能力采用保守策略，只允许默认黑白、单面和基础份数。

能力模型的 Mock 测试覆盖正常响应、多值属性、零长度属性名、类型解析、collection 边界、截断和超大响应、超时、CLI 回退、来源标记、鉴权、路径校验、缓存刷新/过期/并发以及后端参数拒绝。真实 CUPS 和 Brother 设备验证必须单独记录，不能用 Mock 结果替代。

部署验证先检查真实队列、USB 设备、`printers.conf`、PPD 和驱动过滤器。宿主机没有设备或 CUPS 队列为空时停止恢复和部署，不能创建伪造队列，也不能用空队列返回的能力结果代表 Brother 设备。

## 数据库设计

完整版本使用 SQLite：

- `users(id, username, password_hash, role, created_at)`
- `devices(id, kind, name, uri, capabilities_json, status, updated_at)`
- `files(id, owner_id, path, original_name, content_type, size, expires_at)`
- `print_jobs(id, file_id, device_id, options_json, cups_job_id, status, error, created_at, finished_at)`
- `scan_jobs(id, device_id, options_json, output_path, status, error, created_at, finished_at)`
- `audit_logs(id, actor_id, action, resource_type, resource_id, created_at)`

当前低资源 MVP 用受限权限的 JSON 任务文件，避免在没有依赖管理和 CUPS 的环境里伪装成完整数据库能力。

## MVP 开发顺序

1. Go 服务和静态页面
2. CUPS 队列发现
3. 文件上传和临时文件权限
4. 真实 `lp` 打印提交
5. 任务状态和错误处理
6. Docker 与 CUPS 集成
7. Vue 3 前端迁移和 PDF 预览
8. SQLite、鉴权、SSE
9. Office
10. eSCL/SANE 扫描与复印

## 兼容性风险

- `lpstat` 和 `lp` 依赖系统 CUPS，容器需连接 CUPS socket 或运行 CUPS 服务
- 双面、颜色、纸张等选项名称受 PPD/IPP 能力影响，不能只依赖通用参数
- Raw 9100、LPD 和 IPP-S discovery 应统一由 CUPS 管理，直接探测容易误报
- SANE/eSCL 设备需要权限、网络广播或对应驱动
- ESP32 只能传输已处理的打印数据和上报状态，不能承担文档转换、OCR 或完整 CUPS

## 部署约束（真机验证后补充）

- 一体化容器的 CUPS 配置卷必须指向原 CUPS 部署的 `etc` 目录，驱动卷同理；指向空目录会导致容器内没有 `printers.conf`，`cupsd` 在 readiness 阶段直接退出，日志只显示 `cupsd exited before readiness`。
- 容器需要 `apparmor:unconfined` 以及 `/run/udev`、`/run/dbus/system_bus_socket` 挂载才能稳定访问 USB 打印机；隔离测试与生产 compose 的差异会掩盖真实问题，排障时先对齐运行参数。
- 能力接口（`source=ipp`）、后端参数拒绝、容器重启后的能力可用性均已在真实 CUPS 队列验证；独立 IPP/IPPS 网络打印机仍未验证。