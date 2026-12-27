import asyncio
import logging
import time
from typing import Any, Literal, Optional
from urllib.parse import quote

import httpx

from app import trace
from app.config import API_URL, INTERNAL_API_SECRET

logger = logging.getLogger(__name__)

_DEFAULT_TIMEOUT = 10.0
_SETTING_TIMEOUT = 5.0
_INTERNAL_HEADERS = {"X-Internal-Secret": INTERNAL_API_SECRET}
_client: httpx.AsyncClient | None = None

_GET_RETRY_DELAYS = (0.5, 1.5)  # 最多重试 2 次，指数退避


async def init() -> None:
    global _client

    if _client is not None:
        return

    try:
        _client = httpx.AsyncClient(
            limits=httpx.Limits(max_keepalive_connections=10, max_connections=20),
            timeout=httpx.Timeout(10.0, connect=5.0),
        )
    except Exception:
        logger.exception("初始化 Bot API HTTP client 失败")
        raise


async def close() -> None:
    global _client

    client = _client
    _client = None
    if client is None:
        return

    try:
        await client.aclose()
    except Exception as err:
        logger.warning("关闭 Bot API HTTP client 失败 errorType=%s", type(err).__name__)


def _get_client() -> httpx.AsyncClient:
    if _client is None:
        raise RuntimeError("Bot API HTTP client 尚未初始化")
    return _client


def _log_request_issue(
    endpoint: str,
    method: str,
    *,
    elapsed_ms: int,
    error: Exception,
    status_code: int | None = None,
    **fields: Any,
) -> None:
    context = " ".join(
        f"{key}={value}" for key, value in fields.items() if value is not None and value != ""
    )
    logger.warning(
        "Bot API 请求异常 endpoint=%s method=%s status=%s elapsedMs=%d errorType=%s %s",
        endpoint,
        method,
        status_code if status_code is not None else "-",
        elapsed_ms,
        type(error).__name__,
        context,
    )


def _with_trace_header(headers: dict[str, str] | None) -> dict[str, str] | None:
    """把当前 traceId 作为 X-Request-Id 合并进请求头，不修改也不覆盖调用方传入的头。

    当前上下文没有 traceId（启动期、后台循环）时不发送，由 API 自行生成。
    """
    trace_id = trace.get_trace_id()
    if trace_id is None:
        return headers
    merged = dict(headers or {})
    if not any(name.lower() == trace.TRACE_HEADER.lower() for name in merged):
        merged[trace.TRACE_HEADER] = trace_id
    return merged


async def _request(
    endpoint: str,
    method: str,
    url: str,
    *,
    timeout: float,
    headers: dict[str, str] | None = None,
    json: dict[str, Any] | None = None,
    params: dict[str, Any] | None = None,
    log_fields: dict[str, Any] | None = None,
) -> tuple[httpx.Response | None, int]:
    start = time.monotonic()
    context = log_fields or {}
    headers = _with_trace_header(headers)

    # 幂等 GET 操作支持最多 2 次重试（指数退避 0.5s / 1.5s）；写操作不重试
    is_get = method.upper() == "GET"
    delays = _GET_RETRY_DELAYS if is_get else ()

    for attempt, _delay in enumerate((*delays, None)):
        if attempt > 0:
            await asyncio.sleep(delays[attempt - 1])

        try:
            response = await _get_client().request(
                method,
                url,
                headers=headers,
                json=json,
                params=params,
                timeout=timeout,
            )
        except Exception as err:
            if _delay is None or not is_get:
                elapsed_ms = int((time.monotonic() - start) * 1000)
                _log_request_issue(endpoint, method, elapsed_ms=elapsed_ms, error=err, **context)
                return None, elapsed_ms
            logger.warning(
                "Bot API GET 请求失败，%.1fs 后重试 endpoint=%s attempt=%d errorType=%s",
                _delay, endpoint, attempt + 1, type(err).__name__,
            )
            continue

        elapsed_ms = int((time.monotonic() - start) * 1000)
        if response.status_code >= 500:
            http_error = httpx.HTTPStatusError(
                "upstream server error",
                request=response.request,
                response=response,
            )
            _log_request_issue(
                endpoint,
                method,
                elapsed_ms=elapsed_ms,
                error=http_error,
                status_code=response.status_code,
                **context,
            )
            if is_get and _delay is not None:
                logger.warning(
                    "Bot API GET 收到 5xx，%.1fs 后重试 endpoint=%s attempt=%d status=%d",
                    _delay, endpoint, attempt + 1, response.status_code,
                )
                continue

        return response, elapsed_ms

    # 不会到达这里，但让类型检查满意
    elapsed_ms = int((time.monotonic() - start) * 1000)
    return None, elapsed_ms


def _load_json(
    response: httpx.Response,
    endpoint: str,
    method: str,
    *,
    elapsed_ms: int,
    **fields: Any,
) -> dict[str, Any] | None:
    try:
        payload = response.json()
    except Exception as err:
        _log_request_issue(
            endpoint,
            method,
            elapsed_ms=elapsed_ms,
            error=err,
            status_code=response.status_code,
            **fields,
        )
        return None

    if not isinstance(payload, dict):
        _log_request_issue(
            endpoint,
            method,
            elapsed_ms=elapsed_ms,
            error=TypeError("response payload is not an object"),
            status_code=response.status_code,
            **fields,
        )
        return None

    return payload


async def _call_subscription_action(
    subscription_id: str,
    action: str,
    admin_telegram_id: int,
    payload: dict[str, Any] | None = None,
) -> dict[str, Any] | None:
    endpoint = f"subscription_{action}"
    url = f"{API_URL}/api/v1/internal/subscriptions/{subscription_id}/{action}"
    response, elapsed_ms = await _request(
        endpoint,
        "PUT",
        url,
        timeout=_DEFAULT_TIMEOUT,
        headers=_INTERNAL_HEADERS,
        json=payload,
        params={"adminTelegramId": admin_telegram_id},
        log_fields={"subscriptionId": subscription_id},
    )
    if response is None:
        return None
    if response.status_code == 200:
        return {"ok": True}
    # 4xx 透传业务错误字段给调用方
    if 400 <= response.status_code < 500:
        data = _load_json(response, endpoint, "PUT", elapsed_ms=elapsed_ms, subscriptionId=subscription_id)
        error_msg = (data.get("error", "操作失败") if data else "操作失败")
        return {"error": error_msg, "status": response.status_code}
    # 5xx fallback
    return {"error": "操作失败，请重试", "status": response.status_code}


async def approve_subscription(subscription_id: str, admin_telegram_id: int) -> dict[str, Any] | None:
    return await _call_subscription_action(subscription_id, "approve", admin_telegram_id)


async def reject_subscription(subscription_id: str, reason: str, admin_telegram_id: int) -> dict[str, Any] | None:
    return await _call_subscription_action(
        subscription_id,
        "reject",
        admin_telegram_id,
        payload={"reason": reason},
    )


async def verify_telegram_bind(telegram_id: int, code: str) -> Optional[dict]:
    endpoint = "verify_telegram_bind"
    url = f"{API_URL}/api/v1/internal/telegram/bind"
    response, elapsed_ms = await _request(
        endpoint,
        "POST",
        url,
        timeout=_DEFAULT_TIMEOUT,
        headers=_INTERNAL_HEADERS,
        json={"telegramId": telegram_id, "code": code},
        log_fields={"telegramId": telegram_id},
    )
    if response is None:
        return None

    payload = _load_json(
        response,
        endpoint,
        "POST",
        elapsed_ms=elapsed_ms,
        telegramId=telegram_id,
    )
    if payload is None:
        return None
    if response.status_code == 200:
        return payload
    return {"error": payload.get("error", "绑定失败")}


async def get_account_info(telegram_id: int) -> Optional[dict]:
    endpoint = "get_account_info"
    url = f"{API_URL}/api/v1/internal/telegram/info"
    response, elapsed_ms = await _request(
        endpoint,
        "POST",
        url,
        timeout=_DEFAULT_TIMEOUT,
        headers=_INTERNAL_HEADERS,
        json={"telegramId": telegram_id},
        log_fields={"telegramId": telegram_id},
    )
    if response is None:
        return None

    payload = _load_json(
        response,
        endpoint,
        "POST",
        elapsed_ms=elapsed_ms,
        telegramId=telegram_id,
    )
    if payload is None:
        return None
    if response.status_code == 200:
        return payload
    return {"error": payload.get("error", "查询失败"), "status": response.status_code}


async def get_media_stats() -> Optional[dict]:
    endpoint = "get_media_stats"
    url = f"{API_URL}/api/v1/internal/media/stats"
    response, elapsed_ms = await _request(
        endpoint,
        "GET",
        url,
        timeout=_DEFAULT_TIMEOUT,
        headers=_INTERNAL_HEADERS,
    )
    if response is None:
        return None

    payload = _load_json(
        response,
        endpoint,
        "GET",
        elapsed_ms=elapsed_ms,
    )
    if payload is None:
        return None
    if response.status_code == 200:
        return payload
    return {"error": payload.get("error", "查询媒体库统计失败"), "status": response.status_code}


async def redeem_by_telegram(telegram_id: int, code: str) -> Optional[dict]:
    endpoint = "redeem_by_telegram"
    url = f"{API_URL}/api/v1/internal/telegram/redeem"
    response, elapsed_ms = await _request(
        endpoint,
        "POST",
        url,
        timeout=_DEFAULT_TIMEOUT,
        headers=_INTERNAL_HEADERS,
        json={"telegramId": telegram_id, "code": code},
        log_fields={"telegramId": telegram_id},
    )
    if response is None:
        return None

    payload = _load_json(
        response,
        endpoint,
        "POST",
        elapsed_ms=elapsed_ms,
        telegramId=telegram_id,
    )
    if payload is None:
        return None
    if response.status_code == 200:
        return payload
    return {"error": payload.get("error", "兑换失败")}


async def reset_password_by_telegram(telegram_id: int, new_password: str) -> Optional[dict]:
    """通过 Telegram 身份重置密码"""
    endpoint = "reset_password_by_telegram"
    url = f"{API_URL}/api/v1/internal/telegram/reset-password"
    response, elapsed_ms = await _request(
        endpoint,
        "POST",
        url,
        timeout=_DEFAULT_TIMEOUT,
        headers=_INTERNAL_HEADERS,
        json={"telegramId": telegram_id, "newPassword": new_password},
        log_fields={"telegramId": telegram_id},
    )
    if response is None:
        return None

    payload = _load_json(
        response,
        endpoint,
        "POST",
        elapsed_ms=elapsed_ms,
        telegramId=telegram_id,
    )
    if payload is None:
        return None
    if response.status_code == 200:
        return payload
    return {"error": payload.get("error", "密码重置失败")}


async def get_media_library_settings(telegram_id: int) -> Optional[dict]:
    """查询 Telegram 绑定用户当前媒体库显示设置，返回后端完整 DTO。"""
    endpoint = "get_media_library_settings"
    url = f"{API_URL}/api/v1/internal/telegram/media-libraries"
    response, elapsed_ms = await _request(
        endpoint,
        "POST",
        url,
        timeout=_DEFAULT_TIMEOUT,
        headers=_INTERNAL_HEADERS,
        json={"telegramId": telegram_id},
        log_fields={"telegramId": telegram_id},
    )
    if response is None:
        return None

    payload = _load_json(
        response,
        endpoint,
        "POST",
        elapsed_ms=elapsed_ms,
        telegramId=telegram_id,
    )
    if payload is None:
        return None
    if response.status_code == 200:
        return payload
    return {"error": payload.get("error", "查询媒体库设置失败"), "status": response.status_code}


async def toggle_media_library(telegram_id: int, library_id: str) -> Optional[dict]:
    """切换单个媒体库显示状态，由 Go API 校验绑定关系和分组模板范围。"""
    endpoint = "toggle_media_library"
    encoded_library_id = quote(library_id, safe="")
    url = f"{API_URL}/api/v1/internal/telegram/media-libraries/{encoded_library_id}/toggle"
    response, elapsed_ms = await _request(
        endpoint,
        "PUT",
        url,
        timeout=_DEFAULT_TIMEOUT,
        headers=_INTERNAL_HEADERS,
        json={"telegramId": telegram_id},
        log_fields={"telegramId": telegram_id, "libraryId": library_id},
    )
    if response is None:
        return None

    payload = _load_json(
        response,
        endpoint,
        "PUT",
        elapsed_ms=elapsed_ms,
        telegramId=telegram_id,
        libraryId=library_id,
    )
    if payload is None:
        return None
    if response.status_code == 200:
        return payload
    return {"error": payload.get("error", "切换媒体库失败"), "status": response.status_code}


async def reset_media_library_preferences(telegram_id: int) -> Optional[dict]:
    """清除 Telegram 绑定用户的媒体库自定义偏好，恢复所属分组默认模板。"""
    endpoint = "reset_media_library_preferences"
    url = f"{API_URL}/api/v1/internal/telegram/media-libraries/preferences"
    response, elapsed_ms = await _request(
        endpoint,
        "DELETE",
        url,
        timeout=_DEFAULT_TIMEOUT,
        headers=_INTERNAL_HEADERS,
        json={"telegramId": telegram_id},
        log_fields={"telegramId": telegram_id},
    )
    if response is None:
        return None

    payload = _load_json(
        response,
        endpoint,
        "DELETE",
        elapsed_ms=elapsed_ms,
        telegramId=telegram_id,
    )
    if payload is None:
        return None
    if response.status_code == 200:
        return payload
    return {"error": payload.get("error", "恢复分组默认失败"), "status": response.status_code}


async def get_media_library_order(telegram_id: int) -> Optional[dict]:
    """查询 Telegram 绑定用户当前首页媒体库顺序，返回后端完整 DTO。"""
    endpoint = "get_media_library_order"
    url = f"{API_URL}/api/v1/internal/telegram/media-libraries/order"
    response, elapsed_ms = await _request(
        endpoint,
        "POST",
        url,
        timeout=_DEFAULT_TIMEOUT,
        headers=_INTERNAL_HEADERS,
        json={"telegramId": telegram_id},
        log_fields={"telegramId": telegram_id},
    )
    if response is None:
        return None

    payload = _load_json(
        response,
        endpoint,
        "POST",
        elapsed_ms=elapsed_ms,
        telegramId=telegram_id,
    )
    if payload is None:
        return None
    if response.status_code == 200:
        return payload
    return {"error": payload.get("error", "查询媒体库顺序失败"), "status": response.status_code}


async def update_media_library_order(telegram_id: int, library_ids: list[str]) -> Optional[dict]:
    """按完整库 ID 列表覆盖写入首页媒体库顺序，集合校验由 Go API 负责。"""
    endpoint = "update_media_library_order"
    url = f"{API_URL}/api/v1/internal/telegram/media-libraries/order"
    response, elapsed_ms = await _request(
        endpoint,
        "PUT",
        url,
        timeout=_DEFAULT_TIMEOUT,
        headers=_INTERNAL_HEADERS,
        json={"telegramId": telegram_id, "libraryIds": list(library_ids)},
        log_fields={"telegramId": telegram_id, "libraryCount": len(library_ids)},
    )
    if response is None:
        return None

    payload = _load_json(
        response,
        endpoint,
        "PUT",
        elapsed_ms=elapsed_ms,
        telegramId=telegram_id,
        libraryCount=len(library_ids),
    )
    if payload is None:
        return None
    if response.status_code == 200:
        return payload
    return {"error": payload.get("error", "调整媒体库顺序失败"), "status": response.status_code}


async def get_setting(key: str) -> str | None:
    endpoint = "get_setting"
    url = f"{API_URL}/api/v1/internal/settings/{key}"
    response, elapsed_ms = await _request(
        endpoint,
        "GET",
        url,
        timeout=_SETTING_TIMEOUT,
        headers=_INTERNAL_HEADERS,
        log_fields={"key": key},
    )
    if response is None or response.status_code != 200:
        return None

    payload = _load_json(
        response,
        endpoint,
        "GET",
        elapsed_ms=elapsed_ms,
        key=key,
    )
    if payload is None:
        return None
    return str(payload.get("value", ""))


async def get_settings(keys: list[str]) -> dict[str, str]:
    values = await asyncio.gather(*(get_setting(key) for key in keys))
    return {key: value for key, value in zip(keys, values) if value is not None}


POLLING_LOCK_RENEWED = "renewed"
POLLING_LOCK_LOST = "lost"
POLLING_LOCK_UNAVAILABLE = "unavailable"


async def acquire_polling_lock(owner_id: str, lease_seconds: int) -> bool:
    endpoint = "acquire_polling_lock"
    url = f"{API_URL}/api/v1/internal/telegram/polling-lock/acquire"
    response, elapsed_ms = await _request(
        endpoint,
        "POST",
        url,
        timeout=_DEFAULT_TIMEOUT,
        headers=_INTERNAL_HEADERS,
        json={"ownerId": owner_id, "leaseSeconds": lease_seconds},
        log_fields={"ownerId": owner_id},
    )
    if response is None:
        return False
    if response.status_code == 200:
        return True
    if response.status_code == 409:
        return False
    _log_request_issue(
        endpoint,
        "POST",
        elapsed_ms=elapsed_ms,
        error=httpx.HTTPStatusError("unexpected status", request=response.request, response=response),
        status_code=response.status_code,
        ownerId=owner_id,
    )
    return False


async def renew_polling_lock(owner_id: str, lease_seconds: int) -> str:
    """续租 polling 锁；只有 API 明确答复 409 才算丢锁，其余失败由调用方在租约内重试。"""
    endpoint = "renew_polling_lock"
    url = f"{API_URL}/api/v1/internal/telegram/polling-lock/renew"
    response, elapsed_ms = await _request(
        endpoint,
        "POST",
        url,
        timeout=_DEFAULT_TIMEOUT,
        headers=_INTERNAL_HEADERS,
        json={"ownerId": owner_id, "leaseSeconds": lease_seconds},
        log_fields={"ownerId": owner_id},
    )
    if response is None:
        return POLLING_LOCK_UNAVAILABLE
    if response.status_code == 200:
        return POLLING_LOCK_RENEWED
    if response.status_code == 409:
        return POLLING_LOCK_LOST
    _log_request_issue(
        endpoint,
        "POST",
        elapsed_ms=elapsed_ms,
        error=httpx.HTTPStatusError("unexpected status", request=response.request, response=response),
        status_code=response.status_code,
        ownerId=owner_id,
    )
    return POLLING_LOCK_UNAVAILABLE


async def release_polling_lock(owner_id: str) -> None:
    endpoint = "release_polling_lock"
    url = f"{API_URL}/api/v1/internal/telegram/polling-lock/release"
    response, elapsed_ms = await _request(
        endpoint,
        "POST",
        url,
        timeout=_DEFAULT_TIMEOUT,
        headers=_INTERNAL_HEADERS,
        json={"ownerId": owner_id},
        log_fields={"ownerId": owner_id},
    )
    if response is None or response.status_code == 200:
        return
    _log_request_issue(
        endpoint,
        "POST",
        elapsed_ms=elapsed_ms,
        error=httpx.HTTPStatusError("unexpected status", request=response.request, response=response),
        status_code=response.status_code,
        ownerId=owner_id,
    )


async def search_tmdb(query: str, media_type: str = "movie") -> Optional[dict]:
    """通过 Internal API 调用 TMDB 搜索代理，避免重新开放匿名访问。"""
    endpoint = "search_tmdb"
    url = f"{API_URL}/api/v1/internal/tmdb/search"
    response, elapsed_ms = await _request(
        endpoint,
        "GET",
        url,
        timeout=_DEFAULT_TIMEOUT,
        headers=_INTERNAL_HEADERS,
        params={"query": query, "type": media_type},
        log_fields={"mediaType": media_type},
    )
    if response is None:
        return None

    payload = _load_json(
        response,
        endpoint,
        "GET",
        elapsed_ms=elapsed_ms,
        mediaType=media_type,
    )
    if payload is None:
        return None
    if response.status_code == 200:
        return payload
    return {"error": payload.get("error", "搜索失败")}


async def get_tmdb_tv_seasons(tmdb_id: str | int) -> Optional[dict]:
    endpoint = "get_tmdb_tv_seasons"
    url = f"{API_URL}/api/v1/internal/tmdb/tv/{tmdb_id}/seasons"
    response, elapsed_ms = await _request(
        endpoint,
        "GET",
        url,
        timeout=_DEFAULT_TIMEOUT,
        headers=_INTERNAL_HEADERS,
        log_fields={"tmdbId": str(tmdb_id)},
    )
    if response is None:
        return None

    payload = _load_json(
        response,
        endpoint,
        "GET",
        elapsed_ms=elapsed_ms,
        tmdbId=str(tmdb_id),
    )
    if payload is None:
        return None
    if response.status_code == 200:
        return payload
    return {"error": payload.get("error", "获取季列表失败")}


async def subscribe_by_telegram(
    telegram_id: int,
    media_type: str,
    name: str,
    tmdb_id: str,
    season: int = 0,
    poster_path: str = "",
) -> Optional[dict]:
    """通过 Telegram 身份创建求片订阅"""
    endpoint = "subscribe_by_telegram"
    url = f"{API_URL}/api/v1/internal/telegram/subscribe"

    payload = {
        "telegramId": telegram_id,
        "type": media_type,
        "name": name,
        "tmdbId": str(tmdb_id),
        "season": season,
        "posterPath": poster_path,
    }

    response, elapsed_ms = await _request(
        endpoint,
        "POST",
        url,
        timeout=_DEFAULT_TIMEOUT,
        headers=_INTERNAL_HEADERS,
        json=payload,
        log_fields={"telegramId": telegram_id, "tmdbId": str(tmdb_id)},
    )
    if response is None:
        return None

    data = _load_json(
        response,
        endpoint,
        "POST",
        elapsed_ms=elapsed_ms,
        telegramId=telegram_id,
        tmdbId=str(tmdb_id),
    )
    if data is None:
        return None
    if response.status_code == 200:
        return data
    return {"error": data.get("error", "订阅失败"), "status": response.status_code}


async def enqueue_pending_reject(
    chat_id: int,
    admin_user_id: str,
    subscription_id: str,
    *,
    message_id: int | None = None,
    has_photo: bool = False,
    original_text: str = "",
) -> int | None:
    """返回入队状态码，区分无权审批与请求失败。"""
    endpoint = "enqueue_pending_reject"
    url = f"{API_URL}/api/v1/internal/telegram/reject-request/enqueue"
    response, _ = await _request(
        endpoint,
        "POST",
        url,
        timeout=_DEFAULT_TIMEOUT,
        headers=_INTERNAL_HEADERS,
        json={
            "chatId": chat_id,
            "adminUserId": admin_user_id,
            "subscriptionId": subscription_id,
            "messageId": message_id,
            "hasPhoto": has_photo,
            "originalText": original_text,
        },
        log_fields={"chatId": chat_id, "subscriptionId": subscription_id},
    )
    return response.status_code if response is not None else None


async def peek_pending_reject(chat_id: int, admin_user_id: str) -> Optional[dict]:
    """读取且保留最新上下文；仅无记录返回 None，读取失败返回可重试错误。"""
    endpoint = "peek_pending_reject"
    response, elapsed_ms = await _request(
        endpoint, "POST", f"{API_URL}/api/v1/internal/telegram/reject-request/peek",
        timeout=_DEFAULT_TIMEOUT, headers=_INTERNAL_HEADERS,
        json={"chatId": chat_id, "adminUserId": admin_user_id},
        log_fields={"chatId": chat_id, "adminUserId": admin_user_id},
    )
    if response is not None and response.status_code == 404:
        return None
    if response is None:
        return {"error": "读取审批上下文失败，请重试", "status": 503}
    payload = _load_json(response, endpoint, "POST", elapsed_ms=elapsed_ms, chatId=chat_id)
    if not isinstance(payload, dict):
        return {"error": "读取审批上下文失败，请重试", "status": 502}
    if response.status_code == 200:
        return payload
    return {"error": payload.get("error", "读取审批上下文失败，请重试"), "status": response.status_code}


async def complete_pending_reject(
    pending_request_id: str, chat_id: int, admin_user_id: str, reason: str,
) -> Optional[dict]:
    """按已读取的上下文 ID 完成审批，重试由服务端订阅终态保证不重复转换。"""
    endpoint = "complete_pending_reject"
    response, elapsed_ms = await _request(
        endpoint, "POST", f"{API_URL}/api/v1/internal/telegram/reject-request/complete",
        timeout=_DEFAULT_TIMEOUT, headers=_INTERNAL_HEADERS,
        json={"pendingRequestId": pending_request_id, "chatId": chat_id,
              "adminUserId": admin_user_id, "reason": reason},
        log_fields={"chatId": chat_id, "pendingRequestId": pending_request_id},
    )
    if response is None:
        return None
    payload = _load_json(response, endpoint, "POST", elapsed_ms=elapsed_ms, chatId=chat_id)
    if not isinstance(payload, dict):
        return None
    if response.status_code == 200:
        return payload
    return {"error": payload.get("error", "提交拒绝原因失败，请重试"), "status": response.status_code}


async def pop_pending_reject(chat_id: int, admin_user_id: str) -> Optional[dict]:
    """弹出最新未过期的拒绝待确认记录"""
    endpoint = "pop_pending_reject"
    url = f"{API_URL}/api/v1/internal/telegram/reject-request/pop"
    response, elapsed_ms = await _request(
        endpoint,
        "POST",
        url,
        timeout=_DEFAULT_TIMEOUT,
        headers=_INTERNAL_HEADERS,
        json={"chatId": chat_id, "adminUserId": admin_user_id},
        log_fields={"chatId": chat_id, "adminUserId": admin_user_id},
    )
    if response is None:
        return None

    payload = _load_json(response, endpoint, "POST", elapsed_ms=elapsed_ms, chatId=chat_id)
    if payload is None:
        return None
    if response.status_code == 200:
        return payload
    if response.status_code == 404:
        return None
    return None


async def _post_telegram_self_service(
    endpoint: str,
    path: str,
    payload: dict[str, Any],
    default_error: str,
    *,
    method: str = "POST",
    params: dict[str, Any] | None = None,
) -> Optional[dict]:
    """调用 Bot 用户自助 Internal API 并统一处理 JSON 响应与错误透传。"""
    response, elapsed_ms = await _request(
        endpoint,
        method,
        f"{API_URL}{path}",
        timeout=_DEFAULT_TIMEOUT,
        headers=_INTERNAL_HEADERS,
        json=payload if method not in {"GET", "DELETE"} else None,
        params=params,
        log_fields={"telegramId": payload.get("telegramId") if payload else (params or {}).get("telegramId")},
    )
    if response is None:
        return None
    body = _load_json(response, endpoint, method, elapsed_ms=elapsed_ms)
    if not isinstance(body, dict):
        return None
    if response.status_code == 200:
        return body
    return {"error": body.get("error", default_error), "status": response.status_code}


async def get_resource_submissions(telegram_id: int, page: int = 1) -> Optional[dict]:
    """按当前 Telegram 绑定读取本人投稿、剩余额度和基础分。"""
    return await _post_telegram_self_service(
        "get_resource_submissions",
        "/api/v1/internal/telegram/resource-submissions",
        {},
        "查询投稿失败",
        method="GET",
        params={"telegramId": telegram_id, "page": page, "pageSize": 5},
    )


async def get_user_points(telegram_id: int, page: int = 1) -> Optional[dict]:
    """按当前 Telegram 绑定查询本人积分余额及流水。"""
    return await _post_telegram_self_service(
        "get_user_points",
        "/api/v1/internal/telegram/points",
        {},
        "查询积分失败",
        method="GET",
        params={"telegramId": telegram_id, "page": page, "pageSize": 5},
    )


async def submit_resource(payload: dict[str, Any]) -> Optional[dict]:
    """提交本人确认的草稿，API 复核绑定和基础分，超时不重放。"""
    return await _post_telegram_self_service(
        "submit_resource",
        "/api/v1/internal/telegram/resource-submissions",
        payload,
        "提交失败，请检查分享后重试",
    )


async def get_user_subscriptions(telegram_id: int, page: int = 1, page_size: int = 5) -> Optional[dict]:
    """查询绑定用户的求片订阅列表。"""
    return await _post_telegram_self_service(
        "get_user_subscriptions",
        "/api/v1/internal/telegram/subscriptions",
        {"telegramId": telegram_id, "page": page, "pageSize": page_size},
        "查询求片列表失败",
    )


async def delete_user_subscription(telegram_id: int, subscription_id: str) -> Optional[dict]:
    """取消绑定用户本人的待审核求片订阅。"""
    encoded_id = quote(subscription_id, safe="")
    return await _post_telegram_self_service(
        "delete_user_subscription",
        f"/api/v1/internal/telegram/subscriptions/{encoded_id}",
        {},
        "取消求片失败",
        method="DELETE",
        params={"telegramId": telegram_id},
    )


async def resubmit_user_subscription(telegram_id: int, subscription_id: str, note: str) -> Optional[dict]:
    """为已拒绝的求片订阅补充备注并重新提交。"""
    encoded_id = quote(subscription_id, safe="")
    return await _post_telegram_self_service(
        "resubmit_user_subscription",
        f"/api/v1/internal/telegram/subscriptions/{encoded_id}/resubmit",
        {"telegramId": telegram_id, "note": note},
        "重新提交求片失败",
    )


async def get_latest_media(telegram_id: int, media_type: str = "Movie", limit: int = 10) -> Optional[dict]:
    """查询媒体库最近入库条目。"""
    return await _post_telegram_self_service(
        "get_latest_media",
        "/api/v1/internal/telegram/media/latest",
        {"telegramId": telegram_id, "type": media_type, "limit": limit},
        "查询最近入库失败",
    )


async def get_profile_analytics(telegram_id: int, range_key: str = "30d") -> Optional[dict]:
    """查询绑定用户近 7 天或 30 天观看画像。"""
    return await _post_telegram_self_service(
        "get_profile_analytics",
        "/api/v1/internal/telegram/profile/analytics",
        {"telegramId": telegram_id, "range": range_key},
        "查询观看画像失败",
    )


async def get_latest_ranking(telegram_id: int, period: str = "daily") -> Optional[dict]:
    """查询最新一期日榜或周榜。"""
    return await _post_telegram_self_service(
        "get_latest_ranking",
        "/api/v1/internal/telegram/rankings/latest",
        {"telegramId": telegram_id, "period": period},
        "查询排行榜失败",
    )


async def get_payment_plans(telegram_id: int) -> Optional[dict]:
    """查询绑定用户当前可购付费方案。"""
    return await _post_telegram_self_service(
        "get_payment_plans",
        "/api/v1/internal/telegram/payments/plans",
        {"telegramId": telegram_id},
        "查询可购方案失败",
    )


async def create_payment_checkout(telegram_id: int, plan_id: str) -> Optional[dict]:
    """为绑定用户生成指定方案的 Stripe Checkout 支付链接。"""
    return await _post_telegram_self_service(
        "create_payment_checkout",
        "/api/v1/internal/telegram/payments/checkout",
        {"telegramId": telegram_id, "planId": plan_id},
        "创建支付链接失败",
    )


async def get_server_info(telegram_id: int) -> Optional[dict]:
    """查询 Emby 服务器地址与个人 115 安全摘要。"""
    return await _post_telegram_self_service(
        "get_server_info",
        "/api/v1/internal/telegram/server-info",
        {"telegramId": telegram_id},
        "查询服务器信息失败",
    )


async def _call_internal_admin(
    endpoint: str,
    method: str,
    path: str,
    default_error: str,
    *,
    payload: dict[str, Any] | None = None,
    params: dict[str, Any] | None = None,
) -> Optional[dict]:
    """调用管理员 Internal API 并统一处理响应与错误透传。"""
    response, elapsed_ms = await _request(
        endpoint,
        method,
        f"{API_URL}{path}",
        timeout=_DEFAULT_TIMEOUT,
        headers=_INTERNAL_HEADERS,
        json=payload,
        params=params,
    )
    if response is None:
        return None
    body = _load_json(response, endpoint, method, elapsed_ms=elapsed_ms)
    if not isinstance(body, dict):
        return None
    if response.status_code == 200:
        return body
    return {"error": body.get("error", default_error), "status": response.status_code}


async def operator_permissions(admin_telegram_id: int, target_telegram_id: int | None = None) -> set[str]:
    """按本次操作人和目标读取运营授权，失联或返回格式异常时拒绝。"""
    params = {"adminTelegramId": admin_telegram_id}
    if target_telegram_id is not None:
        params["targetTelegramId"] = target_telegram_id
    result = await _call_internal_admin(
        "operator_permissions", "GET", "/api/v1/internal/admin/permissions", "查询运营权限失败", params=params,
    )
    if not result or result.get("isOperator") is not True or not isinstance(result.get("data"), list):
        return set()
    return {key for key in result["data"] if isinstance(key, str)}


async def approval_recipients() -> tuple[int, ...] | None:
    """读取 API 合并后的审批人员，区分空名单与读取失败。"""
    result = await _call_internal_admin(
        "approval_recipients", "GET", "/api/v1/internal/admin/approval-recipients", "读取审批名单失败",
    )
    if not result or not isinstance(result.get("data"), list):
        return None
    return tuple(dict.fromkeys(uid for uid in result["data"] if type(uid) is int and uid > 0))


async def admin_get_sessions(admin_telegram_id: int) -> Optional[dict]:
    """管理员查询当前在线播放会话。"""
    return await _call_internal_admin(
        "admin_get_sessions",
        "GET",
        "/api/v1/internal/admin/sessions",
        "查询在线会话失败",
        params={"adminTelegramId": admin_telegram_id},
    )


async def admin_get_status(admin_telegram_id: int) -> Optional[dict]:
    """管理员查询系统状态与 Emby 连通性。"""
    return await _call_internal_admin(
        "admin_get_status",
        "GET",
        "/api/v1/internal/admin/status",
        "查询系统状态失败",
        params={"adminTelegramId": admin_telegram_id},
    )


async def admin_search_users(admin_telegram_id: int, keyword: str, limit: int = 5) -> Optional[dict]:
    """管理员按用户名或邮箱查询用户摘要。"""
    return await _call_internal_admin(
        "admin_search_users",
        "POST",
        "/api/v1/internal/admin/users/search",
        "查询用户失败",
        payload={"adminTelegramId": admin_telegram_id, "keyword": keyword, "limit": limit},
    )


async def admin_extend_user(admin_telegram_id: int, user_id: str, days: int) -> Optional[dict]:
    """管理员为指定用户延长有效期。"""
    encoded_id = quote(user_id, safe="")
    return await _call_internal_admin(
        "admin_extend_user",
        "POST",
        f"/api/v1/internal/admin/users/{encoded_id}/extend",
        "延期失败",
        payload={"adminTelegramId": admin_telegram_id, "days": days},
    )


async def admin_update_user_emby_access(
    admin_telegram_id: int, user_id: str, disabled: bool, *, reason: str,
) -> Optional[dict]:
    """管理员禁用或恢复指定用户 Emby 访问权限。"""
    encoded_id = quote(user_id, safe="")
    return await _call_internal_admin(
        "admin_update_user_emby_access",
        "PUT",
        f"/api/v1/internal/admin/users/{encoded_id}/emby-access",
        "更新 Emby 访问状态失败",
        payload={"adminTelegramId": admin_telegram_id, "disabled": disabled, "reason": reason},
    )


async def admin_reset_user_password(admin_telegram_id: int, user_id: str) -> Optional[dict]:
    """管理员重置普通用户密码并获取一次性临时密码。"""
    encoded_id = quote(user_id, safe="")
    return await _call_internal_admin(
        "admin_reset_user_password",
        "POST",
        f"/api/v1/internal/admin/users/{encoded_id}/reset-password",
        "重置密码失败",
        payload={"adminTelegramId": admin_telegram_id},
    )


async def admin_get_plan_groups(admin_telegram_id: int) -> Optional[dict]:
    """管理员查询可选套餐分组列表。"""
    return await _call_internal_admin(
        "admin_get_plan_groups",
        "GET",
        "/api/v1/internal/admin/plan-groups",
        "查询分组列表失败",
        params={"adminTelegramId": admin_telegram_id},
    )


async def admin_create_redemption_code(
    admin_telegram_id: int,
    group_key: str,
    validity_type: str,
    default_days: int,
) -> Optional[dict]:
    """管理员生成单张兑换码。"""
    return await _call_internal_admin(
        "admin_create_redemption_code",
        "POST",
        "/api/v1/internal/admin/redemption-codes",
        "生成兑换码失败",
        payload={
            "adminTelegramId": admin_telegram_id,
            "registrationPlanGroup": group_key,
            "validityType": validity_type,
            "defaultDays": default_days,
        },
    )


async def admin_logout_device(admin_telegram_id: int, device_id: str, risk_event_id: str = "") -> Optional[dict]:
    """管理员强制注销指定 Emby 设备。"""
    encoded_id = quote(device_id, safe="")
    return await _call_internal_admin(
        "admin_logout_device",
        "POST",
        f"/api/v1/internal/admin/devices/logout/{encoded_id}",
        "注销设备失败",
        payload={"adminTelegramId": admin_telegram_id, "riskEventId": risk_event_id},
    )


async def _call_internal_moderation(
    endpoint: str,
    method: str,
    path: str,
    default_error: str,
    payload: Optional[dict] = None,
    timeout: float = _DEFAULT_TIMEOUT,
) -> Optional[dict]:
    """统一调用 Go API 群管 Internal 端点。"""
    url = f"{API_URL}{path}"
    response, elapsed_ms = await _request(
        endpoint,
        method,
        url,
        timeout=timeout,
        headers=_INTERNAL_HEADERS,
        json=payload,
    )
    if response is None:
        return None
    body = _load_json(response, endpoint, method, elapsed_ms=elapsed_ms)
    if body is None:
        return None
    if 200 <= response.status_code < 300:
        return body
    return {"error": body.get("error", default_error), "status": response.status_code}


async def join_request(
    action: Literal["create", "delivery", "confirm", "member", "check"], payload: dict[str, Any],
) -> dict[str, Any] | None:
    """提交申请事件，给审批回调留出时间；结果不明时不重发写请求。"""
    result = await _call_internal_moderation(
        f"join_request_{action}", "POST", f"/api/v1/internal/telegram/join-request/{action}",
        "入群申请处理失败", payload=payload, timeout=2.0 if action == "check" else 16.0,
    )
    if result is not None and isinstance(result.get("data"), dict):
        return result["data"]
    logger.warning("入群申请处理未完成 action=%s status=%s", action, (result or {}).get("status", "unknown"))
    return None


async def create_group_verification(
    chat_id: int,
    telegram_user_id: int,
    username: str,
    display_name: str,
    event_at: int,
    update_id: int,
) -> Optional[dict]:
    """为新入群成员创建待验证记录。"""
    return await _call_internal_moderation(
        "create_group_verification",
        "POST",
        "/api/v1/internal/telegram/group-verify/create",
        "创建入群验证失败",
        payload={
            "chatId": chat_id,
            "eventAt": event_at,
            "updateId": update_id,
            "telegramUserId": telegram_user_id,
            "telegramUsername": username,
            "telegramDisplayName": display_name,
        },
    )


async def attach_group_verification_message(verification_id: str, prompt_message_id: int) -> Optional[dict]:
    """回填群内验证提示消息 ID。"""
    return await _call_internal_moderation(
        "attach_group_verification_message",
        "POST",
        "/api/v1/internal/telegram/group-verify/attach-message",
        "回填验证消息 ID 失败",
        payload={"id": verification_id, "promptMessageId": prompt_message_id},
    )


async def lookup_group_verification(token: str) -> Optional[dict]:
    """根据一次性 token 查询验证单所属用户与状态。"""
    return await _call_internal_moderation(
        "lookup_group_verification",
        "POST",
        "/api/v1/internal/telegram/group-verify/lookup",
        "查询验证单失败",
        payload={"token": token},
    )


async def resolve_group_verification(
    *,
    status: str,
    verification_id: str = "",
    chat_id: int = 0,
    prompt_message_id: int = 0,
    telegram_user_id: int = 0,
    resolved_by_telegram_id: Optional[int] = None,
    operator_only: bool = False,
) -> Optional[dict]:
    """回写管理员放行或退群等终态。"""
    payload: dict = {"status": status}
    if verification_id:
        payload["id"] = verification_id
    if prompt_message_id:
        payload["promptMessageId"] = prompt_message_id
    if chat_id:
        payload["chatId"] = chat_id
    if telegram_user_id:
        payload["telegramUserId"] = telegram_user_id
    if resolved_by_telegram_id is not None:
        payload["resolvedByTelegramId"] = resolved_by_telegram_id
        payload["adminTelegramId"] = resolved_by_telegram_id
        payload["operatorOnly"] = operator_only
    return await _call_internal_moderation(
        "resolve_group_verification",
        "POST",
        "/api/v1/internal/telegram/group-verify/resolve",
        "更新验证状态失败",
        payload=payload,
    )


async def ban_group_verification(
    *, verification_id: str, chat_id: int, prompt_message_id: int,
    admin_telegram_id: int, operator_only: bool, operator_name: str,
) -> Optional[dict]:
    """由 API 按原提示消息核验验证单，等待其单次封禁回调和事务完成。"""
    return await _call_internal_moderation(
        "ban_group_verification", "POST", "/api/v1/internal/telegram/group-verify/ban",
        "入群封禁失败", timeout=16.0,
        payload={
            "verificationId": verification_id, "chatId": chat_id, "promptMessageId": prompt_message_id,
            "adminTelegramId": admin_telegram_id, "operatorOnly": operator_only, "operatorName": operator_name,
        },
    )


async def list_keyword_rules() -> Optional[dict]:
    """拉取已启用的群关键词回复规则列表。"""
    return await _call_internal_moderation(
        "list_keyword_rules",
        "GET",
        "/api/v1/internal/telegram/keyword-rules",
        "查询关键词规则失败",
    )


async def record_group_ban(
    *,
    chat_id: int,
    telegram_user_id: int,
    username: str,
    display_name: str,
    source: str,
    reason: str = "",
    operator_telegram_id: Optional[int] = None,
    operator_only: bool = False,
    operator_name: str = "",
    expires_at: Optional[str] = None,
) -> Optional[dict]:
    """记录群成员封禁状态。"""
    payload: dict = {
        "chatId": chat_id,
        "telegramUserId": telegram_user_id,
        "telegramUsername": username,
        "telegramDisplayName": display_name,
        "source": source,
        "reason": reason,
        "operatorName": operator_name,
    }
    if operator_telegram_id is not None:
        payload["operatorTelegramId"] = operator_telegram_id
        payload["adminTelegramId"] = operator_telegram_id
        payload["operatorOnly"] = operator_only
    if expires_at is not None:
        payload["expiresAt"] = expires_at
    return await _call_internal_moderation(
        "record_group_ban",
        "POST",
        "/api/v1/internal/telegram/group-bans/record",
        "记录封禁失败",
        payload=payload,
    )


async def lookup_group_ban(ban_id: str) -> Optional[dict]:
    """按封禁记录 ID 查询被封成员，不改变记录状态。"""
    return await _call_internal_moderation(
        "lookup_group_ban",
        "POST",
        "/api/v1/internal/telegram/group-bans/lookup",
        "查询封禁记录失败",
        payload={"banId": ban_id},
    )


async def mark_group_unbanned(
    *,
    ban_id: str = "",
    chat_id: int = 0,
    telegram_user_id: int = 0,
    unbanned_by: str = "",
    admin_telegram_id: int | None = None,
    operator_only: bool = False,
) -> Optional[dict]:
    """回写群成员解封状态。"""
    payload: dict = {"unbannedBy": unbanned_by}
    if admin_telegram_id is not None:
        payload["adminTelegramId"] = admin_telegram_id
        payload["operatorOnly"] = operator_only
    if ban_id:
        payload["banId"] = ban_id
    if chat_id:
        payload["chatId"] = chat_id
    if telegram_user_id:
        payload["telegramUserId"] = telegram_user_id
    return await _call_internal_moderation(
        "mark_group_unbanned",
        "POST",
        "/api/v1/internal/telegram/group-bans/unban",
        "记录解封失败",
        payload=payload,
    )


async def report_action_denied(admin_telegram_id: int, action: str, target_id: str = "") -> None:
    """只上报 Bot 前置拒绝，避免与 API 已处理的失败重复记账。"""
    result = await _call_internal_admin(
        "report_action_denied", "POST", "/api/v1/internal/admin/action-denied", "记录越权操作失败",
        payload={"adminTelegramId": admin_telegram_id, "action": action, "targetId": target_id},
    )
    if result is None or "error" in result:
        logger.warning("越权审计写入失败 action=%s", action)


async def report_group_action_failure(admin_telegram_id: int, target_telegram_id: int, action: str) -> None:
    """记录 Telegram 执行失败，不提交原始异常或回写成功状态。"""
    result = await _call_internal_admin(
        "report_group_action_failure", "POST", "/api/v1/internal/admin/group-action-failure",
        "记录群管操作失败",
        payload={"adminTelegramId": admin_telegram_id, "targetTelegramId": target_telegram_id, "action": action},
    )
    if result is None or "error" in result:
        logger.warning("群管失败审计写入失败 action=%s", action)
