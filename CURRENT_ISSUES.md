# cups-console 当前问题清单

更新时间：2026-12-29 17:18
仓库：https://github.com/EraAsh/cups-console
本地最新已提交版本：`16ef834 feat: close CUPS job lifecycle loop`

## 一、当前结论

基础打印 MVP 的代码、Mock 测试、任务状态同步、任务控制、重启恢复、鉴权和安全加固已经完成。

当前已经把 Docker 部署改成一体化模式：同一个容器内运行 CUPS 和 cups-console。服务器隔离容器和 NAS 上的 Brother MFC-7360 已完成真实打印验证。

## 二、当前已确认的问题

### 1. 开发环境没有 CUPS

当前 Hermes 容器和服务器宿主机都没有可直接使用的 CUPS CLI：

- 没有 `lpstat`
- 没有 `lp`
- 没有 CUPS 631 监听
- 没有真实打印机

影响：

- 无法在当前开发环境验证真实打印队列
- 无法验证真实 USB/IP/IPP 打印
- 无法验证真实任务状态变化
- 无法验证真实取消、暂停和继续

已经通过 Mock 覆盖这些逻辑，但 Mock 结果不能当真机结果。

### 2. 宿主机 Docker 可以用，隔离一体化容器已验证

服务器宿主机信息：

- Docker daemon：正常
- Docker：29.4.3
- 端口 `18767`：空闲
- 服务器 SSH：通过 Docker 网关访问

之前的问题是：

- 项目初始 Compose 依赖宿主机 `/var/run/cups/cups.sock`
- 宿主机没有 CUPS
- 远程构建测试命令的 SSH 输出通道超时
- 之前没有拿到镜像构建、容器启动和 readyz 的完整结果

本次隔离验证已完成：

- 镜像构建成功
- 容器启动成功
- health HTTP 200
- readyz HTTP 200，状态 `no_printers`
- devices HTTP 200，空列表
- cups-console 子进程使用 `cupsconsole` 非 root 用户
- NAS Brother MFC-7360 已真实打印成功
- 测试任务从 queued 变为 completed

### 3. 原来的 Docker 方案依赖宿主机 CUPS

旧方案：

- 容器运行 cups-console
- 通过 volume 挂载宿主机 CUPS socket
- 宿主机必须先安装并运行 CUPS

这个方案不适合当前服务器，因为宿主机没有 CUPS，直接挂载 socket 会失败。

## 三、当前已经改动的方向

现在改成单容器一体化：

- 同一个镜像内安装 CUPS、cups-client 和 cups-console
- entrypoint 先启动 `cupsd`
- 再以非 root 用户启动 cups-console
- CUPS 配置使用 Docker named volume
- CUPS spool 使用 Docker named volume
- 控制台数据使用 Docker named volume
- 不再依赖宿主机 CUPS socket
- Compose 端口仍默认绑定 `127.0.0.1:18767:18767`

当前本地未提交改动：

```text
M DEVELOPMENT_STATUS.md
M Dockerfile
M README.md
M docker-compose.yml
?? docker-entrypoint.sh
```

## 四、当前还存在的风险

### 1. 一体化容器已通过基础启动和 USB 打印测试

已经在服务器上创建隔离测试流程：

- 独立镜像：`cups-console:integrated-test`
- 独立容器：`cups-console-integrated-test`
- 独立卷：
  - `cups-console-integrated-data`
  - `cups-console-integrated-cups`
  - `cups-console-integrated-spool`
- 独立测试端口：`127.0.0.1:18768`

已验证：

- Dockerfile 构建成功
- cupsd 能在容器内启动
- cups-console 以非 root 用户启动
- `/api/v1/health` 返回 200
- `/api/v1/readyz` 返回 `no_printers`
- `/api/v1/devices` 能连接容器内 CUPS
- NAS USB 打印机 MFC-7360 已发现
- `rastertobrlaser` 驱动已安装
- TXT 测试任务已提交并完成

仍待验证：

- `/data` 和 CUPS volume 重启后的持久化
- 真实 IPP 打印机接入
- 真实取消、暂停、继续操作

### 2. 非 root 用户与 CUPS 的权限边界还需要实测

当前设计：

- `cupsd` 由 entrypoint 以 root 启动
- cups-console 使用 `cupsconsole` 用户运行
- `cupsconsole` 加入 `lp` 组

仍需确认：

- `lpstat` 是否能被非 root 用户调用
- `lp` 是否能被非 root 用户调用
- CUPS socket 权限是否符合预期
- CUPS 队列和 spool 的权限是否正确

### 3. CUPS 默认没有打印机

即使一体化容器启动成功，容器内也不会自动出现真实打印机。

要验证真实打印，仍需要：

- USB 设备映射
- 或手动添加 IPP/IPPS 打印机
- 或手动添加 LPD/9100 打印机
- 再验证设备发现和任务控制

### 4. 当前 CUPS 任务查询仍使用 CLI

当前使用：

```text
lpstat -W not-completed -o <printer>
lpstat -W completed -o <printer>
```

还没有实现 IPP 原生 `Get-Job-Attributes`。

潜在问题：

- 不同 CUPS 版本的输出格式可能不同
- 已完成任务的历史保留时间受 CUPS 配置影响
- 任务从队列消失后仍可能只能判断为 unknown
- 某些打印机驱动的状态文本不够稳定

当前代码对查不到任务采取保守策略，标记 `unknown`，不会伪造 `completed`。

### 5. 前端 Token 暂存 localStorage

当前前端把 API Token 放在浏览器 localStorage，便于 MVP 使用。

风险：

- 同一浏览器其他脚本可能读取
- 多人共用浏览器时可能泄露
- 还没有登录、会话过期、CSRF 防护和用户角色

正式登录阶段需要改成服务端会话机制。

### 6. JSON 文件存储还没有迁移 SQLite

当前任务和文件索引使用：

```text
jobs.json
files.json
```

当前适合单进程 MVP，但还存在：

- 查询能力有限
- 任务历史无限增长
- 多进程并发能力弱
- 数据关系不够完整
- 没有数据库迁移机制

任务状态同步已经使用互斥锁避免当前进程内并发写冲突，但长期版本仍应迁移 SQLite。

## 五、已解决的问题

以下问题已修复并通过本地测试：

- 文件 ID 路径穿越
- `filepath.Glob` 用户输入风险
- 时间戳 ID 可预测
- 默认监听所有网卡
- 写接口无鉴权
- Token 普通字符串比较
- 上传只检查扩展名
- 上传请求体没有硬限制
- CUPS 命令无超时
- HTTP 服务无超时
- HTTP 服务无优雅退出
- `lp` 返回值没有解析真实 Job ID
- 任务状态没有持久化更新时间
- 任务没有状态同步循环
- 没有取消、暂停、继续、重试接口
- 已完成任务可以被错误重试
- CUPS 任务消失后直接当成完成
- 前端没有任务控制按钮
- 前端没有自动刷新任务状态
- Compose 默认暴露到所有网卡
- Dockerfile 以 root 运行应用
- README 受保护 API 示例缺少 Token

## 六、本地质量门禁结果

已单独执行并通过：

```text
gofmt：通过
go vet ./...：通过
go test ./... -count=1：通过
ok cups-console/cmd/server
go build -trimpath -o bin/cups-console ./cmd/server：通过
node --check cmd/server/static/task-controls.js：通过
```

当前共有 19 个 Go 测试。

## 七、当前未完成的验证

- 一体化 Docker 镜像构建
- 一体化容器启动
- 容器内 cupsd 启动
- 容器内非 root cups-console 启动
- 容器内 readyz
- 容器内 CUPS 设备查询
- Docker 卷重启恢复
- 真实 USB 打印机
- 真实 IPP/IPPS 打印机
- 真实 PDF 打印
- 真实图片打印
- 真实彩色/黑白打印
- 真实双面打印
- 真实取消、暂停、继续
- 真实任务状态变化

## 八、当前处理顺序

1. 等待服务器一体化构建测试结果；
2. 修复 Dockerfile、entrypoint 或权限问题；
3. 重新构建并验证 health、readyz、devices；
4. 通过后提交 Docker 一体化改动；
5. 在接入真实 CUPS/打印机后做最终任务闭环验证；
6. 再考虑 SQLite、IPP 原生查询、正式登录和 Vue 前端。

## 九、结论

当前真正剩下的主要问题是部署验证和真机验证，不是基础任务状态代码没有测试。

代码与 Mock 闭环已经通过；一体化 Docker/CUPS 方案已经改好但仍等待服务器真实构建结果；真实打印机功能尚未验证，不能提前声称已经完成。