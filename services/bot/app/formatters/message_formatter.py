import os
from datetime import datetime, timezone
from html import escape, unescape
from zoneinfo import ZoneInfo, ZoneInfoNotFoundError

from telegram import InlineKeyboardButton, InlineKeyboardMarkup, WebAppInfo

TELEGRAM_TEXT_LIMIT = 4096
TELEGRAM_CAPTION_LIMIT = 1024
_SUBSCRIPTION_NAME_LIMIT = 160
_SUBSCRIPTION_NOTE_LIMIT = 500
_RESULT_REASON_LIMIT = 500
_SEARCH_OVERVIEW_LIMIT = 300
_SEARCH_QUERY_LIMIT_CAPTION = 80
_SEARCH_QUERY_LIMIT_TEXT = 160
_TEXT_TRUNCATION_SUFFIX = "..."
_DEFAULT_DISPLAY_TIMEZONE = "Asia/Shanghai"


def _format_media_type(media_type: str) -> str:
    if media_type == "MOVIE":
        return "电影"
    if media_type == "TV":
        return "电视剧"
    return media_type


def _format_registration_mode(mode: str) -> str:
    if mode == "invite":
        return "邀请码注册"
    if mode == "open":
        return "开放注册"
    return mode or "-"


def _truncate_text(value: str, limit: int) -> str:
    if limit <= 0:
        return ""
    if len(value) <= limit:
        return value
    if limit <= len(_TEXT_TRUNCATION_SUFFIX):
        return value[:limit]
    return value[: limit - len(_TEXT_TRUNCATION_SUFFIX)] + _TEXT_TRUNCATION_SUFFIX


def _escape_truncated_text(value: str, limit: int) -> str:
    """按解析后文本预算裁剪字段，再转义成 Telegram HTML。"""
    if limit <= 0:
        return ""
    if len(value) <= limit:
        return escape(value)
    if limit <= len(_TEXT_TRUNCATION_SUFFIX):
        return escape(_TEXT_TRUNCATION_SUFFIX[:limit])
    return escape(value[: limit - len(_TEXT_TRUNCATION_SUFFIX)] + _TEXT_TRUNCATION_SUFFIX)


def _html_text_length(value: str) -> int:
    """计算 Telegram HTML 解析后的可见文本长度，用于 Bot API 长度预算。"""
    length = 0
    index = 0
    while index < len(value):
        char = value[index]
        if char == "<":
            end = value.find(">", index + 1)
            if end == -1:
                length += 1
                index += 1
            else:
                index = end + 1
            continue
        if char == "&":
            end = value.find(";", index + 1)
            if end != -1:
                length += len(unescape(value[index : end + 1]))
                index = end + 1
            else:
                length += 1
                index += 1
            continue
        length += 1
        index += 1
    return length


def _clamp_html_to_text_budget(value: str, limit: int) -> str:
    """按 Telegram 解析后文本预算裁剪 HTML，保留合法标签和完整实体。"""
    if limit <= 0:
        return ""
    if _html_text_length(value) <= limit:
        return value
    if limit <= len(_TEXT_TRUNCATION_SUFFIX):
        return _TEXT_TRUNCATION_SUFFIX[:limit]

    suffix = _TEXT_TRUNCATION_SUFFIX
    text_budget = limit - len(suffix)
    stack: list[str] = []
    result: list[str] = []
    visible_length = 0
    index = 0

    while index < len(value) and visible_length < text_budget:
        char = value[index]
        if char == "<":
            end = value.find(">", index + 1)
            if end == -1:
                break
            token = value[index : end + 1]
            lower = token.lower()
            if lower.startswith("</"):
                tag = lower[2:-1].strip().split()[0] if lower[2:-1].strip() else ""
                result.append(token)
                if stack and stack[-1] == tag:
                    stack.pop()
            else:
                tag = lower[1:-1].strip().split()[0].rstrip("/") if lower[1:-1].strip() else ""
                result.append(token)
                if tag and not lower.endswith("/>"):
                    stack.append(tag)
            index = end + 1
            continue

        if char == "&":
            end = value.find(";", index + 1)
            token = value[index : end + 1] if end != -1 else char
            token_visible_length = len(unescape(token)) if end != -1 else 1
            next_index = end + 1 if end != -1 else index + 1
        else:
            token = char
            token_visible_length = 1
            next_index = index + 1

        if visible_length + token_visible_length > text_budget:
            break
        result.append(token)
        visible_length += token_visible_length
        index = next_index

    result.append(suffix)
    result.extend(f"</{tag}>" for tag in reversed(stack))
    return "".join(result)


def clamp_telegram_html(value: str, *, is_caption: bool = False) -> str:
    """按 Telegram text/caption 解析后文本预算裁剪，并保持 HTML 结构完整。"""
    limit = TELEGRAM_CAPTION_LIMIT if is_caption else TELEGRAM_TEXT_LIMIT
    return _clamp_html_to_text_budget(value, limit)


def _format_result_with_budget(original_text: str, result: str, *, is_caption: bool) -> str:
    """保留审批终态文本，必要时只压缩前面的原审批消息。"""
    limit = TELEGRAM_CAPTION_LIMIT if is_caption else TELEGRAM_TEXT_LIMIT
    separator = "\n\n────────────────────\n"
    result_text = _clamp_html_to_text_budget(result, max(0, limit - _html_text_length(separator)))
    original_limit = max(0, limit - _html_text_length(separator) - _html_text_length(result_text))
    original = _clamp_html_to_text_budget(original_text.strip(), original_limit)
    return f"{original}{separator}{result_text}" if original else result_text


def format_subscription_message(data: dict) -> tuple[str, InlineKeyboardMarkup]:
    media_type = _format_media_type(data.get("type", ""))
    name = escape(_truncate_text(str(data.get("name", "")), _SUBSCRIPTION_NAME_LIMIT))
    user_name = escape(str(data.get("userName", "") or "-"))
    tmdb_id = escape(str(data.get("tmdbId", "")))
    season = int(data.get("season", 0) or 0)
    note = _truncate_text(str(data.get("note", "") or "").strip(), _SUBSCRIPTION_NOTE_LIMIT)

    lines = [
        "🎬 <b>新的求片请求</b>",
        "",
        f"📌 <b>{name}</b>",
        f"🎭 类型：{media_type}",
        f"👤 用户：{user_name}",
        f"🔗 TMDB：<a href='https://www.themoviedb.org/{'movie' if data.get('type') == 'MOVIE' else 'tv'}/{tmdb_id}'>#{tmdb_id}</a>",
    ]

    if season > 0:
        lines.append(f"📺 季：第 {season} 季")

    if note != "":
        lines.append(f"💬 备注：{escape(note)}")

    keyboard = InlineKeyboardMarkup(
        [
            [
                InlineKeyboardButton(
                    "✅ 通过", callback_data=f"approve:{data.get('id', '')}"
                ),
                InlineKeyboardButton(
                    "❌ 拒绝", callback_data=f"reject:{data.get('id', '')}"
                ),
            ]
        ]
    )

    return clamp_telegram_html("\n".join(lines), is_caption=True), keyboard


def format_auto_approved_subscription_message(data: dict) -> str:
    media_type = _format_media_type(data.get("type", ""))
    name = escape(_truncate_text(str(data.get("name", "")), _SUBSCRIPTION_NAME_LIMIT))
    user_name = escape(str(data.get("userName", "") or "-"))
    tmdb_id = escape(str(data.get("tmdbId", "")))
    season = int(data.get("season", 0) or 0)
    note = _truncate_text(str(data.get("note", "") or "").strip(), _SUBSCRIPTION_NOTE_LIMIT)
    plan_group_name = escape(str(data.get("planGroupName", "") or "").strip())
    plan_group_key = escape(str(data.get("planGroupKey", "") or "").strip())
    ordinal = int(data.get("autoApprovedOrdinal", 0) or 0)
    daily_limit = int(data.get("dailyLimit", 0) or 0)
    reviewed_at = _format_expiry(data.get("reviewedAt"))

    plan_group_display = plan_group_name or plan_group_key or "-"
    quota_display = "-"
    if ordinal > 0 and daily_limit > 0:
        quota_display = f"今日第 {ordinal}/{daily_limit} 条"
    elif daily_limit > 0:
        quota_display = f"每日额度 {daily_limit} 条"

    lines = [
        "⚡ <b>订阅已自动通过</b>",
        "",
        f"📌 <b>{name}</b>",
        f"🎭 类型：{media_type}",
        f"👤 用户：{user_name}",
        f"🧩 分组：{plan_group_display}",
        f"📊 原因：命中分组自动通过额度（{quota_display}）",
        f"🔗 TMDB：<a href='https://www.themoviedb.org/{'movie' if data.get('type') == 'MOVIE' else 'tv'}/{tmdb_id}'>#{tmdb_id}</a>",
    ]

    if season > 0:
        lines.append(f"📺 季：第 {season} 季")
    if reviewed_at != "永不过期":
        lines.append(f"🕒 通过时间：{reviewed_at}")
    if note != "":
        lines.append(f"💬 备注：{escape(note)}")

    return clamp_telegram_html("\n".join(lines), is_caption=True)


def format_registration_message(data: dict) -> str:
    user_name = escape(str(data.get("userName", "") or "-"))
    email = escape(str(data.get("email", "") or "-"))
    emby_id = escape(str(data.get("embyId", "") or "-"))
    mode = escape(_format_registration_mode(str(data.get("registrationMode", ""))))
    expires_at = _format_expiry(data.get("expiresAt"))

    lines = [
        "🆕 <b>新用户注册成功</b>",
        "",
        f"👤 用户名：{user_name}",
        f"📧 邮箱：{email}",
        f"🧾 Emby ID：<code>{emby_id}</code>",
        f"🛂 注册方式：{mode}",
        f"⏳ 到期时间：{expires_at}",
    ]
    return clamp_telegram_html("\n".join(lines))


def format_user_disabled_message(data: dict) -> str:
    """格式化用户自动禁用管理员通知，保号失效场景附带观看统计。"""
    user_name = escape(str(data.get("userName", "") or "-"))
    emby_id = escape(str(data.get("embyId", "") or "-"))
    reason = str(data.get("reason", "") or "").strip()
    reason_label = {
        "watch_retention": "观看保号未达标",
        "expired_user_check": "权益已到期",
    }.get(reason, escape(reason) if reason else "自动规则")
    plan_group = escape(str(data.get("planGroupName") or data.get("planGroup") or "-"))
    business_tz = str(data.get("businessTimezone", "") or "").strip() or None
    disabled_at = _format_expiry(data.get("disabledAt"), business_timezone=business_tz)

    lines = [
        "🚫 <b>用户已自动禁用</b>",
        "",
        f"👤 用户名：{user_name}",
        f"🧾 Emby ID：<code>{emby_id}</code>",
        f"🏷 所属分组：{plan_group}",
        f"📌 禁用原因：{reason_label}",
    ]
    watched_seconds = data.get("watchedSeconds")
    period_days = int(data.get("periodDays", 0) or 0)
    min_minutes = int(data.get("minMinutes", 0) or 0)
    if reason == "watch_retention" and watched_seconds is not None and period_days > 0 and min_minutes > 0:
        secs = max(int(watched_seconds), 0)
        mins, rem = divmod(secs, 60)
        if mins > 0 and rem > 0:
            watched_text = f"{mins}分{rem}秒"
        elif mins > 0:
            watched_text = f"{mins}分钟"
        else:
            watched_text = f"{rem}秒"
        lines.append(f"⏱ 考核统计：近 {period_days} 天观看 {watched_text}（要求 ≥ {min_minutes} 分钟）")
    lines.append(f"🕒 禁用时间：{disabled_at}")
    return clamp_telegram_html("\n".join(lines))


def _format_currency(amount: int, currency: str) -> str:
    normalized = (currency or "USD").upper()
    symbol_map = {
        "USD": "$",
        "CNY": "¥",
        "HKD": "HK$",
    }
    symbol = symbol_map.get(normalized, f"{normalized} ")
    major = amount / 100
    return f"{symbol}{major:.2f}"


def _get_display_timezone() -> ZoneInfo | timezone:
    tz_name = (os.getenv("TZ", _DEFAULT_DISPLAY_TIMEZONE) or "").strip() or _DEFAULT_DISPLAY_TIMEZONE
    try:
        return ZoneInfo(tz_name)
    except ZoneInfoNotFoundError:
        try:
            return ZoneInfo(_DEFAULT_DISPLAY_TIMEZONE)
        except ZoneInfoNotFoundError:
            return timezone.utc


def _parse_datetime(value: str) -> datetime | None:
    normalized = value.strip()
    if normalized == "":
        return None
    if normalized.endswith("Z"):
        normalized = normalized[:-1] + "+00:00"
    try:
        parsed = datetime.fromisoformat(normalized)
    except ValueError:
        return None
    if parsed.tzinfo is None:
        return parsed.replace(tzinfo=timezone.utc)
    return parsed


def _format_expiry(value: str | None, *, date_only: bool = False, business_timezone: str | None = None) -> str:
    """按 API 指定的全局业务时区展示权益；旧通知沿用原有显示配置。"""
    raw = str(value or "").strip()
    if raw == "":
        return "永不过期"
    parsed = _parse_datetime(raw)
    if parsed is None:
        fallback = raw.replace("T", " ")
        return escape(fallback[:10] if date_only else fallback[:19])
    local_value = parsed.astimezone(ZoneInfo(business_timezone) if business_timezone else _get_display_timezone())
    pattern = "%Y-%m-%d" if date_only else "%Y-%m-%d %H:%M:%S"
    return escape(local_value.strftime(pattern))


def format_points_bonus(bonus: int | None) -> str:
    """到账总分已含额外奖励，仅在实际发放时说明组成。"""
    return f"（其中额外奖励 {bonus} 积分）" if bonus and bonus > 0 else ""


def format_user_points(page: dict) -> str:
    """私聊流水按业务时区展示，避免透传管理备注、内部 ID 或操作员身份。"""
    reasons = {"submission_approved": "投稿奖励", "admin_adjust": "人工调整", "hidden_library_redeem": "资料库兑换包"}
    lines = ["💰 我的积分", f"当前积分：{page['balance']}"]
    if not page["data"]:
        lines.append("暂无积分记录。")
    for item in page["data"]:
        reason = reasons.get(item["reasonType"], "积分变动")
        when = _format_expiry(item["createdAt"], business_timezone=page["businessTimezone"])
        bonus = format_points_bonus(item.get("bonusPoints")) if item["reasonType"] == "submission_approved" else ""
        lines.append(f"\n{when}\n{reason} {item['delta']:+d}{bonus} · 余额 {item['balanceAfter']}")
    return "\n".join(lines)


def format_payment_message(data: dict) -> str:
    """按订单快照展示各项权益，组合或永久套餐不使用单一天数摘要。"""
    user_name = escape(str(data.get("userName", "") or "-"))
    plan_name = escape(str(data.get("planName", "") or "-"))
    amount = int(data.get("amount", 0) or 0)
    currency = str(data.get("currency", "") or "USD")
    days = int(data.get("days", 0) or 0)
    payment_id = escape(str(data.get("paymentId", "") or "-"))
    old_expires_at = _format_expiry(data.get("oldExpiresAt"), business_timezone=data.get("businessTimezone"))
    new_expires_at = _format_expiry(data.get("newExpiresAt"), business_timezone=data.get("businessTimezone"))

    lines = [
        "💰 <b>支付成功</b>",
        "",
        f"👤 用户：{user_name}",
        f"📦 方案：{plan_name}",
        f"💵 金额：{escape(_format_currency(amount, currency))}",
        f"📅 延长：<b>{days}</b> 天",
        f"⏳ 原到期：{old_expires_at}",
        f"✅ 新到期：{new_expires_at}",
        f"🧾 支付记录：<code>{payment_id}</code>",
    ]

    if data.get("benefits"):
        lines = [line for line in lines if not line.startswith(("📅 延长：", "⏳ 原到期：", "✅ 新到期："))]
        for benefit in data["benefits"]:
            name = escape(str(benefit.get("planGroupName") or benefit.get("planGroup") or ""))
            duration = "永久" if benefit.get("validityType") == "permanent" else f"{int(benefit.get('durationDays') or 0)} 天"
            lines.append(f"• {name}：{duration}")
    return clamp_telegram_html("\n".join(lines))


def format_result_message(original_text: str, action: str, reason: str | None = None) -> str:
    result = "✅ 已通过" if action == "approve" else "❌ 已拒绝"
    if action == "reject" and reason:
        reason_budget = max(0, TELEGRAM_CAPTION_LIMIT - len(result) - len("\n📝 原因："))
        result = f"{result}\n📝 原因：{_escape_truncated_text(reason.strip(), min(_RESULT_REASON_LIMIT, reason_budget))}"
    return _format_result_with_budget(original_text, result, is_caption=True)


def format_subscription_result_message(data: dict) -> str:
    status = str(data.get("status", "") or "").upper()
    media_type = _format_media_type(str(data.get("type", "") or ""))
    name = escape(_truncate_text(str(data.get("name", "") or "-"), _SUBSCRIPTION_NAME_LIMIT))
    tmdb_id = escape(str(data.get("tmdbId", "") or "-"))
    season = int(data.get("season", 0) or 0)
    reject_reason = str(data.get("rejectReason", "") or "").strip()
    reviewed_at = _format_expiry(data.get("reviewedAt"))
    ingested_at = _format_expiry(data.get("ingestedAt"))

    if status == "APPROVED":
        title = "✅ <b>订阅已审核通过</b>"
        status_line = "当前状态：已通过，等待入库"
    elif status == "REJECTED":
        title = "❌ <b>订阅已被拒绝</b>"
        status_line = "当前状态：已拒绝"
    elif status == "INGESTED":
        title = "📦 <b>订阅内容已入库</b>"
        status_line = "当前状态：已入库"
    else:
        title = "ℹ️ <b>订阅状态更新</b>"
        status_line = f"当前状态：{escape(status or '-')}"

    lines = [
        title,
        "",
        f"📌 <b>{name}</b>",
        f"🎭 类型：{media_type}",
        f"🔗 TMDB：<a href='https://www.themoviedb.org/{'movie' if data.get('type') == 'MOVIE' else 'tv'}/{tmdb_id}'>#{tmdb_id}</a>",
    ]

    if season > 0:
        lines.append(f"📺 季：第 {season} 季")

    lines.extend(["", status_line])

    if status in ("APPROVED", "REJECTED") and reviewed_at != "永不过期":
        lines.append(f"🕒 审核时间：{reviewed_at}")
    if status == "REJECTED" and reject_reason:
        prefix = "📝 拒绝原因："
        base_text = "\n".join(lines + [prefix])
        reason_budget = max(0, TELEGRAM_CAPTION_LIMIT - _html_text_length(base_text))
        lines.append(f"{prefix}{_escape_truncated_text(reject_reason, min(_RESULT_REASON_LIMIT, reason_budget))}")
    if status == "INGESTED" and ingested_at != "永不过期":
        lines.append(f"📥 入库时间：{ingested_at}")

    return clamp_telegram_html("\n".join(lines), is_caption=True)


def format_bind_success(data: dict) -> str:
    username = escape(str(data.get("username", "") or ""))
    return clamp_telegram_html(
        (
        "✅ <b>绑定成功</b>\n\n"
        f"👤 已绑定账号：<b>{username}</b>"
        )
    )


def format_account_info(data: dict) -> str:
    """展示当前访问状态和独立权益，不自行触发或推断分组回退。"""
    username = escape(str(data.get("username", "") or ""))
    email = escape(str(data.get("email", "") or "-"))
    is_expired = bool(data.get("isExpired", False))
    is_active = bool(data.get("isActive", True))
    emby_disabled = bool(data.get("embyDisabled", False))
    expires_at = str(data.get("expiresAt", "") or "")

    business_timezone = data.get("businessTimezone") or None
    expires_display = _format_expiry(expires_at, date_only=True, business_timezone=business_timezone) if expires_at else "永久有效"
    if data.get("resourceAccessGranted") is False:
        expires_display = "无有效权益"

    if not is_expired and is_active and not emby_disabled:
        status_emoji = "🟢"
        status_text = "正常"
    elif is_expired:
        status_emoji = "🔴"
        status_text = "已过期"
    else:
        status_emoji = "🔴"
        status_text = "已禁用"

    lines = [
        "📋 <b>账号信息</b>",
        "",
        f"👤 用户名：<b>{username}</b>",
        f"📧 邮箱：{email}",
        f"{status_emoji} 状态：{status_text}",
        f"⏳ 有效期至：{expires_display}",
    ]

    for entitlement in data.get("entitlements") or []:
        group = str(entitlement.get("planGroup") or "")
        name = escape(str(entitlement.get("planGroupName") or group))
        current = "（当前）" if group == data.get("currentPlanGroup") and not entitlement.get("watchRetentionInvalidatedAt") else ""
        deadline = "永久" if entitlement.get("validityType") == "permanent" else _format_expiry(entitlement.get("expiresAt"), date_only=True, business_timezone=business_timezone)
        # 永久只是期限类型；观看保号失效后不能继续显示为永久可用。
        if entitlement.get("watchRetentionInvalidatedAt"):
            deadline = "观看要求未达标，权益已失效"
        lines.append(f"• {name}{current}：{deadline}")

    if is_expired:
        lines.append("")
        lines.append("💡 使用 /redeem <code>兑换码</code> 续期")

    return clamp_telegram_html("\n".join(lines))


def format_redeem_success(data: dict) -> str:
    """按兑换权益类型展示结果，永久权益与兑换码截止时间无关。"""
    if data.get("validityType") == "permanent":
        return "🎉 <b>兑换成功</b>\n\n📅 权益有效期：<b>永久</b>"
    days = int(data.get("days", 0) or 0)
    expires_at = str(data.get("expiresAt", "") or "")
    expires_display = _format_expiry(expires_at, date_only=True) if expires_at else "-"

    return clamp_telegram_html(
        (
        "🎉 <b>兑换成功</b>\n\n"
        f"📅 续期天数：<b>{days}</b> 天\n"
        f"⏳ 新到期时间：{expires_display}"
        )
    )


def _format_duration(seconds: int) -> str:
    """将秒数格式化为可读时长"""
    if seconds <= 0:
        return "0m"

    minutes = (seconds + 59) // 60
    hours = minutes // 60
    minutes = minutes % 60
    if hours > 24:
        days = hours // 24
        hours = hours % 24
        return f"{days}天{hours}h{minutes}m"
    if hours > 0:
        return f"{hours}h{minutes}m"
    return f"{minutes}m"


def _format_ranking_section(heading: str, items: list[dict]) -> list[str]:
    """将单个榜单分组渲染为标题加单行紧凑列表；前三名奖牌加粗，兼容推送（name/count）与查询（itemName/playCount）。"""
    medals = {1: "🥇", 2: "🥈", 3: "🥉"}
    rows: list[str] = []
    for item in items:
        rank = int(item.get("rank", 0) or 0)
        name = escape(str(item.get("name") or item.get("itemName") or ""))
        duration = escape(_format_duration(int(item.get("duration", 0) or 0)))
        raw_count = item.get("count") if item.get("count") is not None else item.get("playCount", 0)
        count = int(raw_count or 0)
        if rank in medals:
            rows.append(f"{medals[rank]} <b>{name}</b> — {duration} · {count}次")
        else:
            rows.append(f"{rank}. {name} — {duration} · {count}次")
    return [heading, *rows]


def format_ranking_message(data: dict) -> str:
    """格式化播放日榜/周榜为 Telegram HTML 紧凑列表，保留业务时区生成时间与旧载荷时间兼容。"""
    period = data.get("period", "daily")
    title = "日榜" if period == "daily" else "周榜"
    period_start = str(data.get("periodStart", "") or "")
    period_end = str(data.get("periodEnd", "") or "")
    cutoff_at = str(data.get("cutoffAt", "") or "").strip()
    snapshot_at = str(data.get("snapshotAt", "") or "").strip()
    total_duration = int(data.get("totalDuration", 0) or 0)

    date_text = (
        escape(period_start)
        if period_start == period_end
        else f"{escape(period_start)} ~ {escape(period_end)}"
    )
    generated_at = ""
    if snapshot_at:
        try:
            parsed = datetime.fromisoformat(snapshot_at.replace("Z", "+00:00"))
            if parsed.tzinfo is not None:
                generated_at = parsed.strftime("%Y-%m-%d %H:%M")
        except ValueError:
            pass

    meta_parts: list[str] = []
    if date_text:
        meta_parts.append(f"📅 {date_text}")
    meta_parts.append(f"⏱ 总时长 {escape(_format_duration(total_duration))}")
    if generated_at:
        meta_parts.append(f"生成于 {escape(generated_at)}")
    elif cutoff_at:
        meta_parts.append(f"截至 {escape(cutoff_at)}")

    lines: list[str] = [
        f"🏆 <b>Ember 播放{title}</b>",
        f"<i>{' · '.join(meta_parts)}</i>",
    ]

    movies = data.get("movies", []) or []
    episodes = data.get("episodes", []) or []

    if movies:
        lines.append("")
        lines.extend(_format_ranking_section("🎬 <b>电影 TOP 10</b>", movies))

    if episodes:
        lines.append("")
        lines.extend(_format_ranking_section("📺 <b>剧集 TOP 10</b>", episodes))

    if not movies and not episodes:
        lines.append("")
        lines.append("📭 暂无播放数据")

    return clamp_telegram_html("\n".join(lines))


def format_search_results(
    results: list[dict],
    query: str,
    *,
    is_caption: bool = True,
) -> tuple[str, InlineKeyboardMarkup]:
    """格式化搜索结果列表，并按目标载荷类型控制字段预算。"""
    limit = TELEGRAM_CAPTION_LIMIT if is_caption else TELEGRAM_TEXT_LIMIT
    query_limit = _SEARCH_QUERY_LIMIT_CAPTION if is_caption else _SEARCH_QUERY_LIMIT_TEXT

    lines = [
        f"🔍 搜索 <b>{_escape_truncated_text(query, query_limit)}</b> 的结果：",
        "",
    ]
    row_count = max(len(results), 1)
    header_budget = _html_text_length("\n".join(lines))
    row_budget = max(24, (limit - header_budget) // row_count)
    title_budget = max(8, min(56 if is_caption else 120, row_budget - 20))
    original_budget = max(0, min(32 if is_caption else 80, row_budget - title_budget - 18))

    for i, item in enumerate(results):
        raw_title = str(item.get("title", ""))
        title = _escape_truncated_text(raw_title, title_budget)
        original_title = str(item.get("originalTitle", "") or "")
        tmdb_id = item.get("id", "")
        release_date = str(item.get("releaseDate", "") or "")
        year = release_date[:4] if len(release_date) >= 4 else ""
        item_media_type = item.get("mediaType", "movie")
        if item_media_type == "movie":
            type_emoji = "🎬"
            type_label = "电影"
            tmdb_path = "movie"
        else:
            type_emoji = "📺"
            type_label = "电视剧"
            tmdb_path = "tv"

        line = f"<b>{i + 1}.</b> <a href='https://www.themoviedb.org/{tmdb_path}/{tmdb_id}'>{title}</a>"
        if year:
            line += f" ({year})"
        line += f" {type_emoji} {type_label}"
        if original_budget > 0 and original_title and original_title != raw_title:
            line += f" - {_escape_truncated_text(original_title, original_budget)}"
        lines.append(line)

    buttons: list[list[InlineKeyboardButton]] = []
    row: list[InlineKeyboardButton] = []
    for i in range(len(results)):
        row.append(InlineKeyboardButton(str(i + 1), callback_data=f"sub:pick:{i}"))
        if len(row) == 4:
            buttons.append(row)
            row = []
    if row:
        buttons.append(row)

    return clamp_telegram_html("\n".join(lines), is_caption=is_caption), InlineKeyboardMarkup(buttons)


def format_search_detail(item: dict, selected_season: int | None = None) -> str:
    """格式化选中结果的详情"""
    raw_title = str(item.get("title", ""))
    title = _escape_truncated_text(raw_title, _SUBSCRIPTION_NAME_LIMIT)
    original_title = str(item.get("originalTitle", "") or "")
    tmdb_id = item.get("id", "")
    release_date = str(item.get("releaseDate", "") or "")
    year = release_date[:4] if len(release_date) >= 4 else ""
    overview = str(item.get("overview", "") or "")
    item_media_type = item.get("mediaType", "movie")
    if item_media_type == "movie":
        type_label = "电影"
        tmdb_path = "movie"
    elif item_media_type == "tv":
        type_label = "电视剧"
        tmdb_path = "tv"
    else:
        type_label = "未知"
        tmdb_path = "movie"

    if len(overview) > _SEARCH_OVERVIEW_LIMIT:
        overview = _truncate_text(overview, _SEARCH_OVERVIEW_LIMIT)

    lines = [f"📌 <b>{title}</b>"]
    if original_title and original_title != raw_title:
        lines.append(f"   {_escape_truncated_text(original_title, _SUBSCRIPTION_NAME_LIMIT)}")
    lines.append(f"🎭 类型：{type_label}")
    if year:
        lines.append(f"📅 年份：{year}")
    lines.append(
        f"🔗 <a href='https://www.themoviedb.org/{tmdb_path}/{tmdb_id}'>TMDB #{tmdb_id}</a>"
    )
    if item_media_type == "tv" and selected_season:
        lines.append(f"📺 已选季：第 {selected_season} 季")
    if overview:
        lines.append("")
        lines.append(escape(overview))

    return clamp_telegram_html("\n".join(lines), is_caption=True)


def make_movie_detail_keyboard() -> InlineKeyboardMarkup:
    """电影详情页的操作按钮"""
    return InlineKeyboardMarkup([
        [
            InlineKeyboardButton("✅ 订阅", callback_data="sub:ok"),
        ],
        [
            InlineKeyboardButton("🔙 返回", callback_data="sub:back"),
        ],
    ])


def make_tv_season_keyboard(seasons: list[int]) -> InlineKeyboardMarkup:
    """电视剧选季页按钮"""
    buttons: list[list[InlineKeyboardButton]] = []
    row: list[InlineKeyboardButton] = []
    for season in seasons:
        row.append(
            InlineKeyboardButton(
                f"第{season}季",
                callback_data=f"sub:season:{season}",
            )
        )
        if len(row) == 3:
            buttons.append(row)
            row = []
    if row:
        buttons.append(row)
    buttons.append([InlineKeyboardButton("🔙 返回", callback_data="sub:back")])
    return InlineKeyboardMarkup(buttons)


def make_tv_confirm_keyboard(selected_season: int) -> InlineKeyboardMarkup:
    """电视剧确认页按钮"""
    return InlineKeyboardMarkup([
        [
            InlineKeyboardButton(
                f"✅ 订阅第 {selected_season} 季",
                callback_data="sub:ok",
            ),
        ],
        [
            InlineKeyboardButton("🔙 重新选季", callback_data="sub:back:season"),
            InlineKeyboardButton("↩ 返回结果", callback_data="sub:back"),
        ],
    ])


def format_start_menu() -> str:
    """格式化私聊 /start 欢迎与主菜单说明文本。"""
    return (
        "🔥 <b>欢迎使用 Ember Bot</b>\n\n"
        "可通过下方快捷按钮直接查看账号、媒体库或使用帮助；"
        "如需搜片求片或兑换续期，请直接发送对应命令：\n"
        "• <code>/search 片名</code> — 搜索影视并求片\n"
        "• <code>/bind 验证码</code> — 绑定 Ember 账号\n"
        "• <code>/redeem 兑换码</code> — 兑换续期码"
    )


def format_help_message(is_admin: bool = False, *, permissions: set[str] | None = None) -> str:
    """格式化私聊 /help 帮助文本；仅配置管理员可见管理员命令段。"""
    lines = [
        "📖 <b>Ember Bot 使用帮助</b>",
        "",
        "<b>常用命令（私聊）</b>",
        "• <code>/start</code> — 打开主菜单面板",
        "• <code>/bind 6位验证码</code> — 绑定 Ember 账号（支持控制台一键跳转）",
        "• <code>/info</code> — 查看账号信息与分组权益",
        "• <code>/server</code> — 查看 Emby 服务器地址与 115 配额",
        "• <code>/libraries</code> — 管理个人媒体库显示偏好",
        "• <code>/search 关键词</code> — 搜索影视并提交求片",
        "• <code>/mysubs</code> — 查看、取消或重提我的求片",
        "• <code>/latest</code> — 查看媒体库最近入库",
        "• <code>/stats</code> — 查看个人观看画像（近 7/30 天）",
        "• <code>/rank</code> — 查看最新播放排行榜（日榜/周榜）",
        "• <code>/count</code> — 查看当前媒体库统计",
        "• <code>/buy</code> — 查看可购方案并快捷续费",
        "• <code>/redeem 兑换码</code> — 兑换续期码",
        "• <code>/resetpw 新密码</code> — 重置账号密码",
        "• <code>/help</code> — 查看本帮助",
    ]
    if is_admin:
        lines.extend([
            "",
            "<b>管理员命令</b>",
            "• <code>/sessions</code> — 查看实时在线播放会话（私聊）",
            "• <code>/status</code> — 查看系统概览与 Emby 连通性（私聊）",
            "• <code>/user 关键词</code> — 查询用户并快捷延期/控权/重置密码（私聊）",
            "• <code>/gencode [分组] [天数|permanent]</code> — 快捷生成单张兑换码（私聊）",
            "• <code>/refresh_menu</code> — 强制刷新当前群菜单（群聊）",
            "• <code>/refresh_menu_chat chatId userId</code> — 定向清理群成员旧菜单",
        ])
    elif permissions and permissions.intersection({"user.read", "telegram.ban.manage"}):
        lines.extend(["", "<b>运营命令</b>"])
        if "user.read" in permissions:
            info = "查询用户及管理 Emby 访问" if "user.embyAccess" in permissions else "查询用户"
            lines.append(f"• <code>/user 用户名</code> — {info}（私聊）")
        if "telegram.ban.manage" in permissions:
            lines.append("• <code>/ban</code>、<code>/unban</code> — 封禁或解封群成员（群聊）")
    return "\n".join(lines)


def format_media_stats(stats: dict) -> str:
    """格式化媒体库统计结果。"""
    movie_count = int(stats.get("movieCount", 0) or 0)
    series_count = int(stats.get("seriesCount", 0) or 0)
    episode_count = int(stats.get("episodeCount", 0) or 0)
    return (
        "🎬 <b>当前媒体库统计</b>\n\n"
        f"电影：<b>{movie_count}</b>\n"
        f"剧集：<b>{series_count}</b>\n"
        f"总集数：<b>{episode_count}</b>"
    )


def format_user_subscriptions(payload: dict) -> str:
    """格式化绑定用户的求片订阅分页列表。"""
    items = payload.get("data") or []
    total = int(payload.get("total", len(items)) or 0)
    page = int(payload.get("page", 1) or 1)
    total_pages = max(int(payload.get("totalPages", 1) or 1), 1)

    if not items:
        return "📋 <b>我的求片订阅</b>\n\n暂无求片记录，可发送 <code>/search 片名</code> 提交求片。"

    status_labels = {
        "PENDING": "⏳ 待审核",
        "APPROVED": "✅ 已通过",
        "REJECTED": "❌ 已拒绝",
        "INGESTED": "🎉 已入库",
    }
    lines = [f"📋 <b>我的求片订阅</b>（共 {total} 条 · 第 {page}/{total_pages} 页）", ""]
    for idx, item in enumerate(items, start=1):
        name = escape(str(item.get("name") or "未命名"))
        media_type = str(item.get("type") or "")
        season = int(item.get("season", 0) or 0)
        is_tv = media_type.upper() == "TV"
        type_tag = "电视剧" if is_tv else "电影"
        season_text = f" · 第 {season} 季" if is_tv and season > 0 else (" · 整剧" if is_tv else "")
        status_raw = str(item.get("status") or "").upper()
        status_text = status_labels.get(status_raw, escape(status_raw or "未知"))
        lines.append(f"{idx}. <b>{name}</b>（{type_tag}{season_text}）— {status_text}")
        reject_reason = str(item.get("rejectReason") or "").strip()
        if status_raw == "REJECTED" and reject_reason:
            lines.append(f"   拒绝原因：{escape(reject_reason)}")
    return clamp_telegram_html("\n".join(lines))


def format_latest_media(payload: dict) -> str:
    """格式化最近入库条目列表。"""
    if not payload.get("configured", True):
        return "🆕 <b>最近入库</b>\n\nEmby 尚未配置。"
    if not payload.get("bound", True):
        return "🆕 <b>最近入库</b>\n\n当前账号尚未绑定 Emby，暂无法读取最近入库。"

    media_type = str(payload.get("type") or "Movie")
    label = "剧集" if media_type == "Series" else "电影"
    items = payload.get("data") or []
    if not items:
        return f"🆕 <b>最近入库（{label}）</b>\n\n暂无入库记录。"

    lines = [f"🆕 <b>最近入库（{label}）</b>", ""]
    for idx, item in enumerate(items, start=1):
        name = escape(str(item.get("name") or "未命名"))
        year = item.get("productionYear")
        year_text = f" ({year})" if year else ""
        rating = item.get("communityRating")
        rating_text = f" · ⭐ {float(rating):.1f}" if rating is not None else ""
        lines.append(f"{idx}. <b>{name}</b>{year_text}{rating_text}")
    return clamp_telegram_html("\n".join(lines))


def format_profile_analytics(payload: dict) -> str:
    """格式化个人观看画像摘要。"""
    data = payload.get("data") if isinstance(payload.get("data"), dict) else payload
    range_key = str(data.get("range") or "30d")
    range_label = "近 7 天" if range_key == "7d" else "近 30 天"
    play_count = int(data.get("totalPlayCount", 0) or 0)
    duration_text = escape(str(data.get("totalPlayDurationFormatted") or "0分钟"))
    avg_text = escape(str(data.get("averagePlayDurationFormatted") or "0分钟"))
    active_days = int(data.get("activeDays", 0) or 0)

    lines = [
        f"📊 <b>我的观看画像（{range_label}）</b>",
        "",
        f"播放次数：<b>{play_count}</b> 次",
        f"累计时长：<b>{duration_text}</b>",
        f"活跃天数：<b>{active_days}</b> 天",
        f"场均时长：<b>{avg_text}</b>",
    ]

    clients = data.get("clientDistribution") or []
    if clients:
        top_clients = "、".join(
            f"{escape(str(c.get('clientName') or '未知'))}({int(c.get('count', 0) or 0)})"
            for c in clients[:3]
        )
        lines.append(f"常用客户端：{top_clients}")

    badges = data.get("badges") or []
    if badges:
        badge_names = " · ".join(escape(str(b.get("name") or "")) for b in badges[:4] if b.get("name"))
        if badge_names:
            lines.append(f"观影标签：{badge_names}")

    recent = data.get("recentRecords") or []
    if recent:
        lines.extend(["", "<b>最近观看</b>"])
        for rec in recent[:3]:
            item_name = escape(str(rec.get("itemName") or "未知条目"))
            lines.append(f"• {item_name}")

    return clamp_telegram_html("\n".join(lines))


def _format_plan_price(price: int, currency: str) -> str:
    code = (currency or "cny").upper()
    amount = price / 100.0
    if code == "CNY":
        return f"¥{amount:.2f}"
    if code == "USD":
        return f"${amount:.2f}"
    return f"{amount:.2f} {code}"


def format_payment_plans(plans: list) -> str:
    """格式化当前用户可购付费方案列表。"""
    if not plans:
        return "💳 <b>快捷续费</b>\n\n当前暂无可购买方案。"

    lines = ["💳 <b>快捷续费 · 可选方案</b>", ""]
    for idx, plan in enumerate(plans, start=1):
        name = escape(str(plan.get("name") or "未命名方案"))
        price_text = _format_plan_price(int(plan.get("price", 0) or 0), str(plan.get("currency") or "cny"))
        validity = "永久" if plan.get("validityType") == "permanent" else f"{int(plan.get('days', 0) or 0)} 天"
        purchasable = plan.get("purchasable", True)
        status_note = ""
        if not purchasable:
            reason = str(plan.get("purchaseReason") or "暂不可购买").strip()
            status_note = f"（{escape(reason)}）"
        lines.append(f"{idx}. <b>{name}</b> — {price_text} / {validity}{status_note}")
    lines.extend(["", "点击下方对应方案按钮生成 Stripe 支付链接："])
    return clamp_telegram_html("\n".join(lines))


def format_server_info(payload: dict) -> str:
    """格式化 Emby 服务器连接入口与个人 115 安全摘要。"""
    username = escape(str(payload.get("username") or "-"))
    emby_disabled = bool(payload.get("embyDisabled"))
    emby_configured = bool(payload.get("embyConfigured"))
    emby_url = str(payload.get("embyUrl") or "").strip()
    gateway_url = str(payload.get("gatewayUrl") or "").strip()

    lines = [
        "🖥 <b>服务器与连接信息</b>",
        "",
        f"用户名：<code>{username}</code>",
        f"Emby 访问：{'🔒 已禁用' if emby_disabled else '✅ 正常'}",
    ]
    if not emby_configured:
        lines.append("服务器地址：暂未配置")
    else:
        if gateway_url:
            lines.append(f"推荐入口：<code>{escape(gateway_url)}</code>")
        if emby_url:
            lines.append(f"Emby 地址：<code>{escape(emby_url)}</code>")

    p115 = payload.get("p115Summary")
    if isinstance(p115, dict):
        lines.extend(["", "<b>115 播放与转存配额</b>"])
        if p115.get("configured"):
            status_text = escape(str(p115.get("status") or "unknown"))
            enabled_text = "已启用" if p115.get("enabled") else "未启用"
            lines.append(f"个人 115 账号：{status_text}（{enabled_text}）")
        if p115.get("usageAvailable"):
            h_used = p115.get("hourlyUsed")
            h_limit = int(p115.get("hourlyLimit", 0) or 0)
            d_used = p115.get("dailyUsed")
            d_limit = int(p115.get("dailyLimit", 0) or 0)
            h_text = f"{h_used}/{h_limit}" if h_used is not None else f"未知/{h_limit}"
            d_text = f"{d_used}/{d_limit}" if d_used is not None else f"未知/{d_limit}"
            lines.append(f"小时转存：{h_text} · 当日转存：{d_text}")
        elif p115.get("hourlyLimit") or p115.get("dailyLimit"):
            lines.append("转存用量：暂不可用")

    return clamp_telegram_html("\n".join(lines))


def make_main_menu_keyboard(mini_app_url: str = "") -> InlineKeyboardMarkup:
    """生成私聊主菜单快捷按钮面板；启用 Mini App 时在顶部挂载一键打开小程序按钮。"""
    rows: list[list[InlineKeyboardButton]] = []
    clean_url = mini_app_url.strip().rstrip("/")
    if clean_url.lower().startswith("https://"):
        rows.append([
            InlineKeyboardButton("📱 打开 Ember", web_app=WebAppInfo(url=clean_url)),
        ])
    rows.extend([
        [
            InlineKeyboardButton("👤 账号信息", callback_data="menu:info"),
            InlineKeyboardButton("🖥 服务器信息", callback_data="menu:server"),
        ],
        [
            InlineKeyboardButton("📋 我的求片", callback_data="menu:mysubs"),
            InlineKeyboardButton("🆕 最近入库", callback_data="menu:latest"),
        ],
        [
            InlineKeyboardButton("📊 观看画像", callback_data="menu:stats"),
            InlineKeyboardButton("🏆 排行榜", callback_data="menu:rank"),
        ],
        [
            InlineKeyboardButton("📚 媒体库设置", callback_data="menu:libraries"),
            InlineKeyboardButton("💳 快捷续费", callback_data="menu:buy"),
        ],
        [
            InlineKeyboardButton("📦 资源投稿", callback_data="submit:new"),
            InlineKeyboardButton("📝 我的投稿", callback_data="submit:list:1"),
        ],
        [InlineKeyboardButton("💰 我的积分", callback_data="submit:points:1")],
        [
            InlineKeyboardButton("🎬 媒体库统计", callback_data="menu:count"),
            InlineKeyboardButton("❓ 使用帮助", callback_data="menu:help"),
        ],
    ])
    return InlineKeyboardMarkup(rows)


def make_menu_back_keyboard() -> InlineKeyboardMarkup:
    """生成返回私聊主菜单的快捷按钮。"""
    return InlineKeyboardMarkup([
        [InlineKeyboardButton("↩ 返回主菜单", callback_data="menu:home")],
    ])


def _format_reminder_timestamp(raw: object) -> str:
    """按 API 传入的业务时区 RFC3339 文本格式化为 YYYY-MM-DD HH:MM，不二次转换进程本地时区。"""
    text = str(raw or "").strip()
    if not text:
        return "未知"
    normalized = text[:-1] + "+00:00" if text.endswith("Z") else text
    try:
        dt = datetime.fromisoformat(normalized)
        return dt.strftime("%Y-%m-%d %H:%M")
    except ValueError:
        return text


def format_expiry_reminder_message(data: dict) -> str:
    """格式化限时权益到期预警私聊消息。"""
    group_name = escape(str(data.get("planGroupName") or "当前分组"))
    expires_text = escape(_format_reminder_timestamp(data.get("expiresAt")))
    remaining_days = int(data.get("remainingDays", 0) or 0)
    lines = [
        "⏰ <b>权益即将到期提醒</b>",
        "",
        f"当前分组：<b>{group_name}</b>",
        f"到期时间：<code>{expires_text}</code>",
        f"剩余天数：<b>{remaining_days}</b> 天",
        "",
        "如需续期，可点击下方「快捷续费」或发送 <code>/redeem 兑换码</code>。",
    ]
    return clamp_telegram_html("\n".join(lines))


def make_expiry_reminder_keyboard(mini_app_url: str = "") -> InlineKeyboardMarkup:
    """生成到期预警消息的快捷续费按钮；启用 Mini App 时支持直达续费页。"""
    clean_url = mini_app_url.strip().rstrip("/")
    if clean_url.lower().startswith("https://"):
        return InlineKeyboardMarkup([
            [
                InlineKeyboardButton("💳 立即续费", web_app=WebAppInfo(url=f"{clean_url}/console/renewal")),
                InlineKeyboardButton("👤 账号信息", callback_data="menu:info"),
            ],
        ])
    return InlineKeyboardMarkup([
        [
            InlineKeyboardButton("💳 快捷续费", callback_data="menu:buy"),
            InlineKeyboardButton("👤 账号信息", callback_data="menu:info"),
        ],
    ])


def format_retention_reminder_message(data: dict) -> str:
    """格式化观看保号临检预警私聊消息。"""
    group_name = escape(str(data.get("planGroupName") or "当前分组"))
    check_text = escape(_format_reminder_timestamp(data.get("checkAt")))
    measured_text = escape(_format_reminder_timestamp(data.get("watchMeasuredAt")))
    period_days = int(data.get("periodDays", 0) or 0)
    required_minutes = int(data.get("requiredWatchMinutes", 0) or 0)
    watched_minutes = int(data.get("watchedMinutes", 0) or 0)
    gap_minutes = max(required_minutes - watched_minutes, 0)

    lines = [
        "👀 <b>保号临检提醒</b>",
        "",
        f"当前分组：<b>{group_name}</b>",
        f"保号规则：最近 <b>{period_days}</b> 天观看满 <b>{required_minutes}</b> 分钟",
        f"当前进度：已观看 <b>{watched_minutes}</b> 分钟（还差 <b>{gap_minutes}</b> 分钟）",
        f"统计截至：<code>{measured_text}</code>",
        f"下次检查：<code>{check_text}</code>",
    ]
    required_checkin = data.get("requiredCheckinDays")
    checkin_days = data.get("checkinDays")
    if required_checkin is not None and int(required_checkin or 0) > 0:
        lines.append(f"签到进度：<b>{int(checkin_days or 0)}</b> / {int(required_checkin)} 天")
    lines.extend([
        "",
        "请在检查前完成观看达标，避免当前分组权益失效。",
    ])
    return clamp_telegram_html("\n".join(lines))


def make_retention_reminder_keyboard(mini_app_url: str = "") -> InlineKeyboardMarkup:
    """生成保号临检消息的快捷操作按钮；启用 Mini App 时附带小程序入口。"""
    rows: list[list[InlineKeyboardButton]] = [
        [
            InlineKeyboardButton("👤 账号信息", callback_data="menu:info"),
            InlineKeyboardButton("🖥 服务器信息", callback_data="menu:server"),
        ],
    ]
    clean_url = mini_app_url.strip().rstrip("/")
    if clean_url.lower().startswith("https://"):
        rows.append([
            InlineKeyboardButton("📱 打开 Ember", web_app=WebAppInfo(url=clean_url)),
        ])
    return InlineKeyboardMarkup(rows)


def format_admin_sessions(payload: dict) -> str:
    """格式化管理员 /sessions 实时在线播放会话列表。"""
    sessions = payload.get("data") or []
    total = int(payload.get("total", len(sessions)) or 0)
    if not sessions:
        return "📺 <b>实时播放会话</b>\n\n当前无活跃播放。"

    lines = [f"📺 <b>实时播放会话</b>（当前在线：{total}）", ""]
    for idx, item in enumerate(sessions[:20], start=1):
        user_name = escape(str(item.get("userName") or "未知用户"))
        client = escape(str(item.get("client") or "未知客户端"))
        device = escape(str(item.get("deviceName") or ""))
        series_name = str(item.get("seriesName") or "").strip()
        item_name = str(item.get("itemName") or "未知内容").strip()
        title = escape(f"{series_name} - {item_name}" if series_name else item_name)
        play_method = escape(str(item.get("playMethod") or ""))
        paused = "⏸" if item.get("isPaused") else "▶️"
        runtime = int(item.get("runTimeTicks", 0) or 0)
        pos = int(item.get("positionTicks", 0) or 0)
        progress = f" {int(pos * 100 / runtime)}%" if runtime > 0 else ""
        device_part = f" / {device}" if device else ""
        method_part = f" · {play_method}" if play_method else ""
        lines.append(f"{idx}. {paused} <b>{user_name}</b> — {title}")
        lines.append(f"   {client}{device_part}{method_part}{progress}")
    return clamp_telegram_html("\n".join(lines))


def format_admin_status(payload: dict) -> str:
    """格式化管理员 /status 系统概览与 Emby 连通性。"""
    emby_ok = bool(payload.get("embyConnected"))
    emby_text = "✅ 正常" if emby_ok else f"❌ 异常（{escape(str(payload.get('embyError') or '不可达'))}）"
    user_count = int(payload.get("userCount", 0) or 0)
    active_users = int(payload.get("activeUserCount", 0) or 0)
    pending_subs = int(payload.get("pendingSubscriptions", 0) or 0)
    checked_at = escape(_format_reminder_timestamp(payload.get("checkedAt")))
    tz_name = escape(str(payload.get("businessTimezone") or "Asia/Shanghai"))

    lines = [
        "🩺 <b>系统状态概览</b>",
        "",
        f"Emby 连通性：{emby_text}",
        f"用户统计：总计 <b>{user_count}</b> · 有效 <b>{active_users}</b>",
        f"待审核订阅：<b>{pending_subs}</b>",
    ]
    media_stats = payload.get("mediaStats")
    if isinstance(media_stats, dict):
        movies = int(media_stats.get("movieCount", 0) or 0)
        series = int(media_stats.get("seriesCount", 0) or 0)
        episodes = int(media_stats.get("episodeCount", 0) or 0)
        lines.append(f"媒体库：电影 <b>{movies}</b> · 剧集 <b>{series}</b> · 总集数 <b>{episodes}</b>")
    lines.append(f"检查时间：<code>{checked_at}</code>（{tz_name}）")
    return clamp_telegram_html("\n".join(lines))


def format_admin_user_detail(user: dict) -> str:
    """格式化管理员 /user 用户详情卡片。"""
    username = escape(str(user.get("username") or "未知"))
    email = escape(str(user.get("email") or "未设置"))
    role = "管理员" if str(user.get("role") or "") == "admin" else "普通用户"
    if user.get("isOperator"):
        role = "运营管理员"
    active_text = "✅ 启用" if user.get("isActive") else "🚫 已禁用"
    emby_text = "🔒 已禁用" if user.get("embyAccessDisabled") else "✅ 正常"
    tg_text = "✅ 已绑定" if user.get("telegramBound") else "未绑定"
    group_name = escape(str(user.get("effectivePlanGroupName") or user.get("effectivePlanGroup") or "默认组"))
    expires_raw = user.get("expiresAt")
    expires_text = escape(_format_reminder_timestamp(expires_raw)) if expires_raw else "永久 / 未设置"

    lines = [
        f"👤 <b>用户详情：{username}</b>",
        "",
        f"角色：{role} · 账号状态：{active_text}",
        f"邮箱：<code>{email}</code>",
        f"当前分组：<b>{group_name}</b>",
        f"到期时间：<code>{expires_text}</code>",
        f"Emby 访问：{emby_text} · Telegram：{tg_text}",
    ]
    return clamp_telegram_html("\n".join(lines))


def format_media_gap_summary(data: dict) -> str:
    """格式化缺集扫描新增摘要管理员通知。"""
    scanned = int(data.get("scannedSeries", 0) or 0)
    new_gaps = int(data.get("newGapCount", 0) or 0)
    total_open = int(data.get("totalOpenGaps", 0) or 0)
    scanned_at = escape(_format_reminder_timestamp(data.get("scannedAt")))
    samples = data.get("sampleShows") or []

    lines = [
        "🧩 <b>缺集扫描新增摘要</b>",
        "",
        f"本次新增缺集：<b>{new_gaps}</b> 集（扫描剧集 {scanned} 部）",
        f"当前待处理总缺集：<b>{total_open}</b> 集",
        f"扫描时间：<code>{scanned_at}</code>",
    ]
    if samples:
        lines.append("")
        lines.append("涉及剧集示例：")
        for show in samples[:5]:
            lines.append(f"• {escape(str(show))}")
    lines.append("")
    lines.append("请前往 Ember 管理后台「缺集管理」处理。")
    return clamp_telegram_html("\n".join(lines))


def format_device_risk_alert(data: dict, *, resolved_text: str | None = None) -> str:
    """格式化设备风控异常告警管理员通知。"""
    username = escape(str(data.get("username") or "未知用户"))
    device_name = escape(str(data.get("deviceName") or "未知设备"))
    client_name = escape(str(data.get("clientName") or "未知客户端"))
    risk_type = escape(str(data.get("riskType") or "设备异常"))
    reason = str(data.get("reason") or "").strip()
    detected_at = escape(_format_reminder_timestamp(data.get("detectedAt")))

    lines = [
        "🚨 <b>设备异常告警</b>",
        "",
        f"用户：<b>{username}</b>",
        f"设备：{device_name}（{client_name}）",
        f"风险类型：<b>{risk_type}</b>",
    ]
    if reason:
        lines.append(f"说明：{escape(reason)}")
    lines.append(f"检测时间：<code>{detected_at}</code>")
    if resolved_text:
        lines.extend(["", f"处置结果：{escape(resolved_text)}"])
    return clamp_telegram_html("\n".join(lines))


_P115_ALERT_TITLES = {
    "expired": "🔑 <b>115 账号 Cookie 已失效</b>",
    "error": "⚠️ <b>115 响应格式不兼容</b>",
    "cooling_down": "⏳ <b>115 账号进入冷却</b>",
}
_P115_ACCOUNT_KIND_LABELS = {"system": "系统账号", "personal": "个人账号"}
_P115_ACCOUNT_ROLE_LABELS = {"source": "源账号", "playback": "播放账号"}
_P115_REASON_LABELS = {
    "credential_rejected": "Cookie 被 115 拒绝",
    "provider_protocol_error": "115 响应格式不兼容",
    "provider_rate_limited": "接口限流",
    "provider_unavailable": "服务暂不可用",
    "provider_risk_control": "账号风控",
}


def _p115_alert_hint(event: str, recipient: str) -> str:
    """按事件与接收人返回告警末尾的处置提示。"""
    if event == "expired":
        if recipient == "owner":
            return "该账号已自动停用，请在账号中心更换 Cookie 并重新验证。"
        return "该账号已自动停用，请前往「115 账号管理」更换 Cookie 并重新验证。"
    if event == "error":
        return "请管理员排查 115 接口响应变化。"
    return "冷却结束后将自动恢复；同一账号同一原因 24 小时内只告警一次。"


def format_p115_account_alert(data: dict) -> str:
    """格式化 115 账号告警（expired / error / cooling_down）。

    调用方需先校验 event 与 recipient；类型、用途与原因遇到未知值时回退为原值转义展示，
    不包含 Cookie、Token 或路径等敏感信息。
    """
    event = str(data.get("event") or "")
    recipient = str(data.get("recipient") or "")
    alias = escape(str(data.get("accountAlias") or "未命名账号"))
    kind_raw = str(data.get("accountKind") or "")
    role_raw = str(data.get("accountRole") or "")
    reason_raw = str(data.get("reasonCode") or "")
    kind = escape(_P115_ACCOUNT_KIND_LABELS.get(kind_raw, kind_raw or "未知"))
    role = escape(_P115_ACCOUNT_ROLE_LABELS.get(role_raw, role_raw or "未知"))
    reason = escape(_P115_REASON_LABELS.get(reason_raw, reason_raw or "未知"))
    occurred_at = escape(str(data.get("occurredAt") or "-"))

    lines = [
        _P115_ALERT_TITLES[event],
        "",
        f"账号：<b>{alias}</b>",
        f"类型：{kind} · {role}",
        f"原因：{reason}",
        f"时间：<code>{occurred_at}</code>",
        "",
        _p115_alert_hint(event, recipient),
    ]
    return clamp_telegram_html("\n".join(lines))


_EMBY_COMPENSATION_ACTION_LABELS = {
    "delete": "删除 Emby 账号",
    "unban": "恢复 Emby 访问",
}
_EMBY_COMPENSATION_ACTION_HINTS = {
    "delete": "请到 Emby 后台手动删除该账号。",
    "unban": "请到 Emby 后台核对该账号的访问状态。",
}


def format_emby_compensation_alert(data: dict) -> str:
    """格式化 Emby 补偿任务重试超限告警；只展示任务标识，不包含外部错误原文。"""
    action_raw = str(data.get("action") or "")
    action = escape(_EMBY_COMPENSATION_ACTION_LABELS.get(action_raw, action_raw or "未知"))
    emby_user_id = escape(str(data.get("embyUserId") or "未知"))
    username = escape(str(data.get("username") or "").strip() or "未知")
    retries = int(data.get("retries", 0) or 0)
    queued_at = escape(str(data.get("queuedAt") or "-"))

    lines = [
        "⚠️ <b>Emby 补偿任务多次重试仍失败</b>",
        "",
        f"动作：{action}",
        f"Emby 账号 ID：<code>{emby_user_id}</code>",
        f"用户名：{username}",
        f"已重试：{retries} 次",
        f"入队时间：<code>{queued_at}</code>",
    ]
    hint = _EMBY_COMPENSATION_ACTION_HINTS.get(action_raw)
    if hint:
        lines.extend(["", hint])
    return clamp_telegram_html("\n".join(lines))
