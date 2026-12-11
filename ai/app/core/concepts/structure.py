"""Market structure concept family: pivots, HH/HL/LH/LL, BOS/CHoCH, S/R."""
from __future__ import annotations

from typing import Any

import numpy as np

from app.core.indicators.utils import linear_regression_slope, ridge_detection

from .base import ConceptContext, atr_value, get, make_score, neutral
from app.models.schemas import ConceptScore


def swing_points(ctx: ConceptContext, window: int = 2, lookback: int = 120) -> dict[str, list[int]]:
    """Confirmed fractal pivots; indices are absolute positions in ``primary``."""
    n = len(ctx.primary)
    start = max(0, n - int(lookback))
    highs = [int(i) + start for i in ridge_detection(ctx.primary.high[start:], window, "high")]
    lows = [int(i) + start for i in ridge_detection(ctx.primary.low[start:], window, "low")]
    return {"highs": highs, "lows": lows}


def classify_structure(ctx: ConceptContext) -> dict[str, Any]:
    """Classify the latest pivots into HH/HL/LH/LL and an overall bias."""
    pivots = swing_points(ctx)
    highs = [get(ctx.primary.high, i) for i in pivots["highs"][-4:]]
    lows = [get(ctx.primary.low, i) for i in pivots["lows"][-4:]]
    parts: list[str] = []
    bullish = bearish = 0
    if len(highs) >= 2:
        if highs[-1] > highs[-2]:
            parts.append("HH")
            bullish += 1
        else:
            parts.append("LH")
            bearish += 1
    if len(lows) >= 2:
        if lows[-1] > lows[-2]:
            parts.append("HL")
            bullish += 1
        else:
            parts.append("LL")
            bearish += 1
    if bullish > bearish:
        bias = "bullish"
    elif bearish > bullish:
        bias = "bearish"
    else:
        bias = "neutral"
    return {
        "pattern": "/".join(parts) or "none",
        "bias": bias,
        "highs": pivots["highs"],
        "lows": pivots["lows"],
        "lastHigh": highs[-1] if highs else 0.0,
        "lastLow": lows[-1] if lows else 0.0,
    }


def cluster_levels(levels: list[float], tolerance: float) -> list[dict[str, float]]:
    """Group nearby price levels into clusters (S/R confluence zones)."""
    if not levels:
        return []
    clusters: list[dict[str, float]] = []
    for value in sorted(levels):
        if clusters and abs(value - clusters[-1]["level"]) <= tolerance:
            cluster = clusters[-1]
            total = cluster["count"] + 1.0
            cluster["level"] = (cluster["level"] * cluster["count"] + value) / total
            cluster["count"] = total
        else:
            clusters.append({"level": float(value), "count": 1.0})
    return clusters


def levels(ctx: ConceptContext) -> dict[str, list[float]]:
    """Nearest clustered support/resistance levels for stop/target placement."""
    n = len(ctx.primary)
    if n < 10:
        return {"support": [], "resistance": []}
    tol = max(atr_value(ctx) * 0.25, n * 1e-9)
    pivots = swing_points(ctx)
    high_values = [get(ctx.primary.high, i) for i in pivots["highs"]]
    low_values = [get(ctx.primary.low, i) for i in pivots["lows"]]
    clusters = cluster_levels(high_values + low_values, tol)
    close = get(ctx.primary.close, n - 1)
    support = sorted([c["level"] for c in clusters if c["level"] < close], reverse=True)
    resistance = sorted([c["level"] for c in clusters if c["level"] > close])
    return {"support": support, "resistance": resistance}


def score_support_resistance(ctx: ConceptContext) -> ConceptScore:
    key = "structure.supportResistance"
    n = len(ctx.primary)
    if n < 20:
        return neutral(key, "Need 20 candles to cluster support/resistance")
    proximity = levels(ctx)
    close = get(ctx.primary.close, n - 1)
    atr = atr_value(ctx)
    support = proximity["support"][0] if proximity["support"] else 0.0
    resistance = proximity["resistance"][0] if proximity["resistance"] else 0.0
    if support and abs(close - support) / atr < 0.5:
        raw, reason = 66.0, f"Price at clustered support {support:.2f} ({len(proximity['support'])} levels below)"
    elif resistance and abs(close - resistance) / atr < 0.5:
        raw, reason = -66.0, f"Price at clustered resistance {resistance:.2f} ({len(proximity['resistance'])} levels above)"
    else:
        raw = 0.0
        reason = f"No S/R confluence: nearest support {support:.2f}, resistance {resistance:.2f}"
    return make_score(key, raw, reason)


def score_market_structure(ctx: ConceptContext) -> ConceptScore:
    key = "structure.marketStructure"
    state = classify_structure(ctx)
    if state["bias"] == "neutral":
        return neutral(key, f"Market structure {state['pattern']} is indecisive")
    raw = 78.0 if state["bias"] == "bullish" else -78.0
    return make_score(key, raw, f"Market structure {state['pattern']}: {state['bias']} sequence")


def score_break_of_structure(ctx: ConceptContext) -> ConceptScore:
    key = "structure.breakOfStructure"
    n = len(ctx.primary)
    if n < 30:
        return neutral(key, "BOS needs confirmed swing points")
    state = classify_structure(ctx)
    close = get(ctx.primary.close, n - 1)
    prev_close = get(ctx.primary.close, n - 2)
    atr = atr_value(ctx)
    body_size = abs(close - get(ctx.primary.open, n - 1))
    if body_size < 0.25 * atr:
        return neutral(key, "No decisive BOS: current candle body is small")
    prior_highs = [get(ctx.primary.high, i) for i in state["highs"] if i < n - 2]
    prior_lows = [get(ctx.primary.low, i) for i in state["lows"] if i < n - 2]
    if prior_highs and prev_close <= max(prior_highs) < close:
        level = max(prior_highs)
        return make_score(key, 82.0, f"Bullish BOS: close {close:.2f} above swing high {level:.2f}")
    if prior_lows and prev_close >= min(prior_lows) > close:
        level = min(prior_lows)
        return make_score(key, -82.0, f"Bearish BOS: close {close:.2f} below swing low {level:.2f}")
    return neutral(key, "No break of structure on the last closed candle")


def score_change_of_character(ctx: ConceptContext) -> ConceptScore:
    key = "structure.changeOfCharacter"
    n = len(ctx.primary)
    if n < 30:
        return neutral(key, "CHoCH needs confirmed swing points")
    state = classify_structure(ctx)
    close = get(ctx.primary.close, n - 1)
    prev_close = get(ctx.primary.close, n - 2)
    last_high, last_low = state["lastHigh"], state["lastLow"]
    if state["bias"] == "bearish" and last_high > 0 and prev_close <= last_high < close:
        return make_score(key, 76.0, f"Bullish CHoCH: first close above prior lower-high {last_high:.2f}")
    if state["bias"] == "bullish" and last_low > 0 and prev_close >= last_low > close:
        return make_score(key, -76.0, f"Bearish CHoCH: first close below prior higher-low {last_low:.2f}")
    return neutral(key, "No change of character detected")


def trendline_slope(ctx: ConceptContext) -> float:
    """Slope of the last three swing lows in ATR units per bar (causal)."""
    lows = swing_points(ctx)["lows"][-3:]
    if len(lows) < 2:
        return 0.0
    values = np.asarray([get(ctx.primary.low, i) for i in lows], dtype="float64")
    slope = linear_regression_slope(values, len(values))
    value = float(slope[-1]) if len(slope) else 0.0
    return value / max(atr_value(ctx), 1e-9)


SCORERS = {
    "structure.supportResistance": score_support_resistance,
    "structure.marketStructure": score_market_structure,
    "structure.breakOfStructure": score_break_of_structure,
    "structure.changeOfCharacter": score_change_of_character,
}


def score(ctx: ConceptContext, key: str) -> ConceptScore:
    scorer = SCORERS.get(key)
    if scorer is None:
        return neutral(key, f"unknown structure concept: {key}")
    try:
        return scorer(ctx)
    except Exception as exc:  # pragma: no cover - defensive
        return neutral(key, f"structure concept unavailable: {type(exc).__name__}")


__all__ = list(SCORERS.keys()) + ["classify_structure", "cluster_levels", "levels", "score", "swing_points", "trendline_slope"]
