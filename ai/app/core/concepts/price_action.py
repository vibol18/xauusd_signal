"""Candlestick and chart-pattern recognition with geometric confirmation."""
from __future__ import annotations

from typing import Any

from app.core.indicators.utils import linear_regression_slope

from .base import ConceptContext, atr_value, get, make_score, neutral
from .structure import swing_points
from app.models.schemas import ConceptScore


def _candle(ctx: ConceptContext, i: int) -> dict[str, float]:
    o = get(ctx.primary.open, i)
    h = get(ctx.primary.high, i)
    l = get(ctx.primary.low, i)
    c = get(ctx.primary.close, i)
    span = max(h - l, 1e-9)
    body = abs(c - o)
    return {
        "open": o,
        "high": h,
        "low": l,
        "close": c,
        "body": body,
        "range": span,
        "upper": h - max(o, c),
        "lower": min(o, c) - l,
        "bull": c > o,
    }


def engulfing(ctx: ConceptContext, i: int) -> str | None:
    """Bullish/bearish engulfing: real body fully contains the prior body."""
    if i < 1:
        return None
    cur, prev = _candle(ctx, i), _candle(ctx, i - 1)
    if cur["body"] <= prev["body"] * 1.1 or prev["body"] < 0.15 * cur["range"]:
        return None
    if cur["bull"] and not prev["bull"] and cur["close"] > prev["open"] and cur["open"] < prev["close"]:
        return "bullish"
    if not cur["bull"] and prev["bull"] and cur["open"] > prev["close"] and cur["close"] < prev["open"]:
        return "bearish"
    return None


def pin_bar(ctx: ConceptContext, i: int) -> str | None:
    """Hammer / shooting star: long single wick, small body, opposite wick tiny."""
    candle = _candle(ctx, i)
    if candle["body"] <= 0 or candle["body"] > 0.42 * candle["range"]:
        return None
    if candle["lower"] >= 2.0 * candle["body"] and candle["lower"] >= 0.55 * candle["range"]:
        return "hammer"
    if candle["upper"] >= 2.0 * candle["body"] and candle["upper"] >= 0.55 * candle["range"]:
        return "shooting_star"
    return None


def doji(ctx: ConceptContext, i: int) -> bool:
    candle = _candle(ctx, i)
    return candle["range"] > 0 and candle["body"] <= 0.1 * candle["range"]


def star_pattern(ctx: ConceptContext, i: int) -> str | None:
    """Morning/evening star over three candles (i is the third candle)."""
    if i < 2:
        return None
    first, middle, third = _candle(ctx, i - 2), _candle(ctx, i - 1), _candle(ctx, i)
    if middle["body"] > 0.35 * first["body"] or middle["body"] > 0.35 * third["body"]:
        return None
    if first["body"] < 0.2 * first["range"] or third["body"] < 0.2 * third["range"]:
        return None
    midpoint = (first["open"] + first["close"]) / 2.0
    if not first["bull"] and third["bull"] and min(middle["open"], middle["close"]) > midpoint and third["close"] > midpoint:
        return "morning_star"
    if first["bull"] and not third["bull"] and max(middle["open"], middle["close"]) < midpoint and third["close"] < midpoint:
        return "evening_star"
    return None


def inside_bar(ctx: ConceptContext, i: int) -> bool:
    if i < 1:
        return False
    cur, prev = _candle(ctx, i), _candle(ctx, i - 1)
    return cur["high"] < prev["high"] and cur["low"] > prev["low"]


def detect_candlestick(ctx: ConceptContext) -> dict[str, Any]:
    """Latest closed-candle pattern with a signed strength."""
    n = len(ctx.primary)
    if n < 2:
        return {"name": "none", "direction": 0, "strength": 0.0, "detail": "insufficient candles"}
    i = n - 1
    atr = atr_value(ctx)
    result: dict[str, Any] = {"name": "none", "direction": 0, "strength": 0.0, "detail": "no recognised candlestick pattern"}
    engulf = engulfing(ctx, i)
    if engulf:
        scale = min(1.0, _candle(ctx, i)["body"] / (2.0 * atr))
        result = {
            "name": f"{engulf}_engulfing",
            "direction": 1 if engulf == "bullish" else -1,
            "strength": 70.0 + 20.0 * scale,
            "detail": f"{engulf.capitalize()} engulfing candle",
        }
    else:
        star = star_pattern(ctx, i)
        pin = pin_bar(ctx, i)
        if star:
            result = {
                "name": star,
                "direction": 1 if star == "morning_star" else -1,
                "strength": 82.0,
                "detail": f"{star.replace('_', ' ').capitalize()} three-candle reversal",
            }
        elif pin:
            bullish = pin == "hammer"
            result = {
                "name": pin,
                "direction": 1 if bullish else -1,
                "strength": 64.0,
                "detail": f"{pin.replace('_', ' ').capitalize()} rejection wick",
            }
        elif doji(ctx, i):
            result = {"name": "doji", "direction": 0, "strength": 18.0, "detail": "Doji: indecision"}
        elif inside_bar(ctx, i):
            result = {"name": "inside_bar", "direction": 0, "strength": 22.0, "detail": "Inside bar: compression before expansion"}
    return result


def detect_chart_pattern(ctx: ConceptContext) -> dict[str, Any]:
    """Double top/bottom, head & shoulders, triangles and flags."""
    none = {"name": "none", "direction": 0, "strength": 0.0, "detail": "no chart pattern confirmed"}
    n = len(ctx.primary)
    if n < 30:
        return none
    atr = atr_value(ctx)
    pivots = swing_points(ctx, lookback=80)
    highs = [i for i in pivots["highs"] if i < n - 2]
    lows = [i for i in pivots["lows"] if i < n - 2]
    close = get(ctx.primary.close, n - 1)

    if len(highs) >= 2:
        a, b = highs[-2], highs[-1]
        va, vb = get(ctx.primary.high, a), get(ctx.primary.high, b)
        trough = min(get(ctx.primary.low, j) for j in range(a, b + 1)) if b > a else min(va, vb)
        if abs(va - vb) <= max(0.6 * atr, 0.012 * va) and (min(va, vb) - trough) >= 0.9 * atr and close < min(va, vb):
            return {"name": "double_top", "direction": -1, "strength": 76.0, "detail": f"Double top near {max(va, vb):.2f}, neckline {trough:.2f}"}
    if len(lows) >= 2:
        a, b = lows[-2], lows[-1]
        va, vb = get(ctx.primary.low, a), get(ctx.primary.low, b)
        peak = max(get(ctx.primary.high, j) for j in range(a, b + 1)) if b > a else max(va, vb)
        if abs(va - vb) <= max(0.6 * atr, 0.012 * va) and (peak - max(va, vb)) >= 0.9 * atr and close > max(va, vb):
            return {"name": "double_bottom", "direction": 1, "strength": 76.0, "detail": f"Double bottom near {min(va, vb):.2f}, neckline {peak:.2f}"}

    if len(highs) >= 3:
        left, head, right = [get(ctx.primary.high, i) for i in highs[-3:]]
        if head - max(left, right) > 0.35 * atr and abs(left - right) <= 0.8 * atr:
            return {"name": "head_and_shoulders", "direction": -1, "strength": 80.0, "detail": f"Head and shoulders, head {head:.2f}, shoulders {left:.2f}/{right:.2f}"}
    if len(lows) >= 3:
        left, head, right = [get(ctx.primary.low, i) for i in lows[-3:]]
        if min(left, right) - head > 0.35 * atr and abs(left - right) <= 0.8 * atr:
            return {"name": "inverse_head_and_shoulders", "direction": 1, "strength": 80.0, "detail": f"Inverse head and shoulders, head {head:.2f}"}

    if len(highs) >= 3 and len(lows) >= 3:
        high_slope = float(linear_regression_slope([get(ctx.primary.high, i) for i in highs[-3:]], 3)[-1])
        low_slope = float(linear_regression_slope([get(ctx.primary.low, i) for i in lows[-3:]], 3)[-1])
        if high_slope < -0.05 * atr and low_slope > 0.05 * atr:
            direction = 1 if close > get(ctx.indicators.ema.get("ema21"), n - 1, close) else -1
            return {"name": "symmetrical_triangle", "direction": direction, "strength": 62.0, "detail": "Converging triangle: descending highs, ascending lows"}

    # Flag: strong impulse followed by 3 compact candles.
    for j in range(n - 8, max(0, n - 30), -1):
        impulse = get(ctx.primary.close, j + 4) - get(ctx.primary.close, j)
        if abs(impulse) < 2.0 * atr:
            continue
        consolidation = [get(ctx.primary.high, k) - get(ctx.primary.low, k) for k in range(n - 3, n)]
        if consolidation and max(consolidation) < 0.8 * atr:
            direction = 1 if impulse > 0 else -1
            return {"name": "flag", "direction": direction, "strength": 66.0, "detail": f"{'Bull' if direction > 0 else 'Bear'} flag after {impulse:.2f} impulse"}
    return none


def score_candlestick(ctx: ConceptContext) -> ConceptScore:
    pattern = detect_candlestick(ctx)
    return make_score(
        "priceAction.candlestick",
        pattern["direction"] * pattern["strength"],
        f"{pattern['detail']} ({pattern['name']})",
    )


def score_chart_pattern(ctx: ConceptContext) -> ConceptScore:
    pattern = detect_chart_pattern(ctx)
    return make_score(
        "priceAction.chartPattern",
        pattern["direction"] * pattern["strength"],
        f"{pattern['detail']} ({pattern['name']})",
    )


SCORERS = {
    "priceAction.candlestick": score_candlestick,
    "priceAction.chartPattern": score_chart_pattern,
}


def score(ctx: ConceptContext, key: str) -> ConceptScore:
    scorer = SCORERS.get(key)
    if scorer is None:
        return neutral(key, f"unknown price action concept: {key}")
    try:
        return scorer(ctx)
    except Exception as exc:  # pragma: no cover - defensive
        return neutral(key, f"price action concept unavailable: {type(exc).__name__}")


__all__ = list(SCORERS.keys()) + [
    "detect_candlestick",
    "detect_chart_pattern",
    "doji",
    "engulfing",
    "inside_bar",
    "pin_bar",
    "score",
    "star_pattern",
]
