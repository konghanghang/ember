import asyncio
import logging
import time
from dataclasses import dataclass
from typing import Awaitable, Callable, Optional

from app.clients import api_client
from app.config import TELEGRAM_ADMIN_CHAT_ID, TELEGRAM_GROUP_CHAT_ID

logger = logging.getLogger(__name__)

runtime_settings_keys = [
    "TELEGRAM_ADMIN_CHAT_ID",
    "telegram_approval_admin_ids",
    "TELEGRAM_GROUP_CHAT_ID",
    "TELEGRAM_BOT_USERNAME",
    "notify_group_link",
    "telegram_welcome_message_template",
    "TELEGRAM_MINI_APP_ENABLED",
    "TELEGRAM_MINI_APP_URL",
    "telegram_group_verify_enabled",
    "telegram_group_verify_skip_premium",
    "turnstile_expected_hostname",
]


def _normalize_mini_app_url(raw: str) -> str:
    value = raw.strip().rstrip("/")
    if not value or not value.lower().startswith("https://"):
        return ""
    return value


def _parse_chat_id(raw: str, fallback: Optional[int], *, empty_clears: bool = False) -> Optional[int]:
    """解析运行期 Chat ID，允许特定配置用空值表达清除旧缓存。"""
    value = raw.strip()
    if not value:
        if empty_clears:
            return None
        return fallback
    try:
        return int(value)
    except ValueError:
        logger.warning("Telegram Chat ID 配置无效，回退到环境变量: %s", value)
        return fallback


def _parse_approval_admin_ids(raw: str, fallback_admin_chat_id: Optional[int]) -> tuple[int, ...]:
    value = raw.strip()
    if not value:
        return (fallback_admin_chat_id,) if fallback_admin_chat_id is not None else ()

    result: list[int] = []
    seen: set[int] = set()
    for part in value.split(","):
        item = part.strip()
        if not item:
            continue
        try:
            admin_id = int(item)
        except ValueError:
            logger.warning("Telegram 审批人员 ID 配置无效，忽略该项: %s", item)
            continue
        if admin_id <= 0:
            logger.warning("Telegram 审批人员 ID 必须为正整数，忽略该项: %s", item)
            continue
        if admin_id in seen:
            continue
        seen.add(admin_id)
        result.append(admin_id)
    return tuple(result)


@dataclass(frozen=True)
class RuntimeSettings:
    admin_chat_id: Optional[int]
    approval_admin_ids: tuple[int, ...]
    group_chat_id: Optional[int]
    notify_group_link: str
    welcome_message_template: str
    mini_app_enabled: bool = False
    mini_app_url: str = ""
    bot_username: str = ""
    group_verify_enabled: bool = False
    group_verify_skip_premium: bool = False
    turnstile_expected_hostname: str = ""


class RuntimeSettingsService:
    def __init__(self, ttl_seconds: int = 30) -> None:
        self._ttl_seconds = ttl_seconds
        self._lock = asyncio.Lock()
        self._expires_at = 0.0
        self._mini_app_change_hook: Optional[Callable[[str], Awaitable[None]]] = None
        self._last_synced_mini_app_url: Optional[str] = None
        self._cached = RuntimeSettings(
            admin_chat_id=TELEGRAM_ADMIN_CHAT_ID,
            approval_admin_ids=(TELEGRAM_ADMIN_CHAT_ID,) if TELEGRAM_ADMIN_CHAT_ID is not None else (),
            group_chat_id=TELEGRAM_GROUP_CHAT_ID,
            notify_group_link="",
            welcome_message_template="",
        )

    def set_mini_app_change_hook(self, hook: Optional[Callable[[str], Awaitable[None]]]) -> None:
        """注册 Mini App 生效地址变化时的同步钩子，用于在运行期免重启更新左下角菜单按钮。"""
        self._mini_app_change_hook = hook

    def mark_mini_app_url_synced(self, url: str) -> None:
        """记录启动期已同步的 Mini App 地址，避免首次刷新重复调用 Telegram API。"""
        self._last_synced_mini_app_url = _normalize_mini_app_url(url) if url else ""

    async def get(self, force_refresh: bool = False) -> RuntimeSettings:
        if not force_refresh and time.monotonic() < self._expires_at:
            return self._cached

        async with self._lock:
            if not force_refresh and time.monotonic() < self._expires_at:
                return self._cached

            try:
                settings = await api_client.get_settings(runtime_settings_keys)
                current = self._cached
                admin_chat_id = (
                    _parse_chat_id(
                        settings["TELEGRAM_ADMIN_CHAT_ID"],
                        current.admin_chat_id,
                    )
                    if "TELEGRAM_ADMIN_CHAT_ID" in settings
                    else current.admin_chat_id
                )
                approval_admin_ids = (
                    _parse_approval_admin_ids(
                        settings.get("telegram_approval_admin_ids", ""),
                        admin_chat_id,
                    )
                    if "telegram_approval_admin_ids" in settings
                    else (
                        current.approval_admin_ids
                        if current.approval_admin_ids
                        else ((admin_chat_id,) if admin_chat_id is not None else ())
                    )
                )
                self._cached = RuntimeSettings(
                    admin_chat_id=admin_chat_id,
                    approval_admin_ids=approval_admin_ids,
                    group_chat_id=_parse_chat_id(
                        settings["TELEGRAM_GROUP_CHAT_ID"],
                        current.group_chat_id,
                        empty_clears=True,
                    ) if "TELEGRAM_GROUP_CHAT_ID" in settings else current.group_chat_id,
                    notify_group_link=settings.get("notify_group_link", current.notify_group_link).strip(),
                    welcome_message_template=settings.get(
                        "telegram_welcome_message_template",
                        current.welcome_message_template,
                    ).strip(),
                    mini_app_enabled=(
                        settings["TELEGRAM_MINI_APP_ENABLED"].strip().lower() == "true"
                        if "TELEGRAM_MINI_APP_ENABLED" in settings
                        else current.mini_app_enabled
                    ),
                    mini_app_url=(
                        _normalize_mini_app_url(settings["TELEGRAM_MINI_APP_URL"])
                        if "TELEGRAM_MINI_APP_URL" in settings
                        else current.mini_app_url
                    ),
                    bot_username=(
                        settings["TELEGRAM_BOT_USERNAME"].strip().lstrip("@")
                        if "TELEGRAM_BOT_USERNAME" in settings
                        else current.bot_username
                    ),
                    group_verify_enabled=(
                        settings["telegram_group_verify_enabled"].strip().lower() == "true"
                        if "telegram_group_verify_enabled" in settings
                        else current.group_verify_enabled
                    ),
                    group_verify_skip_premium=(
                        settings["telegram_group_verify_skip_premium"].strip().lower() == "true"
                        if "telegram_group_verify_skip_premium" in settings
                        else current.group_verify_skip_premium
                    ),
                    turnstile_expected_hostname=(
                        settings["turnstile_expected_hostname"].strip()
                        if "turnstile_expected_hostname" in settings
                        else current.turnstile_expected_hostname
                    ),
                )
                self._expires_at = time.monotonic() + self._ttl_seconds
                await self._sync_mini_app_menu_button_if_changed()
            except Exception as err:
                logger.warning("运行期配置刷新失败，保留旧值：%s", err)

            return self._cached

    async def _sync_mini_app_menu_button_if_changed(self) -> None:
        hook = self._mini_app_change_hook
        if hook is None:
            return
        effective_url = (
            _normalize_mini_app_url(self._cached.mini_app_url)
            if self._cached.mini_app_enabled
            else ""
        )
        if self._last_synced_mini_app_url is not None and effective_url == self._last_synced_mini_app_url:
            return
        try:
            await hook(effective_url)
            self._last_synced_mini_app_url = effective_url
        except Exception as err:
            logger.warning("运行期同步 Mini App 菜单按钮失败，将在下次刷新重试: %s", err)

    async def get_chat_ids(self) -> tuple[Optional[int], Optional[int]]:
        settings = await self.get()
        return settings.admin_chat_id, settings.group_chat_id

    async def get_approval_admin_ids(self) -> tuple[int, ...]:
        # 运营身份可随时撤销，合并名单不进入运行期配置缓存。
        recipients = await api_client.approval_recipients()
        if recipients is not None:
            return recipients
        logger.warning("审批人员名单读取失败，仅使用显式配置")
        settings = await self.get()
        if settings.approval_admin_ids:
            return settings.approval_admin_ids
        return (settings.admin_chat_id,) if settings.admin_chat_id is not None else ()

    async def get_notify_group_link(self) -> str:
        settings = await self.get()
        return settings.notify_group_link

    async def get_welcome_message_template(self) -> str:
        settings = await self.get()
        return settings.welcome_message_template

    async def get_mini_app_url(self) -> str:
        """返回启用且合法的 Telegram Mini App HTTPS 根地址；未启用或无效时返回空字符串。"""
        settings = await self.get()
        if not settings.mini_app_enabled:
            return ""
        return _normalize_mini_app_url(settings.mini_app_url)


runtime_settings_service = RuntimeSettingsService()
