# 微信小程序接入：接口设计草案

基线：`b97602b`。本文区分现有接口和拟新增接口；拟新增路径尚未实现，不可用于生产。首版登录使用 CUPS 控制台自己的账号，不使用微信身份换取管理员权限。

## 接入边界

- 现有完整版接口使用 `/api/v1`；计划新增 `/api/v1/miniprogram`，不改变现有 Web、OpenWrt 或 ESP32 的接口和凭据。首版只接完整版。
- 小程序生产环境只向用户确认的 HTTPS 源请求。公网需要有效证书及微信后台配置 request、uploadFile、downloadFile 合法域名。局域网连接仍受微信平台及设备网络能力约束，开发工具能访问不等于发布版可以访问。更换服务器地址时清除原服务器会话，不把令牌发往新地址；不预置私人地址、账号或凭据。
- 令牌放在 Authorization 请求头，不放 URL。证件预览和扫描下载也通过认证请求取得临时文件，不用携带令牌的图片链接。

## 拟新增接口（尚未上线）

| 方法与路径（相对 `/api/v1/miniprogram`） | 用途 |
|---|---|
| `POST /auth/login` | 控制台账号登录，返回访问令牌、刷新令牌和各自有效期 |
| `POST /auth/refresh` | 使用刷新令牌轮换会话，旧令牌不再可用 |
| `POST /auth/logout` | 撤销本次小程序会话 |
| `GET /devices` | 打印机和扫描仪摘要，不返回设备 URI 或序列号 |
| `POST /files`，`POST /print-jobs` | 先上传再提交；提交必须由用户确认 |
| `GET /print-jobs`，`GET /print-jobs/{id}`，`POST /print-jobs/{id}/{action}` | 列表、详情、取消与受限重试 |
| `POST /idcards`，`POST /idcards/{id}/{side}/image` | 新建证件会话，上传正反面；side 仅 front/back |
| `POST /idcards/{id}/layout`，`GET /idcards/{id}/layout-preview`，`POST /idcards/{id}/print` | 根据确认的参数生成预览，用户确认后打印 |
| `POST /scans`，`GET /scans/{id}`，`GET /scans/{id}/page`，`GET /scans/{id}/download` | 扫描、查状态、预览页、下载 |
| `POST /scans/{id}/copy` | 对已经完成并预览的扫描结果明确确认后复印 |
| `GET /presets` | 查询并应用现有预设 |

## 现有完整版路由映射

- 设备：`GET /api/v1/devices`，`GET /api/v1/printers/{name}/capabilities`，`GET /api/v1/scanners`、扫描仪能力接口。
- 通用上传：`POST /api/v1/files`，multipart 字段 `file`；普通打印 `POST /api/v1/print-jobs` 使用上传返回的 `id` 作为 `file_id`，传 `printer`、`copies`、`color`、`duplex` 等参数。打印选项仍由服务端按队列能力校验。
- 身份证：`POST /api/v1/idcards` 返回 `session.id`，上传字段为 `file`；打印请求传 `printer`、`color` 和 `layout`。扫描预览页用 `GET /api/v1/scans/{id}/page?n=1`。
- 管理会话：现有 `POST /api/v1/session` 发 HttpOnly Cookie，不是小程序刷新令牌接口。小程序不得用管理员长效 API Token 代替新会话。

## 错误、限额与重复提交

拟统一 JSON 错误体 `{"code":"RATE_LIMITED","message":"请求过于频繁，请稍后重试"}`；成功状态、路径参数、请求体及文件响应类型待纳入机器可验证的 OpenAPI 文件。

| HTTP | 错误码示例 | 客户端提示 |
|---|---|---|
| 400 | `INVALID_REQUEST` | 请检查参数 |
| 401 | `UNAUTHORIZED` | 登录已失效，请重新登录 |
| 403 | `FORBIDDEN` | 当前会话无权执行此操作 |
| 404 | `NOT_FOUND` | 记录不存在或已过期 |
| 409 | `SUBMISSION_CONFLICT` | 提交结果不确定，请先查询任务 |
| 413 | `FILE_TOO_LARGE` | 文件超过当前接口限制 |
| 429 | `RATE_LIMITED` | 请求过于频繁，按 Retry-After 等待 |
| 503 | `DEVICE_UNAVAILABLE` | 设备暂不可用，请检查连接后再试 |

登录按连接来源与账号限流，上传和有副作用的请求按会话限流；反代来源只能取自受信任的代理链。上传大小应同时受路由、现有格式限制和反代限制约束；服务端必须限制实际读取字节数。任务提交需可核对的请求编号；超时先查已有任务，不自动重发打印、扫描或复印。报告与日志不得包含证件图片、文档正文、口令或令牌。

## 验收范围

接口需使用 Mock 验证凭据轮换、超限、限流、预览与确认流程，不操作真实设备。微信开发者工具编译、手机测试与实际合法域名配置需单独验收，浏览器或 Mock 结果不能替代。本文不是 OpenAPI 验收结果，也不代表代码已部署。
