# cups-console 开发进度

更新时间：2026-12-29 16:33
仓库：https://github.com/EraAsh/cups-console
当前分支：`main`

## 当前结论

基础打印 MVP 已完成安全加固。本阶段的 CUPS 任务状态同步、任务控制、重启恢复、readyz 异常状态 Mock、前端控制按钮和自动刷新已经完成，并通过本地代码质量门禁。Docker 已改为同一容器内运行 CUPS 和 cups-console 的一体化模式，并已在服务器隔离容器中完成启动验证。

服务器一体化容器和 NAS 上的 Brother MFC-7360 已完成真实打印验证。

以下模块继续暂停：扫描、OCR、身份证、照片、Office、OpenWrt、ESP32。

## 本阶段完成内容

### 任务状态和同步

持久化状态包括：`uploaded`、`submitting`、`queued`、`printing`、`paused`、`completed`、`cancelled`、`failed`、`unknown`。

任务保存文件 ID、CUPS Job ID、打印机名、创建时间、提交时间、更新时间和错误信息。

CUPS 查询使用：

- `lpstat -W not-completed -o <printer>` 查询未完成任务
- `lpstat -W completed -o <printer>` 查询已完成任务
- 固定 `LC_ALL=C`
- context 超时
- 查不到任务时标记 `unknown`，不直接推断为 `completed`

后台同步：

- 服务启动时同步一次
- 默认每 4 秒同步一次
- 只同步未完成任务
- 互斥锁避免并发修改同一任务
- 服务退出时停止
- 状态变化持久化到 `jobs.json`

### 任务控制 API

全部接口需要 API Token：

- `GET /api/v1/print-jobs/{id}`
- `POST /api/v1/print-jobs/{id}/cancel`
- `POST /api/v1/print-jobs/{id}/pause`
- `POST /api/v1/print-jobs/{id}/resume`
- `POST /api/v1/print-jobs/{id}/retry`

规则：

- 校验任务 ID 和任务是否存在
- 校验当前状态是否允许操作
- `cancel` 使用 CUPS `cancel`
- `pause` 使用 `lp -i <job-id> -H hold`
- `resume` 使用 `lp -i <job-id> -H release`
- 已完成任务不能重试
- 原文件删除后重试明确失败
- 控制成功后立即持久化状态

### readyz

`/api/v1/readyz` 会实际执行 CUPS 查询，区分：

- CUPS 客户端未安装
- CUPS 命令失败，例如服务未启动或 socket 不可访问
- CUPS 正常但没有打印机
- CUPS 正常且有打印机

### 其他收尾

- Token 比较使用 `crypto/subtle.ConstantTimeCompare`
- Compose 默认端口为 `127.0.0.1:18767:18767`
- Dockerfile 使用非 root 用户 `cupsconsole`
- Docker 用户加入 `lp` 组
- `/data` 和 `/data/uploads` 使用私有权限
- 前端增加取消、暂停、继续、重试按钮
- 前端每 4 秒刷新任务列表
- README 受保护 API 示例全部带 Authorization Token
- README 说明 localStorage Token 风险
- 架构文档已更新状态机和 API

## 测试结果

当前共有 19 个 Go 测试，全部通过。

覆盖：

- queued → printing → completed
- queued → paused → unknown
- printing → cancelled
- 已完成任务禁止重试
- 非法状态禁止控制
- 非法任务路径和不存在任务
- readyz：客户端未安装、CUPS 错误、无打印机、正常打印机
- 任务文件重启恢复
- Mock CUPS 成功、失败、状态查询和控制
- 文件路径穿越、MIME、权限、过期清理和 Token 鉴权

单独执行结果：

```text
gofmt：通过
go vet ./...：通过
go test ./... -count=1：通过
ok cups-console/cmd/server
go build -trimpath -o bin/cups-console ./cmd/server：通过
```

额外检查：

```text
node --check cmd/server/static/task-controls.js：通过
```

二进制：`bin/cups-console`，约 10.7 MB。

之前命令看似卡住的原因是两个残留的 `cups-console` 测试服务进程。清理后四条命令分别正常返回，没有把超时当通过。

## 当前启动方式

```bash
cd /opt/data/cups-console
make run
```

访问：`http://127.0.0.1:18767`

Token 文件：`data/api-token`

前端暂时把 Token 保存在浏览器 localStorage，存在多人共用浏览器或恶意脚本读取的风险，正式登录阶段应改成服务端会话。

Docker Compose 默认绑定本机：

```text
127.0.0.1:18767:18767
```

需要局域网访问时需手动修改端口绑定，并继续保留 Token 鉴权。

## 尚未真机验证

- 真实 CUPS 服务和 socket
- 真实 USB 打印已验证；真实 IPP 打印机仍未验证
- 真实 queued → completed 已验证
- 真实 cancel、pause、resume
- 真实彩色、黑白、双面打印
- Docker image 构建和 Compose 启动
- 真实取消、暂停、继续控制
- Docker 容器内 readyz

服务器 Docker daemon 已确认存在。一体化镜像已在隔离容器中构建并启动。NAS 上的 Brother MFC-7360 已接入并完成测试页打印。

服务器隔离验证结果：

- 镜像构建：成功
- 容器启动：成功
- `GET /api/v1/health`：HTTP 200
- `GET /api/v1/readyz`：HTTP 200，`{"status":"no_printers"}`
- `GET /api/v1/devices`：HTTP 200，空设备列表
- cups-console 子进程：`cupsconsole` 非 root 用户
- CUPS：容器内可用

NAS 真实验证：

- 打印机：Brother MFC-7360
- USB URI：`usb://Brother/MFC-7360?serial=000G01234567890`
- 驱动：`rastertobrlaser` 已存在
- 控制台 API：health HTTP 200、readyz HTTP 200、devices HTTP 200
- 上传 TXT：成功
- 提交任务：成功，CUPS Job ID `MFC-7360-1`
- 最终状态：`completed`
- NAS Brother MFC-7360：已发现并真实打印
- 测试任务 `MFC-7360-1`：queued → completed

真实 Linux + CUPS 验证：

```bash
sudo apt-get install cups cups-client
sudo systemctl enable --now cups
lpstat -p -d -v

CUPS_CONSOLE_API_TOKEN='change-this-token' \
CUPS_CONSOLE_ADDR=127.0.0.1:18767 \
CUPS_CONSOLE_DATA_DIR=./data \
./bin/cups-console

TOKEN='change-this-token'
curl http://127.0.0.1:18767/api/v1/health
curl -H "Authorization: Bearer $TOKEN" http://127.0.0.1:18767/api/v1/readyz
curl -H "Authorization: Bearer $TOKEN" http://127.0.0.1:18767/api/v1/devices
```

Docker 验证：

```bash
docker compose build
docker compose up -d
docker compose ps
curl http://127.0.0.1:18767/api/v1/health
```

还要确认宿主机 CUPS socket 存在、容器用户所在组可访问 socket，再接入真实打印机验证任务控制。

## 尚未完成内容

- IPP 原生 Get-Job-Attributes
- SQLite
- 多用户登录和角色权限
- 登录限流
- SSE/WebSocket
- Vue 3 + TypeScript
- PDF 预览
- Office 转换
- 照片、身份证、发票
- 扫描、OCR、复印
- OpenWrt、ESP32、小程序
- 多架构 Release

## 结论

本阶段已完成“代码与 Mock 闭环”，质量门禁全部通过；真实 CUPS、Docker 和打印机仍未验证，因此不把它称为真机打印闭环完成。