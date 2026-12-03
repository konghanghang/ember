import os
import sys
import types
import unittest
from pathlib import Path
from types import SimpleNamespace
from unittest.mock import AsyncMock

BOT_ROOT = Path(__file__).resolve().parents[1]
if str(BOT_ROOT) not in sys.path:
    sys.path.insert(0, str(BOT_ROOT))

os.environ.setdefault("TELEGRAM_BOT_TOKEN", "test-bot-token")
os.environ.setdefault("TELEGRAM_ADMIN_CHAT_ID", "10001")
os.environ.setdefault("INTERNAL_API_SECRET", "0123456789abcdef0123456789abcdef")
os.environ.setdefault("TELEGRAM_UPDATE_MODE", "polling")

tg_stub = sys.modules.get("telegram")
if tg_stub is None:
    tg_stub = types.ModuleType("telegram")
    sys.modules["telegram"] = tg_stub


class _ScopeBase:
    def __init__(self, **kwargs) -> None:
        self.__dict__.update(kwargs)


if not hasattr(tg_stub, "InlineKeyboardButton"):
    class InlineKeyboardButton:
        def __init__(self, text: str, callback_data: str | None = None, url: str | None = None) -> None:
            self.text = text
            self.callback_data = callback_data
            self.url = url
    tg_stub.InlineKeyboardButton = InlineKeyboardButton
if not hasattr(tg_stub, "InlineKeyboardMarkup"):
    class InlineKeyboardMarkup:
        def __init__(self, inline_keyboard: list) -> None:
            self.inline_keyboard = inline_keyboard
    tg_stub.InlineKeyboardMarkup = InlineKeyboardMarkup
for attr_name in (
    "InputMediaPhoto",
    "LinkPreviewOptions",
    "Update",
    "BotCommandScopeAllGroupChats",
    "BotCommandScopeChat",
    "BotCommandScopeChatAdministrators",
    "BotCommandScopeChatMember",
    "BotCommandScopeDefault",
):
    if not hasattr(tg_stub, attr_name):
        setattr(tg_stub, attr_name, _ScopeBase)

if "telegram.ext" not in sys.modules:
    ext_stub = types.ModuleType("telegram.ext")
    ext_stub.ContextTypes = SimpleNamespace(DEFAULT_TYPE=object)
    sys.modules["telegram.ext"] = ext_stub

from app.formatters.message_formatter import (  # noqa: E402
    format_expiry_reminder_message,
    format_retention_reminder_message,
)
from app.handlers import telegram_handler  # noqa: E402


class ProactiveReminderBotTestCase(unittest.IsolatedAsyncioTestCase):
    def test_format_expiry_and_retention_messages(self) -> None:
        expiry_text = format_expiry_reminder_message({
            "telegramId": 1001,
            "username": "alice",
            "planGroupName": "VIP 会员",
            "expiresAt": "2026-12-05T01:00:00+08:00",
            "remainingDays": 3,
            "businessTimezone": "Asia/Shanghai",
        })
        self.assertIn("权益即将到期提醒", expiry_text)
        self.assertIn("VIP 会员", expiry_text)
        self.assertIn("2026-12-05 01:00", expiry_text)
        self.assertIn("<b>3</b> 天", expiry_text)

        retention_text = format_retention_reminder_message({
            "telegramId": 1001,
            "username": "alice",
            "planGroupName": "公益组",
            "checkAt": "2026-12-06T02:00:00+08:00",
            "periodDays": 30,
            "requiredWatchMinutes": 60,
            "watchedMinutes": 15,
            "watchMeasuredAt": "2026-12-03T10:00:00+08:00",
            "requiredCheckinDays": 5,
            "checkinDays": 2,
            "businessTimezone": "Asia/Shanghai",
        })
        self.assertIn("保号临检提醒", retention_text)
        self.assertIn("公益组", retention_text)
        self.assertIn("已观看 <b>15</b> 分钟（还差 <b>45</b> 分钟）", retention_text)
        self.assertIn("2026-12-06 02:00", retention_text)
        self.assertIn("<b>2</b> / 5 天", retention_text)

    async def test_send_expiry_reminder_success_and_forbidden_error(self) -> None:
        bot = SimpleNamespace(send_message=AsyncMock())
        res = await telegram_handler.send_expiry_reminder_notification(bot, {
            "telegramId": 1001,
            "planGroupName": "VIP 会员",
            "expiresAt": "2026-12-05T01:00:00+08:00",
            "remainingDays": 3,
        })
        self.assertEqual(res, {"ok": True, "sent": True})
        bot.send_message.assert_awaited_once()
        self.assertEqual(bot.send_message.await_args.kwargs["chat_id"], 1001)

        class Forbidden(Exception):
            pass

        blocked_bot = SimpleNamespace(send_message=AsyncMock(side_effect=Forbidden("bot was blocked by the user")))
        res_err = await telegram_handler.send_expiry_reminder_notification(blocked_bot, {
            "telegramId": 2002,
            "planGroupName": "VIP 会员",
            "expiresAt": "2026-12-05T01:00:00+08:00",
            "remainingDays": 1,
        })
        self.assertFalse(res_err["ok"])
        self.assertFalse(res_err["sent"])
        self.assertEqual(res_err["errorCode"], "telegram_forbidden")

    async def test_send_retention_reminder_success_and_missing_id(self) -> None:
        bot = SimpleNamespace(send_message=AsyncMock())
        res_missing = await telegram_handler.send_retention_reminder_notification(bot, {})
        self.assertEqual(res_missing["errorCode"], "invalid_telegram_id")
        bot.send_message.assert_not_called()

        res_ok = await telegram_handler.send_retention_reminder_notification(bot, {
            "telegramId": 1001,
            "planGroupName": "公益组",
            "checkAt": "2026-12-06T02:00:00+08:00",
            "periodDays": 30,
            "requiredWatchMinutes": 60,
            "watchedMinutes": 10,
            "watchMeasuredAt": "2026-12-03T10:00:00+08:00",
        })
        self.assertEqual(res_ok, {"ok": True, "sent": True})
        bot.send_message.assert_awaited_once()


if __name__ == "__main__":
    unittest.main()
