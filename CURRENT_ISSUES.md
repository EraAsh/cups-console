# cups-console 当前问题清单

更新时间：2026-12-30 09:45 CST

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

## 仍存在风险

1. 独立 IPP/IPPS 网络打印机尚未验证，当前真实验证来自 USB 打印机对应的 CUPS IPP 服务。
2. 真实双面与彩色输出未验证，取决于打印机能力。
3. Token 存 localStorage，正式版本需服务端会话。
4. JSON 文件存储，长期需 SQLite。
5. 公开 Git 历史仍含旧版私人部署信息，未重写历史。
- 打印机能力模型已完成本地第一版，但尚未部署到真实 CUPS 验证。
- Brother MFC-7360 的真实能力摘要、A4 真机打印和容器重启后的能力接口恢复尚未验证。
- 能力接口专项 Mock 测试、缓存过期/刷新/并发测试已补齐并通过；当前质量门禁和 race 检查通过。
- NAS 只读检查发现现有集成测试容器没有 CUPS 打印队列，无法进行 Brother 能力读取；本轮未部署、未打印。
- 队列为空根因已确认：宿主机无 Brother USB 设备，容器未传入 USB 设备，CUPS 配置卷缺少 `printers.conf`；恢复队列前需要先接入设备或提供原有配置备份。
- 纸张系统和预览仍未开始。
