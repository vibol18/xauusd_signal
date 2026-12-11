"""Volatility indicators: Bollinger Bands, ATR/trails, historical volatility."""
from __future__ import annotations

import numpy as np

from .trend import true_range
from .utils import Values, as_array, rolling_std, safe_divide, sma, wilder_smooth


def bollinger(
    values: Values, period: int = 20, deviations: float = 2.0
) -> dict[str, np.ndarray]:
    """Bollinger Bands with %B, bandwidth and squeeze flag."""
    arr = as_array(values)
    period = max(2, int(period))
    middle = sma(arr, period)
    sigma = rolling_std(arr, period)
    upper = middle + deviations * sigma
    lower = middle - deviations * sigma
    width = upper - lower
    percent_b = safe_divide(arr - lower, width, fill=0.5)
    bandwidth = safe_divide(width, middle, fill=0.0) * 100.0
    median_bandwidth = np.full(len(arr), np.nan, dtype="float64")
    if len(arr) >= period:
        valid = bandwidth[np.isfinite(bandwidth)]
        if valid.size:
            median_bandwidth[:] = float(np.median(valid))
    squeeze = np.isfinite(bandwidth) & (bandwidth <= median_bandwidth * 0.85)
    return {
        "upper": upper,
        "middle": middle,
        "lower": lower,
        "percentB": percent_b,
        "bandwidth": bandwidth,
        "squeeze": squeeze,
    }


def atr(high: Values, low: Values, close: Values, period: int = 14) -> np.ndarray:
    """Wilder ATR, aligned to input length."""
    tr = true_range(high, low, close)
    line = wilder_smooth(tr, max(1, int(period)))
    return np.nan_to_num(line, nan=0.0, posinf=0.0, neginf=0.0)


def atr_trails(
    close: Values, atr_values: Values, multiplier: float = 2.0
) -> dict[str, np.ndarray]:
    """Causal parabolic-style ATR trailing stops for long and short."""
    c = as_array(close)
    a = as_array(atr_values)
    n = len(c)
    long_trail = np.full(n, np.nan, dtype="float64")
    short_trail = np.full(n, np.nan, dtype="float64")
    best_long, best_short = -np.inf, np.inf
    for i in range(n):
        atr_i = a[i] if i < len(a) and np.isfinite(a[i]) else 0.0
        if np.isfinite(c[i]):
            best_long = max(best_long, c[i] - multiplier * atr_i)
            best_short = min(best_short, c[i] + multiplier * atr_i)
        long_trail[i] = best_long if np.isfinite(best_long) else np.nan
        short_trail[i] = best_short if np.isfinite(best_short) else np.nan
    return {"long": long_trail, "short": short_trail}


def historical_volatility(values: Values, period: int = 20) -> np.ndarray:
    """Rolling standard deviation of log returns, in percent per bar."""
    arr = as_array(values)
    n = len(arr)
    period = max(2, int(period))
    out = np.full(n, 0.0, dtype="float64")
    if n < 3:
        return out
    with np.errstate(divide="ignore", invalid="ignore"):
        log_returns = np.diff(np.log(np.clip(arr, 1e-12, None)))
    log_returns = np.nan_to_num(log_returns, nan=0.0, posinf=0.0, neginf=0.0)
    sigma = rolling_std(log_returns, period - 1)
    out[1:] = np.nan_to_num(sigma * 100.0, nan=0.0)
    return out


__all__ = ["atr", "atr_trails", "bollinger", "historical_volatility"]
