"""Analysis orchestrator: concepts -> confluence -> ML -> risk levels -> wire models."""
from __future__ import annotations

import logging
from time import perf_counter, time as unix_time
from typing import Any

from app.config import Settings, get_settings
from app.core import confluence as confluence_module
from app.core.concepts import context as context_concepts
from app.core.concepts import extras, multi_timeframe, price_action, smc, structure, technical
from app.core.concepts.base import CONCEPT_KEYS, ConceptContext, atr_value, get, make_score
from app.core.indicators import compute_indicators
from app.core.market import BarData
from app.core.ml import ensemble as ensemble_module
from app.core.ml.classifier import DirectionClassifier
from app.core.ml.lstm import LSTMDirectionModel
from app.models.schemas import (
    AnalyzeRequest, AnalyzeResponse, ConceptScore, MarketContext, MLResult, NoTrade, Signal,
)

logger = logging.getLogger(__name__)

MIN_CANDLES = 30
CONCEPT_MODULES = (technical, structure, price_action, smc, extras, context_concepts, multi_timeframe)


def _snap_level(target: float, levels: list[float], direction: int, risk: float) -> float:
    """Snap a take-profit to nearby structure without changing its R order."""
    best, best_distance = target, float("inf")
    for level in levels:
        distance = (level - target) * direction
        if 0 <= distance <= 0.35 * risk and distance < best_distance:
            best, best_distance = level, distance
    return best


def _recommendation(
    ml: ensemble_module.EnsembleResult, direction: str | None
) -> tuple[str, float]:
    """Three-way chart recommendation (BUY/SELL/HOLD) and its confidence.

    A live directional signal wins outright. Otherwise the dominant class of the
    ML three-way output decides, with NO_TRADE mapped to HOLD.
    """
    if direction == "BUY":
        return "BUY", round(max(0.0, float(ml.buy)), 2)
    if direction == "SELL":
        return "SELL", round(max(0.0, float(ml.sell)), 2)
    options = {"BUY": float(ml.buy), "SELL": float(ml.sell), "HOLD": float(ml.no_trade)}
    action = max(options, key=options.get)
    return action, round(max(0.0, options[action]), 2)


class Analyzer:
    """Stateless analyzer with per-request indicator caching."""

    def __init__(
        self, settings: Settings | None = None,
        classifier: DirectionClassifier | None = None,
        lstm: LSTMDirectionModel | None = None,
    ) -> None:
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
            bars, primary, request.context, request.symbol, request.timeframe, started
        )

    def analyze_market(
        self, bars_by_timeframe: dict[str, BarData], primary: BarData,
        market_context: MarketContext | None = None, symbol: str = "XAUUSD",
        timeframe: str | None = None, started: float | None = None,
    ) -> AnalyzeResponse:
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
                primary=primary, indicators=indicators, timeframes=timeframes,
                mtf_indicators=mtf_indicators, market_context=context, settings=self.settings,
            )
            scores = self._concept_scores(ctx)
            conf = confluence_module.compute_confluence(scores, self.weights)
            adx = float(get(indicators.adx.get("adx"), len(primary) - 1, 0.0))
            mtf_conflict = bool(multi_timeframe.alignment(ctx)["conflict"])
            regime_note = ""
            i = len(primary) - 1
            ema9 = get(indicators.ema.get("ema9"), i)
            ema21 = get(indicators.ema.get("ema21"), i)
            ema50 = get(indicators.ema.get("ema50"), i)
            close = get(primary.close, i)
            trend_regime = (
                adx >= self.settings.signal_adx_trend_min
                and not mtf_conflict
                and (
                    (ema9 > ema21 > ema50 > 0 and close > ema21)
                    or (0 < ema9 < ema21 < ema50 and close < ema21)
                )
            )
            if trend_regime:
                # Conviction is higher when trend, strength and MTF agree.
                conf.score = max(-100.0, min(100.0, conf.score * 1.18))
                regime_note = f"Strong trend regime (ADX {adx:.1f}): confluence conviction x1.18"
            ml = ensemble_module.predict(
                ctx, conf.score, self.classifier, self.lstm,
                min_accuracy=self.settings.ml_min_accuracy,
            )
            scores.append(ensemble_module.concept_score(ml))
            breakdown = sorted(
                scores, key=lambda item: -abs(conf.contributions.get(item.concept, 0.0))
            )

            thresholds = confluence_module.resolve_thresholds(self.settings, context.thresholds)
            news = context_concepts.news_block(ctx)
            cold_start_reason: str | None = None
            if len(primary) < MIN_CANDLES:
                cold_start_reason = f"Insufficient closed candles ({len(primary)} < {MIN_CANDLES}) for a signal"
                ml = ensemble_module.EnsembleResult(
                    no_trade=100.0, model_version="cold-start"
                )

            candidates = [
                self._evaluate_candidate(
                    ctx, direction, conf, ml, news, adx, mtf_conflict, thresholds,
                    breakdown, regime_note, symbol, tf, cold_start_reason,
                )
                for direction in (1, -1)
            ]
            passing = [c for c in candidates if c["signal"] is not None]
            if passing:
                winner = max(passing, key=lambda c: (c["side_ml"], c["signed_conf"]))
                signal = winner["signal"]
                action, action_conf = _recommendation(ml, signal.direction)
                return AnalyzeResponse(
                    signal=signal, breakdown=breakdown, ml=self._ml_result(ml),
                    action=action, action_confidence=action_conf,
                    latency_ms=round((perf_counter() - started) * 1000.0, 3),
                )

            reasons: list[str] = []
            for cand in candidates:
                reasons.extend(cand["reasons"][:3])
            for s in breakdown:
                if abs(s.score) > 5 and len(reasons) < 10:
                    reasons.append(f"{s.concept}: {s.reason}")
            deduped_reasons = list(dict.fromkeys(reasons))[:10] or ["No qualifying setup"]
            no_trade = NoTrade(
                symbol=symbol, timeframe=tf, time=primary.last_time,
                confluence=round(conf.score, 2), ml_confidence=round(ml.confidence, 2),
                evaluated_at=int(unix_time()),
                reasons=deduped_reasons, breakdown=breakdown,
            )
            action, action_conf = _recommendation(ml, None)
            return AnalyzeResponse(
                no_trade=no_trade, breakdown=breakdown, ml=self._ml_result(ml),
                action=action, action_confidence=action_conf,
                latency_ms=round((perf_counter() - started) * 1000.0, 3),
            )
        except Exception as exc:  # /analyze never 500s on sparse or odd data
            logger.exception("analysis failed, returning no-trade: %s", exc)
            fallback = [
                make_score(key, 0.0, "analysis unavailable: " + type(exc).__name__)
                for key in CONCEPT_KEYS
            ]
            return AnalyzeResponse(
                no_trade=NoTrade(
                    symbol=symbol, timeframe=tf, time=primary.last_time, confluence=0.0,
                    ml_confidence=0.0, evaluated_at=int(unix_time()),
                    reasons=[f"Analysis unavailable: {type(exc).__name__}"],
                    breakdown=fallback,
                ),
                breakdown=fallback, ml=MLResult(),
                latency_ms=round((perf_counter() - started) * 1000.0, 3),
            )

    @staticmethod
    def _ml_result(ml: ensemble_module.EnsembleResult) -> MLResult:
        return MLResult(
            buy=ml.buy, sell=ml.sell, no_trade=ml.no_trade, model_version=ml.model_version
        )

    @staticmethod
    def _concept_scores(ctx: ConceptContext) -> list[ConceptScore]:
        scores: list[ConceptScore] = []
        for module in CONCEPT_MODULES:
            for key in module.SCORERS:
                scores.append(module.score(ctx, key))
        present = {score.concept for score in scores}
        for key in CONCEPT_KEYS:
            if key != "ml.ensemble" and key not in present:
                scores.append(make_score(key, 0.0, "concept not available"))
        return scores

    def _evaluate_candidate(
        self,
        ctx: ConceptContext,
        direction: int,
        conf: confluence_module.ConfluenceResult,
        ml: ensemble_module.EnsembleResult,
        news: dict[str, Any],
        adx: float,
        mtf_conflict: bool,
        thresholds: Any,
        breakdown: list[ConceptScore],
        regime_note: str,
        symbol: str,
        tf: str,
        cold_start_reason: str | None,
    ) -> dict[str, Any]:
        """Evaluate BUY (+1) or SELL (-1) candidate independently through identical gates."""
        label = "BUY" if direction > 0 else "SELL"
        signed_conf = float(conf.score) * direction
        side_ml = float(ml.buy if direction > 0 else ml.sell)
        opp_ml = float(ml.sell if direction > 0 else ml.buy)
        is_rules_only = "rules-only" in (ml.model_version or "").lower()
        effective_score = signed_conf * direction if signed_conf > 0 else 0.0
        gates = confluence_module.evaluate_gates(
            effective_score, ml, news, adx, mtf_conflict, thresholds
        )
        block_reasons: list[str] = []
        if cold_start_reason:
            block_reasons.append(cold_start_reason)
        if signed_conf <= 0:
            block_reasons.append(f"{label} blocked: net confluence {conf.score:+.1f}% opposes {label}")
        if not is_rules_only and opp_ml > side_ml:
            block_reasons.append(
                f"{label} blocked: ML {label} {side_ml:.1f}% below opposing {opp_ml:.1f}%"
            )
        block_reasons.extend(gates.reasons)
        if block_reasons or gates.blocked:
            return {
                "direction": direction,
                "signal": None,
                "side_ml": side_ml,
                "signed_conf": signed_conf,
                "reasons": block_reasons + list(gates.warnings),
            }

        aligned = sorted(
            (s for s in breakdown if s.score * direction > 5),
            key=lambda item: -abs(item.score),
        )
        why_not = list(gates.warnings)
        signal = self._build_signal(
            ctx, direction, conf.score, ml, breakdown, aligned, why_not, symbol, tf
        )
        signal.signal_level = gates.level or "STRONG"
        signal.risk_note = confluence_module.LEVEL_RISK_NOTES.get(signal.signal_level, "")
        required_conf, _ = confluence_module.level_floor(gates.level or "STRONG", thresholds)
        quality = confluence_module.evaluate_quality_gates(
            effective_score, signal.rr, adx, mtf_conflict,
            confluence_module.QualityThresholds(
                min_confluence=required_conf,
                min_rr=self.settings.signal_min_rr,
                mtf_conflict_penalty=self.settings.signal_mtf_conflict_penalty,
                adx_trend_min=self.settings.signal_adx_trend_min,
            ),
        )
        why_not = list(why_not) + list(quality.warnings)
        if quality.blocked:
            return {
                "direction": direction,
                "signal": None,
                "side_ml": side_ml,
                "signed_conf": signed_conf,
                "reasons": list(gates.warnings) + list(quality.warnings) + list(quality.reasons),
            }
        signal.why_not = why_not[:5]
        if regime_note:
            signal.reasons.insert(0, regime_note)
            signal.reasons = signal.reasons[:6]
        return {
            "direction": direction,
            "signal": signal,
            "side_ml": side_ml,
            "signed_conf": signed_conf,
            "reasons": [],
        }

    @staticmethod
    def _build_signal(
        ctx: ConceptContext, direction: int, confluence: float,
        ml: ensemble_module.EnsembleResult, breakdown: list[ConceptScore],
        positives: list[ConceptScore], why_not: list[str], symbol: str, timeframe: str,
    ) -> Signal:
        bars = ctx.primary
        i = len(bars) - 1
        entry = float(get(bars.close, i))
        atr = atr_value(ctx)
        level_map = structure.levels(ctx)
        supports, resistances = level_map["support"], level_map["resistance"]
        if direction > 0:
            structure_sl = supports[0] - 0.1 * atr if supports else entry - 2.0 * atr
            atr_sl = entry - 1.5 * atr
            sl = max(structure_sl, atr_sl)  # tighter of ATR and structure stops
            risk = max(min(entry - sl, 3.0 * atr), 0.3 * atr)
            sl = entry - risk
            snap_levels = resistances
        else:
            structure_sl = resistances[0] + 0.1 * atr if resistances else entry + 2.0 * atr
            atr_sl = entry + 1.5 * atr
            sl = min(structure_sl, atr_sl)
            risk = max(min(sl - entry, 3.0 * atr), 0.3 * atr)
            sl = entry + risk
            snap_levels = supports
        risk = max(risk, 1e-8)
        tp1 = _snap_level(entry + direction * risk, snap_levels, direction, risk)
        tp2 = _snap_level(entry + direction * 2 * risk, snap_levels, direction, risk)
        tp3 = _snap_level(entry + direction * 3 * risk, snap_levels, direction, risk)
        tp2 = max(tp2, tp1 + 0.5 * risk) if direction > 0 else min(tp2, tp1 - 0.5 * risk)
        tp3 = max(tp3, tp2 + 0.5 * risk) if direction > 0 else min(tp3, tp2 - 0.5 * risk)
        side_ml = float(ml.buy if direction > 0 else ml.sell)
        confidence = round(max(0.0, min(100.0, 0.6 * abs(confluence) + 0.4 * side_ml)), 2)
        reasons = [f"{score.concept}: {score.reason}" for score in positives[:5]]
        blockers = list(why_not)
        blockers.extend(
            f"{score.concept}: {score.reason}"
            for score in sorted(breakdown, key=lambda item: item.score * direction)[:2]
            if score.score * direction < -5
        )
        return Signal(
            symbol=symbol, direction="BUY" if direction > 0 else "SELL", timeframe=timeframe,
            time=bars.last_time, entry=round(entry, 4), sl=round(sl, 4),
            tp1=round(tp1, 4), tp2=round(tp2, 4), tp3=round(tp3, 4),
            rr=round(abs(tp1 - entry) / risk, 2), confidence=confidence,
            confluence=round(confluence, 2), session=smc.session_name(bars.last_time),
            reasons=reasons[:6], why_not=blockers[:5], breakdown=breakdown,
            ml=MLResult(buy=ml.buy, sell=ml.sell, no_trade=ml.no_trade, model_version=ml.model_version),
        )


__all__ = ["Analyzer", "MIN_CANDLES"]
