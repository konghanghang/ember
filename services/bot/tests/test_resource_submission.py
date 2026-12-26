"""私聊投稿按本人绑定处理，草稿不泄露分享内容，不占用其他对话。"""

import asyncio
import time
import unittest
from types import SimpleNamespace as Obj
from unittest.mock import AsyncMock, patch

import httpx

from app.clients import api_client
from app.runtime_settings import runtime_settings_service
from app.handlers import admin_ops_handler, resource_submission, self_service_handler, telegram_handler

SHARE = "https://115cdn.com/s/test123?password=abcd"
PAGE = {"userId": "member", "remaining": 2, "basePoints": 10, "enabled": True, "data": [], "totalPages": 1}


def message(text=SHARE, actor=201, private=True):
    """用实际发送者和不同的转发来源构造私聊或群聊。"""
    return Obj(text=text, caption=None, from_user=Obj(id=actor), chat_id=actor if private else -12,
               forward_origin=Obj(sender_user=Obj(id=202)), chat=Obj(type="private" if private else "group"),
               reply_text=AsyncMock(return_value=Obj(message_id=19)))


def callback(data, actor=201, private=True):
    """构造点击者与按钮所属会话。"""
    return Obj(data=data, from_user=Obj(id=actor), message=message(None, actor, private),
               edit_message_text=AsyncMock(), answer=AsyncMock())


def buttons(reply):
    """提取本次消息的真实回调参数。"""
    return [b.callback_data for row in reply.await_args.kwargs["reply_markup"].inline_keyboard for b in row]


class ResourceSubmissionTests(unittest.IsolatedAsyncioTestCase):
    def setUp(self):
        """所有 Internal API 请求使用本地替身。"""
        self.enterContext(patch.dict(resource_submission._drafts, clear=True))
        self.mini_app = self.enterContext(patch.object(runtime_settings_service, "get_mini_app_url", AsyncMock(return_value="")))
        self.approvers = self.enterContext(patch.object(api_client, "approval_recipients", AsyncMock(return_value=())))
        self.peek = self.enterContext(patch.object(api_client, "peek_pending_reject", AsyncMock(return_value=None)))
        self.listing = self.enterContext(patch.object(api_client, "get_resource_submissions", AsyncMock(return_value=PAGE)))
        self.submit = self.enterContext(patch.object(api_client, "submit_resource", AsyncMock(return_value={"id": "one", "title": "影片"})))
        self.enterContext(patch.object(telegram_handler, "is_subscription_approval_admin", AsyncMock(return_value=False)))

    async def send(self, msg):
        """从实际文本分发入口进入。"""
        await telegram_handler.handle_pending_reject_reason(Obj(message=msg), None)

    async def click(self, query):
        """分发投稿操作按钮。"""
        await resource_submission.handle_submission_callback(Obj(callback_query=query), None)

    async def test_forwarded_caption_minimal_submission_and_replay(self):
        """只在本人确认时提交，重复点击和他人点击无效。"""
        msg = message(None)
        msg.caption = "资源名称：影片\n" + SHARE
        await self.send(msg)
        self.listing.assert_awaited_once_with(201)
        self.peek.assert_not_awaited()
        self.submit.assert_not_awaited()
        text = msg.reply_text.await_args.args[0]
        self.assertIn("10 积分", text)
        self.assertNotIn("额外", text)
        self.assertNotIn("abcd", str(msg.reply_text.await_args))
        confirm = buttons(msg.reply_text)[0]
        self.assertLessEqual(len(confirm.encode()), 64)
        await self.click(callback(confirm, 202))
        await self.click(callback(confirm, private=False))
        self.submit.assert_not_awaited()
        await asyncio.gather(self.click(callback(confirm)), self.click(callback(confirm)))
        self.submit.assert_awaited_once()
        payload = self.submit.await_args.args[0]
        self.assertEqual((payload["telegramId"], payload["userId"], payload["basePoints"]), (201, "member", 10))
        self.assertIn(SHARE, payload["shareText"])

    async def test_existing_prompts_preserved(self):
        """转发分享不能触发拒绝、重提或限制用户访问。"""
        msg = message()
        with patch.dict(admin_ops_handler._access_prompts, {(201, 2): ("user", True, time.monotonic()+30)}):
            await self.send(msg)
            self.assertIn((201, 2), admin_ops_handler._access_prompts)
        with patch.dict(self_service_handler._pending_resubmits, {(201, 201): ("sub", "", time.monotonic()+30)}):
            await self.send(msg)
            self.assertIn((201, 201), self_service_handler._pending_resubmits)
        self.approvers.return_value = (201,)
        with patch.object(api_client, "complete_pending_reject", AsyncMock()) as complete:
            for result in [{"id": "r", "subscriptionId": "s"}, {"error": "retry"}]:
                self.peek.return_value = result
                await self.send(msg)
            complete.assert_not_awaited()
        self.assertEqual(msg.reply_text.await_count, 4)
        self.listing.assert_not_awaited()
        self.submit.assert_not_awaited()

    async def test_no_submission_outside_private_or_without_binding(self):
        """群聊、普通文本与无效账号不创建草稿。"""
        await self.send(message(private=False))
        await self.send(message("你好"))
        self.listing.assert_not_awaited()
        for reply in (None, {"error":"请先绑定"}, dict(PAGE, remaining=0), dict(PAGE, enabled=False)):
            self.listing.return_value = reply
            msg = message()
            await self.send(msg)
            msg.reply_text.assert_awaited_once()
            self.assertNotIn("submit:confirm", str(msg.reply_text.await_args))
        self.submit.assert_not_awaited()

    async def test_supplement_then_binding_changed(self):
        """选填只接受对本次提示的回复；旧绑定的确认交给后端拒绝。"""
        msg = message("点此获取")
        msg.entities = [Obj(url=SHARE)]
        await self.send(msg)
        confirm, edit, _ = buttons(msg.reply_text)
        q = callback(edit)
        await self.click(q)
        reply = message("TMDB：0")
        reply.reply_to_message = Obj(text=q.message.reply_text.await_args.args[0], message_id=19)
        await self.send(reply)
        self.assertIn("格式", reply.reply_text.await_args.args[0])
        reply.text = "名称：影片\n类型：剧集\nTMDB：789\n备注：全集\n提取码：abcd"
        await self.send(reply)
        self.assertIn("影片", reply.reply_text.await_args.args[0])
        self.assertNotIn("abcd", str(reply.reply_text.await_args))
        self.submit.return_value = {"status": 403, "error": "请重新绑定"}
        q = callback(confirm)
        await self.click(q)
        self.assertIn("请重新绑定", q.edit_message_text.await_args.args[0])
        payload = self.submit.await_args.args[0]
        self.assertEqual((payload["userId"], payload["tmdbId"], payload["mediaType"]), ("member", 789, "tv"))
        self.assertEqual(payload["note"], "全集")
        self.assertEqual(payload["password"], "abcd")

    async def test_unavailable_prompt_state_and_expired_draft(self):
        """审批人员名单不可用或按钮过期时不提交，旧定时器不清理新草稿。"""
        msg = message()
        self.approvers.return_value = None
        await self.send(msg)
        self.listing.assert_not_awaited()
        self.approvers.return_value = ()
        await self.send(msg)
        old = buttons(msg.reply_text)[0].split(":")[-1]
        await self.send(msg)
        confirm = buttons(msg.reply_text)[0]
        resource_submission._expire(201, old)
        self.assertIn(201, resource_submission._drafts)
        resource_submission._expire(201, confirm.split(":")[-1])
        await self.click(callback(confirm))
        self.submit.assert_not_awaited()
        self.assertNotIn(201, resource_submission._drafts)

    async def test_menu_and_unconfirmed_result(self):
        """不明结果引导查看记录，禁止重复发送。"""
        q = callback("submit:new")
        await self.click(q)
        self.assertIn("转发", q.edit_message_text.await_args.args[0])
        msg = message()
        await self.send(msg)
        confirm = buttons(msg.reply_text)[0]
        self.submit.return_value = None
        q = callback(confirm)
        await self.click(q)
        self.assertIn("未确认", q.edit_message_text.await_args.args[0])
        await self.click(callback(confirm))
        self.submit.assert_awaited_once()

    async def test_approved_shows_actual_award_and_only_positive_bonus(self):
        """额外分仅说明已到账总分的组成，待审核和零加分记录不提奖励。"""
        self.listing.return_value = dict(PAGE, data=[
            dict(title="基础", status="approved", awardedPoints=10, bonusPoints=0),
            dict(title="追加", status="approved", awardedPoints=30, bonusPoints=20),
            dict(title="旧记录", status="approved"),
            dict(title="新投稿", status="pending", basePoints=10),
        ])
        q = callback("submit:list:1")
        await self.click(q)
        text = q.edit_message_text.await_args.args[0]
        self.assertIn("获得 10 积分", text)
        self.assertIn("获得 30 积分", text)
        self.assertNotIn("获得 0 积分", text)
        self.assertEqual(text.count("额外奖励"), 1)
        self.assertIn("其中额外奖励 20", text)
        self.assertIn("审核通过后获得 10 积分", text)

    async def test_points_paging_is_private_and_uses_business_timezone(self):
        """只针对当前操作者查询，不能在群聊中翻页，调账备注不回显。"""
        base = {"createdAt": "2026-12-26T23:00:00Z", "reasonType": "submission_approved"}
        page = {"page": 2, "totalPages": 3, "businessTimezone": "Asia/Tokyo", "balance": 35, "data": [
            dict(base, delta=30, bonusPoints=20, balanceAfter=35),
            dict(base, delta=-5, reasonType="admin_adjust", balanceAfter=5, note=SHARE),
            dict(base, delta=10, balanceAfter=10),
            dict(base, delta=-20, reasonType="hidden_library_redeem", balanceAfter=0),
        ]}
        with patch.object(api_client, "get_user_points", AsyncMock(return_value=page)) as points:
            await self.click(callback("submit:points:2", private=False))
            await self.click(callback("submit:points:0"))
            points.assert_not_awaited()
            q = callback("submit:points:2")
            await self.click(q)
            points.assert_awaited_once_with(201, 2)
        text = q.edit_message_text.await_args.args[0]
        self.assertIn("当前积分：35", text)
        self.assertIn("2026-12-27 08:00", text)
        self.assertIn("投稿奖励 +30", text)
        self.assertEqual(text.count("额外奖励"), 1)
        self.assertIn("其中额外奖励 20", text)
        self.assertIn("人工调整 -5", text)
        self.assertIn("兑换包 -20", text)
        self.assertNotIn("abcd", text)
        self.assertIn("submit:points:1", buttons(q.edit_message_text))
        self.assertIn("submit:points:3", buttons(q.edit_message_text))

    async def test_points_open_library_tab_with_web_app_without_chat_redemption(self):
        """私聊通过受控的 Mini App 地址跳转；按钮不携带用户数据或扣分回调。"""
        page = dict(data=[], page=1, totalPages=0, balance=30, userId="member")
        self.mini_app.return_value = "https://ember.example.com/"
        with patch.object(api_client, "get_user_points", AsyncMock(return_value=page)):
            q = callback("submit:points:1")
            await self.click(q)
        markup = q.edit_message_text.await_args.kwargs["reply_markup"]
        links = [button for row in markup.inline_keyboard for button in row if getattr(button, "web_app", None)]
        self.assertEqual(len(links), 1)
        self.assertIn("兑换包", links[0].text)
        self.assertEqual(links[0].web_app.url, "https://ember.example.com/console/resource-submissions?tab=libraries")
        self.assertIsNone(links[0].callback_data)
        self.assertNotIn("前往 Web", q.edit_message_text.await_args.args[0])
        self.submit.assert_not_awaited()

    async def test_points_fallback_keeps_balance_and_navigation(self):
        """Mini App 未启用或配置不可用时保留积分和翻页，不构造普通 URL。"""
        page = dict(data=[], page=1, totalPages=2, balance=30)
        self.mini_app.side_effect = ["", RuntimeError("unavailable"), "http://ember.example.com"]
        with patch.object(api_client, "get_user_points", AsyncMock(return_value=page)):
            for _ in range(3):
                q = callback("submit:points:1")
                await self.click(q)
                text = q.edit_message_text.await_args.args[0]
                self.assertIn("当前积分：30", text)
                self.assertIn("前往 Web", text)
                self.assertIn("兑换包", text)
                self.assertIn("submit:points:2", buttons(q.edit_message_text))
                self.assertNotIn(None, buttons(q.edit_message_text))

    async def test_points_empty_and_binding_error(self):
        """区分空账本、解绑以及暂时读取失败。"""
        page = {"page": 1, "totalPages": 0, "businessTimezone": "Asia/Tokyo", "balance": 0, "data": []}
        for payload, expected in [(page, "暂无积分记录"), ({"error": "请先绑定"}, "请先绑定"), (None, "暂时不可用")]:
            with patch.object(api_client, "get_user_points", AsyncMock(return_value=payload)):
                q = callback("submit:points:1")
                await self.click(q)
            self.assertIn(expected, q.edit_message_text.await_args.args[0])

    async def test_records_paginated_and_cancel(self):
        """翻页以当前身份读取；取消后旧确认无效。"""
        msg = message()
        await self.send(msg)
        confirm, _, cancel = buttons(msg.reply_text)
        await self.click(callback(cancel))
        await self.click(callback(confirm))
        self.submit.assert_not_awaited()
        self.listing.return_value = dict(PAGE, data=[dict(title="电影", status="rejected", reviewNote="重复")],
                                         totalPages=3, page=2)
        q = callback("submit:list:2")
        await self.click(q)
        self.listing.assert_awaited_with(201, 2)
        self.assertIn("重复", q.edit_message_text.await_args.args[0])
        self.assertIn("submit:list:3", buttons(q.edit_message_text))


class SubmissionClientTests(unittest.IsolatedAsyncioTestCase):
    async def test_points_query_contract(self):
        """积分列表使用内部认证，凭调用者身份查询，无额外会员参数。"""
        client = Obj(request=AsyncMock(return_value=httpx.Response(200, json={"data": [], "balance": 0})))
        with patch.object(api_client, "_client", client):
            self.assertEqual((await api_client.get_user_points(201, 3))["balance"], 0)
        call = client.request.await_args
        self.assertEqual(call.args[0], "GET")
        self.assertTrue(call.args[1].endswith("/api/v1/internal/telegram/points"))
        self.assertEqual(call.kwargs["params"], dict(telegramId=201, page=3, pageSize=5))
        self.assertIn("X-Internal-Secret", call.kwargs["headers"])
        self.assertIsNone(call.kwargs["json"])

    async def test_internal_contract_and_no_write_retries(self):
        """请求只走内部认证，写入超时不自动重放。"""
        client = Obj(request=AsyncMock(side_effect=[
            httpx.Response(200, json=PAGE), httpx.Response(403, json={"error":"请重新绑定"}), httpx.ReadTimeout("timeout")
        ]))
        with patch.object(api_client, "_client", client):
            self.assertEqual(await api_client.get_resource_submissions(201, 2), PAGE)
            payload = dict(telegramId=201, userId="member", shareText=SHARE, basePoints=10)
            self.assertEqual((await api_client.submit_resource(payload))["error"], "请重新绑定")
            with self.assertLogs(api_client.logger, level="WARNING") as logs:
                self.assertIsNone(await api_client.submit_resource(payload))
            self.assertNotIn("abcd", str(logs.output))
        get, post, _ = client.request.await_args_list
        self.assertEqual(get.kwargs["params"], dict(telegramId=201, page=2, pageSize=5))
        self.assertIsNone(get.kwargs["json"])
        self.assertTrue(get.args[1].endswith("/api/v1/internal/telegram/resource-submissions"))
        self.assertEqual(post.args[0], "POST")
        self.assertEqual(post.kwargs["json"], payload)
        self.assertIn("X-Internal-Secret", post.kwargs["headers"])
