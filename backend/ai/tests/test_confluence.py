"""Confluence weighting and hard-gate tests."""
from __future__ import annotations

from app.config import Settings
from app.core.confluence import (
    DEFAULT_WEIGHTS, GateResult, QualityThresholds, ThresholdSet, compute_confluence,
    evaluate_gates, evaluate_quality_gates, parse_weights,
)
from app.models.schemas import ConceptScore, MLResult


def test_weights_override_and_confluence_sign():
    weights = parse_weights('{"trend.ema": 2.5, "unknown": 9}')
    assert weights["trend.ema"] == 2.5
    assert "unknown" not in weights
    assert parse_weights("not json") == DEFAULT_WEIGHTS
    scores = [
        ConceptScore(concept="trend.ema", score=80, reason="bull"),
        ConceptScore(concept="trend.macd", score=60, reason="bull"),
        ConceptScore(concept="smc.fvg", score=-70, reason="bear"),
    ]
    result = compute_confluence(scores)
    assert 0 < result.score < 100
    assert result.positives[0].concept == "trend.ema"
    assert result.negatives[0].concept == "smc.fvg"
    assert result.breakdown[0].concept in {"trend.ema", "smc.fvg"}
    assert compute_confluence([]).score == 0.0


def test_hard_gates():
    thresholds = ThresholdSet(min_confluence=70, min_ml_confidence=65, news_block_minutes=30)
    ml = MLResult(buy=80, sell=10, no_trade=10)
    good = evaluate_gates(82, ml, {"blocked": False}, 28, False, thresholds)
    assert not good.blocked

    blocked = evaluate_gates(82, ml, {"blocked": True, "reason": "NFP in 5 min"}, 28, False, thresholds)
    assert blocked.blocked and any("HARD BLOCK" in r for r in blocked.reasons)
    # Tiered minimum-confluence rule: 50 passes MEDIUM (50 >= 50), <35 is blocked.
    medium = evaluate_gates(50, ml, {"blocked": False}, 28, False, thresholds)
    assert not medium.blocked and medium.level == "MEDIUM"
    assert evaluate_gates(30, ml, {"blocked": False}, 28, False, thresholds).blocked
    strict = ThresholdSet(
        min_confluence=70, min_ml_confidence=65, news_block_minutes=30,
        medium_confluence=70, early_confluence=70,
    )
    assert evaluate_gates(50, ml, {"blocked": False}, 28, False, strict).blocked
    assert evaluate_gates(82, MLResult(buy=30, sell=20), {"blocked": False}, 28, False, thresholds).blocked
    strict_ml = ThresholdSet(
        min_confluence=70, min_ml_confidence=65, news_block_minutes=30,
        medium_ml_confidence=65, early_ml_confidence=65,
    )
    assert evaluate_gates(82, MLResult(buy=40, sell=30), {"blocked": False}, 28, False, strict_ml).blocked

    warnings = evaluate_gates(82, ml, {"blocked": False}, 14, True, thresholds)
    assert not warnings.blocked
    assert len(warnings.warnings) == 2
    assert any("ADX" in w for w in warnings.warnings)
    assert any("MTF" in w for w in warnings.warnings)


def test_rules_only_vote_skips_ml_confidence_gate():
    thresholds = ThresholdSet(min_confluence=70, min_ml_confidence=65, news_block_minutes=30)
    ml = MLResult(buy=63, sell=10, no_trade=27, model_version="rules-only")
    assert not evaluate_gates(75, ml, {"blocked": False}, 28, False, thresholds).blocked


def test_confluence_gate_uses_magnitude_for_short_signals():
    thresholds = ThresholdSet(min_confluence=70, min_ml_confidence=65, news_block_minutes=30)
    sell_ml = MLResult(buy=8, sell=86, no_trade=6)
    assert not evaluate_gates(-82, sell_ml, {"blocked": False}, 28, False, thresholds).blocked
    # Below early floor (-30) is blocked; -50 qualifies only as MEDIUM unless strict floor is set.
    assert evaluate_gates(-30, sell_ml, {"blocked": False}, 28, False, thresholds).blocked
    assert evaluate_gates(-50, sell_ml, {"blocked": False}, 28, False, thresholds).level == "MEDIUM"
    strict = ThresholdSet(
        min_confluence=70, min_ml_confidence=65, news_block_minutes=30,
        medium_confluence=70, early_confluence=70,
    )
    assert evaluate_gates(-50, sell_ml, {"blocked": False}, 28, False, strict).blocked


def test_quality_gates_enforce_rr_and_counter_trend():
    quality = QualityThresholds(
        min_confluence=70, min_rr=1.2, mtf_conflict_penalty=10, adx_trend_min=25,
    )
    assert not evaluate_quality_gates(-82, 1.5, 28, False, quality).blocked
    low_rr = evaluate_quality_gates(-82, 1.0, 28, False, quality)
    assert low_rr.blocked and any("R:R" in r for r in low_rr.reasons)
    counter = evaluate_quality_gates(-75, 1.5, 28, True, quality)
    assert counter.blocked and any("adjusted" in r for r in counter.reasons)
    assert not evaluate_quality_gates(-85, 1.5, 28, True, quality).blocked


def test_settings_thresholds_are_configurable(settings: Settings):
    assert settings.signal_min_confluence == 70.0
    assert settings.news_block_minutes == 30
