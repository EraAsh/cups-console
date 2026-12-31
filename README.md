# CUPS 打印控制台 MVP

微信小程序源码位于 `miniprogram/`，接口见 [`docs/miniprogram.md`](docs/miniprogram.md)；完整 OpenAPI 规范在 [`docs/openapi.json`](docs/openapi.json)。需在微信开发者工具中填写自己的 AppID，并为公网配置 HTTPS 合法域名。

ESP32 实验性打印代理见 [刷机、配网与接口说明](docs/esp32.md)。

## OpenWrt 轻量版

[OpenWrt 轻量版](docs/openwrt.md)：四架构静态 Go 程序、内嵌页面、procd、UCI 和 LuCI。完整版 Docker 保留 Office、OCR 和图像处理，不要把 NAS 镜像装到路由器。

## Office 文档

普通打印可选择 DOC、DOCX、XLS、XLSX、PPT、PPTX，先生成 PDF 预览再打印。Excel 可填写 A1:F30 仅打印首表指定范围，留空沿用原设置；支持横纵方向、适应一页。

## 照片和发票打印

打开 `/photo` 选择相册或拍照，选择纸张和每页格数。单张照片会重复填格，多张照片按选择顺序放置。JPG、PNG、WebP 每张最多 12 MB，每次最多 9 张、总计 36 MB，HEIC 请先转格式。尺寸指整张纸，不是单格。

打开 `/invoice` 添加 PDF、简单图文 OFD 或图片。最多 10 个文件、合计 10 页和 25 MB。自动裁白边后按 A4 单张、双张或 A5 排列。两种上传还受站点限制。OCR 默认关闭。预览后核对方向、金额、印章和页数，再单击确认打印。仅用于打印副本，不作电子票据验真。

## Vue 控制台

新版 Vue 控制台默认入口为 `/`；旧版回退入口为 `/legacy`、`/legacy/scan`、`/legacy/idcard`。新版使用 HttpOnly Cookie 会话；默认设备设置仅保存在当前浏览器。

本地 CUPS 打印控制台，支持 PDF/图片/TXT 上传、打印参数、任务状态和任务控制。

## 安全默认值

- 控制台默认监听 `127.0.0.1:18767`
- Compose 默认只绑定 `127.0.0.1:18767` 和 `127.0.0.1:631`
- 局域网访问必须显式修改绑定并继续使用 API Token，禁止暴露公网
- 前端 Token 暂存 `localStorage`，多人共用浏览器存在风险

## 已实现

- Go 单体服务，前端静态资源嵌入
- CUPS 队列发现和真实 `lp` 提交
- PDF、PNG、JPG、WEBP、BMP、TIFF、TXT 上传
- 份数、颜色、双面参数
- CUPS Job ID 解析、后台同步和重启恢复
- IPP `Get-Job-Attributes` 原生任务状态查询，失败回退 `lpstat` 并记录来源
- IPP `Get-Printer-Attributes` 打印机能力接口，失败回退 `lpoptions` 并记录来源
- 能力缓存默认 30 秒，支持 `?refresh=1` 手动刷新
- 创建任务按能力拒绝不支持的颜色、双面方式和份数
- 前端按能力限制颜色、双面和份数，并显示状态与能力来源
- 能力解析和参数限制有 Mock 测试覆盖；独立 IPP/IPPS 网络打印机需要单独设备验证
- 真机能力验证前必须确认 CUPS 队列和 USB 设备存在；空队列环境只证明 CUPS 服务运行，不能作为打印机能力验证
- cancel、pause、resume、retry API
- 重试保留份数、颜色、双面
- 文件 ID 随机化、MIME 校验和过期清理
- Docker 一体化容器，entrypoint 监督 cupsd 和 cups-console
- healthcheck 同时检查控制台和 CUPS
- 持久化 data、CUPS 配置、spool 和驱动目录

## 尚未实现

Office、SQLite、多用户角色、OpenWrt、ESP32、小程序。

## 运行

```bash
make run
# http://127.0.0.1:18767
```

显式局域网访问示例：

```bash
CUPS_CONSOLE_ADDR=0.0.0.0:18767 make run
```

## API

```bash
TOKEN=$(cat ./data/api-token)
curl http://127.0.0.1:18767/api/v1/health
curl -H "Authorization: Bearer $TOKEN" http://127.0.0.1:18767/api/v1/readyz
curl -H "Authorization: Bearer $TOKEN" http://127.0.0.1:18767/api/v1/devices
curl -H "Authorization: Bearer $TOKEN" http://127.0.0.1:18767/api/v1/printers/<printer-name>/capabilities
curl -H "Authorization: Bearer $TOKEN" "http://127.0.0.1:18767/api/v1/printers/<printer-name>/capabilities?refresh=1"
curl -H "Authorization: Bearer $TOKEN" -F file=@example.pdf http://127.0.0.1:18767/api/v1/files
curl -X POST -H "Authorization: Bearer $TOKEN" http://127.0.0.1:18767/api/v1/print-jobs/<job-id>/cancel
```

## Docker

```bash
docker compose up -d --build
docker compose ps
curl http://127.0.0.1:18767/api/v1/health
```

卷用途：`.data` 存 Token/任务/上传；`.etc` 存 CUPS 配置和队列；`.spool` 存 CUPS spool；`.drivers` 存驱动数据。USB 映射用于本地打印机，生产环境尽量只映射实际设备。

注意：compose 默认指向 `../cups-web/.data`、`../cups-web/.etc`、`../cups-web/.drivers`，即复用原 CUPS 部署的配置与驱动目录。若这些目录不存在或为空，容器会看到空 `printers.conf` 和空队列，启动时直接报 `cupsd exited before readiness`。2026-12-30 真机逐项复核：`apparmor:unconfined`、`/run/udev`、`/run/dbus/system_bus_socket` 三项在本镜像上均可去掉（去掉后容器启动、队列、USB 节点、capabilities 仍正常），默认 compose 已不包含它们；若换主机或换基础镜像后 USB 异常，再按此顺序逐步加回排查。

## 普通文档打印（纸张 / 水印 / 预览）

- 纸张、纸张类型、纸盒、方向、缩放、页码范围、边距、水印全部按 capabilities 校验，并真实传给 `lp`（media / media-type / InputSlot / orientation-requested / scaling / fit-to-page / page-ranges / page-set / page-left…）。
- 自定义纸张支持 mm/inch，50–1200 mm 限制，并按设备纸张范围校验；纸张预设与打印预设通过 `/api/v1/paper-presets`、`/api/v1/presets` 持久化。
- 预览：`GET /api/v1/files/{id}/preview/info` 返回 PDF 页数/页面尺寸（mm）或图片像素尺寸；`GET /api/v1/files/{id}/preview?page=N` 返回 PNG 缩略图，依赖容器内 poppler（pdfinfo/pdftoppm），8 秒超时、最多 200 页。
- 水印：提交前由 `watermark.py`（Python + Pillow + `fonts-wqy-zenhei` 中文字体）把 PDF 每页/图片栅格化、叠加文字、输出到随机临时目录的新文件，再交给 CUPS；原上传文件不覆盖，打印结束后删除临时目录。支持中文；TXT 不支持水印；PDF 超过 50 页拒绝水印处理；栅格化输出默认 150 dpi。