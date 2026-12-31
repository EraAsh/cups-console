# OpenWrt 轻量版安装与维护

目标：使用 opkg 的 OpenWrt 固件（例如 23.05、24.10），需要 LuCI 的 Lua 兼容层 luci-compat、curl。不是 apk 格式。先执行 `opkg print-architecture`、`df -h` 核对架构与剩余空间。禁止强制忽略架构或依赖。

| Go 目标 | 本次 IPK 架构 | 说明 |
|---|---|---|
| amd64 | x86_64 | 64 位 x86 |
| arm64 | aarch64_generic | 通用 ARM64 |
| armv7 | arm_cortex-a7 | GOARM=7，需兼容硬件 |
| mipsle | mipsel_24kc | 小端、软浮点 |

## 轻量界面 1.0.0-3

仅更新嵌入式控制台，不替换 NAS 完整版或 LuCI。桌面左侧是普通打印与预设，右侧是扫描、任务和证件排版；窄屏自动转为单列。顶部导航可直接定位功能。主题按钮在跟随系统、浅色和深色间切换，浏览器允许时记住偏好。文件选择支持更换和清除；证件排版需两张已裁好图片，生成后核对居中预览，原尺寸为每面 85.6 × 54 毫米。打印提交提示表示服务已接单，不代表已经出纸，请刷新任务记录确认。

## 安装

1. 安装 `curl` 和 `luci-compat`，确认固件有可用 CUPS 客户端 `lp`、`lpstat`、`cancel`，以及合适的 CUPS 队列和过滤器。轻量包不自带 CUPS 守护进程、驱动或扫描后端。先以 `lpstat -p -d` 检查；若固件缺失这些命令，不能直接打印。单独考虑依赖、上传空间和临时文件空间。
2. 只上传匹配的一个包，执行 `opkg install /tmp/实际文件名.ipk`。执行 `/etc/init.d/cupsconsole enable`、`/etc/init.d/cupsconsole restart`。LuCI 菜单在「服务 → CUPS 轻量版」，必要时退出重登。手工 IPK 不替换路由器首页。
3. 初始仅监听 `127.0.0.1:18767`。可通过 SSH 端口转发到本机浏览器，或在 LuCI 设置中改成路由器可信 LAN IP。不要开放到 WAN；跨不可信网络须配 TLS。访问轻量服务根路径，用数据目录首次生成的 `api-token` 登录。密钥只在本地读取，不要发送给其他人。LuCI 状态页使用本机查询助手，不会将密钥拼入 URL。
4. UCI 文件 `/etc/config/cups-console`，节 `main`：`enabled`、`listen`、`port`、`data_dir`、`token`、`enable_scan`。密钥留空自动生成；自填用至少 16 个字母、数字或 `._~-`。配置应为 0600，持久目录限管理员访问。默认数据目录 `/etc/cups-console`，小闪存设备建议先改到持久挂载的专用目录。修改路径前停服务，备份并迁移整个目录，确认挂载后再启动。
5. 可选扫描：安装与硬件匹配的 SANE 后端及支持 PNG 的 `scanimage`，先用 `scanimage -L` 核对，再启用 `enable_scan`。仅默认来源单页 150 dpi，下载 PNG，最大 12 MiB。扫描仪是否可用取决于后端和权限。

## 功能与限制

普通文件最多 8 MiB，打印依赖队列过滤器，轻量界面默认纸张、黑白单面，支持份数、任务记录与控制、预设。身份证使用已裁好的正反面在浏览器本地拼成 A4，系统打印时选实际大小并关闭页眉页脚，不上传原图。无 OpenCV 自动校正、Office 转换、OCR、专用发票或照片排版。Go 内存软目标 40 MiB，不是硬上限；CUPS、扫描驱动、浏览器、并发和长任务历史须另评估。

## 升级和卸载

升级前确认队列空闲，停止服务，备份 UCI 文件及整个持久目录。`opkg install /tmp/新版包.ipk` 后检查 `.opkg` 配置差异，启动并核对历史。安装包声明配置文件保留，不分发空密钥、任务或预设文件。固件升级前另行备份，外置数据须核对挂载。回滚用旧 IPK 和原备份。卸载时先 `stop`、`disable`，再 `opkg remove cups-console-lite`；默认不主动清空持久数据。确认不再需要后手工清理专用目录和残留配置，不要删除其他 CUPS 服务或共享队列。

## 构建与测试

仓库根目录使用 Go 1.24+、GNU tar、Python 3.12+，执行 `sh openwrt/gen.sh`；产物在 `dist/openwrt`，脚本验证 ELF 类型、字节序和包内数据。SDK 方式先执行上述脚本，然后连同生成的 files 目录复制 openwrt 目录到 SDK 的 `package/cups-console-lite`，按目标选择包并运行 `make package/cups-console-lite/compile V=s`；仅选择与二进制兼容的目标。测试：`go test -tags lite ./cmd/server -run TestLite`、`python3 openwrt/test.py`（Linux x86_64）、`lua openwrt/test-luci.lua`。模拟升级和 Lua 契约测试不等于在真实路由器运行 opkg 或 LuCI。
