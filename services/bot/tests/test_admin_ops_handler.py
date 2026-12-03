import os
import sys
import types
import unittest
from pathlib import Path
from types import SimpleNamespace
from unittest.mock import AsyncMock, patch

os.environ.setdefault("TELEGRAM_BOT_TOKEN", "test-bot-token")
os.environ.setdefault("TELEGRAM_ADMIN_CHAT_ID", "90001")
os.environ.setdefault("INTERNAL_API_SECRET", "0123456789abcdef0123456789abcdef")
os.environ.setdefault("TELEGRAM_UPDATE_MODE", "polling")

BOT_ROOT = str(Path(__file__).resolve().parents[1])
if BOT_ROOT not in sys.path:
    sys.path.insert(0, BOT_ROOT)

tg_stub = sys.modules.get("telegram")
if tg_stub is None:
    tg_stub = types.ModuleType("telegram")
    sys.modules["telegram"] = tg_stub

if not hasattr(tg_stub, "InlineKeyboardButton"):
    class InlineKeyboardButton:
        def __init__(self, text: str, callback_data: str | None = None, url: str | None = None, web_app=None) -> None:
            self.text = text
            self.callback_data = callback_data
            self.url = url
            self.web_app = web_app
    tg_stub.InlineKeyboardButton = InlineKeyboardButton
if not hasattr(tg_stub, "WebAppInfo"):
    class WebAppInfo:
        def __init__(self, url: str) -> None:
            self.url = url
    tg_stub.WebAppInfo = WebAppInfo
if not hasattr(tg_stub, "MenuButtonCommands"):
    class MenuButtonCommands:
        pass
    tg_stub.MenuButtonCommands = MenuButtonCommands
if not hasattr(tg_stub, "MenuButtonWebApp"):
    class MenuButtonWebApp:
        def __init__(self, text: str, web_app) -> None:
            self.text = text
            self.web_app = web_app
    tg_stub.MenuButtonWebApp = MenuButtonWebApp
if not hasattr(tg_stub, "InlineKeyboardMarkup"):
    class InlineKeyboardMarkup:
        def __init__(self, inline_keyboard: list) -> None:
            self.inline_keyboard = inline_keyboard
    tg_stub.InlineKeyboardMarkup = InlineKeyboardMarkup
if not hasattr(tg_stub, "LinkPreviewOptions"):
    class LinkPreviewOptions:
        def __init__(self, is_disabled: bool | None = None, **kwargs) -> None:
            self.is_disabled = is_disabled
            self.__dict__.update(kwargs)
    tg_stub.LinkPreviewOptions = LinkPreviewOptions
if not hasattr(tg_stub, "Update"):
    tg_stub.Update = object

if "telegram.ext" not in sys.modules:
    ext_stub = types.ModuleType("telegram.ext")
    ext_stub.ContextTypes = SimpleNamespace(DEFAULT_TYPE=object)
    sys.modules["telegram.ext"] = ext_stub

from app.handlers import admin_ops_handler  # noqa: E402


def _make_message(chat_id: int = 90001, user_id: int = 90001, chat_type: str = "private"):
    return SimpleNamespace(
        chat_id=chat_id,
        chat=SimpleNamespace(id=chat_id, type=chat_type),
        from_user=SimpleNamespace(id=user_id),
        reply_text=AsyncMock(),
    )


def _make_callback(data: str, chat_id: int = 90001, user_id: int = 90001, chat_type: str = "private"):
    msg = _make_message(chat_id=chat_id, user_id=user_id, chat_type=chat_type)
    query = SimpleNamespace(
        data=data,
        from_user=SimpleNamespace(id=user_id),
        message=msg,
        answer=AsyncMock(),
        edit_message_text=AsyncMock(),
    )
    return query, SimpleNamespace(callback_query=query)


class AdminOpsHandlerTestCase(unittest.IsolatedAsyncioTestCase):
    def setUp(self) -> None:
        admin_ops_handler._user_detail_cache.clear()
        admin_ops_handler._device_risk_tokens.clear()

    async def test_rejects_group_chat_and_non_admin_without_calling_api(self) -> None:
        group_msg = _make_message(chat_id=-1001, user_id=90001, chat_type="supergroup")
        ctx = SimpleNamespace(args=[], bot=SimpleNamespace())
        with patch.object(admin_ops_handler.api_client, "admin_get_sessions", AsyncMock()) as api_mock:
            await admin_ops_handler.handle_admin_sessions(SimpleNamespace(message=group_msg), ctx)
        api_mock.assert_not_called()
        self.assertIn("私聊", group_msg.reply_text.await_args.args[0])

        non_admin_msg = _make_message(chat_id=20002, user_id=20002, chat_type="private")
        with (
            patch.object(admin_ops_handler, "is_bot_admin", AsyncMock(return_value=(False, "无权执行"))),
            patch.object(admin_ops_handler.api_client, "admin_get_status", AsyncMock()) as status_mock,
        ):
            await admin_ops_handler.handle_admin_status(SimpleNamespace(message=non_admin_msg), ctx)
        status_mock.assert_not_called()
        self.assertIn("无权执行", non_admin_msg.reply_text.await_args.args[0])

    async def test_sessions_status_and_user_two_step_confirmation_flows(self) -> None:
        ctx = SimpleNamespace(args=[], bot=SimpleNamespace())

        # /sessions
        msg = _make_message()
        with (
            patch.object(admin_ops_handler, "is_bot_admin", AsyncMock(return_value=(True, None))),
            patch.object(
                admin_ops_handler.api_client,
                "admin_get_sessions",
                AsyncMock(return_value={"total": 1, "data": [{"userName": "alice", "client": "Infuse", "itemName": "Dune", "playMethod": "DirectPlay", "runTimeTicks": 100, "positionTicks": 50}]}),
            ),
        ):
            await admin_ops_handler.handle_admin_sessions(SimpleNamespace(message=msg), ctx)
        self.assertIn("alice", msg.reply_text.await_args.args[0])
        self.assertIn("50%", msg.reply_text.await_args.args[0])

        # /user alice -> single result shows detail + buttons
        user_msg = _make_message()
        with (
            patch.object(admin_ops_handler, "is_bot_admin", AsyncMock(return_value=(True, None))),
            patch.object(
                admin_ops_handler.api_client,
                "admin_search_users",
                AsyncMock(return_value={"total": 1, "data": [{"id": "u_1", "username": "alice", "email": "a@b.c", "role": "user", "isActive": True, "embyAccessDisabled": False, "telegramBound": True, "effectivePlanGroupName": "VIP"}]}),
            ),
        ):
            await admin_ops_handler.handle_admin_user(SimpleNamespace(message=user_msg), SimpleNamespace(args=["alice"], bot=SimpleNamespace()))
        self.assertIn("用户详情：alice", user_msg.reply_text.await_args.args[0])

        # Step 1: confirm prompt before extend
        q_confirm, upd_confirm = _make_callback("adm_user:ext_c:u_1:30")
        with patch.object(admin_ops_handler, "is_bot_admin", AsyncMock(return_value=(True, None))):
            await admin_ops_handler.handle_admin_user_callback(upd_confirm, ctx)
        self.assertIn("确认将用户", q_confirm.edit_message_text.await_args.args[0])

        # Step 2: execute extend
        q_ok, upd_ok = _make_callback("adm_user:ext_ok:u_1:30")
        with (
            patch.object(admin_ops_handler, "is_bot_admin", AsyncMock(return_value=(True, None))),
            patch.object(admin_ops_handler.api_client, "admin_extend_user", AsyncMock(return_value={"userId": "u_1", "username": "alice", "days": 30})),
        ):
            await admin_ops_handler.handle_admin_user_callback(upd_ok, ctx)
        self.assertIn("延长 <b>30</b> 天", q_ok.edit_message_text.await_args.args[0])

        # Reset password execution
        q_pwd, upd_pwd = _make_callback("adm_user:pwd_ok:u_1")
        with (
            patch.object(admin_ops_handler, "is_bot_admin", AsyncMock(return_value=(True, None))),
            patch.object(admin_ops_handler.api_client, "admin_reset_user_password", AsyncMock(return_value={"userId": "u_1", "username": "alice", "temporaryPassword": "TempPass1234"})),
        ):
            await admin_ops_handler.handle_admin_user_callback(upd_pwd, ctx)
        self.assertIn("TempPass1234", q_pwd.edit_message_text.await_args.args[0])

    async def test_gencode_direct_permanent_and_callback(self) -> None:
        msg = _make_message()
        with (
            patch.object(admin_ops_handler, "is_bot_admin", AsyncMock(return_value=(True, None))),
            patch.object(
                admin_ops_handler.api_client,
                "admin_create_redemption_code",
                AsyncMock(return_value={"code": "EMBER-PERM", "registrationPlanGroup": "vip", "validityType": "permanent", "defaultDays": 0}),
            ) as create_mock,
        ):
            await admin_ops_handler.handle_admin_gencode(
                SimpleNamespace(message=msg),
                SimpleNamespace(args=["vip", "permanent"], bot=SimpleNamespace()),
            )
        create_mock.assert_awaited_once_with(90001, "vip", "permanent", 0)
        self.assertIn("EMBER-PERM", msg.reply_text.await_args.args[0])
        self.assertIn("永久", msg.reply_text.await_args.args[0])

    async def test_media_gap_silent_on_zero_and_device_risk_short_callback_token(self) -> None:
        bot = SimpleNamespace(send_message=AsyncMock())
        res_zero = await admin_ops_handler.send_media_gap_summary_notification(bot, {"newGapCount": 0})
        self.assertFalse(res_zero["sent"])
        bot.send_message.assert_not_called()

        with patch.object(admin_ops_handler.runtime_settings_service, "get_chat_ids", AsyncMock(return_value=(90001, None))):
            res_gap = await admin_ops_handler.send_media_gap_summary_notification(
                bot,
                {"newGapCount": 3, "scannedSeries": 12, "totalOpenGaps": 5, "sampleShows": ["Silo"], "scannedAt": "2026-12-02T09:00:00+08:00"},
            )
            self.assertTrue(res_gap["sent"])

            long_device_id = "emby-device-" + ("x" * 120)
            res_dev = await admin_ops_handler.send_device_risk_notification(
                bot,
                {"riskEventId": "evt-9", "username": "alice", "deviceId": long_device_id, "deviceName": "iPhone", "clientName": "BadClient", "riskType": "黑名单客户端", "detectedAt": "2026-12-02T09:10:00+08:00"},
            )
            self.assertTrue(res_dev["sent"])

        markup = bot.send_message.await_args.kwargs["reply_markup"]
        cb_data = markup.inline_keyboard[0][0].callback_data
        self.assertLessEqual(len(cb_data.encode("utf-8")), 64)

        q_dev, upd_dev = _make_callback(cb_data)
        with (
            patch.object(admin_ops_handler, "is_bot_admin", AsyncMock(return_value=(True, None))),
            patch.object(admin_ops_handler.api_client, "admin_logout_device", AsyncMock(return_value={"ok": True, "alreadyOffline": True})) as logout_mock,
        ):
            await admin_ops_handler.handle_admin_device_callback(upd_dev, SimpleNamespace(bot=bot))
        logout_mock.assert_awaited_once_with(90001, long_device_id, risk_event_id="evt-9")
        self.assertIn("设备已离线或已注销", q_dev.edit_message_text.await_args.args[0])


if __name__ == "__main__":
    unittest.main()
