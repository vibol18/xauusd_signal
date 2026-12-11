"""Deterministic, bounded walk-forward backtester."""
from __future__ import annotations

import logging
from typing import Any

import numpy as np

from app.config import Settings, get_settings
from app.core.market import BarData
from app.models.schemas import BacktestRequest, BacktestResponse, Signal

from .analyzer import Analyzer
from .trainer import Trainer

logger = logging.getLogger(__name__)

WARMUP_BARS = 60
MAX_HOLD_BARS = 40
PIP_SIZE = 0.01  # XAUUSD quote increment


def _stats() -> dict[str, float]:
    return {"trades": 0.0, "wins": 0.0, "netR": 0.0, "winRate": 0.0, "profitFactor": 0.0}


def _update_stats(stats: dict[str, float], r_multiple: float) -> None:
    stats["trades"] += 1
    stats["netR"] += r_multiple
    if r_multiple > 0:
        stats["wins"] += 1
        stats["winRate"] = stats["wins"] / stats["trades"] * 100.0
        key = "grossProfit"
    else:
        key = "grossLoss"
    stats[key] = stats.get(key, 0.0) + abs(r_multiple)


def _finalise(stats: dict[str, float]) -> dict[str, float]:
    profit, loss = stats.get("grossProfit", 0.0), stats.get("grossLoss", 0.0)
    stats["profitFactor"] = round(profit / loss, 3) if loss > 0 else (99.0 if profit > 0 else 0.0)
    stats["netR"] = round(stats["netR"], 3)
    stats["winRate"] = round(stats["winRate"], 2)
    return stats


class Backtester:
    """Replays closed candles through the live analyzer, SL-first conservatism."""

    def __init__(
        self, analyzer: Analyzer | None = None, settings: Settings | None = None,
        trainer: Trainer | None = None,
    ) -> None:
        self.settings = settings or get_settings()
        self.analyzer = analyzer or Analyzer(settings=self.settings)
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
    def _simulate(signal: Signal, bars: BarData, index: int) -> dict[str, Any]:
        risk = abs(signal.entry - signal.sl)
        if risk <= 1e-9:
            return {"r": 0.0, "pips": 0.0, "exit": signal.entry, "reason": "invalid risk", "tpReached": 0}
        direction = 1 if signal.direction == "BUY" else -1
        outcome = "time_exit"
        exit_price = float(bars.close[min(index + 1, len(bars) - 1)])
        reached = 0
        for j in range(index + 1, min(len(bars), index + 1 + MAX_HOLD_BARS)):
            high, low = float(bars.high[j]), float(bars.low[j])
            if direction > 0:
                if low <= signal.sl and high >= signal.tp1:
                    exit_price, outcome = float(signal.sl), "sl"  # SL-first conservatism
                    break
                if low <= signal.sl:
                    exit_price, outcome = float(signal.sl), "sl"
                    break
                if high >= signal.tp3:
                    exit_price, outcome, reached = float(signal.tp3), "tp3", 3
                    break
                if high >= signal.tp2:
                    reached = 2
                if high >= signal.tp1:
                    exit_price, outcome, reached = float(signal.tp1), "tp1", max(1, reached)
                    break
            else:
                if high >= signal.sl and low <= signal.tp1:
                    exit_price, outcome = float(signal.sl), "sl"
                    break
                if high >= signal.sl:
                    exit_price, outcome = float(signal.sl), "sl"
                    break
                if low <= signal.tp3:
                    exit_price, outcome, reached = float(signal.tp3), "tp3", 3
                    break
                if low <= signal.tp2:
                    reached = 2
                if low <= signal.tp1:
                    exit_price, outcome, reached = float(signal.tp1), "tp1", max(1, reached)
                    break
        # TODO(backtest): partial exits at TP1/TP2 are approximated by a single
        # conservative exit at the first reached target; true scale-outs need
        # position sizing state that the Go lifecycle service owns.
        return {
            "r": round((exit_price - signal.entry) * direction / risk, 4),
            "pips": round((exit_price - signal.entry) * direction / PIP_SIZE, 2),
            "exit": exit_price, "reason": outcome, "tpReached": reached,
        }

    async def run(self, request: BacktestRequest) -> BacktestResponse:
        bars = await self._load_candles(request)
        primary = bars.get(request.timeframe)
        if not bars:
            return BacktestResponse(
                days=request.days, timeframe=request.timeframe, symbol=request.symbol,
                initial_balance=request.initial_balance, final_balance=request.initial_balance,
                equity_curve=[request.initial_balance], bars_processed=0,
            )
        if primary is None or len(primary) == 0:
            primary = next(iter(bars.values()))
        n = len(primary)
        if n < WARMUP_BARS + 5:
            return BacktestResponse(
                days=request.days, timeframe=request.timeframe, symbol=request.symbol,
                initial_balance=request.initial_balance, final_balance=request.initial_balance,
                equity_curve=[request.initial_balance], bars_processed=n,
            )
        cutoff = int(primary.time[-1]) - max(1, request.days) * 86400
        first = max(WARMUP_BARS, int(np.searchsorted(primary.time, cutoff, side="left")))
        last = min(n, first + max(20, int(self.settings.backtest_max_bars)))
        balance = float(request.initial_balance)
        equity_curve: list[float] = []
        peak, max_drawdown = balance, 0.0
        by_timeframe: dict[str, dict[str, float]] = {}
        by_session: dict[str, dict[str, float]] = {}
        by_concept: dict[str, dict[str, float]] = {}
        trades: list[dict[str, Any]] = []
        total_gain = total_loss = 0.0

        for i in range(first, last):
            prefix = self._prefix(bars, int(primary.time[i]))
            primary_prefix = prefix.get(request.timeframe, primary.slice(i + 1))
            if len(primary_prefix) < WARMUP_BARS:
                continue
            response = self.analyzer.analyze_market(
                prefix, primary_prefix, request.context, request.symbol, request.timeframe
            )
            if response.signal is not None:
                signal = response.signal
                result = self._simulate(signal, primary, i)
                r_value = float(result["r"])
                pnl = balance * 0.01 * r_value  # risk 1% of equity per trade
                balance += pnl
                if r_value > 0:
                    total_gain += r_value
                else:
                    total_loss += abs(r_value)
                _update_stats(by_timeframe.setdefault(signal.timeframe, _stats()), r_value)
                _update_stats(by_session.setdefault(signal.session, _stats()), r_value)
                for item in response.breakdown:
                    if abs(item.score) >= 25:
                        _update_stats(by_concept.setdefault(item.concept, _stats()), r_value)
                trades.append({
                    "time": signal.time, "direction": signal.direction, "entry": signal.entry,
                    "exit": result["exit"], "r": r_value, "pips": result["pips"],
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
            max_drawdown=round(max_drawdown, 3), equity_curve=equity_curve,
            per_timeframe={k: _finalise(v) for k, v in by_timeframe.items()},
            per_session={k: _finalise(v) for k, v in by_session.items()},
            per_concept={k: _finalise(v) for k, v in by_concept.items()},
            trades=trades[:500], bars_processed=last - first,
        )


__all__ = ["Backtester"]
