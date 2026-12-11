"""Weighted, polarity-aware concept confluence and decision gates."""
from __future__ import annotations

import json
from dataclasses import dataclass, field
from typing import Any

from app.config import Settings
from app.models.schemas import ConceptScore, MLResult

SIGNAL_LEVELS = {
	"STRONG":   {"min_confluence": 70, "min_ml": 65},
	"MEDIUM":   {"min_confluence": 50, "min_ml": 50},
	"EARLY":    {"min_confluence": 35, "min_ml": 40},
}


def signal_level(confluence: float, ml_confidence: float) -> str | None:
    for level in ("STRONG", "MEDIUM", "EARLY"):
        th = SIGNAL_LEVELS[level]
        if confluence >= th["min_confluence"] and ml_confidence >= th["min_ml"]:
            return level
    # Cold-start fallback: ML confidence unavailable (0), but confluence
    # suggests a trend direction. Rate as EARLY since ML agreement is unknown.
    if ml_confidence == 0 and confluence >= SIGNAL_LEVELS["EARLY"]["min_confluence"]:
        return "EARLY"
    return None
DEFAULT_WEIGHTS: dict[str, float] = {
    "trend.ema": 1.6,
    "trend.macd": 1.1,
    "momentum.rsi": 1.1,
    "momentum.stochRsi": 0.7,
    "volatility.bollinger": 0.6,
    "volatility.atr": 0.6,
    "trend.adx": 1.1,
    "trend.ichimoku": 0.9,
    "volume.vwap": 0.9,
    "trend.supertrend": 1.2,
    "structure.supportResistance": 0.9,
    "structure.marketStructure": 1.5,
    "structure.breakOfStructure": 1.3,
    "structure.changeOfCharacter": 1.0,
    "priceAction.candlestick": 0.8,
    "priceAction.chartPattern": 0.6,
    "smc.orderBlock": 1.3,
    "smc.fvg": 1.0,
    "smc.liquiditySweep": 0.9,
    "smc.premiumDiscount": 0.8,
    "smc.killZone": 0.5,
    "fibonacci": 0.6,
    "pivots": 0.4,
    "volumeProfile": 0.6,
    "multiTimeframe": 1.5,
    "fundamental.news": 2.0,
    "correlation.dxy": 0.7,
    "correlation.us10y": 0.7,
    "sentiment.news": 0.5,
    "ml.ensemble": 0.0,  # ML is a gate, not double-counted in confluence.
}


def parse_weights(raw: str | None, base: dict[str, float] | None = None) -> dict[str, float]:
    """Merge CONCEPT_WEIGHTS_JSON overrides with the defaults (safe on bad JSON)."""
    weights = dict(base or DEFAULT_WEIGHTS)
    if not raw:
        return weights
    try:
        overrides = json.loads(raw)
    except (ValueError, TypeError):
        return weights
    if not isinstance(overrides, dict):
        return weights
    for key, value in overrides.items():
        if key in weights:
            try:
                weights[key] = float(value)
            except (TypeError, ValueError):
                continue
    return weights


@dataclass(slots=True)
class ConfluenceResult:
    score: float
    breakdown: list[ConceptScore] = field(default_factory=list)
    positives: list[ConceptScore] = field(default_factory=list)
    negatives: list[ConceptScore] = field(default_factory=list)
    warnings: list[str] = field(default_factory=list)
    contributions: dict[str, float] = field(default_factory=dict)


def compute_confluence(
    scores: list[ConceptScore], weights: dict[str, float] | None = None
) -> ConfluenceResult:
    """Weighted average of signed concept scores, damped when coverage is low."""
    w = weights or DEFAULT_WEIGHTS
    by_key = {score.concept: score for score in scores}
    active = [
        (concept, by_key[concept], float(weight))
        for concept, weight in w.items()
        if concept in by_key and abs(by_key[concept].score) >= 5.0 and weight != 0.0
    ]
    total_active = sum(abs(weight) for _, _, weight in active)
    total_all = sum(abs(weight) for weight in w.values()) or 1.0
    if total_active <= 0:
        result = ConfluenceResult(score=0.0, breakdown=sorted(scores, key=lambda s: -abs(s.score)))
    else:
        weighted = sum(score.score * weight for _, score, weight in active) / total_active
        coverage = min(1.0, total_active / (total_all * 0.4))
        result = ConfluenceResult(score=max(-100.0, min(100.0, weighted * coverage)))
        result.contributions = {
            concept: score.score * weight for concept, score, weight in active
        }
        result.breakdown = sorted(
            scores,
            key=lambda s: -abs(result.contributions.get(s.concept, 0.0)),
        )
    result.positives = sorted(
        (s for s in scores if s.score > 5 and s.reason), key=lambda s: -s.score
    )[:6]
    result.negatives = sorted(
        (s for s in scores if s.score < -5 and s.reason), key=lambda s: s.score
    )[:6]
    return result


@dataclass(slots=True)
class ThresholdSet:
    min_confluence: float
    min_ml_confidence: float
    news_block_minutes: int


def resolve_thresholds(settings: Settings, supplied: Any) -> ThresholdSet:
    """Request thresholds override environment defaults when actually supplied."""
    return ThresholdSet(
        min_confluence=float(
            getattr(supplied, "min_confluence", None)
            if getattr(supplied, "min_confluence", None) is not None
            else settings.signal_min_confluence
        ),
        min_ml_confidence=float(
            getattr(supplied, "min_ml_confidence", None)
            if getattr(supplied, "min_ml_confidence", None) is not None
            else settings.signal_min_ml_confidence
        ),
        news_block_minutes=int(
            getattr(supplied, "news_block_minutes", None)
            if getattr(supplied, "news_block_minutes", None) is not None
            else settings.news_block_minutes
        ),
    )


@dataclass(slots=True)
class GateResult:
    blocked: bool
    reasons: list[str] = field(default_factory=list)
    warnings: list[str] = field(default_factory=list)


def evaluate_gates(
    confluence: float,
    ml: MLResult,
    news: dict[str, Any],
    adx: float,
    mtf_conflict: bool,
    thresholds: ThresholdSet,
) -> GateResult:
    """Hard gates (news, confluence, ML) plus non-blocking risk warnings."""
    result = GateResult(blocked=False)
    if news.get("blocked"):
        result.reasons.append(news.get("reason", "High-impact news block") + " — HARD BLOCK")
    direction = "BUY" if ml.buy >= ml.sell else "SELL"
    ml_confidence = getattr(ml, "buy" if direction == "BUY" else "sell")
    if confluence < thresholds.min_confluence:
        result.reasons.append(
            f"Confluence {confluence:.1f} < minimum {thresholds.min_confluence:.1f}"
        )
    if ml_confidence < thresholds.min_ml_confidence:
        result.reasons.append(
            f"ML {direction} confidence {ml_confidence:.1f} < minimum {thresholds.min_ml_confidence:.1f}"
        )
    if abs(ml.buy - ml.sell) < 8:
        result.warnings.append("ML buy/sell probabilities nearly tied")
    if adx > 0 and adx < 20:
        result.warnings.append(f"ADX {adx:.1f} < 20: ranging market")
    if mtf_conflict:
        result.warnings.append("Multi-timeframe conflict: higher timeframe opposes entry")
    result.blocked = bool(result.reasons)
    return result


def signal_level_from_response(r: analysisResponse) -> str | None:
    """Derive signal level from the AI service response using confluence and ML confidence."""
    direction = "BUY" if r.ml.buy >= r.ml.sell else "SELL"
    ml_confidence = r.ml.buy if direction == "BUY" else r.ml.sell
    return signal_level(r.confluence, ml_confidence)


__all__ = [
    "ConfluenceResult",
    "DEFAULT_WEIGHTS",
    "GateResult",
    "ThresholdSet",
    "compute_confluence",
    "evaluate_gates",
    "parse_weights",
    "resolve_thresholds",
]
