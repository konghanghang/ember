import asyncio
import logging
import re
import time
from datetime import datetime, timedelta, timezone
from html import escape
from typing import Any, Optional

from telegram import (
    ChatMember,
    ChatPermissions,
    InlineKeyboardButton,
    InlineKeyboardMarkup,
    Update,
    WebAppInfo,
)
from telegram.ext import ContextTypes

from app.bot_admin import is_bot_admin
from app.clients import api_client
from app.runtime_settings import runtime_settings_service

logger = logging.getLogger(__name__)

GROUP_VERIFY_APPROVE_PREFIX = "gv:approve:"
GROUP_VERIFY_BAN_PREFIX = "gv:ban:"
JOIN_CONFIRM_PREFIX = "gv:confirm:"
_BAN_CONFIRM_SECONDS = 10
_ban_confirmations: dict[tuple[int, int, int, str], tuple[float, str]] = {}
GROUP_BAN_UNBAN_PREFIX = "gb:unban:"
# Telegram ChatID.ANONYMOUS_ADMIN 仅标识匿名发言，授权还需核对发送群。
ANONYMOUS_ADMIN_ID = 1087968824
KEYWORD_RULES_CACHE_TTL_SECONDS = 30.0
WELCOME_MESSAGE_NAMES_PLACEHOLDER = "{names}"
WELCOME_MESSAGE_NOTIFY_LINK_PLACEHOLDER = "{notifyGroupLink}"

_DURATION_PATTERN = re.compile(r"^(\d+)([mhd])$", re.IGNORECASE)

_muted_permissions = ChatPermissions(
    can_send_messages=False,
    can_send_audios=False,
    can_send_documents=False,
    can_send_photos=False,
    can_send_videos=False,
    can_send_video_notes=False,
    can_send_voice_notes=False,
    can_send_polls=False,
    can_send_other_messages=False,
    can_add_web_page_previews=False,
)

_restored_permissions = ChatPermissions(
    can_send_messages=True,
    can_send_audios=True,
    can_send_documents=True,
    can_send_photos=True,
    can_send_videos=True,
    can_send_video_notes=True,
    can_send_voice_notes=True,
    can_send_polls=True,
    can_send_other_messages=True,
    can_add_web_page_previews=True,
)


class KeywordRulesCache:
    """群聊关键词规则的内存 TTL 缓存与按用户计的冷却记录。"""

    def __init__(self, ttl_seconds: float = KEYWORD_RULES_CACHE_TTL_SECONDS) -> None:
        self._ttl_seconds = ttl_seconds
        self._rules: list[dict[str, Any]] = []
        self._expires_at: float = 0.0
        self._lock = asyncio.Lock()
        self._cooldowns: dict[tuple[int, int, str], float] = {}

    def invalidate(self) -> None:
        """收到后台规则变更通知后立即失效本地缓存。"""
        self._expires_at = 0.0

    async def get_rules(self, force_refresh: bool = False) -> list[dict[str, Any]]:
        now = time.monotonic()
        if not force_refresh and now < self._expires_at:
            return self._rules
        async with self._lock:
            now = time.monotonic()
            if not force_refresh and now < self._expires_at:
                return self._rules
            resp = await api_client.list_keyword_rules()
            if resp and "error" not in resp:
                data = resp.get("data")
                if isinstance(data, list):
                    self._rules = data
            self._expires_at = time.monotonic() + self._ttl_seconds
            return self._rules

    def allow_and_mark_cooldown(self, chat_id: int, user_id: int, rule_id: str, cooldown_seconds: int) -> bool:
        """检查该用户在当前群对此规则是否处于冷却期；未冷却时记录本次触发时间并返回 True。"""
        if cooldown_seconds <= 0:
            return True
        now = time.monotonic()
        key = (chat_id, user_id, rule_id)
        if now < self._cooldowns.get(key, 0.0):
            return False
        # 冷却记录随发言用户增长，写入前清理已到期条目
        self._cooldowns = {k: until for k, until in self._cooldowns.items() if until > now}
        self._cooldowns[key] = now + cooldown_seconds
        return True


keyword_rules_cache = KeywordRulesCache()


def _display_name(user: Any) -> str:
    if user is None:
        return "未知用户"
    name = getattr(user, "full_name", None) or getattr(user, "first_name", None) or getattr(user, "username", None)
    return str(name or getattr(user, "id", "未知用户")).strip()


def _username(user: Any) -> str:
    return str(getattr(user, "username", "") or "").strip()


async def _delete_later(bot: Any, chat_id: int, message_id: int, delay_seconds: int) -> None:
    if delay_seconds <= 0:
        return
    await asyncio.sleep(delay_seconds)
    try:
        await bot.delete_message(chat_id=chat_id, message_id=message_id)
    except Exception:
        pass


def parse_ban_duration_seconds(token: str) -> Optional[int]:
    """解析 /ban 时长参数（如 10m、2h、7d），返回秒数；格式不匹配返回 None。"""
    match = _DURATION_PATTERN.match(token.strip())
    if not match:
        return None
    amount = int(match.group(1))
    if amount <= 0:
        return None
    unit = match.group(2).lower()
    multiplier = {"m": 60, "h": 3600, "d": 86400}[unit]
    return amount * multiplier


def match_keyword_rule(text: str, rule: dict[str, Any]) -> bool:
    """按规则的 matchType 与 pattern 判断群消息文本是否命中。"""
    content = text.strip()
    if not content:
        return False
    match_type = str(rule.get("matchType") or "").strip().lower()
    pattern = str(rule.get("pattern") or "").strip()
    if not pattern:
        return False

    if match_type == "exact":
        lowered = content.lower()
        candidates = [line.strip().lower() for line in pattern.splitlines() if line.strip()]
        return lowered in candidates

    if match_type == "contains":
        lowered = content.lower()
        candidates = [line.strip().lower() for line in pattern.splitlines() if line.strip()]
        return any(item in lowered for item in candidates)

    if match_type == "regex":
        try:
            return re.search(pattern, content, flags=re.IGNORECASE) is not None
        except re.error as err:
            logger.warning("关键词正则无效已跳过 ruleId=%s err=%s", rule.get("id"), err)
            return False

    return False


async def _is_group_or_bot_admin(bot: Any, chat_id: int, user_id: int) -> bool:
    """判断用户是否为目标群管理员/群主或 Ember Bot 管理员。"""
    allowed, _ = await is_bot_admin(bot, chat_id=chat_id, user_id=user_id)
    if allowed:
        return True
    try:
        member = await bot.get_chat_member(chat_id=chat_id, user_id=user_id)
        return getattr(member, "status", "") in (ChatMember.ADMINISTRATOR, ChatMember.OWNER)
    except Exception as err:
        logger.warning("查询群管理员身份失败 chatId=%s userId=%s err=%s", chat_id, user_id, err)
        return False


async def _operator_can_moderate(chat_id: int, actor: int, target: int | None = None) -> bool:
    """运营在本站配置群内按目标授权，不获得群管理员身份或免验证资格。"""
    settings = await runtime_settings_service.get()
    if settings.group_chat_id != chat_id or actor == target:
        return False
    return "telegram.ban.manage" in await api_client.operator_permissions(actor, target)


def _visible_target_id(target: int, operator_only: bool) -> str:
    value = str(target)
    if not operator_only:
        return value
    return f"{value[:3]}***{value[-3:]}" if len(value) > 6 else "***"


async def _is_protected_group_member(bot: Any, chat_id: int, user_id: int) -> bool:
    """保护群主、群管理员和 Bot 自身不被 /ban 误封。"""
    bot_id = getattr(bot, "id", None)
    if isinstance(bot_id, int) and bot_id == user_id:
        return True
    try:
        member = await bot.get_chat_member(chat_id=chat_id, user_id=user_id)
        return getattr(member, "status", "") in (ChatMember.ADMINISTRATOR, ChatMember.OWNER)
    except Exception:
        return False


async def _resolve_verify_base_url() -> tuple[str, bool]:
    """返回网页验证页根地址及是否启用 Mini App 模式。"""
    settings = await runtime_settings_service.get()
    if settings.mini_app_enabled and settings.mini_app_url:
        return settings.mini_app_url.rstrip("/"), True
    if settings.mini_app_url:
        return settings.mini_app_url.rstrip("/"), False
    host = settings.turnstile_expected_hostname.strip()
    if host:
        if host.startswith(("https://", "http://")):
            return host.rstrip("/"), False
        return f"https://{host}".rstrip("/"), False
    return "", False


async def _send_welcome_after_verify(bot: Any, chat_id: int, display_name: str) -> None:
    """验证通过后顺延发送原有群欢迎语（30 秒后自动清理）。"""
    settings = await runtime_settings_service.get()
    template = settings.welcome_message_template.strip()
    if not template:
        return
    notify_link = escape(settings.notify_group_link)
    if WELCOME_MESSAGE_NOTIFY_LINK_PLACEHOLDER in template and not notify_link:
        return
    text = (
        template.replace(WELCOME_MESSAGE_NAMES_PLACEHOLDER, escape(display_name))
        .replace(WELCOME_MESSAGE_NOTIFY_LINK_PLACEHOLDER, notify_link)
        .strip()
    )
    if not text:
        return
    try:
        sent = await bot.send_message(chat_id=chat_id, text=text, parse_mode="HTML")
        asyncio.create_task(_delete_later(bot, sent.chat_id, sent.message_id, 30))
    except Exception as err:
        logger.warning("验证通过后发送欢迎语失败 chatId=%s err=%s", chat_id, err)


async def _restore_member_permissions(bot: Any, chat_id: int, user_id: int) -> None:
    """验证流程无法继续时恢复成员发言权限，避免成员停留在无人处理的禁言状态。"""
    try:
        await bot.restrict_chat_member(
            chat_id=chat_id,
            user_id=user_id,
            permissions=_restored_permissions,
        )
        logger.warning("入群验证未能发起，已恢复成员发言权限 chatId=%s userId=%s", chat_id, user_id)
    except Exception as err:
        logger.warning("恢复成员发言权限失败 chatId=%s userId=%s err=%s", chat_id, user_id, err)


async def _resolve_bot_username(bot: Any) -> str:
    settings = await runtime_settings_service.get()
    if settings.bot_username:
        return settings.bot_username
    try:
        me = await bot.get_me()
        return str(getattr(me, "username", "") or "").strip().lstrip("@")
    except Exception:
        return ""


async def _send_join_verification(bot: Any, request: Any, data: dict[str, Any]) -> int:
    """按 API 的身份验证要求投递私聊按钮，临时私聊 ID 只用于发送消息。"""
    base_url, mini_ready = await _resolve_verify_base_url()
    if not base_url.startswith("https://") or not data.get("token"):
        raise ValueError("MissingVerificationURL")
    if request.user_chat_id <= 0 or time.time() >= request.date.timestamp() + 300:
        raise ValueError("PrivateDeliveryUnavailable")
    url = f"{base_url}/verify-group?token={data['token']}"
    timeout = int(data["timeoutSeconds"])
    text = f"请在 {timeout} 秒内完成人机验证，验证通过后自动审批入群申请。"
    if data["requireInitData"]:
        if not mini_ready:
            raise ValueError("MiniAppUnavailable")
        rows = [[InlineKeyboardButton("🛡️ 人机验证", web_app=WebAppInfo(url=url))]]
    else:
        text = f"请在 {timeout} 秒内完成人机验证，验证通过后返回这里点击「确认入群」。"
        rows = [
            [InlineKeyboardButton("🛡️ 人机验证", url=url)],
            [InlineKeyboardButton("确认入群", callback_data=f"{JOIN_CONFIRM_PREFIX}{data['id']}")],
        ]
    sent = await bot.send_message(chat_id=request.user_chat_id, text=text, reply_markup=InlineKeyboardMarkup(rows))
    return sent.message_id


async def handle_join_request(update: Update, context: ContextTypes.DEFAULT_TYPE) -> None:
    """为目标群普通入群申请建单，API 判定免验证、重投和投递资格。"""
    request = update.chat_join_request
    if request is None or request.from_user.is_bot:
        return
    # PTB 22.8 把专用审批模式的扩展字段留在 api_kwargs。
    if getattr(request, "query_id", None) or "query_id" in (request.api_kwargs or {}):
        logger.warning("不支持专用入群审批模式 updateId=%s", update.update_id)
        return
    settings = await runtime_settings_service.get()
    if not settings.group_verify_enabled or request.chat.id != settings.group_chat_id:
        return
    applicant = request.from_user
    data = await api_client.join_request("create", {
        "chatId": request.chat.id, "telegramUserId": applicant.id,
        "telegramUsername": _username(applicant), "telegramDisplayName": _display_name(applicant),
        "isPremium": applicant.is_premium is True,
        "updateId": update.update_id, "requestedAt": int(request.date.timestamp()),
    })
    if not data or data.get("duplicate") or data.get("status") != "join_delivering":
        return
    if not data.get("id"):
        logger.warning("入群申请缺少验证单 ID updateId=%s", update.update_id)
        return

    delivery = {"id": data["id"], "telegramUserId": applicant.id, "delivered": False}
    try:
        message_id = await _send_join_verification(context.bot, request, data)
        delivery.update(delivered=True, privateMessageId=message_id)
    except Exception as err:
        logger.warning("入群申请私聊未送达 verificationId=%s errorType=%s", data["id"], type(err).__name__)
    await api_client.join_request("delivery", delivery)


async def handle_join_request_confirm(update: Update, context: ContextTypes.DEFAULT_TYPE) -> None:
    """普通网页验证后，由 API 同时核验实际点击人、申请批次和私聊消息。"""
    query = update.callback_query
    if query is None or query.from_user is None:
        return
    verification_id = (query.data or "")[len(JOIN_CONFIRM_PREFIX):]
    if query.message is None or query.message.chat.type != "private" or not verification_id:
        await query.answer("请在原私聊中确认入群。", show_alert=True)
        return
    result = await api_client.join_request("confirm", {
        "id": verification_id, "telegramUserId": query.from_user.id,
        "privateMessageId": query.message.message_id,
    })
    text = {
        "join_pending": "请先完成人机验证。",
        "join_approving": "正在审批，请稍候。",
        "join_approved": "入群申请已批准。",
        "join_joined": "已加入群组。",
        "join_review": "申请待群管理员核对。",
    }.get((result or {}).get("status"), "未确认入群结果，请核对原申请或联系群管理员。")
    await query.answer(text, show_alert=True)


async def apply_join_request(bot: Any, data: dict[str, Any]) -> bool:
    """核对当前群和验证开关后执行一次审批，欢迎语只由正式入群事件触发。"""
    chat_id = data.get("chatId")
    user_id = data.get("telegramUserId")
    action = data.get("action")
    if type(chat_id) is not int or chat_id >= 0 or type(user_id) is not int or user_id <= 0:
        return False
    if action not in ("approve", "decline") or not data.get("verificationId"):
        return False
    settings = await runtime_settings_service.get()
    if not settings.group_verify_enabled or chat_id != settings.group_chat_id:
        return False
    # Telegram 只按群和用户审批，调用前须再次核对操作仍属于当前申请。
    check = await api_client.join_request("check", data)
    if not check or check.get("allowed") is not True:
        return False
    decide = bot.approve_chat_join_request if action == "approve" else bot.decline_chat_join_request
    return await decide(chat_id=chat_id, user_id=user_id)


async def _report_join_member(update: Update, bot_id: int | None, joined: bool) -> dict[str, Any] | None:
    """以真实成员事件消费申请或结束本次入群，附上公开地址与审批链接两种证据。"""
    change = update.chat_member
    return await api_client.join_request("member", {
        "chatId": change.chat.id, "telegramUserId": change.new_chat_member.user.id,
        "updateId": update.update_id, "eventAt": int(change.date.timestamp()), "joined": joined,
        "viaJoinRequest": getattr(change, "via_join_request", None) is True
        or getattr(getattr(change, "invite_link", None), "creates_join_request", None) is True,
        "actorTelegramId": change.from_user.id if change.from_user else 0,
        "actorIsBot": change.from_user is not None and change.from_user.id == bot_id,
    })


async def handle_group_chat_member(update: Update, context: ContextTypes.DEFAULT_TYPE) -> None:
    """监听目标群 chat_member 变更：处理新成员入群验证、待验证退群、原生封禁/解封同步。"""
    chat_member = update.chat_member
    if chat_member is None:
        return
    settings = await runtime_settings_service.get()
    if settings.group_chat_id is None or chat_member.chat.id != settings.group_chat_id:
        return

    old_status = chat_member.old_chat_member.status
    new_status = chat_member.new_chat_member.status
    target = chat_member.new_chat_member.user
    if target is None or target.is_bot:
        return

    chat_id = chat_member.chat.id
    logger.info(
        "群成员状态变更 chatId=%s userId=%s oldStatus=%s oldIsMember=%s newStatus=%s newIsMember=%s",
        chat_id,
        target.id,
        old_status,
        getattr(chat_member.old_chat_member, "is_member", None),
        new_status,
        getattr(chat_member.new_chat_member, "is_member", None),
    )

    was_outside = old_status in (ChatMember.LEFT, ChatMember.BANNED) or (
        old_status == ChatMember.RESTRICTED and not getattr(chat_member.old_chat_member, "is_member", True)
    )
    is_outside = new_status in (ChatMember.LEFT, ChatMember.BANNED) or (
        new_status == ChatMember.RESTRICTED and not getattr(chat_member.new_chat_member, "is_member", True)
    )
    bot_id = getattr(context.bot, "id", None)
    if is_outside and (not was_outside or new_status == ChatMember.BANNED):
        await _report_join_member(update, bot_id, joined=False)

    # 1) 捕获 Telegram 原生封禁 / 解封同步到封禁名单表。
    if old_status != ChatMember.BANNED and new_status == ChatMember.BANNED:
        actor = chat_member.from_user
        if actor is None or actor.id != bot_id:
            await api_client.record_group_ban(
                chat_id=chat_id,
                telegram_user_id=target.id,
                username=_username(target),
                display_name=_display_name(target),
                source="telegram_native",
                reason="群管理员在 Telegram 客户端封禁",
                operator_telegram_id=actor.id if actor else None,
                operator_name=_display_name(actor) if actor else "群管理员",
            )
        return

    if old_status == ChatMember.BANNED and new_status != ChatMember.BANNED:
        actor = chat_member.from_user
        if actor is None or actor.id != bot_id:
            await api_client.mark_group_unbanned(
                chat_id=chat_id,
                telegram_user_id=target.id,
                admin_telegram_id=actor.id if actor else None,
                unbanned_by=_display_name(actor) if actor else "群管理员",
            )
        if is_outside:
            return

    # 2) 待验证期间提前退群，清理群内验证提示消息并标记 left。
    if old_status in (ChatMember.MEMBER, ChatMember.RESTRICTED) and new_status == ChatMember.LEFT:
        if settings.group_verify_enabled:
            res = await api_client.resolve_group_verification(
                status="left",
                chat_id=chat_id,
                telegram_user_id=target.id,
            )
            data = (res or {}).get("data") if isinstance(res, dict) else None
            if isinstance(data, dict) and data.get("promptMessageId"):
                try:
                    await context.bot.delete_message(chat_id=chat_id, message_id=int(data["promptMessageId"]))
                except Exception:
                    pass
        return

    # 3) 新成员加入目标群：开启入群验证时先禁言并下发网页验证引导。
    if not was_outside or is_outside:
        return
    if not settings.group_verify_enabled:
        return
    decision = await _report_join_member(update, bot_id, joined=True)
    if decision and decision.get("skipVerification") is True:
        if decision.get("welcome") is True:
            await _send_welcome_after_verify(context.bot, chat_id, _display_name(target))
        return
    if new_status not in (ChatMember.MEMBER, ChatMember.RESTRICTED):
        return
    if await _is_group_or_bot_admin(context.bot, chat_id, target.id):
        return
    if settings.group_verify_skip_premium and getattr(target, "is_premium", None) is True:
        logger.info("Premium 用户免入群验证 chatId=%s userId=%s", chat_id, target.id)
        await _send_welcome_after_verify(context.bot, chat_id, _display_name(target))
        return

    try:
        await context.bot.restrict_chat_member(
            chat_id=chat_id,
            user_id=target.id,
            permissions=_muted_permissions,
        )
    except Exception as err:
        logger.warning("新成员禁言失败，请检查 Bot 管理员权限 chatId=%s userId=%s err=%s", chat_id, target.id, err)
        return

    created = await api_client.create_group_verification(
        chat_id=chat_id,
        event_at=int(chat_member.date.timestamp()),
        update_id=update.update_id,
        telegram_user_id=target.id,
        username=_username(target),
        display_name=_display_name(target),
    )
    data = (created or {}).get("data") if isinstance(created, dict) else None
    if not isinstance(data, dict) or not data.get("token"):
        logger.warning("创建入群验证记录失败 chatId=%s userId=%s", chat_id, target.id)
        await _restore_member_permissions(context.bot, chat_id, target.id)
        return

    for old_msg_id in data.get("supersededMessageIds") or []:
        try:
            await context.bot.delete_message(chat_id=chat_id, message_id=int(old_msg_id))
        except Exception:
            pass

    bot_username = await _resolve_bot_username(context.bot)
    verify_deep_link = f"https://t.me/{bot_username}?start=verify_{data['token']}" if bot_username else ""
    timeout_seconds = int(data.get("timeoutSeconds") or 120)
    verification_id = str(data["id"])

    mention = f'<a href="tg://user?id={target.id}">{escape(_display_name(target))}</a>'
    text = (
        f"👋 欢迎 {mention} 加入本群！\n\n"
        f"请在 <b>{timeout_seconds} 秒</b> 内完成人机验证，验证通过后自动解除发言限制。"
    )
    rows: list[list[InlineKeyboardButton]] = []
    if verify_deep_link:
        rows.append([InlineKeyboardButton("🛡️ 人机验证", url=verify_deep_link)])
    rows.append([
        InlineKeyboardButton("✅ 放行", callback_data=f"{GROUP_VERIFY_APPROVE_PREFIX}{verification_id}"),
        InlineKeyboardButton("🚫 封禁", callback_data=f"{GROUP_VERIFY_BAN_PREFIX}{verification_id}"),
    ])

    try:
        sent = await context.bot.send_message(
            chat_id=chat_id,
            text=text,
            parse_mode="HTML",
            reply_markup=InlineKeyboardMarkup(rows),
        )
    except Exception as err:
        logger.warning("发送入群验证提示失败 chatId=%s userId=%s err=%s", chat_id, target.id, err)
        # 成员看不到验证入口，放行并结束验证单，避免到期被当作未验证处置
        await _restore_member_permissions(context.bot, chat_id, target.id)
        resolved = await api_client.resolve_group_verification(status="manual_passed", verification_id=verification_id)
        if not isinstance(resolved, dict) or not isinstance(resolved.get("data"), dict):
            logger.warning("结束入群验证记录失败 chatId=%s userId=%s verificationId=%s", chat_id, target.id, verification_id)
        return

    # 重复绑定同一提示消息是幂等的，失败时保留成员的网页验证入口。
    for _ in range(2):
        try:
            result = await api_client.attach_group_verification_message(verification_id, sent.message_id)
            response = result.get("data") if isinstance(result, dict) else None
            if isinstance(response, dict) and response.get("ok") is True:
                return
            failure = result.get("status", "invalid_response") if isinstance(result, dict) else "no_response"
        except Exception as err:
            failure = type(err).__name__
    logger.warning("回填入群验证提示消息失败 verificationId=%s attempts=2 failure=%s", verification_id, failure)


async def handle_start_group_verify(update: Update, context: ContextTypes.DEFAULT_TYPE, token: str) -> None:
    """处理私聊 /start verify_<token>：核对本人身份后下发网页验证入口按钮。"""
    del context
    message = update.message
    if message is None or message.from_user is None:
        return

    resp = await api_client.lookup_group_verification(token)
    if resp is None:
        await message.reply_text("❌ 验证服务暂时不可用，请稍后重试")
        return
    if "error" in resp:
        await message.reply_text(f"❌ {escape(str(resp['error']))}", parse_mode="HTML")
        return

    data = resp.get("data") if isinstance(resp.get("data"), dict) else {}
    if int(data.get("telegramUserId") or 0) != message.from_user.id:
        await message.reply_text("⚠️ 该验证链接仅限入群本人使用。")
        return
    if data.get("source") == "join_request" or data.get("status") != "pending":
        await message.reply_text("ℹ️ 该验证已处理或已过期。")
        return

    base_url, use_web_app = await _resolve_verify_base_url()
    if not base_url:
        await message.reply_text("⚠️ 管理员尚未配置公开访问域名，请联系群管理员手动放行。")
        return

    verify_url = f"{base_url}/verify-group?token={token}"
    if use_web_app:
        button = InlineKeyboardButton("🛡️ 打开人机验证", web_app=WebAppInfo(url=verify_url))
    else:
        button = InlineKeyboardButton("🛡️ 打开人机验证网页", url=verify_url)

    await message.reply_text(
        "请点击下方按钮完成 Cloudflare Turnstile 人机验证，通过后群内将自动解除禁言：",
        reply_markup=InlineKeyboardMarkup([[button]]),
    )


async def _verification_operator_only(bot: Any, query: Any, action: str) -> bool | None:
    """每次点击复核群范围和操作者，拒绝返回 None，运营目标限制交给 API 复核。"""
    chat_id = query.message.chat_id
    actor = query.from_user.id
    if chat_id == (await runtime_settings_service.get()).group_chat_id:
        if await _is_group_or_bot_admin(bot, chat_id, actor):
            return False
        if await _operator_can_moderate(chat_id, actor):
            return True
    await api_client.report_action_denied(actor, action)
    await query.answer("仅群管理员或获授权的运营可执行此操作", show_alert=True)
    return None


async def _confirm_verification_ban(key: tuple[int, int, int, str], query: Any) -> bool:
    """提示送达后才允许新点击确认，同一回调重投不能确认或续期。"""
    now = time.monotonic()
    pending = _ban_confirmations.get(key)
    if pending and pending[0] > now and pending[1] != query.id:
        del _ban_confirmations[key]
        return True

    await query.answer(f"请在 {_BAN_CONFIRM_SECONDS} 秒内再次点击确认永久封禁", show_alert=True)
    now = time.monotonic()
    while _ban_confirmations:
        oldest = next(iter(_ban_confirmations))
        if _ban_confirmations[oldest][0] > now:
            break
        del _ban_confirmations[oldest]
    if key not in _ban_confirmations:
        if len(_ban_confirmations) >= 1024:
            del _ban_confirmations[next(iter(_ban_confirmations))]
        _ban_confirmations[key] = (now + _BAN_CONFIRM_SECONDS, query.id)
    return False


async def handle_group_verify_ban_callback(update: Update, context: ContextTypes.DEFAULT_TYPE) -> None:
    """同一人须在同一条验证提示上二次确认，按钮布局对其他成员保持不变。"""
    query = update.callback_query
    if query is None or query.from_user is None or query.message is None:
        return
    chat_id = query.message.chat_id
    verification_id = (query.data or "")[len(GROUP_VERIFY_BAN_PREFIX):].strip()
    if not verification_id or not query.id:
        await query.answer("无效的验证单", show_alert=True)
        return
    key = (query.from_user.id, chat_id, query.message.message_id, verification_id)
    operator_only = await _verification_operator_only(context.bot, query, "telegram.verification.ban")
    if operator_only is None:
        _ban_confirmations.pop(key, None)
        return

    if not await _confirm_verification_ban(key, query):
        return

    res = await api_client.ban_group_verification(
        verification_id=verification_id, chat_id=chat_id, prompt_message_id=query.message.message_id,
        admin_telegram_id=query.from_user.id, operator_only=operator_only, operator_name=_display_name(query.from_user),
    )
    data = (res or {}).get("data")
    if not isinstance(data, dict) or data.get("updated") is not True:
        status = (res or {}).get("status")
        logger.warning("入群封禁未确认成功 status=%s", status)
        error = {409: "验证单已失效或已处理", 403: "无权封禁该成员"}.get(status, "未确认封禁成功，请核对群成员状态")
        await query.answer(error, show_alert=True)
        return
    try:
        await query.message.delete()
    except Exception as err:
        logger.warning("封禁后清理入群提示失败 errorType=%s", type(err).__name__)
    await query.answer("已永久封禁该成员")


async def handle_group_verify_approve_callback(update: Update, context: ContextTypes.DEFAULT_TYPE) -> None:
    """处理群内验证提示消息上的「放行」按钮。"""
    query = update.callback_query
    if query is None or query.from_user is None or query.message is None:
        return
    chat_id = query.message.chat_id
    operator_only = await _verification_operator_only(context.bot, query, "telegram.verification.approve")
    if operator_only is None:
        return

    verification_id = (query.data or "")[len(GROUP_VERIFY_APPROVE_PREFIX):].strip()
    if not verification_id:
        await query.answer("无效的验证单", show_alert=True)
        return

    res = await api_client.resolve_group_verification(
        status="manual_passed",
        verification_id=verification_id,
        chat_id=chat_id,
        prompt_message_id=query.message.message_id,
        resolved_by_telegram_id=query.from_user.id,
        operator_only=operator_only,
    )
    data = (res or {}).get("data") if isinstance(res, dict) else None
    if (isinstance(res, dict) and res.get("status") == 409) or (isinstance(data, dict) and data.get("updated") is not True):
        await query.answer("验证单已失效或已处理", show_alert=True)
        return
    if not isinstance(data, dict):
        await query.answer("放行失败，请稍后重试", show_alert=True)
        return

    target_user_id = int(data.get("telegramUserId") or 0)
    if target_user_id:
        try:
            await context.bot.restrict_chat_member(
                chat_id=chat_id,
                user_id=target_user_id,
                permissions=_restored_permissions,
            )
        except Exception as err:
            logger.warning("管理员放行解禁失败 errorType=%s", type(err).__name__)
            await api_client.report_group_action_failure(query.from_user.id, target_user_id, "verify")

    try:
        await query.message.delete()
    except Exception:
        pass
    await query.answer("已放行该成员")

    await _send_welcome_after_verify(context.bot, chat_id, str(data.get("displayName") or "新成员"))


async def handle_group_keyword_message(update: Update, context: ContextTypes.DEFAULT_TYPE) -> None:
    """监听目标群普通文本消息，按优先级匹配关键词规则并自动回复。"""
    message = update.message
    if message is None or message.from_user is None or message.from_user.is_bot:
        return
    if message.chat.type not in ("group", "supergroup"):
        return

    settings = await runtime_settings_service.get()
    if settings.group_chat_id is None or message.chat_id != settings.group_chat_id:
        return

    text = (message.text or "").strip()
    if not text or text.startswith("/"):
        return

    rules = await keyword_rules_cache.get_rules()
    for rule in rules:
        if not rule.get("enabled", True):
            continue
        if not match_keyword_rule(text, rule):
            continue

        rule_id = str(rule.get("id") or "")
        cooldown = int(rule.get("cooldownSeconds") or 0)
        if not keyword_rules_cache.allow_and_mark_cooldown(message.chat_id, message.from_user.id, rule_id, cooldown):
            return

        reply_markup = None
        raw_buttons = rule.get("replyButtons") or []
        if isinstance(raw_buttons, list) and raw_buttons:
            rows = [
                [InlineKeyboardButton(str(btn["text"]), url=str(btn["url"]))]
                for btn in raw_buttons
                if isinstance(btn, dict) and btn.get("text") and btn.get("url")
            ]
            if rows:
                reply_markup = InlineKeyboardMarkup(rows)

        try:
            sent = await message.reply_text(
                str(rule.get("replyText") or ""),
                parse_mode="HTML",
                reply_markup=reply_markup,
            )
            delete_after = int(rule.get("deleteAfterSeconds") or 0)
            if delete_after > 0:
                # 到期同时删除用户触发消息与 Bot 回复
                asyncio.create_task(_delete_later(context.bot, message.chat_id, message.message_id, delete_after))
                asyncio.create_task(_delete_later(context.bot, sent.chat_id, sent.message_id, delete_after))
        except Exception as err:
            logger.warning("关键词自动回复失败 chatId=%s ruleId=%s err=%s", message.chat_id, rule_id, err)
        return


async def _command_actor(bot: Any, message: Any, target: int, action: str) -> tuple[str, bool] | None:
    """在已配置群内解析命令操作者名称和运营限制，代发消息不得借用个人权限。"""
    actor = message.from_user.id
    sender = getattr(message, "sender_chat", None)
    if sender is not None or actor == ANONYMOUS_ADMIN_ID:
        if actor == ANONYMOUS_ADMIN_ID and sender is not None and sender.id == message.chat_id:
            return "群匿名管理员", False
    elif await _is_group_or_bot_admin(bot, message.chat_id, actor):
        return _display_name(message.from_user), False
    elif await _operator_can_moderate(message.chat_id, actor, target):
        return _display_name(message.from_user), True

    await api_client.report_action_denied(actor, action)
    await message.reply_text("⚠️ 仅群管理员或获授权的运营可执行此操作")
    return None


async def handle_ban_command(update: Update, context: ContextTypes.DEFAULT_TYPE) -> None:
    """处理群内 /ban [时长] [原因] 或 /ban <user_id> [时长] [原因]。"""
    message = update.message
    if message is None or message.from_user is None:
        return
    if message.chat.type not in ("group", "supergroup"):
        await message.reply_text("⚠️ 请在群聊中使用此命令")
        return

    settings = await runtime_settings_service.get()
    if settings.group_chat_id is None or message.chat_id != settings.group_chat_id:
        return

    chat_id = message.chat_id
    args = list(context.args or [])
    target_user_id: Optional[int] = None
    target_username = ""
    target_display_name = ""
    reply_msg = message.reply_to_message

    if reply_msg is not None and reply_msg.from_user is not None:
        target_user_id = reply_msg.from_user.id
        target_username = _username(reply_msg.from_user)
        target_display_name = _display_name(reply_msg.from_user)
    elif args and args[0].lstrip("-").isdigit():
        target_user_id = int(args.pop(0))
        target_display_name = str(target_user_id)
    else:
        await message.reply_text("用法：回复违规消息发送 <code>/ban [时长] [原因]</code>，或 <code>/ban &lt;user_id&gt; [时长] [原因]</code>", parse_mode="HTML")
        return

    actor = await _command_actor(context.bot, message, target_user_id, "telegram.ban")
    if actor is None:
        return
    operator_name, operator_only = actor
    if await _is_protected_group_member(context.bot, chat_id, target_user_id):
        await api_client.report_action_denied(message.from_user.id, "telegram.ban")
        await message.reply_text("⚠️ 不能封禁群主、群管理员或 Bot 自身")
        return

    duration_seconds: Optional[int] = None
    if args:
        parsed = parse_ban_duration_seconds(args[0])
        if parsed is not None:
            duration_seconds = parsed
            args.pop(0)
    reason = " ".join(args).strip()

    until_date: Optional[datetime] = None
    expires_at_iso: Optional[str] = None
    if duration_seconds is not None:
        until_date = datetime.now(timezone.utc) + timedelta(seconds=duration_seconds)
        expires_at_iso = until_date.isoformat()

    try:
        await context.bot.ban_chat_member(
            chat_id=chat_id,
            user_id=target_user_id,
            until_date=until_date,
        )
    except Exception as err:
        logger.warning("执行 /ban 失败 errorType=%s", type(err).__name__)
        await api_client.report_group_action_failure(message.from_user.id, target_user_id, "ban")
        await message.reply_text("❌ 封禁失败，请确认 Bot 具备「封禁用户」权限")
        return

    if reply_msg is not None:
        try:
            await context.bot.delete_message(chat_id=chat_id, message_id=reply_msg.message_id)
        except Exception:
            pass

    visible_id = _visible_target_id(target_user_id, operator_only)
    if target_display_name == str(target_user_id):
        target_display_name = visible_id
    rec = await api_client.record_group_ban(
        chat_id=chat_id,
        telegram_user_id=target_user_id,
        username=target_username,
        display_name=target_display_name,
        source="command",
        reason=reason,
        operator_telegram_id=message.from_user.id,
        operator_only=operator_only,
        operator_name=operator_name,
        expires_at=expires_at_iso,
    )
    ban_id = str(((rec or {}).get("data") or {}).get("id") or "")

    duration_label = f"{duration_seconds // 60} 分钟" if duration_seconds else "永久"
    reason_line = f"\n原因：{escape(reason)}" if reason else ""
    reply_markup = None
    if ban_id:
        reply_markup = InlineKeyboardMarkup(
            [[InlineKeyboardButton("🔓 解除封禁", callback_data=f"{GROUP_BAN_UNBAN_PREFIX}{ban_id}")]]
        )

    sent = await message.reply_text(
        f"🚫 已封禁 <b>{escape(target_display_name)}</b>（<code>{visible_id}</code>）\n时长：{duration_label}{reason_line}",
        parse_mode="HTML",
        reply_markup=reply_markup,
    )
    asyncio.create_task(_delete_later(context.bot, chat_id, message.message_id, 15))
    asyncio.create_task(_delete_later(context.bot, sent.chat_id, sent.message_id, 60))


async def handle_unban_command(update: Update, context: ContextTypes.DEFAULT_TYPE) -> None:
    """处理群内 /unban（回复消息或 /unban <user_id>）。"""
    message = update.message
    if message is None or message.from_user is None:
        return
    if message.chat.type not in ("group", "supergroup"):
        await message.reply_text("⚠️ 请在群聊中使用此命令")
        return

    settings = await runtime_settings_service.get()
    if settings.group_chat_id is None or message.chat_id != settings.group_chat_id:
        return

    chat_id = message.chat_id
    args = list(context.args or [])
    target_user_id: Optional[int] = None
    if message.reply_to_message is not None and message.reply_to_message.from_user is not None:
        target_user_id = message.reply_to_message.from_user.id
    elif args and args[0].lstrip("-").isdigit():
        target_user_id = int(args[0])
    else:
        await message.reply_text("用法：回复消息发送 <code>/unban</code> 或 <code>/unban &lt;user_id&gt;</code>", parse_mode="HTML")
        return

    actor = await _command_actor(context.bot, message, target_user_id, "telegram.unban")
    if actor is None:
        return
    operator_name, operator_only = actor
    try:
        await context.bot.unban_chat_member(
            chat_id=chat_id,
            user_id=target_user_id,
            only_if_banned=True,
        )
    except Exception as err:
        logger.warning("执行 /unban 失败 errorType=%s", type(err).__name__)
        await api_client.report_group_action_failure(message.from_user.id, target_user_id, "unban")
        await message.reply_text("❌ 解封失败，请确认 Bot 具备管理员权限")
        return

    await api_client.mark_group_unbanned(
        chat_id=chat_id,
        telegram_user_id=target_user_id,
        unbanned_by=operator_name,
        admin_telegram_id=message.from_user.id,
        operator_only=operator_only,
    )
    visible_id = _visible_target_id(target_user_id, operator_only)
    sent = await message.reply_text(f"✅ 已将 <code>{visible_id}</code> 移出群黑名单", parse_mode="HTML")
    asyncio.create_task(_delete_later(context.bot, chat_id, message.message_id, 15))
    asyncio.create_task(_delete_later(context.bot, sent.chat_id, sent.message_id, 30))


async def handle_group_ban_unban_callback(update: Update, context: ContextTypes.DEFAULT_TYPE) -> None:
    """处理封禁回执消息上的「解除封禁」快捷按钮。"""
    query = update.callback_query
    if query is None or query.from_user is None or query.message is None:
        return

    chat_id = query.message.chat_id
    operator_only = not await _is_group_or_bot_admin(context.bot, chat_id, query.from_user.id)
    if operator_only and not await _operator_can_moderate(chat_id, query.from_user.id):
        await api_client.report_action_denied(query.from_user.id, "telegram.unban")
        await query.answer("仅群管理员可执行此操作", show_alert=True)
        return

    ban_id = (query.data or "")[len(GROUP_BAN_UNBAN_PREFIX):].strip()
    if not ban_id:
        await query.answer("无效的封禁记录", show_alert=True)
        return

    res = await api_client.lookup_group_ban(ban_id)
    data = (res or {}).get("data") if isinstance(res, dict) else None
    if not isinstance(data, dict) or not data.get("telegramUserId"):
        await query.answer("未找到对应封禁记录", show_alert=True)
        return

    target_user_id = int(data["telegramUserId"])
    if operator_only and not await _operator_can_moderate(chat_id, query.from_user.id, target_user_id):
        await api_client.report_action_denied(query.from_user.id, "telegram.unban", ban_id)
        await query.answer("无权解除该封禁", show_alert=True)
        return
    try:
        await context.bot.unban_chat_member(
            chat_id=chat_id,
            user_id=target_user_id,
            only_if_banned=True,
        )
    except Exception as err:
        logger.warning("快捷解封失败 errorType=%s", type(err).__name__)
        await api_client.report_group_action_failure(query.from_user.id, target_user_id, "unban")
        await query.answer("解封失败，请检查 Bot 权限", show_alert=True)
        return

    # Telegram 解封成功后才回写记录，失败时名单保持生效中，可再次点击或从后台解封。
    marked = await api_client.mark_group_unbanned(
        ban_id=ban_id, unbanned_by=_display_name(query.from_user),
        admin_telegram_id=query.from_user.id, operator_only=operator_only,
    )
    if not isinstance(marked, dict) or not isinstance(marked.get("data"), dict):
        logger.warning("快捷解封已生效但回写记录失败 chatId=%s userId=%s banId=%s", chat_id, target_user_id, ban_id)

    try:
        visible_id = _visible_target_id(target_user_id, operator_only)
        await query.edit_message_text(
            f"✅ 管理员已解除对 <code>{visible_id}</code> 的封禁",
            parse_mode="HTML",
        )
    except Exception:
        pass
    await query.answer("已解除封禁")


async def apply_group_verify_pass(bot: Any, data: dict[str, Any]) -> None:
    """由 Go API 回调触发：网页验证通过后解除禁言、删除验证消息并顺延发欢迎语。"""
    chat_id = int(data["chatId"])
    user_id = int(data["telegramUserId"])
    display_name = str(data.get("displayName") or "新成员")
    prompt_message_id = data.get("promptMessageId")

    await bot.restrict_chat_member(
        chat_id=chat_id,
        user_id=user_id,
        permissions=_restored_permissions,
    )
    if prompt_message_id:
        try:
            await bot.delete_message(chat_id=chat_id, message_id=int(prompt_message_id))
        except Exception:
            pass
    await _send_welcome_after_verify(bot, chat_id, display_name)


async def apply_group_verify_ban(bot: Any, data: dict[str, Any]) -> bool:
    """只封禁目标群中仍在群的普通或受限成员，查不到身份时终止操作。"""
    chat_id = data.get("chatId")
    target = data.get("telegramUserId")
    if type(chat_id) is not int or chat_id != (await runtime_settings_service.get()).group_chat_id:
        return False
    if type(target) is not int or target <= 0 or target == bot.id:
        return False
    member = await bot.get_chat_member(chat_id=chat_id, user_id=target)
    if member.status != ChatMember.MEMBER and not (member.status == ChatMember.RESTRICTED and member.is_member):
        return False
    return await bot.ban_chat_member(chat_id=chat_id, user_id=target)


async def apply_group_verify_expire(bot: Any, data: dict[str, Any]) -> bool:
    """清理超时验证单，返回是否已有封禁，避免 API 将原封禁登记为超时处置。"""
    chat_id = int(data["chatId"])
    user_id = int(data["telegramUserId"])
    action = str(data.get("action") or "kick").lower()
    ban_seconds = int(data.get("banSeconds") or 0)
    prompt_message_id = data.get("promptMessageId")

    # 管理员可能已成功封禁但回执丢失，查询异常交给超时任务重试。
    member = await bot.get_chat_member(chat_id=chat_id, user_id=user_id)
    already_banned = member.status == ChatMember.BANNED
    if not already_banned:
        # 移出后立即解封，解封失败也只会短时限制重新加入。
        duration = ban_seconds if action == "ban" else 60
        until_date = datetime.now(timezone.utc) + timedelta(seconds=duration) if duration > 0 else None
        await bot.ban_chat_member(chat_id=chat_id, user_id=user_id, until_date=until_date)
        if action != "ban":
            await bot.unban_chat_member(chat_id=chat_id, user_id=user_id, only_if_banned=True)

    if prompt_message_id:
        try:
            await bot.delete_message(chat_id=chat_id, message_id=int(prompt_message_id))
        except Exception:
            pass
    return already_banned


async def apply_group_ban_unban(bot: Any, data: dict[str, Any]) -> None:
    """由 Web 管理后台触发：执行 unban_chat_member(only_if_banned=True)。"""
    chat_id = int(data["chatId"])
    user_id = int(data["telegramUserId"])
    await bot.unban_chat_member(chat_id=chat_id, user_id=user_id, only_if_banned=True)
