"""Fundamental context: news blocks, DXY/US10Y correlation, news sentiment."""
from __future__ import annotations

import json
import re
from typing import Any

import httpx

from app.config import Settings
from app.models.schemas import NewsEvent

from .base import ConceptContext, make_score, neutral
from app.models.schemas import ConceptScore

BULLISH_WORDS = {
    "dovish", "cut", "cuts", "rate cut", "easing", "war", "war escalation", "geopolitical",
    "risk", "risk-off", "safe haven", "safe-haven", "recession", "bank crisis", "weak jobs",
    "inflation miss", "dollar weakness", "war", "safe", "conflict", "crisis", "stimulus",
}
BEARISH_WORDS = {
    "hawkish", "hike", "hikes", "rate hike", "tightening", "strong jobs", "inflation spike",
    "dollar strength", "risk-on", "peace", "ceasefire", "de-escalation", "strong dollar",
    "higher yields", "yield spike",
}


def news_block(ctx: ConceptContext) -> dict[str, Any]:
    """Hard block for high-impact USD events inside newsBlockMinutes."""
    context = ctx.market_context
    minutes = int(context.thresholds.news_block_minutes or ctx.settings.news_block_minutes)
    threshold = max(0, minutes) * 60
    now = ctx.primary.last_time
    if now <= 0:
        return {"blocked": False, "warn": False, "reason": "no candle time available", "event": None}
    upcoming: list[tuple[int, NewsEvent]] = []
    for event in context.news:
        impact = event.impact.strip().lower()
        if impact not in {"high", "critical"} or event.currency.upper() != "USD":
            continue
        delta = int(event.time) - now
        if -threshold <= delta <= threshold:
            upcoming.append((abs(delta), event))
    if not upcoming:
        return {"blocked": False, "warn": False, "reason": "no high-impact USD news in the block window", "event": None}
    _, event = min(upcoming, key=lambda item: item[0])
    minutes_away = (int(event.time) - now) / 60.0
    when = "in" if minutes_away >= 0 else "since"
    return {
        "blocked": True,
        "warn": True,
        "reason": f"High-impact news {when} {abs(minutes_away):.0f} min: {event.title or 'USD event'}",
        "event": event,
    }


def score_news(ctx: ConceptContext) -> ConceptScore:
    block = news_block(ctx)
    if block["blocked"]:
        return make_score("fundamental.news", -100.0, block["reason"] + " — HARD BLOCK")
    return make_score("fundamental.news", 10.0, block["reason"])


def score_dxy(ctx: ConceptContext) -> ConceptScore:
    change = ctx.market_context.dxy_change_pct
    if change is None:
        return neutral("correlation.dxy", "DXY change not provided")
    raw = max(-100.0, min(100.0, -float(change) * 45.0))
    direction = "weakening" if change < 0 else "strengthening" if change > 0 else "flat"
    return make_score(
        "correlation.dxy",
        raw,
        f"DXY {direction} {abs(change):.2f}%: inverse correlation with gold is {'bullish' if raw > 0 else 'bearish' if raw < 0 else 'neutral'}",
    )


def score_us10y(ctx: ConceptContext) -> ConceptScore:
    change = ctx.market_context.us10y_change_pct
    if change is None:
        return neutral("correlation.us10y", "US10Y change not provided")
    raw = max(-100.0, min(100.0, -float(change) * 55.0))
    direction = "falling" if change < 0 else "rising" if change > 0 else "flat"
    return make_score(
        "correlation.us10y",
        raw,
        f"US10Y {direction} {abs(change):.3f}%: real-yield inverse correlation is {'bullish' if raw > 0 else 'bearish' if raw < 0 else 'neutral'} for gold",
    )


def keyword_sentiment(headlines: list[str]) -> tuple[float, str]:
    """Deterministic headline keyword score in [-1, 1]."""
    if not headlines:
        return 0.0, "no headlines supplied"
    score = 0.0
    hits: list[str] = []
    for headline in headlines:
        lowered = headline.lower()
        for word in BULLISH_WORDS:
            if word in lowered:
                score += 1.0
                hits.append(word)
        for word in BEARISH_WORDS:
            if word in lowered:
                score -= 1.0
                hits.append(word)
    score = max(-1.0, min(1.0, score / max(2.0, len(headlines))))
    detail = f"headline keyword sentiment {score:+.2f}" + (f" ({', '.join(hits[:3])})" if hits else "")
    return score, detail


def llm_news_sentiment(headlines: list[str], settings: Settings) -> float | None:
    """Optional LLM sentiment with bounded latency; None falls back to keywords."""
    if not settings.enable_llm_news_sentiment or not settings.llm_api_key or not headlines:
        return None
    payload = {
        "model": settings.llm_model,
        "temperature": 0,
        "messages": [
            {
                "role": "system",
                "content": (
                    "Score gold-market sentiment of the headlines from -1 (bearish) to "
                    "+1 (bullish). Reply with a single number only."
                ),
            },
            {"role": "user", "content": "\n".join(headlines[:10])},
        ],
    }
    try:
        with httpx.Client(timeout=settings.llm_timeout_seconds) as client:
            response = client.post(
                settings.llm_api_url,
                json=payload,
                headers={"Authorization": f"Bearer {settings.llm_api_key}"},
            )
            response.raise_for_status()
            content = response.json()["choices"][0]["message"]["content"]
        match = re.search(r"[-+]?\d*\.?\d+", str(content))
        if not match:
            return None
        value = float(match.group(0))
        return max(-1.0, min(1.0, value)) if -1.0 <= value <= 1.0 else None
    except Exception:
        return None


def score_sentiment(ctx: ConceptContext) -> ConceptScore:
    key = "sentiment.news"
    context = ctx.market_context
    headlines = [event.title for event in context.news if event.title]
    llm_value = llm_news_sentiment(headlines, ctx.settings)
    if llm_value is not None:
        value, detail = llm_value, f"LLM news sentiment {llm_value:+.2f}"
    elif context.sentiment is not None:
        value = max(-1.0, min(1.0, float(context.sentiment)))
        detail = f"supplied sentiment {value:+.2f}"
    else:
        value, detail = keyword_sentiment(headlines)
    return make_score(key, value * 80.0, detail)


SCORERS = {
    "fundamental.news": score_news,
    "correlation.dxy": score_dxy,
    "correlation.us10y": score_us10y,
    "sentiment.news": score_sentiment,
}


def score(ctx: ConceptContext, key: str) -> ConceptScore:
    scorer = SCORERS.get(key)
    if scorer is None:
        return neutral(key, f"unknown context concept: {key}")
    try:
        return scorer(ctx)
    except Exception as exc:  # pragma: no cover - defensive
        return neutral(key, f"context concept unavailable: {type(exc).__name__}")


__all__ = list(SCORERS.keys()) + [
    "keyword_sentiment",
    "llm_news_sentiment",
    "news_block",
    "score",
]
