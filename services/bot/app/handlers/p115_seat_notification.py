import logging

logger = logging.getLogger(__name__)

# 私聊内容只由事件与接收方决定，不显示其他成员的身份或账号状态。
_MESSAGES = {
    "host": {
        "joined": "有新乘客加入了你的 115 车队。",
        "left": "有乘客退出了你的 115 车队，车位已释放。",
        "removed": "你的 115 车队已移除一名乘客，车位已释放。",
        "closed": "你的 115 车队已解散，共享已关闭。",
        "paused": "你的 115 车队有车位暂停服务，已保留乘客名额。",
        "resumed": "你的 115 车队有车位恢复服务。",
    },
    "passenger": {
        "joined": "你已加入 115 车队，可在账号中心查看车位。",
        "left": "你已退出 115 车队。",
        "removed": "你已被移出 115 车队。",
        "closed": "你加入的 115 车队已解散。",
        "paused": "你的 115 车位暂时不可用，名额已保留。",
        "resumed": "你的 115 车位已恢复服务。",
    },
}


async def send_seat_notification(bot, data: object) -> dict | None:
    if not isinstance(data, dict):
        return None
    chat_id = data.get("telegramId")
    recipient = data.get("recipient")
    event = data.get("event")
    if type(chat_id) is not int or not 0 < chat_id < 2**63:
        return None
    if not isinstance(recipient, str) or not isinstance(event, str):
        return None
    text = _MESSAGES.get(recipient, {}).get(event)
    if text is None:
        return None

    try:
        await bot.send_message(chat_id=chat_id, text=text)
    except Exception as exc:
        logger.error("115 车位通知失败 event=%s recipient=%s error=%s", event, recipient, type(exc).__name__)
        return {"ok": False, "sent": False, "error": "send_failed"}
    return {"ok": True, "sent": True}
