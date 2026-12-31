# cups-console 开发进度

微信小程序六页源码已完成，涵盖首页、打印、身份证、扫描、任务和设置；Node Mock API、六页结构/交互测试通过。OpenAPI 3.0.3 已校验。未在微信开发者工具或真机编译验收。

ESP32/ESP32-S3 已通过 ESP-IDF 5.4.3 交叉编译，服务端支持注册、鉴权、心跳、转发及任务查询。尚未真机验收。

## OpenWrt 轻量版

轻量版独立标签 `lite`，支持四种 Linux 目标；安装包不包含历史数据。包含配置解析、能力分级、Lua 页面和模拟升级测试。

## Office 文档

Office 组件测试已独立通过，完整前端 24 项通过。Excel 打印区域在隔离环境验证；不以组件测试替代正式服务转换验收。

## 照片和发票打印

已加入照片、发票两页和后端排版接口。预览使用待打印 PDF，参数改变需重新生成。新增版面、格式、大小、能力与界面错误测试；实物打印质量与自动化测试分开记录。

## Vue 控制台

新版 Vue 已接入专用证件、扫描/复印、预设及原稿预览接口；自动化测试使用模拟设备，不代替浏览器和真机验收。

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
- 打印机能力模型已在 NAS 真机读取（source=ipp），Brother MFC-7360 能力摘要见上
- 真机打印（2026-12-30 14:58 CST）：单张 A4、1 份、黑白、单面、纵向、100%、默认边距、中文水印「内部资料 测试」（居中 45° 透明度 0.2 字号 48），CUPS job MFC-7360-8，应用状态 completed / status_source=ipp，打印页数 1；一次性任务，未重试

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

普通文档打印完整化（纸张、自定义纸张、类型、纸盒、方向、缩放、页码范围、边距、水印、预设、PDF/图片预览、水印实际打印）已在 NAS 部署并完成只读验证。下一阶段进入身份证打印。
## 身份证打印模块（2026-12-30，debdd6c）

- 独立入口 `/idcard`（正反面上传、拖拽、点击、`capture` 手机拍照）
- 会话式临时存储：`data/idcards/<随机id>/`，TTL 2 小时，容器启动清空，过期清理
- 自动边缘识别（OpenCV Canny+轮廓四边形）、透视矫正到 85.6×54 mm（1011×638 px @300dpi）、质量提示（模糊/偏暗/过曝/反光/不完整/长宽比）
- 手动四角点拖拽 → 重新透视矫正
- 调节：旋转 90°、角度微调、缩放、亮度、对比度、锐化、黑白、恢复原图
- 排版：同页上下/左右、分别两页、仅正面、仅反面；每页 1–6 份；85.6×54 实际大小 / 110% / 120% / 自定义；纸张/方向按 capabilities；间距、页边距、校准偏移、边框、圆角、裁剪线、标签
- 用途水印（中文模板 + 自定义，位置/角度/透明度/字号），预览与打印同一渲染链路
- API：`/api/v1/idcards`、`/{id}/{side}/image|detect|corners|adjust|reset|preview`、`/{id}/layout`、`/{id}/layout-preview`、`/{id}/print`、`DELETE /{id}`，全部 Token 鉴权
- 任务记录 Kind=idcard + 排版参数，不含图片；打印提交后自动删除临时目录；retry 明确返回「证件临时文件已删除，请重新上传」
- 真机打印（2026-12-30 15:28 CST）：单张 A4 虚构证件样图，同页上下、85.6×54 实际大小、间距 6mm、边距 8mm、边框/裁剪线/标签、中文水印“仅供身份验证使用”；Job `MFC-7360-9`，completed，status_source=ipp；打印后临时证件目录已删除，会话数 0；1 页 1 份，未重试

## 扫描 / OCR / 复印（2026-12-30，682f7fa）

- 扫描仪发现：eSCL（`CUPS_CONSOLE_ESCL_TARGETS` 配置 http 目标 + `/eSCL/ScannerCapabilities`）+ SANE（`scanimage -L`），能力解析（平板/ADF/双面/色彩模式/分辨率/最大尺寸），能力未知标 unknown
- 扫描任务：单页/ADF 多页/双面、取消、失败重试（重新提交）、进度轮询；输出 JPG/PNG/PDF；空白页检测、自动裁边、自动旋转、对比度增强（Pillow 后处理）；扫描临时目录 TTL 2 小时，启动清空
- OCR：`POST /api/v1/scans/{id}/ocr`（tesseract chi_sim+eng），TXT/搜索 PDF 下载；手动触发
- 复印：`POST /api/v1/scans/{id}/copy`（打印机、份数、颜色、双面、纸张、方向、缩放，按 capabilities 校验），任务进入现有任务列表，扫描/打印失败区分
- 身份证扫描：`POST /api/v1/idcards/{id}/{side}/scan`，扫描后直接进入识别/矫正/排版；前端身份证页新增扫描按钮
- 水印避让：默认 `outside`（卡片块下方空白处），选择居中时前端提示可能遮挡
- NAS 真机：容器有 `scanimage`/`tesseract`（chi_sim/eng/osd），`scanimage -L` 未发现扫描仪（Brother MFC-7360 需 brscan 专有驱动，Debian 无包；且未配置 eSCL 目标），`/api/v1/scanners` 返回空列表；未做真机扫描
- 测试：eSCL Mock（能力解析、单页、ADF 多页、失败/离线、取消、路径与鉴权、清理、身份证扫描录入）、扫描参数校验、复印参数校验等 72 个通过项