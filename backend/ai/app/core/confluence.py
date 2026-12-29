"""Weighted, polarity-aware concept confluence and decision gates."""
from __future__ import annotations

import json
from dataclasses import dataclass, field
from typing import Any

from app.config import Settings
from app.models.schemas import ConceptScore, MLResult

DEFAULT_WEIGHTS: dict[str, float] = {
    "trend.ema": 2.3, "trend.macd": 1.3, "momentum.rsi": 0.5,
    "momentum.stochRsi": 0.35, "volatility.bollinger": 0.3, "volatility.atr": 0.5,
    "trend.adx": 1.6, "trend.ichimoku": 1.1, "volume.vwap": 1.1,
    "trend.supertrend": 1.6, "structure.supportResistance": 0.9,
    "structure.marketStructure": 1.7, "structure.breakOfStructure": 1.5,
    "structure.changeOfCharacter": 1.0, "priceAction.candlestick": 0.8,
    "priceAction.chartPattern": 0.6, "smc.orderBlock": 1.3, "smc.fvg": 1.0,
    "smc.liquiditySweep": 0.9, "smc.premiumDiscount": 0.4, "smc.killZone": 0.5,
    "fibonacci": 0.6, "pivots": 0.4, "volumeProfile": 0.6,
    "multiTimeframe": 1.8, "fundamental.news": 0.4, "correlation.dxy": 0.7,
    "correlation.us10y": 0.7, "sentiment.news": 0.5,
    "ml.ensemble": 0.0,  # ML gates the signal; it is not double-counted here.
}


def parse_weights(raw: str | None, base: dict[str, float] | None = None) -> dict[str, float]:
    """Merge CONCEPT_WEIGHTS_JSON overrides with defaults (safe on bad JSON)."""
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


def compute_confluence(scores: list[ConceptScore], weights: dict[str, float] | None = None) -> ConfluenceResult:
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
    result = ConfluenceResult(score=0.0, breakdown=sorted(scores, key=lambda s: -abs(s.score)))
    if total_active > 0:
        weighted = sum(score.score * weight for _, score, weight in active) / total_active
        coverage = min(1.0, total_active / (total_all * 0.4))
        result.score = max(-100.0, min(100.0, weighted * coverage))
        result.contributions = {c: s.score * w for c, s, w in active}
        result.breakdown = sorted(scores, key=lambda s: -abs(result.contributions.get(s.concept, 0.0)))
    result.positives = sorted((s for s in scores if s.score > 5 and s.reason), key=lambda s: -s.score)[:6]
    result.negatives = sorted((s for s in scores if s.score < -5 and s.reason), key=lambda s: s.score)[:6]
    return result


@dataclass(slots=True)
class ThresholdSet:
    min_confluence: float
    min_ml_confidence: float
    news_block_minutes: int
    medium_confluence: float = 50.0
    medium_ml_confidence: float = 50.0
    early_confluence: float = 35.0
    early_ml_confidence: float = 40.0


LEVEL_ORDER: tuple[str, ...] = ("STRONG", "MEDIUM", "EARLY")
LEVEL_RISK_NOTES: dict[str, str] = {
    "STRONG": "Full confluence and model agreement; still manage risk.",
    "MEDIUM": "Partial confirmation. Wait for additional alignment before sizing up.",
    "EARLY": "Watch only: weak confirmation, high false-signal risk. Do not treat as a confirmed trade.",
    "TEST": "TEST signal: verification only, not a trade recommendation.",
}


def level_floor(level: str, thresholds: ThresholdSet) -> tuple[float, float]:
    name = str(level).upper()
    if name == "MEDIUM":
        return thresholds.medium_confluence, thresholds.medium_ml_confidence
    if name == "EARLY":
        return thresholds.early_confluence, thresholds.early_ml_confidence
    return thresholds.min_confluence, thresholds.min_ml_confidence


def classify_level(
    confluence: float, ml_confidence: float, thresholds: ThresholdSet, model_backed: bool = True,
) -> str | None:
    """Return the highest tier (STRONG -> MEDIUM -> EARLY) whose floors are met, or None.

    Minimum-confluence rule: signals are admitted in descending order of strictness
    against |confluence| and ML confidence:
    - STRONG: |confluence| >= min_confluence (default 70) and ML >= min_ml_confidence (65)
    - MEDIUM: |confluence| >= medium_confluence (default 50) and ML >= medium_ml_confidence (50)
    - EARLY:  |confluence| >= early_confluence (default 35) and ML >= early_ml_confidence (40)
    Any setup below the lowest tier floor (early_confluence) is blocked (returns None).
    To enforce a single strict floor, set medium_confluence and early_confluence >= min_confluence.
    """
    score = abs(confluence)
    effective_ml = ml_confidence if model_backed else 100.0
    for name in LEVEL_ORDER:
        required_conf, required_ml = level_floor(name, thresholds)
        if score >= required_conf and effective_ml >= required_ml:
            return name
    return None


def missing_level_reasons(
    confluence: float, ml_confidence: float, thresholds: ThresholdSet, model_backed: bool = True,
) -> list[str]:
    """Explain exactly which gates fail, with current and required values."""
    reasons: list[str] = []
    score = abs(confluence)
    early_conf, early_ml = level_floor("EARLY", thresholds)
    if score < early_conf:
        reasons.append(
            f"Confluence score: current {score:.1f}% | required >= {early_conf:.0f}% (STRONG {thresholds.min_confluence:.0f}%)"
        )
    if model_backed and ml_confidence < early_ml:
        reasons.append(
            f"ML confidence: current {ml_confidence:.1f}% | required >= {early_ml:.0f}% (STRONG {thresholds.min_ml_confidence:.0f}%)"
        )
    return reasons


def resolve_thresholds(settings: Settings, supplied: Any) -> ThresholdSet:
    def pick(name: str, default: Any) -> Any:
        value = getattr(supplied, name, None)
        return default if value is None else value

    return ThresholdSet(
        min_confluence=float(pick("min_confluence", settings.signal_min_confluence)),
        min_ml_confidence=float(pick("min_ml_confidence", settings.signal_min_ml_confidence)),
        news_block_minutes=int(pick("news_block_minutes", settings.news_block_minutes)),
        medium_confluence=float(pick("medium_confluence", settings.medium_confluence)),
        medium_ml_confidence=float(pick("medium_ml_confidence", settings.medium_ml_confidence)),
        early_confluence=float(pick("early_confluence", settings.early_confluence)),
        early_ml_confidence=float(pick("early_ml_confidence", settings.early_ml_confidence)),
    )


@dataclass(slots=True)
class GateResult:
    blocked: bool
    reasons: list[str] = field(default_factory=list)
    warnings: list[str] = field(default_factory=list)
    level: str | None = None


def evaluate_gates(
    confluence: float, ml: MLResult, news: dict[str, Any], adx: float,
    mtf_conflict: bool, thresholds: ThresholdSet,
) -> GateResult:
    """Hard gates (news, confluence, ML) plus non-blocking risk warnings."""
    result = GateResult(blocked=False)
    if news.get("blocked"):
        result.reasons.append(news.get("reason", "High-impact news block") + " — HARD BLOCK")
    direction = "BUY" if ml.buy >= ml.sell else "SELL"
    ml_confidence = getattr(ml, "buy" if direction == "BUY" else "sell")
    version = str(getattr(ml, "model_version", "") or "")
    model_backed = "rules-only" not in version
    level = classify_level(confluence, ml_confidence, thresholds, model_backed)
    result.level = level
    if level is None:
        result.reasons.extend(missing_level_reasons(confluence, ml_confidence, thresholds, model_backed))
    if abs(ml.buy - ml.sell) < 8:
        result.warnings.append("ML buy/sell probabilities nearly tied")
    if adx > 0 and adx < 20:
        result.warnings.append(f"ADX {adx:.1f} < 20: ranging market")
    if mtf_conflict:
        result.warnings.append("MTF conflict: higher timeframe opposes entry")
    result.blocked = bool(result.reasons)
    return result


@dataclass(slots=True)
class QualityThresholds:
    min_confluence: float
    min_rr: float
    mtf_conflict_penalty: float
    adx_trend_min: float


def evaluate_quality_gates(
    confluence: float, rr: float, adx: float, mtf_conflict: bool, thresholds: QualityThresholds,
) -> GateResult:
    """Second-stage gates that need the signal's computed risk/reward."""
    result = GateResult(blocked=False)
    if thresholds.min_rr > 0 and rr > 0 and rr < thresholds.min_rr:
        result.reasons.append(f"TP1 R:R: current {rr:.2f} | required >= {thresholds.min_rr:.2f}")
    required = thresholds.min_confluence
    if mtf_conflict and adx >= thresholds.adx_trend_min and thresholds.mtf_conflict_penalty > 0:
        required += thresholds.mtf_conflict_penalty
        result.warnings.append(
            f"MTF conflict penalty (ADX {adx:.1f}): required confluence raised to {required:.1f}%"
        )
    if abs(confluence) < required:
        label = "Confluence (adjusted)" if mtf_conflict and adx >= thresholds.adx_trend_min and thresholds.mtf_conflict_penalty > 0 else "Confluence score"
        result.reasons.append(
            f"{label}: current {abs(confluence):.1f}% | required >= {required:.1f}%"
        )
    result.blocked = bool(result.reasons)
    return result


__all__ = [
    "ConfluenceResult", "DEFAULT_WEIGHTS", "GateResult", "LEVEL_ORDER", "LEVEL_RISK_NOTES",
    "QualityThresholds", "ThresholdSet", "classify_level", "compute_confluence",
    "evaluate_gates", "evaluate_quality_gates", "level_floor", "missing_level_reasons",
    "parse_weights", "resolve_thresholds",
]
