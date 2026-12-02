import os
import sys
from pathlib import Path


BOT_ROOT = Path(__file__).resolve().parents[1]
BOT_ROOT_STR = str(BOT_ROOT)

if BOT_ROOT_STR not in sys.path:
    sys.path.insert(0, BOT_ROOT_STR)


# 在收集测试前注入无 .env 环境所需的最小默认配置，避免因导入顺序触发启动期校验失败
os.environ.setdefault("TELEGRAM_BOT_TOKEN", "test-token")
os.environ.setdefault("INTERNAL_API_SECRET", "0123456789abcdef0123456789abcdef")
os.environ.setdefault("TELEGRAM_UPDATE_MODE", "polling")
os.environ.setdefault("TELEGRAM_ADMIN_CHAT_ID", "10001")
os.environ.setdefault("API_URL", "http://localhost:8080")
