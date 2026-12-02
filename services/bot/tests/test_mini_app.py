import asyncio
from unittest.mock import AsyncMock, patch

from app.formatters.message_formatter import (
    make_expiry_reminder_keyboard,
    make_main_menu_keyboard,
    make_retention_reminder_keyboard,
)
from app.runtime_settings import RuntimeSettingsService


def test_runtime_settings_mini_app_url_resolution():
    service = RuntimeSettingsService(ttl_seconds=30)

    with patch(
        "app.runtime_settings.api_client.get_settings",
        new=AsyncMock(
            return_value={
                "TELEGRAM_MINI_APP_ENABLED": "false",
                "TELEGRAM_MINI_APP_URL": "https://ember.example.com/",
            }
        ),
    ):
        assert asyncio.run(service.get_mini_app_url()) == ""

    service_enabled = RuntimeSettingsService(ttl_seconds=30)
    with patch(
        "app.runtime_settings.api_client.get_settings",
        new=AsyncMock(
            return_value={
                "TELEGRAM_MINI_APP_ENABLED": "true",
                "TELEGRAM_MINI_APP_URL": "https://ember.example.com///",
            }
        ),
    ):
        assert asyncio.run(service_enabled.get_mini_app_url()) == "https://ember.example.com"

    service_http = RuntimeSettingsService(ttl_seconds=30)
    with patch(
        "app.runtime_settings.api_client.get_settings",
        new=AsyncMock(
            return_value={
                "TELEGRAM_MINI_APP_ENABLED": "true",
                "TELEGRAM_MINI_APP_URL": "http://ember.example.com",
            }
        ),
    ):
        assert asyncio.run(service_http.get_mini_app_url()) == ""


def test_keyboards_include_web_app_buttons_when_enabled():
    menu_disabled = make_main_menu_keyboard()
    assert menu_disabled.inline_keyboard[0][0].callback_data == "menu:info"

    menu_enabled = make_main_menu_keyboard("https://ember.example.com/")
    top_btn = menu_enabled.inline_keyboard[0][0]
    assert top_btn.web_app is not None
    assert top_btn.web_app.url == "https://ember.example.com"

    expiry_enabled = make_expiry_reminder_keyboard("https://ember.example.com")
    assert expiry_enabled.inline_keyboard[0][0].web_app is not None
    assert expiry_enabled.inline_keyboard[0][0].web_app.url == "https://ember.example.com/console/renewal"

    retention_enabled = make_retention_reminder_keyboard("https://ember.example.com")
    assert retention_enabled.inline_keyboard[1][0].web_app is not None
    assert retention_enabled.inline_keyboard[1][0].web_app.url == "https://ember.example.com"
