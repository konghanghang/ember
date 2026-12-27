import os
import sys
import unittest
from pathlib import Path
from unittest.mock import AsyncMock, patch

import httpx

BOT_ROOT = Path(__file__).resolve().parents[1]
BOT_ROOT_STR = str(BOT_ROOT)

if BOT_ROOT_STR not in sys.path:
    sys.path.insert(0, BOT_ROOT_STR)

os.environ.setdefault("TELEGRAM_BOT_TOKEN", "test-token")
os.environ.setdefault("INTERNAL_API_SECRET", "0123456789abcdef0123456789abcdef")
os.environ.setdefault("TELEGRAM_UPDATE_MODE", "polling")

from app import trace
from app.clients import api_client


class _StubClient:
    def __init__(self, responses) -> None:
        self._responses = list(responses)
        self.request = AsyncMock(side_effect=self._request)

    async def _request(self, *args, **kwargs):
        if not self._responses:
            raise AssertionError("unexpected request")
        response = self._responses.pop(0)
        if isinstance(response, Exception):
            raise response
        return response


class ApiClientRetryTestCase(unittest.IsolatedAsyncioTestCase):
    async def test_join_request_auth_payload_and_ambiguous_timeout(self):
        client = _StubClient([
            httpx.Response(200, json={"data": {"id": "v"}}),
            httpx.ReadTimeout("reply lost"),
            httpx.ReadTimeout("cannot check"),
        ])
        payload = {"id": "v", "telegramUserId": 23, "privateMessageId": 4}
        with patch.object(api_client, "_client", client):
            self.assertEqual(await api_client.join_request("create", {"chatId": -1}), {"id": "v"})
            self.assertIsNone(await api_client.join_request("confirm", payload))
            self.assertIsNone(await api_client.join_request("check", {"verificationId": "v"}))
        self.assertEqual(client.request.await_count, 3)
        _, call, check = client.request.await_args_list
        self.assertTrue(check.args[1].endswith("/internal/telegram/join-request/check"))
        self.assertEqual(check.kwargs["timeout"], 2.0)
        self.assertEqual(call.args[0], "POST")
        self.assertTrue(call.args[1].endswith("/internal/telegram/join-request/confirm"))
        self.assertEqual(call.kwargs["headers"]["X-Internal-Secret"], api_client.INTERNAL_API_SECRET)
        self.assertEqual(call.kwargs["json"], payload)
        self.assertEqual(call.kwargs["timeout"], 16.0)

    async def test_verify_ban_binds_message_and_does_not_retry(self) -> None:
        client = _StubClient([httpx.Response(409, json={"error": "expired"})])
        with patch.object(api_client, "_client", client):
            result = await api_client.ban_group_verification(
                verification_id="v", chat_id=-7, prompt_message_id=10, admin_telegram_id=11,
                operator_only=True, operator_name="Op",
            )
        self.assertEqual(result["status"], 409)
        client.request.assert_awaited_once()
        call = client.request.await_args
        self.assertEqual(call.args[0], "POST")
        self.assertTrue(call.args[1].endswith("/internal/telegram/group-verify/ban"))
        self.assertEqual(call.kwargs["json"], {
            "verificationId": "v", "chatId": -7, "promptMessageId": 10, "adminTelegramId": 11,
            "operatorOnly": True, "operatorName": "Op",
        })
        self.assertGreater(call.kwargs["timeout"], 12)

    async def test_group_audit_identifies_operator_but_never_forwards_raw_error(self) -> None:
        client = _StubClient([httpx.Response(200, json={"message": "ok"}) for _ in range(4)])
        with patch.object(api_client, "_client", client):
            await api_client.mark_group_unbanned(ban_id="ban", admin_telegram_id=11, operator_only=True)
            await api_client.resolve_group_verification(
                status="manual_passed", verification_id="v", resolved_by_telegram_id=11, operator_only=True,
                chat_id=-7, prompt_message_id=10,
            )
            await api_client.report_group_action_failure(11, 12, "unban")
            await api_client.report_action_denied(11, "user.extend", "u")
        unban, verify, failed, denied = client.request.await_args_list
        self.assertEqual(verify.kwargs["json"]["promptMessageId"], 10)
        for request in (unban, verify):
            self.assertEqual(request.kwargs["json"]["adminTelegramId"], 11)
            self.assertIs(request.kwargs["json"]["operatorOnly"], True)
        self.assertEqual(failed.kwargs["json"], {"adminTelegramId": 11, "targetTelegramId": 12, "action": "unban"})
        self.assertEqual(denied.kwargs["json"], {"adminTelegramId": 11, "action": "user.extend", "targetId": "u"})

    async def test_operator_authorization_and_approval_use_actual_actor(self) -> None:
        client = _StubClient([
            httpx.Response(200, json={"isOperator": True, "data": ["user.read"]}),
            httpx.Response(200, json={"data": [11, 12, 12]}),
            httpx.Response(403, json={"error": "本人求片不可审批"}),
            httpx.Response(200, json={"ok": True}),
        ])
        with patch.object(api_client, "_client", client):
            self.assertEqual(await api_client.operator_permissions(11, 22), {"user.read"})
            self.assertEqual(await api_client.approval_recipients(), (11, 12))
            self.assertEqual((await api_client.approve_subscription("sub", 11))["status"], 403)
            await api_client.admin_update_user_emby_access(11, "u", False, reason="申诉通过")
        calls = client.request.await_args_list
        self.assertEqual(calls[0].kwargs["params"], {"adminTelegramId": 11, "targetTelegramId": 22})
        self.assertTrue(calls[1].args[1].endswith("/internal/admin/approval-recipients"))
        self.assertEqual(calls[2].kwargs["params"], {"adminTelegramId": 11})
        self.assertEqual(calls[3].kwargs["json"], {"adminTelegramId": 11, "disabled": False, "reason": "申诉通过"})

    async def test_request_retries_get_on_5xx(self) -> None:
        request = httpx.Request("GET", "https://example.com")
        first = httpx.Response(503, request=request, json={"error": "temporary"})
        second = httpx.Response(200, request=request, json={"ok": True})
        client = _StubClient([first, second])

        with (
            patch.object(api_client, "_client", client),
            patch("app.clients.api_client.asyncio.sleep", AsyncMock()),
        ):
            response, _ = await api_client._request(
                "test_endpoint",
                "GET",
                "https://example.com",
                timeout=5.0,
            )

        self.assertIsNotNone(response)
        self.assertEqual(response.status_code, 200)
        self.assertEqual(client.request.await_count, 2)

    async def test_request_does_not_retry_post_on_5xx(self) -> None:
        request = httpx.Request("POST", "https://example.com")
        response_500 = httpx.Response(503, request=request, json={"error": "temporary"})
        client = _StubClient([response_500])

        with patch.object(api_client, "_client", client):
            response, _ = await api_client._request(
                "test_endpoint",
                "POST",
                "https://example.com",
                timeout=5.0,
                json={"hello": "world"},
            )

        self.assertIsNotNone(response)
        self.assertEqual(response.status_code, 503)
        self.assertEqual(client.request.await_count, 1)

    async def test_request_sends_current_trace_id_and_keeps_caller_headers(self) -> None:
        request = httpx.Request("POST", "https://example.com")
        client = _StubClient([httpx.Response(200, request=request, json={"ok": True})])
        caller_headers = {"X-Internal-Secret": "fixture-secret"}
        trace.set_trace_id("0123456789abcdef")

        with patch.object(api_client, "_client", client):
            await api_client._request(
                "test_endpoint",
                "POST",
                "https://example.com",
                timeout=5.0,
                headers=caller_headers,
            )

        self.assertEqual(
            client.request.await_args.kwargs["headers"],
            {"X-Internal-Secret": "fixture-secret", "X-Request-Id": "0123456789abcdef"},
        )
        self.assertEqual(caller_headers, {"X-Internal-Secret": "fixture-secret"})

    async def test_request_keeps_trace_header_passed_by_caller(self) -> None:
        request = httpx.Request("POST", "https://example.com")
        client = _StubClient([httpx.Response(200, request=request, json={"ok": True})])
        trace.set_trace_id("0123456789abcdef")

        with patch.object(api_client, "_client", client):
            await api_client._request(
                "test_endpoint",
                "POST",
                "https://example.com",
                timeout=5.0,
                headers={"x-request-id": "caller-value"},
            )

        self.assertEqual(client.request.await_args.kwargs["headers"], {"x-request-id": "caller-value"})

    async def test_request_omits_trace_header_without_trace_id(self) -> None:
        request = httpx.Request("POST", "https://example.com")
        client = _StubClient([httpx.Response(200, request=request, json={"ok": True})])
        caller_headers = {"X-Internal-Secret": "fixture-secret"}
        self.assertIsNone(trace.get_trace_id())

        with patch.object(api_client, "_client", client):
            await api_client._request(
                "test_endpoint",
                "POST",
                "https://example.com",
                timeout=5.0,
                headers=caller_headers,
            )

        self.assertEqual(client.request.await_args.kwargs["headers"], {"X-Internal-Secret": "fixture-secret"})

    async def test_renew_polling_lock_separates_lost_from_unavailable(self) -> None:
        request = httpx.Request("POST", "http://api/internal")
        cases = [
            (httpx.Response(200, request=request), api_client.POLLING_LOCK_RENEWED),
            (httpx.Response(409, request=request), api_client.POLLING_LOCK_LOST),
            (httpx.Response(503, request=request), api_client.POLLING_LOCK_UNAVAILABLE),
            (None, api_client.POLLING_LOCK_UNAVAILABLE),
        ]
        for response, expected in cases:
            with self.subTest(expected=expected), \
                 patch.object(api_client, "_request", AsyncMock(return_value=(response, 1.0))), \
                 patch.object(api_client, "_log_request_issue"):
                self.assertEqual(await api_client.renew_polling_lock("owner-1", 90), expected)

    async def test_pop_pending_reject_posts_admin_user_id(self) -> None:
        request = httpx.Request("POST", "https://example.com")
        response = httpx.Response(
            200,
            request=request,
            json={"subscriptionId": "sub_123", "adminUserId": "1001"},
        )

        with patch.object(api_client, "_request", AsyncMock(return_value=(response, 12.0))) as request_mock:
            payload = await api_client.pop_pending_reject(2002, "1001")

        self.assertEqual(payload, {"subscriptionId": "sub_123", "adminUserId": "1001"})
        request_mock.assert_awaited_once()
        _, _, url = request_mock.await_args.args
        self.assertTrue(url.endswith("/api/v1/internal/telegram/reject-request/pop"))
        self.assertEqual(
            request_mock.await_args.kwargs["json"],
            {"chatId": 2002, "adminUserId": "1001"},
        )
        self.assertEqual(
            request_mock.await_args.kwargs["log_fields"],
            {"chatId": 2002, "adminUserId": "1001"},
        )

    async def test_peek_pending_reject_distinguishes_absence_and_failure(self) -> None:
        for response, expected in [
            (httpx.Response(404, json={"error": "missing"}), None),
            (None, 503),
            (httpx.Response(503, json={"error": "unavailable"}), 503),
            (httpx.Response(200, json=[]), 502),
        ]:
            with self.subTest(expected=expected), patch.object(api_client, "_request", AsyncMock(return_value=(response, 1.0))):
                result = await api_client.peek_pending_reject(2002, "1001")
            if expected is None:
                self.assertIsNone(result)
            else:
                self.assertEqual(result["status"], expected)

    async def test_complete_pending_reject_posts_stable_context_identity(self) -> None:
        expected = {"status": "REJECTED", "changed": False, "rejectReason": "原原因"}
        response = httpx.Response(200, json=expected)
        with patch.object(api_client, "_request", AsyncMock(return_value=(response, 1.0))) as request:
            result = await api_client.complete_pending_reject("pending_1", 2002, "1001", "新原因")
        self.assertEqual(result, expected)
        self.assertTrue(request.await_args.args[2].endswith("/telegram/reject-request/complete"))
        self.assertEqual(request.await_args.kwargs["json"], {
            "pendingRequestId": "pending_1", "chatId": 2002, "adminUserId": "1001", "reason": "新原因",
        })
        self.assertNotIn("reason", request.await_args.kwargs["log_fields"])

    async def test_complete_pending_reject_preserves_retryable_and_expired_errors(self) -> None:
        for response, expected in [
            (None, None), (httpx.Response(404, json={"error": "上下文已过期"}), 404),
            (httpx.Response(503, json={"error": "unavailable"}), 503),
        ]:
            with self.subTest(expected=expected), patch.object(api_client, "_request", AsyncMock(return_value=(response, 1.0))):
                result = await api_client.complete_pending_reject("pending_1", 2002, "1001", "原因")
            if expected is None:
                self.assertIsNone(result)
            else:
                self.assertEqual(result["status"], expected)

    async def test_get_media_library_settings_posts_telegram_id(self) -> None:
        request = httpx.Request("POST", "https://example.com")
        response = httpx.Response(200, request=request, json={"data": {"enabledCount": 1}})

        with patch.object(api_client, "_request", AsyncMock(return_value=(response, 12.0))) as request_mock:
            payload = await api_client.get_media_library_settings(1001)

        self.assertEqual(payload, {"data": {"enabledCount": 1}})
        _, method, url = request_mock.await_args.args
        self.assertEqual(method, "POST")
        self.assertTrue(url.endswith("/api/v1/internal/telegram/media-libraries"))
        self.assertEqual(request_mock.await_args.kwargs["json"], {"telegramId": 1001})

    async def test_toggle_media_library_quotes_library_id(self) -> None:
        request = httpx.Request("PUT", "https://example.com")
        response = httpx.Response(200, request=request, json={"data": {"enabledCount": 0}})

        with patch.object(api_client, "_request", AsyncMock(return_value=(response, 12.0))) as request_mock:
            payload = await api_client.toggle_media_library(1001, "folder/a b")

        self.assertEqual(payload, {"data": {"enabledCount": 0}})
        _, method, url = request_mock.await_args.args
        self.assertEqual(method, "PUT")
        self.assertTrue(url.endswith("/api/v1/internal/telegram/media-libraries/folder%2Fa%20b/toggle"))
        self.assertEqual(request_mock.await_args.kwargs["json"], {"telegramId": 1001})

    async def test_reset_media_library_preferences_deletes_with_telegram_id(self) -> None:
        request = httpx.Request("DELETE", "https://example.com")
        response = httpx.Response(200, request=request, json={"data": {"customized": False}})

        with patch.object(api_client, "_request", AsyncMock(return_value=(response, 12.0))) as request_mock:
            payload = await api_client.reset_media_library_preferences(1001)

        self.assertEqual(payload, {"data": {"customized": False}})
        _, method, url = request_mock.await_args.args
        self.assertEqual(method, "DELETE")
        self.assertTrue(url.endswith("/api/v1/internal/telegram/media-libraries/preferences"))
        self.assertEqual(request_mock.await_args.kwargs["json"], {"telegramId": 1001})

    async def test_get_media_library_order_posts_telegram_id(self) -> None:
        request = httpx.Request("POST", "https://example.com")
        response = httpx.Response(200, request=request, json={"data": {"libraries": []}})

        with patch.object(api_client, "_request", AsyncMock(return_value=(response, 12.0))) as request_mock:
            payload = await api_client.get_media_library_order(1001)

        self.assertEqual(payload, {"data": {"libraries": []}})
        _, method, url = request_mock.await_args.args
        self.assertEqual(method, "POST")
        self.assertTrue(url.endswith("/api/v1/internal/telegram/media-libraries/order"))
        self.assertEqual(request_mock.await_args.kwargs["json"], {"telegramId": 1001})
        self.assertEqual(request_mock.await_args.kwargs["headers"], api_client._INTERNAL_HEADERS)

    async def test_update_media_library_order_puts_full_id_list(self) -> None:
        request = httpx.Request("PUT", "https://example.com")
        response = httpx.Response(200, request=request, json={"data": {"libraries": [{"id": "b"}, {"id": "a"}]}})

        with patch.object(api_client, "_request", AsyncMock(return_value=(response, 12.0))) as request_mock:
            payload = await api_client.update_media_library_order(1001, ["b", "a"])

        self.assertEqual(payload["data"]["libraries"][0]["id"], "b")
        _, method, url = request_mock.await_args.args
        self.assertEqual(method, "PUT")
        self.assertTrue(url.endswith("/api/v1/internal/telegram/media-libraries/order"))
        self.assertEqual(request_mock.await_args.kwargs["json"], {"telegramId": 1001, "libraryIds": ["b", "a"]})

    async def test_media_library_order_surfaces_error_status(self) -> None:
        for status in (400, 404, 503):
            request = httpx.Request("PUT", "https://example.com")
            response = httpx.Response(status, request=request, json={"error": "失败原因"})
            with self.subTest(status=status), patch.object(api_client, "_request", AsyncMock(return_value=(response, 1.0))):
                payload = await api_client.update_media_library_order(1001, ["a"])
            self.assertEqual(payload, {"error": "失败原因", "status": status})

        with patch.object(api_client, "_request", AsyncMock(return_value=(None, 1.0))):
            self.assertIsNone(await api_client.get_media_library_order(1001))

    async def test_search_tmdb_uses_internal_proxy_headers(self) -> None:
        request = httpx.Request("GET", "https://example.com")
        response = httpx.Response(200, request=request, json={"data": [], "total": 0})

        with patch.object(api_client, "_request", AsyncMock(return_value=(response, 12.0))) as request_mock:
            payload = await api_client.search_tmdb("dark", "tv")

        self.assertEqual(payload, {"data": [], "total": 0})
        _, method, url = request_mock.await_args.args
        self.assertEqual(method, "GET")
        self.assertTrue(url.endswith("/api/v1/internal/tmdb/search"))
        self.assertEqual(
            request_mock.await_args.kwargs["headers"],
            {"X-Internal-Secret": os.environ["INTERNAL_API_SECRET"]},
        )
        self.assertEqual(
            request_mock.await_args.kwargs["params"],
            {"query": "dark", "type": "tv"},
        )

    async def test_get_tmdb_tv_seasons_uses_internal_proxy_headers(self) -> None:
        request = httpx.Request("GET", "https://example.com")
        response = httpx.Response(200, request=request, json={"data": {"seasons": [1, 2]}})

        with patch.object(api_client, "_request", AsyncMock(return_value=(response, 12.0))) as request_mock:
            payload = await api_client.get_tmdb_tv_seasons(1399)

        self.assertEqual(payload, {"data": {"seasons": [1, 2]}})
        _, method, url = request_mock.await_args.args
        self.assertEqual(method, "GET")
        self.assertTrue(url.endswith("/api/v1/internal/tmdb/tv/1399/seasons"))
        self.assertEqual(
            request_mock.await_args.kwargs["headers"],
            {"X-Internal-Secret": os.environ["INTERNAL_API_SECRET"]},
        )


if __name__ == "__main__":
    unittest.main()
