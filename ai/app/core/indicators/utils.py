"""Safe, aligned series helpers shared by all indicator modules."""
from __future__ import annotations

import math
from importlib.util import find_spec
from typing import Any, Sequence

import numpy as np
import pandas as pd

Numeric = float | int | np.floating | np.integer
Values = Sequence[Numeric] | np.ndarray | pd.Series


def as_series(values: Values) -> pd.Series:
    """Convert any numeric sequence to a float Series (empty safe)."""
    if isinstance(values, pd.Series):
        return values.astype("float64").reset_index(drop=True)
    arr = np.asarray(values, dtype="float64").ravel()
    return pd.Series(arr)


def as_array(values: Values) -> np.ndarray:
    return as_series(values).to_numpy(dtype="float64", copy=False)


def safe_last(values: Values | None, default: float = 0.0) -> float:
    """Last finite element, or ``default`` for empty/NaN input."""
    if values is None or len(values) == 0:
        return default
    arr = as_array(values)
    for value in arr[::-1]:
        if math.isfinite(float(value)):
            return float(value)
    return default


def at(values: Values | None, index: int, default: float = 0.0) -> float:
    """Index into an array without raising on short arrays / NaNs."""
    if values is None or index < 0 or index >= len(values):
        return default
    value = float(as_array(values)[index])
    return value if math.isfinite(value) else default


def safe_divide(
    numerator: Values, denominator: Values, fill: float = 0.0
) -> np.ndarray:
    """Element-wise division where zero/NaN denominators produce ``fill``."""
    a, b = as_array(numerator), as_array(denominator)
    n = max(len(a), len(b))
    if n == 0:
        return np.empty(0, dtype="float64")
    aa = np.pad(a, (0, n - len(a)), constant_values=np.nan)
    bb = np.pad(b, (0, n - len(b)), constant_values=np.nan)
    with np.errstate(divide="ignore", invalid="ignore"):
        out = np.divide(aa, bb)
    out[~np.isfinite(out)] = fill
    return out


def sma(values: Values, period: int) -> np.ndarray:
    """Simple moving average, NaN during warm-up, aligned to input length."""
    series = as_series(values)
    period = max(1, int(period))
    return series.rolling(period, min_periods=period).mean().to_numpy(dtype="float64")


def ema(values: Values, period: int) -> np.ndarray:
    """Exponential moving average (adjust=False), aligned to input length."""
    series = as_series(values)
    period = max(1, int(period))
    return series.ewm(span=period, adjust=False, min_periods=period).mean().to_numpy(
        dtype="float64"
    )


def wilder_smooth(values: Values, period: int) -> np.ndarray:
    """Wilder's smoothing (used by RSI/ADX/ATR), aligned to input."""
    arr = as_array(values)
    n = len(arr)
    period = max(1, int(period))
    if n == 0:
        return np.empty(0, dtype="float64")
    out = np.full(n, np.nan, dtype="float64")
    if n < period:
        return out
    seed = np.nanmean(arr[:period])
    out[period - 1] = seed
    for i in range(period, n):
        current = arr[i]
        out[i] = out[i - 1] - out[i - 1] / period + (current if np.isfinite(current) else 0.0)
    return out


def rolling_std(values: Values, period: int) -> np.ndarray:
    return (
        as_series(values)
        .rolling(max(1, int(period)), min_periods=max(1, int(period)))
        .std(ddof=0)
        .to_numpy(dtype="float64")
    )


def rolling_max(values: Values, period: int) -> np.ndarray:
    return (
        as_series(values)
        .rolling(max(1, int(period)), min_periods=1)
        .max()
        .to_numpy(dtype="float64")
    )


def rolling_min(values: Values, period: int) -> np.ndarray:
    return (
        as_series(values)
        .rolling(max(1, int(period)), min_periods=1)
        .min()
        .to_numpy(dtype="float64")
    )


def crossover(a: Values, b: Values) -> np.ndarray:
    """Bool array: ``a`` crosses from <= ``b`` to > ``b`` at this bar."""
    av, bv = as_array(a), as_array(b)
    n = max(len(av), len(bv))
    if n == 0:
        return np.empty(0, dtype=bool)
    out = np.zeros(n, dtype=bool)
    if n < 2:
        return out
    av = np.pad(av, (n - len(av), 0), constant_values=np.nan)
    bv = np.pad(bv, (n - len(bv), 0), constant_values=np.nan)
    out[1:] = (av[:-1] <= bv[:-1]) & (av[1:] > bv[1:])
    return out


def crossunder(a: Values, b: Values) -> np.ndarray:
    av, bv = as_array(a), as_array(b)
    n = max(len(av), len(bv))
    if n == 0:
        return np.empty(0, dtype=bool)
    out = np.zeros(n, dtype=bool)
    if n < 2:
        return out
    av = np.pad(av, (n - len(av), 0), constant_values=np.nan)
    bv = np.pad(bv, (n - len(bv), 0), constant_values=np.nan)
    out[1:] = (av[:-1] >= bv[:-1]) & (av[1:] < bv[1:])
    return out


def ridge_detection(values: Values, window: int = 2, mode: str = "both") -> np.ndarray:
    """Indices of fractal pivot highs/lows (a ridge with ``window`` neighbours).

    Endpoints are excluded; short/constant series simply return no pivots.
    """
    arr = as_array(values)
    n = len(arr)
    w = max(1, int(window))
    if n < 2 * w + 1:
        return np.empty(0, dtype=int)
    highs: list[int] = []
    lows: list[int] = []
    for i in range(w, n - w):
        left, right = arr[i - w : i], arr[i + 1 : i + w + 1]
        if not (np.isfinite(left).all() and np.isfinite(right).all()):
            continue
        if arr[i] > left.max() and arr[i] > right.max():
            highs.append(i)
        if arr[i] < left.min() and arr[i] < right.min():
            lows.append(i)
    if mode == "high":
        return np.asarray(highs, dtype=int)
    if mode == "low":
        return np.asarray(lows, dtype=int)
    return np.asarray(sorted(highs + lows), dtype=int)


def linear_regression_slope(values: Values, window: int = 10) -> np.ndarray:
    """Rolling OLS slope per bar; NaN during warm-up, aligned to input."""
    arr = as_array(values)
    n = len(arr)
    w = max(2, int(window))
    out = np.full(n, np.nan, dtype="float64")
    if n < w:
        return out
    x = np.arange(w, dtype="float64")
    xc = x - x.mean()
    denom = float(xc @ xc)
    if denom <= 0:
        return out
    # Replace NaNs with the series mean so a short gap cannot poison every window.
    clean = np.where(np.isfinite(arr), arr, np.nanmean(arr) if np.isfinite(arr).any() else 0.0)
    windows = np.lib.stride_tricks.sliding_window_view(clean, w)
    slopes = (windows @ xc) / denom
    out[w - 1 :] = slopes
    return out


def finite(values: Values, fill: float = 0.0) -> np.ndarray:
    """Replace NaN/inf with ``fill`` (for feature matrices and scorers)."""
    arr = as_array(values).copy()
    arr[~np.isfinite(arr)] = fill
    return arr


def talib_available() -> bool:
    """True when the optional TA-Lib wheel happens to be installed."""
    try:
        return find_spec("talib") is not None
    except (ImportError, ValueError):  # pragma: no cover - defensive
        return False


def describe(values: Values) -> dict[str, Any]:
    """Tiny summary used by debug logs (never dumps a whole dataframe)."""
    arr = as_array(values)
    return {
        "n": int(len(arr)),
        "last": safe_last(arr),
        "min": float(np.nanmin(arr)) if len(arr) and np.isfinite(arr).any() else 0.0,
        "max": float(np.nanmax(arr)) if len(arr) and np.isfinite(arr).any() else 0.0,
    }
