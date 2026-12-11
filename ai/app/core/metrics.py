"""Prometheus counters/histograms exposed at GET /metrics."""
from __future__ import annotations

from prometheus_client import Counter, Gauge, Histogram

ANALYZE_REQUESTS = Counter("ai_analyze_requests_total", "POST /analyze calls")
ANALYZE_FAILURES = Counter("ai_analyze_failures_total", "Analyze calls that fell back to noTrade")
ANALYZE_LATENCY = Histogram(
    "ai_analyze_latency_seconds", "End-to-end /analyze latency", buckets=(0.005, 0.02, 0.05, 0.1, 0.2, 1.0)
)
SIGNALS_EMITTED = Counter("ai_signals_emitted_total", "Signals emitted")
NO_TRADES_EMITTED = Counter("ai_no_trades_emitted_total", "No-trade decisions emitted")
BACKTESTS = Counter("ai_backtests_total", "Backtests executed")
TRAININGS = Counter("ai_trainings_total", "Retrain jobs executed")
ACTIVE_MODEL = Gauge("ai_active_model_info", "Active model version (label)", ["version"])


def record_analysis(response: object) -> None:
    if getattr(response, "signal", None) is not None:
        SIGNALS_EMITTED.inc()
    else:
        NO_TRADES_EMITTED.inc()


__all__ = [
    "ACTIVE_MODEL",
    "ANALYZE_FAILURES",
    "ANALYZE_LATENCY",
    "ANALYZE_REQUESTS",
    "BACKTESTS",
    "SIGNALS_EMITTED",
    "TRAININGS",
    "record_analysis",
]
