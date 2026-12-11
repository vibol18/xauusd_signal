"""Fibonacci levels, classic pivot points and volume-profile confluence."""
from __future__ import annotations

from typing import Any

import numpy as np

from .base import ConceptContext, atr_value, get, make_score, neutral
from app.models.schemas import ConceptScore

FIB_RETRACEMENTS = (0.236, 0.382, 0.5, 0.618, 0.786)
FIB_EXTENSIONS = (1.272, 1.618)


def fibonacci_levels(ctx: ConceptContext, lookback: int = 80) -> dict[str, Any]:
    """Retracement/extension levels from the dominant swing (causal)."""
    n = len(ctx.primary)
    if n < 15:
        return {"high": 0.0, "low": 0.0, "up": True, "levels": {}, "extensions": {}}
    start = max(0, n - lookback)
    hi = float(np.max(ctx.primary.high[start:]))
    lo = float(np.min(ctx.primary.low[start:]))
    span = hi - lo
    up = get(ctx.primary.close, n - 1) > (hi + lo) / 2.0
    if span < 1e-9:
        return {"high": hi, "low": lo, "up": up, "levels": {}, "extensions": {}}
    anchor = lo if up else hi
    levels = {f"{ratio:.3f}": anchor + (hi - lo) * ratio * (1 if up else -1) for ratio in FIB_RETRACEMENTS}
    extensions = {
        f"{ratio:.3f}": anchor + span * ratio * (1 if up else -1) for ratio in FIB_EXTENSIONS
    }
    return {"high": hi, "low": lo, "up": up, "levels": levels, "extensions": extensions}


def pivot_points(ctx: ConceptContext) -> dict[str, float]:
    """Classic floor-trader pivots computed from the previous closed candle."""
    n = len(ctx.primary)
    if n < 2:
        return {}
    i = n - 2
    h = get(ctx.primary.high, i)
    l = get(ctx.primary.low, i)
    c = get(ctx.primary.close, i)
    p = (h + l + c) / 3.0
    return {
        "P": p,
        "R1": 2 * p - l,
        "S1": 2 * p - h,
        "R2": p + (h - l),
        "S2": p - (h - l),
        "R3": h + 2 * (p - l),
        "S3": l - 2 * (h - p),
    }


def score_fibonacci(ctx: ConceptContext) -> ConceptScore:
    key = "fibonacci"
    fib = fibonacci_levels(ctx)
    if not fib["levels"]:
        return neutral(key, "Fibonacci needs a 15-candle swing range")
    n = len(ctx.primary)
    close = get(ctx.primary.close, n - 1)
    atr = atr_value(ctx)
    nearest = min(fib["levels"].items(), key=lambda item: abs(close - item[1]))
    distance = abs(close - nearest[1]) / max(atr, 1e-9)
    if distance > 0.6:
        return make_score(key, 0.0, f"Price {distance:.2f} ATR from Fib {nearest[0]}: no confluence")
    direction = 1 if fib["up"] else -1
    raw = direction * max(20.0, 68.0 - distance * 60.0)
    return make_score(
        key,
        raw,
        f"Price at Fib {nearest[0]} ({nearest[1]:.2f}), {'upswing' if fib['up'] else 'downswing'} retracement",
    )


def score_pivots(ctx: ConceptContext) -> ConceptScore:
    key = "pivots"
    pivots = pivot_points(ctx)
    if not pivots:
        return neutral(key, "Classic pivots need a prior closed candle")
    n = len(ctx.primary)
    close = get(ctx.primary.close, n - 1)
    atr = atr_value(ctx)
    nearest = min(("P", "R1", "S1", "R2", "S2"), key=lambda name: abs(close - pivots[name]))
    distance = abs(close - pivots[nearest]) / max(atr, 1e-9)
    if distance > 0.5:
        return make_score(key, 0.0, f"Price {distance:.2f} ATR from pivot {nearest}")
    direction = 1.0 if nearest.startswith("S") else -1.0 if nearest.startswith("R") else 0.0
    raw = direction * max(25.0, 62.0 - distance * 60.0)
    return make_score(key, raw, f"Price confluent with classic pivot {nearest} at {pivots[nearest]:.2f}")


def score_volume_profile(ctx: ConceptContext) -> ConceptScore:
    key = "volumeProfile"
    profile = ctx.indicators.volume_profile
    if not profile or not profile.get("poc"):
        return neutral(key, "Volume profile unavailable")
    n = len(ctx.primary)
    close = get(ctx.primary.close, n - 1)
    poc, vah, val = float(profile["poc"]), float(profile["vah"]), float(profile["val"])
    atr = atr_value(ctx)
    if close > vah:
        raw, reason = 62.0, f"Price above value area high {vah:.2f}: bullish acceptance"
    elif close < val:
        raw, reason = -62.0, f"Price below value area low {val:.2f}: bearish acceptance"
    else:
        raw = max(-45.0, min(45.0, (close - poc) / max(atr, 1e-9) * 35.0))
        reason = f"Price inside value area {val:.2f}-{vah:.2f}, POC {poc:.2f}"
    return make_score(key, raw, reason)


SCORERS = {
    "fibonacci": score_fibonacci,
    "pivots": score_pivots,
    "volumeProfile": score_volume_profile,
}


def score(ctx: ConceptContext, key: str) -> ConceptScore:
    scorer = SCORERS.get(key)
    if scorer is None:
        return neutral(key, f"unknown extras concept: {key}")
    try:
        return scorer(ctx)
    except Exception as exc:  # pragma: no cover - defensive
        return neutral(key, f"extras concept unavailable: {type(exc).__name__}")


__all__ = list(SCORERS.keys()) + ["fibonacci_levels", "pivot_points", "score"]
