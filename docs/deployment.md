# Docker 部署

本仓库仍保留 `EraAsh/cups-console` URL 与原 Docker Compose 变量，品牌显示为印桥 PrintBridge。复制仓库到受控主机，确认 CUPS 已有队列并准备好 Compose 引用的数据目录后，在项目根目录运行：

```sh
docker compose up -d --build
docker compose ps
curl -fsS http://127.0.0.1:18767/api/v1/health
```

默认 Web/API 18767 与 CUPS 631 只绑定回环。公网部署应由 operator 配置受认证的 HTTPS 反代并配置可信代理头，不要直接公开 CUPS。常用配置为 `CUPS_CONSOLE_ADDR`、`CUPS_CONSOLE_DATA_DIR`、`CUPS_CONSOLE_API_TOKEN`、`CUPS_CONSOLE_ADMIN_USER`、`CUPS_CONSOLE_ADMIN_PASSWORD`，确切读取逻辑以 `cmd/server/main.go` 为准。`.data`、`.etc`、`.spool`、`.drivers` 挂载不可随意换成空目录。更新前备份 Compose、数据和镜像，并隔离 smoke test。
