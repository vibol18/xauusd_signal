"""Shared context and tiny helpers for concept scorers."""
from __future__ import annotations

from dataclasses import dataclass, field
from typing import Any, Sequence

import numpy as np

from app.config import Settings
from app.core.indicators.utils import as_array
from app.core.market import BarData, IndicatorSet
from app.models.schemas import ConceptScore, MarketContext

# Stable identifiers from docs/ARCHITECTURE.md.
CONCEPT_KEYS: tuple[str, ...] = (
    "trend.ema",
    "trend.macd",
    "momentum.rsi",
    "momentum.stochRsi",
    "volatility.bollinger",
    "volatility.atr",
    "trend.adx",
    "trend.ichimoku",
    "volume.vwap",
    "trend.supertrend",
    "structure.supportResistance",
    "structure.marketStructure",
    "structure.breakOfStructure",
    "structure.changeOfCharacter",
    "priceAction.candlestick",
    "priceAction.chartPattern",
    "smc.orderBlock",
    "smc.fvg",
    "smc.liquiditySweep",
    "smc.premiumDiscount",
    "smc.killZone",
    "fibonacci",
    "pivots",
    "volumeProfile",
    "multiTimeframe",
    "fundamental.news",
    "correlation.dxy",
    "correlation.us10y",
    "sentiment.news",
    "ml.ensemble",
)


@dataclass(slots=True)
class ConceptContext:
    """Everything a concept needs, precomputed once per request."""

    primary: BarData
    indicators: IndicatorSet
    timeframes: dict[str, BarData]
    mtf_indicators: dict[str, IndicatorSet]
    market_context: MarketContext
    settings: Settings
    extras: dict[str, Any] = field(default_factory=dict)


def make_score(concept: str, score: float, reason: str) -> ConceptScore:
    """Clamp to [-100, 100] and always carry a human-readable reason."""
    value = float(score)
    if not np.isfinite(value):
        value = 0.0
    return ConceptScore(
        concept=concept,
        score=round(max(-100.0, min(100.0, value)), 2),
        reason=reason or "no decisive signal",
    )


def get(values: Sequence[float] | np.ndarray | dict[str, np.ndarray] | None, index: int, default: float = 0.0) -> float:
    """Non-raising indexed read (also accepts an empty/missing array)."""
    if values is None:
        return default
    try:
        if isinstance(values, dict):
            return default
        if index < 0 or index >= len(values):
            return default
        value = float(values[index])  # type: ignore[index]
    except (TypeError, ValueError, IndexError):
        return default
    return value if np.isfinite(value) else default


def last(values: Sequence[float] | np.ndarray | None, default: float = 0.0) -> float:
    if values is None or len(values) == 0:
        return default
    return get(values, len(values) - 1, default)  # type: ignore[arg-type]


def previous(values: Sequence[float] | np.ndarray | None, default: float = 0.0) -> float:
    if values is None or len(values) < 2:
        return default
    return get(values, len(values) - 2, default)  # type: ignore[arg-type]


def atr_value(ctx: ConceptContext) -> float:
    return max(last(ctx.indicators.atr.get("atr"), 0.0), 1e-8)


def neutral(concept: str, reason: str) -> ConceptScore:
    return make_score(concept, 0.0, reason)


def body(ctx: ConceptContext, index: int) -> float:
    return abs(get(ctx.primary.close, index) - get(ctx.primary.open, index))


def as_pct(value: float) -> str:
    return f"{value:.2f}"


__all__ = [
    "CONCEPT_KEYS",
    "ConceptContext",
    "as_pct",
    "atr_value",
    "body",
    "get",
    "last",
    "make_score",
    "neutral",
    "previous",
]
