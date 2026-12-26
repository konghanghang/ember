import logging
import time
from html import escape

from telegram import InlineKeyboardButton, InlineKeyboardMarkup, Update
from telegram.ext import ContextTypes

from app.clients import api_client
from app.formatters.message_formatter import (
    format_latest_media,
    format_payment_plans,
    format_profile_analytics,
    format_ranking_message,
    format_server_info,
    format_user_subscriptions,
    make_menu_back_keyboard,
)

logger = logging.getLogger(__name__)

MYSUBS_PAGE_SIZE = 5
RESUBMIT_PROMPT_TTL_SECONDS = 300
_pending_resubmits: dict[tuple[int, int], tuple[str, str, float]] = {}


def _private_only_tip() -> str:
    return "⚠️ 请在私聊中使用此命令"


async def _edit_or_reply(
    query,
    text: str,
    reply_markup: InlineKeyboardMarkup | None = None,
) -> None:
    """更新回调原消息；不可编辑时降级为发送新消息。"""
    try:
        await query.edit_message_text(text, parse_mode="HTML", reply_markup=reply_markup)
    except Exception as err:
        if "message is not modified" in str(err).lower():
            return
        logger.warning("编辑自助面板消息失败，降级为新消息: err=%s", err)
        if query.message is not None:
            await query.message.reply_text(text, parse_mode="HTML", reply_markup=reply_markup)


def _prune_expired_resubmits(now: float) -> None:
    expired = [key for key, item in _pending_resubmits.items() if item[2] <= now]
    for key in expired:
        _pending_resubmits.pop(key, None)


def _build_mysubs_keyboard(payload: dict) -> InlineKeyboardMarkup:
    items = payload.get("data") or []
    page = int(payload.get("page", 1) or 1)
    total_pages = max(int(payload.get("totalPages", 1) or 1), 1)
    rows: list[list[InlineKeyboardButton]] = []

    for idx, item in enumerate(items, start=1):
        sub_id = str(item.get("id") or "").strip()
        if not sub_id:
            continue
        status = str(item.get("status") or "").upper()
        if status == "PENDING":
            rows.append([
                InlineKeyboardButton(f"🗑 取消 #{idx}", callback_data=f"mysub:cancel:{sub_id}:{page}"),
            ])
        elif status == "REJECTED":
            rows.append([
                InlineKeyboardButton(f"🔁 重提 #{idx}", callback_data=f"mysub:resub:{sub_id}"),
            ])

    nav_row: list[InlineKeyboardButton] = []
    if page > 1:
        nav_row.append(InlineKeyboardButton("⬅ 上一页", callback_data=f"mysub:page:{page - 1}"))
    if page < total_pages:
        nav_row.append(InlineKeyboardButton("下一页 ➡", callback_data=f"mysub:page:{page + 1}"))
    if nav_row:
        rows.append(nav_row)

    rows.append([InlineKeyboardButton("↩ 返回主菜单", callback_data="menu:home")])
    return InlineKeyboardMarkup(rows)


def _build_latest_keyboard(current_type: str) -> InlineKeyboardMarkup:
    movie_label = "• 电影 •" if current_type != "Series" else "电影"
    series_label = "• 剧集 •" if current_type == "Series" else "剧集"
    return InlineKeyboardMarkup([
        [
            InlineKeyboardButton(f"🎬 {movie_label}", callback_data="latest:Movie"),
            InlineKeyboardButton(f"📺 {series_label}", callback_data="latest:Series"),
        ],
        [InlineKeyboardButton("↩ 返回主菜单", callback_data="menu:home")],
    ])


def _build_stats_keyboard(current_range: str) -> InlineKeyboardMarkup:
    r7_label = "• 近 7 天 •" if current_range == "7d" else "近 7 天"
    r30_label = "• 近 30 天 •" if current_range != "7d" else "近 30 天"
    return InlineKeyboardMarkup([
        [
            InlineKeyboardButton(f"📅 {r7_label}", callback_data="stats:7d"),
            InlineKeyboardButton(f"📆 {r30_label}", callback_data="stats:30d"),
        ],
        [InlineKeyboardButton("↩ 返回主菜单", callback_data="menu:home")],
    ])


def _build_rank_keyboard(current_period: str) -> InlineKeyboardMarkup:
    daily_label = "• 日榜 •" if current_period != "weekly" else "日榜"
    weekly_label = "• 周榜 •" if current_period == "weekly" else "周榜"
    return InlineKeyboardMarkup([
        [
            InlineKeyboardButton(f"🔥 {daily_label}", callback_data="rank:daily"),
            InlineKeyboardButton(f"🏆 {weekly_label}", callback_data="rank:weekly"),
        ],
        [InlineKeyboardButton("↩ 返回主菜单", callback_data="menu:home")],
    ])


def _build_buy_keyboard(plans: list) -> InlineKeyboardMarkup:
    rows: list[list[InlineKeyboardButton]] = []
    for idx, plan in enumerate(plans, start=1):
        plan_id = str(plan.get("id") or "").strip()
        if not plan_id or not plan.get("purchasable", True):
            continue
        name = str(plan.get("name") or f"方案 {idx}")[:24]
        rows.append([InlineKeyboardButton(f"💳 购买 {idx}. {name}", callback_data=f"buy:{plan_id}")])
    rows.append([InlineKeyboardButton("↩ 返回主菜单", callback_data="menu:home")])
    return InlineKeyboardMarkup(rows)


async def _render_mysubs(telegram_id: int, page: int = 1) -> tuple[str, InlineKeyboardMarkup]:
    result = await api_client.get_user_subscriptions(telegram_id, page=page, page_size=MYSUBS_PAGE_SIZE)
    if result is None:
        return "❌ 求片列表暂不可用，请稍后重试", make_menu_back_keyboard()
    if "error" in result:
        return f"❌ {escape(str(result['error']))}", make_menu_back_keyboard()
    return format_user_subscriptions(result), _build_mysubs_keyboard(result)


async def _render_latest(telegram_id: int, media_type: str = "Movie") -> tuple[str, InlineKeyboardMarkup]:
    result = await api_client.get_latest_media(telegram_id, media_type=media_type, limit=10)
    if result is None:
        return "❌ 最近入库暂不可用，请稍后重试", make_menu_back_keyboard()
    if "error" in result:
        return f"❌ {escape(str(result['error']))}", make_menu_back_keyboard()
    return format_latest_media(result), _build_latest_keyboard(media_type)


async def _render_stats(telegram_id: int, range_key: str = "30d") -> tuple[str, InlineKeyboardMarkup]:
    result = await api_client.get_profile_analytics(telegram_id, range_key=range_key)
    if result is None:
        return "❌ 观看画像暂不可用，请稍后重试", make_menu_back_keyboard()
    if "error" in result:
        return f"❌ {escape(str(result['error']))}", make_menu_back_keyboard()
    return format_profile_analytics(result), _build_stats_keyboard(range_key)


async def _render_rank(telegram_id: int, period: str = "daily") -> tuple[str, InlineKeyboardMarkup]:
    result = await api_client.get_latest_ranking(telegram_id, period=period)
    if result is None:
        return "❌ 排行榜暂不可用，请稍后重试", make_menu_back_keyboard()
    if "error" in result:
        return f"❌ {escape(str(result['error']))}", make_menu_back_keyboard()
    return format_ranking_message(result), _build_rank_keyboard(period)


async def _render_buy(telegram_id: int) -> tuple[str, InlineKeyboardMarkup]:
    result = await api_client.get_payment_plans(telegram_id)
    if result is None:
        return "❌ 方案列表暂不可用，请稍后重试", make_menu_back_keyboard()
    if "error" in result:
        return f"❌ {escape(str(result['error']))}", make_menu_back_keyboard()
    plans = result.get("data") or []
    return format_payment_plans(plans), _build_buy_keyboard(plans)


async def _render_server(telegram_id: int) -> tuple[str, InlineKeyboardMarkup]:
    result = await api_client.get_server_info(telegram_id)
    if result is None:
        return "❌ 服务器信息暂不可用，请稍后重试", make_menu_back_keyboard()
    if "error" in result:
        return f"❌ {escape(str(result['error']))}", make_menu_back_keyboard()
    return format_server_info(result), make_menu_back_keyboard()


async def render_menu_self_service(query, action: str) -> bool:
    """承接主菜单中新增的自助服务按钮回调；命中返回 True。"""
    telegram_id = query.from_user.id
    if action == "menu:mysubs":
        text, markup = await _render_mysubs(telegram_id, page=1)
    elif action == "menu:latest":
        text, markup = await _render_latest(telegram_id, media_type="Movie")
    elif action == "menu:stats":
        text, markup = await _render_stats(telegram_id, range_key="30d")
    elif action == "menu:rank":
        text, markup = await _render_rank(telegram_id, period="daily")
    elif action == "menu:buy":
        text, markup = await _render_buy(telegram_id)
    elif action == "menu:server":
        text, markup = await _render_server(telegram_id)
    else:
        return False

    await _edit_or_reply(query, text, markup)
    return True


async def handle_mysubs(update: Update, context: ContextTypes.DEFAULT_TYPE) -> None:
    """处理 /mysubs 私聊命令，展示本人求片列表与取消/重提按钮。"""
    del context
    message = update.message
    if message is None or message.from_user is None:
        return
    if message.chat.type != "private":
        await message.reply_text(_private_only_tip())
        return
    text, markup = await _render_mysubs(message.from_user.id, page=1)
    await message.reply_text(text, parse_mode="HTML", reply_markup=markup)


async def handle_mysubs_callback(update: Update, context: ContextTypes.DEFAULT_TYPE) -> None:
    """处理 mysub:* 回调：分页、取消 PENDING 订阅及触发 REJECTED 订阅重提备注录入。"""
    del context
    query = update.callback_query
    if query is None or query.data is None or query.from_user is None:
        return
    if query.message is not None and query.message.chat.type != "private":
        await query.answer("请在私聊中使用此功能", show_alert=True)
        return

    parts = query.data.split(":")
    if len(parts) < 3:
        await query.answer()
        return

    action = parts[1]
    telegram_id = query.from_user.id

    if action == "page":
        await query.answer()
        try:
            page = max(int(parts[2]), 1)
        except ValueError:
            page = 1
        text, markup = await _render_mysubs(telegram_id, page=page)
        await _edit_or_reply(query, text, markup)
        return

    if action == "cancel":
        sub_id = parts[2]
        page = 1
        if len(parts) >= 4:
            try:
                page = max(int(parts[3]), 1)
            except ValueError:
                page = 1
        res = await api_client.delete_user_subscription(telegram_id, sub_id)
        if res is None:
            await query.answer("服务暂不可用，请稍后重试", show_alert=True)
            return
        if "error" in res:
            await query.answer(str(res["error"]), show_alert=True)
            text, markup = await _render_mysubs(telegram_id, page=page)
            await _edit_or_reply(query, text, markup)
            return
        await query.answer("已取消该求片订阅")
        text, markup = await _render_mysubs(telegram_id, page=page)
        await _edit_or_reply(query, text, markup)
        return

    if action == "resub":
        sub_id = parts[2]
        chat_id = query.message.chat_id if query.message is not None else telegram_id
        now = time.monotonic()
        _prune_expired_resubmits(now)
        _pending_resubmits[(chat_id, telegram_id)] = (sub_id, "", now + RESUBMIT_PROMPT_TTL_SECONDS)
        await query.answer()
        if query.message is not None:
            await query.message.reply_text(
                "🔁 请在 5 分钟内直接回复本次重新提交的补充说明（发送「取消」可放弃）：",
                parse_mode="HTML",
            )
        return

    await query.answer()


def has_pending_resubmit(chat_id: int, actor: int) -> bool:
    """检查当前私聊是否正在等待求片重提说明。"""
    _prune_expired_resubmits(time.monotonic())
    return (chat_id, actor) in _pending_resubmits


async def try_handle_pending_resubmit(update: Update, context: ContextTypes.DEFAULT_TYPE) -> bool:
    """若私聊用户处于求片重提备注输入态，消费本条文本并提交重提；未命中返回 False。"""
    del context
    message = update.message
    if message is None or message.from_user is None or message.chat.type != "private":
        return False

    key = (message.chat_id, message.from_user.id)
    now = time.monotonic()
    _prune_expired_resubmits(now)
    pending = _pending_resubmits.get(key)
    if pending is None:
        return False

    note = (message.text or "").strip()
    if not note:
        await message.reply_text("⚠️ 补充说明不能为空，请重新输入（发送「取消」可放弃）")
        return True

    if note in {"取消", "cancel", "CANCEL"}:
        _pending_resubmits.pop(key, None)
        await message.reply_text("已取消重新提交。", reply_markup=make_menu_back_keyboard())
        return True

    sub_id = pending[0]
    res = await api_client.resubmit_user_subscription(message.from_user.id, sub_id, note)
    if res is None:
        await message.reply_text("❌ 服务暂时不可用，请重新发送备注再试")
        return True

    _pending_resubmits.pop(key, None)
    if "error" in res:
        await message.reply_text(f"❌ {escape(str(res['error']))}", parse_mode="HTML", reply_markup=make_menu_back_keyboard())
        return True

    if res.get("autoApproved"):
        await message.reply_text(
            "✅ 求片已重新提交，并命中分组当日额度自动通过！",
            reply_markup=make_menu_back_keyboard(),
        )
    else:
        await message.reply_text(
            "✅ 求片已重新提交，请等待管理员审核。",
            reply_markup=make_menu_back_keyboard(),
        )
    return True


async def handle_latest(update: Update, context: ContextTypes.DEFAULT_TYPE) -> None:
    """处理 /latest 私聊命令，查看媒体库最近入库。"""
    del context
    message = update.message
    if message is None or message.from_user is None:
        return
    if message.chat.type != "private":
        await message.reply_text(_private_only_tip())
        return
    text, markup = await _render_latest(message.from_user.id, media_type="Movie")
    await message.reply_text(text, parse_mode="HTML", reply_markup=markup)


async def handle_latest_callback(update: Update, context: ContextTypes.DEFAULT_TYPE) -> None:
    """处理 latest:Movie / latest:Series 切换回调。"""
    del context
    query = update.callback_query
    if query is None or query.data is None or query.from_user is None:
        return
    if query.message is not None and query.message.chat.type != "private":
        await query.answer("请在私聊中使用此功能", show_alert=True)
        return
    await query.answer()
    media_type = "Series" if query.data == "latest:Series" else "Movie"
    text, markup = await _render_latest(query.from_user.id, media_type=media_type)
    await _edit_or_reply(query, text, markup)


async def handle_stats(update: Update, context: ContextTypes.DEFAULT_TYPE) -> None:
    """处理 /stats 私聊命令，查看本人观看画像。"""
    del context
    message = update.message
    if message is None or message.from_user is None:
        return
    if message.chat.type != "private":
        await message.reply_text(_private_only_tip())
        return
    text, markup = await _render_stats(message.from_user.id, range_key="30d")
    await message.reply_text(text, parse_mode="HTML", reply_markup=markup)


async def handle_stats_callback(update: Update, context: ContextTypes.DEFAULT_TYPE) -> None:
    """处理 stats:7d / stats:30d 切换回调。"""
    del context
    query = update.callback_query
    if query is None or query.data is None or query.from_user is None:
        return
    if query.message is not None and query.message.chat.type != "private":
        await query.answer("请在私聊中使用此功能", show_alert=True)
        return
    await query.answer()
    range_key = "7d" if query.data == "stats:7d" else "30d"
    text, markup = await _render_stats(query.from_user.id, range_key=range_key)
    await _edit_or_reply(query, text, markup)


async def handle_rank(update: Update, context: ContextTypes.DEFAULT_TYPE) -> None:
    """处理 /rank 私聊命令，主动查询最新一期播放排行榜。"""
    del context
    message = update.message
    if message is None or message.from_user is None:
        return
    if message.chat.type != "private":
        await message.reply_text(_private_only_tip())
        return
    text, markup = await _render_rank(message.from_user.id, period="daily")
    await message.reply_text(text, parse_mode="HTML", reply_markup=markup)


async def handle_rank_callback(update: Update, context: ContextTypes.DEFAULT_TYPE) -> None:
    """处理 rank:daily / rank:weekly 切换回调。"""
    del context
    query = update.callback_query
    if query is None or query.data is None or query.from_user is None:
        return
    if query.message is not None and query.message.chat.type != "private":
        await query.answer("请在私聊中使用此功能", show_alert=True)
        return
    await query.answer()
    period = "weekly" if query.data == "rank:weekly" else "daily"
    text, markup = await _render_rank(query.from_user.id, period=period)
    await _edit_or_reply(query, text, markup)


async def handle_buy(update: Update, context: ContextTypes.DEFAULT_TYPE) -> None:
    """处理 /buy 私聊命令，展示可购方案列表。"""
    del context
    message = update.message
    if message is None or message.from_user is None:
        return
    if message.chat.type != "private":
        await message.reply_text(_private_only_tip())
        return
    text, markup = await _render_buy(message.from_user.id)
    await message.reply_text(text, parse_mode="HTML", reply_markup=markup)


async def handle_buy_callback(update: Update, context: ContextTypes.DEFAULT_TYPE) -> None:
    """处理 buy:<planId> 回调，生成 Stripe Checkout 支付链接。"""
    del context
    query = update.callback_query
    if query is None or query.data is None or query.from_user is None:
        return
    if query.message is not None and query.message.chat.type != "private":
        await query.answer("请在私聊中使用此功能", show_alert=True)
        return

    plan_id = query.data[len("buy:"):].strip()
    if not plan_id:
        await query.answer("方案参数无效", show_alert=True)
        return

    res = await api_client.create_payment_checkout(query.from_user.id, plan_id)
    if res is None:
        await query.answer("支付服务暂不可用，请稍后重试", show_alert=True)
        return
    if "error" in res:
        await query.answer(str(res["error"]), show_alert=True)
        return

    checkout_url = str(res.get("url") or res.get("checkoutUrl") or "").strip()
    if not checkout_url:
        await query.answer("未获取到支付链接，请稍后重试", show_alert=True)
        return

    await query.answer()
    markup = InlineKeyboardMarkup([
        [InlineKeyboardButton("🔗 前往 Stripe 完成支付", url=checkout_url)],
        [InlineKeyboardButton("↩ 返回方案列表", callback_data="menu:buy")],
    ])
    await _edit_or_reply(
        query,
        "💳 <b>支付链接已生成</b>\n\n点击下方按钮前往 Stripe 完成支付，支付成功后系统将自动为您延长权益。",
        markup,
    )


async def handle_server(update: Update, context: ContextTypes.DEFAULT_TYPE) -> None:
    """处理 /server 私聊命令，查看 Emby 服务器地址与个人 115 摘要。"""
    del context
    message = update.message
    if message is None or message.from_user is None:
        return
    if message.chat.type != "private":
        await message.reply_text(_private_only_tip())
        return
    text, markup = await _render_server(message.from_user.id)
    await message.reply_text(text, parse_mode="HTML", reply_markup=markup)
