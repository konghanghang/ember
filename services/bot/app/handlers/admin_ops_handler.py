import logging
import secrets
import time
from html import escape

from telegram import InlineKeyboardButton, InlineKeyboardMarkup, LinkPreviewOptions, Update
from telegram.ext import ContextTypes

from app.bot_admin import is_bot_admin
from app.clients import api_client
from app.formatters.message_formatter import (
    format_admin_sessions,
    format_admin_status,
    format_admin_user_detail,
    format_device_risk_alert,
    format_emby_compensation_alert,
    format_media_gap_summary,
    format_p115_account_alert,
)
from app.runtime_settings import runtime_settings_service

logger = logging.getLogger(__name__)

_CACHE_TTL_SECONDS = 600
_DEVICE_TOKEN_TTL_SECONDS = 86400

# 按操作者和权限隔离摘要，避免运营读取配置管理员的未脱敏查询结果。
_user_detail_cache: dict[tuple[int, bool, str], tuple[dict, float]] = {}
_access_prompts: dict[tuple[int, int], tuple[str, bool, float]] = {}
_ACCESS_PROMPT_PREFIX = "请回复本条消息，填写"
# 映射 12 位短 token -> 设备告警上下文，确保 callback_data 始终远小于 64 字节。
_device_risk_tokens: dict[str, tuple[dict, float]] = {}


def _prune_caches(now: float) -> None:
    for key in [k for k, v in _access_prompts.items() if v[2] <= now]:
        _access_prompts.pop(key, None)
    for key in [k for k, v in _user_detail_cache.items() if v[1] <= now]:
        _user_detail_cache.pop(key, None)
    for key in [k for k, v in _device_risk_tokens.items() if v[1] <= now]:
        _device_risk_tokens.pop(key, None)


def _store_user_cache(admin_id: int, owner: bool, user: dict) -> None:
    user_id = str(user.get("id") or "").strip()
    if user_id:
        _user_detail_cache[admin_id, owner, user_id] = (user, time.monotonic() + _CACHE_TTL_SECONDS)


def _register_device_risk_token(data: dict) -> str:
    now = time.monotonic()
    _prune_caches(now)
    token = secrets.token_hex(6)  # 12 chars -> adm_dev:logout:<12> = 27 bytes
    _device_risk_tokens[token] = (dict(data), now + _DEVICE_TOKEN_TTL_SECONDS)
    return token


async def _require_private_admin_message(update: Update, context: ContextTypes.DEFAULT_TYPE, action: str) -> int | None:
    """仅允许配置管理员通过私聊执行专属命令。"""
    message = update.message
    if message is None or message.from_user is None:
        return None
    if message.chat.type != "private":
        await message.reply_text("⚠️ 管理员运维命令仅支持在私聊中使用")
        return None
    allowed, reason = await is_bot_admin(
        context.bot,
        chat_id=message.chat.id,
        user_id=message.from_user.id,
        allow_group_admin=False,
    )
    if not allowed:
        await api_client.report_action_denied(message.from_user.id, action)
        await message.reply_text(f"❌ {reason or '无权执行此操作'}")
        return None
    return int(message.from_user.id)


async def _require_private_admin_callback(update: Update, context: ContextTypes.DEFAULT_TYPE, action: str) -> int | None:
    """校验回调来自配置管理员私聊。"""
    query = update.callback_query
    if query is None or query.from_user is None:
        return None
    chat = query.message.chat if query.message is not None else None
    if chat is None or chat.type != "private":
        await query.answer("管理员操作仅支持在私聊中执行", show_alert=True)
        return None
    allowed, reason = await is_bot_admin(
        context.bot,
        chat_id=chat.id,
        user_id=query.from_user.id,
        allow_group_admin=False,
    )
    if not allowed:
        await api_client.report_action_denied(query.from_user.id, action)
        await query.answer(reason or "无权执行此操作", show_alert=True)
        return None
    return int(query.from_user.id)


async def _edit_or_reply(query, text: str, reply_markup: InlineKeyboardMarkup | None = None) -> None:
    try:
        await query.edit_message_text(text, parse_mode="HTML", reply_markup=reply_markup)
    except Exception as err:
        if "message is not modified" in str(err).lower():
            return
        logger.warning("编辑管理员面板消息失败，降级为新消息: err=%s", err)
        if query.message is not None:
            await query.message.reply_text(text, parse_mode="HTML", reply_markup=reply_markup)


async def _user_permissions(bot, chat, actor_id: int) -> set[str]:
    """查询面板私聊权限，配置管理员与运营独立授权。"""
    if chat is None or chat.type != "private":
        return set()
    owner, _ = await is_bot_admin(bot, chat_id=chat.id, user_id=actor_id)
    if owner:
        return {"admin", "user.read", "user.embyAccess"}
    return await api_client.operator_permissions(actor_id) & {"user.read", "user.embyAccess"}


def _make_user_action_keyboard(user: dict, permissions: set[str]) -> InlineKeyboardMarkup | None:
    uid = str(user.get("id") or "")
    disabled = bool(user.get("embyAccessDisabled"))
    toggle_label = "✅ 恢复 Emby 访问" if disabled else "🔒 禁用 Emby 访问"
    toggle_target = "0" if disabled else "1"
    if "admin" not in permissions:
        if "user.embyAccess" not in permissions or user.get("role") != "user" or user.get("isOperator"):
            return None
        return InlineKeyboardMarkup([[
            InlineKeyboardButton(toggle_label, callback_data=f"adm_user:emby_c:{uid}:{toggle_target}"),
        ]])
    rows = [
        [
            InlineKeyboardButton("⏳ 延期", callback_data=f"adm_user:ext:{uid}"),
            InlineKeyboardButton(toggle_label, callback_data=f"adm_user:emby_c:{uid}:{toggle_target}"),
        ],
    ]
    if str(user.get("role") or "") != "admin":
        rows.append([InlineKeyboardButton("🔑 重置密码", callback_data=f"adm_user:pwd_c:{uid}")])
    return InlineKeyboardMarkup(rows)


async def handle_admin_sessions(update: Update, context: ContextTypes.DEFAULT_TYPE) -> None:
    """处理 /sessions 管理员实时播放会话查询。"""
    admin_id = await _require_private_admin_message(update, context, "playback.sessions.read")
    if admin_id is None:
        return
    result = await api_client.admin_get_sessions(admin_id)
    if result is None:
        await update.message.reply_text("❌ 服务暂时不可用，请稍后重试")
        return
    if "error" in result:
        await update.message.reply_text(f"❌ {escape(str(result['error']))}", parse_mode="HTML")
        return
    await update.message.reply_text(format_admin_sessions(result), parse_mode="HTML")


async def handle_admin_status(update: Update, context: ContextTypes.DEFAULT_TYPE) -> None:
    """处理 /status 管理员系统状态与 Emby 连通性查询。"""
    admin_id = await _require_private_admin_message(update, context, "system.status")
    if admin_id is None:
        return
    result = await api_client.admin_get_status(admin_id)
    if result is None:
        await update.message.reply_text("❌ 服务暂时不可用，请稍后重试")
        return
    if "error" in result:
        await update.message.reply_text(f"❌ {escape(str(result['error']))}", parse_mode="HTML")
        return
    await update.message.reply_text(format_admin_status(result), parse_mode="HTML")


async def handle_admin_user(update: Update, context: ContextTypes.DEFAULT_TYPE) -> None:
    """处理 /user <关键词> 管理员用户查询与快捷处置面板。"""
    message = update.message
    if message is None or message.from_user is None:
        return
    if message.chat.type != "private":
        await message.reply_text("⚠️ 管理员运维命令仅支持在私聊中使用")
        return
    admin_id = message.from_user.id
    permissions = await _user_permissions(context.bot, message.chat, admin_id)
    if "user.read" not in permissions:
        await api_client.report_action_denied(admin_id, "user.read")
        await message.reply_text("❌ 无权执行此操作")
        return
    keyword = " ".join(context.args or []).strip()
    if not keyword:
        hint = "用户名或邮箱" if "admin" in permissions else "用户名"
        await message.reply_text(f"用法：<code>/user {hint}</code>", parse_mode="HTML")
        return

    result = await api_client.admin_search_users(admin_id, keyword, limit=5)
    if result is None:
        await update.message.reply_text("❌ 服务暂时不可用，请稍后重试")
        return
    if "error" in result:
        await update.message.reply_text(f"❌ {escape(str(result['error']))}", parse_mode="HTML")
        return

    users = result.get("data") or []
    if not users:
        await update.message.reply_text(f"未找到匹配 <code>{escape(keyword)}</code> 的用户。", parse_mode="HTML")
        return

    _prune_caches(time.monotonic())
    for u in users:
        _store_user_cache(admin_id, "admin" in permissions, u)

    if len(users) == 1:
        u = users[0]
        await update.message.reply_text(
            format_admin_user_detail(u),
            parse_mode="HTML",
            reply_markup=_make_user_action_keyboard(u, permissions),
        )
        return

    rows = [
        [InlineKeyboardButton(f"👤 {u.get('username')}（{u.get('effectivePlanGroupName') or u.get('effectivePlanGroup') or '默认'}）", callback_data=f"adm_user:pick:{u.get('id')}")]
        for u in users
    ]
    await update.message.reply_text(
        f"找到 <b>{len(users)}</b> 位匹配用户，请选择要查看的账号：",
        parse_mode="HTML",
        reply_markup=InlineKeyboardMarkup(rows),
    )


async def handle_admin_user_callback(update: Update, context: ContextTypes.DEFAULT_TYPE) -> None:
    """处理 adm_user:* 回调（候选切换、二次确认延期/控权/重置密码）。"""
    query = update.callback_query
    if query is None or query.from_user is None:
        return
    if query.message is None or query.message.chat.type != "private":
        await query.answer("管理员操作仅支持在私聊中执行", show_alert=True)
        return
    admin_id = query.from_user.id
    data = query.data or ""
    parts = data.split(":")
    if len(parts) < 3:
        await query.answer("操作参数无效", show_alert=True)
        return

    action = parts[1]
    user_id = parts[2]
    permissions = await _user_permissions(context.bot, query.message.chat, admin_id)
    required = {
        "pick": "user.read", "cancel": "user.read",
        "emby_c": "user.embyAccess", "emby_ok": "user.embyAccess",
    }.get(action, "admin")
    if required not in permissions:
        denied_action = required
        if required == "admin":
            denied_action = "user.resetPassword" if action.startswith("pwd") else "user.extend"
        await api_client.report_action_denied(admin_id, denied_action, user_id)
        await query.answer("无权执行此操作", show_alert=True)
        return
    _prune_caches(time.monotonic())
    cached_entry = _user_detail_cache.get((admin_id, "admin" in permissions, user_id))
    cached_user = cached_entry[0] if cached_entry else None

    if action in ("pick", "cancel"):
        if cached_user is None:
            await query.answer("会话已过期，请重新发送 /user 查询", show_alert=True)
            return
        await query.answer()
        await _edit_or_reply(query, format_admin_user_detail(cached_user), _make_user_action_keyboard(cached_user, permissions))
        return

    if action == "ext":
        await query.answer()
        markup = InlineKeyboardMarkup([
            [
                InlineKeyboardButton("+7 天", callback_data=f"adm_user:ext_c:{user_id}:7"),
                InlineKeyboardButton("+30 天", callback_data=f"adm_user:ext_c:{user_id}:30"),
                InlineKeyboardButton("+90 天", callback_data=f"adm_user:ext_c:{user_id}:90"),
            ],
            [InlineKeyboardButton("↩ 取消", callback_data=f"adm_user:cancel:{user_id}")],
        ])
        await _edit_or_reply(query, "请选择要延长的天数：", markup)
        return

    if action == "ext_c" and len(parts) == 4:
        days = int(parts[3])
        await query.answer()
        name = escape(str(cached_user.get("username") if cached_user else user_id))
        markup = InlineKeyboardMarkup([[
            InlineKeyboardButton(f"✅ 确认延期 +{days} 天", callback_data=f"adm_user:ext_ok:{user_id}:{days}"),
            InlineKeyboardButton("↩ 取消", callback_data=f"adm_user:cancel:{user_id}"),
        ]])
        await _edit_or_reply(query, f"⚠️ 确认将用户 <b>{name}</b> 延长 <b>{days}</b> 天？", markup)
        return

    if action == "ext_ok" and len(parts) == 4:
        days = int(parts[3])
        res = await api_client.admin_extend_user(admin_id, user_id, days)
        if res is None or "error" in res:
            await query.answer((res or {}).get("error", "延期失败，请重试"), show_alert=True)
            return
        await query.answer("延期成功")
        uname = escape(str(res.get("username") or user_id))
        await _edit_or_reply(query, f"✅ 已为用户 <b>{uname}</b> 延长 <b>{days}</b> 天有效期。")
        return

    if action == "emby_c" and len(parts) == 4:
        target_disable = parts[3] == "1"
        await query.answer()
        name = escape(str(cached_user.get("username") if cached_user else user_id))
        verb = "禁用" if target_disable else "恢复"
        markup = InlineKeyboardMarkup([[
            InlineKeyboardButton(f"✅ 确认{verb}", callback_data=f"adm_user:emby_ok:{user_id}:{parts[3]}"),
            InlineKeyboardButton("↩ 取消", callback_data=f"adm_user:cancel:{user_id}"),
        ]])
        await _edit_or_reply(query, f"⚠️ 确认{verb}用户 <b>{name}</b> 的 Emby 访问权限？", markup)
        return

    if action == "emby_ok" and len(parts) == 4:
        target_disable = parts[3] == "1"
        verb = "禁用" if target_disable else "恢复"
        name = cached_user.get("username") if cached_user else user_id
        await query.answer("请填写操作原因")
        prompt = await query.message.reply_text(f"{_ACCESS_PROMPT_PREFIX}{verb} {name} 的 Emby 访问权限的原因，10 分钟内有效。")
        _access_prompts[admin_id, prompt.message_id] = (user_id, target_disable, time.monotonic() + _CACHE_TTL_SECONDS)
        return

    if action == "pwd_c":
        await query.answer()
        name = escape(str(cached_user.get("username") if cached_user else user_id))
        markup = InlineKeyboardMarkup([[
            InlineKeyboardButton("✅ 确认重置密码", callback_data=f"adm_user:pwd_ok:{user_id}"),
            InlineKeyboardButton("↩ 取消", callback_data=f"adm_user:cancel:{user_id}"),
        ]])
        await _edit_or_reply(query, f"⚠️ 确认重置用户 <b>{name}</b> 的密码？重置后将生成一次性临时密码。", markup)
        return

    if action == "pwd_ok":
        res = await api_client.admin_reset_user_password(admin_id, user_id)
        if res is None or "error" in res:
            await query.answer((res or {}).get("error", "重置密码失败"), show_alert=True)
            return
        await query.answer("密码已重置")
        uname = escape(str(res.get("username") or user_id))
        temp_pwd = escape(str(res.get("temporaryPassword") or ""))
        await _edit_or_reply(
            query,
            f"✅ 已重置用户 <b>{uname}</b> 的密码\n\n临时密码：<code>{temp_pwd}</code>\n请及时转交用户并提醒尽快修改。",
        )
        return

    await query.answer("不支持的操作", show_alert=True)


def has_access_prompt(actor: int) -> bool:
    """只检查当前操作者是否等待访问操作原因，不消费其输入。"""
    _prune_caches(time.monotonic())
    return any(owner == actor for owner, _ in _access_prompts)


async def try_handle_emby_access_reason(update: Update, context: ContextTypes.DEFAULT_TYPE) -> bool:
    """只消费对指定提示的私聊回复，避免与求片拒绝、重提的原因串用。"""
    message = update.message
    replied = getattr(message, "reply_to_message", None)
    if not str(getattr(replied, "text", "") or "").startswith(_ACCESS_PROMPT_PREFIX):
        return False
    if not message.from_user or message.chat.type != "private":
        return False
    actor = message.from_user.id
    key = (actor, replied.message_id)
    _prune_caches(time.monotonic())
    reason = (message.text or "").strip()
    if not reason:
        await message.reply_text("操作原因不能为空，请重新回复。")
        return True
    pending = _access_prompts.pop(key, None)
    if pending is None:
        await message.reply_text("操作已失效，请重新发送 /user 查询。")
        return True
    target, disabled, _ = pending
    if "user.embyAccess" not in await _user_permissions(context.bot, message.chat, actor):
        await api_client.report_action_denied(actor, "user.embyAccess", target)
        await message.reply_text("❌ 无权执行此操作")
        return True
    result = await api_client.admin_update_user_emby_access(actor, target, disabled, reason=reason)
    if not result or "error" in result:
        await message.reply_text(f"❌ {(result or {}).get('error', '更新失败，请重试')}")
        return True
    await message.reply_text("✅ 已禁用 Emby 访问" if disabled else "✅ 已恢复 Emby 访问")
    return True


async def handle_admin_gencode(update: Update, context: ContextTypes.DEFAULT_TYPE) -> None:
    """处理 /gencode 快捷生成单张兑换码（支持参数直出或交互式点选）。"""
    admin_id = await _require_private_admin_message(update, context, "redemption.create")
    if admin_id is None:
        return

    args = context.args or []
    if len(args) >= 2:
        group_key = str(args[0]).strip()
        duration_arg = str(args[1]).strip().lower()
        if duration_arg == "permanent":
            validity_type, default_days = "permanent", 0
        elif duration_arg.isdigit() and int(duration_arg) > 0:
            validity_type, default_days = "duration", int(duration_arg)
        else:
            await update.message.reply_text("⚠️ 参数格式错误，用法：<code>/gencode 分组key 天数|permanent</code>", parse_mode="HTML")
            return

        res = await api_client.admin_create_redemption_code(admin_id, group_key, validity_type, default_days)
        if res is None or "error" in res:
            await update.message.reply_text(f"❌ {escape(str((res or {}).get('error', '生成兑换码失败')))}", parse_mode="HTML")
            return
        await update.message.reply_text(_format_generated_code_text(res), parse_mode="HTML")
        return

    groups_resp = await api_client.admin_get_plan_groups(admin_id)
    if groups_resp is None or "error" in groups_resp:
        await update.message.reply_text(f"❌ {escape(str((groups_resp or {}).get('error', '读取分组列表失败')))}", parse_mode="HTML")
        return
    groups = groups_resp.get("data") or []
    if not groups:
        await update.message.reply_text("当前无可用套餐分组。")
        return

    rows = [
        [InlineKeyboardButton(f"🏷 {g.get('name') or g.get('key')}", callback_data=f"adm_gc:grp:{g.get('key')}")]
        for g in groups[:10]
    ]
    await update.message.reply_text(
        "🎟 <b>快捷生成兑换码</b>\n\n请选择目标套餐分组：",
        parse_mode="HTML",
        reply_markup=InlineKeyboardMarkup(rows),
    )


async def handle_admin_gencode_callback(update: Update, context: ContextTypes.DEFAULT_TYPE) -> None:
    """处理 adm_gc:* 交互式生成兑换码回调。"""
    admin_id = await _require_private_admin_callback(update, context, "redemption.create")
    if admin_id is None:
        return
    query = update.callback_query
    parts = (query.data or "").split(":")
    if len(parts) < 3:
        await query.answer("参数无效", show_alert=True)
        return

    action = parts[1]
    group_key = parts[2]
    if action == "grp":
        await query.answer()
        markup = InlineKeyboardMarkup([
            [
                InlineKeyboardButton("7 天", callback_data=f"adm_gc:gen:{group_key}:7"),
                InlineKeyboardButton("30 天", callback_data=f"adm_gc:gen:{group_key}:30"),
            ],
            [
                InlineKeyboardButton("90 天", callback_data=f"adm_gc:gen:{group_key}:90"),
                InlineKeyboardButton("♾ 永久", callback_data=f"adm_gc:gen:{group_key}:perm"),
            ],
        ])
        await _edit_or_reply(query, f"分组：<code>{escape(group_key)}</code>\n\n请选择兑换码有效期：", markup)
        return

    if action == "gen" and len(parts) == 4:
        mode = parts[3]
        validity_type, default_days = ("permanent", 0) if mode == "perm" else ("duration", int(mode))
        res = await api_client.admin_create_redemption_code(admin_id, group_key, validity_type, default_days)
        if res is None or "error" in res:
            await query.answer((res or {}).get("error", "生成兑换码失败"), show_alert=True)
            return
        await query.answer("已生成")
        await _edit_or_reply(query, _format_generated_code_text(res))
        return

    await query.answer("不支持的操作", show_alert=True)


def _format_generated_code_text(res: dict) -> str:
    code = escape(str(res.get("code") or ""))
    group_key = escape(str(res.get("registrationPlanGroup") or ""))
    validity_text = "永久" if str(res.get("validityType") or "") == "permanent" else f"{int(res.get('defaultDays', 0) or 0)} 天"
    return (
        "🎟 <b>兑换码已生成</b>\n\n"
        f"兑换码：<code>{code}</code>\n"
        f"目标分组：<code>{group_key}</code>\n"
        f"有效期：<b>{validity_text}</b>（单次使用）"
    )


async def send_media_gap_summary_notification(bot, data: dict) -> dict:
    """向配置管理员私聊推送缺集扫描新增摘要（零新增静默）。"""
    if int(data.get("newGapCount", 0) or 0) <= 0:
        return {"ok": True, "sent": False, "reason": "no_new_gaps"}
    admin_chat_id, _ = await runtime_settings_service.get_chat_ids()
    if admin_chat_id is None:
        return {"ok": True, "sent": False, "reason": "admin_not_configured"}
    await bot.send_message(
        chat_id=admin_chat_id,
        text=format_media_gap_summary(data),
        parse_mode="HTML",
        link_preview_options=LinkPreviewOptions(is_disabled=True),
    )
    return {"ok": True, "sent": True}


async def send_device_risk_notification(bot, data: dict) -> dict:
    """向配置管理员私聊推送设备风控告警及一键注销按钮（使用短 token 控制 callback_data <= 64 字节）。"""
    admin_chat_id, _ = await runtime_settings_service.get_chat_ids()
    if admin_chat_id is None:
        return {"ok": True, "sent": False, "reason": "admin_not_configured"}

    device_id = str(data.get("deviceId") or "").strip()
    markup = None
    if device_id:
        token = _register_device_risk_token(data)
        markup = InlineKeyboardMarkup([
            [InlineKeyboardButton("🚪 一键注销该设备", callback_data=f"adm_dev:logout:{token}")],
        ])

    await bot.send_message(
        chat_id=admin_chat_id,
        text=format_device_risk_alert(data),
        parse_mode="HTML",
        reply_markup=markup,
        link_preview_options=LinkPreviewOptions(is_disabled=True),
    )
    return {"ok": True, "sent": True}


_P115_ALERT_EVENTS = frozenset({"expired", "error", "cooling_down"})
_P115_ALERT_RECIPIENTS = frozenset({"admin", "owner"})


def _parse_owner_telegram_id(raw: object) -> int:
    """解析账号所有者 Telegram ID；缺失、布尔值或非正整数返回 0。"""
    if isinstance(raw, bool):
        return 0
    try:
        value = int(raw)
    except (TypeError, ValueError):
        return 0
    return value if value > 0 else 0


def validate_p115_account_alert(data: object) -> str | None:
    """校验 115 账号告警请求体，返回错误码；合法时返回 None。"""
    if not isinstance(data, dict):
        return "invalid_payload"
    if data.get("event") not in _P115_ALERT_EVENTS:
        return "invalid_event"
    recipient = data.get("recipient")
    if recipient not in _P115_ALERT_RECIPIENTS:
        return "invalid_recipient"
    if recipient == "owner" and _parse_owner_telegram_id(data.get("ownerTelegramId")) <= 0:
        return "invalid_owner_telegram_id"
    return None


async def send_p115_account_alert_notification(bot, data: dict) -> dict:
    """推送已校验的 115 账号告警：admin 发往配置管理员，owner 仅私聊 ownerTelegramId。

    格式化或 Telegram 发送失败只记日志并返回 ok=false，不向上抛出。
    """
    event = data.get("event")
    recipient = data.get("recipient")
    log_ctx = (
        event,
        recipient,
        data.get("accountKind"),
        data.get("accountRole"),
        data.get("reasonCode"),
    )
    if recipient == "owner":
        chat_id = _parse_owner_telegram_id(data.get("ownerTelegramId"))
    else:
        chat_id, _ = await runtime_settings_service.get_chat_ids()
        if chat_id is None:
            logger.warning(
                "管理员 Chat ID 未配置，跳过 115 账号告警 event=%s recipient=%s accountKind=%s accountRole=%s reasonCode=%s",
                *log_ctx,
            )
            return {"ok": True, "sent": False, "reason": "admin_not_configured"}

    try:
        text = format_p115_account_alert(data)
    except Exception as err:
        logger.error(
            "格式化 115 账号告警失败 event=%s recipient=%s accountKind=%s accountRole=%s reasonCode=%s errorType=%s",
            *log_ctx,
            type(err).__name__,
        )
        return {"ok": False, "sent": False, "error": "format_failed", "errorCode": "format_failed"}

    try:
        await bot.send_message(
            chat_id=chat_id,
            text=text,
            parse_mode="HTML",
            link_preview_options=LinkPreviewOptions(is_disabled=True),
        )
    except Exception as err:
        # 只记录异常类型与目标，避免把外部响应原文写进日志
        logger.warning(
            "发送 115 账号告警失败 event=%s recipient=%s accountKind=%s accountRole=%s reasonCode=%s chatId=%s errorType=%s",
            *log_ctx,
            chat_id,
            type(err).__name__,
        )
        return {"ok": False, "sent": False, "error": "telegram_send_failed", "errorCode": "telegram_send_failed"}

    logger.info(
        "115 账号告警已发送 event=%s recipient=%s accountKind=%s accountRole=%s reasonCode=%s chatId=%s",
        *log_ctx,
        chat_id,
    )
    return {"ok": True, "sent": True}


async def send_emby_compensation_alert_notification(bot, data: dict) -> dict:
    """向配置的管理员推送 Emby 补偿任务重试超限告警；发送失败只记日志并返回 ok=false。"""
    log_ctx = (data.get("action"), data.get("embyUserId"), data.get("retries"))
    chat_id, _ = await runtime_settings_service.get_chat_ids()
    if chat_id is None:
        logger.warning("管理员 Chat ID 未配置，跳过 Emby 补偿告警 action=%s embyUserId=%s retries=%s", *log_ctx)
        return {"ok": True, "sent": False, "reason": "admin_not_configured"}

    try:
        await bot.send_message(
            chat_id=chat_id,
            text=format_emby_compensation_alert(data),
            parse_mode="HTML",
            link_preview_options=LinkPreviewOptions(is_disabled=True),
        )
    except Exception as err:
        # 只记录异常类型与目标，避免把外部响应原文写进日志
        logger.warning(
            "发送 Emby 补偿告警失败 action=%s embyUserId=%s retries=%s chatId=%s errorType=%s",
            *log_ctx,
            chat_id,
            type(err).__name__,
        )
        return {"ok": False, "sent": False, "error": "telegram_send_failed", "errorCode": "telegram_send_failed"}

    logger.info("Emby 补偿告警已发送 action=%s embyUserId=%s retries=%s chatId=%s", *log_ctx, chat_id)
    return {"ok": True, "sent": True}


async def handle_admin_device_callback(update: Update, context: ContextTypes.DEFAULT_TYPE) -> None:
    """处理 adm_dev:logout:<token> 一键注销设备回调，幂等更新告警卡片。"""
    admin_id = await _require_private_admin_callback(update, context, "device.logout")
    if admin_id is None:
        return
    query = update.callback_query
    parts = (query.data or "").split(":")
    if len(parts) != 3 or parts[1] != "logout":
        await query.answer("参数无效", show_alert=True)
        return

    token = parts[2]
    _prune_caches(time.monotonic())
    entry = _device_risk_tokens.get(token)
    if entry is None:
        await query.answer("该告警按钮已过期，请前往管理后台处置", show_alert=True)
        return

    alert_data = entry[0]
    device_id = str(alert_data.get("deviceId") or "").strip()
    risk_event_id = str(alert_data.get("riskEventId") or "").strip()

    res = await api_client.admin_logout_device(admin_id, device_id, risk_event_id=risk_event_id)
    if res is None or "error" in res:
        await query.answer((res or {}).get("error", "注销设备失败，请重试"), show_alert=True)
        return

    _device_risk_tokens.pop(token, None)
    status_label = "设备已离线或已注销" if res.get("alreadyOffline") else "已强制注销"
    await query.answer(status_label)
    await _edit_or_reply(query, format_device_risk_alert(alert_data, resolved_text=status_label), reply_markup=None)
