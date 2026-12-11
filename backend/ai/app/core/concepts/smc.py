"""Smart-money concepts: order blocks, fair value gaps, sweeps, premium/discount, kill zones."""
from __future__ import annotations

from datetime import datetime, timezone
from typing import Any

import numpy as np

from app.models.schemas import ConceptScore

from .base import ConceptContext, atr_value, get, make_score, neutral
from .structure import swing_points


def detect_fvg(high: Any, low: Any, close: Any | None = None, lookback: int = 60) -> list[dict[str, Any]]:
    """Three-candle fair value gaps, oldest first; ``mitigated`` when refilled."""
    h, l = np.asarray(high, dtype="float64").ravel(), np.asarray(low, dtype="float64").ravel()
    n = min(len(h), len(l))
    if n < 3:
        return []
    gaps: list[dict[str, Any]] = []
    for i in range(max(2, n - max(5, int(lookback))), n):
        if not np.isfinite(h[i - 2]) or not np.isfinite(l[i]):
            continue
        if l[i] > h[i - 2] + 1e-9:
            direction, top, bottom = 1, float(l[i]), float(h[i - 2])
        elif h[i] < l[i - 2] - 1e-9:
            direction, top, bottom = -1, float(l[i - 2]), float(h[i])
        else:
            continue
        mitigated = partial = False
        for j in range(i + 1, n):
            if direction > 0 and l[j] <= top:
                partial = True
                if l[j] <= bottom:
                    mitigated = True
                    break
            elif direction < 0 and h[j] >= bottom:
                partial = True
                if h[j] >= top:
                    mitigated = True
                    break
        gaps.append({
            "index": i, "direction": direction, "top": top, "bottom": bottom,
            "size": top - bottom, "mitigated": mitigated, "partiallyMitigated": partial,
        })
    return gaps


def detect_order_blocks(
    open_values: Any, high: Any, low: Any, close: Any, atr_values: Any, lookback: int = 60
) -> list[dict[str, Any]]:
    """Last opposite-colour candle before an impulse move (unmitigated only)."""
    o = np.asarray(open_values, dtype="float64").ravel()
    h, l = np.asarray(high, dtype="float64").ravel(), np.asarray(low, dtype="float64").ravel()
    c = np.asarray(close, dtype="float64").ravel()
    a = np.asarray(atr_values, dtype="float64").ravel()
    n = min(len(o), len(h), len(l), len(c))
    if n < 5:
        return []
    blocks: list[dict[str, Any]] = []
    bodies = np.abs(c[:n] - o[:n])
    median_body = float(np.median(bodies)) if bodies.size else 0.0
    for i in range(max(2, n - int(lookback)), n):
        atr_i = a[i] if i < len(a) and np.isfinite(a[i]) else median_body
        threshold = max(1.5 * atr_i, 1.6 * median_body, 1e-9)
        if bodies[i] < threshold:
            continue
        bullish_impulse = c[i] > o[i]
        for j in range(i - 1, max(-1, i - 9), -1):
            opposite = (not bullish_impulse and c[j] > o[j]) or (bullish_impulse and c[j] < o[j])
            if not opposite:
                continue
            top, bottom = max(o[j], c[j]), min(o[j], c[j])
            mitigated = False
            # TODO(smc): mitigation is evaluated on closes; a strict wick-based
            # mitigation rule can be added once tick data is available.
            for k in range(i + 1, n):
                if bullish_impulse and c[k] < bottom:
                    mitigated = True
                    break
                if not bullish_impulse and c[k] > top:
                    mitigated = True
                    break
            blocks.append({
                "index": j, "direction": 1 if bullish_impulse else -1,
                "top": top, "bottom": bottom, "mitigated": mitigated,
                "strength": float(bodies[i] / threshold),
            })
            break
    return blocks


def detect_liquidity_sweep(ctx: ConceptContext, lookback: int = 18) -> dict[str, Any]:
    """Wick beyond a recent swing level followed by a close back inside."""
    result: dict[str, Any] = {"direction": 0, "strength": 0.0, "detail": "no liquidity sweep"}
    n = len(ctx.primary)
    if n < 12:
        return result
    pivots = swing_points(ctx, lookback=lookback + 10)
    lows = [i for i in pivots["lows"] if i <= n - 3]
    highs = [i for i in pivots["highs"] if i <= n - 3]
    last_close = get(ctx.primary.close, n - 1)
    last_low = min(get(ctx.primary.low, i) for i in range(n - 3, n))
    last_high = max(get(ctx.primary.high, i) for i in range(n - 3, n))
    atr = atr_value(ctx)
    candidates: list[dict[str, Any]] = []
    if lows:
        level = get(ctx.primary.low, lows[-1])
        if last_low < level and last_close > level:
            candidates.append({
                "direction": 1, "strength": min(100.0, 55.0 + (level - last_low) / atr * 30.0),
                "detail": f"Bullish liquidity sweep below {level:.2f} with reclaim at {last_close:.2f}",
            })
    if highs:
        level = get(ctx.primary.high, highs[-1])
        if last_high > level and last_close < level:
            candidates.append({
                "direction": -1, "strength": min(100.0, 55.0 + (last_high - level) / atr * 30.0),
                "detail": f"Bearish liquidity sweep above {level:.2f} with reclaim at {last_close:.2f}",
            })
    return max(candidates, key=lambda item: item["strength"]) if candidates else result


def session_name(timestamp: int) -> str:
    """UTC kill zones: London 07-11, New York 12-16, overlap 11-12."""
    hour = datetime.fromtimestamp(int(timestamp), tz=timezone.utc).hour
    if 7 <= hour < 11:
        return "LONDON"
    if 11 <= hour < 12:
        return "OVERLAP"
    if 12 <= hour < 16:
        return "NEW_YORK"
    return "ASIA"


def score_order_block(ctx: ConceptContext) -> ConceptScore:
    n = len(ctx.primary)
    if n < 10:
        return neutral("smc.orderBlock", "Order block detection needs candle history")
    blocks = detect_order_blocks(
        ctx.primary.open, ctx.primary.high, ctx.primary.low, ctx.primary.close,
        ctx.indicators.atr.get("atr", np.zeros(n)),
    )
    active = [b for b in blocks if not b["mitigated"]]
    if not active:
        return neutral("smc.orderBlock", "No unmitigated order block in the lookback")
    block = active[-1]
    zone = f"{block['bottom']:.2f}-{block['top']:.2f}"
    side = "Bullish" if block["direction"] > 0 else "Bearish"
    return make_score(
        "smc.orderBlock", block["direction"] * min(90.0, 58.0 + 18.0 * block["strength"]),
        f"{side} order block at {zone} unbroken",
    )


def score_fvg(ctx: ConceptContext) -> ConceptScore:
    n = len(ctx.primary)
    if n < 5:
        return neutral("smc.fvg", "FVG detection needs at least three candles")
    gaps = [g for g in detect_fvg(ctx.primary.high, ctx.primary.low, ctx.primary.close) if not g["mitigated"]]
    if not gaps:
        return neutral("smc.fvg", "No unfilled fair value gap in the lookback")
    gap = gaps[-1]
    closeness = abs(get(ctx.primary.close, n - 1) - (gap["top"] + gap["bottom"]) / 2.0) / atr_value(ctx)
    relevance = max(0.3, 1.0 - closeness / 8.0)
    size_bonus = min(20.0, gap["size"] / atr_value(ctx) * 12.0)
    side = "Bullish" if gap["direction"] > 0 else "Bearish"
    return make_score(
        "smc.fvg", gap["direction"] * (55.0 + size_bonus) * relevance,
        f"{side} FVG {gap['bottom']:.2f}-{gap['top']:.2f} unfilled ({closeness:.1f} ATR away)",
    )


def score_liquidity_sweep(ctx: ConceptContext) -> ConceptScore:
    sweep = detect_liquidity_sweep(ctx)
    return make_score("smc.liquiditySweep", sweep["direction"] * sweep["strength"], sweep["detail"])


def premium_discount(ctx: ConceptContext, lookback: int = 60) -> dict[str, float]:
    n = len(ctx.primary)
    if n < 10:
        return {"position": 0.5, "equilibrium": 0.0, "bias": 0.0}
    start = max(0, n - lookback)
    hi, lo = float(np.max(ctx.primary.high[start:])), float(np.min(ctx.primary.low[start:]))
    equilibrium = (hi + lo) / 2.0
    position = 0.5 if hi - lo < 1e-9 else (get(ctx.primary.close, n - 1) - lo) / (hi - lo)
    bias = 1.0 if position < 0.45 else -1.0 if position > 0.55 else 0.0
    return {"position": float(position), "equilibrium": float(equilibrium), "bias": bias}


def score_premium_discount(ctx: ConceptContext) -> ConceptScore:
    pd = premium_discount(ctx)
    if pd["equilibrium"] == 0.0:
        return neutral("smc.premiumDiscount", "Premium/discount needs at least 10 candles")
    zone = "discount" if pd["bias"] > 0 else "premium" if pd["bias"] < 0 else "equilibrium"
    raw = pd["bias"] * min(80.0, 30.0 + abs(0.5 - pd["position"]) * 130.0)
    # Premium is a normal location inside a confirmed uptrend, not a short
    # signal; discount is likewise normal in a downtrend. Contrarian value is
    # only scored when the higher-timeframe trend does not contradict it.
    i = len(ctx.primary) - 1
    ema9 = get(ctx.indicators.ema.get("ema9"), i)
    ema21 = get(ctx.indicators.ema.get("ema21"), i)
    close = get(ctx.primary.close, i)
    trend_up = ema9 > 0 and ema21 > 0 and ema9 > ema21 and close > ema21
    trend_down = ema9 > 0 and ema21 > 0 and ema9 < ema21 and close < ema21
    if (raw < 0 and trend_up) or (raw > 0 and trend_down):
        raw *= 0.15
        zone += " (trend-aligned: continuation context)"
    return make_score(
        "smc.premiumDiscount", raw,
        f"Price in {zone} of {pd['position'] * 100:.0f}% Fibonacci range; equilibrium {pd['equilibrium']:.2f}",
    )


def score_kill_zone(ctx: ConceptContext) -> ConceptScore:
    session = session_name(ctx.primary.last_time)
    scores = {"LONDON": 62.0, "NEW_YORK": 62.0, "OVERLAP": 82.0, "ASIA": -12.0}
    details = {
        "LONDON": "London kill zone 07:00-11:00 UTC: elevated volatility",
        "NEW_YORK": "New York kill zone 12:00-16:00 UTC: elevated volatility",
        "OVERLAP": "London/NY overlap 11:00-12:00 UTC: highest liquidity",
        "ASIA": "Outside London/NY kill zones: lower liquidity",
    }
    return make_score("smc.killZone", scores[session], details[session])


SCORERS = {
    "smc.orderBlock": score_order_block, "smc.fvg": score_fvg,
    "smc.liquiditySweep": score_liquidity_sweep, "smc.premiumDiscount": score_premium_discount,
    "smc.killZone": score_kill_zone,
}


def score(ctx: ConceptContext, key: str) -> ConceptScore:
    scorer = SCORERS.get(key)
    if scorer is None:
        return neutral(key, f"unknown SMC concept: {key}")
    try:
        return scorer(ctx)
    except Exception as exc:
        return neutral(key, f"SMC concept unavailable: {type(exc).__name__}")


__all__ = list(SCORERS.keys()) + [
    "detect_fvg", "detect_order_blocks", "detect_liquidity_sweep",
    "premium_discount", "score", "session_name",
]
