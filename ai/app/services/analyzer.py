"""Analysis orchestrator: concepts -> confluence -> ML -> risk levels -> wire models."""
from __future__ import annotations

import logging
from time import perf_counter
from typing import Any

from app.config import Settings
from app.core import confluence as confluence_module
from app.core.confluence import signal_level
from app.core.concepts import context as context_concepts
from app.core.concepts import extras, multi_timeframe, price_action, smc, structure, technical
from app.core.concepts.base import CONCEPT_KEYS, ConceptContext, atr_value, get, make_score
from app.core.indicators import compute_indicators
from app.core.market import BarData
from app.core.ml import ensemble as ensemble_module
from app.core.ml.classifier import DirectionClassifier
from app.core.ml.features import build_feature_matrix
from app.core.ml.lstm import LSTMDirectionModel
from app.models.schemas import (
    AnalyzeRequest,
    AnalyzeResponse,
    ConceptScore,
    MarketContext,
    MLResult,
    NoTrade,
    Signal,
)

logger = logging.getLogger(__name__)

MIN_CANDLES = 30
CONCEPT_MODULES = (
    technical,
    structure,
    price_action,
    smc,
    extras,
    context_concepts,
    multi_timeframe,
)


def _snap_level(
    target: float, levels: list[float], direction: int, risk: float
) -> float:
    """Snap a take-profit to nearby structure without changing its R order."""
    best = target
    best_distance = float("inf")
    for level in levels:
        distance = (level - target) * direction
        if 0 <= distance <= 0.35 * risk and distance < best_distance:
            best, best_distance = level, distance
    return best


class Analyzer:
    """Stateless analyzer with per-request indicator caching."""

    def __init__(
        self,
        settings: Settings | None = None,
        classifier: DirectionClassifier | None = None,
        lstm: LSTMDirectionModel | None = None,
    ) -> None:
        from app.config import get_settings

        self.settings = settings or get_settings()
        self.classifier = classifier if classifier is not None else DirectionClassifier()
        self.lstm = lstm if lstm is not None else LSTMDirectionModel()
        self.weights = confluence_module.parse_weights(self.settings.concept_weights_json)

    def analyze(self, request: AnalyzeRequest) -> AnalyzeResponse:
        started = perf_counter()
        bars: dict[str, BarData] = {}
        for timeframe, candles in request.candles.items():
            bars[timeframe] = BarData.from_candles(candles, request.symbol, timeframe)
        primary = bars.get(request.timeframe)
        if primary is None or len(primary) == 0:
            fallback = next((b for b in bars.values() if len(b) > 0), None)
            primary = fallback or BarData.from_candles([], request.symbol, request.timeframe)
        return self.analyze_market(
            bars,
            primary,
            request.context,
            request.symbol,
            request.timeframe,
            started,
        )

    def analyze_market(
        self,
        bars_by_timeframe: dict[str, BarData],
        primary: BarData,
        market_context: MarketContext | None = None,
        symbol: str = "XAUUSD",
        timeframe: str | None = None,
        started: float | None = None,
    ) -> AnalyzeResponse:
        """Core pipeline; backtests call this with truncated BarData slices."""
        started = started if started is not None else perf_counter()
        context = market_context or MarketContext()
        tf = timeframe or primary.timeframe
        try:
            indicators = compute_indicators(primary)
            timeframes = dict(bars_by_timeframe)
            if primary.timeframe not in timeframes:
                timeframes[primary.timeframe] = primary
            mtf_indicators: dict[str, Any] = {primary.timeframe: indicators}
            for required in ("M15", "H1", "H4"):
                bars = timeframes.get(required)
                if bars is not None and len(bars) and required not in mtf_indicators:
                    mtf_indicators[required] = compute_indicators(bars)
            ctx = ConceptContext(
                primary=primary,
                indicators=indicators,
                timeframes=timeframes,
                mtf_indicators=mtf_indicators,
                market_context=context,
                settings=self.settings,
            )
            scores = self._concept_scores(ctx)
            conf = confluence_module.compute_confluence(scores, self.weights)
            ml = ensemble_module.predict(ctx, conf.score, self.classifier, self.lstm)
            ml_score = ensemble_module.concept_score(ml)
            scores.append(ml_score)
            breakdown = sorted(
                scores,
                key=lambda item: -abs(conf.contributions.get(item.concept, 0.0)),
            )

            thresholds = confluence_module.resolve_thresholds(self.settings, context.thresholds)
            news = context_concepts.news_block(ctx)
            adx = float(get(indicators.adx.get("adx"), len(primary) - 1, 0.0))
            mtf_conflict = bool(multi_timeframe.alignment(ctx)["conflict"])
            gates = confluence_module.evaluate_gates(
                conf.score, ml, news, adx, mtf_conflict, thresholds
            )
            why_not = list(gates.warnings)

# Detect cold-start ML (no trained model: buy=sell=0, no_trade=100, direction=0)
is_ml_cold_start = (
    ml is not None
    and hasattr(ml, 'buy')
    and hasattr(ml, 'sell')
    and hasattr(ml, 'no_trade')
    and ml.buy == 0
    and ml.sell == 0
    and ml.no_trade == 100
    and ml.direction == 0
)

sparse = len(primary) < MIN_CANDLES
if sparse:
    gates.reasons.insert(
        0,
        f"Insufficient closed candles ({len(primary)} < {MIN_CANDLES}) for a signal",
    )
    gates.blocked = True
    # Only overwrite ML if it wasn't already cold-start; preserve cold-start ML flag
    if not is_ml_cold_start:
        ml = MLResult(no_trade=100.0, model_version="cold-start")

# If ML is in cold start, skip the ML confidence gate but mark as EARLY
# and set direction from confluence sign instead of blocking entirely.
if is_ml_cold_start and not sparse:
    # Skip ML confidence gate; will produce EARLY signal with confluence-driven direction
    pass  # deliberately do NOT set gates.blocked = True here
    # Clear any prior ML-confidence block so confluence can drive the signal
    gates.reasons = [r for r in gates.reasons if "ML confidence" not in r]
    gates.warnings = list(gates.warnings) + [
        "ML model cold-start; signal driven by SMC/confluence, rated EARLY"
    ]

# Direction opposition: only block when both ML direction and confluence sign are non-zero
# and they oppose each other. Skip when ML is cold start (direction=0) or confluence is neutral.
if not is_ml_cold_start and conf.score != 0 and ml.direction != 0:
    if ml.direction * conf.score <= 0:
        gates.reasons.append("ML direction opposes concept confluence")
        gates.blocked = True
elif not is_ml_cold_start and conf.score == 0 and ml.direction != 0:
    # Confluence is neutral but ML has a direction; allow but downgrade
    gates.warnings.append(
        "ML direction active but confluence is neutral; signal rated EARLY"
    )

if gates.blocked:
    reasons = list(gates.reasons) + list(gates.warnings)
    reasons.extend(f"{s.concept}: {s.reason}" for s in conf.negatives[:3])
    no_trade = NoTrade(
        symbol=symbol,
        timeframe=tf,
        time=primary.last_time,
        confluence=round(conf.score, 2),
        ml_confidence=round(ml.confidence, 2),
        reasons=reasons[:10] or ["No qualifying setup"],
        breakdown=breakdown,
    )
    return AnalyzeResponse(
        no_trade=no_trade,
        breakdown=breakdown,
        ml=self._ml_result(ml),
        latency_ms=round((perf_counter() - started) * 1000.0, 3),
    )

direction = ml.direction or (1 if conf.score > 0 else -1)
signal = self._build_signal(
    ctx, direction, conf.score, ml, breakdown, conf.positives, why_not, symbol, tf
)
return AnalyzeResponse(
    signal=signal,
    breakdown=breakdown,
    ml=self._ml_result(ml),
    latency_ms=round((perf_counter() - started) * 1000.0, 3),
)
            )
            return AnalyzeResponse(
                signal=signal,
                breakdown=breakdown,
                ml=self._ml_result(ml),
                latency_ms=round((perf_counter() - started) * 1000.0, 3),
            )
        except Exception as exc:  # /analyze must never 500 on sparse or odd data
            logger.exception("analysis failed, returning no-trade: %s", exc)
            fallback_breakdown = [
                make_score(key, 0.0, "analysis unavailable: " + type(exc).__name__)
                for key in CONCEPT_KEYS
            ]
            return AnalyzeResponse(
                no_trade=NoTrade(
                    symbol=symbol,
                    timeframe=tf,
                    time=primary.last_time,
                    confluence=0.0,
                    ml_confidence=0.0,
                    reasons=[f"Analysis unavailable: {type(exc).__name__}"],
                    breakdown=fallback_breakdown,
                ),
                breakdown=fallback_breakdown,
                ml=MLResult(),
                latency_ms=round((perf_counter() - started) * 1000.0, 3),
            )

    @staticmethod
    def _ml_result(ml: ensemble_module.EnsembleResult) -> MLResult:
        return MLResult(
            buy=ml.buy,
            sell=ml.sell,
            no_trade=ml.no_trade,
            model_version=ml.model_version,
        )

    @staticmethod
    def _concept_scores(ctx: ConceptContext) -> list[ConceptScore]:
        scores: list[ConceptScore] = []
        for module in CONCEPT_MODULES:
            for key in module.SCORERS:
                scores.append(module.score(ctx, key))
        # Guarantee the canonical key set even if a family changes.
        present = {score.concept for score in scores}
        for key in CONCEPT_KEYS:
            if key != "ml.ensemble" and key not in present:
                scores.append(make_score(key, 0.0, "concept not available"))
        return scores

    @staticmethod
    def _build_signal(
        ctx: ConceptContext,
        direction: int,
        confluence: float,
        ml: ensemble_module.EnsembleResult,
        breakdown: list[ConceptScore],
        positives: list[ConceptScore],
        why_not: list[str],
        symbol: str,
        timeframe: str,
    ) -> Signal:
        bars = ctx.primary
        i = len(bars) - 1
        entry = float(get(bars.close, i))
        atr = atr_value(ctx)
        level_map = structure.levels(ctx)
        supports = level_map["support"]
        resistances = level_map["resistance"]

        if direction > 0:
            structure_sl = (supports[0] - 0.1 * atr) if supports else entry - 2.0 * atr
            atr_sl = entry - 1.5 * atr
            sl = max(structure_sl, atr_sl)  # tighter (closer) of the two stops
            risk = max(min(entry - sl, 3.0 * atr), 0.3 * atr)
            sl = entry - risk
            snap_levels = resistances
        else:
            structure_sl = (resistances[0] + 0.1 * atr) if resistances else entry + 2.0 * atr
            atr_sl = entry + 1.5 * atr
            sl = min(structure_sl, atr_sl)
            risk = max(min(sl - entry, 3.0 * atr), 0.3 * atr)
            sl = entry + risk
            snap_levels = supports
        # Ensure SL is on the correct side of entry for the direction
        if direction > 0 and sl >= entry:
            sl = entry - max(risk, 0.3 * atr)
        if direction < 0 and sl <= entry:
            sl = entry + max(risk, 0.3 * atr)
        risk = max(risk, 1e-8)
        tp1 = _snap_level(entry + direction * risk, snap_levels, direction, risk)
        tp2 = _snap_level(entry + direction * 2 * risk, snap_levels, direction, risk)
        tp3 = _snap_level(entry + direction * 3 * risk, snap_levels, direction, risk)
        # Preserve monotonic target ordering after snapping.
        tp2 = max(tp2, tp1 + 0.5 * risk) if direction > 0 else min(tp2, tp1 - 0.5 * risk)
        tp3 = max(tp3, tp2 + 0.5 * risk) if direction > 0 else min(tp3, tp2 - 0.5 * risk)
        # Enforce TP ordering: for SELL, tp1 > tp2 > tp3 (all below entry)
        if direction < 0:
            # Ensure TP levels are below entry and properly descending
            if tp1 >= entry:
                tp1 = entry - risk
            if tp2 >= tp1:
                tp2 = tp1 - max(risk * 0.5, 0.1 * atr)
            if tp3 >= tp2:
                tp3 = tp2 - max(risk * 0.5, 0.1 * atr)
        rr1 = round(abs(tp1 - entry) / risk, 2)
        rr2 = round(abs(tp2 - entry) / risk, 2)
        rr3 = round(abs(tp3 - entry) / risk, 2)
        rr = rr1  # Primary RR is for TP1
        # Primary RR is for TP1; TP2/TP3 RRs are available for display
        confidence = round(max(0.0, min(100.0, 0.6 * abs(confluence) + 0.4 * ml.confidence)), 2)
        session = smc.session_name(bars.last_time)
        reasons = [f"{score.concept}: {score.reason}" for score in positives[:5]]
        blockers = list(why_not)
        blockers.extend(
            f"{score.concept}: {score.reason}"
            for score in sorted(breakdown, key=lambda item: item.score)[:2]
            if score.score < -5
        )
        sig_level = signal_level(round(confluence, 2), ml.confidence)
        return Signal(
            symbol=symbol,
            direction="BUY" if direction > 0 else "SELL",
            timeframe=timeframe,
            time=bars.last_time,
            entry=round(entry, 4),
            sl=round(sl, 4),
            tp1=round(tp1, 4),
            tp2=round(tp2, 4),
            tp3=round(tp3, 4),
            rr=rr,
            confidence=confidence,
            confluence=round(confluence, 2),
            signal_level=sig_level if sig_level else "",
            session=session,
            reasons=reasons[:6],
            why_not=blockers[:5],
            breakdown=breakdown,
            ml=MLResult(
                buy=ml.buy,
                sell=ml.sell,
                no_trade=ml.no_trade,
                model_version=ml.model_version,
            ),
        )


__all__ = ["Analyzer", "MIN_CANDLES"]
