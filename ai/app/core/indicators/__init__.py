"""Indicator facade: one call computes a full, aligned IndicatorSet."""
from __future__ import annotations

import logging

import numpy as np

from app.core.market import BarData, IndicatorSet

from . import momentum, trend, volatility, volume

logger = logging.getLogger(__name__)


def _empty(values: dict[str, np.ndarray], n: int) -> dict[str, np.ndarray]:
    out: dict[str, np.ndarray] = {}
    for key in values:
        arr = np.asarray(values[key], dtype="float64")
        if arr.ndim == 0:
            arr = np.full(n, float(arr), dtype="float64")
        elif len(arr) < n:
            arr = np.pad(arr, (0, n - len(arr)), constant_values=np.nan)
        elif len(arr) > n:
            arr = arr[:n]
        out[key] = arr
    return out


def compute_indicators(bars: BarData) -> IndicatorSet:
    """Compute every indicator used by concepts/ML, tolerant of short data.

    Each family is isolated so one failure cannot break the whole analysis.
    """
    result = IndicatorSet()
    n = len(bars)
    if n == 0:
        return result
    h, l, c, v = bars.high, bars.low, bars.close, bars.volume

    def guarded(name: str, fn):  # type: ignore[no-untyped-def]
        try:
            return fn()
        except Exception as exc:  # pragma: no cover - defensive at runtime
            logger.warning("indicator %s failed: %s", name, exc)
            return None

    ema_values = guarded("ema", lambda: trend.ema_stack(c))
    result.ema = _empty(ema_values, n) if ema_values else {}
    macd_values = guarded("macd", lambda: trend.macd(c))
    result.macd = _empty(macd_values, n) if macd_values else {}
    adx_values = guarded("adx", lambda: trend.adx(h, l, c))
    result.adx = _empty(adx_values, n) if adx_values else {}
    ichimoku_values = guarded("ichimoku", lambda: trend.ichimoku(h, l, c))
    result.ichimoku = _empty(ichimoku_values, n) if ichimoku_values else {}
    supertrend_values = guarded("supertrend", lambda: trend.supertrend(h, l, c))
    result.supertrend = _empty(supertrend_values, n) if supertrend_values else {}
    vwap_values = guarded("vwap", lambda: trend.vwap(h, l, c, v))
    result.vwap = {"vwap": vwap_values} if vwap_values is not None else {}
    rsi_values = guarded("rsi", lambda: momentum.rsi(c))
    result.rsi = {"rsi": rsi_values} if rsi_values is not None else {}
    stoch_values = guarded("stoch_rsi", lambda: momentum.stochastic_rsi(c))
    result.stoch_rsi = _empty(stoch_values, n) if stoch_values else {}
    bb_values = guarded("bollinger", lambda: volatility.bollinger(c))
    result.bollinger = _empty(bb_values, n) if bb_values else {}
    atr_values = guarded("atr", lambda: volatility.atr(h, l, c))
    result.atr = {"atr": atr_values} if atr_values is not None else {}
    trails = guarded("atr_trails", lambda: volatility.atr_trails(c, atr_values or np.zeros(n)))
    result.atr_trails = _empty(trails, n) if trails else {}
    hv_values = guarded("hv", lambda: volatility.historical_volatility(c))
    result.hv = {"hv": hv_values} if hv_values is not None else {}
    obv_values = guarded("obv", lambda: volume.obv(c, v))
    result.obv = {"obv": obv_values} if obv_values is not None else {}
    profile = guarded("volume_profile", lambda: volume.volume_profile(h, l, c, v))
    result.volume_profile = profile or {}
    return result


__all__ = ["compute_indicators", "momentum", "trend", "volatility", "volume"]
