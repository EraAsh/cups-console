# ESP32 打印代理：刷机、配网与接口

这是测试固件，不运行 CUPS，也不直接向 IPP 打印机提交任务。ESP32 和 ESP32-S3 已通过 ESP-IDF 5.4.3 构建，尚未实板验证。需要至少 4 MiB Flash。默认不启用 OTA，也不允许明文 HTTP 上游；请使用设备信任的 HTTPS 证书和完整主机名。OpenWrt 需要含代理接口的新构建，不能使用旧 IPK。

## 刷写与配置

1. 备份板上原固件和配置，核对芯片型号。解开测试包，进入对应的 `esp32` 或 `esp32s3` 目录，核对包内 `SHA256SUMS`。不要跨芯片刷写或在未备份时擦除全片。用 esptool 4.x 执行 `python -m esptool --chip esp32 --port PORT write_flash @flash_args`，S3 的 `--chip` 改为 `esp32s3`，`PORT` 替换为串口。
2. 用管理员凭据调用下表的注册接口，提交 `{"name":"我的打印代理"}`，安全保存一次性返回的设备令牌。不要把它放进群聊或日志。
3. 打开 115200 baud 串口，按提示接入 `CUPS-Setup-*` WPA2 热点并打开 `http://192.168.4.1/`。填 2.4 GHz Wi-Fi、控制台 HTTPS 源地址（不带 API 路径）、设备令牌和独立本地中继密钥。保存后重启，配置保存在 NVS。
4. 在控制台总览确认心跳。mDNS `_cups-console._tcp` 只提示候选地址，需要网络中已有相应广播；不会自动切换上游或发送令牌。不要将配网或本地 `/relay/` 服务开放到公网。

## 接口

所有服务端路径前缀为 `/api/v1/esp32`。

| 请求 | 凭据 | 行为 |
|---|---|---|
| `POST /devices` | 管理员 | JSON 注册，返回 `device` 和仅显示一次的 `token` |
| `GET /devices` | 管理员 | 列出设备和在线状态，不返回凭据 |
| `DELETE /devices?id=…` | 管理员 | 撤销设备令牌 |
| `POST /heartbeat` | 设备 Bearer | JSON `firmware_version`；约 30 秒一次，超过 90 秒未收到则离线 |
| `GET /printers` | 设备 Bearer | 查询队列名称和状态 |
| `POST /jobs?printer=…&format=…` | 设备 Bearer | `X-Request-ID` 为 32 位小写十六进制；固定 `Content-Length`、原始文件体，支持 PDF/PNG/JPG/TXT，最多 8 MiB |
| `GET /jobs/{id}` | 设备 Bearer | 只查该设备自己的任务及状态 |

本地中继使用独立 Bearer 密钥：`GET /relay/status`、`GET /relay/printers`、`POST /relay/jobs?printer=…&format=…` 和 `GET /relay/jobs/{id}`。文件用 4 KiB 缓冲转发，不整份放入内存。服务端对相同设备及请求编号返回已有任务；设备每次新的本地 POST 会生成新编号，断线或响应丢失后请先核对服务端任务记录，勿重新上传。提交成功不代表出纸。尚未验证实体刷写、重连、OTA 和真机转发。
