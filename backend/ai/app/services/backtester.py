"""Deterministic, bounded walk-forward backtester."""
from __future__ import annotations

from datetime import datetime, timezone
import logging
from typing import Any

import numpy as np

from app.config import Settings, get_settings
from app.core.concepts.base import ConceptContext
from app.core.indicators import compute_indicators
from app.core.market import BarData
from app.core.ml.classifier import DirectionClassifier
from app.core.ml.features import build_feature_matrix, labels_from_prices
from app.models.schemas import BacktestRequest, BacktestResponse, MarketContext, Signal

from .analyzer import Analyzer
from .trainer import Trainer

logger = logging.getLogger(__name__)

WARMUP_BARS = 60
MAX_HOLD_BARS = 40
PIP_SIZE = 0.01  # XAUUSD quote increment


def _stats() -> dict[str, float]:
    return {
        "trades": 0.0,
        "wins": 0.0,
        "losses": 0.0,
        "netR": 0.0,
        "totalPips": 0.0,
        "winRate": 0.0,
        "profitFactor": 0.0,
        "maxDrawdownPips": 0.0,
        "_equityPips": 0.0,
        "_peakPips": 0.0,
    }


def _update_stats(stats: dict[str, float], r_multiple: float, pips: float) -> None:
    stats["trades"] += 1
    stats["netR"] += r_multiple
    stats["totalPips"] += pips
    stats["_equityPips"] += pips
    if stats["_equityPips"] > stats["_peakPips"]:
        stats["_peakPips"] = stats["_equityPips"]
    dd = stats["_peakPips"] - stats["_equityPips"]
    if dd > stats["maxDrawdownPips"]:
        stats["maxDrawdownPips"] = dd
    if pips > 0:
        stats["wins"] += 1
        stats["winRate"] = stats["wins"] / stats["trades"] * 100.0
        key = "grossProfit"
    else:
        stats["losses"] += 1
        key = "grossLoss"
    stats[key] = stats.get(key, 0.0) + abs(pips if pips != 0 else r_multiple)


def _finalise(stats: dict[str, float]) -> dict[str, float]:
    profit, loss = stats.get("grossProfit", 0.0), stats.get("grossLoss", 0.0)
    stats["profitFactor"] = round(profit / loss, 3) if loss > 0 else (99.0 if profit > 0 else 0.0)
    stats["netR"] = round(stats["netR"], 3)
    stats["totalPips"] = round(stats["totalPips"], 2)
    stats["winRate"] = round(stats["winRate"], 2)
    stats["maxDrawdownPips"] = round(stats["maxDrawdownPips"], 2)
    stats.pop("_equityPips", None)
    stats.pop("_peakPips", None)
    stats.pop("grossProfit", None)
    stats.pop("grossLoss", None)
    return stats


class Backtester:
    """Replays closed candles through the live analyzer, SL-first conservatism."""

    def __init__(
        self, analyzer: Analyzer | None = None, settings: Settings | None = None,
        trainer: Trainer | None = None,
    ) -> None:
        self.settings = settings or get_settings()
        if analyzer is not None:
            self.analyzer = analyzer
            self.trainer = trainer or Trainer(settings=self.settings)
        else:
            self.analyzer = Analyzer(settings=self.settings)
            self.trainer = trainer or Trainer(settings=self.settings, analyzer=self.analyzer)

    async def _load_candles(self, request: BacktestRequest) -> dict[str, BarData]:
        if request.candles:
            return {
                timeframe: BarData.from_candles(candles, request.symbol, timeframe)
                for timeframe, candles in request.candles.items()
            }
        database = await self.trainer._load_database(request.days, request.timeframe)
        if database and len(database) >= WARMUP_BARS + 20:
            return {request.timeframe: BarData.from_candles(database, request.symbol, request.timeframe)}
        local = self.trainer._load_local(request.timeframe)
        if local and len(local) >= WARMUP_BARS + 20:
            return {request.timeframe: BarData.from_candles(local, request.symbol, request.timeframe)}
        return {}

    @staticmethod
    def _prefix(bars: dict[str, BarData], cutoff_time: int) -> dict[str, BarData]:
        return {
            timeframe: series.slice(int(np.searchsorted(series.time, cutoff_time, side="right")))
            for timeframe, series in bars.items()
        }

    @staticmethod
    def _simulate(
        signal: Signal, bars: BarData, index: int, spread_pips: float = 30.0, slippage_pips: float = 5.0,
    ) -> dict[str, Any]:
        risk = abs(signal.entry - signal.sl)
        if risk <= 1e-9:
            return {"r": 0.0, "pips": 0.0, "exit": signal.entry, "reason": "invalid risk", "tpReached": 0}
        direction = 1 if signal.direction == "BUY" else -1
        cost_price = max(0.0, float(spread_pips) + float(slippage_pips)) * PIP_SIZE
        # Enter on next bar open + half-cost; exit suffers remaining half-cost.
        next_idx = min(index + 1, len(bars) - 1)
        entry_price = float(bars.open[next_idx]) + direction * (0.5 * cost_price)
        outcome = "time_exit"
        exit_price = float(bars.close[next_idx]) - direction * (0.5 * cost_price)
        reached = 0
        for j in range(index + 1, min(len(bars), index + 1 + MAX_HOLD_BARS)):
            high, low = float(bars.high[j]), float(bars.low[j])
            if direction > 0:
                if low <= signal.sl and high >= signal.tp1:
                    exit_price, outcome = float(signal.sl) - 0.5 * cost_price, "sl"  # SL-first conservatism
                    break
                if low <= signal.sl:
                    exit_price, outcome = float(signal.sl) - 0.5 * cost_price, "sl"
                    break
                if high >= signal.tp3:
                    exit_price, outcome, reached = float(signal.tp3) - 0.5 * cost_price, "tp3", 3
                    break
                if high >= signal.tp2:
                    reached = 2
                if high >= signal.tp1:
                    exit_price, outcome, reached = float(signal.tp1) - 0.5 * cost_price, "tp1", max(1, reached)
                    break
            else:
                if high >= signal.sl and low <= signal.tp1:
                    exit_price, outcome = float(signal.sl) + 0.5 * cost_price, "sl"
                    break
                if high >= signal.sl:
                    exit_price, outcome = float(signal.sl) + 0.5 * cost_price, "sl"
                    break
                if low <= signal.tp3:
                    exit_price, outcome, reached = float(signal.tp3) + 0.5 * cost_price, "tp3", 3
                    break
                if low <= signal.tp2:
                    reached = 2
                if low <= signal.tp1:
                    exit_price, outcome, reached = float(signal.tp1) + 0.5 * cost_price, "tp1", max(1, reached)
                    break
        raw_pnl = (exit_price - entry_price) * direction
        return {
            "r": round(raw_pnl / risk, 4),
            "pips": round(raw_pnl / PIP_SIZE, 2),
            "exit": round(exit_price, 4),
            "reason": outcome,
            "tpReached": reached,
        }

    def _prepare_oos_analyzer(
        self, bars: dict[str, BarData], primary: BarData, request: BacktestRequest, first: int,
    ) -> tuple[Analyzer, int, bool, int, str]:
        """Ensure tested bars were never seen by the classifier during training."""
        clf = self.analyzer.classifier
        metrics = getattr(clf, "metrics", {}) or {}
        train_end_time = int(metrics.get("trainEndTime", 0) or 0)
        n = len(primary)

        if clf and clf.ready and train_end_time > 0:
            post_idx = int(np.searchsorted(primary.time, train_end_time, side="right"))
            if n - max(first, post_idx) >= 15:
                oos_first = max(first, post_idx)
                ts_label = datetime.fromtimestamp(train_end_time, tz=timezone.utc).strftime("%Y-%m-%d %H:%M UTC")
                return (
                    self.analyzer,
                    oos_first,
                    True,
                    train_end_time,
                    f"Out-of-sample only: bars strictly after training cutoff {ts_label}",
                )

        # Otherwise train a chronological walk-forward model strictly before `first` (never touching tested bars).
        split_end = max(WARMUP_BARS, int(n * 0.6))
        if first >= 80:
            split_end = first
        if split_end >= 60 and n - split_end >= 10:
            train_slice = primary.slice(split_end)
            ind = compute_indicators(train_slice)
            ctx = ConceptContext(
                primary=train_slice, indicators=ind, timeframes={request.timeframe: train_slice},
                mtf_indicators={request.timeframe: ind}, market_context=request.context, settings=self.settings,
            )
            X = build_feature_matrix(ctx)
            y = labels_from_prices(train_slice.high, train_slice.low, train_slice.close, atr=ind.atr.get("atr"))
            wf_clf = DirectionClassifier()
            try:
                wf_clf.train(X, y)
                wf_end = int(train_slice.time[-1])
                ts_label = datetime.fromtimestamp(wf_end, tz=timezone.utc).strftime("%Y-%m-%d %H:%M UTC")
                wf_analyzer = Analyzer(settings=self.settings, classifier=wf_clf, lstm=self.analyzer.lstm)
                return (
                    wf_analyzer,
                    max(first, split_end),
                    True,
                    wf_end,
                    f"Walk-forward out-of-sample: trained prior to {ts_label}, evaluated on unseen bars",
                )
            except Exception as exc:
                logger.info("walk-forward classifier skipped (%s); falling back to rules-only OOS", type(exc).__name__)

        rules_analyzer = Analyzer(settings=self.settings, classifier=DirectionClassifier(), lstm=self.analyzer.lstm)
        return (
            rules_analyzer,
            first,
            True,
            0,
            "Rules-only out-of-sample evaluation (no ML fit on tested bars)",
        )

    async def run(self, request: BacktestRequest) -> BacktestResponse:
        bars = await self._load_candles(request)
        primary = bars.get(request.timeframe)
        if not bars:
            return BacktestResponse(
                days=request.days, timeframe=request.timeframe, symbol=request.symbol,
                initial_balance=request.initial_balance, final_balance=request.initial_balance,
                spread_pips=request.spread_pips, slippage_pips=request.slippage_pips,
                equity_curve=[request.initial_balance], bars_processed=0,
            )
        if primary is None or len(primary) == 0:
            primary = next(iter(bars.values()))
        n = len(primary)
        if n < WARMUP_BARS + 5:
            return BacktestResponse(
                days=request.days, timeframe=request.timeframe, symbol=request.symbol,
                initial_balance=request.initial_balance, final_balance=request.initial_balance,
                spread_pips=request.spread_pips, slippage_pips=request.slippage_pips,
                equity_curve=[request.initial_balance], bars_processed=n,
            )
        cutoff = int(primary.time[-1]) - max(1, request.days) * 86400
        first = max(WARMUP_BARS, int(np.searchsorted(primary.time, cutoff, side="left")))
        eval_analyzer, first, is_oos, train_end_time, oos_note = (
            self._prepare_oos_analyzer(bars, primary, request, first)
            if request.out_of_sample_only
            else (self.analyzer, first, False, 0, "Full range (OOS guard disabled)")
        )
        last = min(n - 1, first + max(20, int(self.settings.backtest_max_bars)))
        balance = float(request.initial_balance)
        equity_curve: list[float] = []
        peak, max_drawdown = balance, 0.0
        by_timeframe: dict[str, dict[str, float]] = {}
        by_session: dict[str, dict[str, float]] = {}
        by_concept: dict[str, dict[str, float]] = {}
        by_direction: dict[str, dict[str, float]] = {"BUY": _stats(), "SELL": _stats()}
        trades: list[dict[str, Any]] = []
        total_gain = total_loss = total_pips = 0.0

        for i in range(first, last):
            prefix = self._prefix(bars, int(primary.time[i]))
            primary_prefix = prefix.get(request.timeframe, primary.slice(i + 1))
            if len(primary_prefix) < WARMUP_BARS:
                continue
            response = eval_analyzer.analyze_market(
                prefix, primary_prefix, request.context, request.symbol, request.timeframe
            )
            if response.signal is not None:
                signal = response.signal
                result = self._simulate(
                    signal, primary, i, spread_pips=request.spread_pips, slippage_pips=request.slippage_pips
                )
                r_value = float(result["r"])
                pips_val = float(result["pips"])
                total_pips += pips_val
                pnl = balance * 0.01 * r_value  # risk 1% of equity per trade
                balance += pnl
                if r_value > 0:
                    total_gain += r_value
                else:
                    total_loss += abs(r_value)
                _update_stats(by_timeframe.setdefault(signal.timeframe, _stats()), r_value, pips_val)
                _update_stats(by_session.setdefault(signal.session, _stats()), r_value, pips_val)
                _update_stats(by_direction.setdefault(signal.direction, _stats()), r_value, pips_val)
                for item in response.breakdown:
                    if abs(item.score) >= 25:
                        _update_stats(by_concept.setdefault(item.concept, _stats()), r_value, pips_val)
                trades.append({
                    "time": signal.time, "direction": signal.direction, "entry": signal.entry,
                    "exit": result["exit"], "r": r_value, "pips": pips_val,
                    "outcome": result["reason"], "tpReached": result["tpReached"],
                    "session": signal.session, "confluence": signal.confluence,
                })
            equity_curve.append(round(balance, 4))
            peak = max(peak, balance)
            if peak > 0:
                max_drawdown = max(max_drawdown, (peak - balance) / peak * 100.0)

        wins = sum(1 for trade in trades if trade["r"] > 0)
        net_r = sum(trade["r"] for trade in trades)
        return BacktestResponse(
            days=request.days, timeframe=request.timeframe, symbol=request.symbol,
            initial_balance=request.initial_balance, final_balance=round(balance, 4),
            total_trades=len(trades), win_rate=round(wins / len(trades) * 100.0, 2) if trades else 0.0,
            profit_factor=round(total_gain / total_loss, 3) if total_loss > 0 else (99.0 if total_gain > 0 else 0.0),
            expectancy=round(net_r / len(trades), 4) if trades else 0.0,
            max_drawdown=round(max_drawdown, 3), total_pips=round(total_pips, 2),
            spread_pips=request.spread_pips, slippage_pips=request.slippage_pips,
            out_of_sample=is_oos, train_end_time=train_end_time, oos_note=oos_note,
            equity_curve=equity_curve,
            per_timeframe={k: _finalise(v) for k, v in by_timeframe.items()},
            per_session={k: _finalise(v) for k, v in by_session.items()},
            per_concept={k: _finalise(v) for k, v in by_concept.items()},
            by_direction={k: _finalise(v) for k, v in by_direction.items()},
            trades=trades[:500], bars_processed=max(0, last - first),
        )


__all__ = ["Backtester"]
