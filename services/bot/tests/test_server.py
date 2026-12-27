import asyncio
import logging
import os
import sys
import types
import unittest
from unittest.mock import AsyncMock, patch

os.environ["TELEGRAM_BOT_TOKEN"] = "test-token"
os.environ["INTERNAL_API_SECRET"] = "0123456789abcdef0123456789abcdef"
os.environ["TELEGRAM_UPDATE_MODE"] = "webhook"
os.environ["TELEGRAM_WEBHOOK_SECRET"] = "test-webhook-secret"
os.environ["WEBHOOK_URL"] = "https://example.com"

if "uvicorn" not in sys.modules:
    uvicorn_stub = types.ModuleType("uvicorn")

    def run(*args, **kwargs):
        return None

    uvicorn_stub.run = run
    sys.modules["uvicorn"] = uvicorn_stub

if "dotenv" not in sys.modules:
    dotenv_stub = types.ModuleType("dotenv")

    def load_dotenv(*args, **kwargs) -> bool:
        return False

    dotenv_stub.load_dotenv = load_dotenv
    sys.modules["dotenv"] = dotenv_stub

if "fastapi" not in sys.modules:
    fastapi_stub = types.ModuleType("fastapi")

    class FastAPI:
        def __init__(self, *args, **kwargs) -> None:
            pass

        def get(self, *args, **kwargs):
            def decorator(fn):
                return fn
            return decorator

        def post(self, *args, **kwargs):
            def decorator(fn):
                return fn
            return decorator

        def middleware(self, *args, **kwargs):
            def decorator(fn):
                return fn
            return decorator

    class Request:
        pass

    class Response:
        def __init__(self, status_code: int = 200) -> None:
            self.status_code = status_code

    fastapi_stub.FastAPI = FastAPI
    fastapi_stub.Request = Request
    fastapi_stub.Response = Response
    sys.modules["fastapi"] = fastapi_stub

if "fastapi.responses" not in sys.modules:
    fastapi_responses_stub = types.ModuleType("fastapi.responses")

    class JSONResponse:
        def __init__(self, status_code: int = 200, content=None) -> None:
            self.status_code = status_code
            self.content = content

    fastapi_responses_stub.JSONResponse = JSONResponse
    sys.modules["fastapi.responses"] = fastapi_responses_stub

telegram_stub = sys.modules.get("telegram")
if telegram_stub is None:
    telegram_stub = types.ModuleType("telegram")
    sys.modules["telegram"] = telegram_stub


class InputMediaPhoto:
    def __init__(self, media: str, caption: str | None = None, parse_mode: str | None = None) -> None:
        self.media = media
        self.caption = caption
        self.parse_mode = parse_mode


class Update:
    @staticmethod
    def de_json(data, bot):
        return {"data": data, "bot": bot}


class BotCommand:
    def __init__(self, *args, **kwargs) -> None:
        pass


class InlineKeyboardButton:
    def __init__(self, text: str, callback_data: str | None = None, url: str | None = None, web_app=None) -> None:
        self.text = text
        self.callback_data = callback_data
        self.url = url
        self.web_app = web_app


class ChatMember:
    ADMINISTRATOR = "administrator"
    OWNER = "creator"
    MEMBER = "member"
    RESTRICTED = "restricted"
    LEFT = "left"
    BANNED = "kicked"


class ChatPermissions:
    def __init__(self, **kwargs) -> None:
        self.kwargs = kwargs


class InlineKeyboardMarkup:
    def __init__(self, inline_keyboard) -> None:
        self.inline_keyboard = inline_keyboard


class _ScopeBase:
    def __init__(self, *args, **kwargs) -> None:
        pass


class WebAppInfo:
    def __init__(self, url: str) -> None:
        self.url = url


class MenuButtonCommands:
    pass


class MenuButtonWebApp:
    def __init__(self, text: str, web_app) -> None:
        self.text = text
        self.web_app = web_app


telegram_stub.InputMediaPhoto = getattr(telegram_stub, "InputMediaPhoto", InputMediaPhoto)
telegram_stub.LinkPreviewOptions = getattr(telegram_stub, "LinkPreviewOptions", types.SimpleNamespace)
telegram_stub.Update = getattr(telegram_stub, "Update", Update)
telegram_stub.BotCommand = getattr(telegram_stub, "BotCommand", BotCommand)
telegram_stub.InlineKeyboardButton = getattr(telegram_stub, "InlineKeyboardButton", InlineKeyboardButton)
telegram_stub.ChatMember = getattr(telegram_stub, "ChatMember", ChatMember)
telegram_stub.ChatPermissions = getattr(telegram_stub, "ChatPermissions", ChatPermissions)
telegram_stub.InlineKeyboardMarkup = getattr(telegram_stub, "InlineKeyboardMarkup", InlineKeyboardMarkup)
telegram_stub.WebAppInfo = getattr(telegram_stub, "WebAppInfo", WebAppInfo)
telegram_stub.MenuButtonCommands = getattr(telegram_stub, "MenuButtonCommands", MenuButtonCommands)
telegram_stub.MenuButtonWebApp = getattr(telegram_stub, "MenuButtonWebApp", MenuButtonWebApp)
telegram_stub.BotCommandScopeChat = getattr(telegram_stub, "BotCommandScopeChat", _ScopeBase)
telegram_stub.BotCommandScopeChatAdministrators = getattr(telegram_stub, "BotCommandScopeChatAdministrators", _ScopeBase)
telegram_stub.BotCommandScopeAllGroupChats = getattr(telegram_stub, "BotCommandScopeAllGroupChats", _ScopeBase)
telegram_stub.BotCommandScopeAllPrivateChats = getattr(telegram_stub, "BotCommandScopeAllPrivateChats", _ScopeBase)
telegram_stub.BotCommandScopeChatMember = getattr(telegram_stub, "BotCommandScopeChatMember", _ScopeBase)
telegram_stub.BotCommandScopeDefault = getattr(telegram_stub, "BotCommandScopeDefault", _ScopeBase)

telegram_ext_stub = sys.modules.get("telegram.ext")
if telegram_ext_stub is None:
    telegram_ext_stub = types.ModuleType("telegram.ext")
    sys.modules["telegram.ext"] = telegram_ext_stub


class _FakeApplication:
    def __init__(self) -> None:
        self.bot = types.SimpleNamespace(
            set_webhook=AsyncMock(),
            delete_webhook=AsyncMock(),
            delete_my_commands=AsyncMock(),
            set_my_commands=AsyncMock(),
        )
        self.updater = None
        self.concurrent_updates = 0
        self.error_handlers: list = []

    def add_error_handler(self, callback, *args, **kwargs) -> None:
        self.error_handlers.append(callback)

    async def initialize(self) -> None:
        return None

    async def start(self) -> None:
        return None

    async def stop(self) -> None:
        return None

    async def shutdown(self) -> None:
        return None

    def add_handler(self, *args, **kwargs) -> None:
        return None

    async def process_update(self, update) -> None:
        return None


class _Builder:
    def __init__(self) -> None:
        self._concurrent_updates = 0

    def token(self, *args, **kwargs):
        return self

    def concurrent_updates(self, value):
        self._concurrent_updates = value
        return self

    def build(self):
        application = _FakeApplication()
        application.concurrent_updates = self._concurrent_updates
        return application


class Application:
    @staticmethod
    def builder():
        return _Builder()


class _ContextTypes:
    DEFAULT_TYPE = object


class _Handler:
    def __init__(self, *args, **kwargs) -> None:
        pass


class _FilterValue:
    def __and__(self, other):
        return self

    def __invert__(self):
        return self


class _Filters:
    CAPTION = _FilterValue()
    TEXT = _FilterValue()
    COMMAND = _FilterValue()

    class StatusUpdate:
        NEW_CHAT_MEMBERS = _FilterValue()


telegram_ext_stub.Application = getattr(telegram_ext_stub, "Application", Application)
telegram_ext_stub.CallbackQueryHandler = getattr(telegram_ext_stub, "CallbackQueryHandler", _Handler)
telegram_ext_stub.CommandHandler = getattr(telegram_ext_stub, "CommandHandler", _Handler)
class _ChatMemberHandler(_Handler):
    CHAT_MEMBER = 1


telegram_ext_stub.ContextTypes = getattr(telegram_ext_stub, "ContextTypes", _ContextTypes)
telegram_ext_stub.ChatMemberHandler = getattr(telegram_ext_stub, "ChatMemberHandler", _ChatMemberHandler)
telegram_ext_stub.ChatJoinRequestHandler = getattr(telegram_ext_stub, "ChatJoinRequestHandler", _Handler)
telegram_ext_stub.MessageHandler = getattr(telegram_ext_stub, "MessageHandler", _Handler)
telegram_ext_stub.TypeHandler = getattr(telegram_ext_stub, "TypeHandler", _Handler)
telegram_ext_stub.filters = getattr(telegram_ext_stub, "filters", _Filters)

# 其他模块可能先加载真实 PTB，生命周期测试必须始终使用离线 Application。
with patch.object(telegram_ext_stub, "Application", Application):
    from app import server, trace

server.TELEGRAM_UPDATE_MODE = server.TELEGRAM_UPDATE_MODE_WEBHOOK
server.TELEGRAM_WEBHOOK_SECRET = "test-webhook-secret"
server.WEBHOOK_URL = "https://example.com"


class LoggingConfigurationTestCase(unittest.TestCase):
    def test_resolve_log_level_defaults_normalizes_and_falls_back(self) -> None:
        self.assertEqual(server.resolve_log_level(None), (logging.INFO, "info", False))
        self.assertEqual(server.resolve_log_level(" DeBuG "), (logging.DEBUG, "debug", False))
        self.assertEqual(server.resolve_log_level("verbose"), (logging.INFO, "info", True))

    def test_request_log_level_keeps_success_debug_only(self) -> None:
        self.assertIsNone(server.request_log_level(debug_enabled=False, status_code=200))
        self.assertEqual(server.request_log_level(debug_enabled=True, status_code=200), logging.DEBUG)
        self.assertEqual(server.request_log_level(debug_enabled=False, status_code=500), logging.INFO)

    def test_third_party_loggers_remain_warning_in_debug(self) -> None:
        server.configure_third_party_loggers()
        for name in ("httpx", "httpcore", "telegram"):
            self.assertGreaterEqual(logging.getLogger(name).level, logging.WARNING)


class RankingNotificationEndpointTestCase(unittest.IsolatedAsyncioTestCase):
    async def test_ranking_endpoint_reports_sent_or_skipped(self) -> None:
        """返回显式发送结果，ok 仅表示通知请求已正常处理。"""
        for sent in (True, False):
            with self.subTest(sent=sent):
                payload = {"batchId": "batch_fixture", "period": "daily"}
                request = types.SimpleNamespace(
                    headers={"X-Internal-Secret": os.environ["INTERNAL_API_SECRET"]},
                    json=AsyncMock(return_value=payload),
                )
                with patch.object(server, "send_ranking_notification", AsyncMock(return_value=sent)) as notify:
                    response = await server.notify_ranking(request)
                expected = {"ok": True, "sent": sent}
                if not sent:
                    expected["reason"] = "chat_not_configured"
                self.assertEqual(response, expected)
                notify.assert_awaited_once_with(server.tg_app.bot, payload)

    async def test_ranking_endpoint_reports_error_without_leaking_exception_or_retrying(self) -> None:
        """异常返回固定错误码，只记录错误类型，避免 Telegram 异常泄露 URL 或 Token。"""
        for error in (RuntimeError("private-error-detail"), TimeoutError("private-error-detail")):
            with self.subTest(error=type(error).__name__):
                request = types.SimpleNamespace(
                    headers={"X-Internal-Secret": os.environ["INTERNAL_API_SECRET"]},
                    json=AsyncMock(return_value={"batchId": "batch_fixture", "period": "weekly"}),
                )
                with (
                    patch.object(server, "send_ranking_notification", AsyncMock(side_effect=error)) as notify,
                    self.assertLogs(server.logger, level="ERROR") as logs,
                ):
                    response = await server.notify_ranking(request)
                self.assertEqual(response.status_code, 502)
                self.assertEqual(response.content, {"ok": False, "error": "ranking_send_failed"})
                notify.assert_awaited_once()
                rendered = " ".join(logs.output)
                self.assertIn("batch_fixture", rendered)
                self.assertIn(type(error).__name__, rendered)
                self.assertNotIn("private-error-detail", rendered)

    async def test_ranking_endpoint_authenticates_before_dispatch(self) -> None:
        """未授权请求不能解析载荷或调用 Telegram 发送。"""
        request = types.SimpleNamespace(headers={"X-Internal-Secret": "wrong-secret"}, json=AsyncMock())
        with patch.object(server, "send_ranking_notification", AsyncMock()) as notify:
            response = await server.notify_ranking(request)
        self.assertEqual(response.status_code, 401)
        request.json.assert_not_awaited()
        notify.assert_not_awaited()


class TelegramApplicationSetupTestCase(unittest.TestCase):
    def test_application_processes_updates_concurrently_with_fixed_cap(self) -> None:
        self.assertEqual(server.TELEGRAM_CONCURRENT_UPDATES, 8)
        self.assertEqual(server.tg_app.concurrent_updates, 8)

    def test_application_registers_global_error_handler(self) -> None:
        self.assertEqual(server.tg_app.error_handlers, [server.handle_application_error])


class JoinRequestEndpointTestCase(unittest.IsolatedAsyncioTestCase):
    async def test_join_updates_enabled_for_both_modes(self):
        app = _FakeApplication()
        app.updater = types.SimpleNamespace(start_polling=AsyncMock())
        stop = asyncio.Event()
        stop.set()
        with patch.object(server, "tg_app", app), patch.object(server.api_client, "acquire_polling_lock", AsyncMock(return_value=True)):
            _, task = await server.start_polling_updates(stop)
            await task
            stop.clear()
            await server.register_webhook_with_retry(stop)
        for call in (app.bot.set_webhook, app.updater.start_polling):
            self.assertEqual(set(call.await_args.kwargs["allowed_updates"]),
                             {"message", "callback_query", "chat_member", "chat_join_request"})

    async def test_join_request_auth_and_error_sanitization(self):
        request = types.SimpleNamespace(headers={}, json=AsyncMock(return_value={}))
        with patch.object(server, "apply_join_request", AsyncMock(return_value=True)) as action:
            self.assertEqual((await server.internal_join_request(request)).status_code, 401)
            request.json.assert_not_awaited()
            request.headers = {"X-Internal-Secret": server.INTERNAL_API_SECRET}
            self.assertEqual(await server.internal_join_request(request), {"ok": True})
            action.return_value = False
            self.assertEqual((await server.internal_join_request(request)).status_code, 403)
            action.side_effect = RuntimeError("sensitive payload")
            with self.assertLogs(server.logger, level="WARNING") as logs:
                response = await server.internal_join_request(request)
            self.assertEqual(response.status_code, 502)
            self.assertNotIn("sensitive payload", str(logs.output))


class GroupVerifyBanEndpointTestCase(unittest.IsolatedAsyncioTestCase):
    async def test_expiry_distinguishes_existing_ban_from_fresh_action(self) -> None:
        request = types.SimpleNamespace(headers={"X-Internal-Secret": server.INTERNAL_API_SECRET}, json=AsyncMock())
        with patch.object(server, "apply_group_verify_expire", AsyncMock(side_effect=[True, False])):
            self.assertEqual(await server.internal_group_verify_expire(request), {"ok": True, "alreadyBanned": True})
            self.assertEqual(await server.internal_group_verify_expire(request), {"ok": True})

    async def test_secret_required_and_errors_redacted(self) -> None:
        request = types.SimpleNamespace(headers={}, json=AsyncMock(return_value={"chatId": -7, "telegramUserId": 11}))
        with patch.object(server, "apply_group_verify_ban", AsyncMock(return_value=True)) as apply:
            self.assertEqual((await server.internal_group_verify_ban(request)).status_code, 401)
            request.json.assert_not_awaited()
            request.headers = {"X-Internal-Secret": server.INTERNAL_API_SECRET}
            self.assertEqual(await server.internal_group_verify_ban(request), {"ok": True})
            apply.return_value = False
            self.assertEqual((await server.internal_group_verify_ban(request)).status_code, 403)
            apply.side_effect = RuntimeError("sensitive payload")
            with self.assertLogs(server.logger, level="WARNING") as logs:
                response = await server.internal_group_verify_ban(request)
            self.assertEqual(response.status_code, 502)
            self.assertNotIn("sensitive payload", str(logs.output))


class EmbyCompensationAlertEndpointTestCase(unittest.IsolatedAsyncioTestCase):
    @staticmethod
    def _request(payload, secret: str | None = None):
        return types.SimpleNamespace(
            headers={"X-Internal-Secret": secret if secret is not None else os.environ["INTERNAL_API_SECRET"]},
            json=AsyncMock(return_value=payload),
        )

    async def test_rejects_invalid_internal_secret_before_parsing(self) -> None:
        request = self._request({"action": "delete"}, secret="wrong-secret")
        with patch.object(server, "send_emby_compensation_alert_notification", AsyncMock()) as notify:
            response = await server.notify_emby_compensation_alert(request)
        self.assertEqual(response.status_code, 401)
        request.json.assert_not_awaited()
        notify.assert_not_awaited()

    async def test_valid_payload_dispatches_and_returns_handler_result(self) -> None:
        payload = {"action": "delete", "embyUserId": "emby_user_1", "retries": 7}
        with patch.object(
            server, "send_emby_compensation_alert_notification", AsyncMock(return_value={"ok": True, "sent": True})
        ) as notify:
            response = await server.notify_emby_compensation_alert(self._request(payload))
        self.assertEqual(response, {"ok": True, "sent": True})
        notify.assert_awaited_once_with(server.tg_app.bot, payload)


class P115AccountAlertEndpointTestCase(unittest.IsolatedAsyncioTestCase):
    @staticmethod
    def _request(payload, secret: str | None = None):
        return types.SimpleNamespace(
            headers={"X-Internal-Secret": secret if secret is not None else os.environ["INTERNAL_API_SECRET"]},
            json=AsyncMock(return_value=payload),
        )

    async def test_rejects_invalid_internal_secret_before_parsing(self) -> None:
        request = self._request({"event": "expired", "recipient": "admin"}, secret="wrong-secret")
        with patch.object(server, "send_p115_account_alert_notification", AsyncMock()) as notify:
            response = await server.notify_p115_account_alert(request)
        self.assertEqual(response.status_code, 401)
        self.assertEqual(response.content, {"error": "unauthorized"})
        request.json.assert_not_awaited()
        notify.assert_not_awaited()

    async def test_invalid_payload_returns_400_without_sending(self) -> None:
        cases = {
            "invalid_event": {"event": "disabled", "recipient": "admin"},
            "invalid_recipient": {"event": "expired", "recipient": "group"},
            "invalid_owner_telegram_id": {"event": "expired", "recipient": "owner"},
        }
        for error_code, payload in cases.items():
            with self.subTest(error_code=error_code):
                with patch.object(server, "send_p115_account_alert_notification", AsyncMock()) as notify:
                    response = await server.notify_p115_account_alert(self._request(payload))
                self.assertEqual(response.status_code, 400)
                self.assertEqual(response.content, {"ok": False, "sent": False, "error": error_code})
                notify.assert_not_awaited()

    async def test_valid_payload_dispatches_and_returns_handler_result(self) -> None:
        payload = {"event": "cooling_down", "recipient": "admin", "reasonCode": "provider_rate_limited"}
        with patch.object(
            server, "send_p115_account_alert_notification", AsyncMock(return_value={"ok": True, "sent": True})
        ) as notify:
            response = await server.notify_p115_account_alert(self._request(payload))
        self.assertEqual(response, {"ok": True, "sent": True})
        notify.assert_awaited_once_with(server.tg_app.bot, payload)


class P115SeatEndpointTestCase(unittest.IsolatedAsyncioTestCase):
    def _request(self, **fields):
        data = {"recipient": "passenger", "event": "joined", "telegramId": 123}
        return P115AccountAlertEndpointTestCase._request({**data, **fields})

    async def test_auth_and_payload_rejected_before_send(self):
        request = P115AccountAlertEndpointTestCase._request({}, secret="wrong-secret")
        with patch.object(server.tg_app, "bot", new=AsyncMock()) as bot:
            self.assertEqual((await server.notify_p115_seat(request)).status_code, 401)
            request.json.assert_not_awaited()
            malformed = self._request()
            malformed.json.side_effect = ValueError("invalid json")
            self.assertEqual((await server.notify_p115_seat(malformed)).status_code, 400)
            for fields in [
                {"event": []}, {"recipient": "admin"}, {"telegramId": -100},
                {"telegramId": True}, {"telegramId": "123"}, {"event": "approve"},
            ]:
                with self.subTest(fields=fields):
                    response = await server.notify_p115_seat(self._request(**fields))
                    self.assertEqual(response.status_code, 400)
            bot.send_message.assert_not_awaited()

    async def test_private_notification_only_uses_fixed_template(self):
        with patch.object(server.tg_app, "bot", new=AsyncMock()) as bot:
            for event in ("joined", "left", "removed", "closed", "paused", "resumed"):
                messages = []
                for recipient in ("host", "passenger"):
                    response = await server.notify_p115_seat(
                        self._request(event=event, recipient=recipient, reason="UNTRUSTED")
                    )
                    self.assertEqual(response, {"ok": True, "sent": True})
                    kwargs = bot.send_message.await_args.kwargs
                    self.assertEqual(kwargs["chat_id"], 123)
                    self.assertNotIn("UNTRUSTED", kwargs["text"])
                    self.assertNotIn("reply_markup", kwargs)
                    messages.append(kwargs["text"])
                self.assertNotEqual(*messages)

    async def test_send_failure_is_sanitized(self):
        with patch.object(server.tg_app, "bot", new=AsyncMock()) as bot:
            bot.send_message.side_effect = RuntimeError("UNTRUSTED")
            with self.assertLogs(level="ERROR") as logs:
                response = await server.notify_p115_seat(self._request())
            self.assertFalse(response["sent"])
            self.assertNotIn("UNTRUSTED", str(logs.output))
            bot.send_message.assert_awaited_once()


class ResourcePointsNotificationTests(unittest.IsolatedAsyncioTestCase):
    """投稿审核通知、兑换包到期提醒只接受服务端鉴权的私聊投递。"""

    _request = staticmethod(P115AccountAlertEndpointTestCase._request)
    approved = dict(telegramId=123, submissionId="submission", title="A&B <片名>", status="approved",
                    awardedPoints=10, balance=110)
    expiry = dict(telegramId=123, grantId="grant", libraryName="电影 & <精选>",
                  expiresAt="2026-12-27T00:01:02+09:00")

    async def test_private_auth_and_input_validation(self):
        """鉴权失败不读请求；非法 ID、计分和无时区的时间不发消息。"""
        with patch.object(server.tg_app, "bot", new=AsyncMock()) as bot:
            for send, payload, invalid in (
                (server.notify_resource_submission, self.approved, [
                    {"submissionId": ""}, {"status": "pending"}, {"status": "rejected", "reviewNote": ""},
                    {"bonusPoints": -1}, {"bonusPoints": 11}, {"awardedPoints": True}, {"balance": -1},
                ]),
                (server.notify_hidden_library_expiry, self.expiry, [
                    {"grantId": ""}, {"libraryName": False}, {"expiresAt": "not-a-date"},
                    {"expiresAt": "2026-12-26T23:00:00"},
                ]),
            ):
                request = self._request(payload, secret="wrong")
                self.assertEqual((await send(request)).status_code, 401)
                request.json.assert_not_awaited()
                malformed = self._request(payload)
                malformed.json.side_effect = ValueError("invalid")
                self.assertEqual((await send(malformed)).status_code, 400)
                for fields in invalid + [{"telegramId": True}, {"telegramId": -10}, {"telegramId": 2**63}]:
                    with self.subTest(fields=fields):
                        self.assertEqual((await send(self._request(payload | fields))).status_code, 400)
            bot.send_message.assert_not_awaited()

    async def test_result_uses_actual_total_and_positive_bonus_only(self):
        """用户只看到实际发放总分、非零额外奖励和余额。"""
        with patch.object(server.tg_app, "bot", new=AsyncMock()) as bot:
            for bonus in (None, 0, 20):
                data = dict(self.approved, awardedPoints=10 + (bonus or 0), reviewNote="INTERNAL")
                if bonus is not None:
                    data["bonusPoints"] = bonus
                result = await server.notify_resource_submission(self._request(data))
                self.assertEqual(result, {"ok": True, "sent": True})
                kwargs = bot.send_message.await_args.kwargs
                self.assertEqual(kwargs["chat_id"], 123)
                self.assertEqual(kwargs["parse_mode"], "HTML")
                self.assertTrue(kwargs["link_preview_options"].is_disabled)
                self.assertIn("A&amp;B &lt;片名&gt;", kwargs["text"])
                self.assertNotIn("INTERNAL", kwargs["text"])
                self.assertIn("当前积分：110", kwargs["text"])
                self.assertIn(f"获得 {data['awardedPoints']} 积分", kwargs["text"])
                self.assertEqual("额外奖励" in kwargs["text"], bool(bonus))
                if bonus:
                    self.assertIn("其中额外奖励 20", kwargs["text"])

    async def test_rejection_hides_links_and_points(self):
        """驳回原因安全转义，敏感内容不进通知。"""
        with patch.object(server.tg_app, "bot", new=AsyncMock()) as bot:
            data = dict(telegramId=123, submissionId="sub", title="影片", status="rejected", reviewNote="重复 <版本>")
            await server.notify_resource_submission(self._request(data))
            text = bot.send_message.await_args.kwargs["text"]
            self.assertIn("重复 &lt;版本&gt;", text)
            self.assertNotIn("积分", text)
            await server.notify_resource_submission(self._request(dict(data, reviewNote="https://115.com/s/demo")))
            self.assertNotIn("115.com", bot.send_message.await_args.kwargs["text"])

    async def test_expiry_retains_supplied_offset_and_safe_library_entry(self):
        """提醒直接使用 API 返回的业务时间，按钮不执行扣分。"""
        with patch.object(server.tg_app, "bot", new=AsyncMock()) as bot, patch.object(
            server.runtime_settings_service, "get_mini_app_url", AsyncMock(side_effect=["https://ember.example.org", ""])
        ):
            self.assertEqual(await server.notify_hidden_library_expiry(self._request(self.expiry)), {"ok": True, "sent": True})
            kwargs = bot.send_message.await_args.kwargs
            self.assertIn("兑换包即将到期", kwargs["text"])
            self.assertIn("包名：电影 &amp; &lt;精选&gt;", kwargs["text"])
            self.assertIn("2026-12-27 00:01:02 +09:00", kwargs["text"])
            btn = kwargs["reply_markup"].inline_keyboard[0][0]
            self.assertIn("兑换包", btn.text)
            self.assertTrue(btn.web_app.url.endswith("/console/resource-submissions?tab=libraries"))
            self.assertIsNone(btn.callback_data)
            await server.notify_hidden_library_expiry(self._request(dict(self.expiry, expiresAt="2026-12-26T15:01:02Z")))
            self.assertIn("2026-12-26 15:01:02 +00:00", bot.send_message.await_args.kwargs["text"])
            self.assertIn("前往 Web", bot.send_message.await_args.kwargs["text"])
            self.assertIn("续期兑换包", bot.send_message.await_args.kwargs["text"])

    async def test_delivery_failure_is_visible_and_sanitized(self):
        """非 2xx 使调用方感知失败，日志不含消息原文。"""
        with patch.object(server.tg_app, "bot", new=AsyncMock()) as bot:
            bot.send_message.side_effect = RuntimeError("secret fixture")
            with self.assertLogs(level="ERROR") as logs:
                response = await server.notify_resource_submission(self._request(self.approved))
            self.assertEqual(response.status_code, 502)
            self.assertNotIn("secret fixture", str(logs.output))
            self.assertNotIn("片名", str(logs.output))
            bot.send_message.assert_awaited_once()


class PollingLockRenewTestCase(unittest.IsolatedAsyncioTestCase):
    """polling 锁续租：瞬时失败在租约内重试，只有真丢锁才停止并请求进程退出。"""

    def setUp(self) -> None:
        self.updater = types.SimpleNamespace(running=True, stop=AsyncMock())
        self.clock = 0.0
        patches = [
            patch.object(server.tg_app, "updater", self.updater),
            patch.object(server, "POLLING_LOCK_RENEW_INTERVAL_SECONDS", 0.001),
            patch.object(server, "_monotonic", lambda: self.clock),
            patch.object(server, "request_process_exit"),
        ]
        mocks = [item.start() for item in patches]
        self.exit_mock = mocks[-1]
        for item in patches:
            self.addCleanup(item.stop)

    async def _run(self, outcomes: list[str], stop_event: asyncio.Event) -> AsyncMock:
        """按顺序返回续租结果，每次续租推进 30 秒；结果用完后正常收尾。"""
        remaining = list(outcomes)

        async def renew(owner_id: str, lease_seconds: int) -> str:
            self.clock += 30
            outcome = remaining.pop(0)
            if not remaining:
                stop_event.set()
            return outcome

        renew_mock = AsyncMock(side_effect=renew)
        with patch.object(server.api_client, "renew_polling_lock", renew_mock):
            await asyncio.wait_for(server.renew_polling_lock_loop("owner-1", stop_event), timeout=5)
        return renew_mock

    async def test_transient_failure_keeps_polling_and_retries(self) -> None:
        stop_event = asyncio.Event()
        renew_mock = await self._run(["unavailable", "renewed", "renewed"], stop_event)

        self.assertEqual(renew_mock.await_count, 3)
        self.updater.stop.assert_not_awaited()
        self.exit_mock.assert_not_called()

    async def test_explicit_lost_stops_polling_and_requests_exit(self) -> None:
        stop_event = asyncio.Event()
        renew_mock = await self._run(["lost", "renewed"], stop_event)

        self.assertEqual(renew_mock.await_count, 1)
        self.updater.stop.assert_awaited_once()
        self.exit_mock.assert_called_once()
        self.assertTrue(stop_event.is_set())

    async def test_failures_until_lease_expiry_stop_polling_and_request_exit(self) -> None:
        stop_event = asyncio.Event()
        renew_mock = await self._run(["unavailable"] * 5, stop_event)

        self.assertEqual(renew_mock.await_count, 3)
        self.updater.stop.assert_awaited_once()
        self.exit_mock.assert_called_once()

    async def test_success_resets_lease_window(self) -> None:
        stop_event = asyncio.Event()
        renew_mock = await self._run(["unavailable", "unavailable", "renewed", "unavailable", "unavailable", "renewed"], stop_event)

        self.assertEqual(renew_mock.await_count, 6)
        self.exit_mock.assert_not_called()

    async def test_lifespan_shutdown_skips_stopped_updater_and_still_releases_lock(self) -> None:
        self.updater.running = False
        release_mock = AsyncMock()

        async def fake_start(stop_event: asyncio.Event):
            return "owner-1", asyncio.create_task(asyncio.sleep(0))

        with (
            patch.object(server, "TELEGRAM_UPDATE_MODE", server.TELEGRAM_UPDATE_MODE_POLLING),
            patch.object(server, "start_polling_updates", fake_start),
            patch.object(server, "sync_bot_commands", AsyncMock()),
            patch.object(server.api_client, "init", AsyncMock()),
            patch.object(server.api_client, "close", AsyncMock()),
            patch.object(server.api_client, "release_polling_lock", release_mock),
        ):
            async with server.lifespan(None):
                pass

        self.updater.stop.assert_not_awaited()
        release_mock.assert_awaited_once_with("owner-1")


class TraceIdEntryTestCase(unittest.IsolatedAsyncioTestCase):
    def _request(self, path: str, headers: dict[str, str]):
        return types.SimpleNamespace(
            method="POST",
            headers=headers,
            url=types.SimpleNamespace(path=path),
            scope={"route": types.SimpleNamespace(path=path)},
        )

    async def _dispatch(self, headers: dict[str, str], status_code: int = 500, path: str = "/notify/ranking"):
        """执行中间件，返回路由内与访问日志输出时各自看到的 traceId。"""
        seen: dict[str, str | None] = {}

        async def call_next(request):
            seen["route"] = trace.get_trace_id()
            return types.SimpleNamespace(status_code=status_code)

        def record_access_log(*args, **kwargs) -> None:
            seen["access_log"] = trace.get_trace_id()

        with patch.object(server.logger, "log", side_effect=record_access_log) as log_mock:
            await server.log_http_request(self._request(path, headers), call_next)
        return seen, log_mock

    async def test_http_request_adopts_request_id_only_with_internal_secret(self) -> None:
        seen, log_mock = await self._dispatch(
            {"X-Internal-Secret": server.INTERNAL_API_SECRET, "X-Request-Id": "bot-notify-42"}
        )

        self.assertEqual(seen, {"route": "bot-notify-42", "access_log": "bot-notify-42"})
        self.assertEqual(log_mock.call_args.args[0], logging.INFO)

    async def test_http_request_ignores_request_id_without_valid_internal_secret(self) -> None:
        for headers in (
            {"X-Request-Id": "external-id"},
            {"X-Internal-Secret": "wrong-secret", "X-Request-Id": "external-id"},
            {"X-Internal-Secret": "", "X-Request-Id": "external-id"},
        ):
            with self.subTest(headers=headers):
                seen, _ = await self._dispatch(headers)

                self.assertRegex(seen["route"], r"^[0-9a-f]{16}$")
                self.assertEqual(seen["access_log"], seen["route"])

    async def test_http_request_ignores_request_id_when_internal_secret_not_configured(self) -> None:
        with patch.object(server, "INTERNAL_API_SECRET", ""):
            seen, _ = await self._dispatch({"X-Internal-Secret": "", "X-Request-Id": "external-id"})

        self.assertRegex(seen["route"], r"^[0-9a-f]{16}$")

    async def test_http_request_generates_trace_id_when_header_invalid_or_missing(self) -> None:
        secret = {"X-Internal-Secret": server.INTERNAL_API_SECRET}
        for headers in (
            dict(secret),
            {**secret, "X-Request-Id": "bad value\nforged"},
            {**secret, "X-Request-Id": "x" * 65},
        ):
            with self.subTest(headers=headers):
                trace.set_trace_id("previous-request")
                seen, _ = await self._dispatch(headers)

                self.assertRegex(seen["route"], r"^[0-9a-f]{16}$")
                self.assertEqual(seen["access_log"], seen["route"])

    async def test_http_request_tolerates_non_ascii_internal_secret(self) -> None:
        for headers in (
            {"X-Internal-Secret": "\u00e4\u00bd\u00a0", "X-Request-Id": "external-id"},
            {"X-Internal-Secret": "\u00e4\u00bd\u00a0"},
        ):
            with self.subTest(headers=headers):
                seen, _ = await self._dispatch(headers)

                self.assertRegex(seen["route"], r"^[0-9a-f]{16}$")
                self.assertEqual(seen["access_log"], seen["route"])

    async def test_non_ascii_configured_secret_keeps_health_available_and_rejects_internal_requests(self) -> None:
        with patch.object(server, "INTERNAL_API_SECRET", "界" * 32):
            seen, _ = await self._dispatch({}, path="/health")
            self.assertRegex(seen["route"], r"^[0-9a-f]{16}$")
            request = self._request("/notify/ranking", {"X-Internal-Secret": "ascii"})
            self.assertEqual(server._verify_internal_secret(request).status_code, 401)

    async def test_verify_internal_secret_rejects_non_ascii_header(self) -> None:
        request = types.SimpleNamespace(headers={"X-Internal-Secret": "\u00e4\u00bd\u00a0"})

        response = server._verify_internal_secret(request)

        self.assertEqual(response.status_code, 401)

    async def test_http_request_keeps_health_skip_and_success_log_level(self) -> None:
        health_seen, health_log = await self._dispatch({}, status_code=500, path="/health")
        health_log.assert_not_called()
        self.assertRegex(health_seen["route"], r"^[0-9a-f]{16}$")

        original_debug = server.BOT_DEBUG_LOGGING
        server.BOT_DEBUG_LOGGING = False
        try:
            _, success_log = await self._dispatch({}, status_code=200)
        finally:
            server.BOT_DEBUG_LOGGING = original_debug
        success_log.assert_not_called()

    async def test_update_lifecycle_sets_trace_id_and_still_schedules_menu_sync(self) -> None:
        update = object()
        context = types.SimpleNamespace(bot=object())
        seen: list[str | None] = []

        async def fake_schedule(bot, received_update) -> None:
            seen.append(trace.get_trace_id())

        self.assertIsNone(trace.get_trace_id())
        with patch.object(server, "schedule_group_menu_sync", AsyncMock(side_effect=fake_schedule)) as schedule:
            await server.handle_update_lifecycle(update, context)

        schedule.assert_awaited_once_with(context.bot, update)
        self.assertRegex(seen[0], r"^[0-9a-f]{16}$")
        self.assertEqual(trace.get_trace_id(), seen[0])

    async def test_update_lifecycle_reuses_trace_id_of_webhook_request(self) -> None:
        trace.set_trace_id("webhook-request-id")

        with (
            patch.object(server, "TELEGRAM_UPDATE_MODE", server.TELEGRAM_UPDATE_MODE_WEBHOOK),
            patch.object(server, "schedule_group_menu_sync", AsyncMock()),
        ):
            await server.handle_update_lifecycle(object(), types.SimpleNamespace(bot=object()))

        self.assertEqual(trace.get_trace_id(), "webhook-request-id")

    async def test_update_lifecycle_starts_new_trace_id_for_each_polling_update(self) -> None:
        trace.set_trace_id("previous-update-id")
        seen: list[str | None] = []

        async def fake_schedule(bot, received_update) -> None:
            seen.append(trace.get_trace_id())

        with (
            patch.object(server, "TELEGRAM_UPDATE_MODE", server.TELEGRAM_UPDATE_MODE_POLLING),
            patch.object(server, "schedule_group_menu_sync", AsyncMock(side_effect=fake_schedule)),
        ):
            await server.handle_update_lifecycle(object(), types.SimpleNamespace(bot=object()))
            await server.handle_update_lifecycle(object(), types.SimpleNamespace(bot=object()))

        self.assertRegex(seen[0], r"^[0-9a-f]{16}$")
        self.assertRegex(seen[1], r"^[0-9a-f]{16}$")
        self.assertEqual(len({"previous-update-id", *seen}), 3)


class ServerWebhookRetryTestCase(unittest.IsolatedAsyncioTestCase):
    async def test_safe_request_log_uses_route_template_without_query(self) -> None:
        request = types.SimpleNamespace(
            method="GET",
            headers={},
            url=types.SimpleNamespace(path="/notify/item-1"),
            scope={"route": types.SimpleNamespace(path="/notify/:id")},
        )
        call_next = AsyncMock(return_value=types.SimpleNamespace(status_code=204))
        original_debug = server.BOT_DEBUG_LOGGING
        server.BOT_DEBUG_LOGGING = True
        try:
            with patch.object(server.logger, "log") as log_mock:
                response = await server.log_http_request(request, call_next)
        finally:
            server.BOT_DEBUG_LOGGING = original_debug

        self.assertEqual(response.status_code, 204)
        log_mock.assert_called_once()
        self.assertEqual(log_mock.call_args.args[0], logging.DEBUG)
        rendered = " ".join(str(value) for value in log_mock.call_args.args)
        self.assertIn("/notify/:id", rendered)
        self.assertNotIn("item-1", rendered)
    async def test_register_webhook_with_retry_stops_after_max_attempts(self) -> None:
        stop_event = asyncio.Event()

        with (
            patch.object(server.tg_app.bot, "set_webhook", AsyncMock(side_effect=RuntimeError("network down"))),
            patch.object(server.logger, "warning") as warning_mock,
            patch.object(server.logger, "error") as error_mock,
            patch.object(stop_event, "wait", AsyncMock(side_effect=asyncio.TimeoutError)),
        ):
            result = await server.register_webhook_with_retry(stop_event)

        self.assertFalse(result)
        self.assertEqual(warning_mock.call_count, server.WEBHOOK_REGISTER_MAX_ATTEMPTS)
        error_mock.assert_called_once()

    async def test_health_returns_degraded_when_webhook_not_registered(self) -> None:
        server._webhook_registration_state["mode"] = server.TELEGRAM_UPDATE_MODE_WEBHOOK
        server._webhook_registration_state["registered"] = False
        server._webhook_registration_state["attempts"] = 6
        server._webhook_registration_state["lastError"] = "network down"

        payload = await server.health()

        self.assertEqual(payload["status"], "degraded")
        self.assertFalse(payload["webhookRegistered"])
        self.assertEqual(payload["webhookRegisterAttempts"], 6)
        self.assertEqual(payload["lastWebhookRegisterError"], "network down")

    async def test_health_returns_ok_when_webhook_registered(self) -> None:
        server._webhook_registration_state["mode"] = server.TELEGRAM_UPDATE_MODE_WEBHOOK
        server._webhook_registration_state["registered"] = True
        server._webhook_registration_state["attempts"] = 1
        server._webhook_registration_state["lastError"] = ""

        payload = await server.health()

        self.assertEqual(payload["status"], "ok")
        self.assertTrue(payload["webhookRegistered"])

    async def test_notify_subscription_auto_approved_rejects_invalid_internal_secret(self) -> None:
        request = types.SimpleNamespace(
            headers={"X-Internal-Secret": "wrong-secret"},
            json=AsyncMock(return_value={"id": "sub_auto_1"}),
        )

        response = await server.notify_subscription_auto_approved(request)

        self.assertEqual(response.status_code, 401)
        self.assertEqual(response.content, {"error": "unauthorized"})

    async def test_notify_subscription_auto_approved_dispatches_handler(self) -> None:
        payload = {"id": "sub_auto_1", "planGroupKey": "VIP_A"}
        request = types.SimpleNamespace(
            headers={"X-Internal-Secret": os.environ["INTERNAL_API_SECRET"]},
            json=AsyncMock(return_value=payload),
        )

        with patch.object(server, "send_auto_approved_subscription_notification", AsyncMock()) as notify_mock:
            response = await server.notify_subscription_auto_approved(request)

        self.assertEqual(response, {"ok": True})
        notify_mock.assert_awaited_once_with(server.tg_app.bot, payload)

    async def test_sync_bot_commands_toggles_chat_menu_button(self) -> None:
        fake_bot = AsyncMock()
        fake_app = types.SimpleNamespace(bot=fake_bot)

        with (
            patch.object(server, "tg_app", fake_app),
            patch.object(server, "resolve_command_scope_chat_ids", AsyncMock(return_value=(10001, None))),
            patch.object(
                server.runtime_settings_service,
                "get_mini_app_url",
                AsyncMock(return_value="https://ember.example.com"),
            ),
        ):
            await server.sync_bot_commands()

        menu_btn = fake_bot.set_chat_menu_button.call_args.kwargs["menu_button"]
        self.assertIsInstance(menu_btn, server.MenuButtonWebApp)
        self.assertEqual(menu_btn.web_app.url, "https://ember.example.com")

        fake_bot.reset_mock()
        with (
            patch.object(server, "tg_app", fake_app),
            patch.object(server, "resolve_command_scope_chat_ids", AsyncMock(return_value=(10001, None))),
            patch.object(
                server.runtime_settings_service,
                "get_mini_app_url",
                AsyncMock(return_value=""),
            ),
        ):
            await server.sync_bot_commands()

        restored_btn = fake_bot.set_chat_menu_button.call_args.kwargs["menu_button"]
        self.assertIsInstance(restored_btn, server.MenuButtonCommands)
