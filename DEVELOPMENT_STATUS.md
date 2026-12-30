# cups-console 开发进度

更新时间：2026-12-30 09:45 CST
仓库：https://github.com/EraAsh/cups-console

## 当前结论

基础打印 MVP 已完成安全加固、任务状态同步、任务控制、Docker 一体化容器和真实 USB 打印机控制验证。

打印机能力模型已完成真机只读验证（2026-12-30 11:50 CST）：

- 新版 `cups-console:local` 已在 NAS 正式容器 `cups` 运行，`restart=unless-stopped`
- 正式容器 `GET /api/v1/printers/MFC-7360/capabilities` 返回 `source=ipp`
- 真机未授权 401、不存在 404、非法名称 400；后端按能力拒绝彩色/双面/超份数
- 容器重启后能力接口与队列仍正常；本轮打印页数 0
- 正式 compose 复用 `cups-web` 的数据/CUPS 配置/驱动卷，否则会挂到空目录导致 `cupsd exited before readiness`
- 已统一份数上限：产品上限 99，能力接口返回 `device_max_copies` 与 `effective_max_copies`，旧 `max_copies` 等于有效值；后端与前端均按有效值限制，新增 Go 与 Node 逻辑测试
- b9659c2 已部署 NAS 正式容器并只读验证：`device_max_copies=9999`、`effective_max_copies=99`、`max_copies=99`、`source=ipp`，容器重启后仍正常
- 权限复核：逐项去掉 `apparmor:unconfined`、`/run/udev`、`/run/dbus/system_bus_socket` 后容器与队列、capabilities 均正常，compose 已移除三项
- 真实浏览器实测（2026-12-30 14:00 CST）：选 Brother 自动加载 capabilities，状态 idle/source ipp/原因 none；彩色仅黑白、双面仅单面、份数上限 99；能力加载失败提示「能力加载失败：…」并回落保守值（max=1）；390 宽手机布局无横向溢出；任务按钮按状态出现（queued/printing：取消+暂停，paused：取消+继续，unknown：取消+重试，cancelled/failed：重试，completed：无）
- 已修复：刷新按钮保留选中打印机并刷新能力；`/api/v1/devices` 不再泄露序列号
- 尚未验证：独立 IPP/IPPS 网络打印机、真实彩色/双面输出、移除宽松权限后的真机打印扫描、身份证、照片、Office、OpenWrt、ESP32、小程序仍暂停。

## 已实现

### 普通文档打印完整化（e4ee545）

- 纸张：使用 capabilities 的真实纸张（名称/宽/高/mm），默认设备默认纸张；自定义纸张支持 mm/inch 自动换算，50–1200 mm 限制，按设备纸张范围校验
- 纸张类型、纸盒：仅允许 capabilities 返回值，未返回时明确提示未知
- 方向（纵向/横向/自动）、缩放（100%/适合页面/自定义 10–400%）、页码范围（全部/单页/范围/奇数/偶数）、边距（默认/自定义 mm/无边距需设备支持）
- 水印：参数校验 + 预览叠加 + 真正打印（提交前用 Pillow 叠加中文水印生成临时 PDF/PNG，原文件不覆盖，打印后清理；TXT 不支持水印；PDF 最多 50 页）
- 打印预设与纸张预设：GET/PUT/DELETE `/api/v1/presets`、`/api/v1/paper-presets`，JSON 持久化，重启保留
- 新接口：`GET /api/v1/files/{id}/preview/info`、`GET /api/v1/files/{id}/preview?page=N`（需 Token，PDF 页数/页面尺寸/缩略图，图片像素尺寸）
- 任务记录保存全部纸张参数，retry 复用；旧 jobs.json 兼容
- 前端改为分区布局（纸张/方向缩放/页码/边距/水印/份数颜色/预设），新增预览面板（切页、随纸张/方向/边距/水印联动）


### 基础打印

- Go 单体服务，前端静态资源嵌入
- CUPS 队列发现、`lp` 提交、Job ID 解析
- PDF、PNG、JPG、WEBP、BMP、TIFF、TXT 上传
- 份数、颜色、双面参数校验
- 任务持久化、后台状态同步、重启恢复

### 任务与重试

- 状态：`uploaded`、`submitting`、`queued`、`printing`、`paused`、`completed`、`cancelled`、`failed`、`unknown`
- 任务保存 `printer`、`copies`、`color`、`duplex`；旧 jobs.json 加载时补安全默认值
- 重试复用原任务完整参数
- CUPS 文本区分 completed / cancelled / aborted；无法确认保持 unknown
- 用户取消后的 `cancelled` 不会被同步覆盖
- 控制 API 全部鉴权

### IPP 原生任务状态（本次新增）

- 新增 IPP `Get-Job-Attributes` 适配层，优先查询原生任务状态
- 查询属性包括：`job-state`、`job-state-reasons`、`job-printer-uri`、`job-name`、`job-impressions-completed`、`time-at-creation`、`time-at-processing`、`time-at-completed`
- IPP 状态映射：`pending → queued`、`pending-held → paused`、`processing → printing`、`processing-stopped → paused/cancelled/failed`、`canceled → cancelled`、`aborted → failed`、`completed → completed`
- IPP 查询超时、连接失败或响应非法时回退现有 `lpstat` 逻辑
- 回退原因写入日志和任务错误信息，避免把回退状态误认为原生 IPP 状态
- 增加重复属性解析、全部状态映射、Mock IPP 响应、非法响应和超时测试
- 本地终态任务仍受保护，不会被后台同步随意覆盖
- 任务记录新增 `status_source`，可显示 `ipp` 或 `lpstat-fallback`

### 打印机能力模型（本轮）

- 新增鉴权接口 `GET /api/v1/printers/{name}/capabilities`
- 优先使用 IPP `Get-Printer-Attributes`，失败回退 `lpoptions`
- 返回 `source`、状态、颜色、双面、纸张、纸盒、分辨率、质量、份数、文档格式和耗材字段
- IPP 失败原因保留在 `fallback_reason`，未知能力不伪造
- 能力结果最多缓存 30 秒，支持 `?refresh=1` 强制刷新，并用互斥锁避免并发重复查询
- 创建任务后端按能力拒绝不支持的颜色、双面方式和份数；未知能力只允许黑白单面基础打印
- 前端选择打印机后自动加载能力，动态控制颜色、双面和份数，显示状态原因与能力来源
- 新增 6 个能力专项测试函数，覆盖 19 类能力接口、IPP 解析、回退、缓存、并发和后端限制断言

### IPP 真机验证

- 在真实 CUPS 队列提交任务 `queued → completed`
- CUPS access log 确认收到 `Get-Job-Attributes ipp://localhost/jobs/{id}`
- 控制台日志确认 `IPP Get-Job-Attributes 成功`
- 未出现 `IPP 查询失败，已回退 lpstat`
- 真实外部 `hold + cancel` 后，任务显示 `cancelled`，来源为 `ipp`
- 真实外部 `hold` 后重启容器，任务保持 `paused`，来源为 `ipp`
- 外部 `release` 后任务继续并完成，来源仍为 `ipp`
- IPP 请求改用 `/jobs` 端点，只传 `job-uri`；重复 `requested-attributes` 按零长度属性名编码

### 安全与部署

- 默认监听 `127.0.0.1:18767`，Compose 631 和 18767 均绑定 `127.0.0.1`
- 删除无效 `/uploads` 挂载
- 移除 udev、D-Bus 和 `apparmor:unconfined`，真实 USB 打印仍正常
- 持久化 `/data`、`/etc/cups`、`/var/spool/cups`、驱动目录
- entrypoint 以 `cupsd -f` 前台启动并监督 cupsd 和 cups-console
- healthcheck 同时检查控制台 health 和 CUPS 可响应
- 公开文档已去除私人 IP、部署路径、容器路径、备份路径和序列号

## 验证状态

### Mock 已验证（33 个 Go 测试函数通过）

任务生命周期、取消/暂停/继续、终态区分、取消状态保护、重试参数保留、旧 jobs.json 兼容、重启恢复、参数与路径安全、鉴权、上传安全、readyz 异常、Compose 默认端口只绑本机、IPP 请求编码、能力 IPP 响应、属性类型、多值/集合、非法响应、超时、CLI 回退、缓存、并发和能力参数拒绝。

### 真机已验证（脱敏）

- 真实 USB 打印机：PDF/TXT 任务提交并 completed
- 真实 CUPS IPP 查询：任务状态查询命中 `Get-Job-Attributes`，来源为 `ipp`
- 真实 CUPS IPP：任务提交后通过 IPP 读取到 queued/processing/completed 状态；本次短任务完成很快，日志最终确认 completed
- 真实 CUPS 外部取消：hold + cancel 后显示 cancelled，来源为 `ipp`
- 真实 CUPS 外部暂停/继续：hold 后 paused，release 后恢复并 completed，来源为 `ipp`
- 容器重启：未完成 held 任务仍通过 IPP 恢复为 paused
- 真实 pause：queued/printing → paused
- 真实 resume：paused → queued 并继续打印
- 真实 cancel：printing → cancelled，5 秒后仍为 cancelled
- 真实 retry：生成新 CUPS 任务，保留 3 份、黑白、双面长边；CUPS 显示正在打印第 7 页
- 容器重启：Token 哈希不变、队列保留、设备恢复、任务记录保留
- 杀死容器内 cupsd：容器退出并自动重启（RestartCount 0→1），health 和设备查询恢复
- 宿主机监听确认：631 和 18767 仅 `127.0.0.1`

### 尚未真机验证

- 独立 IPP/IPPS 网络打印机：尚未提供设备，未验证
- 真实双面输出（打印机驱动未确认支持）
- 真实彩色输出
- 扫描、OCR、复印、多用户登录、SQLite、SSE/WebSocket
- 打印机能力模型在本地代码中已完成第一版，NAS 真实能力读取尚未验证
- Brother MFC-7360 的真实能力摘要尚未记录
- NAS 只读检查确认现有集成测试容器 CUPS 正常但队列为空，未部署新版本，也未执行打印
- 队列为空原因已确认：宿主机没有检测到 Brother USB 设备，容器没有 USB 设备映射，容器内没有 `/dev/bus/usb`，持久化 CUPS 配置卷中也没有 `printers.conf`
- 按安全边界停止恢复操作，未删除或覆盖数据，未重建队列，未部署新版，未打印

## 质量门禁

```text
gofmt：通过
go vet ./...：通过
go test ./... -count=1：通过
go build -trimpath -o bin/cups-console ./cmd/server：通过
node --check cmd/server/static/task-controls.js：通过
node --check cmd/server/static/app.js：通过
go test -race ./cmd/server：通过
```

## 公开历史说明

公开 Git 历史中的早期提交仍包含已脱敏但这轮要求移除的私人部署信息（内网 IP、NAS 路径、设备序列号）。当前 HEAD 已清理；本轮未重写历史，是否使用 filter-repo 重写历史需维护者单独决定。

## 下一阶段

IPP 真机验证已完成。打印机能力模型和专项 Mock 测试已完成本地验证；NAS 只读检查确认 Brother USB 设备和队列配置均不存在，因此未恢复队列、未部署新版、未读 Brother 能力、未打印。待设备接入并确认原队列配置后再继续，纸张系统仍留在后续阶段。
