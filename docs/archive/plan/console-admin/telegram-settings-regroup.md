# Telegram 配置按职责重新归位实现方案

> 状态：已归档（页面归属与只读刷新已验收，配置写入验收由排障手册跟踪）
> 负责人：Ember
> 更新时间：2026-12-26

## 背景（调整前）

- 设置中心 `Telegram Bot` 分组同时承载 Bot 接入参数（通知地址、用户名、管理员 / 群组 Chat ID、Mini App）和群运营策略（入群验证、欢迎语）。
- 「Telegram 群管」已提供验证记录与封禁名单，但产生这些记录的验证策略仍需回到设置中心修改，查看记录与调整策略来回跳转。

## 目标与非目标

目标：

1. 设置中心只保留 Telegram 接入类配置，分组更名为 `Telegram 接入`。
2. 「Telegram 群管」新增首个分段 `入群设置`，集中维护入群验证与欢迎语配置。
3. 两处共用同一套配置项渲染、草稿与保存逻辑，不复制表单实现。

非目标：

- 不改配置 key、后端分组、校验、默认值和 Bot 运行期读取方式。
- 不调整 `主动预警`、`登录安全 → Telegram 一键登录` 的归属。
- 不新增接口、数据表或 migration。

## 归档时的实现

- `settings-center.layout.ts` 单独定义群管配置，设置中心排除已迁出的配置项。两页共用 `AdminConfigItemField` 与 `useAdminConfigEditor`。
- `TelegramModerationView.vue` 通过 `?tab=` 同步分段，超级管理员默认进入 `settings`，运营管理员无权访问入群设置。
- 配置读写接口为 `GET /api/v1/admin/configs`、`PATCH /api/v1/admin/configs/:key`（`getConfigs` / `updateConfig`）。

## 方案设计

### 1. 用户可见行为

| 位置 | 配置项 |
|---|---|
| 设置中心 `Telegram 接入 / Bot 连接与身份` | `BOT_NOTIFY_URL`、`TELEGRAM_BOT_USERNAME`、`TELEGRAM_ADMIN_CHAT_ID`、`telegram_approval_admin_ids` |
| 设置中心 `Telegram 接入 / 群组绑定` | `TELEGRAM_GROUP_CHAT_ID` |
| 设置中心 `Telegram 接入 / Telegram Mini App` | `TELEGRAM_MINI_APP_ENABLED`、`TELEGRAM_MINI_APP_URL` |
| 群管 `入群设置 / 入群验证` | `telegram_group_verify_enabled`、`telegram_group_verify_timeout_seconds`、`telegram_group_verify_timeout_action`、`telegram_group_verify_ban_seconds`、`telegram_group_verify_skip_premium` |
| 群管 `入群设置 / 欢迎语` | `telegram_welcome_message_template`、`notify_group_link` |

- 群管分段顺序为 `入群设置 / 关键词回复 / 验证记录 / 封禁名单`，超级管理员无 `tab` 或非法 `tab` 时进入 `入群设置`；既有 `?tab=keywords|verifications|bans` 链接保持可用。
- `入群设置` 保留设置中心的控件、从属项弱化、未保存标记、按组保存 / 重置和部分失败提示；存在未保存修改时切换分段或离开页面需确认。
- 设置中心搜索不再命中已搬走的配置项。

### 2. 数据与模型

> 本次不涉及数据模型变更。

### 3. 接口与边界

- 不新增或修改 API；群管页复用 `getConfigs` / `updateConfig`。
- 前端抽出 `useAdminConfigEditor`（草稿、脏检查、按组保存、重置、敏感项清空）与 `AdminConfigItemField`（单项渲染），设置中心与群管共用。
- `settings-center.layout.ts` 导出群管配置分区，`buildViewGroups` 显式排除这些 key，避免兜底回落。

### 4. 失败路径与边界条件

- 保存部分失败：重新拉取配置并保留未保存草稿，提示已保存数量（与设置中心一致）。
- 后端未返回某项配置：对应子区块不渲染；全部缺失时显示空状态。

## 影响范围

- API / Bot / 配置部署：无。
- Web：设置中心、群管页、共享组合函数与组件、快捷入口。
- 文档：`docs/system-architecture.md` 前端目录与群管说明。

## 验证方式

- 在 `services/web` 执行 `npm run test`、`npm run build` 均通过。
- 测试覆盖：布局排除与群管分区映射；群管 `入群设置` 加载、保存、未保存切换确认；设置中心既有用例迁移到保留项。
- 已观察到入群验证配置更新成功及后续配置列表读取成功。访问日志无法识别操作来自哪个页面，也无法确认重读值与提交值是否一致。
- [x] 2026-12-26 以超级管理员身份只读核对「Telegram 接入」，全局搜索「入群验证」「欢迎语」均无命中，对照搜索「Bot 用户名」可命中。两组配置出现在「Telegram 群管 → 入群设置」，刷新后重新读取成功，控件值一致。

## 归档说明

配置归属已落地，现行说明见[系统架构](../../../system-architecture.md)。本轮没有执行线上配置写入。实际保存、刷新后逐项比对与恢复测试前配置的步骤保留在[排障手册](../../../runbooks/deployment-troubleshooting.md#telegram-配置归位)，本方案仅供追溯。
