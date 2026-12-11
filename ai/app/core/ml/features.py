"""Deterministic, causal feature vectors shared by train and inference."""
from __future__ import annotations

from typing import Any

import numpy as np

from app.core.indicators.utils import as_array, linear_regression_slope
from app.core.concepts.base import ConceptContext, get

FEATURE_NAMES: tuple[str, ...] = (
    "close_vs_ema9_atr",
    "close_vs_ema21_atr",
    "close_vs_ema50_atr",
    "close_vs_ema200_atr",
    "ema9_vs_ema21_atr",
    "ema21_vs_ema50_atr",
    "ema50_vs_ema200_atr",
    "ema21_slope_atr",
    "rsi",
    "stoch_k",
    "stoch_d",
    "macd_atr",
    "macd_hist_atr",
    "adx",
    "di_spread",
    "bb_percent_b",
    "bb_bandwidth",
    "atr_pct",
    "atr_expansion",
    "historical_volatility",
    "price_vs_vwap_atr",
    "supertrend_dir",
    "supertrend_dist_atr",
    "ichimoku_cloud_position",
    "ichimoku_tenkan_kijun_atr",
    "obv_slope",
    "volume_ratio",
    "body_ratio",
    "upper_wick_ratio",
    "lower_wick_ratio",
    "return_1",
    "return_5",
    "swing_position",
    "h1_close_vs_ema21_atr",
    "h1_rsi",
    "h1_adx",
    "h1_macd_hist_atr",
    "h4_close_vs_ema21_atr",
    "h4_rsi",
    "h4_adx",
    "h4_ema9_vs_ema21_atr",
)

FEATURE_COUNT = len(FEATURE_NAMES)


def _aligned(
    timestamps: np.ndarray, values: Any, target_times: np.ndarray
) -> np.ndarray:
    """Last known higher-timeframe value at each lower-timeframe timestamp."""
    arr = as_array(values) if values is not None else np.empty(0, dtype="float64")
    n = len(target_times)
    if len(arr) == 0 or len(timestamps) == 0:
        return np.zeros(n, dtype="float64")
    positions = np.searchsorted(timestamps, target_times, side="right") - 1
    safe = np.clip(positions, 0, len(arr) - 1)
    out = np.where(positions >= 0, arr[safe], 0.0)
    return np.nan_to_num(out, nan=0.0, posinf=0.0, neginf=0.0)


def build_feature_matrix(ctx: ConceptContext) -> np.ndarray:
    """One row per primary candle using only data known at that candle."""
    cached = ctx.extras.get("feature_matrix")
    if cached is not None and getattr(cached, "shape", (0, 0))[1] == FEATURE_COUNT:
        return cached  # type: ignore[no-any-return]
    bars = ctx.primary
    n = len(bars)
    if n == 0:
        return np.empty((0, FEATURE_COUNT), dtype="float64")
    ind = ctx.indicators
    close, high, low, volume = bars.close, bars.high, bars.low, bars.volume
    atr = np.nan_to_num(as_array(ind.atr.get("atr")), nan=0.0)
    atr_safe = np.where(atr > 1e-9, atr, 1e-9)
    matrix = np.zeros((n, FEATURE_COUNT), dtype="float64")

    def col(name: str, values: Any) -> None:
        matrix[:, FEATURE_NAMES.index(name)] = np.nan_to_num(
            as_array(values)[:n], nan=0.0, posinf=0.0, neginf=0.0
        )

    def diff(name: str, a: Any, b: Any) -> None:
        col(name, (as_array(a)[:n] - as_array(b)[:n]) / atr_safe)

    diff("close_vs_ema9_atr", close, ind.ema.get("ema9"))
    diff("close_vs_ema21_atr", close, ind.ema.get("ema21"))
    diff("close_vs_ema50_atr", close, ind.ema.get("ema50"))
    diff("close_vs_ema200_atr", close, ind.ema.get("ema200"))
    diff("ema9_vs_ema21_atr", ind.ema.get("ema9"), ind.ema.get("ema21"))
    diff("ema21_vs_ema50_atr", ind.ema.get("ema21"), ind.ema.get("ema50"))
    diff("ema50_vs_ema200_atr", ind.ema.get("ema50"), ind.ema.get("ema200"))
    col("ema21_slope_atr", linear_regression_slope(ind.ema.get("ema21") or close, 8) / atr_safe)
    col("rsi", np.nan_to_num(as_array(ind.rsi.get("rsi")), nan=50.0) / 100.0)
    col("stoch_k", np.nan_to_num(as_array(ind.stoch_rsi.get("k")), nan=50.0) / 100.0)
    col("stoch_d", np.nan_to_num(as_array(ind.stoch_rsi.get("d")), nan=50.0) / 100.0)
    col("macd_atr", as_array(ind.macd.get("macd")) / atr_safe)
    col("macd_hist_atr", as_array(ind.macd.get("histogram")) / atr_safe)
    col("adx", np.nan_to_num(as_array(ind.adx.get("adx")), nan=0.0) / 100.0)
    col(
        "di_spread",
        (
            np.nan_to_num(as_array(ind.adx.get("plus_di")), nan=0.0)
            - np.nan_to_num(as_array(ind.adx.get("minus_di")), nan=0.0)
        )
        / 100.0,
    )
    col("bb_percent_b", np.nan_to_num(as_array(ind.bollinger.get("percentB")), nan=0.5))
    col("bb_bandwidth", np.nan_to_num(as_array(ind.bollinger.get("bandwidth")), nan=0.0) / 100.0)
    col("atr_pct", atr / np.where(close > 1e-9, close, 1e-9) * 100.0)
    mean_atr = np.full(n, atr[0] if len(atr) else 0.0)
    if n > 1:
        mean_atr = np.asarray(
            [np.mean(atr[max(0, i - 49) : i + 1]) for i in range(n)], dtype="float64"
        )
    col("atr_expansion", atr / np.where(mean_atr > 1e-9, mean_atr, 1e-9) - 1.0)
    col("historical_volatility", as_array(ind.hv.get("hv")) / 100.0)
    col("price_vs_vwap_atr", (close - as_array(ind.vwap.get("vwap"))) / atr_safe)
    direction = np.nan_to_num(as_array(ind.supertrend.get("direction")), nan=0.0)
    col("supertrend_dir", direction)
    col("supertrend_dist_atr", (close - as_array(ind.supertrend.get("supertrend"))) * direction / atr_safe)
    span_a = np.nan_to_num(as_array(ind.ichimoku.get("senkou_a")), nan=0.0)
    span_b = np.nan_to_num(as_array(ind.ichimoku.get("senkou_b")), nan=0.0)
    cloud_top, cloud_bottom = np.maximum(span_a, span_b), np.minimum(span_a, span_b)
    col(
        "ichimoku_cloud_position",
        np.where(close > cloud_top, 1.0, np.where(close < cloud_bottom, -1.0, 0.0))
        * (span_a > span_b).astype("float64"),
    )
    col("ichimoku_tenkan_kijun_atr", (span_a - span_b) / atr_safe)
    obv = as_array(ind.obv.get("obv"))
    obv_shift = np.concatenate((np.zeros(min(5, n)), obv[: max(0, n - 5)]))
    col("obv_slope", (obv - obv_shift) / np.where(volume > 1e-9, volume, 1e-9))
    vol_mean = np.asarray(
        [np.mean(volume[max(0, i - 19) : i + 1]) for i in range(n)], dtype="float64"
    )
    col("volume_ratio", volume / np.where(vol_mean > 1e-9, vol_mean, 1e-9))
    span = np.maximum(high - low, 1e-9)
    col("body_ratio", np.abs(close - bars.open) / span)
    col("upper_wick_ratio", (high - np.maximum(bars.open, close)) / span)
    col("lower_wick_ratio", (np.minimum(bars.open, close) - low) / span)
    returns_1 = np.zeros(n, dtype="float64")
    returns_5 = np.zeros(n, dtype="float64")
    returns_1[1:] = (close[1:] / np.where(close[:-1] > 1e-9, close[:-1], 1e-9) - 1.0) * 100.0
    returns_5[5:] = (close[5:] / np.where(close[:-5] > 1e-9, close[:-5], 1e-9) - 1.0) * 100.0
    col("return_1", returns_1)
    col("return_5", returns_5)
    swing = np.zeros(n, dtype="float64")
    for i in range(n):
        lo = float(np.min(low[max(0, i - 19) : i + 1]))
        hi = float(np.max(high[max(0, i - 19) : i + 1]))
        swing[i] = (close[i] - lo) / max(hi - lo, 1e-9)
    col("swing_position", swing)

    for timeframe, prefix in (("H1", "h1"), ("H4", "h4")):
        tf_bars = ctx.timeframes.get(timeframe)
        tf_ind = ctx.mtf_indicators.get(timeframe)
        if tf_bars is None or tf_ind is None or len(tf_bars) == 0:
            continue
        times = tf_bars.time
        htf_close_vs_ema21 = tf_bars.close - as_array(tf_ind.ema.get("ema21"))
        col(f"{prefix}_close_vs_ema21_atr", _aligned(times, htf_close_vs_ema21, bars.time) / atr_safe)
        col(f"{prefix}_rsi", _aligned(times, np.nan_to_num(as_array(tf_ind.rsi.get("rsi")), nan=50.0), bars.time) / 100.0)
        col(f"{prefix}_adx", _aligned(times, np.nan_to_num(as_array(tf_ind.adx.get("adx")), nan=0.0), bars.time) / 100.0)
        col(f"{prefix}_macd_hist_atr", _aligned(times, as_array(tf_ind.macd.get("histogram")), bars.time) / atr_safe)
        if prefix == "h4":
            col(
                "h4_ema9_vs_ema21_atr",
                _aligned(times, as_array(tf_ind.ema.get("ema9")) - as_array(tf_ind.ema.get("ema21")), bars.time)
                / atr_safe,
            )

    matrix = np.nan_to_num(matrix, nan=0.0, posinf=0.0, neginf=0.0)
    matrix = np.clip(matrix, -50.0, 50.0)
    ctx.extras["feature_matrix"] = matrix
    return matrix


def feature_vector(ctx: ConceptContext, index: int | None = None) -> np.ndarray:
    """Single deterministic row (defaults to the latest closed candle)."""
    matrix = build_feature_matrix(ctx)
    if matrix.shape[0] == 0:
        return np.zeros(FEATURE_COUNT, dtype="float64")
    i = len(matrix) - 1 if index is None else max(0, min(int(index), len(matrix) - 1))
    return matrix[i].copy()


def labels_from_prices(
    high: Any,
    low: Any,
    close: Any | None = None,
    lookahead: int = 5,
    target_atr: float = 1.2,
    stop_atr: float = 0.9,
    atr: Any | None = None,
) -> np.ndarray:
    """Triple-barrier labels: +1 buy, -1 sell, 0 no-trade.

    Labels look forward by design; features never do.
    """
    h, l, c = as_array(high), as_array(low), as_array(close) if close is not None else as_array(high)
    n = len(h)
    labels = np.zeros(n, dtype="int64")
    if n < 2:
        return labels
    risk = as_array(atr) if atr is not None else np.zeros(n, dtype="float64")
    for i in range(n - 1):
        unit = risk[i] if i < len(risk) and risk[i] > 1e-9 else max(c[i] * 0.001, 1e-9)
        target, stop = target_atr * unit, stop_atr * unit
        for j in range(i + 1, min(n, i + 1 + max(1, lookahead))):
            if h[j] >= c[i] + target:
                labels[i] = 1
                break
            if l[j] <= c[i] - stop:
                labels[i] = -1
                break
    return labels


__all__ = ["FEATURE_COUNT", "FEATURE_NAMES", "build_feature_matrix", "feature_vector", "labels_from_prices"]
