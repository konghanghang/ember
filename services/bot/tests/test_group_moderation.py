import asyncio
import sys
import time
from datetime import datetime, timezone
import pytest
from types import SimpleNamespace
from unittest.mock import AsyncMock

_tg = sys.modules.get("telegram")
if _tg is not None:
    if not hasattr(_tg, "ChatMember"):
        class _ChatMember:
            ADMINISTRATOR = "administrator"
            OWNER = "creator"
            MEMBER = "member"
            RESTRICTED = "restricted"
            LEFT = "left"
            BANNED = "kicked"
        _tg.ChatMember = _ChatMember
    if not hasattr(_tg, "ChatPermissions"):
        class _ChatPermissions:
            def __init__(self, **kwargs):
                self.kwargs = kwargs
        _tg.ChatPermissions = _ChatPermissions
    if not hasattr(_tg, "WebAppInfo"):
        class _WebAppInfo:
            def __init__(self, url: str):
                self.url = url
        _tg.WebAppInfo = _WebAppInfo

from app.handlers import group_moderation_handler as mod
from app.runtime_settings import RuntimeSettings


def _make_settings(**overrides):
    defaults = dict(
        admin_chat_id=100,
        approval_admin_ids=(100,),
        group_chat_id=-100123456,
        notify_group_link="https://t.me/notify_channel",
        welcome_message_template="欢迎 {names}",
        mini_app_enabled=True,
        mini_app_url="https://ember.example.com",
        bot_username="ember_test_bot",
        group_verify_enabled=True,
        group_verify_skip_premium=False,
        turnstile_expected_hostname="ember.example.com",
    )
    defaults.update(overrides)
    return RuntimeSettings(**defaults)


@pytest.mark.parametrize("mini", [True, False])
def test_join_request_only_sends_private_verification(monkeypatch, mini):
    settings = _make_settings(mini_app_enabled=mini)
    monkeypatch.setattr(mod.runtime_settings_service, "get", AsyncMock(return_value=settings))
    request = SimpleNamespace(
        chat=SimpleNamespace(id=settings.group_chat_id), user_chat_id=2**40,
        from_user=SimpleNamespace(id=77, is_bot=False, is_premium=False, full_name="Test"),
        date=datetime.now(timezone.utc), api_kwargs={},
    )
    create = {"id": "v", "token": "fixture", "status": "join_delivering",
              "requireInitData": mini, "timeoutSeconds": 120}
    api = AsyncMock(side_effect=[create, {"status": "join_pending"}])
    monkeypatch.setattr(mod.api_client, "join_request", api)
    bot = SimpleNamespace(send_message=AsyncMock(return_value=SimpleNamespace(message_id=3)))
    asyncio.run(mod.handle_join_request(SimpleNamespace(chat_join_request=request, update_id=11), SimpleNamespace(bot=bot)))
    call = bot.send_message.await_args.kwargs
    assert call["chat_id"] == 2**40
    rows = call["reply_markup"].inline_keyboard
    if mini:
        assert len(rows) == 1 and rows[0][0].web_app.url.endswith("/verify-group?token=fixture")
    else:
        assert rows[0][0].url.endswith("/verify-group?token=fixture") and rows[1][0].callback_data == "gv:confirm:v"
    event, delivery = api.await_args_list
    assert event.args == ("create", {"chatId": settings.group_chat_id, "telegramUserId": 77, "updateId": 11,
                                    "requestedAt": int(request.date.timestamp()), "telegramUsername": "",
                                    "telegramDisplayName": "Test", "isPremium": False})
    assert delivery.args == ("delivery", {"id": "v", "telegramUserId": 77, "delivered": True, "privateMessageId": 3})


def test_join_request_isolation_duplicates_and_failed_delivery(monkeypatch, caplog):
    async def run():
        settings = _make_settings()
        monkeypatch.setattr(mod.runtime_settings_service, "get", AsyncMock(return_value=settings))
        api = AsyncMock()
        monkeypatch.setattr(mod.api_client, "join_request", api)
        bot = SimpleNamespace(send_message=AsyncMock(side_effect=RuntimeError("private-payload")))
        request = SimpleNamespace(chat=SimpleNamespace(id=-11), user_chat_id=78,
                                  from_user=SimpleNamespace(id=77, is_bot=False, is_premium=True),
                                  date=datetime.now(timezone.utc), api_kwargs={})
        update = SimpleNamespace(chat_join_request=request, update_id=13)
        context = SimpleNamespace(bot=bot)
        await mod.handle_join_request(update, context)
        request.chat.id = settings.group_chat_id
        request.api_kwargs["query_id"] = "private-payload"
        await mod.handle_join_request(update, context)
        api.assert_not_awaited()
        request.api_kwargs.clear()
        create = {"id": "v", "token": "fixture", "status": "join_delivering",
                  "requireInitData": True, "timeoutSeconds": 120}
        api.side_effect = [None, {"status": "join_approved"}, dict(create, duplicate=True),
                           create, {"status": "join_review"}, create, None]
        for _ in range(3):
            await mod.handle_join_request(update, context)
        bot.send_message.assert_not_awaited()
        assert api.await_args.args[1]["isPremium"] is True
        await mod.handle_join_request(update, context)
        request.date = datetime.fromtimestamp(time.time() - 301, timezone.utc)
        await mod.handle_join_request(update, context)
        bot.send_message.assert_awaited_once()
        assert [c.args[1] for c in api.await_args_list if c.args[0] == "delivery"] == [
            {"id": "v", "telegramUserId": 77, "delivered": False}
        ] * 2
        assert "private-payload" not in caplog.text

    asyncio.run(run())


def test_join_request_approval_checks_scope_and_action(monkeypatch):
    async def run():
        settings = _make_settings()
        get = AsyncMock(return_value=settings)
        monkeypatch.setattr(mod.runtime_settings_service, "get", get)
        check = AsyncMock(side_effect=[None, {}, {"allowed": False}, {"allowed": True}, {"allowed": True}])
        monkeypatch.setattr(mod.api_client, "join_request", check)
        bot = SimpleNamespace(approve_chat_join_request=AsyncMock(return_value=True),
                              decline_chat_join_request=AsyncMock(return_value=True))
        data = {"verificationId": "v", "chatId": settings.group_chat_id, "telegramUserId": 77, "action": "approve"}
        for override in ({"chatId": -11}, {"action": "ban"}, {"telegramUserId": True}, {"verificationId": ""}):
            assert not await mod.apply_join_request(bot, dict(data, **override))
        check.assert_not_awaited()
        for _ in range(3):
            assert not await mod.apply_join_request(bot, data)
        check.assert_awaited_with("check", data)
        assert await mod.apply_join_request(bot, data)
        assert await mod.apply_join_request(bot, dict(data, action="decline"))
        get.return_value = _make_settings(group_verify_enabled=False)
        assert not await mod.apply_join_request(bot, data)
        for call in (bot.approve_chat_join_request, bot.decline_chat_join_request):
            call.assert_awaited_once_with(chat_id=settings.group_chat_id, user_id=77)

    asyncio.run(run())


@pytest.mark.parametrize("via_link,actor", [(True, 11), (False, 12)])
def test_join_request_member_welcome_once_then_leave(monkeypatch, via_link, actor):
    async def run():
        settings = _make_settings()
        monkeypatch.setattr(mod.runtime_settings_service, "get", AsyncMock(return_value=settings))
        api = AsyncMock(side_effect=[{"skipVerification": True, "welcome": True},
                                     {"skipVerification": True, "welcome": False}, {}])
        monkeypatch.setattr(mod.api_client, "join_request", api)
        monkeypatch.setattr(mod.api_client, "resolve_group_verification", AsyncMock(return_value=None))
        welcome = AsyncMock()
        monkeypatch.setattr(mod, "_send_welcome_after_verify", welcome)
        bot = SimpleNamespace(id=12, restrict_chat_member=AsyncMock())
        target = SimpleNamespace(id=77, is_bot=False, full_name="Test")
        member = SimpleNamespace(
            chat=SimpleNamespace(id=settings.group_chat_id), date=datetime.now(timezone.utc),
            from_user=SimpleNamespace(id=actor), invite_link=SimpleNamespace(creates_join_request=via_link),
            old_chat_member=SimpleNamespace(status=mod.ChatMember.LEFT, user=target),
            new_chat_member=SimpleNamespace(status=mod.ChatMember.MEMBER, user=target),
        )
        update = SimpleNamespace(update_id=80, chat_member=member)
        for _ in range(2):
            await mod.handle_group_chat_member(update, SimpleNamespace(bot=bot))
        assert api.await_args.args == ("member", {
            "updateId": 80, "eventAt": int(member.date.timestamp()), "chatId": settings.group_chat_id,
            "telegramUserId": 77, "actorTelegramId": actor, "actorIsBot": actor == bot.id,
            "viaJoinRequest": via_link, "joined": True,
        })
        welcome.assert_awaited_once_with(bot, settings.group_chat_id, "Test")
        bot.restrict_chat_member.assert_not_awaited()
        member.old_chat_member, member.new_chat_member = member.new_chat_member, member.old_chat_member
        await mod.handle_group_chat_member(update, SimpleNamespace(bot=bot))
        assert api.await_args.args[1]["joined"] is False
        mod.api_client.resolve_group_verification.assert_awaited_once()

    asyncio.run(run())


def test_join_request_private_confirmation_uses_clicker_and_original_message(monkeypatch):
    async def run():
        api = AsyncMock(side_effect=[{"status": "join_pending"}, {"status": "join_approved"}, None])
        monkeypatch.setattr(mod.api_client, "join_request", api)
        query = SimpleNamespace(data="gv:confirm:v", from_user=SimpleNamespace(id=77), answer=AsyncMock(),
                                message=SimpleNamespace(chat=SimpleNamespace(type="supergroup"), message_id=91))
        update = SimpleNamespace(callback_query=query)
        await mod.handle_join_request_confirm(update, None)
        api.assert_not_awaited()
        query.message.chat.type = "private"
        await mod.handle_join_request_confirm(update, None)
        assert "先完成" in query.answer.await_args.args[0]
        await mod.handle_join_request_confirm(update, None)
        assert "已批准" in query.answer.await_args.args[0]
        api.assert_awaited_with("confirm", {"id": "v", "telegramUserId": 77, "privateMessageId": 91})
        query.from_user.id = 88
        await mod.handle_join_request_confirm(update, None)
        api.assert_awaited_with("confirm", {"id": "v", "telegramUserId": 88, "privateMessageId": 91})
        assert "已批准" not in query.answer.await_args.args[0]

    asyncio.run(run())


def test_parse_ban_duration_seconds():
    assert mod.parse_ban_duration_seconds("10m") == 600
    assert mod.parse_ban_duration_seconds("2h") == 7200
    assert mod.parse_ban_duration_seconds("7d") == 604800
    assert mod.parse_ban_duration_seconds("0d") is None
    assert mod.parse_ban_duration_seconds("spam") is None


def test_match_keyword_rule_modes():
    assert mod.match_keyword_rule("怎么续费", {"matchType": "exact", "pattern": "续费\n怎么续费"})
    assert not mod.match_keyword_rule("请问怎么续费", {"matchType": "exact", "pattern": "怎么续费"})
    assert mod.match_keyword_rule("请问怎么续费", {"matchType": "contains", "pattern": "续费"})
    assert mod.match_keyword_rule("求片 沙丘", {"matchType": "regex", "pattern": r"求片\s+.+"})
    assert not mod.match_keyword_rule("hello", {"matchType": "regex", "pattern": "[broken"})


def test_handle_group_keyword_message_replies_and_respects_cooldown(monkeypatch):
    async def run():
        cache = mod.KeywordRulesCache(ttl_seconds=60)
        monkeypatch.setattr(mod, "keyword_rules_cache", cache)
        monkeypatch.setattr(
            mod.runtime_settings_service,
            "get",
            AsyncMock(return_value=_make_settings()),
        )
        monkeypatch.setattr(
            mod.api_client,
            "list_keyword_rules",
            AsyncMock(
                return_value={
                    "data": [
                        {
                            "id": "rule_1",
                            "matchType": "contains",
                            "pattern": "续费",
                            "replyText": "请私聊使用 /buy",
                            "replyButtons": [{"text": "官网", "url": "https://ember.example.com"}],
                            "cooldownSeconds": 60,
                            "deleteAfterSeconds": 0,
                            "enabled": True,
                        }
                    ]
                }
            ),
        )

        def make_update(user_id: int, reply_text: AsyncMock) -> SimpleNamespace:
            return SimpleNamespace(
                message=SimpleNamespace(
                    chat_id=-100123456,
                    chat=SimpleNamespace(type="supergroup"),
                    from_user=SimpleNamespace(id=user_id, is_bot=False),
                    text="怎么续费啊",
                    reply_text=reply_text,
                )
            )

        first_reply = AsyncMock(return_value=SimpleNamespace(chat_id=-100123456, message_id=99))
        other_reply = AsyncMock(return_value=SimpleNamespace(chat_id=-100123456, message_id=100))
        context = SimpleNamespace(bot=SimpleNamespace())

        await mod.handle_group_keyword_message(make_update(55, first_reply), context)
        await mod.handle_group_keyword_message(make_update(55, first_reply), context)
        await mod.handle_group_keyword_message(make_update(66, other_reply), context)

        assert first_reply.await_count == 1
        assert "请私聊使用 /buy" in first_reply.await_args.args[0]
        assert other_reply.await_count == 1

    asyncio.run(run())


def test_keyword_cooldown_is_per_user_and_expires(monkeypatch):
    now = [1000.0]
    monkeypatch.setattr(mod.time, "monotonic", lambda: now[0])
    cache = mod.KeywordRulesCache(ttl_seconds=60)

    assert cache.allow_and_mark_cooldown(-100123456, 55, "rule_1", 60)
    assert not cache.allow_and_mark_cooldown(-100123456, 55, "rule_1", 60)
    assert cache.allow_and_mark_cooldown(-100123456, 66, "rule_1", 60)
    assert cache.allow_and_mark_cooldown(-100123456, 55, "rule_2", 60)

    now[0] += 60
    assert cache.allow_and_mark_cooldown(-100123456, 55, "rule_1", 60)
    assert set(cache._cooldowns) == {(-100123456, 55, "rule_1")}


def test_handle_group_keyword_message_auto_deletes_trigger_and_reply(monkeypatch):
    async def run():
        monkeypatch.setattr(mod, "keyword_rules_cache", mod.KeywordRulesCache(ttl_seconds=60))
        monkeypatch.setattr(
            mod.runtime_settings_service,
            "get",
            AsyncMock(return_value=_make_settings()),
        )
        monkeypatch.setattr(
            mod.api_client,
            "list_keyword_rules",
            AsyncMock(
                return_value={
                    "data": [
                        {
                            "id": "rule_1",
                            "matchType": "contains",
                            "pattern": "续费",
                            "replyText": "请私聊使用 /buy",
                            "cooldownSeconds": 0,
                            "deleteAfterSeconds": 30,
                            "enabled": True,
                        }
                    ]
                }
            ),
        )
        scheduled = []

        async def fake_delete_later(bot, chat_id, message_id, delay_seconds):
            scheduled.append((chat_id, message_id, delay_seconds))

        monkeypatch.setattr(mod, "_delete_later", fake_delete_later)

        update = SimpleNamespace(
            message=SimpleNamespace(
                chat_id=-100123456,
                message_id=42,
                chat=SimpleNamespace(type="supergroup"),
                from_user=SimpleNamespace(id=55, is_bot=False),
                text="怎么续费啊",
                reply_text=AsyncMock(return_value=SimpleNamespace(chat_id=-100123456, message_id=99)),
            )
        )

        await mod.handle_group_keyword_message(update, SimpleNamespace(bot=SimpleNamespace()))
        await asyncio.sleep(0)

        assert sorted(scheduled) == [(-100123456, 42, 30), (-100123456, 99, 30)]

    asyncio.run(run())


def _run_new_member_join(monkeypatch, *, skip_premium, user, status="member"):
    async def run():
        monkeypatch.setattr(mod.api_client, "join_request", AsyncMock(return_value=None))
        monkeypatch.setattr(
            mod.runtime_settings_service,
            "get",
            AsyncMock(return_value=_make_settings(group_verify_skip_premium=skip_premium)),
        )
        monkeypatch.setattr(mod, "_is_group_or_bot_admin", AsyncMock(return_value=False))
        welcome = AsyncMock()
        monkeypatch.setattr(mod, "_send_welcome_after_verify", welcome)
        create = AsyncMock(return_value=None)
        monkeypatch.setattr(mod.api_client, "create_group_verification", create)

        bot = SimpleNamespace(restrict_chat_member=AsyncMock())
        update = SimpleNamespace(
            update_id=50,
            chat_member=SimpleNamespace(
                date=datetime.now(timezone.utc),
                chat=SimpleNamespace(id=-100123456),
                from_user=user,
                old_chat_member=SimpleNamespace(status=mod.ChatMember.LEFT),
                new_chat_member=SimpleNamespace(status=status, user=user, is_member=True),
            )
        )
        await mod.handle_group_chat_member(update, SimpleNamespace(bot=bot))
        return bot.restrict_chat_member, create, welcome

    return asyncio.run(run())


def test_group_join_skips_verification_for_premium_when_enabled(monkeypatch):
    user = SimpleNamespace(id=77, is_bot=False, is_premium=True, full_name="Premium 用户", username="vip")

    restrict, create, welcome = _run_new_member_join(monkeypatch, skip_premium=True, user=user)

    restrict.assert_not_awaited()
    create.assert_not_awaited()
    welcome.assert_awaited_once()
    assert welcome.await_args.args[1:] == (-100123456, "Premium 用户")


def test_restricted_join_without_approval_evidence_still_verifies(monkeypatch):
    user = SimpleNamespace(id=77, is_bot=False, is_premium=False, full_name="Test", username="user")
    restrict, create, _ = _run_new_member_join(
        monkeypatch, skip_premium=False, user=user, status=mod.ChatMember.RESTRICTED,
    )
    assert restrict.await_args_list[0].kwargs["permissions"] is mod._muted_permissions
    create.assert_awaited_once()


def test_group_join_still_verifies_when_skip_disabled_or_not_premium(monkeypatch):
    cases = [
        (False, SimpleNamespace(id=77, is_bot=False, is_premium=True, full_name="A", username="")),
        (True, SimpleNamespace(id=78, is_bot=False, is_premium=False, full_name="B", username="")),
        (True, SimpleNamespace(id=79, is_bot=False, full_name="C", username="")),
    ]
    for skip_premium, user in cases:
        restrict, create, welcome = _run_new_member_join(monkeypatch, skip_premium=skip_premium, user=user)

        assert restrict.await_args_list[0].kwargs["permissions"] is mod._muted_permissions
        create.assert_awaited_once()
        assert create.await_args.kwargs['update_id'] == 50
        assert create.await_args.kwargs['event_at'] > 0
        welcome.assert_not_awaited()


def _run_new_member_join_with_failure(monkeypatch, *, created, send_message, attach_results=None):
    async def run():
        monkeypatch.setattr(mod.api_client, "join_request", AsyncMock(return_value={"skipVerification": False}))
        monkeypatch.setattr(mod.runtime_settings_service, "get", AsyncMock(return_value=_make_settings()))
        monkeypatch.setattr(mod, "_is_group_or_bot_admin", AsyncMock(return_value=False))
        monkeypatch.setattr(mod.api_client, "create_group_verification", AsyncMock(return_value=created))
        resolve = AsyncMock(return_value={"data": {"id": "ver_1", "updated": True}})
        monkeypatch.setattr(mod.api_client, "resolve_group_verification", resolve)
        attach = AsyncMock(return_value={"data": {"ok": True}}, side_effect=attach_results)
        monkeypatch.setattr(mod.api_client, "attach_group_verification_message", attach)

        user = SimpleNamespace(id=78, is_bot=False, is_premium=False, full_name="B", username="")
        bot = SimpleNamespace(restrict_chat_member=AsyncMock(), send_message=send_message)
        update = SimpleNamespace(
            update_id=51,
            chat_member=SimpleNamespace(
                date=datetime.now(timezone.utc),
                chat=SimpleNamespace(id=-100123456),
                from_user=user,
                old_chat_member=SimpleNamespace(status=mod.ChatMember.LEFT),
                new_chat_member=SimpleNamespace(status=mod.ChatMember.MEMBER, user=user),
            )
        )
        await mod.handle_group_chat_member(update, SimpleNamespace(bot=bot))
        return bot.restrict_chat_member, resolve, attach

    return asyncio.run(run())


def test_group_join_verification_uses_separate_row_above_moderation(monkeypatch):
    for username in ("ember_test_bot", ""):
        monkeypatch.setattr(mod, "_resolve_bot_username", AsyncMock(return_value=username))
        send = AsyncMock(return_value=SimpleNamespace(message_id=10))
        _run_new_member_join_with_failure(
            monkeypatch, created={"data": {"id": "v", "token": "tok"}}, send_message=send,
        )
        rows = send.await_args.kwargs["reply_markup"].inline_keyboard
        assert len(rows) == (2 if username else 1)
        assert [button.text for button in rows[-1]] == ["✅ 放行", "🚫 封禁"]
        assert [button.callback_data for button in rows[-1]] == ["gv:approve:v", "gv:ban:v"]
        if username:
            verify, = rows[0]
            assert verify.text == "🛡️ 人机验证"
            assert verify.url.endswith("?start=verify_tok")


@pytest.mark.parametrize("results", [
    [None, {"data": {"ok": True}}],
    [{"error": "failed"}, None],
    [RuntimeError("private"), RuntimeError("private")],
])
def test_group_join_retries_prompt_binding_once_without_releasing_member(monkeypatch, caplog, results):
    send = AsyncMock(return_value=SimpleNamespace(message_id=10))
    restrict, resolve, attach = _run_new_member_join_with_failure(
        monkeypatch, created={"data": {"id": "v", "token": "tok"}}, send_message=send, attach_results=results,
    )
    assert [call.args for call in attach.await_args_list] == [("v", 10), ("v", 10)]
    assert ("回填入群验证提示消息失败" in caplog.text) == (results[-1] != {"data": {"ok": True}})
    assert "private" not in caplog.text
    send.assert_awaited_once()
    restrict.assert_awaited_once()
    resolve.assert_not_awaited()


def test_group_join_restores_permissions_when_verification_create_fails(monkeypatch):
    send_message = AsyncMock()

    restrict, resolve, _ = _run_new_member_join_with_failure(monkeypatch, created=None, send_message=send_message)

    permissions = [call.kwargs["permissions"] for call in restrict.await_args_list]
    assert permissions == [mod._muted_permissions, mod._restored_permissions]
    assert restrict.await_args_list[1].kwargs["user_id"] == 78
    send_message.assert_not_awaited()
    resolve.assert_not_awaited()


def test_group_join_restores_permissions_and_closes_record_when_prompt_fails(monkeypatch):
    send_message = AsyncMock(side_effect=RuntimeError("telegram unavailable"))
    created = {"data": {"id": "ver_1", "token": "tok", "timeoutSeconds": 120}}

    restrict, resolve, attach = _run_new_member_join_with_failure(
        monkeypatch, created=created, send_message=send_message
    )

    permissions = [call.kwargs["permissions"] for call in restrict.await_args_list]
    assert permissions == [mod._muted_permissions, mod._restored_permissions]
    resolve.assert_awaited_once_with(status="manual_passed", verification_id="ver_1")
    attach.assert_not_awaited()


def test_handle_start_group_verify_rejects_other_user_and_sends_webapp_for_owner(monkeypatch):
    async def run():
        monkeypatch.setattr(
            mod.runtime_settings_service,
            "get",
            AsyncMock(return_value=_make_settings()),
        )
        monkeypatch.setattr(
            mod.api_client,
            "lookup_group_verification",
            AsyncMock(return_value={"data": {"id": "ver_1", "telegramUserId": 777, "status": "pending"}}),
        )

        other_reply = AsyncMock()
        other_update = SimpleNamespace(
            message=SimpleNamespace(from_user=SimpleNamespace(id=888), reply_text=other_reply)
        )
        await mod.handle_start_group_verify(other_update, SimpleNamespace(), "tok123")
        assert "仅限入群本人使用" in other_reply.await_args.args[0]

        owner_reply = AsyncMock()
        owner_update = SimpleNamespace(
            message=SimpleNamespace(from_user=SimpleNamespace(id=777), reply_text=owner_reply)
        )
        await mod.handle_start_group_verify(owner_update, SimpleNamespace(), "tok123")
        markup = owner_reply.await_args.kwargs["reply_markup"]
        button = markup.inline_keyboard[0][0]
        assert button.web_app is not None
        assert button.web_app.url == "https://ember.example.com/verify-group?token=tok123"
        mod.api_client.lookup_group_verification.return_value = {
            "data": {"telegramUserId": 777, "status": "join_pending", "source": "join_request"}
        }
        await mod.handle_start_group_verify(owner_update, SimpleNamespace(), "tok123")
        assert "reply_markup" not in owner_reply.await_args.kwargs

    asyncio.run(run())


def test_handle_ban_and_unban_protect_admins_and_execute_api(monkeypatch):
    async def run():
        monkeypatch.setattr(
            mod.runtime_settings_service,
            "get",
            AsyncMock(return_value=_make_settings()),
        )
        record_ban_mock = AsyncMock(return_value={"data": {"id": "ban_1"}})
        unban_record_mock = AsyncMock(return_value={"data": {"id": "ban_1"}})
        monkeypatch.setattr(mod.api_client, "record_group_ban", record_ban_mock)
        monkeypatch.setattr(mod.api_client, "mark_group_unbanned", unban_record_mock)

        bot = SimpleNamespace(
            id=999,
            get_chat_member=AsyncMock(return_value=SimpleNamespace(status="member")),
            ban_chat_member=AsyncMock(),
            unban_chat_member=AsyncMock(),
            delete_message=AsyncMock(),
        )

        # 封禁普通成员
        reply_text = AsyncMock(return_value=SimpleNamespace(chat_id=-100123456, message_id=201))
        ban_update = SimpleNamespace(
            message=SimpleNamespace(
                chat_id=-100123456,
                message_id=200,
                chat=SimpleNamespace(type="supergroup"),
                from_user=SimpleNamespace(id=100, full_name="Admin"),
                reply_to_message=SimpleNamespace(
                    message_id=199,
                    from_user=SimpleNamespace(id=300, username="spammer", full_name="Spammer"),
                ),
                reply_text=reply_text,
            )
        )
        await mod.handle_ban_command(ban_update, SimpleNamespace(bot=bot, args=["7d", "发广告"]))
        bot.ban_chat_member.assert_awaited_once()
        bot.delete_message.assert_awaited_once_with(chat_id=-100123456, message_id=199)
        record_ban_mock.assert_awaited_once()

        # 解封使用 only_if_banned=True
        unban_reply = AsyncMock(return_value=SimpleNamespace(chat_id=-100123456, message_id=203))
        unban_update = SimpleNamespace(
            message=SimpleNamespace(
                chat_id=-100123456,
                message_id=202,
                chat=SimpleNamespace(type="supergroup"),
                from_user=SimpleNamespace(id=100, full_name="Admin"),
                reply_to_message=None,
                reply_text=unban_reply,
            )
        )
        await mod.handle_unban_command(unban_update, SimpleNamespace(bot=bot, args=["300"]))
        bot.unban_chat_member.assert_awaited_once_with(
            chat_id=-100123456,
            user_id=300,
            only_if_banned=True,
        )
        unban_record_mock.assert_awaited_once()

    asyncio.run(run())


def _run_quick_unban(monkeypatch, *, unban_side_effect=None):
    async def run():
        monkeypatch.setattr(mod.api_client, "report_group_action_failure", AsyncMock())
        calls: list[str] = []
        lookup = AsyncMock(
            side_effect=lambda ban_id: calls.append("lookup") or {"data": {"id": ban_id, "telegramUserId": 4242}}
        )
        mark = AsyncMock(side_effect=lambda **kwargs: calls.append("mark") or {"data": {"id": kwargs["ban_id"]}})
        monkeypatch.setattr(mod.api_client, "lookup_group_ban", lookup, raising=False)
        monkeypatch.setattr(mod.api_client, "mark_group_unbanned", mark)
        monkeypatch.setattr(mod, "_is_group_or_bot_admin", AsyncMock(return_value=True))

        async def unban(**kwargs):
            calls.append("telegram")
            if unban_side_effect is not None:
                raise unban_side_effect

        bot = SimpleNamespace(unban_chat_member=AsyncMock(side_effect=unban))
        query = SimpleNamespace(
            data=f"{mod.GROUP_BAN_UNBAN_PREFIX}ban_1",
            from_user=SimpleNamespace(id=1, full_name="Admin", username="admin"),
            message=SimpleNamespace(chat_id=-100123456),
            answer=AsyncMock(),
            edit_message_text=AsyncMock(),
        )
        await mod.handle_group_ban_unban_callback(SimpleNamespace(callback_query=query), SimpleNamespace(bot=bot))
        return calls, bot, query, mark

    return asyncio.run(run())


def test_operator_verification_rechecks_actor_and_reports_telegram_failure(monkeypatch):
    async def run():
        actor, target = 500, 555
        monkeypatch.setattr(mod, "_is_group_or_bot_admin", AsyncMock(return_value=False))
        monkeypatch.setattr(mod.runtime_settings_service, "get", AsyncMock(return_value=_make_settings()))
        monkeypatch.setattr(mod.api_client, "operator_permissions", AsyncMock(return_value={"telegram.ban.manage"}))
        resolve = AsyncMock(return_value={"data": {"telegramUserId": target, "updated": True}})
        report = AsyncMock()
        monkeypatch.setattr(mod.api_client, "resolve_group_verification", resolve)
        monkeypatch.setattr(mod.api_client, "report_group_action_failure", report)
        query = SimpleNamespace(
            data=f"{mod.GROUP_VERIFY_APPROVE_PREFIX}v",
            message=SimpleNamespace(chat_id=-100123456, message_id=9, delete=AsyncMock()),
            from_user=SimpleNamespace(id=actor), answer=AsyncMock(),
        )
        bot = SimpleNamespace(restrict_chat_member=AsyncMock(side_effect=RuntimeError("permission denied")))
        await mod.handle_group_verify_approve_callback(SimpleNamespace(callback_query=query), SimpleNamespace(bot=bot))
        resolve.assert_awaited_once_with(
            status="manual_passed", verification_id="v", resolved_by_telegram_id=actor, operator_only=True,
            chat_id=-100123456, prompt_message_id=9,
        )
        report.assert_awaited_once_with(actor, target, "verify")
        resolve.return_value["data"]["updated"] = False
        await mod.handle_group_verify_approve_callback(SimpleNamespace(callback_query=query), SimpleNamespace(bot=bot))
        bot.restrict_chat_member.assert_awaited_once()
        query.message.delete.assert_awaited_once()

    asyncio.run(run())


def test_verify_ban_rechecks_actor_message_and_timeout(monkeypatch):
    async def run():
        group = _make_settings().group_chat_id
        monkeypatch.setattr(mod, "_ban_confirmations", {})
        monkeypatch.setattr(mod.runtime_settings_service, "get", AsyncMock(return_value=_make_settings()))
        monkeypatch.setattr(mod, "_is_group_or_bot_admin", AsyncMock(return_value=False))
        permissions = AsyncMock(return_value={"telegram.ban.manage"})
        monkeypatch.setattr(mod.api_client, "operator_permissions", permissions)
        monkeypatch.setattr(mod.api_client, "report_action_denied", AsyncMock())
        ban = AsyncMock(return_value={"data": {"updated": True}})
        monkeypatch.setattr(mod.api_client, "ban_group_verification", ban)
        now = 1
        monkeypatch.setattr(mod, "time", SimpleNamespace(monotonic=lambda: now))
        message = SimpleNamespace(chat_id=group, message_id=9, delete=AsyncMock())

        async def click(query_id, actor=11):
            query = SimpleNamespace(
                id=query_id, data="gv:ban:v", message=message, answer=AsyncMock(),
                from_user=SimpleNamespace(id=actor, full_name="Op"),
            )
            await mod.handle_group_verify_ban_callback(SimpleNamespace(callback_query=query), SimpleNamespace(bot=None))
            return query.answer.await_args.args[0]

        assert "10 秒" in await click("a")
        await click("a")
        await click("b", 12)
        message.message_id = 10
        await click("c")
        message.message_id = 9
        now += 11
        assert "10 秒" in await click("d")
        permissions.return_value = set()
        await click("e")
        mod.api_client.report_action_denied.assert_awaited_once_with(11, "telegram.verification.ban")
        permissions.return_value = {"telegram.ban.manage"}
        assert "10 秒" in await click("f")
        ban.assert_not_awaited()
        await click("g")
        ban.assert_awaited_once_with(verification_id="v", chat_id=group, prompt_message_id=9,
                                     admin_telegram_id=11, operator_only=True, operator_name="Op")
        message.delete.assert_awaited_once()
        for status in (409, 403, 502):
            ban.return_value = {"status": status}
            await click(f"first-{status}")
            assert "已永久封禁" not in await click(f"second-{status}")
        message.delete.assert_awaited_once()
        message.chat_id = -7
        await click("x")
        await click("y")
        assert ban.await_count == 4

    asyncio.run(run())


def test_verify_ban_callback_protects_admins_and_absent_members(monkeypatch):
    async def run():
        group = _make_settings().group_chat_id
        monkeypatch.setattr(mod.runtime_settings_service, "get", AsyncMock(return_value=_make_settings()))
        bot = SimpleNamespace(id=7, get_chat_member=AsyncMock(), ban_chat_member=AsyncMock(return_value=True))
        payload = {"chatId": group, "telegramUserId": 11}
        for invalid in ({"chatId": -9}, {"telegramUserId": 7}):
            assert not await mod.apply_group_verify_ban(bot, payload | invalid)
        bot.get_chat_member.assert_not_awaited()
        for status in ("administrator", "creator", "left", "kicked", "restricted"):
            bot.get_chat_member.return_value = SimpleNamespace(status=status, is_member=False)
            assert not await mod.apply_group_verify_ban(bot, payload)
        bot.get_chat_member.side_effect = RuntimeError()
        with pytest.raises(RuntimeError):
            await mod.apply_group_verify_ban(bot, payload)
        bot.ban_chat_member.assert_not_awaited()
        bot.get_chat_member.side_effect = None
        bot.get_chat_member.return_value = SimpleNamespace(status="restricted", is_member=True)
        assert await mod.apply_group_verify_ban(bot, payload)
        bot.ban_chat_member.assert_awaited_once_with(chat_id=group, user_id=11)

    asyncio.run(run())


@pytest.mark.parametrize(("action", "seconds"), [("kick", 0), ("ban", 300), ("ban", 0)])
def test_expired_verification_preserves_existing_ban_and_retries_lookup_failure(action, seconds):
    async def run():
        bot = SimpleNamespace(get_chat_member=AsyncMock(), ban_chat_member=AsyncMock(),
                              unban_chat_member=AsyncMock(), delete_message=AsyncMock())
        data = {"chatId": -7, "telegramUserId": 11, "action": action, "banSeconds": seconds, "promptMessageId": 8}
        bot.get_chat_member.side_effect = RuntimeError()
        with pytest.raises(RuntimeError):
            await mod.apply_group_verify_expire(bot, data)
        bot.delete_message.assert_not_awaited()
        bot.get_chat_member.side_effect = None
        bot.get_chat_member.return_value = SimpleNamespace(status=mod.ChatMember.BANNED)
        assert await mod.apply_group_verify_expire(bot, data) is True
        bot.ban_chat_member.assert_not_awaited()
        bot.unban_chat_member.assert_not_awaited()
        bot.delete_message.assert_awaited_once_with(chat_id=-7, message_id=8)
        bot.get_chat_member.return_value = SimpleNamespace(status=mod.ChatMember.RESTRICTED)
        assert await mod.apply_group_verify_expire(bot, data) is False
        bot.ban_chat_member.assert_awaited_once()
        assert bot.unban_chat_member.await_count == int(action == "kick")
        until = bot.ban_chat_member.await_args.kwargs["until_date"]
        if action == "kick" or seconds:
            assert abs(until.timestamp() - mod.time.time() - (seconds or 60)) < 2
        else:
            assert until is None

    asyncio.run(run())


def test_quick_unban_marks_record_only_after_telegram_unban_succeeds(monkeypatch):
    calls, bot, query, mark = _run_quick_unban(monkeypatch)

    assert calls == ["lookup", "telegram", "mark"]
    assert bot.unban_chat_member.await_args.kwargs["user_id"] == 4242
    assert mark.await_args.kwargs["ban_id"] == "ban_1"
    query.answer.assert_awaited_once_with("已解除封禁")


def test_quick_unban_keeps_record_active_when_telegram_unban_fails(monkeypatch):
    calls, _, query, mark = _run_quick_unban(monkeypatch, unban_side_effect=RuntimeError("not enough rights"))

    assert calls == ["lookup", "telegram"]
    mark.assert_not_awaited()
    query.answer.assert_awaited_once_with("解封失败，请检查 Bot 权限", show_alert=True)
    query.edit_message_text.assert_not_awaited()


def test_anonymous_group_commands_require_current_group_and_protect_targets(monkeypatch):
    async def run():
        group = _make_settings().group_chat_id
        anonymous = 1087968824
        monkeypatch.setattr(mod.runtime_settings_service, "get", AsyncMock(return_value=_make_settings()))
        monkeypatch.setattr(mod, "_is_group_or_bot_admin", AsyncMock(return_value=False))
        monkeypatch.setattr(mod.api_client, "operator_permissions", AsyncMock(return_value=set()))
        for method in ("record_group_ban", "mark_group_unbanned", "report_action_denied"):
            monkeypatch.setattr(mod.api_client, method, AsyncMock(return_value={}))
        bot = SimpleNamespace(
            id=999, get_chat_member=AsyncMock(return_value=SimpleNamespace(status="member")),
            ban_chat_member=AsyncMock(), unban_chat_member=AsyncMock(), delete_message=AsyncMock(),
        )
        message = SimpleNamespace(
            chat_id=group, chat=SimpleNamespace(type="supergroup"), message_id=20,
            from_user=SimpleNamespace(id=anonymous, full_name="Group"),
            sender_chat=SimpleNamespace(id=group, type="supergroup"), reply_to_message=None,
            reply_text=AsyncMock(return_value=SimpleNamespace(chat_id=group, message_id=21)),
        )
        update = SimpleNamespace(message=message)
        context = SimpleNamespace(bot=bot, args=["300"])
        await mod.handle_ban_command(update, context)
        await mod.handle_unban_command(update, context)
        bot.ban_chat_member.assert_awaited_once_with(chat_id=group, user_id=300, until_date=None)
        bot.unban_chat_member.assert_awaited_once_with(chat_id=group, user_id=300, only_if_banned=True)
        ban = mod.api_client.record_group_ban.await_args.kwargs
        unban = mod.api_client.mark_group_unbanned.await_args.kwargs
        assert ban["operator_name"] == unban["unbanned_by"] == "群匿名管理员"
        assert ban["operator_telegram_id"] == unban["admin_telegram_id"] == anonymous
        assert ban["operator_only"] is unban["operator_only"] is False

        bot.get_chat_member.return_value = SimpleNamespace(status="administrator")
        await mod.handle_ban_command(update, context)
        assert "不能封禁" in message.reply_text.await_args.args[0]
        bot.get_chat_member.return_value = SimpleNamespace(status="member")

        # 代发消息不得回退到个人权限，匿名占位账号也不能单独授权。
        mod._is_group_or_bot_admin.return_value = True
        for actor, sender in (
            (136817688, SimpleNamespace(id=-200, type="channel")),
            (anonymous, SimpleNamespace(id=-201, type="supergroup")),
            (anonymous, None),
        ):
            message.from_user.id = actor
            message.sender_chat = sender
            await mod.handle_ban_command(update, context)
            await mod.handle_unban_command(update, context)
        assert mod.api_client.report_action_denied.await_count == 7
        bot.ban_chat_member.assert_awaited_once()
        bot.unban_chat_member.assert_awaited_once()
        mod._is_group_or_bot_admin.assert_not_awaited()
        mod.api_client.operator_permissions.assert_not_awaited()

    asyncio.run(run())


def test_ban_permission_uses_group_admin_status_for_non_config_admin(monkeypatch):
    async def run():
        monkeypatch.setattr(mod.api_client, "operator_permissions", AsyncMock(return_value=set()))
        monkeypatch.setattr(mod.api_client, "report_action_denied", AsyncMock())
        monkeypatch.setattr(
            mod.runtime_settings_service,
            "get",
            AsyncMock(return_value=_make_settings()),
        )
        monkeypatch.setattr(mod.api_client, "record_group_ban", AsyncMock(return_value={"data": {"id": "ban_1"}}))

        statuses = {500: "administrator", 600: "member", 300: "member"}

        async def get_chat_member(chat_id, user_id):
            return SimpleNamespace(status=statuses[user_id])

        bot = SimpleNamespace(
            id=999,
            get_chat_member=AsyncMock(side_effect=get_chat_member),
            ban_chat_member=AsyncMock(),
            delete_message=AsyncMock(),
        )

        def make_update(operator_id, reply_text):
            return SimpleNamespace(
                message=SimpleNamespace(
                    chat_id=-100123456,
                    message_id=200,
                    chat=SimpleNamespace(type="supergroup"),
                    from_user=SimpleNamespace(id=operator_id, full_name="Operator"),
                    reply_to_message=SimpleNamespace(
                        message_id=199,
                        from_user=SimpleNamespace(id=300, username="spammer", full_name="Spammer"),
                    ),
                    reply_text=reply_text,
                )
            )

        # 普通群成员被拒绝且不触发封禁
        member_reply = AsyncMock()
        await mod.handle_ban_command(make_update(600, member_reply), SimpleNamespace(bot=bot, args=[]))
        assert "仅群管理员" in member_reply.await_args.args[0]
        bot.ban_chat_member.assert_not_awaited()

        # 非配置管理员的群管理员可以封禁
        admin_reply = AsyncMock(return_value=SimpleNamespace(chat_id=-100123456, message_id=201))
        await mod.handle_ban_command(make_update(500, admin_reply), SimpleNamespace(bot=bot, args=[]))
        bot.ban_chat_member.assert_awaited_once()

        # 运营授权必须覆盖实际目标，不能沿用另一次查询的权限。
        permissions = AsyncMock(side_effect=[set(), {"telegram.ban.manage"}])
        monkeypatch.setattr(mod.api_client, "operator_permissions", permissions)
        await mod.handle_ban_command(make_update(600, member_reply), SimpleNamespace(bot=bot, args=[]))
        bot.ban_chat_member.assert_awaited_once()
        await mod.handle_ban_command(make_update(600, admin_reply), SimpleNamespace(bot=bot, args=[]))
        permissions.assert_awaited_with(600, 300)
        assert bot.ban_chat_member.await_count == 2
        assert "300" not in admin_reply.await_args.args[0]
        assert mod.api_client.record_group_ban.await_args.kwargs["operator_only"] is True

    asyncio.run(run())
