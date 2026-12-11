"""Higher-timeframe alignment: H4 trend, H1 structure, M15 entry trigger."""
from __future__ import annotations

from typing import Any

import numpy as np

from app.core.indicators.utils import ridge_detection

from .base import ConceptContext, get, make_score, neutral
from .smc import session_name  # noqa: F401 - keeps session helpers discoverable
from app.models.schemas import ConceptScore


def h4_trend(ctx: ConceptContext) -> dict[str, Any]:
    bars = ctx.timeframes.get("H4")
    ind = ctx.mtf_indicators.get("H4")
    if bars is None or ind is None or len(bars) < 25:
        return {"bias": 0, "reason": "H4 history unavailable"}
    i = len(bars) - 1
    ema9 = get(ind.ema.get("ema9"), i)
    ema21 = get(ind.ema.get("ema21"), i)
    adx = get(ind.adx.get("adx"), i)
    if ema9 <= 0 or ema21 <= 0:
        return {"bias": 0, "reason": "H4 EMA history unavailable"}
    if ema9 > ema21 * 1.001:
        bias = 1
        reason = f"H4 trend bullish (EMA9 {ema9:.2f} > EMA21 {ema21:.2f}, ADX {adx:.1f})"
    elif ema9 < ema21 * 0.999:
        bias = -1
        reason = f"H4 trend bearish (EMA9 {ema9:.2f} < EMA21 {ema21:.2f}, ADX {adx:.1f})"
    else:
        bias, reason = 0, f"H4 trend flat (EMA9 {ema9:.2f} ~ EMA21 {ema21:.2f})"
    return {"bias": bias, "reason": reason}


def h1_structure(ctx: ConceptContext) -> dict[str, Any]:
    bars = ctx.timeframes.get("H1")
    if bars is None or len(bars) < 20:
        return {"bias": 0, "reason": "H1 history unavailable"}
    highs = ridge_detection(bars.high[-90:], 2, "high")
    lows = ridge_detection(bars.low[-90:], 2, "low")
    if len(highs) < 2 and len(lows) < 2:
        return {"bias": 0, "reason": "H1 has no confirmed higher-timeframe pivots"}
    bias = 0
    parts: list[str] = []
    if len(highs) >= 2:
        if bars.high[-90:][highs[-1]] > bars.high[-90:][highs[-2]]:
            bias += 1
            parts.append("H1 higher high")
        else:
            bias -= 1
            parts.append("H1 lower high")
    if len(lows) >= 2:
        if bars.low[-90:][lows[-1]] > bars.low[-90:][lows[-2]]:
            bias += 1
            parts.append("H1 higher low")
        else:
            bias -= 1
            parts.append("H1 lower low")
    bias = 1 if bias > 0 else -1 if bias < 0 else 0
    return {"bias": bias, "reason": ", ".join(parts) if parts else "H1 structure neutral"}


def m15_entry(ctx: ConceptContext) -> dict[str, Any]:
    bars = ctx.timeframes.get("M15") or ctx.primary
    ind = ctx.mtf_indicators.get("M15") or ctx.indicators
    if len(bars) < 25:
        return {"bias": 0, "reason": "M15 history unavailable"}
    i = len(bars) - 1
    close = get(bars.close, i)
    ema21 = get(ind.ema.get("ema21"), i)
    rsi = get((ind.rsi or {}).get("rsi"), i, 50.0)
    if ema21 <= 0:
        return {"bias": 0, "reason": "M15 EMA21 unavailable"}
    if close > ema21 and rsi >= 45:
        bias, reason = 1, f"M15 entry long-aligned (close {close:.2f} > EMA21 {ema21:.2f}, RSI {rsi:.1f})"
    elif close < ema21 and rsi <= 55:
        bias, reason = -1, f"M15 entry short-aligned (close {close:.2f} < EMA21 {ema21:.2f}, RSI {rsi:.1f})"
    else:
        bias, reason = 0, f"M15 entry unaligned (close {close:.2f} vs EMA21 {ema21:.2f}, RSI {rsi:.1f})"
    return {"bias": bias, "reason": reason}


def alignment(ctx: ConceptContext) -> dict[str, Any]:
    """Combine the three layers and report an explicit conflict."""
    layers = {"h4": h4_trend(ctx), "h1": h1_structure(ctx), "m15": m15_entry(ctx)}
    votes = [layer["bias"] for layer in layers.values()]
    bullish = sum(1 for v in votes if v > 0)
    bearish = sum(1 for v in votes if v < 0)
    conflict = bullish > 0 and bearish > 0
    if bullish >= 2 and not conflict:
        bias = 1
    elif bearish >= 2 and not conflict:
        bias = -1
    elif bullish >= 2:
        bias = 1
    elif bearish >= 2:
        bias = -1
    else:
        bias = 0
    return {"layers": layers, "bias": bias, "conflict": conflict, "votes": votes}


def score(ctx: ConceptContext) -> ConceptScore:
    state = alignment(ctx)
    bits = [f"{name}: {layer['reason']}" for name, layer in state["layers"].items()]
    if state["conflict"]:
        return make_score(
            "multiTimeframe",
            -72.0,
            "MTF CONFLICT — " + " | ".join(bits),
        )
    if state["bias"] == 0:
        return neutral("multiTimeframe", "MTF alignment unclear — " + " | ".join(bits))
    return make_score(
        "multiTimeframe",
        82.0 * state["bias"],
        f"MTF aligned {'bullish' if state['bias'] > 0 else 'bearish'} — " + " | ".join(bits),
    )


__all__ = ["alignment", "h1_structure", "h4_trend", "m15_entry", "score"]
