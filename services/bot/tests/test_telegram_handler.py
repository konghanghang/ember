import asyncio
import os
import sys
import types
from types import SimpleNamespace
import unittest
from unittest.mock import AsyncMock, Mock, patch

os.environ["TELEGRAM_BOT_TOKEN"] = "test-token"
os.environ["INTERNAL_API_SECRET"] = "0123456789abcdef0123456789abcdef"
os.environ["TELEGRAM_UPDATE_MODE"] = "polling"

if "httpx" not in sys.modules:
    httpx_stub = types.ModuleType("httpx")

    class Request:
        def __init__(self, method: str, url: str) -> None:
            self.method = method
            self.url = url

    class Response:
        def __init__(self, status_code: int = 200, *, request=None, json=None) -> None:
            self.status_code = status_code
            self.request = request
            self._json = {} if json is None else json

        def json(self):
            return self._json

    class AsyncClient:
        async def request(self, *args, **kwargs):
            raise RuntimeError("httpx stub should not send requests in tests")

        async def aclose(self) -> None:
            return None

    class Limits:
        def __init__(self, *args, **kwargs) -> None:
            self.args = args
            self.kwargs = kwargs

    class Timeout:
        def __init__(self, *args, **kwargs) -> None:
            self.args = args
            self.kwargs = kwargs

    class HTTPStatusError(Exception):
        def __init__(self, message: str, request=None, response=None) -> None:
            super().__init__(message)
            self.request = request
            self.response = response

    httpx_stub.Request = Request
    httpx_stub.Response = Response
    httpx_stub.AsyncClient = AsyncClient
    httpx_stub.Limits = Limits
    httpx_stub.Timeout = Timeout
    httpx_stub.HTTPStatusError = HTTPStatusError
    sys.modules["httpx"] = httpx_stub

if "dotenv" not in sys.modules:
    dotenv_stub = types.ModuleType("dotenv")

    def load_dotenv(*args, **kwargs) -> bool:
        return False

    dotenv_stub.load_dotenv = load_dotenv
    sys.modules["dotenv"] = dotenv_stub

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
    pass


class InlineKeyboardButton:
    def __init__(self, text: str, callback_data: str | None = None, url: str | None = None) -> None:
        self.text = text
        self.callback_data = callback_data
        self.url = url


class InlineKeyboardMarkup:
    def __init__(self, inline_keyboard):
        self.inline_keyboard = inline_keyboard


class _AwaitableStub:
    def __await__(self):
        if False:
            yield None
        return None


class _ScopeBase:
    def __init__(self, *args, **kwargs) -> None:
        self.args = args
        self.kwargs = kwargs


telegram_stub.InputMediaPhoto = getattr(telegram_stub, "InputMediaPhoto", InputMediaPhoto)
telegram_stub.WebAppInfo = getattr(telegram_stub, "WebAppInfo", _ScopeBase)
telegram_stub.LinkPreviewOptions = getattr(telegram_stub, "LinkPreviewOptions", _ScopeBase)
telegram_stub.Update = getattr(telegram_stub, "Update", Update)
telegram_stub.InlineKeyboardButton = getattr(telegram_stub, "InlineKeyboardButton", InlineKeyboardButton)
telegram_stub.InlineKeyboardMarkup = getattr(telegram_stub, "InlineKeyboardMarkup", InlineKeyboardMarkup)
telegram_stub.BotCommandScopeAllGroupChats = getattr(telegram_stub, "BotCommandScopeAllGroupChats", _ScopeBase)
telegram_stub.BotCommandScopeChat = getattr(telegram_stub, "BotCommandScopeChat", _ScopeBase)
telegram_stub.BotCommandScopeChatAdministrators = getattr(telegram_stub, "BotCommandScopeChatAdministrators", _ScopeBase)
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
    def token(self, *args, **kwargs):
        return self

    def build(self):
        return _FakeApplication()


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
telegram_ext_stub.ContextTypes = getattr(telegram_ext_stub, "ContextTypes", _ContextTypes)
telegram_ext_stub.MessageHandler = getattr(telegram_ext_stub, "MessageHandler", _Handler)
telegram_ext_stub.TypeHandler = getattr(telegram_ext_stub, "TypeHandler", _Handler)
telegram_ext_stub.filters = getattr(telegram_ext_stub, "filters", _Filters)

from app.formatters.message_formatter import format_result_message
from app import bot_admin
from app import menu_sync
from app.handlers import telegram_handler


class _StubUser:
    def __init__(self, user_id: int) -> None:
        self.id = user_id


class _StubChat:
    def __init__(self, chat_id: int, chat_type: str = "private") -> None:
        self.id = chat_id
        self.type = chat_type


class _StubBot:
    def __init__(self) -> None:
        self.id = 5001
        self.send_message = AsyncMock()
        self.send_photo = AsyncMock()
        self.edit_message_text = AsyncMock()
        self.edit_message_caption = AsyncMock()
        self.get_chat_member = AsyncMock()


class _StubMessage:
    def __init__(
        self,
        *,
        chat_id: int,
        user_id: int,
        text: str | None = None,
        message_id: int = 0,
        photo=None,
        text_html: str | None = None,
        bot: _StubBot | None = None,
        chat_type: str = "private",
        reply_markup=None,
    ) -> None:
        self.chat_id = chat_id
        self.chat = _StubChat(chat_id, chat_type)
        self.from_user = _StubUser(user_id)
        self.text = text
        self.message_id = message_id
        self.photo = photo or []
        self.text_html = text_html
        self.caption_html = None
        self.text = text
        self.caption = None
        self.reply_markup = reply_markup
        self.reply_text = AsyncMock()
        self._bot = bot or _StubBot()

    def get_bot(self) -> _StubBot:
        return self._bot


class _StubQuery:
    def __init__(self, *, data: str, user_id: int, message: _StubMessage | None) -> None:
        self.data = data
        self.from_user = _StubUser(user_id)
        self.message = message
        self.answer = AsyncMock()
        self.edit_message_text = AsyncMock()
        self.edit_message_caption = AsyncMock()


class _StubUpdate:
    def __init__(self, *, callback_query: _StubQuery | None = None, message: _StubMessage | None = None) -> None:
        self.callback_query = callback_query
        self.message = message


class TelegramHandlerTestCase(unittest.IsolatedAsyncioTestCase):
    def test_pending_reject_requests_removed(self) -> None:
        self.assertFalse(hasattr(telegram_handler, "pending_reject_requests"))

    async def test_handle_count_uses_camel_case_media_stats(self) -> None:
        message = _StubMessage(chat_id=2001, user_id=1001)
        update = _StubUpdate(message=message)

        with patch.object(
            telegram_handler.api_client,
            "get_media_stats",
            AsyncMock(
                return_value={
                    "success": True,
                    "data": {
                        "movieCount": 12,
                        "seriesCount": 5,
                        "episodeCount": 98,
                    },
                }
            ),
        ):
            await telegram_handler.handle_count(update, None)

        message.reply_text.assert_awaited_once()
        text = message.reply_text.await_args.args[0]
        self.assertIn("电影：<b>12</b>", text)
        self.assertIn("剧集：<b>5</b>", text)
        self.assertIn("总集数：<b>98</b>", text)

    async def test_do_search_reads_data_field_and_keeps_filtering(self) -> None:
        message = _StubMessage(chat_id=2001, user_id=1001)
        message.reply_text.return_value = types.SimpleNamespace(chat_id=2001, message_id=3001)

        with patch.object(
            telegram_handler.api_client,
            "search_tmdb",
            AsyncMock(
                return_value={
                    "data": [
                        {
                            "id": 11,
                            "title": "Movie Result",
                            "mediaType": "movie",
                            "posterPath": "",
                        },
                        {
                            "id": 22,
                            "title": "Person Result",
                            "mediaType": "person",
                            "posterPath": "",
                        },
                        {
                            "id": 33,
                            "title": "TV Result",
                            "mediaType": "tv",
                            "posterPath": "",
                        },
                    ],
                    "total": 3,
                }
            ),
        ):
            await telegram_handler._do_search(message, 1001, "dark", "multi")

        message.reply_text.assert_awaited_once()
        text = message.reply_text.await_args.kwargs["text"]
        keyboard = message.reply_text.await_args.kwargs["reply_markup"]
        self.assertIn("Movie Result", text)
        self.assertIn("TV Result", text)
        self.assertNotIn("Person Result", text)
        self.assertEqual(
            [button.callback_data for row in keyboard.inline_keyboard for button in row],
            ["sub:pick:0", "sub:pick:1"],
        )

    async def test_send_subscription_notification_returns_delivery_refs_for_all_approval_admins(self) -> None:
        bot = _StubBot()
        bot.send_message.side_effect = [
            types.SimpleNamespace(chat_id=1001, message_id=11),
            types.SimpleNamespace(chat_id=1002, message_id=12),
        ]

        with patch.object(
            telegram_handler.runtime_settings_service,
            "get_approval_admin_ids",
            AsyncMock(return_value=(1001, 1002)),
        ):
            deliveries = await telegram_handler.send_subscription_notification(
                bot,
                {
                    "id": "sub_123",
                    "type": "MOVIE",
                    "name": "Test Movie",
                    "userName": "ember-user",
                    "tmdbId": 42,
                },
            )

        self.assertEqual(
            deliveries,
            [
                {
                    "adminTelegramId": 1001,
                    "chatId": 1001,
                    "messageId": 11,
                    "hasPhoto": False,
                    "deliveryStatus": "sent",
                },
                {
                    "adminTelegramId": 1002,
                    "chatId": 1002,
                    "messageId": 12,
                    "hasPhoto": False,
                    "deliveryStatus": "sent",
                },
            ],
        )
        self.assertEqual(bot.send_message.await_count, 2)

    async def test_send_subscription_notification_sends_to_approval_admins_concurrently(self) -> None:
        bot = _StubBot()
        in_flight = 0
        max_in_flight = 0

        async def send_message(**kwargs):
            nonlocal in_flight, max_in_flight
            in_flight += 1
            max_in_flight = max(max_in_flight, in_flight)
            await asyncio.sleep(0)
            in_flight -= 1
            chat_id = kwargs["chat_id"]
            return types.SimpleNamespace(chat_id=chat_id, message_id=chat_id + 100)

        bot.send_message.side_effect = send_message

        with patch.object(
            telegram_handler.runtime_settings_service,
            "get_approval_admin_ids",
            AsyncMock(return_value=(1001, 1002, 1003)),
        ):
            deliveries = await telegram_handler.send_subscription_notification(
                bot,
                {
                    "id": "sub_123",
                    "type": "MOVIE",
                    "name": "Test Movie",
                    "userName": "ember-user",
                    "tmdbId": 42,
                },
            )

        self.assertGreaterEqual(max_in_flight, 2)
        self.assertEqual([delivery["adminTelegramId"] for delivery in deliveries], [1001, 1002, 1003])
        self.assertEqual(bot.send_message.await_count, 3)

    async def test_send_auto_approved_subscription_notification_sends_read_only_messages(self) -> None:
        bot = _StubBot()
        bot.send_message.side_effect = [
            types.SimpleNamespace(chat_id=1001, message_id=21),
            types.SimpleNamespace(chat_id=1002, message_id=22),
        ]

        with patch.object(
            telegram_handler.runtime_settings_service,
            "get_approval_admin_ids",
            AsyncMock(return_value=(1001, 1002)),
        ):
            await telegram_handler.send_auto_approved_subscription_notification(
                bot,
                {
                    "id": "sub_auto_1",
                    "type": "MOVIE",
                    "name": "Inception",
                    "userName": "ember-user",
                    "tmdbId": 42,
                    "planGroupName": "VIP",
                    "autoApprovedOrdinal": 1,
                    "dailyLimit": 2,
                },
            )

        self.assertEqual(bot.send_message.await_count, 2)
        for call in bot.send_message.await_args_list:
            self.assertIsNone(call.kwargs.get("reply_markup"))

    async def test_sync_subscription_admin_messages_edits_all_delivery_refs(self) -> None:
        bot = _StubBot()
        payload = {
            "subscriptionId": "sub_123",
            "type": "TV",
            "name": "Test Show",
            "userName": "ember-user",
            "tmdbId": 42,
            "season": 1,
            "status": "REJECTED",
            "rejectReason": "资源重复",
            "notifications": [
                {
                    "id": "notif_1",
                    "chatId": 1001,
                    "messageId": 11,
                    "hasPhoto": False,
                },
                {
                    "id": "notif_2",
                    "chatId": 1002,
                    "messageId": 12,
                    "hasPhoto": True,
                },
            ],
        }

        results = await telegram_handler.sync_subscription_admin_messages(bot, payload)

        self.assertEqual(results, [{"id": "notif_1", "deliveryStatus": "sent"}, {"id": "notif_2", "deliveryStatus": "sent"}])
        bot.edit_message_text.assert_awaited_once()
        bot.edit_message_caption.assert_awaited_once()
        self.assertEqual(bot.edit_message_text.await_args.kwargs["reply_markup"], None)
        self.assertEqual(bot.edit_message_caption.await_args.kwargs["reply_markup"], None)

    async def test_sync_subscription_admin_messages_edits_refs_concurrently(self) -> None:
        bot = _StubBot()
        in_flight = 0
        max_in_flight = 0

        async def edit_message_text(**_kwargs):
            nonlocal in_flight, max_in_flight
            in_flight += 1
            max_in_flight = max(max_in_flight, in_flight)
            await asyncio.sleep(0)
            in_flight -= 1

        bot.edit_message_text.side_effect = edit_message_text
        payload = {
            "subscriptionId": "sub_123",
            "type": "MOVIE",
            "name": "Test Movie",
            "userName": "ember-user",
            "tmdbId": 42,
            "status": "APPROVED",
            "notifications": [
                {"id": "notif_1", "chatId": 1001, "messageId": 11, "hasPhoto": False},
                {"id": "notif_2", "chatId": 1002, "messageId": 12, "hasPhoto": False},
                {"id": "notif_3", "chatId": 1003, "messageId": 13, "hasPhoto": False},
            ],
        }

        results = await telegram_handler.sync_subscription_admin_messages(bot, payload)

        self.assertGreaterEqual(max_in_flight, 2)
        self.assertEqual(
            results,
            [
                {"id": "notif_1", "deliveryStatus": "sent"},
                {"id": "notif_2", "deliveryStatus": "sent"},
                {"id": "notif_3", "deliveryStatus": "sent"},
            ],
        )
        self.assertEqual(bot.edit_message_text.await_count, 3)

    async def test_sync_subscription_admin_messages_treats_not_modified_as_sent(self) -> None:
        bot = _StubBot()
        bot.edit_message_text.side_effect = Exception("BadRequest: message is not modified")
        payload = {
            "subscriptionId": "sub_123",
            "type": "MOVIE",
            "name": "Test Movie",
            "userName": "ember-user",
            "tmdbId": 42,
            "status": "APPROVED",
            "notifications": [
                {
                    "id": "notif_1",
                    "chatId": 1001,
                    "messageId": 11,
                    "hasPhoto": False,
                },
            ],
        }

        with patch.object(telegram_handler.logger, "exception") as exception_log:
            results = await telegram_handler.sync_subscription_admin_messages(bot, payload)

        self.assertEqual(results, [{"id": "notif_1", "deliveryStatus": "sent"}])
        exception_log.assert_not_called()

    async def test_operator_approval_rechecks_recipients_and_forwards_actor(self) -> None:
        message = _StubMessage(chat_id=2002, user_id=1001, message_id=77, text="待审批")
        query = _StubQuery(data="approve:sub_123", user_id=1001, message=message)
        update = _StubUpdate(callback_query=query)
        with (
            patch.object(telegram_handler.api_client, "approval_recipients", AsyncMock(side_effect=[(1001,), ()])),
            patch.object(telegram_handler.api_client, "report_action_denied", AsyncMock()) as denied,
            patch.object(telegram_handler.api_client, "approve_subscription", AsyncMock(return_value={"error": "本人不可审批"})) as approve,
        ):
            await telegram_handler.handle_callback(update, None)
            await telegram_handler.handle_callback(update, None)
        approve.assert_awaited_once_with("sub_123", 1001)
        denied.assert_awaited_once_with(1001, "subscription.approve", "sub_123")
        query.answer.assert_awaited_with("你没有权限操作", show_alert=True)

    async def test_approval_lookup_failure_does_not_cache_operators(self) -> None:
        settings = SimpleNamespace(admin_chat_id=1, approval_admin_ids=(2,))
        service = bot_admin.runtime_settings_service
        with (
            patch.object(telegram_handler.api_client, "approval_recipients", AsyncMock(side_effect=[(2, 3), None, ()])),
            patch.object(service, "get", AsyncMock(return_value=settings)),
        ):
            self.assertEqual(await service.get_approval_admin_ids(), (2, 3))
            self.assertEqual(await service.get_approval_admin_ids(), (2,))
            self.assertEqual(await service.get_approval_admin_ids(), ())

    async def test_reject_on_protected_subscription_never_prompts_for_reason(self) -> None:
        message = _StubMessage(chat_id=2002, user_id=1001, text="待审批")
        query = _StubQuery(data="reject:sub_123", user_id=1001, message=message)
        with (
            patch.object(telegram_handler.api_client, "approval_recipients", AsyncMock(return_value=(1001,))),
            patch.object(telegram_handler.api_client, "enqueue_pending_reject", AsyncMock(return_value=403)),
            patch.object(telegram_handler.api_client, "report_action_denied", AsyncMock()) as denied,
        ):
            await telegram_handler.handle_callback(_StubUpdate(callback_query=query), None)
        message.reply_text.assert_not_awaited()
        query.answer.assert_awaited_once_with("你无权拒绝该订阅", show_alert=True)
        denied.assert_not_awaited()

    async def test_handle_callback_reject_enqueues_api_record_and_prompts(self) -> None:
        message = _StubMessage(
            chat_id=2002,
            user_id=1001,
            message_id=77,
            text="原始审批消息",
            text_html="<b>原始审批消息</b>",
        )
        query = _StubQuery(data="reject:sub_123", user_id=1001, message=message)
        update = _StubUpdate(callback_query=query)

        with (
            patch.object(
                bot_admin.runtime_settings_service,
                "get_approval_admin_ids",
                AsyncMock(return_value=(1001,)),
            ),
            patch.object(
                telegram_handler.api_client,
                "enqueue_pending_reject",
                AsyncMock(return_value=200),
            ) as enqueue_mock,
        ):
            await telegram_handler.handle_callback(update, None)

        enqueue_mock.assert_awaited_once_with(
            2002,
            "1001",
            "sub_123",
            message_id=77,
            has_photo=False,
            original_text="<b>原始审批消息</b>",
        )
        message.reply_text.assert_awaited_once_with(
            "请输入最近一次点击“拒绝”的原因，5 分钟内有效。处理其他订阅请重新点击对应的拒绝按钮。"
        )
        query.answer.assert_awaited_once_with("请发送拒绝原因")

    async def test_handle_callback_reject_denies_non_configured_group_admin(self) -> None:
        message = _StubMessage(
            chat_id=2002,
            user_id=1001,
            message_id=77,
            text="原始审批消息",
        )
        query = _StubQuery(data="reject:sub_123", user_id=1001, message=message)
        update = _StubUpdate(callback_query=query)

        message.get_bot().get_chat_member.side_effect = [
            types.SimpleNamespace(status="administrator"),
            types.SimpleNamespace(status="administrator"),
        ]

        with (
            patch.object(telegram_handler.api_client, "report_action_denied", AsyncMock()),
            patch.object(
                bot_admin.runtime_settings_service,
                "get_approval_admin_ids",
                AsyncMock(return_value=(9999,)),
            ),
            patch.object(
                telegram_handler.api_client,
                "enqueue_pending_reject",
                AsyncMock(return_value=200),
            ) as enqueue_mock,
        ):
            await telegram_handler.handle_callback(update, types.SimpleNamespace(bot=message.get_bot()))

        query.answer.assert_awaited_once_with("你没有权限操作", show_alert=True)
        enqueue_mock.assert_not_awaited()

    async def test_menu_refresh_allows_group_admin(self) -> None:
        bot = _StubBot()
        bot.get_chat_member.side_effect = [
            types.SimpleNamespace(status="administrator"),
            types.SimpleNamespace(status="administrator"),
        ]

        with patch.object(
            bot_admin.runtime_settings_service,
            "get_chat_ids",
            AsyncMock(return_value=(9999, None)),
        ):
            allowed, reason = await menu_sync.is_menu_refresh_allowed(bot, 2002, 1001)

        self.assertTrue(allowed)
        self.assertIsNone(reason)

    async def _force_group_menu_sync(self, chat_id: int, set_error: Exception | None = None):
        bot = types.SimpleNamespace(
            delete_my_commands=AsyncMock(),
            set_my_commands=AsyncMock(side_effect=set_error),
        )

        class _AdminScope:
            def __init__(self, chat_id: int) -> None:
                self.chat_id = chat_id

        with (
            patch.object(menu_sync, "BotCommandScopeChatAdministrators", _AdminScope),
            patch.object(menu_sync, "_synced_chat_versions", {}) as synced,
            patch.object(
                menu_sync.runtime_settings_service,
                "get_chat_ids",
                AsyncMock(return_value=(9999, -100123456)),
            ),
        ):
            ok, _ = await menu_sync.force_group_menu_sync(bot, chat_id, "supergroup")
        return ok, bot, synced, _AdminScope

    async def test_group_menu_sync_keeps_admin_commands_for_target_group(self) -> None:
        ok, bot, _, admin_scope = await self._force_group_menu_sync(-100123456)

        self.assertTrue(ok)
        bot.set_my_commands.assert_awaited_once()
        commands = bot.set_my_commands.await_args.args[0]
        self.assertEqual([name for name, _ in commands], ["ban", "unban"])
        scope = bot.set_my_commands.await_args.kwargs["scope"]
        self.assertIsInstance(scope, admin_scope)
        self.assertEqual(scope.chat_id, -100123456)

    async def test_group_menu_sync_leaves_other_groups_without_commands(self) -> None:
        ok, bot, _, _ = await self._force_group_menu_sync(-100999)

        self.assertTrue(ok)
        bot.set_my_commands.assert_not_awaited()

    async def test_group_menu_sync_not_cached_when_admin_commands_fail(self) -> None:
        ok, _, synced, _ = await self._force_group_menu_sync(-100123456, RuntimeError("boom"))

        self.assertFalse(ok)
        self.assertNotIn(-100123456, synced)

    async def test_bot_admin_does_not_treat_approval_admin_as_bot_admin(self) -> None:
        bot = _StubBot()

        with (
            patch.object(
                bot_admin.runtime_settings_service,
                "get_chat_ids",
                AsyncMock(return_value=(9999, None)),
            ),
            patch.object(
                bot_admin.runtime_settings_service,
                "get_approval_admin_ids",
                AsyncMock(return_value=(1001,)),
            ) as approval_admins_mock,
        ):
            allowed, reason = await bot_admin.is_bot_admin(bot, chat_id=1001, user_id=1001)

        self.assertFalse(allowed)
        self.assertEqual(reason, "只有配置的管理员账号可以执行此操作")
        approval_admins_mock.assert_not_awaited()

    async def test_handle_pending_reject_reason_uses_api_payload_to_reject_and_edit_message(self) -> None:
        bot = _StubBot()
        message = _StubMessage(chat_id=2002, user_id=1001, text="  资源重复  ", bot=bot)
        update = _StubUpdate(message=message)
        popped_payload = {
            "id": "pending_123",
            "subscriptionId": "sub_123",
            "messageId": 77,
            "chatId": 2002,
            "hasPhoto": False,
            "originalText": "<b>原始审批消息</b>",
            "expiresAt": "2026-04-29T12:00:00Z",
        }

        with (
            patch.object(
                bot_admin.runtime_settings_service,
                "get_approval_admin_ids",
                AsyncMock(return_value=(1001,)),
            ),
            patch.object(
                telegram_handler.api_client,
                "peek_pending_reject",
                AsyncMock(return_value=popped_payload),
            ) as pop_mock,
            patch.object(
                telegram_handler.api_client,
                "complete_pending_reject",
                AsyncMock(return_value={"status": "REJECTED", "changed": True, "rejectReason": "资源重复"}),
            ) as reject_mock,
        ):
            await telegram_handler.handle_pending_reject_reason(update, None)

        pop_mock.assert_awaited_once_with(2002, "1001")
        reject_mock.assert_awaited_once_with("pending_123", 2002, "1001", "资源重复")
        message.reply_text.assert_awaited_once_with("已提交拒绝原因并完成拒绝。")
        bot.edit_message_text.assert_awaited_once_with(
            chat_id=2002,
            message_id=77,
            text=format_result_message("<b>原始审批消息</b>", "reject", "资源重复"),
            parse_mode="HTML",
        )
        bot.edit_message_caption.assert_not_called()

    async def test_handle_pending_reject_reason_ignores_text_without_api_record(self) -> None:
        message = _StubMessage(chat_id=2002, user_id=1001, text="普通聊天")
        update = _StubUpdate(message=message)

        with (
            patch.object(
                bot_admin.runtime_settings_service,
                "get_approval_admin_ids",
                AsyncMock(return_value=(1001,)),
            ),
            patch.object(
                telegram_handler.api_client,
                "peek_pending_reject",
                AsyncMock(return_value=None),
            ) as pop_mock,
            patch.object(
                telegram_handler.api_client,
                "complete_pending_reject",
                AsyncMock(),
            ) as reject_mock,
        ):
            await telegram_handler.handle_pending_reject_reason(update, None)

        pop_mock.assert_awaited_once_with(2002, "1001")
        reject_mock.assert_not_awaited()

    async def test_pending_reject_failure_can_retry_with_same_context(self) -> None:
        message = _StubMessage(chat_id=2002, user_id=1001, text="原因")
        update = _StubUpdate(message=message)
        record = {"id": "pending_1", "subscriptionId": "sub_1"}
        with (
            patch.object(bot_admin.runtime_settings_service, "get_approval_admin_ids", AsyncMock(return_value=(1001,))),
            patch.object(telegram_handler.api_client, "peek_pending_reject", AsyncMock(return_value=record)) as peek,
            patch.object(telegram_handler.api_client, "complete_pending_reject", AsyncMock(side_effect=[
                None, {"status": "REJECTED", "changed": False, "rejectReason": "原因"},
            ])) as complete,
            patch.object(telegram_handler.api_client, "pop_pending_reject", AsyncMock()) as destructive_pop,
        ):
            await telegram_handler.handle_pending_reject_reason(update, None)
            await telegram_handler.handle_pending_reject_reason(update, None)
        self.assertEqual(peek.await_count, 2)
        self.assertEqual(complete.await_count, 2)
        self.assertEqual(complete.await_args_list[0], complete.await_args_list[1])
        destructive_pop.assert_not_awaited()
        self.assertEqual(message.reply_text.await_args_list[0].args, ("提交拒绝原因失败，请重试。",))
        self.assertEqual(message.reply_text.await_args_list[1].args, ("该订阅已被拒绝，已保留原审批结果。",))

    async def test_pending_reject_replay_uses_saved_reason_for_caption(self) -> None:
        bot = _StubBot()
        message = _StubMessage(chat_id=2002, user_id=1001, text="新的原因", bot=bot)
        record = {"id": "pending_1", "subscriptionId": "sub_1", "messageId": 77,
                  "chatId": 2002, "hasPhoto": True, "originalText": "原消息"}
        with (
            patch.object(bot_admin.runtime_settings_service, "get_approval_admin_ids", AsyncMock(return_value=(1001,))),
            patch.object(telegram_handler.api_client, "peek_pending_reject", AsyncMock(return_value=record)),
            patch.object(telegram_handler.api_client, "complete_pending_reject", AsyncMock(return_value={
                "status": "REJECTED", "changed": False, "rejectReason": "原审批原因",
            })),
        ):
            await telegram_handler.handle_pending_reject_reason(_StubUpdate(message=message), None)
        bot.edit_message_caption.assert_awaited_once_with(
            chat_id=2002, message_id=77,
            caption=format_result_message("原消息", "reject", "原审批原因"), parse_mode="HTML",
        )

    async def test_pending_reject_approved_result_does_not_edit_as_rejected(self) -> None:
        bot = _StubBot()
        message = _StubMessage(chat_id=2002, user_id=1001, text="原因", bot=bot)
        with (
            patch.object(bot_admin.runtime_settings_service, "get_approval_admin_ids", AsyncMock(return_value=(1001,))),
            patch.object(telegram_handler.api_client, "peek_pending_reject", AsyncMock(return_value={
                "id": "pending_1", "subscriptionId": "sub_1", "messageId": 77,
            })),
            patch.object(telegram_handler.api_client, "complete_pending_reject", AsyncMock(return_value={
                "status": "APPROVED", "changed": False,
            })),
        ):
            await telegram_handler.handle_pending_reject_reason(_StubUpdate(message=message), None)
        message.reply_text.assert_awaited_once_with("该订阅已通过审核，未执行拒绝。")
        bot.edit_message_text.assert_not_awaited()
        bot.edit_message_caption.assert_not_awaited()

    async def test_pending_reject_read_failure_is_visible_and_does_not_submit(self) -> None:
        message = _StubMessage(chat_id=2002, user_id=1001, text="原因")
        message.reply_to_message = types.SimpleNamespace(
            from_user=types.SimpleNamespace(id=message.get_bot().id),
            text="请输入最近一次点击“拒绝”的原因，5 分钟内有效。处理其他订阅请重新点击对应的拒绝按钮。",
        )
        with (
            patch.object(bot_admin.runtime_settings_service, "get_approval_admin_ids", AsyncMock(return_value=(1001,))),
            patch.object(telegram_handler.api_client, "peek_pending_reject", AsyncMock(return_value={"error": "unavailable"})),
            patch.object(telegram_handler.api_client, "complete_pending_reject", AsyncMock()) as complete,
        ):
            await telegram_handler.handle_pending_reject_reason(_StubUpdate(message=message), None)
        complete.assert_not_awaited()
        message.reply_text.assert_awaited_once_with("读取审批上下文失败，请重试。")

    async def test_pending_reject_read_failure_does_not_reply_to_ordinary_chat(self) -> None:
        message = _StubMessage(chat_id=2002, user_id=1001, text="普通聊天")
        with (
            patch.object(bot_admin.runtime_settings_service, "get_approval_admin_ids", AsyncMock(return_value=(1001,))),
            patch.object(telegram_handler.api_client, "peek_pending_reject", AsyncMock(return_value={"error": "unavailable"})),
        ):
            await telegram_handler.handle_pending_reject_reason(_StubUpdate(message=message), None)
        message.reply_text.assert_not_awaited()

    async def test_search_photo_failure_rebuilds_text_with_text_budget(self) -> None:
        from app.formatters.message_formatter import _html_text_length

        message = _StubMessage(chat_id=2001, user_id=1001)
        message.reply_photo = AsyncMock(side_effect=RuntimeError("fake photo failure"))
        message.reply_text.return_value = types.SimpleNamespace(chat_id=2001, message_id=3001)
        results = [{"id": i + 1, "title": "标题<&" * 100, "originalTitle": "original" * 80,
                    "mediaType": "movie", "posterPath": "/fake.jpg"} for i in range(8)]
        with patch.object(telegram_handler.api_client, "search_tmdb", AsyncMock(return_value={"data": results})):
            await telegram_handler._do_search(message, 1001, "搜索" * 100, "multi")
        caption = message.reply_photo.await_args.kwargs["caption"]
        text = message.reply_text.await_args.kwargs["text"]
        self.assertLessEqual(_html_text_length(caption), 1024)
        self.assertLessEqual(_html_text_length(text), 4096)
        self.assertGreater(_html_text_length(text), _html_text_length(caption))
        self.assertIn("<b>8.</b>", caption)
        self.assertIn("<b>8.</b>", text)

    async def test_search_edit_bounds_final_caption_after_prefix_is_added(self) -> None:
        from app.formatters.message_formatter import _html_text_length

        bot = _StubBot()
        bot.edit_message_media = AsyncMock()
        await telegram_handler._edit_search_message(
            bot=bot, chat_id=2001, message_id=3001, prefer_media=True,
            poster_url="https://example.test/fake.jpg", caption="暂无海报\n<b>" + "字" * 1024 + "</b>",
            reply_markup=None,
        )
        media = bot.edit_message_media.await_args.kwargs["media"]
        self.assertLessEqual(_html_text_length(media.caption), 1024)
        self.assertTrue(media.caption.endswith("</b>"))

    async def test_handle_libraries_renders_private_settings(self) -> None:
        message = _StubMessage(chat_id=1001, user_id=1001, text="/libraries")
        sent_message = types.SimpleNamespace(chat_id=1001, message_id=99)
        message.reply_text.return_value = sent_message
        update = _StubUpdate(message=message)
        context = types.SimpleNamespace(bot=message.get_bot())
        payload = {
            "data": {
                "planGroupName": "默认组",
                "customized": True,
                "enabledCount": 1,
                "templateCount": 2,
                "policySyncStatus": "pending",
                "libraries": [
                    {"id": "lib-a", "name": "电影", "enabled": True},
                    {"id": "lib-b", "name": "剧集", "enabled": False},
                ],
            }
        }

        delete_later_awaitable = _AwaitableStub()
        with (
            patch.object(
                telegram_handler.api_client,
                "get_media_library_settings",
                AsyncMock(return_value=payload),
            ) as settings_mock,
            patch.object(telegram_handler, "_delete_later", new=Mock(return_value=delete_later_awaitable)) as delete_later_mock,
            patch.object(telegram_handler.asyncio, "create_task") as create_task_mock,
        ):
            await telegram_handler.handle_libraries(update, context)

        settings_mock.assert_awaited_once_with(1001)
        message.reply_text.assert_awaited_once()
        delete_later_mock.assert_called_once_with(
            context.bot,
            sent_message.chat_id,
            sent_message.message_id,
            telegram_handler.LIBRARY_PANEL_DELETE_DELAY_SECONDS,
        )
        create_task_mock.assert_called_once_with(delete_later_awaitable)
        text = message.reply_text.await_args.args[0]
        kwargs = message.reply_text.await_args.kwargs
        self.assertIn("媒体库显示设置", text)
        self.assertIn("自定义偏好", text)
        self.assertIn("等待同步到 Emby", text)
        keyboard = kwargs["reply_markup"]
        self.assertEqual(len(keyboard.inline_keyboard), 3)
        self.assertEqual(keyboard.inline_keyboard[-1][0].callback_data, telegram_handler.LIBRARY_RESET_CALLBACK)

    async def test_handle_libraries_rejects_group_chat(self) -> None:
        message = _StubMessage(chat_id=-1001, user_id=1001, text="/libraries", chat_type="group")
        update = _StubUpdate(message=message)

        with patch.object(
            telegram_handler.api_client,
            "get_media_library_settings",
            AsyncMock(),
        ) as settings_mock:
            await telegram_handler.handle_libraries(update, None)

        message.reply_text.assert_awaited_once_with("⚠️ 请在私聊中使用此命令")
        settings_mock.assert_not_awaited()

    def test_library_settings_count_available_and_mark_personal_grants(self) -> None:
        """套餐与个人兑换库共用分母，长库名不吞来源或自定义标志。"""
        personal = {"id": "reward", "name": "<影视>" + "资源" * 50, "enabled": True, "inGroupTemplate": False}
        settings = {
            "templateCount": 1, "enabledCount": 2, "customized": True,
            "libraries": [{"id": "movie", "name": "电影", "enabled": True, "inGroupTemplate": True}, personal],
        }
        text, keyboard = telegram_handler._format_library_settings(settings)
        self.assertIn("已启用：<b>2</b> / 2", text)
        self.assertNotIn("个人兑换", keyboard.inline_keyboard[0][0].text)
        button = keyboard.inline_keyboard[1][0]
        self.assertIn("个人兑换", button.text)
        self.assertTrue(button.text.endswith(" *"))
        self.assertLessEqual(len(button.text), 64)
        self.assertEqual(telegram_handler._decode_library_token(
            button.callback_data.removeprefix(telegram_handler.LIBRARY_CALLBACK_PREFIX)), "reward")
        settings.update(templateCount=0, enabledCount=1, customized=False, libraries=[personal])
        text, keyboard = telegram_handler._format_library_settings(settings)
        self.assertIn("已启用：<b>1</b> / 1", text)
        self.assertNotIn("分组默认", text + keyboard.inline_keyboard[-1][0].text)
        confirm, _ = telegram_handler._format_library_disable_confirmation(settings, "reward")
        self.assertIn("个人兑换", confirm)
        self.assertIn("&lt;影视&gt;", confirm)

    def test_library_settings_legacy_payload_uses_group_label(self) -> None:
        """仅明确标记为非模板时显示兑换来源，旧字段保持原文案。"""
        text, keyboard = telegram_handler._format_library_settings({
            "enabledCount": 1, "libraries": [{"id": "movie", "name": "电影", "enabled": True}],
        })
        self.assertIn("跟随分组默认", text)
        self.assertIn("已启用：<b>1</b> / 1", text)
        self.assertEqual(keyboard.inline_keyboard[0][0].text, "✅ 电影")
        self.assertEqual(keyboard.inline_keyboard[-1][0].text, "↩️ 恢复分组默认")

    async def test_library_callback_uses_short_token_for_long_library_id(self) -> None:
        long_library_id = "library/" + ("x" * 120)
        settings = {
            "planGroupName": "默认组",
            "customized": False,
            "enabledCount": 1,
            "templateCount": 1,
            "policySyncStatus": "synced",
            "libraries": [{"id": long_library_id, "name": "超长媒体库", "enabled": True}],
        }

        _text, keyboard = telegram_handler._format_library_settings(settings)
        callback_data = keyboard.inline_keyboard[0][0].callback_data

        self.assertLessEqual(len(callback_data.encode("utf-8")), 64)
        token = callback_data[len(telegram_handler.LIBRARY_CALLBACK_PREFIX):]
        self.assertEqual(telegram_handler._decode_library_token(token), long_library_id)

    async def test_handle_libraries_callback_refreshes_message_after_toggle(self) -> None:
        message = _StubMessage(chat_id=1001, user_id=1001, message_id=88, text="旧消息")
        token = telegram_handler._encode_library_token("lib-a")
        query = _StubQuery(
            data=f"{telegram_handler.LIBRARY_CALLBACK_PREFIX}{token}",
            user_id=1001,
            message=message,
        )
        update = _StubUpdate(callback_query=query)
        payload = {
            "data": {
                "planGroupName": "默认组",
                "customized": True,
                "enabledCount": 0,
                "templateCount": 1,
                "policySyncStatus": "failed",
                "libraries": [{"id": "lib-a", "name": "电影", "enabled": False}],
            }
        }
        current_payload = {
            "data": {
                "planGroupName": "默认组",
                "customized": True,
                "enabledCount": 2,
                "templateCount": 2,
                "policySyncStatus": "synced",
                "libraries": [
                    {"id": "lib-a", "name": "电影", "enabled": True},
                    {"id": "lib-b", "name": "剧集", "enabled": True},
                ],
            }
        }

        with (
            patch.object(
                telegram_handler.api_client,
                "get_media_library_settings",
                AsyncMock(return_value=current_payload),
            ) as settings_mock,
            patch.object(
                telegram_handler.api_client,
                "toggle_media_library",
                AsyncMock(return_value=payload),
            ) as toggle_mock,
        ):
            await telegram_handler.handle_libraries_callback(update, None)

        settings_mock.assert_awaited_once_with(1001)
        toggle_mock.assert_awaited_once_with(1001, "lib-a")
        query.edit_message_text.assert_awaited_once()
        self.assertIn("Emby 同步失败", query.edit_message_text.await_args.kwargs["text"])
        query.answer.assert_awaited_once_with("已更新")

    async def test_handle_libraries_callback_prompts_before_disabling_last_library(self) -> None:
        message = _StubMessage(chat_id=1001, user_id=1001, message_id=88, text="旧消息")
        token = telegram_handler._encode_library_token("lib-a")
        query = _StubQuery(
            data=f"{telegram_handler.LIBRARY_CALLBACK_PREFIX}{token}",
            user_id=1001,
            message=message,
        )
        update = _StubUpdate(callback_query=query)
        current_payload = {
            "data": {
                "planGroupName": "默认组",
                "customized": True,
                "enabledCount": 1,
                "templateCount": 2,
                "policySyncStatus": "synced",
                "libraries": [
                    {"id": "lib-a", "name": "电影", "enabled": True},
                    {"id": "lib-b", "name": "剧集", "enabled": False},
                ],
            }
        }

        with (
            patch.object(
                telegram_handler.api_client,
                "get_media_library_settings",
                AsyncMock(return_value=current_payload),
            ) as settings_mock,
            patch.object(
                telegram_handler.api_client,
                "toggle_media_library",
                AsyncMock(),
            ) as toggle_mock,
        ):
            await telegram_handler.handle_libraries_callback(update, None)

        settings_mock.assert_awaited_once_with(1001)
        toggle_mock.assert_not_awaited()
        query.edit_message_text.assert_awaited_once()
        self.assertIn("确认是否继续", query.edit_message_text.await_args.kwargs["text"])
        keyboard = query.edit_message_text.await_args.kwargs["reply_markup"]
        confirm_callback = keyboard.inline_keyboard[0][0].callback_data
        self.assertLessEqual(len(confirm_callback.encode("utf-8")), 64)
        self.assertTrue(confirm_callback.startswith(telegram_handler.LIBRARY_DISABLE_CONFIRM_PREFIX))
        self.assertEqual(keyboard.inline_keyboard[1][0].callback_data, telegram_handler.LIBRARY_DISABLE_CANCEL_CALLBACK)
        query.answer.assert_awaited_once_with("请确认是否关闭全部媒体库", show_alert=True)

    async def test_handle_libraries_confirm_disable_callback_toggles_library(self) -> None:
        message = _StubMessage(chat_id=1001, user_id=1001, message_id=88, text="确认消息")
        token = telegram_handler._encode_library_token("lib-a", telegram_handler.LIBRARY_DISABLE_CONFIRM_PREFIX)
        query = _StubQuery(
            data=f"{telegram_handler.LIBRARY_DISABLE_CONFIRM_PREFIX}{token}",
            user_id=1001,
            message=message,
        )
        update = _StubUpdate(callback_query=query)
        payload = {
            "data": {
                "planGroupName": "默认组",
                "customized": True,
                "enabledCount": 0,
                "templateCount": 1,
                "policySyncStatus": "pending",
                "libraries": [{"id": "lib-a", "name": "电影", "enabled": False}],
            }
        }

        with patch.object(
            telegram_handler.api_client,
            "toggle_media_library",
            AsyncMock(return_value=payload),
        ) as toggle_mock:
            await telegram_handler.handle_libraries_callback(update, None)

        toggle_mock.assert_awaited_once_with(1001, "lib-a")
        query.edit_message_text.assert_awaited_once()
        self.assertIn("已启用：<b>0</b> / 1", query.edit_message_text.await_args.kwargs["text"])
        query.answer.assert_awaited_once_with("已更新")

    async def test_handle_libraries_callback_preserves_keyboard_on_api_error(self) -> None:
        old_keyboard = object()
        message = _StubMessage(
            chat_id=1001,
            user_id=1001,
            message_id=88,
            text="旧消息",
            text_html="<b>旧消息</b>",
            reply_markup=old_keyboard,
        )
        token = telegram_handler._encode_library_token("lib-a")
        query = _StubQuery(
            data=f"{telegram_handler.LIBRARY_CALLBACK_PREFIX}{token}",
            user_id=1001,
            message=message,
        )
        update = _StubUpdate(callback_query=query)

        current_payload = {
            "data": {
                "planGroupName": "默认组",
                "customized": True,
                "enabledCount": 2,
                "templateCount": 2,
                "policySyncStatus": "synced",
                "libraries": [
                    {"id": "lib-a", "name": "电影", "enabled": True},
                    {"id": "lib-b", "name": "剧集", "enabled": True},
                ],
            }
        }

        with (
            patch.object(
                telegram_handler.api_client,
                "get_media_library_settings",
                AsyncMock(return_value=current_payload),
            ),
            patch.object(
                telegram_handler.api_client,
                "toggle_media_library",
                AsyncMock(return_value={"error": "同步任务处理中", "status": 409}),
            ),
        ):
            await telegram_handler.handle_libraries_callback(update, None)

        query.edit_message_text.assert_awaited_once()
        self.assertIn("同步任务处理中", query.edit_message_text.await_args.kwargs["text"])
        self.assertIs(query.edit_message_text.await_args.kwargs["reply_markup"], old_keyboard)
        query.answer.assert_awaited_once_with("操作失败：同步任务处理中", show_alert=True)
        message.reply_text.assert_not_called()

    def _order_payload(self, *ids: str) -> dict:
        names = {"a" * 32: "电影", "b" * 32: "剧集", "c" * 32: "动漫"}
        return {"data": {"libraries": [{"id": item, "name": names[item], "type": "movies"} for item in ids]}}

    def _order_query(self, data: str) -> _StubQuery:
        message = _StubMessage(chat_id=1001, user_id=1001, message_id=88, text="旧面板", text_html="<b>旧面板</b>")
        return _StubQuery(data=data, user_id=1001, message=message)

    async def test_library_settings_panel_has_order_button(self) -> None:
        _text, keyboard = telegram_handler._format_library_settings({"libraries": []})

        callbacks = [button.callback_data for button in keyboard.inline_keyboard[-1]]
        self.assertEqual(callbacks, [telegram_handler.LIBRARY_RESET_CALLBACK, telegram_handler.LIBRARY_ORDER_OPEN_CALLBACK])

    async def test_format_library_order_disables_boundary_moves(self) -> None:
        ids = ["a" * 32, "b" * 32, "c" * 32]
        items = telegram_handler._library_order_items(self._order_payload(*ids))

        text, keyboard = telegram_handler._format_library_order(items)

        self.assertIn("1. 电影", text)
        self.assertIn("3. 动漫", text)
        rows = keyboard.inline_keyboard
        self.assertEqual(len(rows), 4)
        noop = telegram_handler.LIBRARY_ORDER_NOOP_CALLBACK
        self.assertEqual(rows[0][0].callback_data, noop)
        self.assertTrue(rows[0][2].callback_data.startswith(f"{telegram_handler.LIBRARY_ORDER_MOVE_PREFIX}d:0:"))
        self.assertTrue(rows[1][0].callback_data.startswith(f"{telegram_handler.LIBRARY_ORDER_MOVE_PREFIX}u:1:"))
        self.assertEqual(rows[2][2].callback_data, noop)
        self.assertEqual(rows[-1][0].callback_data, telegram_handler.LIBRARY_ORDER_BACK_CALLBACK)
        for row in rows:
            for button in row:
                self.assertLessEqual(len(button.callback_data.encode("utf-8")), 64)
                self.assertNotIn("a" * 32, button.callback_data)

    async def test_library_order_open_renders_current_order(self) -> None:
        query = self._order_query(telegram_handler.LIBRARY_ORDER_OPEN_CALLBACK)
        payload = self._order_payload("b" * 32, "a" * 32)

        with patch.object(telegram_handler.api_client, "get_media_library_order", AsyncMock(return_value=payload)) as order_mock:
            await telegram_handler.handle_libraries_callback(_StubUpdate(callback_query=query), None)

        order_mock.assert_awaited_once_with(1001)
        text = query.edit_message_text.await_args.kwargs["text"]
        self.assertLess(text.index("剧集"), text.index("电影"))
        query.answer.assert_awaited_once_with()

    async def test_library_order_move_puts_swapped_full_list(self) -> None:
        ids = ["a" * 32, "b" * 32, "c" * 32]
        fingerprint = telegram_handler._library_order_fingerprint(ids)
        query = self._order_query(f"{telegram_handler.LIBRARY_ORDER_MOVE_PREFIX}d:0:{fingerprint}")
        moved = ["b" * 32, "a" * 32, "c" * 32]

        with (
            patch.object(telegram_handler.api_client, "get_media_library_order", AsyncMock(return_value=self._order_payload(*ids))),
            patch.object(
                telegram_handler.api_client,
                "update_media_library_order",
                AsyncMock(return_value=self._order_payload(*moved)),
            ) as update_mock,
        ):
            await telegram_handler.handle_libraries_callback(_StubUpdate(callback_query=query), None)

        update_mock.assert_awaited_once_with(1001, moved)
        text = query.edit_message_text.await_args.kwargs["text"]
        self.assertIn("1. 剧集", text)
        self.assertIn("2. 电影", text)
        query.answer.assert_awaited_once_with("已调整")

    async def test_library_order_move_up_last_item(self) -> None:
        ids = ["a" * 32, "b" * 32, "c" * 32]
        fingerprint = telegram_handler._library_order_fingerprint(ids)
        query = self._order_query(f"{telegram_handler.LIBRARY_ORDER_MOVE_PREFIX}u:2:{fingerprint}")

        with (
            patch.object(telegram_handler.api_client, "get_media_library_order", AsyncMock(return_value=self._order_payload(*ids))),
            patch.object(
                telegram_handler.api_client,
                "update_media_library_order",
                AsyncMock(return_value=self._order_payload("a" * 32, "c" * 32, "b" * 32)),
            ) as update_mock,
        ):
            await telegram_handler.handle_libraries_callback(_StubUpdate(callback_query=query), None)

        update_mock.assert_awaited_once_with(1001, ["a" * 32, "c" * 32, "b" * 32])

    async def test_library_order_stale_panel_refreshes_without_write(self) -> None:
        stale = telegram_handler._library_order_fingerprint(["a" * 32, "b" * 32])
        query = self._order_query(f"{telegram_handler.LIBRARY_ORDER_MOVE_PREFIX}d:0:{stale}")

        with (
            patch.object(
                telegram_handler.api_client,
                "get_media_library_order",
                AsyncMock(return_value=self._order_payload("b" * 32, "a" * 32)),
            ),
            patch.object(telegram_handler.api_client, "update_media_library_order", AsyncMock()) as update_mock,
        ):
            await telegram_handler.handle_libraries_callback(_StubUpdate(callback_query=query), None)

        update_mock.assert_not_awaited()
        query.edit_message_text.assert_awaited_once()
        query.answer.assert_awaited_once_with("媒体库顺序已变化，已刷新", show_alert=True)

    async def test_library_order_boundary_move_does_not_write(self) -> None:
        ids = ["a" * 32, "b" * 32]
        fingerprint = telegram_handler._library_order_fingerprint(ids)
        query = self._order_query(f"{telegram_handler.LIBRARY_ORDER_MOVE_PREFIX}u:0:{fingerprint}")

        with (
            patch.object(telegram_handler.api_client, "get_media_library_order", AsyncMock(return_value=self._order_payload(*ids))),
            patch.object(telegram_handler.api_client, "update_media_library_order", AsyncMock()) as update_mock,
        ):
            await telegram_handler.handle_libraries_callback(_StubUpdate(callback_query=query), None)

        update_mock.assert_not_awaited()
        query.answer.assert_awaited_once()

    async def test_library_order_write_errors_answer_with_feedback(self) -> None:
        ids = ["a" * 32, "b" * 32]
        fingerprint = telegram_handler._library_order_fingerprint(ids)
        cases = [
            ({"error": "媒体库集合不一致", "status": 400}, telegram_handler.LIBRARY_ORDER_CHANGED_TEXT),
            ({"error": "upstream", "status": 503}, telegram_handler.LIBRARY_ORDER_UNAVAILABLE_TEXT),
            (None, telegram_handler.LIBRARY_ORDER_UNAVAILABLE_TEXT),
            ({"error": "未绑定 Emby 账号", "status": 404}, "未绑定 Emby 账号"),
        ]
        for result, expected in cases:
            query = self._order_query(f"{telegram_handler.LIBRARY_ORDER_MOVE_PREFIX}d:0:{fingerprint}")
            with (
                self.subTest(expected=expected),
                patch.object(telegram_handler.api_client, "get_media_library_order", AsyncMock(return_value=self._order_payload(*ids))),
                patch.object(telegram_handler.api_client, "update_media_library_order", AsyncMock(return_value=result)),
            ):
                await telegram_handler.handle_libraries_callback(_StubUpdate(callback_query=query), None)

                self.assertIn(expected, query.edit_message_text.await_args.kwargs["text"])
                query.answer.assert_awaited_once_with(f"操作失败：{expected}", show_alert=True)

    async def test_library_order_read_error_answers_even_if_edit_fails(self) -> None:
        query = self._order_query(telegram_handler.LIBRARY_ORDER_OPEN_CALLBACK)
        query.edit_message_text.side_effect = RuntimeError("edit failed")

        with patch.object(
            telegram_handler.api_client,
            "get_media_library_order",
            AsyncMock(return_value={"error": "未绑定 Emby 账号", "status": 404}),
        ):
            await telegram_handler.handle_libraries_callback(_StubUpdate(callback_query=query), None)

        query.answer.assert_awaited_once_with("操作失败：未绑定 Emby 账号", show_alert=True)

    async def test_library_order_back_returns_to_settings_panel(self) -> None:
        query = self._order_query(telegram_handler.LIBRARY_ORDER_BACK_CALLBACK)
        settings = {"data": {"enabledCount": 1, "templateCount": 1, "libraries": [{"id": "lib-a", "name": "电影", "enabled": True}]}}

        with patch.object(
            telegram_handler.api_client,
            "get_media_library_settings",
            AsyncMock(return_value=settings),
        ) as settings_mock:
            await telegram_handler.handle_libraries_callback(_StubUpdate(callback_query=query), None)

        settings_mock.assert_awaited_once_with(1001)
        self.assertIn("媒体库显示设置", query.edit_message_text.await_args.kwargs["text"])
        query.answer.assert_awaited_once_with()

    async def test_library_order_noop_and_invalid_callbacks_only_answer(self) -> None:
        for data, expected_args, expected_kwargs in [
            (telegram_handler.LIBRARY_ORDER_NOOP_CALLBACK, (), {}),
            (f"{telegram_handler.LIBRARY_ORDER_MOVE_PREFIX}x:abc", ("操作无效",), {"show_alert": True}),
        ]:
            query = self._order_query(data)
            with (
                self.subTest(data=data),
                patch.object(telegram_handler.api_client, "get_media_library_order", AsyncMock()) as order_mock,
            ):
                await telegram_handler.handle_libraries_callback(_StubUpdate(callback_query=query), None)

            order_mock.assert_not_awaited()
            query.answer.assert_awaited_once_with(*expected_args, **expected_kwargs)

    async def test_library_order_callback_rejects_group_chat(self) -> None:
        message = _StubMessage(chat_id=-1001, user_id=1001, chat_type="group")
        query = _StubQuery(data=telegram_handler.LIBRARY_ORDER_OPEN_CALLBACK, user_id=1001, message=message)

        with patch.object(telegram_handler.api_client, "get_media_library_order", AsyncMock()) as order_mock:
            await telegram_handler.handle_libraries_callback(_StubUpdate(callback_query=query), None)

        order_mock.assert_not_awaited()
        query.answer.assert_awaited_once_with("请在私聊中使用此功能", show_alert=True)

    async def test_handle_start_without_args_sends_main_menu(self) -> None:
        message = _StubMessage(chat_id=1001, user_id=1001, chat_type="private")
        update = _StubUpdate(message=message)
        context = SimpleNamespace(args=[], bot=SimpleNamespace())

        with patch.object(telegram_handler, "_resolve_mini_app_url", AsyncMock(return_value="")):
            await telegram_handler.handle_start(update, context)

        message.reply_text.assert_awaited_once()
        text = message.reply_text.await_args.args[0]
        self.assertIn("欢迎使用 Ember Bot", text)
        markup = message.reply_text.await_args.kwargs["reply_markup"]
        callback_datas = [btn.callback_data for row in markup.inline_keyboard for btn in row]
        self.assertEqual(
            callback_datas,
            [
                "menu:info",
                "menu:server",
                "menu:mysubs",
                "menu:latest",
                "menu:stats",
                "menu:rank",
                "menu:libraries",
                "menu:buy",
                "submit:new",
                "submit:list:1",
                "submit:points:1",
                "menu:count",
                "menu:help",
            ],
        )

    async def test_handle_start_deep_link_binds_account_and_shows_menu(self) -> None:
        message = _StubMessage(chat_id=1001, user_id=1001, chat_type="private")
        update = _StubUpdate(message=message)
        context = SimpleNamespace(args=["bind_654321"], bot=SimpleNamespace())

        with patch.object(
            telegram_handler.api_client,
            "verify_telegram_bind",
            AsyncMock(return_value={"username": "alice"}),
        ) as bind_mock:
            await telegram_handler.handle_start(update, context)

        bind_mock.assert_awaited_once_with(1001, "654321")
        message.reply_text.assert_awaited_once()
        self.assertIn("alice", message.reply_text.await_args.args[0])
        self.assertIsNotNone(message.reply_text.await_args.kwargs.get("reply_markup"))

    async def test_handle_start_deep_link_rejects_invalid_code_without_api_call(self) -> None:
        message = _StubMessage(chat_id=1001, user_id=1001, chat_type="private")
        update = _StubUpdate(message=message)
        context = SimpleNamespace(args=["bind_abc"], bot=SimpleNamespace())

        with patch.object(
            telegram_handler.api_client,
            "verify_telegram_bind",
            AsyncMock(),
        ) as bind_mock:
            await telegram_handler.handle_start(update, context)

        bind_mock.assert_not_called()
        message.reply_text.assert_awaited_once()
        self.assertIn("验证码格式无效", message.reply_text.await_args.args[0])

    async def test_handle_start_deep_link_blocked_in_group_chat(self) -> None:
        message = _StubMessage(chat_id=-1001, user_id=1001, chat_type="supergroup")
        update = _StubUpdate(message=message)
        context = SimpleNamespace(args=["bind_654321"], bot=SimpleNamespace())

        with patch.object(
            telegram_handler.api_client,
            "verify_telegram_bind",
            AsyncMock(),
        ) as bind_mock:
            await telegram_handler.handle_start(update, context)

        bind_mock.assert_not_called()
        message.reply_text.assert_awaited_once()
        self.assertIn("私聊", message.reply_text.await_args.args[0])

    async def test_handle_help_hides_admin_commands_for_regular_user_and_shows_for_admin(self) -> None:
        user_msg = _StubMessage(chat_id=1001, user_id=1001, chat_type="private")
        with (
            patch.object(telegram_handler, "is_bot_admin", AsyncMock(return_value=(False, "not admin"))),
            patch.object(telegram_handler.api_client, "operator_permissions", AsyncMock(side_effect=[set(), {"user.read", "telegram.ban.manage"}])),
        ):
            await telegram_handler.handle_help(_StubUpdate(message=user_msg), SimpleNamespace(bot=SimpleNamespace()))
            self.assertNotIn("/user ", user_msg.reply_text.await_args.args[0])
            await telegram_handler.handle_help(_StubUpdate(message=user_msg), SimpleNamespace(bot=SimpleNamespace()))
        self.assertIn("/user ", user_msg.reply_text.await_args.args[0])
        self.assertIn("/unban", user_msg.reply_text.await_args.args[0])
        self.assertNotIn("/gencode", user_msg.reply_text.await_args.args[0])
        self.assertNotIn("/refresh_menu", user_msg.reply_text.await_args.args[0])

        admin_msg = _StubMessage(chat_id=1002, user_id=1002, chat_type="private")
        with patch.object(
            telegram_handler,
            "is_bot_admin",
            AsyncMock(return_value=(True, None)),
        ):
            await telegram_handler.handle_help(_StubUpdate(message=admin_msg), SimpleNamespace(bot=SimpleNamespace()))
        self.assertIn("/refresh_menu", admin_msg.reply_text.await_args.args[0])

    async def test_handle_menu_callback_count_and_fallback_reply_on_edit_error(self) -> None:
        message = _StubMessage(chat_id=1001, user_id=1001, chat_type="private")
        query = _StubQuery(data="menu:count", user_id=1001, message=message)
        query.edit_message_text = AsyncMock(side_effect=RuntimeError("message can't be edited"))
        update = _StubUpdate(callback_query=query)

        with patch.object(
            telegram_handler.api_client,
            "get_media_stats",
            AsyncMock(return_value={"success": True, "data": {"movieCount": 12, "seriesCount": 3, "episodeCount": 45}}),
        ):
            await telegram_handler.handle_menu_callback(update, SimpleNamespace(bot=SimpleNamespace()))

        query.answer.assert_awaited_once()
        query.edit_message_text.assert_awaited_once()
        message.reply_text.assert_awaited_once()
        self.assertIn("12", message.reply_text.await_args.args[0])
        self.assertIn("45", message.reply_text.await_args.args[0])

    async def test_handle_menu_callback_blocks_group_chat(self) -> None:
        message = _StubMessage(chat_id=-1001, user_id=1001, chat_type="supergroup")
        query = _StubQuery(data="menu:info", user_id=1001, message=message)
        update = _StubUpdate(callback_query=query)

        with patch.object(telegram_handler.api_client, "get_account_info", AsyncMock()) as info_mock:
            await telegram_handler.handle_menu_callback(update, SimpleNamespace(bot=SimpleNamespace()))

        info_mock.assert_not_called()
        query.answer.assert_awaited_once_with("请在私聊中使用此功能", show_alert=True)



class ApplicationErrorHandlerTestCase(unittest.IsolatedAsyncioTestCase):
    @staticmethod
    def _context(err: Exception | None = None):
        return SimpleNamespace(error=err or RuntimeError("boom"))

    async def test_callback_query_error_is_answered_with_generic_alert(self) -> None:
        query = SimpleNamespace(answer=AsyncMock())
        message = SimpleNamespace(reply_text=AsyncMock())
        update = SimpleNamespace(
            callback_query=query,
            effective_message=message,
            effective_user=SimpleNamespace(id=1001),
            effective_chat=SimpleNamespace(type="private"),
        )

        with self.assertLogs(telegram_handler.logger, level="ERROR") as logs:
            await telegram_handler.handle_application_error(update, self._context())

        query.answer.assert_awaited_once_with("操作失败，请稍后重试", show_alert=True)
        message.reply_text.assert_not_awaited()
        rendered = " ".join(logs.output)
        self.assertIn("updateKind=callback_query", rendered)
        self.assertIn("userId=1001", rendered)
        self.assertIn("errorType=RuntimeError", rendered)

    async def test_callback_query_answer_failure_is_swallowed(self) -> None:
        query = SimpleNamespace(answer=AsyncMock(side_effect=RuntimeError("query is too old")))
        update = SimpleNamespace(
            callback_query=query,
            effective_message=None,
            effective_user=SimpleNamespace(id=1001),
            effective_chat=SimpleNamespace(type="private"),
        )

        with self.assertLogs(telegram_handler.logger, level="ERROR"):
            await telegram_handler.handle_application_error(update, self._context())

        query.answer.assert_awaited_once()

    async def test_private_message_error_gets_generic_reply_and_group_stays_silent(self) -> None:
        for chat_type, expect_reply in (("private", True), ("supergroup", False)):
            with self.subTest(chat_type=chat_type):
                message = SimpleNamespace(reply_text=AsyncMock())
                update = SimpleNamespace(
                    callback_query=None,
                    effective_message=message,
                    effective_user=SimpleNamespace(id=1002),
                    effective_chat=SimpleNamespace(type=chat_type),
                )

                with self.assertLogs(telegram_handler.logger, level="ERROR") as logs:
                    await telegram_handler.handle_application_error(update, self._context(ValueError("x")))

                if expect_reply:
                    message.reply_text.assert_awaited_once_with("操作失败，请稍后重试")
                else:
                    message.reply_text.assert_not_awaited()
                self.assertIn("updateKind=message", " ".join(logs.output))

    async def test_error_without_update_only_logs(self) -> None:
        with self.assertLogs(telegram_handler.logger, level="ERROR") as logs:
            await telegram_handler.handle_application_error(None, self._context())
        self.assertIn("updateKind=none", " ".join(logs.output))


if __name__ == "__main__":
    unittest.main()
