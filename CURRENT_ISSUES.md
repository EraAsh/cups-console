# cups-console 当前问题清单

小程序尚待微信开发者工具编译、真机 API/上传/下载联调及公众平台 HTTPS 合法域名配置；当前 Mock 和 Chromium 页面预览不能替代微信验收。NAS 部署须另行构建并隔离验证。

ESP32 固件待真机核对供电、串口刷写、WPA2 配网、TLS、掉线恢复、运行峰值内存和 OTA。不要将编译通过视为真机支持。

## OpenWrt 轻量版

OpenWrt 包面向 opkg；LuCI 依赖 luci-compat。尚需目标硬件实装验证，尤其是 CUPS 客户端可用性、SANE PNG、闪存空间和并发内存。

## Office 文档

字体替换和分页可能与原生 Office 不同；请核对 PDF 预览。加密、带宏和异常结构文档可能被拒绝。OCR 对侧转扫描件不可靠，金额日期请核对原件。

## 照片和发票打印

OFD 仅支持单文档基础文字和内嵌 PNG/JPEG，非完整标准渲染器，不验签；路径、模板、复杂变换、签章及批注等版式请先使用原阅读器导出 PDF。字体及定位可能有差异。低对比度原稿请核对裁边。HEIC 需转换；满版依赖设备报告同尺寸无边距介质。手机模拟视口不验证系统相机。

## Vue 控制台

新版仍需验证设备实拍、连续扫描进纸、实际出纸和预览渲染差异；原稿预览不模拟打印机实际边距、缩放或水印。正式切换前核对当前 Compose、数据挂载与回滚镜像。

> 2026-12-30 14:30（e4ee545）普通文档打印完整化：纸张/自定义纸张/类型/纸盒/方向/缩放/页码范围/边距/水印预览/打印与纸张预设、PDF 与图片预览接口、新前端布局。

## 已知限制（本轮遗留）

1. ~~水印只做预览~~ 已改为真正打印：后端在提交 CUPS 前用 `watermark.py`（Pillow + wqy-zenhei 中文字体）把 PDF 每页/图片栅格化、叠字、再输出新 PDF/PNG，原文件不覆盖，临时目录随机命名并在打印后清理；带中文水印、多页 PDF、图片、失败清理都有测试。限制：水印输出为栅格化 PDF（默认 150 dpi），TXT 文件不支持水印（需转 PDF）；PDF 超过 50 页拒绝水印处理。
2. 预览依赖容器内的 poppler（pdfinfo/pdftoppm），PDF 预览 8 秒超时、最多 200 页、缩略图最大 1000px；纯文本/图片用原始文件。
3. 自定义纸张按设备返回纸张尺寸的最小/最大范围 ±5% 校验，不是 PPD 的精确进纸约束。
4. 纸张预设/打印预设存 JSON 文件（presets.json / paper-presets.json），无多用户隔离。

更新时间：2026-12-30 11:55 CST

## 已解决：新版正式容器启动失败

根因（两个叠加）：

1. `docker-compose.yml` 挂的是本仓库的 `./.data`、`./.etc`、`./.drivers`，这些都是空目录；真实 CUPS 配置、队列、PPD、驱动仍在原 `cups-web` 部署目录里，新容器看到的是空 `printers.conf` 和空队列；
2. compose 缺少原部署的 `apparmor:unconfined`、`/run/udev`、`/run/dbus/system_bus_socket`。之前隔离测试显式加了这些参数才成功，所以出现“隔离能起、线上起不来”。

修复：compose 改为复用 `../cups-web/.data`、`../cups-web/.etc`、`../cups-web/.drivers`，补齐 udev/D-Bus 挂载和 `apparmor:unconfined`。修复后新版正式容器一次起成功，队列与 Token 均保留。

真机只读验证（2026-12-30 11:50 CST，未打印）：

- 未授权 401；不存在打印机 404；路径穿越 400
- `source=ipp`，未回退 `lpoptions`
- 彩色 false、双面 false（duplex_modes 仅 one-sided）、`max_copies=9999`
- 纸张 A4/A5/A6/B5/B6/Letter/Legal/信封，默认 A4；纸盒 Auto/Tray1/Tray2/Tray3/MPTray/Manual；分辨率 600/1200 dpi；`accepting_jobs=true`、`queued_job_count=0`；marker 字段为空
- `?refresh=1` 返回 200
- 后端拒绝：`color=color` → 400「color 参数不受打印机支持：仅允许黑白打印」；`duplex=long-edge` → 400「duplex 参数不受打印机支持」；拷贝超限 → 400；拒绝后任务总数不变
- 容器重启后重新请求 capabilities 仍为 `source=ipp`
- 631 / 18767 仍只绑 127.0.0.1

## 已完成

- 公开文档脱敏：IP、路径、序列号均已移除
- 631 / 18767 默认只绑 127.0.0.1，实测宿主机监听确认
- 删除无效 `/uploads` 挂载，增加 `/var/spool/cups` 持久化
- 移除 udev、D-Bus、apparmor:unconfined，真实 USB 打印验证仍可用
- entrypoint 监督双进程，测试杀死 cupsd 后容器退出并自动重启
- healthcheck 同时检查控制台与 CUPS
- 重试保留份数、颜色、双面
- CUPS 终态区分 completed / cancelled / aborted / unknown
- IPP `Get-Job-Attributes` 已在真实 CUPS 队列验证成功，任务记录显示 `status_source=ipp`
- 真实 CUPS 外部 hold/cancel 显示 cancelled，外部 hold/release 和容器重启状态同步正常
- 独立 IPP/IPPS 网络打印机尚未提供，未验证
- 真实 cancel、pause、resume、retry 已在 USB 打印机上验证
- 容器重启后 Token、队列、任务记录保持

## 浏览器实测发现并修复（2026-12-30 14:05 CST）

- 刷新按钮原来只重载设备与 health，不会刷新能力，而且会清空已选打印机 → 已修：刷新时保留选中打印机并调用 capabilities?refresh=1
- `/api/v1/devices` 返回的 `device_uri` 带 `?serial=` 参数，序列号泄露 → 已修：devices 输出同样走 `sanitizeDeviceURI`，并加单测

## 权限复核（2026-12-30 13:40 CST 实测）

逐项从 compose 去掉并在正式环境重建验证（每步：容器 running、restarts=0、`lpstat -r` 正常、队列 `MFC-7360` idle、`/dev/bus/usb/001/002` 可见、health ok、capabilities `source=ipp`）：

1. 去掉 `apparmor:unconfined` → 全部通过
2. 再去掉 `/run/udev:/run/udev:ro` → 全部通过
3. 再去掉 `/run/dbus/system_bus_socket` → 全部通过

结论：本项目镜像（Debian slim + 自编译 cupsd + brlaser）在当前 NAS 上不需要这三项宽松权限，compose 已全部移除。风险提示：移除后本轮只做了只读验证，没有再做真机打印；若后续出现 USB 访问异常导致真实打印失败，优先恢复 `apparmor:unconfined` 与 `/run/udev`，最后才考虑 D-Bus socket。

## 仍存在风险

0. ~~份数上限不一致~~ 已修复：产品上限固定 99，能力接口同时返回 `device_max_copies`（设备原始值，如 9999）和 `effective_max_copies`（两者较小值，如 99），旧字段 `max_copies` 等于 effective；后端校验和前端份数上限都用 effective。

1. 独立 IPP/IPPS 网络打印机尚未验证，当前真实验证来自 USB 打印机对应的 CUPS IPP 服务。
1.1 真机打印已验证：单张 A4 中文水印测试页（job MFC-7360-8，completed，ipp）。移除 apparmor/udev/dbus 之后的首张真机打印即为该任务，结果正常。
2. 真实双面与彩色输出未验证，取决于打印机能力。
3. Token 存 localStorage，正式版本需服务端会话。
4. JSON 文件存储，长期需 SQLite。
5. 公开 Git 历史仍含旧版私人部署信息，未重写历史。
- 打印机能力模型、纸张系统、预览与水印均已在 NAS 真机只读验证；未做真机打印（打印页数 0）。