"""115 资源投稿。草稿只在当前私聊短时保留，提交和查记录由 API 复核绑定。"""

import asyncio
import logging
import re
import secrets
import time
from dataclasses import dataclass
from datetime import datetime
from html import escape
from urllib.parse import urlsplit

from telegram import InlineKeyboardButton, InlineKeyboardMarkup, LinkPreviewOptions, Update, WebAppInfo
from telegram.ext import ContextTypes

from app.clients import api_client
from app.formatters.message_formatter import format_points_bonus, format_user_points, make_menu_back_keyboard
from app.handlers.admin_ops_handler import has_access_prompt
from app.handlers.self_service_handler import has_pending_resubmit
from app.runtime_settings import runtime_settings_service

logger = logging.getLogger(__name__)

_SHARE = re.compile(r"(?<![a-zA-Z0-9_.-])(?:https?://)?(?:www\.)?115(?:cdn|vod)?\.com/s/", re.I)
_SECRET = re.compile(r"https?://|115(?:cdn|vod)?\.com/|(?:提取码|访问码|接收码|密码|password)\s*[:：= ]", re.I)
_TITLE = re.compile(r"^(?:资源名称|文件名|名称|分享文件)[:：]\s*([^\n]+)", re.M)
_EDIT_PROMPT = "请回复本条消息补充投稿信息"
_EXPIRED = "投稿草稿已失效，请重新发送分享。"
_HISTORY = "submit:list:1"
_PACKAGE_BUTTON = "🎁 兑换包 · 兑换与续期"
_PACKAGE_WEB_TIP = "请前往 Web 积分中心查看或续期兑换包。"
_STATUS = {
    "pending": "待审核", "transferring": "审核中", "needs_review": "审核中",
    "transfer_failed": "审核中", "awaiting_import": "资源整理中",
    "rejected": "已驳回", "approved": "已通过",
}


@dataclass(repr=False)
class _Draft:
    token: str
    payload: dict
    remaining: int
    expires: float
    prompt_id: int | None = None


_drafts: dict[int, _Draft] = {}
_TTL = 300


def _expire(actor: int, token: str) -> None:
    """到时释放分享原文，旧定时器不删除后来创建的草稿。"""
    draft = _drafts.get(actor)
    if draft and draft.token == token:
        _drafts.pop(actor)


def _display(value, default: str, limit: int = 160) -> str:
    """消息中只显示简短文本，不回显分享链接、提取码或完整错误。"""
    text = " ".join(str(value or "").split())
    return default if not text or _SECRET.search(text) else text[:limit]


def _buttons(draft: _Draft) -> InlineKeyboardMarkup:
    """按钮只携带短期随机标识。"""
    return InlineKeyboardMarkup([[
        InlineKeyboardButton(label, callback_data=f"submit:{action}:{draft.token}")
        for label, action in (("确认投稿", "confirm"), ("补充信息", "edit"), ("取消", "cancel"))
    ]])


async def _preview(message, draft: _Draft) -> None:
    """确认前只展示本次草稿的基础积分，避免披露分享凭据。"""
    title = _display(draft.payload.get("title"), "提交时识别")
    await message.reply_text(
        f"📦 资源投稿\n资源名称：{title}\n审核通过后获得 {draft.payload['basePoints']} 积分"
        f"\n今日剩余投稿次数：{draft.remaining}",
        reply_markup=_buttons(draft),
    )


def _fields(text: str) -> dict | None:
    """逐行提取选填项，失败时不覆盖原稿。"""
    result = {}
    for line in text.strip().splitlines():
        if not line.strip():
            continue
        parts = re.split(r"[:：]", line, maxsplit=1)
        if len(parts) != 2 or not parts[1].strip():
            return None
        key, value = (part.strip() for part in parts)
        if key == "名称" and len(value) <= 200 and not _SECRET.search(value):
            result["title"] = value
        elif key == "备注" and len(value) <= 500 and not _SECRET.search(value):
            result["note"] = value
        elif key == "提取码" and re.fullmatch("[a-zA-Z0-9]{1,32}", value):
            result["password"] = value
        elif key.upper() == "TMDB" and re.fullmatch("[1-9][0-9]{0,8}", value):
            result["tmdbId"] = int(value)
        elif key == "类型" and value in ("电影", "剧集", "其他"):
            result["mediaType"] = {"电影": "movie", "剧集": "tv", "其他": "other"}[value]
        else:
            return None
    return result or None


def _message_text(message) -> str:
    """提取转发文本、媒体说明和 Telegram 隐藏链接。"""
    text = message.text or getattr(message, "caption", None) or ""
    entities = getattr(message, "entities" if message.text else "caption_entities", None) or ()
    for entity in entities:
        url = getattr(entity, "url", None)
        if url and _SHARE.search(url) and url not in text:
            text += "\n" + url
    return text


async def _input_blocked(message, actor: int) -> bool:
    """仅探测原有待办，读取失败时也不把分享交给旧交互。"""
    if has_access_prompt(actor) or has_pending_resubmit(message.chat_id, actor):
        await message.reply_text("请先完成当前操作或等待提示过期，再发送投稿。")
        return True
    # peek 只允许审批人员调用，读取失败时不能推定本人没有待办。
    recipients = await api_client.approval_recipients()
    if recipients is None:
        await message.reply_text("暂时无法核对当前待办，请稍后重试。")
        return True
    if actor not in recipients:
        return False
    pending = await api_client.peek_pending_reject(message.chat_id, str(actor))
    if pending is None:
        return False
    if "error" in pending:
        await message.reply_text("暂时无法核对当前待办，请稍后重试。")
    else:
        await message.reply_text("请先完成求片审批或等待提示过期，再发送投稿。")
    return True


def _unavailable(page: dict | None) -> str:
    """区分绑定、入口状态和额度限制，历史查询不受提交额度影响。"""
    if not page or page.get("error"):
        return _display((page or {}).get("error"), "投稿服务暂时不可用，请稍后重试。")
    if not page.get("userId"):
        return "请先绑定有效的会员账号。"
    if not page.get("enabled"):
        return "投稿暂未开放。"
    if page["remaining"] <= 0:
        return "今日投稿次数已用完。"
    return ""


async def try_handle_submission(message) -> bool:
    """私聊分享优先于各种待输入操作，普通文本继续走原处理链。"""
    if not message or not message.from_user or message.chat.type != "private":
        return False
    actor = message.from_user.id
    text = _message_text(message)
    reply = getattr(message, "reply_to_message", None)
    editing = str(getattr(reply, "text", "") or "").startswith(_EDIT_PROMPT)
    if not editing and not _SHARE.search(text):
        return False
    if await _input_blocked(message, actor):
        return True
    if editing:
        draft = _drafts.get(actor)
        if not draft or draft.prompt_id != reply.message_id or draft.expires <= time.monotonic():
            await message.reply_text(_EXPIRED)
            return True
        changes = _fields(text)
        if not changes:
            await message.reply_text("信息格式不正确，请按提示逐行填写并回复原提示。")
            return True
        draft.payload.update(changes)
        draft.prompt_id = None
    else:
        if len(text) > 4096:
            await message.reply_text("分享内容过长，请仅发送链接和提取码。")
            return True
        page = await api_client.get_resource_submissions(actor)
        if error := _unavailable(page):
            await message.reply_text(error)
            return True
        payload = {"telegramId": actor, "userId": page["userId"], "shareText": text, "basePoints": page["basePoints"]}
        match = _TITLE.search(text)
        if match and len(match[1]) <= 200 and not _SECRET.search(match[1]) and (title := match[1].strip()):
            payload["title"] = title
        draft = _Draft(secrets.token_hex(8), payload, page["remaining"], time.monotonic() + _TTL)
        _drafts[actor] = draft
        asyncio.get_running_loop().call_later(_TTL, _expire, actor, draft.token)
    await _preview(message, draft)
    return True


async def _show_history(query, page: int) -> None:
    """分页读取当前用户的投稿，隐藏内部转存错误。"""
    payload = await api_client.get_resource_submissions(query.from_user.id, page)
    if not payload or "error" in payload:
        await query.edit_message_text(_unavailable(payload), reply_markup=make_menu_back_keyboard())
        return
    lines = ["📝 我的投稿", f"今日剩余投稿次数：{payload['remaining']}"]
    for item in payload["data"]:
        status = item["status"]
        lines.append(f"\n{_display(item.get('title'), '资源')} · {_STATUS.get(status, '审核中')}")
        if status == "rejected":
            lines.append(_display(item.get("reviewNote"), "未通过审核"))
        elif status == "approved":
            if (awarded := item.get("awardedPoints")) is not None:
                lines.append(f"获得 {awarded} 积分{format_points_bonus(item.get('bonusPoints'))}")
        else:
            lines.append(f"审核通过后获得 {item['basePoints']} 积分")
    if not payload["data"]:
        lines.append("暂无投稿记录。")
    await query.edit_message_text("\n".join(lines), reply_markup=_paging("list", page, payload["totalPages"]))


def _paging(action: str, page: int, total_pages: int, *, library_app: WebAppInfo | None = None) -> InlineKeyboardMarkup:
    """投稿和积分翻页只传页码，账号始终按点击者重新查询。"""
    nav = []
    if page > 1:
        nav.append(InlineKeyboardButton("上一页", callback_data=f"submit:{action}:{page - 1}"))
    if page < total_pages:
        nav.append(InlineKeyboardButton("下一页", callback_data=f"submit:{action}:{page + 1}"))
    rows = [nav] if nav else []
    if library_app:
        rows.append([InlineKeyboardButton(_PACKAGE_BUTTON, web_app=library_app)])
    rows.append([InlineKeyboardButton("↩ 返回主菜单", callback_data="menu:home")])
    return InlineKeyboardMarkup(rows)


async def library_web_app() -> WebAppInfo | None:
    """只提供 Mini App 导航，会员鉴权和兑换确认由 Web 与 API 完成。"""
    try:
        root = (await runtime_settings_service.get_mini_app_url()).rstrip("/")
        url = urlsplit(root)
        if url.scheme != "https" or not url.hostname or url.username or url.query or url.fragment:
            return None
        return WebAppInfo(url=f"{root}/console/resource-submissions?tab=libraries")
    except Exception as err:
        logger.warning("兑换包入口配置不可用 errorType=%s", type(err).__name__)
        return None


async def _show_points(query, page: int) -> None:
    """仅在用户请求时加载该页积分，不复用上次绑定的余额。"""
    payload = await api_client.get_user_points(query.from_user.id, page)
    if not payload or "error" in payload:
        text = _display((payload or {}).get("error"), "积分服务暂时不可用，请稍后重试。")
        await query.edit_message_text(text, reply_markup=make_menu_back_keyboard())
        return
    library_app = await library_web_app()
    text = format_user_points(payload)
    if not library_app:
        text += f"\n\n{_PACKAGE_WEB_TIP}"
    await query.edit_message_text(
        text, reply_markup=_paging("points", page, payload["totalPages"], library_app=library_app)
    )


async def handle_submission_callback(update: Update, context: ContextTypes.DEFAULT_TYPE) -> None:
    """仅本人私聊可操作，确认先消费草稿，避免并发点击重复送出。"""
    query = update.callback_query
    if not query or not query.data or not query.from_user:
        return
    message = query.message
    actor = query.from_user.id
    if not message or message.chat.type != "private" or message.chat_id != actor:
        await query.answer("请在私聊中使用此功能", show_alert=True)
        return
    action, _, token = query.data.removeprefix("submit:").partition(":")
    if action in ("list", "points") and re.fullmatch("[1-9][0-9]{0,5}", token):
        await query.answer()
        show = _show_points if action == "points" else _show_history
        await show(query, int(token))
        return
    if action == "new":
        await query.answer()
        page = await api_client.get_resource_submissions(actor)
        text = _unavailable(page) or "📦 请直接发送或转发一条 115 分享，确认后才会提交。"
        await query.edit_message_text(text, reply_markup=make_menu_back_keyboard())
        return

    draft = _drafts.get(actor)
    if not draft or draft.token != token or draft.expires <= time.monotonic() or action not in ("edit", "cancel", "confirm"):
        await query.answer(_EXPIRED, show_alert=True)
        return
    if action == "edit":
        await query.answer()
        prompt = await message.reply_text(
            _EDIT_PROMPT + "，每行一项，均可选填。\n名称：影片名\n类型：电影、剧集或其他\nTMDB：数字 ID\n备注：补充说明\n提取码：分享提取码"
        )
        draft.prompt_id = prompt.message_id
        return

    _drafts.pop(actor)
    await query.answer()
    if action == "cancel":
        await query.edit_message_text("已取消投稿。", reply_markup=make_menu_back_keyboard())
        return
    result = await api_client.submit_resource(draft.payload)
    if not result or ("error" in result and result.get("status", 0) >= 500):
        logger.warning("投稿结果未确认 event=submission_unconfirmed")
        text = "提交结果未确认，请先查询我的投稿。"
    elif "error" in result:
        logger.info("投稿未受理 status=%s", result.get("status"))
        text = _display(result["error"], "投稿失败，请重新发送分享。")
    else:
        logger.info("投稿成功 submissionId=%s", result.get("id"))
        text = f"✅ 投稿成功，待审核\n{_display(result.get('title'), '资源')}"
    await query.edit_message_text(text, reply_markup=InlineKeyboardMarkup([[
        InlineKeyboardButton("📝 我的投稿", callback_data=_HISTORY),
    ]]))


def _submission_result(data: dict) -> str | None:
    """审核通过仅展示已到账积分，驳回时仅展示公开原因。"""
    title = data.get("title")
    if not isinstance(title, str) or not title.strip():
        return None
    name = escape(_display(title, "资源", 200))
    if data.get("status") == "rejected":
        reason = data.get("reviewNote")
        if not isinstance(reason, str) or not reason.strip():
            return None
        note = escape(_display(reason, "请查看投稿记录", 500))
        return f"📦 <b>投稿已驳回</b>\n资源名称：{name}\n驳回原因：{note}"
    if data.get("status") != "approved":
        return None
    total = data.get("awardedPoints")
    bonus = data.get("bonusPoints", 0)
    balance = data.get("balance")
    if any(type(value) is not int or not 0 <= value < 2**63 for value in (total, bonus, balance)):
        return None
    if bonus >= total:
        return None
    return (
        f"🎉 <b>投稿审核通过</b>\n资源名称：{name}\n"
        f"获得 {total} 积分{format_points_bonus(bonus)}\n当前积分：{balance}"
    )


def _library_expiry(data: dict) -> str | None:
    """libraryName 承载兑换包名，按 API 给出的 RFC3339 时刻和偏移显示整包到期时间。"""
    name = data.get("libraryName")
    raw = data.get("expiresAt")
    if not isinstance(name, str) or not name.strip() or not isinstance(raw, str):
        return None
    if not re.fullmatch(r"\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(?:\.\d+)?(?:Z|[+-]\d\d:[0-5]\d)", raw):
        return None
    try:
        instant = datetime.fromisoformat(raw)
    except ValueError:
        return None
    offset = instant.isoformat()[-6:]
    package_name = escape(_display(name, "资料库兑换包"))
    return f"⏳ <b>兑换包即将到期</b>\n包名：{package_name}\n到期时间：{instant:%Y-%m-%d %H:%M:%S} {offset}"


async def send_resource_notification(bot, data: object, *, expiry: bool) -> dict | None:
    """校验接收人和业务字段后私聊投递，失败只记录受控事件和异常类型。"""
    if not isinstance(data, dict):
        return None
    actor = data.get("telegramId")
    record = data.get("grantId" if expiry else "submissionId")
    if type(actor) is not int or not 0 < actor < 2**63 or not isinstance(record, str) or not record.strip():
        return None
    text = _library_expiry(data) if expiry else _submission_result(data)
    if not text:
        return None
    if expiry:
        app = await library_web_app()
        if not app:
            text += f"\n\n{_PACKAGE_WEB_TIP}"
        button = InlineKeyboardButton(_PACKAGE_BUTTON, web_app=app) if app else None
    elif data["status"] == "approved":
        button = InlineKeyboardButton("💰 我的积分", callback_data="submit:points:1")
    else:
        button = InlineKeyboardButton("📝 我的投稿", callback_data=_HISTORY)
    try:
        await bot.send_message(
            chat_id=actor, text=text, parse_mode="HTML",
            reply_markup=InlineKeyboardMarkup([[button]]) if button else None,
            link_preview_options=LinkPreviewOptions(is_disabled=True),
        )
    except Exception as exc:
        event = "hidden_library_expiry" if expiry else data["status"]
        logger.error("投稿或兑换包通知失败 event=%s errorType=%s", event, type(exc).__name__)
        return {"ok": False, "sent": False, "error": "send_failed"}
    return {"ok": True, "sent": True}
