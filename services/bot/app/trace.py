"""日志链路 traceId：按 asyncio 上下文保存，并注入到日志记录。"""

import logging
import re
import secrets
from contextvars import ContextVar

TRACE_HEADER = "X-Request-Id"
MISSING_TRACE_ID = "-"

_EXTERNAL_TRACE_ID_PATTERN = re.compile(r"[A-Za-z0-9._-]{1,64}")
_trace_id: ContextVar[str | None] = ContextVar("ember_trace_id", default=None)


def new_trace_id() -> str:
    """生成 16 位小写十六进制随机 traceId。"""
    return secrets.token_hex(8)


def is_valid_trace_id(value: str | None) -> bool:
    """判断外部传入的 traceId 是否符合与 API 约定的格式。"""
    return bool(value) and _EXTERNAL_TRACE_ID_PATTERN.fullmatch(value) is not None


def get_trace_id() -> str | None:
    """返回当前上下文的 traceId，未设置时为 None。"""
    return _trace_id.get()


def set_trace_id(value: str) -> None:
    """把 traceId 写入当前上下文；之后创建的 asyncio 任务会继承该值。"""
    _trace_id.set(value)


def start_trace(external: str | None = None) -> str:
    """开启一条新链路：外部值格式合法时采用，否则生成新值，并覆盖当前上下文。"""
    trace_id = external if is_valid_trace_id(external) else new_trace_id()
    set_trace_id(trace_id)
    return trace_id


def ensure_trace_id() -> str:
    """当前上下文已有 traceId 时复用，否则生成并写入。"""
    trace_id = get_trace_id()
    if trace_id is None:
        trace_id = new_trace_id()
        set_trace_id(trace_id)
    return trace_id


class TraceIdFilter(logging.Filter):
    """为每条日志记录补 trace_id 属性，供 Formatter 的 %(trace_id)s 使用。"""

    def filter(self, record: logging.LogRecord) -> bool:
        record.trace_id = get_trace_id() or MISSING_TRACE_ID
        return True


def attach_trace_logging(handler: logging.Handler, base_format: str) -> logging.Handler:
    """给日志 handler 设置末尾带 traceId 的格式，并挂上注入过滤器。

    过滤器挂在 handler 上，第三方库和子 logger 传播过来的记录同样会被补字段。
    """
    handler.setFormatter(logging.Formatter(f"{base_format} traceId=%(trace_id)s"))
    handler.addFilter(TraceIdFilter())
    return handler
