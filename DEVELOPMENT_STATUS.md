# cups-console 开发进度

更新时间：2026-12-29
仓库：https://github.com/EraAsh/cups-console

## 当前结论

基础打印 MVP 已完成安全加固、任务状态同步、任务控制 API、Docker 一体化容器和 USB 打印机验证。扫描、身份证、照片、Office、OpenWrt、ESP32、小程序仍暂停。

## 已完成

### 基础打印

- Go 单体服务，前端静态资源嵌入
- CUPS 队列发现
- PDF、PNG、JPG、WEBP、BMP、TIFF、TXT 上传
- 份数、颜色、双面参数校验
- 真实 `lp` 提交和 CUPS Job ID 解析
- 任务本地持久化

### 任务状态

持久化状态：`uploaded`、`submitting`、`queued`、`printing`、`paused`、`completed`、`cancelled`、`failed`、`unknown`。

任务保存份数、颜色、双面参数；旧任务加载时补安全默认值。取消、暂停、继续、重试 API 全部鉴权。重试复用原任务参数，已完成任务禁止重试。CUPS 文本区分 completed、cancelled、aborted，无法判断时保持 unknown，已取消状态不会被覆盖。

### 安全与部署

- 默认只监听 `127.0.0.1:18767`
- Compose 的 631 和 18767 默认绑定本机
- 删除无效 `/uploads` 挂载
- 移除未使用的 udev、D-Bus 和 AppArmor 越权映射
- 持久化控制台数据、CUPS 配置、CUPS spool 和驱动目录
- entrypoint 监督 cupsd 与 cups-console，子进程退出时停止容器
- healthcheck 同时检查控制台和 CUPS
- 公开文档已改为通用部署描述，不含私人网络、目录或序列号

## 已实现 / Mock / 真机状态

### 已实现

基础打印、任务状态、控制 API、重试参数保留、容器监督和持久化配置。

### Mock 已验证

任务生命周期、终态区分、取消状态保护、重启恢复、参数校验、鉴权、上传安全、readyz 异常和重试参数保留。

### 真机已验证

通用 USB 打印机环境已完成真实打印，任务状态从 queued 进入 completed。

### 尚未验证

真实 cancel、pause、resume、retry；真实双面；真实彩色；真实 IPP/IPPS；扫描；OCR；复印；多用户登录；SQLite；SSE/WebSocket。

## 质量门禁

```text
gofmt：通过
go vet ./...：通过
go test ./... -count=1：通过
go build -trimpath -o bin/cups-console ./cmd/server：通过
node --check cmd/server/static/task-controls.js：通过
```

## 下一阶段

先完成真实任务控制验证，再接入 IPP 查询、SQLite、正式登录和扫描模块。
