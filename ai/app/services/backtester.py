"""Deterministic, bounded walk-forward backtester."""
from __future__ import annotations

import logging
from typing import Any

import numpy as np

from app.config import Settings, get_settings
from app.core.market import BarData
from app.models.schemas import BacktestRequest, BacktestResponse, Signal

from .analyzer import Analyzer
from .trainer import Trainer, synthetic_candles

logger = logging.getLogger(__name__)

WARMUP_BARS = 60
MAX_HOLD_BARS = 40
PIP_SIZE = 0.01  # XAUUSD quote increment

SIGNAL_LEVELS = ["STRONG", "MEDIUM", "EARLY"]


def _stats() -> dict[str, float]:
    return {"trades": 0.0, "wins": 0.0, "netR": 0.0, "winRate": 0.0, "profitFactor": 0.0}


def _update_stats(stats: dict[str, float], r_multiple: float) -> None:
    stats["trades"] += 1
    stats["netR"] += r_multiple
    if r_multiple > 0:
        stats["wins"] += 1
        stats["winRate"] = stats["wins"] / stats["trades"] * 100.0
        gain_key = "grossProfit"
    else:
        gain_key = "grossLoss"
    stats[gain_key] = stats.get(gain_key, 0.0) + abs(r_multiple)


def _finalise(stats: dict[str, float]) -> dict[str, float]:
    profit = stats.get("grossProfit", 0.0)
    loss = stats.get("grossLoss", 0.0)
    stats["profitFactor"] = round(profit / loss, 3) if loss > 0 else (99.0 if profit > 0 else 0.0)
    stats["netR"] = round(stats["netR"], 3)
    stats["winRate"] = round(stats["winRate"], 2)
    return stats


class Backtester:
    """Replays closed candles through the live analyzer, SL-first conservatism."""

    def __init__(
        self,
        analyzer: Analyzer | None = None,
        settings: Settings | None = None,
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
            primary = BarData.from_candles(database, request.symbol, request.timeframe)
            return {request.timeframe: primary}
        local = self.trainer._load_local(request.timeframe)
        if local and len(local) >= WARMUP_BARS + 20:
            primary = BarData.from_candles(local, request.symbol, request.timeframe)
            return {request.timeframe: primary}
        candles = synthetic_candles(count=max(260, WARMUP_BARS + 120), timeframe=request.timeframe)
        return {request.timeframe: BarData.from_candles(candles, request.symbol, request.timeframe)}

    @staticmethod
    def _prefix(bars: dict[str, BarData], cutoff_time: int) -> dict[str, BarData]:
        return {
            timeframe: series.slice(int(np.searchsorted(series.time, cutoff_time, side="right")))
            for timeframe, series in bars.items()
        }

    @staticmethod
    def _simulate(signal: Signal, bars: BarData, index: int) -> dict[str, Any]:
        """Conservative SL-first resolution when SL and TP share a candle."""
        risk = abs(signal.entry - signal.sl)
        if risk <= 1e-9:
            return {"r": 0.0, "pips": 0.0, "exit": signal.entry, "reason": "invalid risk"}
        direction = 1 if signal.direction == "BUY" else -1
        outcome = "time_exit"
        exit_price = float(bars.close[min(index + 1, len(bars) - 1)])
        reached = 0
        for j in range(index + 1, min(len(bars), index + 1 + MAX_HOLD_BARS)):
            high, low = float(bars.high[j]), float(bars.low[j])
            if direction > 0:
                if low <= signal.sl and high >= signal.tp1:
                    exit_price, outcome = float(signal.sl), "sl"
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
        r_multiple = (exit_price - signal.entry) * direction / risk
        pips = (exit_price - signal.entry) * direction / PIP_SIZE
        return {"r": round(r_multiple, 4), "pips": round(pips, 2), "exit": exit_price, "reason": outcome, "tpReached": reached}

    async def run(self, request: BacktestRequest) -> BacktestResponse:
        bars = await self._load_candles(request)
        primary = bars.get(request.timeframe)
        if primary is None or len(primary) == 0:
            primary = next(iter(bars.values()))
        n = len(primary)
        if n < WARMUP_BARS + 5:
            return BacktestResponse(
                days=request.days,
                timeframe=request.timeframe,
                symbol=request.symbol,
                initial_balance=request.initial_balance,
                final_balance=request.initial_balance,
                equity_curve=[request.initial_balance],
                bars_processed=n,
            )
        cutoff = int(primary.time[-1]) - max(1, request.days) * 86400
        first = max(WARMUP_BARS, int(np.searchsorted(primary.time, cutoff, side="left")))
        last = min(n, first + max(20, int(self.settings.backtest_max_bars)))
        balance = float(request.initial_balance)
        equity_curve: list[float] = []
        peak = balance
        max_drawdown = 0.0
        by_timeframe: dict[str, dict[str, float]] = {}
        by_session: dict[str, dict[str, float]] = {}
        by_concept: dict[str, dict[str, float]] = {}
        by_level: dict[str, dict[str, float]] = {lvl: _stats() for lvl in SIGNAL_LEVELS}
        trades: list[dict[str, Any]] = []
        total_gain = total_loss = 0.0

        for i in range(first, last):
            prefix = self._prefix(bars, int(primary.time[i]))
            primary_prefix = prefix.get(request.timeframe, primary.slice(i + 1))
            if len(primary_prefix) < WARMUP_BARS:
                continue
            response = self.analyzer.analyze_market(
                prefix,
                primary_prefix,
                request.context,
                request.symbol,
                request.timeframe,
            )
            if response.signal is not None:
                signal = response.signal
                level = signal.signalLevel if signal.signalLevel else "STRONG"
                result = self._simulate(signal, primary, i)
                r_value = float(result["r"])
                size_fraction = 0.01  # risk 1% of equity per trade
                pnl = balance * size_fraction * r_value
                balance += pnl
                if r_value > 0:
                    total_gain += r_value
                else:
                    total_loss += abs(r_value)
                level_stats = by_level.setdefault(level, _stats())
                _update_stats(level_stats, r_value)
                trade_stats = by_timeframe.setdefault(signal.timeframe, _stats())
                _update_stats(trade_stats, r_value)
                session_stats = by_session.setdefault(signal.session, _stats())
                _update_stats(session_stats, r_value)
                for item in response.breakdown:
                    if abs(item.score) >= 25:
                        concept_stats = by_concept.setdefault(item.concept, _stats())
                        _update_stats(concept_stats, r_value)
                trades.append(
                    {
                        "time": signal.time,
                        "direction": signal.direction,
                        "entry": signal.entry,
                        "exit": result["exit"],
                        "r": r_value,
                        "pips": result["pips"],
                        "outcome": result["reason"],
                        "tpReached": result["tpReached"],
                        "session": signal.session,
                        "confluence": signal.confluence,
                        "signalLevel": level,
                    }
                )
            equity_curve.append(round(balance, 4))
            peak = max(peak, balance)
            if peak > 0:
                max_drawdown = max(max_drawdown, (peak - balance) / peak * 100.0)

        wins = sum(1 for trade in trades if trade["r"] > 0)
        win_rate = wins / len(trades) * 100.0 if trades else 0.0
        profit_factor = total_gain / total_loss if total_loss > 0 else (99.0 if total_gain > 0 else 0.0)
        net_r = sum(trade["r"] for trade in trades)
        # Per-level statistics
        per_level: dict[str, dict[str, float]] = {}
        for lvl in SIGNAL_LEVELS:
            level_trades = [t for t in trades if t.get("signalLevel") == lvl]
            level_wins = sum(1 for t in level_trades if t["r"] > 0)
            level_win_rate = level_wins / len(level_trades) * 100.0 if level_trades else 0.0
            level_pnl = sum(t["r"] for t in level_trades)
            per_level[lvl] = {
                "totalTrades": len(level_trades),
                "winRate": round(level_win_rate, 2),
                "profitFactor": round(level_pnl / sum(1 for t in level_trades if t["r"] < 0) + 1e-9, 3) if any(t["r"] < 0 for t in level_trades) else (99.0 if level_pnl > 0 else 0.0),
                "totalPips": round(sum(t["pips"] for t in level_trades), 2),
            }
        return BacktestResponse(
            days=request.days,
            timeframe=request.timeframe,
            symbol=request.symbol,
            initial_balance=request.initial_balance,
            final_balance=round(balance, 4),
            total_trades=len(trades),
            win_rate=round(win_rate, 2),
            profit_factor=round(profit_factor, 3),
            expectancy=round(net_r / len(trades), 4) if trades else 0.0,
            max_drawdown=round(max_drawdown, 3),
            equity_curve=equity_curve,
            per_timeframe={k: _finalise(v) for k, v in by_timeframe.items()},
            per_session={k: _finalise(v) for k, v in by_session.items()},
            per_concept={k: _finalise(v) for k, v in by_concept.items()},
            per_level=per_level,
            trades=trades[:500],
            bars_processed=last - first,
        )


__all__ = ["Backtester", "synthetic_candles"]
