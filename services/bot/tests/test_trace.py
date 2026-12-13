import contextvars
import io
import logging
import re
import unittest

from app import trace


def _run_isolated(fn):
    """在独立 Context 中执行，避免 traceId 泄漏到其他用例。"""
    return contextvars.copy_context().run(fn)


class TraceIdValueTestCase(unittest.TestCase):
    def test_new_trace_id_is_16_lowercase_hex_and_random(self) -> None:
        first = trace.new_trace_id()
        self.assertRegex(first, r"^[0-9a-f]{16}$")
        self.assertNotEqual(first, trace.new_trace_id())

    def test_is_valid_trace_id_enforces_shared_contract(self) -> None:
        for value in ("a", "bot-notify-12", "A.b_c-9", "x" * 64):
            self.assertTrue(trace.is_valid_trace_id(value), value)
        for value in (None, "", "x" * 65, "a b", "a\nb", "a=b", "中文", "abc\n"):
            self.assertFalse(trace.is_valid_trace_id(value), repr(value))

    def test_start_trace_accepts_valid_external_value(self) -> None:
        def scenario():
            return trace.start_trace("bot-notify-7"), trace.get_trace_id()

        self.assertEqual(_run_isolated(scenario), ("bot-notify-7", "bot-notify-7"))

    def test_start_trace_replaces_invalid_or_missing_external_value(self) -> None:
        for external in (None, "", "bad value", "x" * 65):
            def scenario(external=external):
                trace.set_trace_id("previous")
                return trace.start_trace(external), trace.get_trace_id()

            started, current = _run_isolated(scenario)
            self.assertRegex(started, r"^[0-9a-f]{16}$")
            self.assertEqual(current, started)

    def test_ensure_trace_id_reuses_existing_and_generates_when_empty(self) -> None:
        def reuse():
            trace.set_trace_id("existing-id")
            return trace.ensure_trace_id(), trace.get_trace_id()

        def generate():
            return trace.get_trace_id(), trace.ensure_trace_id(), trace.get_trace_id()

        self.assertEqual(_run_isolated(reuse), ("existing-id", "existing-id"))
        before, ensured, after = _run_isolated(generate)
        self.assertIsNone(before)
        self.assertRegex(ensured, r"^[0-9a-f]{16}$")
        self.assertEqual(after, ensured)


class TraceLogHandlerTestCase(unittest.TestCase):
    def _emit(self, logger_name: str, message: str) -> str:
        stream = io.StringIO()
        handler = trace.attach_trace_logging(
            logging.StreamHandler(stream),
            "%(levelname)s %(name)s: %(message)s",
        )
        test_logger = logging.Logger(logger_name, level=logging.INFO)
        test_logger.addHandler(handler)
        test_logger.info(message)
        return stream.getvalue().rstrip("\n")

    def test_output_appends_dash_without_trace_id(self) -> None:
        line = _run_isolated(lambda: self._emit("app.server", "code=started"))
        self.assertEqual(line, "INFO app.server: code=started traceId=-")

    def test_output_appends_current_trace_id(self) -> None:
        def scenario():
            trace.set_trace_id("0123456789abcdef")
            return self._emit("app.server", "code=started")

        self.assertEqual(_run_isolated(scenario), "INFO app.server: code=started traceId=0123456789abcdef")

    def test_third_party_logger_records_format_without_error(self) -> None:
        def scenario():
            trace.set_trace_id("0123456789abcdef")
            return self._emit("httpx", "HTTP Request: GET")

        line = _run_isolated(scenario)
        self.assertTrue(re.fullmatch(r"INFO httpx: HTTP Request: GET traceId=0123456789abcdef", line), line)


if __name__ == "__main__":
    unittest.main()
