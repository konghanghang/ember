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
    async def test_operator_access_requires_prompt_reply_and_fresh_permission(self) -> None:
        mod = admin_ops_handler
        ctx = SimpleNamespace(bot=SimpleNamespace())
        prompt = SimpleNamespace(message_id=87, text="请回复本条消息，填写禁用原因。")
        query, update = _make_callback("adm_user:emby_ok:u:1")
        query.message.reply_text.return_value = prompt
        reply = _make_message()
        reply.reply_to_message = prompt
        reply.text = "  违规共享  "
        with (
            patch.object(mod, "is_bot_admin", AsyncMock(return_value=(False, "无权"))),
            patch.object(mod.api_client, "operator_permissions", AsyncMock(side_effect=[
                {"user.embyAccess"}, set(), {"user.embyAccess"}, {"user.embyAccess"},
            ])),
            patch.object(mod.api_client, "admin_update_user_emby_access", AsyncMock(return_value={"ok": True})) as access,
        ):
            await mod.handle_admin_user_callback(update, ctx)
            access.assert_not_awaited()
            self.assertTrue(await mod.try_handle_emby_access_reason(SimpleNamespace(message=reply), ctx))
            access.assert_not_awaited()
            await mod.handle_admin_user_callback(update, ctx)
            self.assertTrue(await mod.try_handle_emby_access_reason(SimpleNamespace(message=reply), ctx))
            access.assert_awaited_once_with(90001, "u", True, reason="违规共享")

    async def test_operator_card_never_exposes_password_or_extension_and_rechecks_access(self) -> None:
        mod = admin_ops_handler
        msg = _make_message()
        ctx = SimpleNamespace(args=["alice"], bot=SimpleNamespace())
        result = {"data": [{"id": "u", "username": "alice", "role": "user"}]}
        with (
            patch.object(mod, "is_bot_admin", AsyncMock(return_value=(False, "无权"))),
            patch.object(mod.api_client, "operator_permissions", AsyncMock(side_effect=[
                {"user.read", "user.embyAccess"}, {"user.read", "user.embyAccess"}, set()
            ])),
            patch.object(mod.api_client, "admin_search_users", AsyncMock(return_value=result)),
            patch.object(mod.api_client, "admin_reset_user_password", AsyncMock()) as reset,
            patch.object(mod.api_client, "admin_update_user_emby_access", AsyncMock()) as access,
        ):
            await mod.handle_admin_user(SimpleNamespace(message=msg), ctx)
            markup = msg.reply_text.await_args.kwargs["reply_markup"]
            self.assertEqual([b.callback_data for r in markup.inline_keyboard for b in r], ["adm_user:emby_c:u:1"])
            for callback in ("adm_user:pwd_ok:u", "adm_user:emby_ok:u:1"):
                q, update = _make_callback(callback)
                await mod.handle_admin_user_callback(update, ctx)
                self.assertTrue(q.answer.await_args.kwargs["show_alert"])
            reset.assert_not_awaited()
            access.assert_not_awaited()

    def setUp(self) -> None:
        admin_ops_handler._user_detail_cache.clear()
        admin_ops_handler._device_risk_tokens.clear()
        admin_ops_handler._access_prompts.clear()
        self.denied = self.enterContext(patch.object(admin_ops_handler.api_client, "report_action_denied", AsyncMock()))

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



def _p115_alert(**overrides) -> dict:
    payload = {
        "event": "expired",
        "recipient": "admin",
        "accountAlias": "播放账号A",
        "accountKind": "system",
        "accountRole": "playback",
        "reasonCode": "credential_rejected",
        "occurredAt": "2026-12-09 13:00:00",
    }
    payload.update(overrides)
    return payload


class P115AccountAlertTestCase(unittest.IsolatedAsyncioTestCase):
    async def _send_admin(self, payload: dict, bot=None):
        bot = bot or SimpleNamespace(send_message=AsyncMock())
        with patch.object(
            admin_ops_handler.runtime_settings_service, "get_chat_ids", AsyncMock(return_value=(90001, -1002))
        ):
            res = await admin_ops_handler.send_p115_account_alert_notification(bot, payload)
        return bot, res

    async def test_admin_messages_distinguish_three_events(self) -> None:
        cases = [
            (_p115_alert(), ["115 账号 Cookie 已失效", "已自动停用", "115 账号管理", "Cookie 被 115 拒绝"]),
            (
                _p115_alert(event="error", accountKind="personal", accountRole="source", reasonCode="provider_protocol_error"),
                ["115 响应格式不兼容", "请管理员排查", "个人账号", "源账号"],
            ),
            (_p115_alert(event="cooling_down", reasonCode="provider_rate_limited"), ["115 账号进入冷却", "接口限流", "自动恢复", "24 小时"]),
            (_p115_alert(event="cooling_down", reasonCode="provider_unavailable"), ["服务暂不可用"]),
            (_p115_alert(event="cooling_down", reasonCode="provider_risk_control"), ["账号风控"]),
        ]
        for payload, keywords in cases:
            with self.subTest(event=payload["event"], reason=payload["reasonCode"]):
                bot, res = await self._send_admin(payload)
                self.assertEqual(res, {"ok": True, "sent": True})
                kwargs = bot.send_message.await_args.kwargs
                self.assertEqual(kwargs["chat_id"], 90001)
                self.assertEqual(kwargs["parse_mode"], "HTML")
                text = kwargs["text"]
                for keyword in keywords + ["播放账号A", "2026-12-09 13:00:00"]:
                    self.assertIn(keyword, text)
                self.assertNotIn("账号中心", text)

    async def test_owner_alert_only_sends_private_message_to_owner(self) -> None:
        bot = SimpleNamespace(send_message=AsyncMock())
        get_chat_ids = AsyncMock(return_value=(90001, -1002))
        with patch.object(admin_ops_handler.runtime_settings_service, "get_chat_ids", get_chat_ids):
            res = await admin_ops_handler.send_p115_account_alert_notification(
                bot, _p115_alert(recipient="owner", ownerTelegramId=123456789, accountKind="personal")
            )
        self.assertEqual(res, {"ok": True, "sent": True})
        get_chat_ids.assert_not_awaited()
        bot.send_message.assert_awaited_once()
        kwargs = bot.send_message.await_args.kwargs
        self.assertEqual(kwargs["chat_id"], 123456789)
        self.assertIn("账号中心", kwargs["text"])
        self.assertNotIn("115 账号管理", kwargs["text"])

    async def test_validate_rejects_unknown_event_recipient_and_missing_owner_id(self) -> None:
        validate = admin_ops_handler.validate_p115_account_alert
        self.assertIsNone(validate(_p115_alert()))
        self.assertIsNone(validate(_p115_alert(recipient="owner", ownerTelegramId=123456789)))
        self.assertEqual(validate(_p115_alert(event="active")), "invalid_event")
        self.assertEqual(validate(_p115_alert(recipient="group")), "invalid_recipient")
        for bad_id in (None, 0, -5, "abc", True):
            with self.subTest(owner_id=bad_id):
                self.assertEqual(
                    validate(_p115_alert(recipient="owner", ownerTelegramId=bad_id)), "invalid_owner_telegram_id"
                )
        self.assertEqual(validate(["not", "dict"]), "invalid_payload")

    async def test_alias_is_html_escaped(self) -> None:
        bot, _ = await self._send_admin(_p115_alert(accountAlias="<b>A&B</b>"))
        text = bot.send_message.await_args.kwargs["text"]
        self.assertIn("&lt;b&gt;A&amp;B&lt;/b&gt;", text)
        self.assertNotIn("<b>A&B</b>", text)

    async def test_admin_not_configured_skips_send(self) -> None:
        bot = SimpleNamespace(send_message=AsyncMock())
        with patch.object(admin_ops_handler.runtime_settings_service, "get_chat_ids", AsyncMock(return_value=(None, None))):
            res = await admin_ops_handler.send_p115_account_alert_notification(bot, _p115_alert())
        self.assertEqual(res, {"ok": True, "sent": False, "reason": "admin_not_configured"})
        bot.send_message.assert_not_called()

    async def test_telegram_send_error_is_logged_not_raised(self) -> None:
        bot = SimpleNamespace(send_message=AsyncMock(side_effect=RuntimeError("private-telegram-detail")))
        with self.assertLogs(admin_ops_handler.logger, level="WARNING") as logs:
            _, res = await self._send_admin(_p115_alert(event="error", reasonCode="provider_protocol_error"), bot=bot)
        self.assertEqual(res, {"ok": False, "sent": False, "error": "telegram_send_failed", "errorCode": "telegram_send_failed"})
        rendered = " ".join(logs.output)
        self.assertIn("RuntimeError", rendered)
        self.assertIn("event=error", rendered)
        self.assertNotIn("private-telegram-detail", rendered)

    async def test_format_error_is_logged_not_raised(self) -> None:
        bot = SimpleNamespace(send_message=AsyncMock())
        with (
            patch.object(admin_ops_handler, "format_p115_account_alert", side_effect=ValueError("boom")),
            self.assertLogs(admin_ops_handler.logger, level="ERROR"),
        ):
            _, res = await self._send_admin(_p115_alert(), bot=bot)
        self.assertEqual(res["error"], "format_failed")
        bot.send_message.assert_not_called()


def _emby_compensation_alert(**overrides) -> dict:
    payload = {
        "action": "delete",
        "embyUserId": "emby_user_1",
        "username": "alice",
        "retries": 7,
        "queuedAt": "2026-06-16 13:30:00",
    }
    payload.update(overrides)
    return payload


class EmbyCompensationAlertTestCase(unittest.IsolatedAsyncioTestCase):
    async def _send(self, payload: dict, bot=None, chat_ids=(90001, -1002)):
        bot = bot or SimpleNamespace(send_message=AsyncMock())
        with patch.object(admin_ops_handler.runtime_settings_service, "get_chat_ids", AsyncMock(return_value=chat_ids)):
            res = await admin_ops_handler.send_emby_compensation_alert_notification(bot, payload)
        return bot, res

    async def test_sends_delete_alert_to_admin_chat(self) -> None:
        bot, res = await self._send(_emby_compensation_alert())

        self.assertEqual(res, {"ok": True, "sent": True})
        kwargs = bot.send_message.await_args.kwargs
        self.assertEqual(kwargs["chat_id"], 90001)
        self.assertEqual(kwargs["parse_mode"], "HTML")
        for keyword in ["Emby 补偿任务多次重试仍失败", "删除 Emby 账号", "emby_user_1", "alice", "7", "2026-06-16 13:30:00", "手动删除"]:
            self.assertIn(keyword, kwargs["text"])

    async def test_missing_username_and_unknown_action_fall_back(self) -> None:
        bot, _ = await self._send(_emby_compensation_alert(username="", action="unban"))
        text = bot.send_message.await_args.kwargs["text"]
        self.assertIn("用户名：未知", text)
        self.assertIn("恢复 Emby 访问", text)
        self.assertNotIn("手动删除", text)

        bot, _ = await self._send(_emby_compensation_alert(action="<b>x</b>", username="<i>a</i>"))
        text = bot.send_message.await_args.kwargs["text"]
        self.assertNotIn("<b>x</b>", text)
        self.assertNotIn("<i>a</i>", text)

    async def test_admin_not_configured_skips_send(self) -> None:
        bot, res = await self._send(_emby_compensation_alert(), chat_ids=(None, None))
        self.assertEqual(res, {"ok": True, "sent": False, "reason": "admin_not_configured"})
        bot.send_message.assert_not_called()

    async def test_telegram_send_error_is_logged_not_raised(self) -> None:
        bot = SimpleNamespace(send_message=AsyncMock(side_effect=RuntimeError("private-telegram-detail")))
        with self.assertLogs(admin_ops_handler.logger, level="WARNING") as logs:
            _, res = await self._send(_emby_compensation_alert(), bot=bot)
        self.assertEqual(res, {"ok": False, "sent": False, "error": "telegram_send_failed", "errorCode": "telegram_send_failed"})
        rendered = " ".join(logs.output)
        self.assertIn("RuntimeError", rendered)
        self.assertNotIn("private-telegram-detail", rendered)


if __name__ == "__main__":
    unittest.main()
