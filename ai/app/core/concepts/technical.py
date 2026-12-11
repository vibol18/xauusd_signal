"""Technical concept family: trend, momentum, volatility and volume scores."""
from __future__ import annotations

import numpy as np

from app.core.indicators.utils import crossover, crossunder
from app.core.indicators.utils import last as arr_last

from .base import ConceptContext, atr_value, get, make_score, neutral
from app.models.schemas import ConceptScore


def score_ema(ctx: ConceptContext) -> ConceptScore:
    key = "trend.ema"
    ind = ctx.indicators.ema
    i = len(ctx.primary) - 1
    if i < 20 or not ind:
        return neutral(key, "EMA stack needs at least 20 closed candles")
    names = ("ema9", "ema21", "ema50", "ema200")
    values = {name: get(ind.get(name), i) for name in names}
    close = get(ctx.primary.close, i)
    usable = [(a, b) for a, b in zip(names, names[1:]) if values[a] > 0 and values[b] > 0]
    if not usable:
        return neutral(key, "EMA history unavailable")
    bull = sum(1 for a, b in usable if values[a] > values[b])
    bear = len(usable) - bull
    net = bull - bear
    if net == len(usable):
        raw = 88.0 if close > values["ema9"] else 58.0
        reason = "Bullish EMA stack 9>21>50>200" + (
            ", price above EMA9" if close > values["ema9"] else ", price below EMA9"
        )
    elif net == -len(usable):
        raw = -88.0 if close < values["ema9"] else -58.0
        reason = "Bearish EMA stack 9<21<50<200" + (
            ", price below EMA9" if close < values["ema9"] else ", price above EMA9"
        )
    else:
        raw = net * (70.0 / len(usable))
        reason = f"Mixed EMA alignment ({bull} bullish / {bear} bearish pairs)"
    return make_score(key, raw, reason)


def score_macd(ctx: ConceptContext) -> ConceptScore:
    key = "trend.macd"
    macd = ctx.indicators.macd
    hist = macd.get("histogram")
    i = len(ctx.primary) - 1
    if hist is None or i < 5:
        return neutral(key, "MACD needs more candle history")
    up = bool(crossover(hist, np.zeros(len(hist)))[i])
    down = bool(crossunder(hist, np.zeros(len(hist)))[i])
    value, previous_value = get(hist, i), get(hist, i - 1)
    atr = atr_value(ctx)
    scaled = max(-25.0, min(25.0, value / atr * 500.0))
    if up:
        raw, reason = 85.0, f"MACD histogram bullish cross ({value:.4f} from {previous_value:.4f})"
    elif down:
        raw, reason = -85.0, f"MACD histogram bearish cross ({value:.4f} from {previous_value:.4f})"
    elif value > 0:
        raw, reason = 45.0 + scaled, f"MACD above signal ({value:.4f}), bullish momentum"
    else:
        raw, reason = -45.0 + scaled, f"MACD below signal ({value:.4f}), bearish momentum"
    return make_score(key, raw, reason)


def score_rsi(ctx: ConceptContext) -> ConceptScore:
    key = "momentum.rsi"
    rsi_values = ctx.indicators.rsi.get("rsi")
    i = len(ctx.primary) - 1
    value = get(rsi_values, i)
    if not rsi_values or value <= 0:
        return neutral(key, "RSI(14) needs at least 15 candles")
    from app.core.indicators.momentum import detect_divergence

    divergence = detect_divergence(ctx.primary.close, rsi_values)
    raw = 0.0
    parts: list[str] = []
    if value <= 25:
        raw, parts = 72.0, [f"RSI {value:.1f} deeply oversold"]
    elif value <= 35:
        raw, parts = 52.0, [f"RSI {value:.1f} oversold"]
    elif value >= 75:
        raw, parts = -72.0, [f"RSI {value:.1f} deeply overbought"]
    elif value >= 65:
        raw, parts = -52.0, [f"RSI {value:.1f} overbought"]
    else:
        raw, parts = (value - 50.0) * 1.2, [f"RSI {value:.1f} neutral"]
    ema200 = get(ctx.indicators.ema.get("ema200"), i)
    if value < 30 and ema200 > 0 and get(ctx.primary.close, i) < ema200:
        raw *= 0.4  # falling knife: oversold in a downtrend is not a buy signal
        parts.append("oversold below EMA200 (weakens long case)")
    if divergence["bullish"]:
        raw = min(100.0, raw + divergence["strength"] * 0.35)
        parts.append(divergence["detail"])
    elif divergence["bearish"]:
        raw = max(-100.0, raw - divergence["strength"] * 0.35)
        parts.append(divergence["detail"])
    return make_score(key, raw, "; ".join(parts))


def score_stoch_rsi(ctx: ConceptContext) -> ConceptScore:
    key = "momentum.stochRsi"
    stoch = ctx.indicators.stoch_rsi
    i = len(ctx.primary) - 1
    k = get(stoch.get("k"), i)
    d = get(stoch.get("d"), i)
    if k <= 0:
        return neutral(key, "Stochastic RSI needs more history")
    raw = (k - 50.0) * 0.9
    if k < 20 and k > d:
        raw = 68.0
        reason = f"StochRSI K {k:.1f} > D {d:.1f} in oversold zone"
    elif k > 80 and k < d:
        raw = -68.0
        reason = f"StochRSI K {k:.1f} < D {d:.1f} in overbought zone"
    else:
        reason = f"StochRSI K {k:.1f} / D {d:.1f}"
    return make_score(key, raw, reason)


def score_bollinger(ctx: ConceptContext) -> ConceptScore:
    key = "volatility.bollinger"
    bb = ctx.indicators.bollinger
    i = len(ctx.primary) - 1
    percent_b = get(bb.get("percentB"), i, 0.5)
    if not bb.get("percentB"):
        return neutral(key, "Bollinger Bands need at least 20 candles")
    squeeze = bool(get(bb.get("squeeze"), i, 0.0) > 0.5)
    close = get(ctx.primary.close, i)
    middle = get(bb.get("middle"), i)
    if percent_b > 1.0:
        raw, reason = -45.0, f"Price above upper Bollinger Band (%B {percent_b:.2f}): extended"
    elif percent_b < 0.0:
        raw, reason = 45.0, f"Price below lower Bollinger Band (%B {percent_b:.2f}): extended"
    elif squeeze and close > middle:
        raw, reason = 68.0, "Bollinger squeeze with price above basis: bullish breakout bias"
    elif squeeze and close < middle:
        raw, reason = -68.0, "Bollinger squeeze with price below basis: bearish breakout bias"
    else:
        raw = (percent_b - 0.5) * 90.0
        reason = f"Price at %B {percent_b:.2f} of Bollinger range"
    return make_score(key, raw, reason)


def score_atr(ctx: ConceptContext) -> ConceptScore:
    key = "volatility.atr"
    atr_series = ctx.indicators.atr.get("atr")
    i = len(ctx.primary) - 1
    current = get(atr_series, i)
    if not atr_series or current <= 0:
        return neutral(key, "ATR(14) unavailable")
    window = [v for v in atr_series[max(0, i - 49) : i + 1] if np.isfinite(v) and v > 0]
    mean = float(np.mean(window)) if window else current
    expansion = current / max(mean, 1e-9) - 1.0
    ema21 = get(ctx.indicators.ema.get("ema21"), i)
    direction = 1.0 if get(ctx.primary.close, i) >= (ema21 or get(ctx.primary.close, i)) else -1.0
    raw = direction * min(75.0, 18.0 + max(-0.4, expansion) * 180.0)
    trend_word = "bullish" if direction > 0 else "bearish"
    reason = (
        f"ATR {current:.2f} vs 50-bar mean {mean:.2f} "
        f"({'expansion' if expansion > 0 else 'compression'} {expansion * 100:.1f}%): {trend_word}"
    )
    return make_score(key, raw, reason)


def score_adx(ctx: ConceptContext) -> ConceptScore:
    key = "trend.adx"
    adx_values = ctx.indicators.adx
    i = len(ctx.primary) - 1
    value = get(adx_values.get("adx"), i)
    if value <= 0:
        return neutral(key, "ADX(14) needs at least 28 candles")
    plus = get(adx_values.get("plus_di"), i)
    minus = get(adx_values.get("minus_di"), i)
    if value < 20:
        raw, reason = -8.0, f"ADX {value:.1f} < 20: ranging, trend signals unreliable"
    else:
        direction = 1.0 if plus >= minus else -1.0
        raw = direction * min(90.0, 30.0 + (value - 20.0) * 2.5)
        reason = (
            f"ADX {value:.1f} (trend strength), +DI {plus:.1f} vs -DI {minus:.1f}: "
            f"{'bullish' if direction > 0 else 'bearish'} trend"
        )
    return make_score(key, raw, reason)


def score_ichimoku(ctx: ConceptContext) -> ConceptScore:
    key = "trend.ichimoku"
    ich = ctx.indicators.ichimoku
    i = len(ctx.primary) - 1
    tenkan = get(ich.get("tenkan"), i)
    kijun = get(ich.get("kijun"), i)
    span_a, span_b = get(ich.get("senkou_a"), i), get(ich.get("senkou_b"), i)
    if tenkan <= 0 or span_a <= 0 or span_b <= 0:
        return neutral(key, "Ichimoku cloud needs 78 candles for full confirmation")
    close = get(ctx.primary.close, i)
    cloud_top, cloud_bottom = max(span_a, span_b), min(span_a, span_b)
    raw = 0.0
    parts: list[str] = []
    if close > cloud_top:
        raw += 32.0
        parts.append("price above cloud")
    elif close < cloud_bottom:
        raw -= 32.0
        parts.append("price below cloud")
    else:
        parts.append("price inside cloud")
    if tenkan > kijun:
        raw += 28.0
        parts.append("Tenkan > Kijun")
    else:
        raw -= 28.0
        parts.append("Tenkan < Kijun")
    if span_a > span_b:
        raw += 26.0
        parts.append("bullish cloud")
    else:
        raw -= 26.0
        parts.append("bearish cloud")
    return make_score(key, raw, "; ".join(parts))


def score_vwap(ctx: ConceptContext) -> ConceptScore:
    key = "volume.vwap"
    i = len(ctx.primary) - 1
    vwap = arr_last(ctx.indicators.vwap.get("vwap"), 0.0)
    if vwap <= 0:
        return neutral(key, "VWAP unavailable")
    deviation = (get(ctx.primary.close, i) - vwap) / atr_value(ctx)
    raw = max(-82.0, min(82.0, deviation * 55.0))
    side = "above" if deviation >= 0 else "below"
    return make_score(key, raw, f"Price {side} VWAP by {abs(deviation):.2f} ATR ({vwap:.2f})")


def score_supertrend(ctx: ConceptContext) -> ConceptScore:
    key = "trend.supertrend"
    supertrend = ctx.indicators.supertrend
    i = len(ctx.primary) - 1
    direction = get(supertrend.get("direction"), i, 0.0)
    if direction == 0:
        return neutral(key, "Supertrend unavailable")
    flip = bool(get(supertrend.get("flip"), i, 0.0) > 0.5)
    level = get(supertrend.get("supertrend"), i)
    if direction > 0:
        raw = 86.0 if flip else 56.0
        reason = f"Supertrend bullish{' flip' if flip else ''} at {level:.2f}"
    else:
        raw = -86.0 if flip else -56.0
        reason = f"Supertrend bearish{' flip' if flip else ''} at {level:.2f}"
    return make_score(key, raw, reason)


SCORERS = {
    "trend.ema": score_ema,
    "trend.macd": score_macd,
    "momentum.rsi": score_rsi,
    "momentum.stochRsi": score_stoch_rsi,
    "volatility.bollinger": score_bollinger,
    "volatility.atr": score_atr,
    "trend.adx": score_adx,
    "trend.ichimoku": score_ichimoku,
    "volume.vwap": score_vwap,
    "trend.supertrend": score_supertrend,
}


def score(ctx: ConceptContext, key: str) -> ConceptScore:
    """Dispatch one technical concept by stable key."""
    scorer = SCORERS.get(key)
    if scorer is None:
        return neutral(key, f"unknown technical concept: {key}")
    try:
        return scorer(ctx)
    except Exception as exc:  # graceful degradation for a single concept
        return neutral(key, f"technical concept unavailable: {type(exc).__name__}")


__all__ = list(SCORERS.keys()) + ["score"]
