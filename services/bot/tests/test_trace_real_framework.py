"""在真实 python-telegram-bot / Starlette 下锁定 traceId 的上下文可见性。

其余测试会在进程内替换 telegram / fastapi 模块，因此本用例在独立子进程中运行；
Telegram 与 Internal API 均替换为本地桩，不发起任何网络请求。
"""

import json
import os
import subprocess
import sys
import unittest
from pathlib import Path

BOT_ROOT = Path(__file__).resolve().parents[1]

COMMON_SCRIPT = r"""
import asyncio, json, logging
from unittest.mock import AsyncMock, patch

import telegram
from telegram.ext import ExtBot, TypeHandler
from app import server, trace

entry_seen, before_wait, after_wait = {}, {}, {}
overwrite_ids, hold_ids = set(), set()
arrived, release = [], asyncio.Event()


async def entry_probe(update, context):
    # group -2 先于生命周期 handler 执行，记录 update 进入时上下文里已有的值
    entry_seen[update.update_id] = trace.get_trace_id()


async def later_probe(update, context):
    before_wait[update.update_id] = trace.get_trace_id()
    if update.update_id in hold_ids:
        arrived.append(update.update_id)
        if len(arrived) == len(hold_ids):
            release.set()
        await release.wait()
    after_wait[update.update_id] = trace.get_trace_id()
    if update.update_id in overwrite_ids:
        trace.set_trace_id("set-in-handler")


async def fake_bot_initialize(self):
    # 替代会请求 getMe 的真实初始化，只补 Application 启动所需的 Bot 身份
    self._bot_user = telegram.User(id=1, first_name="bot", is_bot=True, username="ember_test_bot")
    self._initialized = True


server.tg_app.add_handler(TypeHandler(telegram.Update, entry_probe), group=-2)
server.tg_app.add_handler(TypeHandler(telegram.Update, later_probe), group=5)
"""

POLLING_SCRIPT = COMMON_SCRIPT + r"""
async def wait_until(predicate):
    for _ in range(2000):
        if predicate():
            return
        await asyncio.sleep(0.005)
    raise AssertionError("等待 update 处理超时")


async def main():
    concurrent_ids = list(range(1, 9))
    hold_ids.update(concurrent_ids)
    menu_sync = AsyncMock()
    with patch.object(ExtBot, "initialize", fake_bot_initialize), \
         patch.object(ExtBot, "shutdown", AsyncMock()), \
         patch.object(server, "schedule_group_menu_sync", menu_sync):
        await server.tg_app.initialize()
        await server.tg_app.start()
        try:
            # 与 polling 一致：update 进入 update_queue，由 Application 并发分发
            for update_id in concurrent_ids:
                await server.tg_app.update_queue.put(telegram.Update(update_id))
            await wait_until(lambda: len(after_wait) == len(concurrent_ids))
            await server.tg_app.update_queue.put(telegram.Update(9))
            await wait_until(lambda: 9 in after_wait)
        finally:
            await server.tg_app.stop()
            await server.tg_app.shutdown()
    print("TRACE_RESULT=" + json.dumps({
        "ptb": telegram.__version__,
        "overlapped": sorted(arrived),
        "entry_seen": entry_seen,
        "before_wait": before_wait,
        "after_wait": after_wait,
        "menu_sync_calls": menu_sync.await_count,
        "main_context": trace.get_trace_id(),
    }))


asyncio.run(main())
"""

WEBHOOK_SCRIPT = COMMON_SCRIPT + r"""
import httpx
import starlette

route_seen = {}
access_logs = []


class AccessLogCapture(logging.Handler):
    def emit(self, record):
        if record.name == server.logger.name and str(record.msg).startswith("code=%s method="):
            access_logs.append({"path": record.args[2], "traceId": record.trace_id})


@server.app.get("/internal/trace-probe")
async def trace_probe():
    route_seen["value"] = trace.get_trace_id()
    trace.set_trace_id("set-in-route")
    return {"ok": True}


async def fake_register(stop_event):
    await stop_event.wait()


async def main():
    capture = AccessLogCapture()
    capture.addFilter(trace.TraceIdFilter())
    root = logging.getLogger()
    configured_handlers = list(root.handlers)
    root.addHandler(capture)
    overwrite_ids.add(8)
    secret = {"X-Telegram-Bot-Api-Secret-Token": "test-webhook-secret"}
    internal = {"X-Internal-Secret": server.INTERNAL_API_SECRET}
    with patch.object(server.api_client, "init", AsyncMock()), \
         patch.object(server.api_client, "close", AsyncMock()), \
         patch.object(ExtBot, "initialize", fake_bot_initialize), \
         patch.object(ExtBot, "shutdown", AsyncMock()), \
         patch.object(server, "sync_bot_commands", AsyncMock()), \
         patch.object(server, "send_ranking_notification", AsyncMock(return_value=True)), \
         patch.object(server, "register_webhook_with_retry", fake_register):
        async with server.app.router.lifespan_context(server.app):
            transport = httpx.ASGITransport(app=server.app)
            async with httpx.AsyncClient(transport=transport, base_url="http://bot") as client:
                await client.get("/internal/trace-probe", headers={**internal, "X-Request-Id": "probe-req-1"})
                await client.post("/telegram/webhook", json={"update_id": 7},
                                  headers={**secret, **internal, "X-Request-Id": "tg-req-7"})
                await client.post("/telegram/webhook", json={"update_id": 8},
                                  headers={**secret, "X-Request-Id": "tg-req-8"})
                await client.post("/telegram/webhook", json={"update_id": 9}, headers=secret)
                await client.post("/telegram/webhook", json={"update_id": 10},
                                  headers={**secret, "X-Request-Id": "bad value"})
                await client.post("/notify/ranking", json={},
                                  headers={**internal, "X-Request-Id": "bot-notify-3"})
                await client.post("/notify/ranking", json={},
                                  headers={"X-Internal-Secret": "wrong-secret", "X-Request-Id": "forged-id"})
                await client.get("/health", headers={"X-Request-Id": "health-req"})
    print("TRACE_RESULT=" + json.dumps({
        "starlette": starlette.__version__,
        "route_seen": route_seen.get("value"),
        "entry_seen": entry_seen,
        "after_wait": after_wait,
        "access_logs": access_logs,
        "handlers_with_filter": [
            any(isinstance(item, trace.TraceIdFilter) for item in handler.filters)
            for handler in configured_handlers
        ],
        "handler_formats": [handler.formatter._fmt for handler in configured_handlers],
        "root_logger_filters": len(root.filters),
    }))


asyncio.run(main())
"""

GENERATED = r"^[0-9a-f]{16}$"


def run_script(script: str, mode: str) -> dict:
    """在干净环境的子进程中执行脚本并返回其 TRACE_RESULT。"""
    env = {
        key: value
        for key, value in os.environ.items()
        if not key.startswith(("TELEGRAM_", "WEBHOOK_", "INTERNAL_API_"))
    }
    env.update(
        {
            "TELEGRAM_BOT_TOKEN": "123456:test-token",
            "INTERNAL_API_SECRET": "0123456789abcdef0123456789abcdef",
            "TELEGRAM_UPDATE_MODE": mode,
            "TELEGRAM_WEBHOOK_SECRET": "test-webhook-secret",
            "WEBHOOK_URL": "https://bot.example.invalid",
            "API_URL": "http://127.0.0.1:9",
            "LOG_LEVEL": "debug",
            "PYTHONPATH": str(BOT_ROOT),
        }
    )
    completed = subprocess.run(
        [sys.executable, "-c", script],
        cwd=BOT_ROOT,
        env=env,
        capture_output=True,
        text=True,
        timeout=120,
    )
    if completed.returncode != 0:
        raise AssertionError(completed.stderr[-4000:])
    line = next(
        (item for item in completed.stdout.splitlines() if item.startswith("TRACE_RESULT=")),
        None,
    )
    if line is None:
        raise AssertionError(completed.stdout[-2000:])
    return json.loads(line.removeprefix("TRACE_RESULT="))


class PollingTraceIsolationTest(unittest.TestCase):
    """polling 分发路径下，每个 update 的 traceId 独立且互不泄漏。"""

    def test_concurrent_and_subsequent_updates_get_independent_trace_ids(self):
        results = run_script(POLLING_SCRIPT, "polling")
        update_ids = [str(i) for i in range(1, 10)]

        # 8 个 update 同时停在等待点，确认确实并发执行
        self.assertEqual(results["overlapped"], list(range(1, 9)))
        # 进入时上下文为空：并发或已结束的 update 设置的值都不可见
        self.assertEqual(results["entry_seen"], {key: None for key in update_ids})
        for key in update_ids:
            self.assertRegex(results["before_wait"][key], GENERATED)
            self.assertEqual(results["after_wait"][key], results["before_wait"][key])
        self.assertEqual(len(set(results["after_wait"].values())), len(update_ids))
        self.assertEqual(results["menu_sync_calls"], len(update_ids))
        self.assertIsNone(results["main_context"])


class WebhookTraceVisibilityTest(unittest.TestCase):
    """webhook 模式下，中间件设置的 traceId 贯穿路由、update 处理与访问日志。"""

    @classmethod
    def setUpClass(cls):
        cls.results = run_script(WEBHOOK_SCRIPT, "webhook")
        cls.access = {}
        for item in cls.results["access_logs"]:
            cls.access.setdefault(item["path"], []).append(item["traceId"])

    def test_middleware_trace_id_is_visible_in_route_and_update_handlers(self):
        webhook_logs = self.access["/telegram/webhook"]
        self.assertEqual(self.results["route_seen"], "probe-req-1")
        # update 进入时（生命周期 handler 之前）已能看到中间件设置的值
        self.assertEqual(self.results["entry_seen"]["7"], webhook_logs[0])

    def test_access_log_keeps_middleware_trace_id(self):
        webhook_logs = self.access["/telegram/webhook"]
        # 路由或 handler 内改写的值不会回到中间件，访问日志仍是请求自己的 traceId
        self.assertEqual(self.access["/internal/trace-probe"], ["probe-req-1"])
        self.assertEqual(webhook_logs[1], self.results["after_wait"]["8"])
        self.assertNotIn("/health", self.access)

    def test_webhook_ignores_external_request_id_and_shares_generated_id_with_update(self):
        webhook_logs = self.access["/telegram/webhook"]
        self.assertEqual(len(webhook_logs), 4)
        for index, update_id in enumerate(("7", "8", "9", "10")):
            self.assertRegex(webhook_logs[index], GENERATED)
            self.assertEqual(self.results["after_wait"][update_id], webhook_logs[index])
        self.assertEqual(len(set(webhook_logs)), 4)

    def test_notify_route_adopts_request_id_only_with_internal_secret(self):
        authorized, unauthorized = self.access["/notify/ranking"]
        self.assertEqual(authorized, "bot-notify-3")
        self.assertRegex(unauthorized, GENERATED)

    def test_filter_is_attached_to_both_handlers_not_root_logger(self):
        self.assertEqual(self.results["handlers_with_filter"], [True, True])
        for fmt in self.results["handler_formats"]:
            self.assertEqual(fmt, "%(asctime)s %(levelname)s %(name)s: %(message)s traceId=%(trace_id)s")
        self.assertEqual(self.results["root_logger_filters"], 0)


if __name__ == "__main__":
    unittest.main()
