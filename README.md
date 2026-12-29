# CUPS 打印控制台 MVP

一个面向家庭和小型办公室的本地打印控制台。当前第一阶段只接入真实 CUPS 队列，支持 PDF、图片和 TXT 上传、基础打印参数、任务记录和响应式 Web 页面。

## 当前状态

默认只监听 `127.0.0.1:18767`。如果要从局域网访问，必须显式设置 `CUPS_CONSOLE_ADDR=0.0.0.0:18767`，并使用 `data/api-token` 中的 Token；不要直接暴露到公网。

受保护的 API 使用 `Authorization: Bearer <token>` 或 `X-API-Token: <token>`。Token 默认保存在 `data/api-token`，前端暂时保存在浏览器 `localStorage`，多人共用浏览器时存在泄露风险，正式登录阶段会改为会话机制。

已实现：

- Go 单体服务，前端静态资源嵌入二进制
- `lpstat` 查询 CUPS 打印机队列
- `lp` 提交真实打印任务
- PDF、PNG、JPG、WEBP、BMP、TIFF、TXT 上传
- 彩色/黑白、份数、双面长边/短边
- 本地任务记录和基础错误提示
- 文件 ID 使用 128 位随机值并通过文件索引解析，禁止路径拼接
- 默认本机监听，写接口需要 API Token
- 上传文件校验 MIME、大小、权限，并自动过期清理
- CUPS 命令有超时和错误输出截断
- CUPS 不可用时明确显示错误，不生成模拟设备

未实现：扫描、Office 转换、照片/证件/发票排版、SQLite、多用户角色、OpenWrt、ESP32。这些功能按后续阶段接入。

## 运行

要求：Go 1.24+。真实打印需要系统安装 CUPS，并使 `lpstat`、`lp` 在 PATH 中可用。

```bash
make run
# 浏览器打开 http://127.0.0.1:18767
```

可配置：

```bash
CUPS_CONSOLE_ADDR=:18767 CUPS_CONSOLE_DATA_DIR=./data make run
```

## API

```bash
curl http://127.0.0.1:18767/api/v1/health
TOKEN=$(cat ./data/api-token)
curl -H "Authorization: Bearer $TOKEN" http://127.0.0.1:18767/api/v1/readyz
curl -H "Authorization: Bearer $TOKEN" http://127.0.0.1:18767/api/v1/devices
curl -H "Authorization: Bearer $TOKEN" -F file=@example.pdf http://127.0.0.1:18767/api/v1/files
curl -H "Authorization: Bearer $TOKEN" http://127.0.0.1:18767/api/v1/print-jobs
```

提交打印任务时使用上传返回的 `id`：

```json
{
  "file_id": "上传返回的 id",
  "printer": "CUPS 队列名",
  "copies": 1,
  "color": "monochrome",
  "duplex": "long-edge"
}
```

任务控制接口：

```bash
curl -H "Authorization: Bearer $TOKEN" http://127.0.0.1:18767/api/v1/print-jobs/<job-id>
curl -X POST -H "Authorization: Bearer $TOKEN" http://127.0.0.1:18767/api/v1/print-jobs/<job-id>/cancel
curl -X POST -H "Authorization: Bearer $TOKEN" http://127.0.0.1:18767/api/v1/print-jobs/<job-id>/pause
curl -X POST -H "Authorization: Bearer $TOKEN" http://127.0.0.1:18767/api/v1/print-jobs/<job-id>/resume
curl -X POST -H "Authorization: Bearer $TOKEN" http://127.0.0.1:18767/api/v1/print-jobs/<job-id>/retry
```

## 目录

- `cmd/server`：HTTP 服务、CUPS 适配和内嵌前端
- `data`：运行时上传文件和任务记录，不提交 Git
- `docs`：架构、状态机、API 和分阶段设计

## 限制

Docker Compose 使用单容器一体化模式：同一容器内运行 CUPS 和 cups-console，CUPS 配置、队列、spool 和控制台数据使用 named volume 持久化，不依赖宿主机 CUPS socket。容器内 cups-console 使用非 root 用户运行，CUPS daemon 由 entrypoint 以 root 启动。

当前开发环境尚未完成 Docker daemon 上的最终构建和真实打印机验证。接入真实 CUPS 后再验证发现、参数映射、任务状态和控制操作。
