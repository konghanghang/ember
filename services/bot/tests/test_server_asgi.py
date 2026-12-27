"""用真实 FastAPI / Starlette 加载 Bot 应用，锁定路由注册、lifespan、中间件与响应序列化。

其余测试会在进程内替换 fastapi 模块，因此本用例在独立子进程中运行；
Telegram 与 Internal API 均替换为本地桩，不发起任何网络请求。
"""

import json
import os
import subprocess
import sys
import unittest
from pathlib import Path

BOT_ROOT = Path(__file__).resolve().parents[1]

SMOKE_SCRIPT = r"""
import asyncio, json, sys
from unittest.mock import AsyncMock, patch

import fastapi
import httpx
from app import server


async def fake_register(stop_event):
    server._webhook_registration_state["registered"] = True
    await stop_event.wait()


async def main():
    results = {"fastapi": fastapi.__version__}
    process_update = AsyncMock()
    with patch.object(server.api_client, "init", AsyncMock()), \
         patch.object(server.api_client, "close", AsyncMock()), \
         patch.object(server.tg_app, "initialize", AsyncMock()), \
         patch.object(server.tg_app, "start", AsyncMock()), \
         patch.object(server.tg_app, "stop", AsyncMock()), \
         patch.object(server.tg_app, "shutdown", AsyncMock()), \
         patch.object(server.tg_app, "process_update", process_update), \
         patch.object(server, "sync_bot_commands", AsyncMock()), \
         patch.object(server, "register_webhook_with_retry", fake_register):
        async with server.app.router.lifespan_context(server.app):
            await asyncio.sleep(0)
            transport = httpx.ASGITransport(app=server.app)
            async with httpx.AsyncClient(transport=transport, base_url="http://bot") as client:
                health = await client.get("/health")
                results["health"] = [health.status_code, health.json()]
                unauthorized = await client.post("/telegram/webhook", json={"update_id": 1})
                results["webhook_unauthorized"] = [unauthorized.status_code, unauthorized.json()]
                accepted = await client.post(
                    "/telegram/webhook",
                    json={"update_id": 7},
                    headers={"X-Telegram-Bot-Api-Secret-Token": "test-webhook-secret"},
                )
                results["webhook_accepted"] = accepted.status_code
                internal = await client.post("/internal/keyword-rules/refresh")
                results["internal_unauthorized"] = internal.status_code
                with patch.object(server, "apply_join_request", AsyncMock(return_value=True)) as decide:
                    path = "/internal/group-verify/join-request"
                    payload = {"chatId": -1001, "telegramUserId": 201, "verificationId": "v", "action": "approve"}
                    assert (await client.post(path, json=payload)).status_code == 401
                    decide.assert_not_awaited()
                    reply = await client.post(path, json=payload, headers={"X-Internal-Secret": server.INTERNAL_API_SECRET})
                    assert reply.status_code == 200 and reply.json() == {"ok": True}
                    decide.assert_awaited_once_with(server.tg_app.bot, payload)
                missing = await client.get("/no-such-route")
                results["missing"] = missing.status_code
    results["processed_update_ids"] = [call.args[0].update_id for call in process_update.await_args_list]
    print("SMOKE_RESULT=" + json.dumps(results, ensure_ascii=False))


asyncio.run(main())
"""


class RealFrameworkSmokeTest(unittest.TestCase):
    """在真实框架下验证 Bot HTTP 入口的关键行为。"""

    def test_routes_lifespan_and_auth_with_real_fastapi(self):
        env = {
            key: value
            for key, value in os.environ.items()
            if not key.startswith(("TELEGRAM_", "WEBHOOK_", "INTERNAL_API_"))
        }
        env.update(
            {
                "TELEGRAM_BOT_TOKEN": "123456:test-token",
                "INTERNAL_API_SECRET": "0123456789abcdef0123456789abcdef",
                "TELEGRAM_UPDATE_MODE": "webhook",
                "TELEGRAM_WEBHOOK_SECRET": "test-webhook-secret",
                "WEBHOOK_URL": "https://bot.example.invalid",
                "API_URL": "http://127.0.0.1:9",
                "PYTHONPATH": str(BOT_ROOT),
            }
        )
        completed = subprocess.run(
            [sys.executable, "-c", SMOKE_SCRIPT],
            cwd=BOT_ROOT,
            env=env,
            capture_output=True,
            text=True,
            timeout=120,
        )
        self.assertEqual(completed.returncode, 0, completed.stderr[-4000:])
        line = next(
            (item for item in completed.stdout.splitlines() if item.startswith("SMOKE_RESULT=")),
            None,
        )
        self.assertIsNotNone(line, completed.stdout[-2000:])
        results = json.loads(line.removeprefix("SMOKE_RESULT="))

        self.assertEqual(results["health"][0], 200)
        self.assertEqual(results["health"][1]["status"], "ok")
        self.assertTrue(results["health"][1]["webhookRegistered"])
        self.assertEqual(results["webhook_unauthorized"], [401, {"error": "unauthorized"}])
        self.assertEqual(results["webhook_accepted"], 200)
        self.assertEqual(results["processed_update_ids"], [7])
        self.assertEqual(results["internal_unauthorized"], 401)
        self.assertEqual(results["missing"], 404)


if __name__ == "__main__":
    unittest.main()
