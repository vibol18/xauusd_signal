"""Momentum indicators: RSI 14, Stochastic RSI and divergence detection."""
from __future__ import annotations

from typing import Any

import numpy as np

from .utils import Values, as_array, ridge_detection, safe_last, wilder_smooth


def rsi(values: Values, period: int = 14) -> np.ndarray:
    """Wilder RSI, aligned to input length (NaN during warm-up)."""
    arr = as_array(values)
    n = len(arr)
    period = max(1, int(period))
    out = np.full(n, np.nan, dtype="float64")
    if n <= period:
        return out
    delta = np.diff(arr)
    gains = np.where(delta > 0, delta, 0.0)
    losses = np.where(delta < 0, -delta, 0.0)
    avg_gain = wilder_smooth(gains, period)
    avg_loss = wilder_smooth(losses, period)
    start = period  # first smoothed value sits at index period-1 of delta
    for i in range(start, n):
        gain, loss = avg_gain[i - 1], avg_loss[i - 1]
        if not np.isfinite(gain) or not np.isfinite(loss):
            continue
        if loss == 0:
            out[i] = 100.0 if gain > 0 else 50.0
        else:
            rs = gain / loss
            out[i] = 100.0 - 100.0 / (1.0 + rs)
    return out


def stochastic_rsi(
    values: Values, rsi_period: int = 14, stoch_period: int = 14, k_smooth: int = 3, d_smooth: int = 3
) -> dict[str, np.ndarray]:
    """Stochastic RSI %K/%D, aligned to input length."""
    rsi_line = rsi(values, rsi_period)
    arr = as_array(values)
    n = len(arr)
    if n == 0:
        empty = np.empty(0, dtype="float64")
        return {"k": empty, "d": empty.copy(), "rsi": empty.copy()}
    raw = np.full(n, np.nan, dtype="float64")
    window = max(1, int(stoch_period))
    for i in range(n):
        if not np.isfinite(rsi_line[i]) or i < window - 1:
            continue
        segment = rsi_line[i - window + 1 : i + 1]
        low, high = np.nanmin(segment), np.nanmax(segment)
        raw[i] = 50.0 if high - low < 1e-12 else 100.0 * (rsi_line[i] - low) / (high - low)
    k_series = _rolling_mean_nan(raw, max(1, k_smooth))
    d_series = _rolling_mean_nan(k_series, max(1, d_smooth))
    return {"k": k_series, "d": d_series, "rsi": rsi_line}


def _rolling_mean_nan(values: np.ndarray, window: int) -> np.ndarray:
    out = np.full(len(values), np.nan, dtype="float64")
    finite_indices = [i for i, v in enumerate(values) if np.isfinite(v)]
    if not finite_indices:
        return out
    for pos, i in enumerate(finite_indices):
        start = max(0, pos - window + 1)
        chunk = values[finite_indices[start : pos + 1]]
        out[i] = float(np.mean(chunk))
    return out


def detect_divergence(
    close: Values,
    rsi_values: Values,
    lookback: int = 30,
    window: int = 2,
) -> dict[str, Any]:
    """Detect RSI divergence using confirmed swing pivots (no look-ahead)."""
    price, oscillator = as_array(close), as_array(rsi_values)
    n = min(len(price), len(oscillator))
    result: dict[str, Any] = {
        "bullish": False,
        "bearish": False,
        "strength": 0.0,
        "detail": "no confirmed RSI divergence",
    }
    if n < 10:
        return result
    price, oscillator = price[:n], oscillator[:n]
    start = max(0, n - max(10, int(lookback)))
    price_lows = [i for i in ridge_detection(price[start:], window, "low") if np.isfinite(oscillator[start + i])]
    price_highs = [i for i in ridge_detection(price[start:], window, "high") if np.isfinite(oscillator[start + i])]
    price_lows = [i + start for i in price_lows]
    price_highs = [i + start for i in price_highs]

    if len(price_lows) >= 2:
        older, recent = price_lows[-2], price_lows[-1]
        if price[recent] < price[older] and oscillator[recent] > oscillator[older]:
            strength = min(
                100.0,
                40.0 + 12.0 * (oscillator[recent] - oscillator[older])
                + 8.0 * (price[older] - price[recent]) / max(price[older], 1e-9) * 100.0,
            )
            result.update(
                bullish=True,
                strength=float(strength),
                detail=(
                    f"Bullish RSI divergence: price lower low {price[recent]:.2f} "
                    f"vs {price[older]:.2f}, RSI higher low "
                    f"{oscillator[recent]:.1f} vs {oscillator[older]:.1f}"
                ),
            )
    if len(price_highs) >= 2:
        older, recent = price_highs[-2], price_highs[-1]
        if price[recent] > price[older] and oscillator[recent] < oscillator[older]:
            strength = min(
                100.0,
                40.0 + 12.0 * (oscillator[older] - oscillator[recent])
                + 8.0 * (price[recent] - price[older]) / max(price[older], 1e-9) * 100.0,
            )
            result.update(
                bearish=True,
                strength=float(strength),
                detail=(
                    f"Bearish RSI divergence: price higher high {price[recent]:.2f} "
                    f"vs {price[older]:.2f}, RSI lower high "
                    f"{oscillator[recent]:.1f} vs {oscillator[older]:.1f}"
                ),
            )
    return result


__all__ = ["detect_divergence", "rsi", "stochastic_rsi", "safe_last"]
