import os
import sys
import types
import unittest
from pathlib import Path
from types import SimpleNamespace
from unittest.mock import AsyncMock, patch

os.environ["TELEGRAM_BOT_TOKEN"] = "test-token"
os.environ["INTERNAL_API_SECRET"] = "0123456789abcdef0123456789abcdef"
os.environ["TELEGRAM_UPDATE_MODE"] = "polling"

BOT_ROOT = str(Path(__file__).resolve().parents[1])
if BOT_ROOT not in sys.path:
    sys.path.insert(0, BOT_ROOT)

try:
    import telegram as _real_telegram  # noqa: F401
    import telegram.ext as _real_telegram_ext  # noqa: F401
except ImportError:
    if "telegram" not in sys.modules:
        tg_stub = types.ModuleType("telegram")

        class InlineKeyboardButton:
            def __init__(self, text: str, callback_data: str | None = None, url: str | None = None, web_app=None) -> None:
                self.text = text
                self.callback_data = callback_data
                self.url = url
                self.web_app = web_app

        class InlineKeyboardMarkup:
            def __init__(self, inline_keyboard: list) -> None:
                self.inline_keyboard = inline_keyboard

        class WebAppInfo:
            def __init__(self, url: str) -> None:
                self.url = url

        tg_stub.InlineKeyboardButton = InlineKeyboardButton
        tg_stub.InlineKeyboardMarkup = InlineKeyboardMarkup
        tg_stub.WebAppInfo = WebAppInfo
        tg_stub.Update = object
        sys.modules["telegram"] = tg_stub

    if "telegram.ext" not in sys.modules:
        ext_stub = types.ModuleType("telegram.ext")
        ext_stub.ContextTypes = SimpleNamespace(DEFAULT_TYPE=object)
        sys.modules["telegram.ext"] = ext_stub

from app.handlers import self_service_handler


def _make_message(chat_id: int = 1001, user_id: int = 1001, chat_type: str = "private", text: str = ""):
    return SimpleNamespace(
        chat_id=chat_id,
        chat=SimpleNamespace(id=chat_id, type=chat_type),
        from_user=SimpleNamespace(id=user_id),
        text=text,
        reply_text=AsyncMock(),
    )


def _make_query(data: str, user_id: int = 1001, chat_type: str = "private"):
    msg = _make_message(chat_id=user_id if chat_type == "private" else -1001, user_id=user_id, chat_type=chat_type)
    return SimpleNamespace(
        data=data,
        from_user=SimpleNamespace(id=user_id),
        message=msg,
        answer=AsyncMock(),
        edit_message_text=AsyncMock(),
    )


class SelfServiceHandlerTestCase(unittest.IsolatedAsyncioTestCase):
    def setUp(self) -> None:
        self_service_handler._pending_resubmits.clear()

    async def test_mysubs_lists_cancel_and_resubmit_buttons(self) -> None:
        msg = _make_message()
        payload = {
            "data": [
                {"id": "sub_1", "name": "Dune", "type": "MOVIE", "status": "PENDING"},
                {"id": "sub_2", "name": "Severance", "type": "TV", "season": 2, "status": "REJECTED", "rejectReason": "片源不足"},
            ],
            "total": 2,
            "page": 1,
            "totalPages": 1,
        }
        with patch.object(self_service_handler.api_client, "get_user_subscriptions", AsyncMock(return_value=payload)):
            await self_service_handler.handle_mysubs(SimpleNamespace(message=msg), SimpleNamespace())

        msg.reply_text.assert_awaited_once()
        text = msg.reply_text.await_args.args[0]
        self.assertIn("<b>Dune</b>（电影）", text)
        self.assertIn("<b>Severance</b>（电视剧 · 第 2 季）", text)
        self.assertIn("片源不足", text)
        markup = msg.reply_text.await_args.kwargs["reply_markup"]
        callbacks = [btn.callback_data for row in markup.inline_keyboard for btn in row]
        self.assertIn("mysub:cancel:sub_1:1", callbacks)
        self.assertIn("mysub:resub:sub_2", callbacks)

    async def test_mysubs_cancel_and_resubmit_flow(self) -> None:
        cancel_query = _make_query("mysub:cancel:sub_1:1")
        with (
            patch.object(self_service_handler.api_client, "delete_user_subscription", AsyncMock(return_value={"message": "ok"})) as del_mock,
            patch.object(self_service_handler.api_client, "get_user_subscriptions", AsyncMock(return_value={"data": [], "total": 0, "page": 1, "totalPages": 1})),
        ):
            await self_service_handler.handle_mysubs_callback(SimpleNamespace(callback_query=cancel_query), SimpleNamespace())

        del_mock.assert_awaited_once_with(1001, "sub_1")
        cancel_query.answer.assert_awaited_once_with("已取消该求片订阅")

        # Trigger resubmit prompt
        resub_query = _make_query("mysub:resub:sub_2")
        await self_service_handler.handle_mysubs_callback(SimpleNamespace(callback_query=resub_query), SimpleNamespace())
        resub_query.message.reply_text.assert_awaited_once()

        # Submit note via private text
        reply_msg = _make_message(text="已找到 4K 片源")
        with patch.object(
            self_service_handler.api_client,
            "resubmit_user_subscription",
            AsyncMock(return_value={"autoApproved": True}),
        ) as resub_mock:
            handled = await self_service_handler.try_handle_pending_resubmit(SimpleNamespace(message=reply_msg), SimpleNamespace())

        self.assertTrue(handled)
        resub_mock.assert_awaited_once_with(1001, "sub_2", "已找到 4K 片源")
        self.assertIn("自动通过", reply_msg.reply_text.await_args.args[0])

    async def test_latest_stats_rank_buy_and_server_commands(self) -> None:
        # /latest
        msg = _make_message()
        with patch.object(
            self_service_handler.api_client,
            "get_latest_media",
            AsyncMock(return_value={"configured": True, "bound": True, "type": "Movie", "data": [{"name": "Interstellar", "productionYear": 2014}]}),
        ):
            await self_service_handler.handle_latest(SimpleNamespace(message=msg), SimpleNamespace())
        self.assertIn("Interstellar", msg.reply_text.await_args.args[0])

        # /stats
        msg = _make_message()
        with patch.object(
            self_service_handler.api_client,
            "get_profile_analytics",
            AsyncMock(return_value={"data": {"range": "30d", "totalPlayCount": 8, "totalPlayDurationFormatted": "2小时", "activeDays": 3, "averagePlayDurationFormatted": "15分钟"}}),
        ):
            await self_service_handler.handle_stats(SimpleNamespace(message=msg), SimpleNamespace())
        self.assertIn("2小时", msg.reply_text.await_args.args[0])

        # /rank（非空查询接口载荷：itemName / playCount / totalDuration）
        msg = _make_message()
        with patch.object(
            self_service_handler.api_client,
            "get_latest_ranking",
            AsyncMock(return_value={
                "period": "daily",
                "periodStart": "2026-12-01",
                "periodEnd": "2026-12-01",
                "snapshotAt": "2026-12-01T20:00:00+08:00",
                "totalDuration": 9000,
                "movies": [{"rank": 1, "itemKey": "m1", "itemName": "流浪地球", "playCount": 2, "duration": 5400}],
                "episodes": [{"rank": 1, "itemKey": "s1", "itemName": "庆余年", "playCount": 4, "duration": 3600}],
            }),
        ):
            await self_service_handler.handle_rank(SimpleNamespace(message=msg), SimpleNamespace())
        rank_text = msg.reply_text.await_args.args[0]
        self.assertIn("2h30m", rank_text)
        self.assertIn("流浪地球", rank_text)
        self.assertIn("1h30m · 2次", rank_text)
        self.assertIn("庆余年", rank_text)
        self.assertIn("1h0m · 4次", rank_text)

        # /rank 空榜
        msg = _make_message()
        with patch.object(
            self_service_handler.api_client,
            "get_latest_ranking",
            AsyncMock(return_value={"period": "daily", "periodStart": "2026-12-01", "periodEnd": "2026-12-01", "movies": [], "episodes": []}),
        ):
            await self_service_handler.handle_rank(SimpleNamespace(message=msg), SimpleNamespace())
        self.assertIn("暂无播放数据", msg.reply_text.await_args.args[0])

        # /buy + callback
        msg = _make_message()
        with patch.object(
            self_service_handler.api_client,
            "get_payment_plans",
            AsyncMock(return_value={"data": [{"id": "plan_1", "name": "月卡", "price": 1500, "currency": "cny", "days": 30, "purchasable": True}]}),
        ):
            await self_service_handler.handle_buy(SimpleNamespace(message=msg), SimpleNamespace())
        self.assertIn("月卡", msg.reply_text.await_args.args[0])

        buy_query = _make_query("buy:plan_1")
        with patch.object(
            self_service_handler.api_client,
            "create_payment_checkout",
            AsyncMock(return_value={"url": "https://checkout.stripe.com/pay/cs_123"}),
        ):
            await self_service_handler.handle_buy_callback(SimpleNamespace(callback_query=buy_query), SimpleNamespace())
        markup = buy_query.edit_message_text.await_args.kwargs["reply_markup"]
        self.assertEqual(markup.inline_keyboard[0][0].url, "https://checkout.stripe.com/pay/cs_123")

        # /server
        msg = _make_message()
        with patch.object(
            self_service_handler.api_client,
            "get_server_info",
            AsyncMock(return_value={
                "embyConfigured": True,
                "embyUrl": "https://emby.example.com",
                "username": "alice",
                "embyDisabled": False,
                "p115Summary": {"configured": True, "status": "active", "enabled": True, "usageAvailable": True, "hourlyUsed": 1, "hourlyLimit": 5, "dailyUsed": 2, "dailyLimit": 10},
            }),
        ):
            await self_service_handler.handle_server(SimpleNamespace(message=msg), SimpleNamespace())
        self.assertIn("https://emby.example.com", msg.reply_text.await_args.args[0])
        self.assertIn("1/5", msg.reply_text.await_args.args[0])

    async def test_group_chat_commands_are_blocked(self) -> None:
        group_msg = _make_message(chat_id=-1001, chat_type="supergroup")
        with patch.object(self_service_handler.api_client, "get_server_info", AsyncMock()) as mock_fn:
            await self_service_handler.handle_server(SimpleNamespace(message=group_msg), SimpleNamespace())
        mock_fn.assert_not_called()
        self.assertIn("私聊", group_msg.reply_text.await_args.args[0])


if __name__ == "__main__":
    unittest.main()
