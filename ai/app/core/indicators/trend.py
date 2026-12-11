"""Trend indicators: EMA stack, MACD, ADX, Ichimoku, Supertrend, VWAP."""
from __future__ import annotations

import numpy as np
import pandas as pd

from .utils import Values, as_array, as_series, ema, rolling_max, rolling_min, wilder_smooth

EMA_PERIODS = (9, 21, 50, 200)


def ema_stack(values: Values) -> dict[str, np.ndarray]:
    """EMAs 9/21/50/200, all aligned to the input length."""
    return {f"ema{period}": ema(values, period) for period in EMA_PERIODS}


def macd(
    values: Values, fast: int = 12, slow: int = 26, signal: int = 9
) -> dict[str, np.ndarray]:
    series = as_series(values)
    fast_line = series.ewm(span=fast, adjust=False, min_periods=fast).mean()
    slow_line = series.ewm(span=slow, adjust=False, min_periods=slow).mean()
    line = fast_line - slow_line
    signal_line = line.ewm(span=signal, adjust=False, min_periods=signal).mean()
    return {
        "macd": line.to_numpy(dtype="float64"),
        "signal": signal_line.to_numpy(dtype="float64"),
        "histogram": (line - signal_line).to_numpy(dtype="float64"),
    }


def true_range(high: Values, low: Values, close: Values) -> np.ndarray:
    h, l, c = as_array(high), as_array(low), as_array(close)
    n = max(len(h), len(l), len(c))
    if n == 0:
        return np.empty(0, dtype="float64")
    prev_close = np.concatenate(([c[0] if len(c) else 0.0], c[:-1]))
    tr = np.maximum.reduce(
        [h - l, np.abs(h - prev_close), np.abs(l - prev_close)]
    )
    return np.nan_to_num(tr, nan=0.0, posinf=0.0, neginf=0.0)


def adx(
    high: Values, low: Values, close: Values, period: int = 14
) -> dict[str, np.ndarray]:
    """Wilder ADX with +DI/-DI. Warm-up values are NaN, never exceptions."""
    h, l, c = as_array(high), as_array(low), as_array(close)
    n = min(len(h), len(l), len(c))
    if n == 0:
        empty = np.empty(0, dtype="float64")
        return {"adx": empty, "plus_di": empty.copy(), "minus_di": empty.copy()}
    h, l, c = h[:n], l[:n], c[:n]
    period = max(1, int(period))
    prev_h = np.concatenate(([h[0]], h[:-1]))
    prev_l = np.concatenate(([l[0]], l[:-1]))
    up = h - prev_h
    down = prev_l - l
    plus_dm = np.where((up > down) & (up > 0), up, 0.0)
    minus_dm = np.where((down > up) & (down > 0), down, 0.0)
    tr = true_range(h, l, c)
    atr = wilder_smooth(tr, period)
    plus_smooth = wilder_smooth(plus_dm, period)
    minus_smooth = wilder_smooth(minus_dm, period)
    with np.errstate(divide="ignore", invalid="ignore"):
        plus_di = 100.0 * plus_smooth / atr
        minus_di = 100.0 * minus_smooth / atr
        dx = 100.0 * np.abs(plus_di - minus_di) / (plus_di + minus_di)
    plus_di = np.nan_to_num(plus_di, nan=0.0)
    minus_di = np.nan_to_num(minus_di, nan=0.0)
    adx_line = wilder_smooth(np.nan_to_num(dx, nan=0.0), period)
    return {
        "adx": adx_line,
        "plus_di": plus_di,
        "minus_di": minus_di,
    }


def ichimoku(
    high: Values,
    low: Values,
    close: Values | None = None,
    conversion: int = 9,
    base: int = 26,
    span_b: int = 52,
    displacement: int = 26,
) -> dict[str, np.ndarray]:
    """Ichimoku cloud.

    Senkou spans are shifted *back* 26 bars so the cloud shown at bar t only
    uses data available at t (causal / no look-ahead). Chikou is reported as
    the current close; the traditional +26 shift would be forward-looking.
    """
    h, l = as_series(high), as_series(low)
    tenkan = (rolling_max(h, conversion) + rolling_min(l, conversion)) / 2.0
    kijun = (rolling_max(h, base) + rolling_min(l, base)) / 2.0
    span_a = ((tenkan + kijun) / 2.0).shift(displacement)
    span_b_line = (rolling_max(h, span_b) + rolling_min(l, span_b)) / 2.0
    span_b_line = span_b_line.shift(displacement)
    chikou = as_array(close) if close is not None else np.asarray(h, dtype="float64")
    return {
        "tenkan": tenkan.to_numpy(dtype="float64"),
        "kijun": kijun.to_numpy(dtype="float64"),
        "senkou_a": span_a.to_numpy(dtype="float64"),
        "senkou_b": span_b_line.to_numpy(dtype="float64"),
        "chikou": chikou[: len(h)],
    }


def supertrend(
    high: Values, low: Values, close: Values, period: int = 10, multiplier: float = 3.0
) -> dict[str, np.ndarray]:
    """Supertrend line and +1/-1 direction, iterative and causal."""
    from .volatility import atr as atr_indicator

    h, l, c = as_array(high), as_array(low), as_array(close)
    n = min(len(h), len(l), len(c))
    if n == 0:
        empty = np.empty(0, dtype="float64")
        return {"supertrend": empty, "direction": np.empty(0, dtype="float64"), "flip": np.empty(0, dtype=bool)}
    h, l, c = h[:n], l[:n], c[:n]
    atr_line = atr_indicator(h, l, c, period)
    midpoint = (h + l) / 2.0
    basic_upper = midpoint + multiplier * atr_line
    basic_lower = midpoint - multiplier * atr_line
    final_upper = np.full(n, np.nan, dtype="float64")
    final_lower = np.full(n, np.nan, dtype="float64")
    direction = np.ones(n, dtype="float64")
    flip = np.zeros(n, dtype=bool)
    for i in range(n):
        if i == 0 or not np.isfinite(final_upper[i - 1]):
            final_upper[i], final_lower[i] = basic_upper[i], basic_lower[i]
            direction[i] = 1.0 if c[i] >= midpoint[i] else -1.0
            continue
        final_upper[i] = (
            basic_upper[i]
            if basic_upper[i] < final_upper[i - 1] or c[i - 1] > final_upper[i - 1]
            else final_upper[i - 1]
        )
        final_lower[i] = (
            basic_lower[i]
            if basic_lower[i] > final_lower[i - 1] or c[i - 1] < final_lower[i - 1]
            else final_lower[i - 1]
        )
        if c[i] > final_upper[i - 1]:
            direction[i] = 1.0
        elif c[i] < final_lower[i - 1]:
            direction[i] = -1.0
        else:
            direction[i] = direction[i - 1]
        flip[i] = direction[i] != direction[i - 1]
    line = np.where(direction > 0, final_lower, final_upper)
    return {
        "supertrend": np.nan_to_num(line, nan=0.0),
        "direction": direction,
        "flip": flip,
    }


def vwap(
    high: Values,
    low: Values,
    close: Values,
    volume: Values,
    anchor_period: int = 0,
) -> np.ndarray:
    """Cumulative (optionally anchored) volume-weighted average price."""
    h, l, c = as_array(high), as_array(low), as_array(close)
    n = min(len(h), len(l), len(c))
    if n == 0:
        return np.empty(0, dtype="float64")
    h, l, c = h[:n], l[:n], c[:n]
    vol = as_array(volume)[:n]
    vol = np.where(np.isfinite(vol) & (vol > 0), vol, 1.0)
    typical = (h + l + c) / 3.0
    pv = typical * vol
    if anchor_period and anchor_period > 0:
        groups = np.arange(n) // int(anchor_period)
        series_pv = pd.Series(pv).groupby(groups).cumsum()
        series_vol = pd.Series(vol).groupby(groups).cumsum()
    else:
        series_pv, series_vol = pd.Series(pv).cumsum(), pd.Series(vol).cumsum()
    result = (series_pv / series_vol.replace(0, np.nan)).to_numpy(dtype="float64")
    return np.nan_to_num(result, nan=float(typical[0]))
