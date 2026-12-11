"""Volume indicators: volume profile (POC/VAH/VAL) and OBV."""
from __future__ import annotations

from typing import Any

import numpy as np

from .utils import Values, as_array, safe_last

# Value area: share of volume around the point of control.
VALUE_AREA = 0.70


def volume_profile(
    high: Values,
    low: Values,
    close: Values | None = None,
    volume: Values | None = None,
    bins: int = 24,
    value_area: float = VALUE_AREA,
) -> dict[str, Any]:
    """Price-based volume profile.

    Each candle's volume is distributed across the price bins its [low, high]
    range overlaps, so gaps and constant-price series are handled gracefully.
    Returns POC (bin centre), VAH/VAL (value-area edges) and the histogram.
    """
    h = as_array(high) if high is not None else np.empty(0, dtype="float64")
    l = as_array(low) if low is not None else np.empty(0, dtype="float64")
    n = min(len(h), len(l))
    empty = {
        "poc": 0.0,
        "vah": 0.0,
        "val": 0.0,
        "histogram": np.empty(0, dtype="float64"),
        "bin_edges": np.empty(0, dtype="float64"),
        "totalVolume": 0.0,
    }
    if n == 0:
        return empty
    h, l = h[:n], l[:n]
    vol = as_array(volume)[:n] if volume is not None else np.ones(n, dtype="float64")
    vol = np.where(np.isfinite(vol) & (vol >= 0), vol, 0.0)
    lo, hi = float(np.min(l)), float(np.max(h))
    nbins = max(2, int(bins))
    if not np.isfinite(lo) or not np.isfinite(hi) or hi - lo < 1e-12:
        hist = np.array([float(np.sum(vol))], dtype="float64")
        return {
            "poc": lo if np.isfinite(lo) else 0.0,
            "vah": hi if np.isfinite(hi) else 0.0,
            "val": lo if np.isfinite(lo) else 0.0,
            "histogram": hist,
            "bin_edges": np.array([lo, hi], dtype="float64"),
            "totalVolume": float(np.sum(vol)),
        }
    edges = np.linspace(lo, hi, nbins + 1)
    width = edges[1] - edges[0]
    hist = np.zeros(nbins, dtype="float64")
    for i in range(n):
        candle_low, candle_high = l[i], h[i]
        if not np.isfinite(candle_low) or not np.isfinite(candle_high):
            continue
        start = max(0, int(np.floor((candle_low - lo) / width)))
        end = min(nbins - 1, int(np.floor((candle_high - lo) / width)))
        span = end - start + 1
        if span <= 0:
            continue
        share = vol[i] / span
        hist[start : end + 1] += share
    poc_index = int(np.argmax(hist))
    target = float(np.sum(hist)) * min(max(value_area, 0.1), 1.0)
    lo_idx = hi_idx = poc_index
    accumulated = float(hist[poc_index])
    while accumulated < target and (lo_idx > 0 or hi_idx < nbins - 1):
        below = hist[lo_idx - 1] if lo_idx > 0 else -1.0
        above = hist[hi_idx + 1] if hi_idx < nbins - 1 else -1.0
        if above >= below:
            hi_idx += 1
            accumulated += float(hist[hi_idx])
        else:
            lo_idx -= 1
            accumulated += float(hist[lo_idx])
    return {
        "poc": float((edges[poc_index] + edges[poc_index + 1]) / 2.0),
        "vah": float(edges[hi_idx + 1]),
        "val": float(edges[lo_idx]),
        "histogram": hist,
        "bin_edges": edges,
        "totalVolume": float(np.sum(vol)),
    }


def obv(close: Values, volume: Values) -> np.ndarray:
    """On-balance volume, aligned to input length."""
    c = as_array(close)
    n = len(c)
    if n == 0:
        return np.empty(0, dtype="float64")
    v = as_array(volume)[:n]
    v = np.where(np.isfinite(v), v, 0.0)
    out = np.zeros(n, dtype="float64")
    out[1:] = np.cumsum(np.sign(np.diff(c)) * v[1:])
    return out


__all__ = ["obv", "safe_last", "volume_profile"]
