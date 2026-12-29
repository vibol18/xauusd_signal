"""Tests for out-of-sample isolation, spread/slippage deduction, and BUY/SELL stats."""
from __future__ import annotations

import asyncio
import numpy as np

from app.config import Settings
from app.core.ml.classifier import DirectionClassifier
from app.models.schemas import BacktestRequest
from app.services.analyzer import Analyzer
from app.services.backtester import Backtester
from tests.conftest import make_candles


def test_backtester_applies_spread_slippage_and_reports_buy_sell(settings: Settings):
    candles = make_candles(180, "trend_up")
    bars_dict = {"M15": candles}
    bt = Backtester(analyzer=Analyzer(settings=settings, classifier=DirectionClassifier()), settings=settings)

    zero_cost = asyncio.run(
        bt.run(BacktestRequest(days=30, timeframe="M15", candles=bars_dict, spread_pips=0.0, slippage_pips=0.0))
    )
    with_cost = asyncio.run(
        bt.run(BacktestRequest(days=30, timeframe="M15", candles=bars_dict, spread_pips=40.0, slippage_pips=10.0))
    )

    assert zero_cost.out_of_sample is True
    assert "BUY" in zero_cost.by_direction and "SELL" in zero_cost.by_direction
    assert "maxDrawdownPips" in zero_cost.by_direction["BUY"]
    assert "profitFactor" in zero_cost.by_direction["BUY"]
    assert "winRate" in zero_cost.by_direction["BUY"]
    if zero_cost.total_trades > 0:
        assert with_cost.total_pips <= zero_cost.total_pips


def test_backtester_excludes_training_bars_when_train_end_time_set(settings: Settings):
    candles = make_candles(200, "trend_up")
    # Simulate a classifier trained up through bar 150
    clf = DirectionClassifier()
    clf.model = object()  # non-None sentinel
    clf.metrics = {"trainEndTime": candles[150].time, "accuracy": 0.55}
    bt = Backtester(analyzer=Analyzer(settings=settings, classifier=clf), settings=settings)
    # _prepare_oos_analyzer should start strictly after candles[150].time
    from app.core.market import BarData

    bar_data = BarData.from_candles(candles, "XAUUSD", "M15")
    _, oos_first, is_oos, train_end, note = bt._prepare_oos_analyzer(
        {"M15": bar_data}, bar_data, BacktestRequest(days=30, timeframe="M15"), 60
    )
    assert is_oos is True
    assert train_end == candles[150].time
    assert bar_data.time[oos_first] > candles[150].time
    assert "Out-of-sample" in note
