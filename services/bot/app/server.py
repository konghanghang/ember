import asyncio
import logging
import os
import signal
import sys
import socket
import time
from contextlib import asynccontextmanager, suppress
from hmac import compare_digest
from logging.handlers import TimedRotatingFileHandler
from pathlib import Path
from uuid import uuid4

import uvicorn
from fastapi import FastAPI, Request, Response
from fastapi.responses import JSONResponse
from telegram import (
    BotCommand,
    BotCommandScopeChat,
    BotCommandScopeAllGroupChats,
    BotCommandScopeAllPrivateChats,
    BotCommandScopeDefault,
    MenuButtonCommands,
    MenuButtonWebApp,
    Update,
    WebAppInfo,
)
from telegram.ext import (
    Application,
    CallbackQueryHandler,
    ChatJoinRequestHandler,
    ChatMemberHandler,
    CommandHandler,
    ContextTypes,
    MessageHandler,
    TypeHandler,
    filters,
)

from app import trace
from app.clients import api_client
from app.config import (
    BOT_PORT,
    INTERNAL_API_SECRET,
    TELEGRAM_ADMIN_CHAT_ID,
    TELEGRAM_BOT_TOKEN,
    TELEGRAM_GROUP_CHAT_ID,
    TELEGRAM_UPDATE_MODE,
    TELEGRAM_UPDATE_MODE_POLLING,
    TELEGRAM_UPDATE_MODE_WEBHOOK,
    TELEGRAM_WEBHOOK_SECRET,
    WEBHOOK_URL,
)
from app.handlers.admin_ops_handler import (
    handle_admin_device_callback,
    handle_admin_gencode,
    handle_admin_gencode_callback,
    handle_admin_sessions,
    handle_admin_status,
    handle_admin_user,
    handle_admin_user_callback,
    send_device_risk_notification,
    send_emby_compensation_alert_notification,
    send_media_gap_summary_notification,
    send_p115_account_alert_notification,
    validate_p115_account_alert,
)
from app.handlers.group_moderation_handler import (
    apply_group_ban_unban,
    apply_group_verify_ban,
    apply_group_verify_expire,
    apply_group_verify_pass,
    apply_join_request,
    handle_ban_command,
    handle_group_ban_unban_callback,
    handle_group_chat_member,
    handle_group_keyword_message,
    handle_group_verify_approve_callback,
    handle_group_verify_ban_callback,
    handle_join_request,
    handle_join_request_confirm,
    handle_unban_command,
    keyword_rules_cache,
)
from app.handlers.p115_seat_notification import send_seat_notification
from app.handlers.self_service_handler import (
    handle_buy,
    handle_buy_callback,
    handle_latest,
    handle_latest_callback,
    handle_mysubs,
    handle_mysubs_callback,
    handle_rank,
    handle_rank_callback,
    handle_server,
    handle_stats,
    handle_stats_callback,
)
from app.handlers.resource_submission import handle_submission_callback, send_resource_notification
from app.handlers.telegram_handler import (
    handle_application_error,
    handle_bind,
    handle_callback,
    handle_count,
    handle_help,
    handle_info,
    handle_libraries,
    handle_libraries_callback,
    handle_menu_callback,
    handle_new_member,
    handle_pending_reject_reason,
    handle_refresh_menu,
    handle_refresh_menu_chat,
    handle_redeem,
    handle_resetpw,
    handle_search,
    handle_search_callback,
    handle_start,
    send_expiry_reminder_notification,
    send_payment_notification,
    send_registration_notification,
    send_retention_reminder_notification,
    send_auto_approved_subscription_notification,
    send_ranking_notification,
    send_subscription_notification,
    send_subscription_result_notification,
    send_user_disabled_notification,
    sync_subscription_admin_messages,
)
from app.menu_sync import schedule_group_menu_sync, sync_group_admin_commands
from app.runtime_settings import runtime_settings_service

LOG_DIR = Path("logs")
LOG_FILE = LOG_DIR / "bot.log"


def resolve_log_level(raw: str | None) -> tuple[int, str, bool]:
    """Resolve the shared info/debug contract without failing service startup."""
    normalized = (raw or "").strip().lower()
    if normalized in ("", "info"):
        return logging.INFO, "info", False
    if normalized == "debug":
        return logging.DEBUG, "debug", False
    return logging.INFO, "info", True


def configure_third_party_loggers() -> None:
    """Keep third-party HTTP namespaces above the project Debug boundary."""
    # Telegram/httpx debug output may contain complete Bot API URLs or wire
    # context, so project Debug never lowers these third-party namespaces.
    for name in ("httpx", "httpcore", "telegram"):
        logging.getLogger(name).setLevel(logging.WARNING)


def request_log_level(debug_enabled: bool, status_code: int) -> int | None:
    """Select a safe Bot request-summary level for the completed response."""
    if status_code >= 400:
        return logging.INFO
    if debug_enabled:
        return logging.DEBUG
    return None


def configure_logging() -> bool:
    """Configure Bot stdout/file logging and return whether Debug is active."""
    LOG_DIR.mkdir(parents=True, exist_ok=True)

    level, level_name, invalid = resolve_log_level(os.getenv("LOG_LEVEL"))

    log_format = "%(asctime)s %(levelname)s %(name)s: %(message)s"
    stream_handler = trace.attach_trace_logging(logging.StreamHandler(sys.stdout), log_format)

    file_handler = trace.attach_trace_logging(
        TimedRotatingFileHandler(
            LOG_FILE,
            when="midnight",
            backupCount=14,
            encoding="utf-8",
        ),
        log_format,
    )

    logging.basicConfig(
        level=level,
        handlers=[stream_handler, file_handler],
        force=True,
    )
    logging.getLogger("uvicorn.access").disabled = True
    configure_third_party_loggers()
    bootstrap_logger = logging.getLogger(__name__)
    if invalid:
        bootstrap_logger.warning("code=log_level_invalid fallbackLevel=info")
    bootstrap_logger.info("code=logging_initialized processRole=bot logLevel=%s", level_name)
    return level == logging.DEBUG


BOT_DEBUG_LOGGING = configure_logging()
logger = logging.getLogger(__name__)

POLLING_LOCK_LEASE_SECONDS = 90
POLLING_LOCK_RENEW_INTERVAL_SECONDS = 30
_monotonic = time.monotonic
WEBHOOK_REGISTER_MAX_ATTEMPTS = 6

_webhook_registration_state = {
    "mode": TELEGRAM_UPDATE_MODE,
    "registered": TELEGRAM_UPDATE_MODE != TELEGRAM_UPDATE_MODE_WEBHOOK,
    "attempts": 0,
    "lastError": "",
}

# polling 模式下同时处理的更新数上限，避免单个慢请求让其他用户的更新排队。
TELEGRAM_CONCURRENT_UPDATES = 8
TELEGRAM_ALLOWED_UPDATES = ["message", "callback_query", "chat_member", "chat_join_request"]

tg_app = (
    Application.builder()
    .token(TELEGRAM_BOT_TOKEN)
    .concurrent_updates(TELEGRAM_CONCURRENT_UPDATES)
    .build()
)
tg_app.add_error_handler(handle_application_error)


async def handle_update_lifecycle(update: Update, context: ContextTypes.DEFAULT_TYPE) -> None:
    """每个 update 最先执行的入口：确定本次处理的 traceId，再触发群菜单同步。

    webhook 下沿用 HTTP 中间件为该请求设置的值，访问日志与处理日志共用一个 traceId；
    polling 下每个 update 都生成新值，不依赖 update 是否在独立任务中处理。
    """
    if TELEGRAM_UPDATE_MODE == TELEGRAM_UPDATE_MODE_WEBHOOK:
        trace.ensure_trace_id()
    else:
        trace.start_trace()
    await schedule_group_menu_sync(context.bot, update)


tg_app.add_handler(TypeHandler(Update, handle_update_lifecycle), group=-1)
tg_app.add_handler(CallbackQueryHandler(handle_callback, pattern=r"^(approve|reject):"))
tg_app.add_handler(CallbackQueryHandler(handle_search_callback, pattern=r"^sub:"))
tg_app.add_handler(CallbackQueryHandler(handle_libraries_callback, pattern=r"^lib:"))
tg_app.add_handler(CallbackQueryHandler(handle_menu_callback, pattern=r"^menu:"))
tg_app.add_handler(CallbackQueryHandler(handle_submission_callback, pattern=r"^submit:"))
tg_app.add_handler(CallbackQueryHandler(handle_mysubs_callback, pattern=r"^mysub:"))
tg_app.add_handler(CallbackQueryHandler(handle_latest_callback, pattern=r"^latest:"))
tg_app.add_handler(CallbackQueryHandler(handle_stats_callback, pattern=r"^stats:"))
tg_app.add_handler(CallbackQueryHandler(handle_rank_callback, pattern=r"^rank:"))
tg_app.add_handler(CallbackQueryHandler(handle_buy_callback, pattern=r"^buy:"))
tg_app.add_handler(CallbackQueryHandler(handle_admin_user_callback, pattern=r"^adm_user:"))
tg_app.add_handler(CallbackQueryHandler(handle_admin_gencode_callback, pattern=r"^adm_gc:"))
tg_app.add_handler(CallbackQueryHandler(handle_admin_device_callback, pattern=r"^adm_dev:"))
tg_app.add_handler(CallbackQueryHandler(handle_group_verify_approve_callback, pattern=r"^gv:approve:"))
tg_app.add_handler(CallbackQueryHandler(handle_group_verify_ban_callback, pattern=r"^gv:ban:"))
tg_app.add_handler(CallbackQueryHandler(handle_join_request_confirm, pattern=r"^gv:confirm:"))
tg_app.add_handler(CallbackQueryHandler(handle_group_ban_unban_callback, pattern=r"^gb:unban:"))
tg_app.add_handler(ChatJoinRequestHandler(handle_join_request))
tg_app.add_handler(ChatMemberHandler(handle_group_chat_member, ChatMemberHandler.CHAT_MEMBER))
tg_app.add_handler(MessageHandler(filters.StatusUpdate.NEW_CHAT_MEMBERS, handle_new_member))
tg_app.add_handler(MessageHandler(filters.TEXT & ~filters.COMMAND, handle_pending_reject_reason))
tg_app.add_handler(MessageHandler(filters.CAPTION, handle_pending_reject_reason))
tg_app.add_handler(MessageHandler(filters.TEXT & ~filters.COMMAND, handle_group_keyword_message), group=1)
tg_app.add_handler(CommandHandler("ban", handle_ban_command))
tg_app.add_handler(CommandHandler("unban", handle_unban_command))
tg_app.add_handler(CommandHandler("start", handle_start))
tg_app.add_handler(CommandHandler("help", handle_help))
tg_app.add_handler(CommandHandler("bind", handle_bind))
tg_app.add_handler(CommandHandler("count", handle_count))
tg_app.add_handler(CommandHandler("info", handle_info))
tg_app.add_handler(CommandHandler("server", handle_server))
tg_app.add_handler(CommandHandler("libraries", handle_libraries))
tg_app.add_handler(CommandHandler("mysubs", handle_mysubs))
tg_app.add_handler(CommandHandler("latest", handle_latest))
tg_app.add_handler(CommandHandler("stats", handle_stats))
tg_app.add_handler(CommandHandler("rank", handle_rank))
tg_app.add_handler(CommandHandler("buy", handle_buy))
tg_app.add_handler(CommandHandler("redeem", handle_redeem))
tg_app.add_handler(CommandHandler("resetpw", handle_resetpw))
tg_app.add_handler(CommandHandler("search", handle_search))
tg_app.add_handler(CommandHandler("refresh_menu", handle_refresh_menu))
tg_app.add_handler(CommandHandler("refresh_menu_chat", handle_refresh_menu_chat))
tg_app.add_handler(CommandHandler("sessions", handle_admin_sessions))
tg_app.add_handler(CommandHandler("status", handle_admin_status))
tg_app.add_handler(CommandHandler("user", handle_admin_user))
tg_app.add_handler(CommandHandler("gencode", handle_admin_gencode))


async def register_webhook_with_retry(stop_event: asyncio.Event) -> bool:
    webhook_url = f"{WEBHOOK_URL}/telegram/webhook"
    retry_delay = 2
    attempt = 1
    _webhook_registration_state["mode"] = TELEGRAM_UPDATE_MODE
    _webhook_registration_state["registered"] = False
    _webhook_registration_state["attempts"] = 0
    _webhook_registration_state["lastError"] = ""

    while not stop_event.is_set():
        try:
            _webhook_registration_state["attempts"] = attempt
            await tg_app.bot.set_webhook(
                url=webhook_url,
                secret_token=TELEGRAM_WEBHOOK_SECRET,
                allowed_updates=TELEGRAM_ALLOWED_UPDATES,
            )
            _webhook_registration_state["registered"] = True
            _webhook_registration_state["lastError"] = ""
            logger.info("Telegram webhook 已注册: %s", webhook_url)
            return True
        except Exception as err:
            _webhook_registration_state["registered"] = False
            _webhook_registration_state["lastError"] = str(err)
            logger.warning(
                "Telegram webhook 注册失败，%s 秒后重试 attempt=%d/%d error=%s",
                retry_delay,
                attempt,
                WEBHOOK_REGISTER_MAX_ATTEMPTS,
                err,
            )
            if attempt >= WEBHOOK_REGISTER_MAX_ATTEMPTS:
                logger.error(
                    "Telegram webhook 注册达到最大重试次数，停止继续重试 webhookUrl=%s attempts=%d",
                    webhook_url,
                    attempt,
                )
                return False
            try:
                await asyncio.wait_for(stop_event.wait(), timeout=retry_delay)
            except asyncio.TimeoutError:
                retry_delay = min(retry_delay * 2, 60)
                attempt += 1
    return False


def build_polling_owner_id() -> str:
    return f"{socket.gethostname()}:{os.getpid()}:{uuid4().hex[:12]}"


def request_process_exit() -> None:
    """请求进程优雅退出，由容器重启策略拉起新进程重新申请 polling 锁。"""
    os.kill(os.getpid(), signal.SIGTERM)


async def _abandon_polling(owner_id: str, stop_event: asyncio.Event) -> None:
    logger.critical("Bot polling 锁已丢失，停止 polling 并退出进程 ownerId=%s", owner_id)
    if tg_app.updater is not None and tg_app.updater.running:
        await tg_app.updater.stop()
    stop_event.set()
    request_process_exit()


async def renew_polling_lock_loop(owner_id: str, stop_event: asyncio.Event) -> None:
    """按间隔续租；API 暂不可达时在租约剩余时间内重试，明确丢锁或租约耗尽才放弃。"""
    lease_deadline = _monotonic() + POLLING_LOCK_LEASE_SECONDS
    wait_seconds = POLLING_LOCK_RENEW_INTERVAL_SECONDS
    while not stop_event.is_set():
        try:
            await asyncio.wait_for(stop_event.wait(), timeout=wait_seconds)
            return
        except asyncio.TimeoutError:
            pass

        result = await api_client.renew_polling_lock(owner_id, POLLING_LOCK_LEASE_SECONDS)
        if result == api_client.POLLING_LOCK_RENEWED:
            lease_deadline = _monotonic() + POLLING_LOCK_LEASE_SECONDS
            wait_seconds = POLLING_LOCK_RENEW_INTERVAL_SECONDS
            continue

        remaining = lease_deadline - _monotonic()
        if result == api_client.POLLING_LOCK_LOST or remaining <= 0:
            await _abandon_polling(owner_id, stop_event)
            return
        # 下一次尝试不晚于租约到期
        wait_seconds = min(POLLING_LOCK_RENEW_INTERVAL_SECONDS, remaining)
        logger.warning("Bot polling 锁续租暂时失败，租约内继续重试 ownerId=%s remainingSeconds=%d", owner_id, int(remaining))


async def start_polling_updates(stop_event: asyncio.Event) -> tuple[str, asyncio.Task[None]]:
    if tg_app.updater is None:
        raise RuntimeError("Telegram updater is not available in polling mode")

    owner_id = build_polling_owner_id()
    acquired = await api_client.acquire_polling_lock(owner_id, POLLING_LOCK_LEASE_SECONDS)
    if not acquired:
        raise RuntimeError("Polling 模式已有其他 Bot 实例持锁，当前实例拒绝启动")

    logger.info("Telegram 更新模式为 polling，开始清理旧 webhook")
    await tg_app.bot.delete_webhook(drop_pending_updates=False)
    await tg_app.updater.start_polling(
        drop_pending_updates=False,
        allowed_updates=TELEGRAM_ALLOWED_UPDATES,
    )
    renew_task = asyncio.create_task(renew_polling_lock_loop(owner_id, stop_event))
    logger.info("Telegram polling 已启动 ownerId=%s", owner_id)
    return owner_id, renew_task


async def resolve_command_scope_chat_ids() -> tuple[int | None, int | None]:
    try:
        settings = await runtime_settings_service.get(force_refresh=True)
        return settings.admin_chat_id, settings.group_chat_id
    except Exception as err:
        logger.warning("读取运行期 Telegram Chat ID 失败，回退到环境变量: %s", err)
        return TELEGRAM_ADMIN_CHAT_ID, TELEGRAM_GROUP_CHAT_ID


async def sync_chat_menu_button(mini_app_url: str) -> None:
    """根据当前 Mini App 生效地址同步私聊左下角菜单按钮（可逆切换 WebApp 与 Commands）。"""
    if mini_app_url:
        await tg_app.bot.set_chat_menu_button(
            menu_button=MenuButtonWebApp(
                text="打开 Ember",
                web_app=WebAppInfo(url=mini_app_url),
            )
        )
    else:
        await tg_app.bot.set_chat_menu_button(menu_button=MenuButtonCommands())


async def sync_bot_commands() -> None:
    commands = [
        BotCommand("start", "打开主菜单"),
        BotCommand("search", "搜索影视"),
        BotCommand("mysubs", "我的求片订阅"),
        BotCommand("latest", "最近入库"),
        BotCommand("stats", "我的观看画像"),
        BotCommand("rank", "播放排行榜"),
        BotCommand("info", "查看账号信息"),
        BotCommand("server", "服务器与 115 配额"),
        BotCommand("libraries", "管理媒体库显示"),
        BotCommand("buy", "快捷续费"),
        BotCommand("redeem", "兑换续期码"),
        BotCommand("count", "查看媒体库统计"),
        BotCommand("bind", "绑定 Ember 账号"),
        BotCommand("resetpw", "重置密码"),
        BotCommand("help", "查看使用帮助"),
    ]
    admin_chat_id, group_chat_id = await resolve_command_scope_chat_ids()

    with suppress(Exception):
        await tg_app.bot.delete_my_commands(scope=BotCommandScopeDefault())
    await tg_app.bot.set_my_commands(
        commands,
        scope=BotCommandScopeAllPrivateChats(),
    )

    scopes_to_clear = [
        BotCommandScopeAllGroupChats(),
    ]
    if admin_chat_id is not None:
        scopes_to_clear.append(BotCommandScopeChat(chat_id=admin_chat_id))
    if group_chat_id is not None:
        scopes_to_clear.append(BotCommandScopeChat(chat_id=group_chat_id))

    cleared_scopes: list[str] = []
    for scope in scopes_to_clear:
        try:
            await tg_app.bot.delete_my_commands(scope=scope)
            cleared_scopes.append(type(scope).__name__)
        except Exception as err:
            logger.warning("清理旧命令作用域失败 scope=%s: %s", type(scope).__name__, err)

    if group_chat_id is not None:
        try:
            await sync_group_admin_commands(tg_app.bot, group_chat_id)
        except Exception as err:
            logger.warning("同步群管理员命令菜单失败 group_chat_id=%s: %s", group_chat_id, err)

    mini_app_url = await runtime_settings_service.get_mini_app_url()
    try:
        await sync_chat_menu_button(mini_app_url)
        runtime_settings_service.mark_mini_app_url_synced(mini_app_url)
    except Exception as err:
        logger.warning("同步 Bot 左下角菜单按钮失败: %s", err)
    runtime_settings_service.set_mini_app_change_hook(sync_chat_menu_button)

    logger.info(
        "Bot 命令菜单已同步: cleared=%s private_count=%d admin_chat_id=%s group_chat_id=%s mini_app_enabled=%s",
        cleared_scopes,
        len(commands),
        admin_chat_id,
        group_chat_id,
        bool(mini_app_url),
    )


def _has_valid_internal_secret(request: Request) -> bool:
    secret = request.headers.get("X-Internal-Secret", "")
    # compare_digest 仅接受 ASCII 字符串，任一端不符合时拒绝鉴权。
    return (
        bool(secret)
        and secret.isascii()
        and INTERNAL_API_SECRET.isascii()
        and compare_digest(secret, INTERNAL_API_SECRET)
    )


def _verify_internal_secret(request: Request) -> JSONResponse | None:
    if _has_valid_internal_secret(request):
        return None
    return JSONResponse(status_code=401, content={"error": "unauthorized"})


@asynccontextmanager
async def lifespan(app: FastAPI):
    del app
    initialized = False
    started = False
    polling_started = False
    polling_lock_owner_id: str | None = None
    polling_lock_stop_event: asyncio.Event | None = None
    polling_lock_task: asyncio.Task | None = None
    stop_event: asyncio.Event | None = None
    webhook_task: asyncio.Task | None = None

    await api_client.init()
    try:
        await tg_app.initialize()
        initialized = True
        try:
            await sync_bot_commands()
        except Exception as err:
            logger.warning("Bot 命令菜单同步失败，不影响服务运行: %s", err)
        await tg_app.start()
        started = True
        if TELEGRAM_UPDATE_MODE == TELEGRAM_UPDATE_MODE_POLLING:
            polling_lock_stop_event = asyncio.Event()
            polling_lock_owner_id, polling_lock_task = await start_polling_updates(polling_lock_stop_event)
            polling_started = True

        if TELEGRAM_UPDATE_MODE == TELEGRAM_UPDATE_MODE_WEBHOOK:
            logger.info("Telegram Bot 服务已启动，更新模式=webhook，开始异步注册 webhook")
            stop_event = asyncio.Event()
            webhook_task = asyncio.create_task(register_webhook_with_retry(stop_event))
        else:
            _webhook_registration_state["registered"] = True
            _webhook_registration_state["attempts"] = 0
            _webhook_registration_state["lastError"] = ""
            logger.info("Telegram Bot 服务已启动，更新模式=polling，内部通知入口保持可用")
        yield
    finally:
        if polling_lock_stop_event is not None:
            polling_lock_stop_event.set()
        if polling_lock_task is not None:
            polling_lock_task.cancel()
            with suppress(asyncio.CancelledError):
                await polling_lock_task
        if stop_event is not None:
            stop_event.set()
        if webhook_task is not None:
            webhook_task.cancel()
            with suppress(asyncio.CancelledError):
                await webhook_task
        if polling_started and tg_app.updater is not None and tg_app.updater.running:
            await tg_app.updater.stop()
        if polling_lock_owner_id is not None:
            await api_client.release_polling_lock(polling_lock_owner_id)
        if started:
            await tg_app.stop()
        if initialized:
            await tg_app.shutdown()
        await api_client.close()


app = FastAPI(lifespan=lifespan)


@app.middleware("http")
async def log_http_request(request: Request, call_next):
    """Log only a route template and bounded result metadata, never raw query."""
    started_at = time.monotonic()
    trusted = request.url.path.startswith(("/notify/", "/internal/")) and _has_valid_internal_secret(request)
    trace.start_trace(request.headers.get(trace.TRACE_HEADER) if trusted else None)
    response = await call_next(request)
    if request.url.path == "/health":
        return response
    level = request_log_level(BOT_DEBUG_LOGGING, response.status_code)
    if level is None:
        return response
    route = request.scope.get("route")
    route_path = getattr(route, "path", "unmatched") or "unmatched"
    route_path = route_path[:1024]
    duration_ms = max(0, int((time.monotonic() - started_at) * 1000))
    code = "request_failed" if response.status_code >= 400 else "request_completed"
    logger.log(
        level,
        "code=%s method=%s path=%s statusCode=%d durationMs=%d",
        code,
        request.method[:32],
        route_path,
        response.status_code,
        duration_ms,
    )
    return response


@app.get("/health")
async def health():
    if TELEGRAM_UPDATE_MODE == TELEGRAM_UPDATE_MODE_WEBHOOK and not _webhook_registration_state["registered"]:
        return {
            "status": "degraded",
            "telegramUpdateMode": TELEGRAM_UPDATE_MODE,
            "webhookRegistered": False,
            "webhookRegisterAttempts": _webhook_registration_state["attempts"],
            "lastWebhookRegisterError": _webhook_registration_state["lastError"],
        }
    return {
        "status": "ok",
        "telegramUpdateMode": TELEGRAM_UPDATE_MODE,
        "webhookRegistered": bool(_webhook_registration_state["registered"]),
    }


@app.post("/telegram/webhook")
async def telegram_webhook(request: Request):
    if TELEGRAM_UPDATE_MODE != TELEGRAM_UPDATE_MODE_WEBHOOK:
        logger.warning("收到 Telegram webhook 请求，但当前更新模式为 %s", TELEGRAM_UPDATE_MODE)
        return JSONResponse(
            status_code=409,
            content={"error": f"telegram update mode is {TELEGRAM_UPDATE_MODE}"},
        )

    secret = request.headers.get("X-Telegram-Bot-Api-Secret-Token", "")
    if not compare_digest(secret, TELEGRAM_WEBHOOK_SECRET):
        return JSONResponse(status_code=401, content={"error": "unauthorized"})

    data = await request.json()
    update = Update.de_json(data, tg_app.bot)
    await tg_app.process_update(update)
    return Response(status_code=200)


@app.post("/notify/subscription")
async def notify_subscription(request: Request):
    unauthorized = _verify_internal_secret(request)
    if unauthorized is not None:
        return unauthorized

    data = await request.json()
    deliveries = await send_subscription_notification(tg_app.bot, data)
    return {"ok": True, "deliveries": deliveries}


@app.post("/notify/subscription-auto-approved")
async def notify_subscription_auto_approved(request: Request):
    unauthorized = _verify_internal_secret(request)
    if unauthorized is not None:
        return unauthorized

    data = await request.json()
    await send_auto_approved_subscription_notification(tg_app.bot, data)
    return {"ok": True}


@app.post("/notify/subscription-admin-sync")
async def notify_subscription_admin_sync(request: Request):
    unauthorized = _verify_internal_secret(request)
    if unauthorized is not None:
        return unauthorized

    data = await request.json()
    results = await sync_subscription_admin_messages(tg_app.bot, data)
    return {"ok": True, "results": results}


@app.post("/notify/subscription-result")
async def notify_subscription_result(request: Request):
    unauthorized = _verify_internal_secret(request)
    if unauthorized is not None:
        return unauthorized

    data = await request.json()
    await send_subscription_result_notification(tg_app.bot, data)
    return {"ok": True}


@app.post("/notify/registration")
async def notify_registration(request: Request):
    unauthorized = _verify_internal_secret(request)
    if unauthorized is not None:
        return unauthorized

    data = await request.json()
    await send_registration_notification(tg_app.bot, data)
    return {"ok": True}


@app.post("/notify/user-disabled")
async def notify_user_disabled(request: Request):
    unauthorized = _verify_internal_secret(request)
    if unauthorized is not None:
        return unauthorized

    data = await request.json()
    await send_user_disabled_notification(tg_app.bot, data)
    return {"ok": True}


@app.post("/notify/payment")
async def notify_payment(request: Request):
    unauthorized = _verify_internal_secret(request)
    if unauthorized is not None:
        return unauthorized

    data = await request.json()
    await send_payment_notification(tg_app.bot, data)
    return {"ok": True}


@app.post("/notify/ranking")
async def notify_ranking(request: Request):
    """反馈本次排行发送或跳过；失败仅返回固定错误，不重试、不记录敏感异常原文。"""
    unauthorized = _verify_internal_secret(request)
    if unauthorized is not None:
        return unauthorized

    data = await request.json()
    try:
        sent = await send_ranking_notification(tg_app.bot, data)
    except Exception as err:
        logger.error(
            "code=ranking_notify_failed batchId=%r period=%r errorType=%s",
            data.get("batchId", ""),
            data.get("period", "daily"),
            type(err).__name__,
        )
        return JSONResponse(status_code=502, content={"ok": False, "error": "ranking_send_failed"})

    logger.info(
        "code=ranking_notify_completed batchId=%r period=%r sent=%s",
        data.get("batchId", ""),
        data.get("period", "daily"),
        sent,
    )
    if not sent:
        return {"ok": True, "sent": False, "reason": "chat_not_configured"}
    return {"ok": True, "sent": True}


@app.post("/notify/expiry-reminder")
async def notify_expiry_reminder(request: Request):
    unauthorized = _verify_internal_secret(request)
    if unauthorized is not None:
        return unauthorized

    data = await request.json()
    return await send_expiry_reminder_notification(tg_app.bot, data)


@app.post("/notify/retention-reminder")
async def notify_retention_reminder(request: Request):
    unauthorized = _verify_internal_secret(request)
    if unauthorized is not None:
        return unauthorized

    data = await request.json()
    return await send_retention_reminder_notification(tg_app.bot, data)


@app.post("/notify/media-gap-summary")
async def notify_media_gap_summary(request: Request):
    unauthorized = _verify_internal_secret(request)
    if unauthorized is not None:
        return unauthorized

    data = await request.json()
    return await send_media_gap_summary_notification(tg_app.bot, data)


@app.post("/notify/device-risk")
async def notify_device_risk(request: Request):
    unauthorized = _verify_internal_secret(request)
    if unauthorized is not None:
        return unauthorized

    data = await request.json()
    return await send_device_risk_notification(tg_app.bot, data)


async def _notify_resource(request: Request, *, expiry: bool):
    """在读取私聊载荷前校验内部密钥，区分非法请求与 Telegram 投递失败。"""
    unauthorized = _verify_internal_secret(request)
    if unauthorized is not None:
        return unauthorized
    try:
        data = await request.json()
    except ValueError:
        data = None
    result = await send_resource_notification(tg_app.bot, data, expiry=expiry)
    if result is None:
        return JSONResponse(status_code=400, content={"ok": False, "sent": False, "error": "invalid_payload"})
    if not result["sent"]:
        return JSONResponse(status_code=502, content=result)
    return result


@app.post("/notify/resource-submission")
async def notify_resource_submission(request: Request):
    """向投稿人发送审核结果。"""
    return await _notify_resource(request, expiry=False)


@app.post("/notify/hidden-library-expiry")
async def notify_hidden_library_expiry(request: Request):
    """向绑定会员发送资料库兑换包的临期提醒。"""
    return await _notify_resource(request, expiry=True)


@app.post("/notify/p115-seat")
async def notify_p115_seat(request: Request):
    """仅向 API 指定的车主或乘客发送私聊通知。"""
    unauthorized = _verify_internal_secret(request)
    if unauthorized is not None:
        return unauthorized

    try:
        data = await request.json()
    except ValueError:
        data = None
    result = await send_seat_notification(tg_app.bot, data)
    if result is None:
        return JSONResponse(status_code=400, content={"ok": False, "sent": False, "error": "invalid_payload"})
    return result


@app.post("/notify/p115-account-alert")
async def notify_p115_account_alert(request: Request):
    """接收 115 账号告警；事件、接收人或所有者 ID 非法返回 400，发送失败只记日志。"""
    unauthorized = _verify_internal_secret(request)
    if unauthorized is not None:
        return unauthorized

    data = await request.json()
    error_code = validate_p115_account_alert(data)
    if error_code is not None:
        logger.warning("拒绝 115 账号告警请求 errorCode=%s", error_code)
        return JSONResponse(status_code=400, content={"ok": False, "sent": False, "error": error_code})
    return await send_p115_account_alert_notification(tg_app.bot, data)


@app.post("/notify/emby-compensation-alert")
async def notify_emby_compensation_alert(request: Request):
    """接收 Emby 补偿任务重试超限告警并转发给管理员；发送失败只记日志。"""
    unauthorized = _verify_internal_secret(request)
    if unauthorized is not None:
        return unauthorized

    data = await request.json()
    return await send_emby_compensation_alert_notification(tg_app.bot, data)


@app.post("/internal/group-verify/join-request")
async def internal_join_request(request: Request):
    """只接受 API 已取得处置权的请求，超时或异常交回 API 核对。"""
    unauthorized = _verify_internal_secret(request)
    if unauthorized is not None:
        return unauthorized
    try:
        data = await request.json()
        async with asyncio.timeout(10):
            if not await apply_join_request(tg_app.bot, data):
                logger.warning("入群申请回调拒绝，群或操作不符合条件")
                return JSONResponse(status_code=403, content={"ok": False})
        return {"ok": True}
    except Exception as err:
        logger.warning("入群申请回调未确认 errorType=%s", type(err).__name__)
        return JSONResponse(status_code=502, content={"ok": False})


@app.post("/internal/group-verify/pass")
async def internal_group_verify_pass(request: Request):
    unauthorized = _verify_internal_secret(request)
    if unauthorized is not None:
        return unauthorized

    data = await request.json()
    try:
        await apply_group_verify_pass(tg_app.bot, data)
        return {"ok": True}
    except Exception as err:
        logger.warning("执行入群验证通过回调失败 err=%s", err)
        return JSONResponse(status_code=500, content={"ok": False, "error": str(err)})


@app.post("/internal/group-verify/ban")
async def internal_group_verify_ban(request: Request):
    """在 API 封禁事务超时前完成目标检查和单次 Telegram 操作。"""
    unauthorized = _verify_internal_secret(request)
    if unauthorized is not None:
        return unauthorized
    try:
        data = await request.json()
        async with asyncio.timeout(10):
            if not await apply_group_verify_ban(tg_app.bot, data):
                logger.warning("入群封禁拒绝，目标或群状态不符合条件")
                return JSONResponse(status_code=403, content={"ok": False})
        return {"ok": True}
    except Exception as err:
        logger.warning("入群封禁回调失败 errorType=%s", type(err).__name__)
        return JSONResponse(status_code=502, content={"ok": False})


@app.post("/internal/group-verify/expire")
async def internal_group_verify_expire(request: Request):
    unauthorized = _verify_internal_secret(request)
    if unauthorized is not None:
        return unauthorized

    data = await request.json()
    try:
        if await apply_group_verify_expire(tg_app.bot, data):
            return {"ok": True, "alreadyBanned": True}
        return {"ok": True}
    except Exception as err:
        logger.warning("执行入群验证超时清理失败 err=%s", err)
        return JSONResponse(status_code=500, content={"ok": False, "error": str(err)})


@app.post("/internal/group-bans/unban")
async def internal_group_ban_unban(request: Request):
    unauthorized = _verify_internal_secret(request)
    if unauthorized is not None:
        return unauthorized

    data = await request.json()
    try:
        await apply_group_ban_unban(tg_app.bot, data)
        return {"ok": True}
    except Exception as err:
        logger.warning("执行管理后台一键解封失败 err=%s", err)
        return JSONResponse(status_code=500, content={"ok": False, "error": str(err)})


@app.post("/internal/keyword-rules/refresh")
async def internal_keyword_rules_refresh(request: Request):
    unauthorized = _verify_internal_secret(request)
    if unauthorized is not None:
        return unauthorized

    keyword_rules_cache.invalidate()
    return {"ok": True}


def run() -> None:
    uvicorn.run(app, host="0.0.0.0", port=BOT_PORT, log_config=None, access_log=False)


if __name__ == "__main__":
    run()
