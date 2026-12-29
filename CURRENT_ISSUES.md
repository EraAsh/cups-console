# cups-console 当前问题清单

更新时间：2026-12-29

## 已完成

- 公开文档脱敏：IP、路径、序列号均已移除
- 631 / 18767 默认只绑 127.0.0.1，实测宿主机监听确认
- 删除无效 `/uploads` 挂载，增加 `/var/spool/cups` 持久化
- 移除 udev、D-Bus、apparmor:unconfined，真实 USB 打印验证仍可用
- entrypoint 监督双进程，测试杀死 cupsd 后容器退出并自动重启
- healthcheck 同时检查控制台与 CUPS
- 重试保留份数、颜色、双面
- CUPS 终态区分 completed / cancelled / aborted / unknown
- 真实 cancel、pause、resume、retry 已在 USB 打印机上验证
- 容器重启后 Token、队列、任务记录保持

## 仍存在风险

1. 真实双面与彩色输出未验证，取决于打印机能力。
2. IPP/IPPS 网络打印机未验证；任务查询仍依赖 `lpstat` 文本。
3. Token 存 localStorage，正式版本需服务端会话。
4. JSON 文件存储，长期需 SQLite。
5. 公开 Git 历史仍含旧版私人部署信息，未重写历史。
