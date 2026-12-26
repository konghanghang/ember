import asyncio
import base64
import hashlib
import logging
import secrets
import time
from html import escape
from typing import Any, Awaitable, Callable

from telegram import InlineKeyboardButton, InlineKeyboardMarkup, InputMediaPhoto, LinkPreviewOptions, Update
from telegram.ext import ContextTypes

from app.bot_admin import is_bot_admin, is_subscription_approval_admin
from app.clients import api_client
from app.config import (
    TMDB_IMAGE_BASE,
    TMDB_IMAGE_BASE_W500,
    TMDB_NO_POSTER_URL,
)
from app.formatters.message_formatter import (
    clamp_telegram_html,
    format_account_info,
    format_auto_approved_subscription_message,
    format_bind_success,
    format_expiry_reminder_message,
    format_help_message,
    format_media_stats,
    format_payment_message,
    format_ranking_message,
    format_registration_message,
    format_redeem_success,
    format_result_message,
    format_retention_reminder_message,
    format_search_detail,
    format_search_results,
    format_start_menu,
    format_subscription_message,
    format_subscription_result_message,
    format_user_disabled_message,
    make_expiry_reminder_keyboard,
    make_main_menu_keyboard,
    make_menu_back_keyboard,
    make_movie_detail_keyboard,
    make_retention_reminder_keyboard,
    make_tv_confirm_keyboard,
    make_tv_season_keyboard,
)
from app.handlers.admin_ops_handler import try_handle_emby_access_reason
from app.handlers.resource_submission import try_handle_submission
from app.handlers.search_cache import (
    SearchSession,
    delete_session,
    get_session,
    set_session,
)
from app.handlers.self_service_handler import (
    render_menu_self_service,
    try_handle_pending_resubmit,
)
from app.menu_sync import (
    force_chat_member_menu_cleanup,
    force_group_menu_sync,
    is_menu_refresh_allowed,
)
from app.runtime_settings import runtime_settings_service

logger = logging.getLogger(__name__)

WELCOME_MESSAGE_NAMES_PLACEHOLDER = "{names}"
WELCOME_MESSAGE_NOTIFY_LINK_PLACEHOLDER = "{notifyGroupLink}"
SUBSCRIPTION_APPROVAL_SEND_CONCURRENCY = 4
SUBSCRIPTION_ADMIN_SYNC_CONCURRENCY = 4
TELEGRAM_CALLBACK_DATA_LIMIT = 64
LIBRARY_CALLBACK_PREFIX = "lib:toggle:"
LIBRARY_DISABLE_CONFIRM_PREFIX = "lib:confirm:"
LIBRARY_DISABLE_CANCEL_CALLBACK = "lib:cancel"
LIBRARY_RESET_CALLBACK = "lib:reset"
LIBRARY_ORDER_OPEN_CALLBACK = "lib:order"
LIBRARY_ORDER_BACK_CALLBACK = "lib:order:back"
LIBRARY_ORDER_NOOP_CALLBACK = "lib:order:noop"
LIBRARY_ORDER_MOVE_PREFIX = "lib:order:mv:"
LIBRARY_ORDER_UNAVAILABLE_TEXT = "媒体库顺序暂不可用，请稍后重试"
LIBRARY_ORDER_CHANGED_TEXT = "媒体库已变化，请重新打开 /libraries"
LIBRARY_TOKEN_TTL_SECONDS = 900
LIBRARY_PANEL_DELETE_DELAY_SECONDS = 300
_library_token_map: dict[str, tuple[str, float]] = {}


def _private_only_tip() -> str:
    return "⚠️ 请在私聊中使用此命令"


def _group_only_tip() -> str:
    return "⚠️ 请在群聊中使用此命令"


def _extract_message_html(message) -> str:
    if message is None:
        return ""

    # 编辑审批消息时要保留原有 HTML 实体，否则 TMDB 链接会在改写后退化成纯文本。
    for attr in ("text_html", "caption_html"):
        value = getattr(message, attr, None)
        if isinstance(value, str) and value.strip() != "":
            return value

    for attr in ("text", "caption"):
        value = getattr(message, attr, None)
        if isinstance(value, str) and value.strip() != "":
            return escape(value)

    return ""


def _sent_message_chat_id(message, fallback: int) -> int:
    chat_id = getattr(message, "chat_id", None)
    if isinstance(chat_id, int):
        return chat_id
    chat = getattr(message, "chat", None)
    chat_id = getattr(chat, "id", None)
    return chat_id if isinstance(chat_id, int) else fallback


def _classify_edit_failure(err: Exception) -> str:
    message = str(err).lower()
    if "message is not modified" in message:
        return "sent"
    if "message to edit not found" in message or "message to delete not found" in message:
        return "deleted"
    return "edit_failed"


def _render_welcome_message(template: str, names: str, notify_group_link: str) -> str:
    return (
        template.replace(WELCOME_MESSAGE_NAMES_PLACEHOLDER, names)
        .replace(WELCOME_MESSAGE_NOTIFY_LINK_PLACEHOLDER, notify_group_link)
        .strip()
    )


def _format_command_help(title: str, command: str, example: str, steps: list[str] | None = None, note: str | None = None) -> str:
    lines = [
        f"❌ <b>{escape(title)}</b>",
        "",
        "正确用法：",
        f"<code>{escape(command)}</code>",
        "",
        "示例：",
        f"<code>{escape(example)}</code>",
    ]

    if steps:
        lines.extend(["", "操作步骤："])
        for index, step in enumerate(steps, start=1):
            lines.append(f"{index}. {escape(step)}")

    if note:
        lines.extend(["", escape(note)])

    return "\n".join(lines)


def _unwrap_payload_data(payload: dict[str, Any]) -> dict[str, Any]:
    """兼容 Internal API 返回裸 DTO 或 {data: DTO} 两种外层格式。"""
    data = payload.get("data")
    return data if isinstance(data, dict) else payload


def _cleanup_library_tokens(now: float | None = None) -> None:
    """清理过期 callback 短 token，避免长 libraryId 映射在 Bot 进程内无界增长。"""
    current = time.monotonic() if now is None else now
    expired = [token for token, (_library_id, expires_at) in _library_token_map.items() if expires_at <= current]
    for token in expired:
        _library_token_map.pop(token, None)


def _encode_library_token(library_id: str, prefix: str = LIBRARY_CALLBACK_PREFIX) -> str:
    """把 libraryId 编码进 Telegram callbackData，超长时降级为带 TTL 的短 token。"""
    raw_token = base64.urlsafe_b64encode(library_id.encode("utf-8")).decode("ascii").rstrip("=")
    callback_data = f"{prefix}{raw_token}"
    if len(callback_data.encode("utf-8")) <= TELEGRAM_CALLBACK_DATA_LIMIT:
        return raw_token

    _cleanup_library_tokens()
    token = secrets.token_urlsafe(8)
    _library_token_map[token] = (library_id, time.monotonic() + LIBRARY_TOKEN_TTL_SECONDS)
    return token


def _decode_library_token(token: str) -> str | None:
    """从 callback token 还原 libraryId，短 token 过期或 base64 非法时返回 None。"""
    _cleanup_library_tokens()
    mapped = _library_token_map.get(token)
    if mapped is not None:
        return mapped[0]

    padding = "=" * (-len(token) % 4)
    try:
        return base64.urlsafe_b64decode(f"{token}{padding}".encode("ascii")).decode("utf-8")
    except Exception:
        return None


def _library_sync_hint(status: str) -> str:
    if status == "synced":
        return "✅ Emby 同步完成"
    if status == "pending":
        return "⏳ 本地已保存，等待同步到 Emby"
    if status == "failed":
        return "⚠️ Emby 同步失败，请联系管理员处理"
    return "ℹ️ Emby 同步状态未知"


def _find_library_setting(settings: dict[str, Any], library_id: str) -> dict[str, Any] | None:
    """从媒体库设置 DTO 中按 libraryId 找到当前库配置，DTO 异常时返回 None。"""
    libraries = settings.get("libraries", [])
    if not isinstance(libraries, list):
        return None

    for item in libraries:
        if isinstance(item, dict) and str(item.get("id") or "").strip() == library_id:
            return item
    return None


def _is_disabling_last_library(settings: dict[str, Any], library_id: str) -> bool:
    """判断本次点击是否会关闭最后一个已启用媒体库。"""
    library = _find_library_setting(settings, library_id)
    if library is None or not bool(library.get("enabled", False)):
        return False

    enabled_count = int(settings.get("enabledCount", 0) or 0)
    return enabled_count == 1


def _library_label(item: dict[str, Any], library_id: str) -> str:
    """仅对 API 明确标记的个人兑换库加前缀，长名称截断时保留来源。"""
    name = str(item.get("name") or library_id).strip()
    return f"个人兑换 · {name}" if item.get("inGroupTemplate") is False else name


def _format_library_settings(settings: dict[str, Any]) -> tuple[str, InlineKeyboardMarkup]:
    """渲染用户媒体库设置文本与 inline keyboard，按钮只携带后端可校验的 libraryId。"""
    libraries = settings.get("libraries", [])
    if not isinstance(libraries, list):
        libraries = []

    plan_group_name = escape(str(settings.get("planGroupName") or settings.get("planGroup") or "-"))
    customized = bool(settings.get("customized", False))
    enabled_count = int(settings.get("enabledCount", 0) or 0)
    libraries = [item for item in libraries if isinstance(item, dict) and str(item.get("id") or "").strip()]
    has_personal = any(item.get("inGroupTemplate") is False for item in libraries)
    default_label = "默认偏好" if has_personal else "跟随分组默认"
    sync_status = str(settings.get("policySyncStatus") or "").lower()

    lines = [
        "📚 <b>媒体库显示设置</b>",
        "",
        f"分组：<b>{plan_group_name}</b>",
        f"状态：{'自定义偏好' if customized else default_label}",
        f"已启用：<b>{enabled_count}</b> / {len(libraries)}",
        _library_sync_hint(sync_status),
    ]

    if not libraries:
        lines.extend(["", "当前分组没有可选媒体库。"])

    keyboard_rows: list[list[InlineKeyboardButton]] = []
    for item in libraries:
        library_id = str(item["id"]).strip()
        name = _library_label(item, library_id)
        enabled = bool(item.get("enabled", False))
        marker = "✅" if enabled else "⬜"
        custom_marker = " *" if customized else ""
        button_text = f"{marker} {name}"[:64 - len(custom_marker)] + custom_marker
        token = _encode_library_token(library_id)
        keyboard_rows.append(
            [InlineKeyboardButton(button_text, callback_data=f"{LIBRARY_CALLBACK_PREFIX}{token}")]
        )

    keyboard_rows.append([
        InlineKeyboardButton("↩️ 恢复默认偏好" if has_personal else "↩️ 恢复分组默认", callback_data=LIBRARY_RESET_CALLBACK),
        InlineKeyboardButton("🔀 调整顺序", callback_data=LIBRARY_ORDER_OPEN_CALLBACK),
    ])
    return "\n".join(lines), InlineKeyboardMarkup(keyboard_rows)


def _format_library_disable_confirmation(
    settings: dict[str, Any],
    library_id: str,
) -> tuple[str, InlineKeyboardMarkup]:
    """渲染关闭最后一个媒体库前的确认消息，确认后才调用后端 toggle。"""
    text, _keyboard = _format_library_settings(settings)
    library = _find_library_setting(settings, library_id) or {}
    library_name = escape(_library_label(library, library_id))
    token = _encode_library_token(library_id, LIBRARY_DISABLE_CONFIRM_PREFIX)
    keyboard = InlineKeyboardMarkup([
        [InlineKeyboardButton("确认关闭全部媒体库", callback_data=f"{LIBRARY_DISABLE_CONFIRM_PREFIX}{token}")],
        [InlineKeyboardButton("取消", callback_data=LIBRARY_DISABLE_CANCEL_CALLBACK)],
    ])
    return (
        f"{text}\n\n⚠️ 将关闭最后一个已启用媒体库：<b>{library_name}</b>。请确认是否继续。",
        keyboard,
    )


async def _edit_library_error(query, error_text: str) -> None:
    """在原媒体库消息上展示错误，并保留旧按钮，避免 Bot 端制造本地状态变化。"""
    message = query.message
    old_text = _extract_message_html(message)
    text = old_text.strip() if old_text else "📚 <b>媒体库显示设置</b>"
    text = f"{text}\n\n❌ {escape(error_text)}"
    reply_markup = getattr(message, "reply_markup", None)
    await query.edit_message_text(text=text, parse_mode="HTML", reply_markup=reply_markup)


def _library_order_items(payload: dict[str, Any]) -> list[dict[str, str]]:
    """从顺序 DTO 中提取 id/name 列表，丢弃缺少 id 的异常项，保持后端返回顺序。"""
    libraries = _unwrap_payload_data(payload).get("libraries", [])
    if not isinstance(libraries, list):
        return []

    items: list[dict[str, str]] = []
    for item in libraries:
        if not isinstance(item, dict):
            continue
        library_id = str(item.get("id") or "").strip()
        if not library_id:
            continue
        items.append({"id": library_id, "name": str(item.get("name") or library_id).strip()})
    return items


def _library_order_fingerprint(library_ids: list[str]) -> str:
    """生成顺序指纹，写进 callbackData 用于识别面板展示的顺序是否已过期。"""
    return hashlib.sha1("\x1f".join(library_ids).encode("utf-8")).hexdigest()[:8]


def _format_library_order(items: list[dict[str, str]]) -> tuple[str, InlineKeyboardMarkup]:
    """渲染媒体库顺序面板：每行 ⬆️ / 序号名称 / ⬇️，首行不可上移、末行不可下移。"""
    lines = ["🔀 <b>媒体库显示顺序</b>", ""]
    if not items:
        lines.append("当前没有可调整顺序的媒体库。")
    for index, item in enumerate(items, start=1):
        lines.append(f"{index}. {escape(item['name'])}")

    # callbackData 只携带位置下标和顺序指纹，避免 32 位 Guid 撑爆 64 字节限制
    fingerprint = _library_order_fingerprint([item["id"] for item in items])
    last_index = len(items) - 1
    keyboard_rows: list[list[InlineKeyboardButton]] = []
    for index, item in enumerate(items):
        up_button = (
            InlineKeyboardButton("⬆️", callback_data=f"{LIBRARY_ORDER_MOVE_PREFIX}u:{index}:{fingerprint}")
            if index > 0
            else InlineKeyboardButton("·", callback_data=LIBRARY_ORDER_NOOP_CALLBACK)
        )
        down_button = (
            InlineKeyboardButton("⬇️", callback_data=f"{LIBRARY_ORDER_MOVE_PREFIX}d:{index}:{fingerprint}")
            if index < last_index
            else InlineKeyboardButton("·", callback_data=LIBRARY_ORDER_NOOP_CALLBACK)
        )
        name_button = InlineKeyboardButton(f"{index + 1}. {item['name']}"[:64], callback_data=LIBRARY_ORDER_NOOP_CALLBACK)
        keyboard_rows.append([up_button, name_button, down_button])

    keyboard_rows.append([InlineKeyboardButton("↩️ 返回", callback_data=LIBRARY_ORDER_BACK_CALLBACK)])
    return "\n".join(lines), InlineKeyboardMarkup(keyboard_rows)


def _parse_library_order_move(callback_data: str) -> tuple[str, int, str] | None:
    """解析 lib:order:mv:<u|d>:<index>:<fingerprint>，格式非法时返回 None。"""
    parts = callback_data[len(LIBRARY_ORDER_MOVE_PREFIX):].split(":")
    if len(parts) != 3:
        return None
    direction, raw_index, fingerprint = parts
    if direction not in ("u", "d") or not raw_index.isdigit() or not fingerprint:
        return None
    return direction, int(raw_index), fingerprint


def _move_library_id(library_ids: list[str], index: int, direction: str) -> list[str] | None:
    """把指定位置的库与相邻项交换，越界（首项上移 / 末项下移）时返回 None。"""
    target = index - 1 if direction == "u" else index + 1
    if not (0 <= index < len(library_ids)) or not (0 <= target < len(library_ids)):
        return None
    moved = list(library_ids)
    moved[index], moved[target] = moved[target], moved[index]
    return moved


def _library_order_error_text(result: dict[str, Any] | None, *, on_write: bool) -> str:
    """把顺序接口失败映射为用户可读提示：写入 400 表示库集合已变化，503 / 无响应为暂不可用。"""
    if result is None:
        return LIBRARY_ORDER_UNAVAILABLE_TEXT
    status = result.get("status")
    if on_write and status == 400:
        return LIBRARY_ORDER_CHANGED_TEXT
    if status == 503:
        return LIBRARY_ORDER_UNAVAILABLE_TEXT
    return str(result.get("error") or "操作失败")


async def _edit_library_panel(query, text: str, keyboard: InlineKeyboardMarkup) -> None:
    """编辑媒体库面板消息；编辑失败只记日志，保证调用方仍能应答 callback。"""
    try:
        await query.edit_message_text(text=text, parse_mode="HTML", reply_markup=keyboard)
    except Exception as err:
        logger.warning(
            "媒体库面板消息编辑失败 telegramId=%s errorType=%s",
            query.from_user.id,
            type(err).__name__,
        )


async def _fail_library_order(query, error_text: str) -> None:
    """在原消息追加错误并弹窗提示，编辑失败也必须结束 callback 加载态。"""
    try:
        await _edit_library_error(query, error_text)
    except Exception as err:
        logger.warning(
            "媒体库顺序错误提示编辑失败 telegramId=%s errorType=%s",
            query.from_user.id,
            type(err).__name__,
        )
    await query.answer(f"操作失败：{error_text}", show_alert=True)


async def _call_api_and_reply(
    message,
    request_coro: Awaitable[dict[str, Any] | None],
    on_success: Callable[[dict[str, Any]], str],
) -> None:
    result = await request_coro
    if result is None:
        await message.reply_text("❌ 服务暂不可用，请稍后重试")
        return
    if "error" in result:
        await message.reply_text(f"❌ {escape(str(result['error']))}", parse_mode="HTML")
        return

    await message.reply_text(on_success(result), parse_mode="HTML")


async def _edit_search_message(
    *,
    bot,
    chat_id: int,
    message_id: int,
    prefer_media: bool,
    poster_url: str | None,
    caption: str,
    reply_markup,
    media_failure_log: str | None = None,
    final_failure_log: str | None = None,
    raise_on_failure: bool = False,
) -> bool:
    """按实际消息类型限制最终 HTML，保留媒体失败后的文本降级。"""
    media_caption = clamp_telegram_html(caption, is_caption=True)
    if prefer_media and poster_url:
        try:
            await bot.edit_message_media(
                chat_id=chat_id,
                message_id=message_id,
                media=InputMediaPhoto(
                    media=poster_url,
                    caption=media_caption,
                    parse_mode="HTML",
                ),
                reply_markup=reply_markup,
            )
            return True
        except Exception:
            if media_failure_log:
                logger.exception(media_failure_log)

    if prefer_media:
        try:
            await bot.edit_message_caption(
                chat_id=chat_id,
                message_id=message_id,
                caption=media_caption,
                parse_mode="HTML",
                reply_markup=reply_markup,
            )
            return True
        except Exception:
            pass

    try:
        await bot.edit_message_text(
            chat_id=chat_id,
            message_id=message_id,
            text=clamp_telegram_html(caption),
            parse_mode="HTML",
            reply_markup=reply_markup,
            link_preview_options=LinkPreviewOptions(is_disabled=True),
        )
        return True
    except Exception:
        if final_failure_log:
            logger.exception(final_failure_log)
        if raise_on_failure:
            raise
        return False


async def _send_subscription_notification_to_admin(
    bot,
    data: dict,
    *,
    admin_id: int,
    text: str,
    keyboard,
    poster_path: str | None,
    semaphore: asyncio.Semaphore,
) -> dict[str, Any]:
    """向单个 Telegram 审批人员发送订阅审批消息并返回投递引用。"""
    async with semaphore:
        has_photo = False
        sent = None
        if poster_path:
            poster_url = f"{TMDB_IMAGE_BASE}{poster_path}"
            try:
                sent = await bot.send_photo(
                    chat_id=admin_id,
                    photo=poster_url,
                    caption=text,
                    parse_mode="HTML",
                    reply_markup=keyboard,
                )
                has_photo = True
            except Exception:
                logger.exception(
                    "发送订阅审批海报消息失败，降级为文本消息 subscriptionId=%s adminTelegramId=%s",
                    data.get("id"),
                    admin_id,
                )

        if sent is None:
            try:
                sent = await bot.send_message(
                    chat_id=admin_id,
                    text=text,
                    parse_mode="HTML",
                    reply_markup=keyboard,
                )
            except Exception as err:
                logger.exception(
                    "发送订阅审批消息失败 subscriptionId=%s adminTelegramId=%s",
                    data.get("id"),
                    admin_id,
                )
                return {
                    "adminTelegramId": admin_id,
                    "chatId": admin_id,
                    "hasPhoto": False,
                    "deliveryStatus": "send_failed",
                    "failureReason": str(err)[:500],
                }

        return {
            "adminTelegramId": admin_id,
            "chatId": _sent_message_chat_id(sent, admin_id),
            "messageId": sent.message_id,
            "hasPhoto": has_photo,
            "deliveryStatus": "sent",
        }


async def send_subscription_notification(bot, data: dict) -> list[dict[str, Any]]:
    """并发发送订阅审批消息，并按审批人员配置顺序返回投递引用。"""
    approval_admin_ids = await runtime_settings_service.get_approval_admin_ids()
    if not approval_admin_ids:
        logger.warning("Telegram 审批人员未配置，跳过订阅通知 subscriptionId=%s", data.get("id"))
        return []

    text, keyboard = format_subscription_message(data)
    poster_path = data.get("posterPath")
    semaphore = asyncio.Semaphore(SUBSCRIPTION_APPROVAL_SEND_CONCURRENCY)
    deliveries = await asyncio.gather(
        *[
            _send_subscription_notification_to_admin(
                bot,
                data,
                admin_id=admin_id,
                text=text,
                keyboard=keyboard,
                poster_path=poster_path,
                semaphore=semaphore,
            )
            for admin_id in approval_admin_ids
        ]
    )

    return list(deliveries)


async def _send_auto_approved_subscription_notification_to_admin(
    bot,
    data: dict,
    *,
    admin_id: int,
    text: str,
    poster_path: str | None,
    semaphore: asyncio.Semaphore,
) -> None:
    """向单个管理员发送自动通过的只读订阅通知，不附带审批按钮。"""
    async with semaphore:
        if poster_path:
            poster_url = f"{TMDB_IMAGE_BASE}{poster_path}"
            try:
                await bot.send_photo(
                    chat_id=admin_id,
                    photo=poster_url,
                    caption=text,
                    parse_mode="HTML",
                )
                return
            except Exception:
                logger.exception(
                    "发送订阅自动通过海报消息失败，降级为文本消息 subscriptionId=%s adminTelegramId=%s",
                    data.get("id"),
                    admin_id,
                )

        try:
            await bot.send_message(
                chat_id=admin_id,
                text=text,
                parse_mode="HTML",
            )
        except Exception:
            logger.exception(
                "发送订阅自动通过消息失败 subscriptionId=%s adminTelegramId=%s",
                data.get("id"),
                admin_id,
            )


async def send_auto_approved_subscription_notification(bot, data: dict) -> None:
    """并发向所有审批管理员发送自动通过的只读通知。"""
    approval_admin_ids = await runtime_settings_service.get_approval_admin_ids()
    if not approval_admin_ids:
        logger.warning("Telegram 审批人员未配置，跳过自动通过通知 subscriptionId=%s", data.get("id"))
        return

    text = format_auto_approved_subscription_message(data)
    poster_path = data.get("posterPath")
    semaphore = asyncio.Semaphore(SUBSCRIPTION_APPROVAL_SEND_CONCURRENCY)
    await asyncio.gather(
        *[
            _send_auto_approved_subscription_notification_to_admin(
                bot,
                data,
                admin_id=admin_id,
                text=text,
                poster_path=poster_path,
                semaphore=semaphore,
            )
            for admin_id in approval_admin_ids
        ]
    )


async def _sync_subscription_admin_message(
    bot,
    data: dict,
    *,
    notification_id: str,
    chat_id: int,
    message_id: int,
    has_photo: bool,
    result_text: str,
    semaphore: asyncio.Semaphore,
) -> dict[str, Any]:
    """同步单条管理员审批消息到最终状态，并返回该消息的编辑结果。"""
    async with semaphore:
        try:
            if has_photo:
                await bot.edit_message_caption(
                    chat_id=chat_id,
                    message_id=message_id,
                    caption=result_text,
                    parse_mode="HTML",
                    reply_markup=None,
                )
            else:
                await bot.edit_message_text(
                    chat_id=chat_id,
                    message_id=message_id,
                    text=result_text,
                    parse_mode="HTML",
                    reply_markup=None,
                )
            return {"id": notification_id, "deliveryStatus": "sent"}
        except Exception as err:
            delivery_status = _classify_edit_failure(err)
            if delivery_status == "sent":
                logger.info(
                    "订阅审批消息已是目标状态 subscriptionId=%s notificationId=%s chatId=%s messageId=%s",
                    data.get("subscriptionId"),
                    notification_id,
                    chat_id,
                    message_id,
                )
                return {"id": notification_id, "deliveryStatus": "sent"}
            logger.exception(
                "同步订阅审批消息失败 subscriptionId=%s notificationId=%s chatId=%s messageId=%s status=%s",
                data.get("subscriptionId"),
                notification_id,
                chat_id,
                message_id,
                delivery_status,
            )
            return {
                "id": notification_id,
                "deliveryStatus": delivery_status,
                "failureReason": str(err)[:500],
            }


async def sync_subscription_admin_messages(bot, data: dict) -> list[dict[str, Any]]:
    """并发同步订阅管理员审批消息，并按输入通知顺序返回编辑结果。"""
    base_data = {
        "id": data.get("subscriptionId", ""),
        "userName": data.get("userName", ""),
        "type": data.get("type", ""),
        "name": data.get("name", ""),
        "tmdbId": data.get("tmdbId", ""),
        "season": data.get("season", 0),
        "posterPath": data.get("posterPath"),
        "note": data.get("note", ""),
    }
    original_text, _ = format_subscription_message(base_data)
    status = str(data.get("status") or "").upper()
    action = "reject" if status == "REJECTED" else "approve"
    result_text = format_result_message(original_text, action, str(data.get("rejectReason") or ""))
    semaphore = asyncio.Semaphore(SUBSCRIPTION_ADMIN_SYNC_CONCURRENCY)
    tasks = []

    for notification in data.get("notifications", []):
        notification_id = str(notification.get("id") or "").strip()
        try:
            chat_id = int(notification.get("chatId", 0) or 0)
            message_id = int(notification.get("messageId", 0) or 0)
        except (TypeError, ValueError):
            continue
        has_photo = bool(notification.get("hasPhoto"))
        if not notification_id or chat_id == 0 or message_id <= 0:
            continue
        tasks.append(
            _sync_subscription_admin_message(
                bot,
                data,
                notification_id=notification_id,
                chat_id=chat_id,
                message_id=message_id,
                has_photo=has_photo,
                result_text=result_text,
                semaphore=semaphore,
            )
        )
    if not tasks:
        return []

    results = await asyncio.gather(*tasks)
    return list(results)


async def send_subscription_result_notification(bot, data: dict) -> None:
    telegram_id = int(data.get("telegramId", 0) or 0)
    if telegram_id <= 0:
        logger.info("跳过订阅结果通知：telegramId 缺失 subscriptionId=%s", data.get("subscriptionId"))
        return

    text = format_subscription_result_message(data)
    poster_path = data.get("posterPath")
    if poster_path:
        poster_url = f"{TMDB_IMAGE_BASE}{poster_path}"
        try:
            await bot.send_photo(
                chat_id=telegram_id,
                photo=poster_url,
                caption=text,
                parse_mode="HTML",
            )
            return
        except Exception:
            logger.exception("发送订阅结果海报消息失败，降级为文本消息 telegramId=%s", telegram_id)

    try:
        await bot.send_message(
            chat_id=telegram_id,
            text=text,
            parse_mode="HTML",
            link_preview_options=LinkPreviewOptions(is_disabled=True),
        )
    except Exception:
        logger.exception("发送订阅结果消息失败 telegramId=%s subscriptionId=%s", telegram_id, data.get("subscriptionId"))


GENERIC_HANDLER_ERROR_TEXT = "操作失败，请稍后重试"


async def handle_application_error(update: object, context: ContextTypes.DEFAULT_TYPE) -> None:
    """全局兜底：记录处理函数未捕获的异常，并让触发操作的用户得到失败反馈。

    按钮回调必须应答，否则客户端会一直显示加载；群内消息不回复，避免打扰其他成员。
    """
    err = getattr(context, "error", None)
    query = getattr(update, "callback_query", None)
    message = getattr(update, "effective_message", None)
    user = getattr(update, "effective_user", None)
    chat = getattr(update, "effective_chat", None)
    if update is None:
        update_kind = "none"
    elif query is not None:
        update_kind = "callback_query"
    elif message is not None:
        update_kind = "message"
    else:
        update_kind = "other"
    logger.error(
        "处理 Telegram 更新失败 updateKind=%s userId=%s chatType=%s errorType=%s",
        update_kind,
        getattr(user, "id", None),
        getattr(chat, "type", None),
        type(err).__name__,
        exc_info=err,
    )

    if query is not None:
        try:
            await query.answer(GENERIC_HANDLER_ERROR_TEXT, show_alert=True)
        except Exception:
            # 回调可能已应答或已过期，此时无需再处理
            pass
        return

    if message is not None and getattr(chat, "type", None) == "private":
        try:
            await message.reply_text(GENERIC_HANDLER_ERROR_TEXT)
        except Exception as reply_err:
            logger.warning("发送失败提示未成功 userId=%s errorType=%s", getattr(user, "id", None), type(reply_err).__name__)


def _classify_telegram_send_error(err: Exception) -> str:
    """将 Telegram 发送异常归类为脱敏错误码，避免暴露原始响应或用户信息。"""
    name = type(err).__name__.lower()
    detail = str(err).lower()
    if "forbidden" in name or "forbidden" in detail or "blocked" in detail:
        return "telegram_forbidden"
    if "badrequest" in name or "chat not found" in detail:
        return "telegram_bad_request"
    return "telegram_send_failed"


async def _resolve_mini_app_url() -> str:
    try:
        return await runtime_settings_service.get_mini_app_url()
    except Exception:
        return ""


async def send_expiry_reminder_notification(bot, data: dict) -> dict:
    """向绑定用户发送限时权益到期预警私聊消息并返回投递结果。"""
    telegram_id = int(data.get("telegramId", 0) or 0)
    if telegram_id <= 0:
        return {"ok": False, "sent": False, "error": "invalid_telegram_id", "errorCode": "invalid_telegram_id"}

    text = format_expiry_reminder_message(data)
    mini_app_url = await _resolve_mini_app_url()
    try:
        await bot.send_message(
            chat_id=telegram_id,
            text=text,
            parse_mode="HTML",
            reply_markup=make_expiry_reminder_keyboard(mini_app_url),
            link_preview_options=LinkPreviewOptions(is_disabled=True),
        )
        return {"ok": True, "sent": True}
    except Exception as err:
        error_code = _classify_telegram_send_error(err)
        logger.warning(
            "发送到期预警失败 telegramId=%s errorType=%s errorCode=%s",
            telegram_id,
            type(err).__name__,
            error_code,
        )
        return {"ok": False, "sent": False, "error": error_code, "errorCode": error_code}


async def send_retention_reminder_notification(bot, data: dict) -> dict:
    """向绑定用户发送观看保号临检预警私聊消息并返回投递结果。"""
    telegram_id = int(data.get("telegramId", 0) or 0)
    if telegram_id <= 0:
        return {"ok": False, "sent": False, "error": "invalid_telegram_id", "errorCode": "invalid_telegram_id"}

    text = format_retention_reminder_message(data)
    mini_app_url = await _resolve_mini_app_url()
    try:
        await bot.send_message(
            chat_id=telegram_id,
            text=text,
            parse_mode="HTML",
            reply_markup=make_retention_reminder_keyboard(mini_app_url),
            link_preview_options=LinkPreviewOptions(is_disabled=True),
        )
        return {"ok": True, "sent": True}
    except Exception as err:
        error_code = _classify_telegram_send_error(err)
        logger.warning(
            "发送保号临检预警失败 telegramId=%s errorType=%s errorCode=%s",
            telegram_id,
            type(err).__name__,
            error_code,
        )
        return {"ok": False, "sent": False, "error": error_code, "errorCode": error_code}


async def send_registration_notification(bot, data: dict) -> None:
    admin_chat_id, _ = await runtime_settings_service.get_chat_ids()
    if admin_chat_id is None:
        logger.warning("TELEGRAM_ADMIN_CHAT_ID 未配置，跳过注册通知")
        return

    text = format_registration_message(data)
    await bot.send_message(
        chat_id=admin_chat_id,
        text=text,
        parse_mode="HTML",
    )


async def send_user_disabled_notification(bot, data: dict) -> None:
    """将用户自动禁用通知发送到管理员通知目的地（与注册通知一致）。"""
    admin_chat_id, _ = await runtime_settings_service.get_chat_ids()
    if admin_chat_id is None:
        logger.warning("TELEGRAM_ADMIN_CHAT_ID 未配置，跳过用户禁用通知")
        return

    text = format_user_disabled_message(data)
    await bot.send_message(
        chat_id=admin_chat_id,
        text=text,
        parse_mode="HTML",
    )


async def send_payment_notification(bot, data: dict) -> None:
    admin_chat_id, _ = await runtime_settings_service.get_chat_ids()
    if admin_chat_id is None:
        logger.warning("TELEGRAM_ADMIN_CHAT_ID 未配置，跳过支付通知")
        return

    text = format_payment_message(data)
    await bot.send_message(
        chat_id=admin_chat_id,
        text=text,
        parse_mode="HTML",
    )


async def send_ranking_notification(bot, data: dict) -> bool:
    """单次发送排行榜；群组未配置时回退管理员，无目的地返回 False，异常交由入口处理。"""
    admin_chat_id, group_chat_id = await runtime_settings_service.get_chat_ids()
    if admin_chat_id is None and group_chat_id is None:
        logger.warning("TELEGRAM_ADMIN_CHAT_ID 和 TELEGRAM_GROUP_CHAT_ID 均未配置，跳过排行榜通知")
        return False

    text = format_ranking_message(data)
    chat_id = group_chat_id or admin_chat_id
    if group_chat_id is None:
        logger.warning("TELEGRAM_GROUP_CHAT_ID 未配置，排行榜消息将回退推送到管理员")
    await bot.send_message(
        chat_id=chat_id,
        text=text,
        parse_mode="HTML",
    )
    return True


async def handle_callback(update: Update, context: ContextTypes.DEFAULT_TYPE) -> None:
    del context
    query = update.callback_query
    if query is None or query.data is None:
        return

    if query.from_user is None:
        await query.answer("你没有权限操作", show_alert=True)
        return

    parts = query.data.split(":", 1)
    if len(parts) != 2:
        await query.answer("操作无效", show_alert=True)
        return

    action, subscription_id = parts
    if action not in ("approve", "reject"):
        await query.answer("操作无效", show_alert=True)
        return
    if not await is_subscription_approval_admin(query.from_user.id):
        await api_client.report_action_denied(query.from_user.id, f"subscription.{action}", subscription_id)
        await query.answer("你没有权限操作", show_alert=True)
        return

    message = query.message
    original_text = ""
    if message is not None:
        original_text = _extract_message_html(message)

    if action == "reject":
        if message is None:
            await query.answer("消息上下文缺失，无法拒绝", show_alert=True)
            return

        # 拒绝上下文按消息发起人的 Telegram ID 隔离。
        admin_user_id = str(query.from_user.id)
        status = await api_client.enqueue_pending_reject(
            message.chat_id,
            admin_user_id,
            subscription_id,
            message_id=message.message_id,
            has_photo=bool(message.photo),
            original_text=original_text,
        )
        if status == 403:
            await query.answer("你无权拒绝该订阅", show_alert=True)
            return
        if status != 200:
            await query.answer("系统错误，无法创建待确认记录", show_alert=True)
            return

        await message.reply_text(
            "请输入最近一次点击“拒绝”的原因，5 分钟内有效。处理其他订阅请重新点击对应的拒绝按钮。"
        )
        await query.answer("请发送拒绝原因")
        return

    result = await api_client.approve_subscription(subscription_id, query.from_user.id)
    if result is None:
        await query.answer("操作失败，请重试", show_alert=True)
        return
    if "error" in result:
        error_msg = str(result.get("error", "操作失败"))
        await query.answer(f"操作失败：{error_msg}", show_alert=True)
        return

    result_text = format_result_message(original_text, action)
    await query.answer()

    try:
        if message is not None and message.photo:
            await query.edit_message_caption(caption=result_text, parse_mode="HTML", reply_markup=None)
            return

        await query.edit_message_text(text=result_text, parse_mode="HTML", reply_markup=None)
    except Exception:
        logger.exception("更新当前订阅审核消息失败 subscriptionId=%s action=%s", subscription_id, action)


async def handle_pending_reject_reason(update: Update, context: ContextTypes.DEFAULT_TYPE) -> None:
    """保留待输入上下文直到过期，按服务端最终状态安全重试并回写审批消息。"""
    if await try_handle_submission(update.message):
        return
    if update.message is None or update.message.text is None:
        return
    if await try_handle_emby_access_reason(update, context):
        return
    if await try_handle_pending_resubmit(update, context):
        return

    message = update.message
    if message is None or message.from_user is None or message.text is None:
        return

    # 运营审批仅发往私聊，普通群消息无需逐条请求跨端审批名单。
    if message.chat_id < 0:
        settings = await runtime_settings_service.get()
        if message.from_user.id not in settings.approval_admin_ids:
            return
    if not await is_subscription_approval_admin(message.from_user.id):
        return

    reason = message.text.strip()
    if reason == "":
        await message.reply_text("拒绝原因不能为空，请重新输入。")
        return

    # 先非破坏读取，再以固定记录 ID 提交；超时和 Bot 重启不会消费掉上下文。
    admin_user_id = str(message.from_user.id)
    popped = await api_client.peek_pending_reject(message.chat_id, admin_user_id)
    if popped is None:
        return
    if "error" in popped:
        # 普通群聊也会进入该 handler；只有明确回复本 Bot 的审批提示才回报读取故障。
        replied = getattr(message, "reply_to_message", None)
        if (replied is not None
                and getattr(getattr(replied, "from_user", None), "id", None) == message.get_bot().id
                and str(getattr(replied, "text", "") or "").startswith("请输入最近一次点击“拒绝”的原因")):
            await message.reply_text("读取审批上下文失败，请重试。")
        logger.warning("读取拒绝上下文失败 chatId=%s adminUserId=%s", message.chat_id, admin_user_id)
        return

    subscription_id = str(popped.get("subscriptionId") or "").strip()
    pending_request_id = str(popped.get("id") or "").strip()
    if not subscription_id or not pending_request_id:
        await message.reply_text("提交拒绝原因失败：无法获取订阅 ID，请重试。")
        return

    result = await api_client.complete_pending_reject(pending_request_id, message.chat_id, admin_user_id, reason)
    if result is None:
        await message.reply_text("提交拒绝原因失败，请重试。")
        return
    if "error" in result:
        status = result.get("status", 0)
        if isinstance(status, int) and 400 <= status < 500:
            # 4xx 透传业务错误
            await message.reply_text(f"操作失败：{result.get('error', '请求无效')}")
        else:
            await message.reply_text("提交拒绝原因失败，请重试。")
        return

    final_status = result.get("status")
    if final_status in {"APPROVED", "INGESTED"}:
        await message.reply_text("该订阅已通过审核，未执行拒绝。")
        return
    if final_status != "REJECTED":
        await message.reply_text("无法确认审批结果，请重试。")
        return
    await message.reply_text(
        "已提交拒绝原因并完成拒绝。" if result.get("changed") is True
        else "该订阅已被拒绝，已保留原审批结果。"
    )

    review_message_id = popped.get("messageId")
    if not isinstance(review_message_id, int) or review_message_id <= 0:
        logger.warning(
            "拒绝订阅后缺少有效消息上下文，跳过回写 subscriptionId=%s chatId=%s expiresAt=%s",
            subscription_id,
            popped.get("chatId", message.chat_id),
            popped.get("expiresAt"),
        )
        return

    review_chat_id = popped.get("chatId", message.chat_id)
    if not isinstance(review_chat_id, int):
        review_chat_id = message.chat_id

    review_has_photo = bool(popped.get("hasPhoto"))
    review_original_text = str(popped.get("originalText") or "")
    # 已处理响应可能来自其他管理员，必须用已落库原因，不能覆盖为本次输入。
    result_text = format_result_message(review_original_text, "reject", str(result.get("rejectReason") or ""))
    try:
        if review_has_photo:
            await message.get_bot().edit_message_caption(
                chat_id=review_chat_id,
                message_id=review_message_id,
                caption=result_text,
                parse_mode="HTML",
            )
        else:
            await message.get_bot().edit_message_text(
                chat_id=review_chat_id,
                message_id=review_message_id,
                text=result_text,
                parse_mode="HTML",
            )
    except Exception:
        logger.exception(
            "更新订阅审核消息失败 subscriptionId=%s chatId=%s messageId=%s",
            subscription_id,
            review_chat_id,
            review_message_id,
        )


async def handle_new_member(update: Update, context: ContextTypes.DEFAULT_TYPE) -> None:
    message = update.message
    if message is None or message.new_chat_members is None:
        return

    new_users = [user for user in message.new_chat_members if not user.is_bot]
    if not new_users:
        return

    settings = await runtime_settings_service.get()
    if settings.group_verify_enabled and settings.group_chat_id is not None and message.chat_id == settings.group_chat_id:
        return
    template = settings.welcome_message_template.strip()
    if not template:
        return

    names = ", ".join(escape(user.first_name or user.full_name) for user in new_users)
    notify_link = escape(settings.notify_group_link)
    if WELCOME_MESSAGE_NOTIFY_LINK_PLACEHOLDER in template and not notify_link:
        return

    text = _render_welcome_message(template, names, notify_link)
    if not text:
        return

    sent = await message.reply_text(text, parse_mode="HTML")
    asyncio.create_task(_delete_later(context.bot, sent.chat_id, sent.message_id, 30))


async def handle_start(update: Update, context: ContextTypes.DEFAULT_TYPE) -> None:
    """处理 /start 私聊引导、主菜单与 Deep-Link 一键绑定（/start bind_<code>）。"""
    message = update.message
    if message is None or message.from_user is None:
        return

    if message.chat.type != "private":
        await message.reply_text(_private_only_tip())
        return

    args = context.args or []
    mini_app_url = await _resolve_mini_app_url()
    if not args:
        await message.reply_text(
            format_start_menu(),
            parse_mode="HTML",
            reply_markup=make_main_menu_keyboard(mini_app_url),
        )
        return

    payload = str(args[0]).strip()
    if payload.startswith("verify_"):
        from app.handlers.group_moderation_handler import handle_start_group_verify

        token = payload[len("verify_"):].strip()
        if not token:
            await message.reply_text("⚠️ 验证链接无效，请返回群聊重新点击验证按钮。")
            return
        await handle_start_group_verify(update, context, token)
        return

    if payload.startswith("bind_"):
        code = payload[len("bind_"):]
        if len(code) != 6 or not code.isdigit():
            await message.reply_text(
                "⚠️ 绑定链接中的验证码格式无效，请返回 Ember 控制台重新生成绑定验证码。\n\n"
                + format_start_menu(),
                parse_mode="HTML",
                reply_markup=make_main_menu_keyboard(mini_app_url),
            )
            return

        result = await api_client.verify_telegram_bind(message.from_user.id, code)
        if result is None:
            await message.reply_text("❌ 服务暂时不可用，请稍后重试")
            return
        if "error" in result:
            await message.reply_text(f"❌ {escape(str(result['error']))}", parse_mode="HTML")
            return

        await message.reply_text(
            format_bind_success(result),
            parse_mode="HTML",
            reply_markup=make_main_menu_keyboard(mini_app_url),
        )
        return

    await message.reply_text(
        "⚠️ 链接参数无效，请返回 Ember 控制台重新获取链接。\n\n" + format_start_menu(),
        parse_mode="HTML",
        reply_markup=make_main_menu_keyboard(mini_app_url),
    )


async def _help_text(bot, chat_id: int, user_id: int) -> str:
    is_admin, _ = await is_bot_admin(bot, chat_id=chat_id, user_id=user_id, allow_group_admin=False)
    permissions = set() if is_admin else await api_client.operator_permissions(user_id)
    return format_help_message(is_admin=is_admin, permissions=permissions)


async def handle_help(update: Update, context: ContextTypes.DEFAULT_TYPE) -> None:
    """处理 /help 私聊命令，按角色展示可用命令说明。"""
    message = update.message
    if message is None or message.from_user is None:
        return

    if message.chat.type != "private":
        await message.reply_text(_private_only_tip())
        return

    await message.reply_text(
        await _help_text(context.bot, message.chat_id, message.from_user.id),
        parse_mode="HTML",
        reply_markup=make_menu_back_keyboard(),
    )


async def _edit_or_reply_menu(
    query,
    text: str,
    reply_markup: InlineKeyboardMarkup | None = None,
) -> None:
    """更新主菜单消息；当原消息无法编辑时优雅降级为发送新消息。"""
    try:
        await query.edit_message_text(
            text,
            parse_mode="HTML",
            reply_markup=reply_markup,
        )
    except Exception as err:
        if "message is not modified" in str(err).lower():
            return
        logger.warning("编辑主菜单消息失败，降级为新消息: err=%s", err)
        if query.message is not None:
            await query.message.reply_text(
                text,
                parse_mode="HTML",
                reply_markup=reply_markup,
            )


async def handle_menu_callback(update: Update, context: ContextTypes.DEFAULT_TYPE) -> None:
    """处理私聊主菜单按钮回调（menu:*）。"""
    query = update.callback_query
    if query is None or query.data is None or query.from_user is None:
        return

    if query.message is not None and query.message.chat.type != "private":
        await query.answer("请在私聊中使用此功能", show_alert=True)
        return

    await query.answer()
    action = query.data

    if action == "menu:home":
        mini_app_url = await _resolve_mini_app_url()
        await _edit_or_reply_menu(query, format_start_menu(), make_main_menu_keyboard(mini_app_url))
        return

    if action == "menu:help":
        chat_id = query.message.chat_id if query.message is not None else query.from_user.id
        await _edit_or_reply_menu(
            query,
            await _help_text(context.bot, chat_id, query.from_user.id),
            make_menu_back_keyboard(),
        )
        return

    if action == "menu:info":
        result = await api_client.get_account_info(query.from_user.id)
        if result is None:
            text = "❌ 服务暂时不可用，请稍后重试"
        elif "error" in result:
            text = f"❌ {escape(str(result['error']))}"
        else:
            text = format_account_info(result)
        await _edit_or_reply_menu(query, text, make_menu_back_keyboard())
        return

    if action == "menu:count":
        result = await api_client.get_media_stats()
        if result is None:
            text = "❌ 媒体库统计暂不可用，请稍后重试"
        elif not result.get("success") or "data" not in result:
            error_text = str(result.get("error", "查询媒体库统计失败"))
            text = f"❌ {escape(error_text)}"
        else:
            text = format_media_stats(result["data"])
        await _edit_or_reply_menu(query, text, make_menu_back_keyboard())
        return

    if action == "menu:libraries":
        result = await api_client.get_media_library_settings(query.from_user.id)
        if result is None:
            await _edit_or_reply_menu(query, "❌ 媒体库设置暂不可用，请稍后重试", make_menu_back_keyboard())
            return
        if "error" in result:
            await _edit_or_reply_menu(
                query,
                f"❌ {escape(str(result['error']))}",
                make_menu_back_keyboard(),
            )
            return

        text, keyboard = _format_library_settings(_unwrap_payload_data(result))
        await _edit_or_reply_menu(query, text, keyboard)
        return

    await render_menu_self_service(query, action)


async def handle_bind(update: Update, context: ContextTypes.DEFAULT_TYPE) -> None:
    message = update.message
    if message is None or message.from_user is None:
        return

    if message.chat.type != "private":
        await message.reply_text(_private_only_tip())
        return

    args = context.args or []
    if len(args) != 1 or len(args[0]) != 6 or not args[0].isdigit():
        await message.reply_text(
            _format_command_help(
                title="缺少绑定验证码或格式不正确",
                command="/bind 123456",
                example="/bind 123456",
                steps=[
                    "打开 Ember 控制台",
                    "生成 Telegram 绑定验证码",
                    "把 6 位数字填在 /bind 后面发送",
                ],
                note="验证码必须是 6 位数字。",
            ),
            parse_mode="HTML",
        )
        return

    await _call_api_and_reply(
        message,
        api_client.verify_telegram_bind(message.from_user.id, args[0]),
        format_bind_success,
    )


async def handle_info(update: Update, context: ContextTypes.DEFAULT_TYPE) -> None:
    del context
    message = update.message
    if message is None or message.from_user is None:
        return

    if message.chat.type != "private":
        await message.reply_text(_private_only_tip())
        return

    await _call_api_and_reply(
        message,
        api_client.get_account_info(message.from_user.id),
        format_account_info,
    )


async def handle_count(update: Update, context: ContextTypes.DEFAULT_TYPE) -> None:
    del context
    message = update.message
    if message is None or message.from_user is None:
        return

    if message.chat.type != "private":
        await message.reply_text(_private_only_tip())
        return

    result = await api_client.get_media_stats()
    if result is None:
        await message.reply_text("❌ 媒体库统计暂不可用，请稍后重试")
        return
    if not result.get("success") or "data" not in result:
        error_text = str(result.get("error", "查询媒体库统计失败"))
        await message.reply_text(f"❌ {escape(error_text)}", parse_mode="HTML")
        return

    await message.reply_text(
        format_media_stats(result["data"]),
        parse_mode="HTML",
    )


async def handle_libraries(update: Update, context: ContextTypes.DEFAULT_TYPE) -> None:
    """处理 /libraries 私聊命令，展示当前媒体库偏好并生成可切换按钮。"""
    message = update.message
    if message is None or message.from_user is None:
        return

    if message.chat.type != "private":
        await message.reply_text(_private_only_tip())
        return

    result = await api_client.get_media_library_settings(message.from_user.id)
    if result is None:
        await message.reply_text("❌ 媒体库设置暂不可用，请稍后重试")
        return
    if "error" in result:
        await message.reply_text(f"❌ {escape(str(result['error']))}", parse_mode="HTML")
        return

    text, keyboard = _format_library_settings(_unwrap_payload_data(result))
    sent = await message.reply_text(text, parse_mode="HTML", reply_markup=keyboard)
    asyncio.create_task(_delete_later(context.bot, sent.chat_id, sent.message_id, LIBRARY_PANEL_DELETE_DELAY_SECONDS))


async def handle_libraries_callback(update: Update, context: ContextTypes.DEFAULT_TYPE) -> None:
    """处理媒体库设置 callback，成功后使用 API 返回的新 DTO 刷新原消息。"""
    del context
    query = update.callback_query
    if query is None or query.data is None or query.from_user is None:
        return

    if query.message is not None and query.message.chat.type != "private":
        await query.answer("请在私聊中使用此功能", show_alert=True)
        return

    if query.data == LIBRARY_ORDER_OPEN_CALLBACK or query.data.startswith("lib:order:"):
        await _handle_library_order_callback(query)
        return

    if query.data == LIBRARY_RESET_CALLBACK:
        result = await api_client.reset_media_library_preferences(query.from_user.id)
    elif query.data == LIBRARY_DISABLE_CANCEL_CALLBACK:
        result = await api_client.get_media_library_settings(query.from_user.id)
        if result is None:
            await _edit_library_error(query, "媒体库设置暂不可用，请稍后重试")
            await query.answer("操作失败", show_alert=True)
            return
        if "error" in result:
            error_text = str(result.get("error", "操作失败"))
            await _edit_library_error(query, error_text)
            await query.answer(f"操作失败：{error_text}", show_alert=True)
            return

        text, keyboard = _format_library_settings(_unwrap_payload_data(result))
        await query.edit_message_text(text=text, parse_mode="HTML", reply_markup=keyboard)
        await query.answer("已取消")
        return
    elif query.data.startswith(LIBRARY_DISABLE_CONFIRM_PREFIX):
        token = query.data[len(LIBRARY_DISABLE_CONFIRM_PREFIX):]
        library_id = _decode_library_token(token)
        if library_id is None:
            await query.answer("操作已过期，请重新打开 /libraries", show_alert=True)
            return
        result = await api_client.toggle_media_library(query.from_user.id, library_id)
    elif query.data.startswith(LIBRARY_CALLBACK_PREFIX):
        token = query.data[len(LIBRARY_CALLBACK_PREFIX):]
        library_id = _decode_library_token(token)
        if library_id is None:
            await query.answer("操作已过期，请重新打开 /libraries", show_alert=True)
            return
        settings_result = await api_client.get_media_library_settings(query.from_user.id)
        if settings_result is None:
            await _edit_library_error(query, "媒体库设置暂不可用，请稍后重试")
            await query.answer("操作失败", show_alert=True)
            return
        if "error" in settings_result:
            error_text = str(settings_result.get("error", "操作失败"))
            await _edit_library_error(query, error_text)
            await query.answer(f"操作失败：{error_text}", show_alert=True)
            return

        current_settings = _unwrap_payload_data(settings_result)
        if _is_disabling_last_library(current_settings, library_id):
            text, keyboard = _format_library_disable_confirmation(current_settings, library_id)
            await query.edit_message_text(text=text, parse_mode="HTML", reply_markup=keyboard)
            await query.answer("请确认是否关闭全部媒体库", show_alert=True)
            return

        result = await api_client.toggle_media_library(query.from_user.id, library_id)
    else:
        await query.answer("操作无效", show_alert=True)
        return

    if result is None:
        await _edit_library_error(query, "媒体库设置暂不可用，请稍后重试")
        await query.answer("操作失败", show_alert=True)
        return
    if "error" in result:
        error_text = str(result.get("error", "操作失败"))
        await _edit_library_error(query, error_text)
        await query.answer(f"操作失败：{error_text}", show_alert=True)
        return

    text, keyboard = _format_library_settings(_unwrap_payload_data(result))
    await query.edit_message_text(text=text, parse_mode="HTML", reply_markup=keyboard)
    await query.answer("已更新")


async def _handle_library_order_callback(query) -> None:
    """处理媒体库顺序面板的打开、返回与上移/下移，所有分支都会应答 callback。"""
    data = query.data
    telegram_id = query.from_user.id

    if data == LIBRARY_ORDER_NOOP_CALLBACK:
        await query.answer()
        return

    if data == LIBRARY_ORDER_BACK_CALLBACK:
        result = await api_client.get_media_library_settings(telegram_id)
        if result is None or "error" in result:
            error_text = "媒体库设置暂不可用，请稍后重试" if result is None else str(result.get("error") or "操作失败")
            await _fail_library_order(query, error_text)
            return
        text, keyboard = _format_library_settings(_unwrap_payload_data(result))
        await _edit_library_panel(query, text, keyboard)
        await query.answer()
        return

    move = None
    if data != LIBRARY_ORDER_OPEN_CALLBACK:
        move = _parse_library_order_move(data) if data.startswith(LIBRARY_ORDER_MOVE_PREFIX) else None
        if move is None:
            await query.answer("操作无效", show_alert=True)
            return

    # 每次操作都以后端当前顺序为准，避免基于过期面板计算
    current = await api_client.get_media_library_order(telegram_id)
    if current is None or "error" in current:
        logger.warning(
            "读取媒体库顺序失败 telegramId=%s status=%s",
            telegram_id,
            "-" if current is None else current.get("status", "-"),
        )
        await _fail_library_order(query, _library_order_error_text(current, on_write=False))
        return

    items = _library_order_items(current)
    if move is None:
        text, keyboard = _format_library_order(items)
        await _edit_library_panel(query, text, keyboard)
        await query.answer()
        return

    direction, index, fingerprint = move
    library_ids = [item["id"] for item in items]
    moved_ids = _move_library_id(library_ids, index, direction)
    if moved_ids is None or fingerprint != _library_order_fingerprint(library_ids):
        # 面板展示的顺序与后端不一致时只刷新，不写入
        text, keyboard = _format_library_order(items)
        await _edit_library_panel(query, text, keyboard)
        await query.answer("媒体库顺序已变化，已刷新", show_alert=True)
        return

    result = await api_client.update_media_library_order(telegram_id, moved_ids)
    if result is None or "error" in result:
        logger.warning(
            "写入媒体库顺序失败 telegramId=%s libraryCount=%d status=%s",
            telegram_id,
            len(moved_ids),
            "-" if result is None else result.get("status", "-"),
        )
        await _fail_library_order(query, _library_order_error_text(result, on_write=True))
        return

    text, keyboard = _format_library_order(_library_order_items(result))
    await _edit_library_panel(query, text, keyboard)
    await query.answer("已调整")


async def handle_redeem(update: Update, context: ContextTypes.DEFAULT_TYPE) -> None:
    message = update.message
    if message is None or message.from_user is None:
        return

    if message.chat.type != "private":
        await message.reply_text(_private_only_tip())
        return

    args = context.args or []
    if len(args) != 1:
        await message.reply_text(
            _format_command_help(
                title="缺少兑换码",
                command="/redeem ABCD1234",
                example="/redeem ABCD1234",
                note="请把兑换码直接写在 /redeem 后面发送。",
            ),
            parse_mode="HTML",
        )
        return

    await _call_api_and_reply(
        message,
        api_client.redeem_by_telegram(message.from_user.id, args[0]),
        format_redeem_success,
    )


async def handle_resetpw(update: Update, context: ContextTypes.DEFAULT_TYPE) -> None:
    message = update.message
    if message is None or message.from_user is None:
        return

    if message.chat.type != "private":
        await message.reply_text(_private_only_tip())
        return

    args = context.args or []
    if len(args) != 1 or len(args[0]) < 6:
        await message.reply_text(
            _format_command_help(
                title="缺少新密码或密码太短",
                command="/resetpw mynewpass123",
                example="/resetpw mynewpass123",
                note="密码至少 6 位，会同时更新 Ember 和 Emby 登录密码。",
            ),
            parse_mode="HTML",
        )
        return

    await _call_api_and_reply(
        message,
        api_client.reset_password_by_telegram(message.from_user.id, args[0]),
        lambda _result: (
            "✅ <b>密码重置成功</b>\n\n"
            "新密码已同步到 Ember 和 Emby，请使用新密码登录。"
        ),
    )


async def handle_refresh_menu(update: Update, context: ContextTypes.DEFAULT_TYPE) -> None:
    message = update.message
    if message is None or message.from_user is None:
        return

    if message.chat.type not in ("group", "supergroup"):
        await message.reply_text(_group_only_tip())
        return

    allowed, reason = await is_menu_refresh_allowed(context.bot, message.chat.id, message.from_user.id)
    if not allowed:
        await api_client.report_action_denied(message.from_user.id, "telegram.menu.refresh")
        await message.reply_text(f"❌ {escape(reason or '只有群管理员或配置的管理员账号可以刷新菜单')}", parse_mode="HTML")
        return

    ok, result = await force_group_menu_sync(context.bot, message.chat.id, message.chat.type)
    if not ok:
        await message.reply_text(f"❌ {escape(result)}", parse_mode="HTML")
        return

    await message.reply_text("✅ 当前群菜单作用域已刷新，旧命令应已清理")


async def handle_refresh_menu_chat(update: Update, context: ContextTypes.DEFAULT_TYPE) -> None:
    message = update.message
    if message is None or message.from_user is None:
        return

    if message.chat.type != "private":
        await message.reply_text(_private_only_tip())
        return

    allowed, _ = await is_bot_admin(
        context.bot,
        chat_id=message.chat.id,
        user_id=message.from_user.id,
    )
    if not allowed:
        await api_client.report_action_denied(message.from_user.id, "telegram.menu.cleanup")
        await message.reply_text("❌ 只有配置的管理员账号可以执行此命令", parse_mode="HTML")
        return

    args = context.args or []
    if len(args) not in (1, 2):
        await message.reply_text(
            _format_command_help(
                title="缺少群 ID 或格式不正确",
                command="/refresh_menu_chat -1001234567890",
                example="/refresh_menu_chat -1001234567890",
                steps=[
                    "打开出现旧命令的 Telegram 群",
                    "复制该群的 chat_id",
                    "把 chat_id 填在命令后面发送",
                ],
                note="可选第二个参数用于指定 user_id：/refresh_menu_chat -1001234567890 123456789",
            ),
            parse_mode="HTML",
        )
        return

    raw_chat_id = args[0].strip()
    raw_user_id = args[1].strip() if len(args) == 2 else str(message.from_user.id)
    if not raw_chat_id or not raw_user_id:
        await message.reply_text("❌ chat_id 或 user_id 不能为空", parse_mode="HTML")
        return

    try:
        target_chat_id = int(raw_chat_id)
        target_user_id = int(raw_user_id)
    except ValueError:
        await message.reply_text("❌ chat_id 和 user_id 必须是整数", parse_mode="HTML")
        return

    ok, result = await force_chat_member_menu_cleanup(context.bot, target_chat_id, target_user_id)
    if not ok:
        await message.reply_text(f"❌ {escape(result)}", parse_mode="HTML")
        return

    await message.reply_text(
        "✅ 已清理指定群的菜单作用域\n\n"
        f"<code>chat_id={target_chat_id}</code>\n"
        f"<code>user_id={target_user_id}</code>\n\n"
        "请在 Telegram 客户端里重新打开该群确认命令是否已消失。",
        parse_mode="HTML",
    )


# ==================== 搜索与订阅 ====================


async def handle_search(update: Update, context: ContextTypes.DEFAULT_TYPE) -> None:
    """处理 /search <关键词> 命令"""
    message = update.message
    if message is None or message.from_user is None:
        return

    if message.chat.type != "private":
        await message.reply_text(_private_only_tip())
        return

    args = context.args or []
    if not args:
        await message.reply_text(
            _format_command_help(
                title="缺少搜索关键词",
                command="/search 搏击俱乐部",
                example="/search 搏击俱乐部",
                note="可以输入电影名、剧名或中英文关键词。",
            ),
            parse_mode="HTML",
        )
        return

    query = " ".join(args)
    user_id = message.from_user.id

    info = await api_client.get_account_info(user_id)
    if info is None:
        await message.reply_text("❌ 服务暂不可用，请稍后重试")
        return
    if "error" in info:
        error_text = str(info.get("error", "") or "")
        status_code = int(info.get("status", 500) or 500)
        if status_code == 400:
            await message.reply_text(
                "❌ 请先绑定 Telegram 账号后再使用搜索功能\n\n"
                "正确用法：\n"
                "<code>/bind 123456</code>\n\n"
                "请先去 Ember 控制台生成 6 位绑定验证码，再回来绑定。",
                parse_mode="HTML",
            )
        else:
            await message.reply_text(
                f"❌ {escape(error_text or '查询账号信息失败，请稍后重试')}",
                parse_mode="HTML",
            )
        return

    await _do_search(message, user_id, query, "multi")


async def _do_search(message, user_id: int, query: str, media_type: str) -> None:
    """执行 TMDB 搜索并发送新消息（仅用于首次 /search 命令）"""
    result = await api_client.search_tmdb(query, media_type)
    if result is None:
        await message.reply_text("❌ 搜索服务暂不可用，请稍后重试")
        return
    if "error" in result:
        await message.reply_text(
            f"❌ {escape(str(result['error']))}", parse_mode="HTML"
        )
        return

    all_results = result.get("data", [])
    if not all_results:
        await message.reply_text("😔 未找到相关内容，请尝试其他关键词")
        return

    valid_results = [
        item for item in all_results if item.get("mediaType") in ("movie", "tv")
    ][:8]
    if not valid_results:
        await message.reply_text("😔 未找到相关内容，请尝试其他关键词")
        return

    session = SearchSession(
        results=valid_results,
        media_type=media_type,
        query=query,
    )

    caption, keyboard = format_search_results(valid_results, query)

    first_poster = valid_results[0].get("posterPath")
    if first_poster:
        poster_url = f"{TMDB_IMAGE_BASE_W500}{first_poster}"
        try:
            sent = await message.reply_photo(
                photo=poster_url,
                caption=caption,
                parse_mode="HTML",
                reply_markup=keyboard,
            )
            session.message_id = sent.message_id
            session.chat_id = sent.chat_id
            set_session(user_id, session)
            return
        except Exception:
            logger.exception("发送搜索海报失败，降级为文本消息")

    text, keyboard = format_search_results(valid_results, query, is_caption=False)
    sent = await message.reply_text(
        text=text,
        parse_mode="HTML",
        reply_markup=keyboard,
        link_preview_options=LinkPreviewOptions(is_disabled=True),
    )
    session.message_id = sent.message_id
    session.chat_id = sent.chat_id
    set_session(user_id, session)


async def handle_search_callback(
    update: Update, context: ContextTypes.DEFAULT_TYPE
) -> None:
    """处理所有 sub: 前缀的 callback query"""
    query = update.callback_query
    if query is None or query.data is None or query.from_user is None:
        return

    user_id = query.from_user.id
    data = query.data

    session = get_session(user_id)
    if session is None:
        await query.answer("搜索已过期，请重新搜索", show_alert=True)
        return

    if query.message is None:
        await query.answer("搜索已过期，请重新搜索", show_alert=True)
        return
    if (
        query.message.chat_id != session.chat_id
        or query.message.message_id != session.message_id
    ):
        await query.answer("该搜索已失效，请使用最新搜索结果", show_alert=True)
        return

    if data.startswith("sub:pick:"):
        await _handle_pick(context.bot, query, session, user_id, data)
    elif data.startswith("sub:season:"):
        await _handle_select_season(context.bot, query, session, user_id, data)
    elif data == "sub:ok":
        await _handle_subscribe(query, session, user_id)
    elif data == "sub:back:season":
        await _handle_back_to_seasons(context.bot, query, session, user_id)
    elif data == "sub:back":
        await _handle_back(context.bot, query, session, user_id)
    else:
        await query.answer()


async def _render_search_message(
    *,
    bot,
    query,
    caption: str,
    reply_markup,
    poster_path: str | None,
) -> None:
    prefer_media = bool(query.message and query.message.photo)
    poster_url = f"{TMDB_IMAGE_BASE_W500}{poster_path}" if poster_path else TMDB_NO_POSTER_URL
    final_caption = caption if poster_path else f"（该影片暂无海报）\n\n{caption}"

    await _edit_search_message(
        bot=bot,
        chat_id=query.message.chat_id,
        message_id=query.message.message_id,
        prefer_media=prefer_media,
        poster_url=poster_url,
        caption=final_caption,
        reply_markup=reply_markup,
        media_failure_log="编辑海报失败，降级为编辑文本",
        raise_on_failure=True,
    )


async def _load_tv_seasons(tmdb_id: int | str) -> tuple[list[int] | None, str | None]:
    result = await api_client.get_tmdb_tv_seasons(tmdb_id)
    if result is None:
        return None, "服务暂不可用，请稍后重试"
    if "error" in result:
        return None, str(result["error"])

    data = result.get("data") or {}
    seasons_raw = data.get("seasons") or []
    seasons = [
        int(season)
        for season in seasons_raw
        if str(season).isdigit() and int(season) > 0
    ]
    if not seasons:
        return None, "TMDB 未返回可订阅季数"

    return seasons, None


async def _handle_pick(bot, query, session: SearchSession, user_id: int, data: str) -> None:
    """用户点击编号按钮，进入电影确认页或电视剧选季页"""
    try:
        index = int(data.split(":")[-1])
    except (ValueError, IndexError):
        await query.answer("该操作已失效，请重新选择", show_alert=True)
        return

    if index < 0 or index >= len(session.results):
        await query.answer("该操作已失效，请重新选择", show_alert=True)
        return

    session.selected_index = index
    item = session.results[index]
    session.selected_season = None
    session.season_options = []

    item_media_type = item.get("mediaType", "movie")
    if item_media_type == "tv":
        seasons, err_msg = await _load_tv_seasons(item.get("id", ""))
        if err_msg:
            await query.answer(err_msg, show_alert=True)
            return
        session.season_options = seasons or []
        set_session(user_id, session)

        caption = f"{format_search_detail(item)}\n\n📺 请选择要订阅的季数"
        keyboard = make_tv_season_keyboard(session.season_options)
    else:
        set_session(user_id, session)
        caption = format_search_detail(item)
        keyboard = make_movie_detail_keyboard()

    await query.answer()
    await _render_search_message(
        bot=bot,
        query=query,
        caption=caption,
        reply_markup=keyboard,
        poster_path=item.get("posterPath"),
    )


async def _handle_select_season(bot, query, session: SearchSession, user_id: int, data: str) -> None:
    """电视剧选择季数后进入确认页"""
    if session.selected_index < 0 or session.selected_index >= len(session.results):
        await query.answer("请先选择一个结果", show_alert=True)
        return

    try:
        season = int(data.split(":")[-1])
    except (ValueError, IndexError):
        await query.answer("季数无效，请重新选择", show_alert=True)
        return

    item = session.results[session.selected_index]
    if item.get("mediaType") != "tv":
        await query.answer("当前内容不是电视剧", show_alert=True)
        return

    if season not in session.season_options:
        await query.answer("该季数不可用，请重新选择", show_alert=True)
        return

    session.selected_season = season
    set_session(user_id, session)

    caption = format_search_detail(item, selected_season=season)
    keyboard = make_tv_confirm_keyboard(season)

    await query.answer()
    await _render_search_message(
        bot=bot,
        query=query,
        caption=caption,
        reply_markup=keyboard,
        poster_path=item.get("posterPath"),
    )


async def _handle_subscribe(
    query, session: SearchSession, user_id: int
) -> None:
    """处理最终订阅确认"""
    if session.selected_index < 0 or session.selected_index >= len(session.results):
        await query.answer("请先选择一个结果", show_alert=True)
        return

    item = session.results[session.selected_index]
    item_media_type = item.get("mediaType", "movie")
    media_type_upper = "MOVIE" if item_media_type == "movie" else "TV"
    season = 0
    if item_media_type == "tv":
        if session.selected_season is None:
            await query.answer("请先选择季数", show_alert=True)
            return
        season = session.selected_season

    result = await api_client.subscribe_by_telegram(
        telegram_id=user_id,
        media_type=media_type_upper,
        name=item.get("title", ""),
        tmdb_id=str(item.get("id", "")),
        season=season,
        poster_path=item.get("posterPath") or "",
    )

    if result is None:
        await query.answer("服务暂不可用，请稍后重试", show_alert=True)
        return

    if "error" in result:
        error_text = str(result["error"])
        if result.get("status") == 409:
            error_text = "该影片已有用户提交订阅，无需重复提交"
        await query.answer(error_text, show_alert=True)
        return

    title = escape(str(item.get("title", "")))
    success_text = (
        f"✅ <b>订阅成功</b>\n\n"
        f"📌 {title}\n"
        + (f"📺 第 {season} 季\n" if item_media_type == "tv" else "")
        + "\n"
        "已提交求片请求，请等待管理员审核。"
    )

    await query.answer()

    try:
        if query.message and query.message.photo:
            await query.edit_message_caption(
                caption=success_text, parse_mode="HTML", reply_markup=None
            )
        else:
            await query.edit_message_text(text=success_text, parse_mode="HTML")
    except Exception:
        logger.exception("订阅成功但编辑消息失败，降级为 reply_text")
        try:
            if query.message is not None:
                await query.message.reply_text("✅ 订阅成功，请等待管理员审核。")
            else:
                logger.warning("订阅成功但无法发送反馈：query.message 为空")
        except Exception:
            pass

    delete_session(user_id)


async def _handle_back(bot, query, session: SearchSession, user_id: int) -> None:
    """返回搜索结果列表"""
    session.selected_index = -1
    session.selected_season = None
    session.season_options = []
    set_session(user_id, session)

    caption, keyboard = format_search_results(
        session.results, session.query
    )
    first_poster = (
        session.results[0].get("posterPath") if session.results else None
    )

    await query.answer()

    prefer_media = bool(query.message and query.message.photo)
    poster_url = f"{TMDB_IMAGE_BASE_W500}{first_poster}" if first_poster else TMDB_NO_POSTER_URL
    final_caption = caption if first_poster else f"（暂无海报）\n\n{caption}"

    await _edit_search_message(
        bot=bot,
        chat_id=query.message.chat_id,
        message_id=query.message.message_id,
        prefer_media=prefer_media,
        poster_url=poster_url,
        caption=final_caption,
        reply_markup=keyboard,
        media_failure_log="返回列表编辑海报失败",
        raise_on_failure=True,
    )


async def _handle_back_to_seasons(bot, query, session: SearchSession, user_id: int) -> None:
    """电视剧从确认页回到选季页"""
    if session.selected_index < 0 or session.selected_index >= len(session.results):
        await query.answer("请先选择一个结果", show_alert=True)
        return

    item = session.results[session.selected_index]
    if item.get("mediaType") != "tv":
        await query.answer("当前内容不是电视剧", show_alert=True)
        return

    if not session.season_options:
        seasons, err_msg = await _load_tv_seasons(item.get("id", ""))
        if err_msg:
            await query.answer(err_msg, show_alert=True)
            return
        session.season_options = seasons or []

    session.selected_season = None
    set_session(user_id, session)

    caption = f"{format_search_detail(item)}\n\n📺 请选择要订阅的季数"
    keyboard = make_tv_season_keyboard(session.season_options)

    await query.answer()
    await _render_search_message(
        bot=bot,
        query=query,
        caption=caption,
        reply_markup=keyboard,
        poster_path=item.get("posterPath"),
    )


async def _delete_later(bot, chat_id: int, message_id: int, delay: int) -> None:
    await asyncio.sleep(delay)
    try:
        await bot.delete_message(chat_id=chat_id, message_id=message_id)
    except Exception:
        pass
