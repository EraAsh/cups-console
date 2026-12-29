# cups-console 当前问题清单

更新时间：2026-12-29
仓库：https://github.com/EraAsh/cups-console
公开文档不记录私人内网地址、部署目录、打印机序列号或真实任务 ID。

## 一、当前结论

基础打印 MVP 已通过安全加固、Mock 任务控制、Docker 一体化部署和通用 USB 打印机真机验证。公开文档已改为通用描述。

## 二、已修复

- 默认监听、Token 鉴权和常量时间比较；
- 文件 ID 路径穿越、MIME 校验、过期清理；
- CUPS 命令超时和错误截断；
- 任务状态持久化和重启恢复；
- 取消、暂停、继续、重试 API；
- 任务参数持久化和重试保留份数、颜色、双面；
- CUPS 终态文本区分 completed、cancelled、aborted；
- 已取消状态不被同步覆盖；
- Compose 631 和 18767 默认只绑 127.0.0.1；
- 删除无效 `/uploads` 挂载；
- 移除未使用的 udev、D-Bus 和 AppArmor 越权映射；
- entrypoint 监督 cupsd 和 cups-console；
- healthcheck 同时检查控制台和 CUPS；
- 持久化 `/data`、`/etc/cups`、`/var/spool/cups` 和驱动目录。

## 三、当前风险

### 1. 任务终态仍依赖 CUPS CLI

当前使用 `lpstat` 文本判断状态。不同 CUPS 版本的输出格式可能不同，已完成任务历史也会受保留策略影响。无法判断时保持 `unknown`，不伪造 `completed`。

### 2. 真实任务控制仍需在 NAS 环境验证

代码和 Mock 已覆盖 cancel、pause、resume、retry，真实打印机操作结果需以 NAS 实测为准。

### 3. 前端 Token 暂存 localStorage

适合本地 MVP，不适合多人共用浏览器。正式版本需服务端会话、过期和 CSRF 防护。

### 4. JSON 文件存储

当前使用 `jobs.json` 和 `files.json`，适合单进程 MVP；长期迁移 SQLite。

### 5. IPP 原生查询尚未接入

当前仍使用 `lpstat` 作为任务状态来源，后续评估 IPP `Get-Job-Attributes`。
