"""在真实 python-telegram-bot 签名下验证消息发送与编辑参数契约。

其余单测会在当前进程替换 sys.modules["telegram"]，因此本用例在独立子进程中
加载真实 telegram.Bot / telegram.Message，并用 create_autospec 锁定方法签名，
避免 AsyncMock 吞掉在 PTB 22+ 中已移除的关键字参数（如 disable_web_page_preview）。
"""

import json
import os
import subprocess
import sys
import unittest
from pathlib import Path

BOT_ROOT = Path(__file__).resolve().parents[1]

CONTRACT_SCRIPT = r"""
import asyncio
import json
from types import SimpleNamespace
from unittest.mock import AsyncMock, create_autospec, patch

import telegram
from app.handlers import admin_ops_handler, telegram_handler


def assert_link_preview_disabled(kwargs: dict, label: str) -> None:
    if "disable_web_page_preview" in kwargs:
        raise AssertionError(f"{label} 仍传入已移除参数 disable_web_page_preview")
    options = kwargs.get("link_preview_options")
    if not isinstance(options, telegram.LinkPreviewOptions) or options.is_disabled is not True:
        raise AssertionError(
            f"{label} 未传入 LinkPreviewOptions(is_disabled=True)，实际为 {options!r}"
        )


async def main() -> None:
    bot = create_autospec(telegram.Bot, instance=True)
    bot.send_message.return_value = SimpleNamespace(message_id=1, chat_id=100)
    bot.edit_message_text.return_value = None

    message = create_autospec(telegram.Message, instance=True)
    message.reply_text.return_value = SimpleNamespace(message_id=2, chat_id=100)

    # 1. 到期预警与保号预警
    with patch.object(telegram_handler, "_resolve_mini_app_url", AsyncMock(return_value="https://ember.example.invalid")):
        expiry_res = await telegram_handler.send_expiry_reminder_notification(
            bot,
            {"telegramId": 1001, "username": "alice", "daysLeft": 3, "expiresAt": "2026-12-31"},
        )
        assert expiry_res["sent"] is True, expiry_res
        assert_link_preview_disabled(bot.send_message.call_args.kwargs, "send_expiry_reminder_notification")

        retention_res = await telegram_handler.send_retention_reminder_notification(
            bot,
            {"telegramId": 1001, "username": "alice", "requiredMinutes": 30, "watchedMinutes": 5},
        )
        assert retention_res["sent"] is True, retention_res
        assert_link_preview_disabled(bot.send_message.call_args.kwargs, "send_retention_reminder_notification")

    # 2. 订阅结果文本降级通知（无海报路径）
    await telegram_handler.send_subscription_result_notification(
        bot,
        {"telegramId": 1001, "subscriptionId": "sub-1", "title": "Dune", "status": "approved"},
    )
    assert_link_preview_disabled(bot.send_message.call_args.kwargs, "send_subscription_result_notification")

    # 3. 文本消息编辑回退路径
    edited = await telegram_handler._edit_search_message(
        bot=bot,
        chat_id=1001,
        message_id=99,
        prefer_media=False,
        poster_url=None,
        caption="updated",
        reply_markup=None,
    )
    assert edited is True
    assert_link_preview_disabled(bot.edit_message_text.call_args.kwargs, "_edit_search_message")

    # 4. 管理员缺集摘要与设备风控告警
    with patch.object(admin_ops_handler.runtime_settings_service, "get_chat_ids", AsyncMock(return_value=(9001, None))):
        gap_res = await admin_ops_handler.send_media_gap_summary_notification(
            bot,
            {"newGapCount": 2, "seriesCount": 1, "items": []},
        )
        assert gap_res["sent"] is True, gap_res
        assert_link_preview_disabled(bot.send_message.call_args.kwargs, "send_media_gap_summary_notification")

        risk_res = await admin_ops_handler.send_device_risk_notification(
            bot,
            {"deviceId": "dev-1", "username": "alice", "deviceName": "Apple TV"},
        )
        assert risk_res["sent"] is True, risk_res
        assert_link_preview_disabled(bot.send_message.call_args.kwargs, "send_device_risk_notification")

    # 5. 搜索命令无海报文本降级路径
    with patch.object(
        telegram_handler.api_client,
        "search_tmdb",
        AsyncMock(return_value={"data": [{"id": 1, "title": "Dune", "mediaType": "movie"}]}),
    ):
        await telegram_handler._do_search(message, 1001, "Dune", "multi")
    assert_link_preview_disabled(message.reply_text.call_args.kwargs, "_do_search")

    # 6. 并发处理上限与全局错误处理函数的注册入口
    from telegram.ext import Application

    application = Application.builder().token("123456:contract-test-token").concurrent_updates(8).build()
    assert application.concurrent_updates == 8, application.concurrent_updates
    application.add_error_handler(telegram_handler.handle_application_error)
    assert telegram_handler.handle_application_error in application.error_handlers

    # 7. 用真实分发顺序核对私聊文本和媒体说明不会误作待办原因。
    from app import server
    from app.handlers import resource_submission
    user = {"id": 201, "is_bot": False, "first_name": "fixture"}
    with patch.object(server.api_client, "approval_recipients", AsyncMock(return_value=(201,))), \
         patch.object(server.api_client, "peek_pending_reject", AsyncMock(return_value={"id": "pending"})), \
         patch.object(server.api_client, "complete_pending_reject", AsyncMock()) as complete, \
         patch.object(server.api_client, "get_resource_submissions", AsyncMock()) as submissions, \
         patch.object(telegram.Message, "reply_text", AsyncMock()) as reply:
        for field in ("text", "caption"):
            update = telegram.Update.de_json({"update_id": 1, "message": {
                "message_id": 7, "date": 1, "chat": {"id": 201, "type": "private"},
                "from": user, field: "https://115.com/s/sample",
            }}, server.tg_app.bot)
            handler = next(h for h in server.tg_app.handlers[0] if h.check_update(update))
            await handler.callback(update, None)
        assert reply.await_count == 2 and "先完成" in reply.await_args.args[0]
        complete.assert_not_awaited()
        submissions.assert_not_awaited()
    assert any(h.callback is resource_submission.handle_submission_callback
               for h in server.tg_app.handlers[0])

    # 入群申请在 PTB 22.8 中通过 api_kwargs 暴露专用审批字段，不能当成普通申请。
    from app.handlers import group_moderation_handler as group
    from time import time
    event = {"chat": {"id": -1001, "type": "supergroup"}, "from": user,
             "user_chat_id": 2**40, "date": int(time())}
    settings = SimpleNamespace(group_chat_id=-1001, group_verify_enabled=True,
                               mini_app_enabled=True, mini_app_url="https://example.org")
    with patch.object(group.api_client, "join_request", AsyncMock(return_value=None)) as submit, \
         patch.object(group.runtime_settings_service, "get", AsyncMock(return_value=settings)):
        for request in (dict(event, query_id="fixture"), event):
            update = telegram.Update.de_json({"update_id": 11, "chat_join_request": request}, server.tg_app.bot)
            handler = next(h for h in server.tg_app.handlers[0] if h.check_update(update))
            assert handler.callback is group.handle_join_request
            await handler.callback(update, SimpleNamespace(bot=bot))
        submit.assert_awaited_once()
        assert submit.await_args.args[1]["telegramUserId"] == 201
        assert any(h.callback is group.handle_join_request_confirm for h in server.tg_app.handlers[0])
        submit.return_value = {"allowed": True}
        for action in ("approve", "decline"):
            await group.apply_join_request(bot, {"chatId": -1001, "telegramUserId": 201,
                                                "verificationId": "v", "action": action})
        bot.approve_chat_join_request.assert_awaited_once_with(chat_id=-1001, user_id=201)
        bot.decline_chat_join_request.assert_awaited_once_with(chat_id=-1001, user_id=201)

    print("CONTRACT_RESULT=" + json.dumps({"ptb": telegram.__version__, "checked": 10}))


asyncio.run(main())
"""


class RealTelegramSignatureContractTest(unittest.TestCase):
    """在真实 PTB 签名下锁定发送/编辑消息调用的兼容契约。"""

    def test_handlers_use_ptb22_compatible_link_preview_options(self):
        env = {
            key: value
            for key, value in os.environ.items()
            if not key.startswith(("TELEGRAM_", "WEBHOOK_", "INTERNAL_API_"))
        }
        env.update(
            {
                "TELEGRAM_BOT_TOKEN": "123456:test-token",
                "INTERNAL_API_SECRET": "0123456789abcdef0123456789abcdef",
                "TELEGRAM_UPDATE_MODE": "polling",
                "API_URL": "http://127.0.0.1:9",
                "PYTHONPATH": str(BOT_ROOT),
            }
        )
        completed = subprocess.run(
            [sys.executable, "-c", CONTRACT_SCRIPT],
            cwd=BOT_ROOT,
            env=env,
            capture_output=True,
            text=True,
            timeout=120,
        )
        self.assertEqual(completed.returncode, 0, completed.stderr[-4000:])
        line = next(
            (item for item in completed.stdout.splitlines() if item.startswith("CONTRACT_RESULT=")),
            None,
        )
        self.assertIsNotNone(line, completed.stdout[-2000:])
        result = json.loads(line.removeprefix("CONTRACT_RESULT="))
        self.assertEqual(result["checked"], 10)


if __name__ == "__main__":
    unittest.main()
