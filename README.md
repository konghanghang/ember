# Ember

Ember 是一个面向 Emby 的用户管理系统，采用 Monorepo 管理 API、Web 和 Telegram Bot，覆盖注册登录、账号生命周期、兑换码、支付、求片订阅、播放排行与 Bot 通知等完整链路。

[![Test](https://github.com/konghanghang/ember/actions/workflows/test.yml/badge.svg)](https://github.com/konghanghang/ember/actions/workflows/test.yml)
[![License](https://img.shields.io/badge/license-Apache%202.0-blue.svg)](LICENSE)
[![Go](https://img.shields.io/badge/go-1.26-blue.svg)](https://go.dev/)
[![Vue](https://img.shields.io/badge/vue-3.x-green.svg)](https://vuejs.org/)
[![Python](https://img.shields.io/badge/python-3.11-blue.svg)](https://python.org/)

测试覆盖率请查看 GitHub Actions 中的 [Test workflow](https://github.com/konghanghang/ember/actions/workflows/test.yml) 运行结果。

## 系统架构概览

```mermaid
flowchart LR
    subgraph Users["使用者"]
        Browser["浏览器<br/>用户 / 管理员"]
        Player["Emby 客户端<br/>Infuse / Emby Web 等"]
        TgUser["Telegram 用户 / 管理员"]
    end

    subgraph Ember["Ember"]
        Web["ember-web<br/>Vue 静态站 + Nginx"]
        API["ember-api<br/>Go API + cron"]
        Gateway["ember-gateway<br/>播放网关（可选）"]
        Bot["ember-bot<br/>Python Bot + FastAPI（可选）"]
        PG[("PostgreSQL")]
        Redis[("Redis<br/>仅 Gateway")]
    end

    subgraph External["外部系统"]
        Emby["Emby Server<br/>+ Playback Reporting"]
        TMDB["TMDB"]
        MP["MoviePilot"]
        Stripe["Stripe"]
        SMTP["SMTP"]
        TgAPI["Telegram Bot API"]
        P115["115 网盘 / CDN"]
    end

    Browser --> Web
    Web -- "/api/*" --> API
    Web -- "/telegram/webhook" --> Bot
    Player --> Gateway
    TgUser --> TgAPI --> Bot

    API --> PG
    Gateway --> PG
    Gateway --> Redis
    Bot -- "Internal API<br/>X-Internal-Secret" --> API
    API -- "火忘通知<br/>X-Internal-Secret" --> Bot

    API --> Emby
    API --> TMDB
    API --> MP
    API --> Stripe
    API --> SMTP
    Gateway --> Emby
    Gateway --> P115
    Bot --> TgAPI

    Stripe -- "Webhook" --> API
    Emby -- "Webhook" --> API
    Player -. "302 后直连" .-> P115
```

注册、权益、支付、求片、播放网关、Bot 与定时任务等主要流程图见[系统流程总览](./docs/reference/system-flow-overview.md)；模块职责与运行细节以[系统架构文档](./docs/system-architecture.md)为准。

## 适用对象

这个仓库主要适合以下几类场景作为统一入口：

- API、Web、Bot 的日常开发与联调
- Emby、TMDB、MoviePilot、Stripe、Telegram 集成排查
- Docker Compose 部署、环境变量配置与发布前验证
- 业务流程、账号状态流转和系统边界梳理

## 核心能力

- 用户注册与登录：支持开放注册或兑换码注册，支持邮箱验证码
- Emby 账号生命周期管理：试用、续期、过期封禁、管理员手动启停
- 分组权益：按分组独立计时，按权益等级选出生效组；到期自动回退到其他有效组，支持分组观看保号
- 兑换码系统：同时用于注册门控与续期
- 付费方案与 Stripe 一次性支付
- 求片订阅：TMDB 搜索、管理员审批、MoviePilot 自动下载，Emby 入库后自动收口
- 缺集工单与追剧日历：扫描连载剧缺集并补全，按周展示更新
- 媒体库管理：按分组下发 Emby 媒体库与 Policy 模板，用户可调整个人媒体库显示偏好
- 播放网关（可选）：代理 Emby 客户端请求，支持 115 直连播放与本地媒体源，不满足条件时回退 Emby
- 播放排行榜与用户画像能力
- Telegram Bot：通知、审批、账号绑定、续期与查询

## 快速开始

### 开发模式

1. 阅读 [参考文档入口](./docs/reference/README.md)，按最短阅读路径建立项目认知。
2. 按改动范围进入对应服务文档：`services/api`、`services/web`、`services/bot`。
3. 按 [测试指南](./docs/runbooks/testing.md) 执行最小验证动作。

### Docker Compose 部署模式

最小部署：PostgreSQL + API + Web（默认不启动 Bot）。需要 Docker / Docker Compose。

1. 克隆仓库并进入 Docker 目录：

   ```bash
   git clone https://github.com/konghanghang/ember.git
   cd ember/infrastructure/docker
   cp .env.example .env
   ```

2. 在 Linux / macOS / WSL / Git Bash 下生成必填密钥（输出粘到 `.env` 对应行）：

   ```bash
   echo "POSTGRES_PASSWORD=$(openssl rand -hex 16)"
   echo "JWT_SECRET=$(openssl rand -hex 32)"
   echo "CONFIG_ENCRYPTION_KEY=$(openssl rand -hex 32)"
   echo "INTERNAL_API_SECRET=$(openssl rand -hex 32)"
   ```

3. 拉镜像并启动：

   ```bash
   docker compose pull
   docker compose up -d
   ```

4. 首次登录：

   ```bash
   docker compose logs ember-api | grep "临时口令"
   ```

   浏览器打开 `http://localhost`，使用 `admin` + 日志中的临时口令登录，按提示完成首次改密。

5. （可选）启用 Telegram Bot：在 `.env` 补齐 `TELEGRAM_BOT_TOKEN` / `TELEGRAM_WEBHOOK_SECRET`（生成：`openssl rand -hex 32`）/ `WEBHOOK_URL`，然后 `docker compose --profile bot up -d`。

升级到新版本：

```bash
docker compose pull
docker compose up -d
```

`ember-api` 启动期会内嵌自动迁移已应用之外的 SQL，无需手工操作。日志带 `[Migrate]` 前缀。

更细的配置与排障：[部署指南](./docs/runbooks/deployment.md) / [部署环境与配置](./docs/runbooks/deployment-environment.md) / [部署排障](./docs/runbooks/deployment-troubleshooting.md)。

## 技术栈

- 后端：Go 1.26 + Gin + GORM + PostgreSQL 16
- 前端：Vue 3 + TypeScript + Element Plus + Tailwind CSS
- Bot：Python 3.11 + python-telegram-bot + FastAPI
- 基础设施：Docker + Docker Compose + Nginx；播放网关额外使用 Redis

## 仓库地图

- `services/api/`：Go API 服务，负责用户、账号、权益、支付、兑换码、订阅、排行等核心业务接口；播放网关与 API 共用同一程序，以 `gateway` 子命令独立运行
- `services/web/`：Vue 管理后台与用户控制台
- `services/bot/`：Telegram Bot 服务，负责通知、审批和账号相关交互
- `infrastructure/`：数据库、Docker Compose、Nginx 与部署资源
- `docs/`：唯一文档中心，包含架构、参考资料、操作手册、方案与归档

## 文档与开发入口

- 第一次了解项目：[系统流程总览](./docs/reference/system-flow-overview.md) → [系统架构](./docs/system-architecture.md)
- 开始开发：[参考文档入口](./docs/reference/README.md)（最短阅读路径与文档判断规则）、[项目治理经验](./docs/reference/project-governance-guide.md)
- API 约束：[API 开发与目录规范](./docs/reference/api-development-conventions.md)、[API 响应规范](./docs/reference/api-response-standard.md)
- 前端页面与视觉规范：[Web 设计规范](./docs/reference/web-design-guide.md)
- 多 Agent 协作：[多 Agent 协作指南](./docs/reference/multi-agent-collaboration-guide.md)
- 部署与测试：[部署指南](./docs/runbooks/deployment.md)、[测试指南](./docs/runbooks/testing.md)（含需要手工回归的场景）
- 各服务文档：[API](./services/api/README.md)、[Web](./services/web/README.md)、[Bot](./services/bot/README.md)
- 全部文档：[文档中心](./docs/README.md)

最小验证命令：

- API：`cd services/api && go vet ./... && go test ./... && go build ./...`
- Web：`cd services/web && npm ci && npm run build`
- Bot：`cd services/bot && pip install -r requirements.txt && python -m py_compile main.py`

## License

本项目基于 [Apache License 2.0](./LICENSE) 开源。
