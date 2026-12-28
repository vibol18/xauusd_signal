"""Fibonacci levels, classic pivot points and volume-profile confluence."""
from __future__ import annotations

from typing import Any

import numpy as np

from app.models.schemas import ConceptScore

from .base import ConceptContext, atr_value, get, make_score, neutral

FIB_RETRACEMENTS = (0.236, 0.382, 0.5, 0.618, 0.786)
FIB_EXTENSIONS = (1.272, 1.618)


def fibonacci_levels(ctx: ConceptContext, lookback: int = 80) -> dict[str, Any]:
    n = len(ctx.primary)
    if n < 15:
        return {"high": 0.0, "low": 0.0, "up": True, "levels": {}, "extensions": {}}
    start = max(0, n - lookback)
    hi, lo = float(np.max(ctx.primary.high[start:])), float(np.min(ctx.primary.low[start:]))
    span = hi - lo
    up = get(ctx.primary.close, n - 1) > (hi + lo) / 2.0
    if span < 1e-9:
        return {"high": hi, "low": lo, "up": up, "levels": {}, "extensions": {}}
    anchor = lo if up else hi
    levels = {f"{r:.3f}": anchor + span * r * (1 if up else -1) for r in FIB_RETRACEMENTS}
    extensions = {f"{r:.3f}": anchor + span * r * (1 if up else -1) for r in FIB_EXTENSIONS}
    return {"high": hi, "low": lo, "up": up, "levels": levels, "extensions": extensions}


def pivot_points(ctx: ConceptContext) -> dict[str, float]:
    n = len(ctx.primary)
    if n < 2:
        return {}
    i = n - 2
    h, l, c = get(ctx.primary.high, i), get(ctx.primary.low, i), get(ctx.primary.close, i)
    p = (h + l + c) / 3.0
    return {
        "P": p, "R1": 2 * p - l, "S1": 2 * p - h,
        "R2": p + (h - l), "S2": p - (h - l),
        "R3": h + 2 * (p - l), "S3": l - 2 * (h - p),
    }


def score_fibonacci(ctx: ConceptContext) -> ConceptScore:
    fib = fibonacci_levels(ctx)
    if not fib["levels"]:
        return neutral("fibonacci", "Fibonacci needs a 15-candle swing range")
    close = get(ctx.primary.close, len(ctx.primary) - 1)
    nearest = min(fib["levels"].items(), key=lambda item: abs(close - item[1]))
    distance = abs(close - nearest[1]) / max(atr_value(ctx), 1e-9)
    if distance > 0.6:
        return make_score("fibonacci", 0.0, f"Price {distance:.2f} ATR from Fib {nearest[0]}: no confluence")
    direction = 1 if fib["up"] else -1
    return make_score(
        "fibonacci", direction * max(20.0, 68.0 - distance * 60.0),
        f"Price at Fib {nearest[0]} ({nearest[1]:.2f}), {'upswing' if fib['up'] else 'downswing'} retracement",
    )


def score_pivots(ctx: ConceptContext) -> ConceptScore:
    pivots = pivot_points(ctx)
    if not pivots:
        return neutral("pivots", "Classic pivots need a prior closed candle")
    close = get(ctx.primary.close, len(ctx.primary) - 1)
    nearest = min(("P", "R1", "S1", "R2", "S2"), key=lambda name: abs(close - pivots[name]))
    distance = abs(close - pivots[nearest]) / max(atr_value(ctx), 1e-9)
    if distance > 0.5:
        return make_score("pivots", 0.0, f"Price {distance:.2f} ATR from pivot {nearest}")
    direction = 1.0 if nearest.startswith("S") else -1.0 if nearest.startswith("R") else 0.0
    level = pivots[nearest]
    i = len(ctx.primary) - 1
    ema21 = get(ctx.indicators.ema.get("ema21"), i)
    prev_close = get(ctx.primary.close, i - 1)
    trend_up = ema21 > 0 and close > ema21 and prev_close < level
    trend_down = ema21 > 0 and close < ema21 and prev_close > level
    if nearest.startswith("R") and trend_up:
        direction, detail = 1.0, f"Bullish breakout above pivot {nearest} at {level:.2f}"
    elif nearest.startswith("S") and trend_down:
        direction, detail = -1.0, f"Bearish breakdown below pivot {nearest} at {level:.2f}"
    else:
        detail = f"Price confluent with classic pivot {nearest} at {level:.2f}"
    return make_score("pivots", direction * max(25.0, 62.0 - distance * 60.0), detail)


def score_volume_profile(ctx: ConceptContext) -> ConceptScore:
    profile = ctx.indicators.volume_profile
    if not profile or not profile.get("poc"):
        return neutral("volumeProfile", "Volume profile unavailable")
    close = get(ctx.primary.close, len(ctx.primary) - 1)
    poc, vah, val = float(profile["poc"]), float(profile["vah"]), float(profile["val"])
    if close > vah:
        raw, reason = 62.0, f"Price above value area high {vah:.2f}: bullish acceptance"
    elif close < val:
        raw, reason = -62.0, f"Price below value area low {val:.2f}: bearish acceptance"
    else:
        raw = max(-45.0, min(45.0, (close - poc) / max(atr_value(ctx), 1e-9) * 35.0))
        reason = f"Price inside value area {val:.2f}-{vah:.2f}, POC {poc:.2f}"
    return make_score("volumeProfile", raw, reason)


SCORERS = {
    "fibonacci": score_fibonacci, "pivots": score_pivots,
    "volumeProfile": score_volume_profile,
}


def score(ctx: ConceptContext, key: str) -> ConceptScore:
    scorer = SCORERS.get(key)
    if scorer is None:
        return neutral(key, f"unknown extras concept: {key}")
    try:
        return scorer(ctx)
    except Exception as exc:
        return neutral(key, f"extras concept unavailable: {type(exc).__name__}")


__all__ = list(SCORERS.keys()) + ["fibonacci_levels", "pivot_points", "score"]
