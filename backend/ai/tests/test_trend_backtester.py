"""Unit tests for the non-repainting Trail stop trend-label backtester."""
from __future__ import annotations

from app.services.trend_backtester import _simulate_single_trade, compute_trail_flips, simulate_trend_candles


def _wave_candles(n: int = 80, start: int = 1782864000, step: int = 900) -> list[dict]:
    candles = []
    for i in range(n):
        if i < 25:
            close = 3500.0 + i * 2.5
        elif i < 55:
            close = 3560.0 - (i - 25) * 2.8
        else:
            close = 3476.0 + (i - 55) * 3.0
        candles.append({
            "time": start + i * step,
            "open": close - 0.5,
            "high": close + 2.5,
            "low": close - 2.5,
            "close": close,
            "volume": 50.0,
            "closed": True,
        })
    return candles


def test_trend_backtest_detects_both_buy_and_sell_and_applies_spread():
    candles = _wave_candles()
    flips = compute_trail_flips(candles)
    dirs = {f["direction"] for f in flips}
    assert dirs == {"BUY", "SELL"}, f"expected both BUY and SELL flips, got {flips}"

    zero_spread = simulate_trend_candles(candles, "M15", spread_pips=0.0, slippage_pips=0.0)
    with_spread = simulate_trend_candles(candles, "M15", spread_pips=25.0, slippage_pips=5.0)
    assert zero_spread["trades"] == with_spread["trades"] >= 1
    assert with_spread["profitPips"] < zero_spread["profitPips"]
    assert "BUY" in with_spread["byDirection"]
    assert "SELL" in with_spread["byDirection"]


def test_unclosed_candle_is_never_emitted_as_flip():
    candles = _wave_candles()
    closed_flips = compute_trail_flips(candles)
    with_forming = candles + [{
        "time": candles[-1]["time"] + 900,
        "open": candles[-1]["close"],
        "high": candles[-1]["close"] + 1.0,
        "low": 3000.0,
        "close": 3005.0,
        "volume": 10.0,
        "closed": False,
    }]
    assert compute_trail_flips(with_forming) == closed_flips


def test_single_candle_touching_both_tp_and_sl_counts_sl_first():
    flip = {
        "index": 0,
        "time": 1782864000,
        "direction": "BUY",
        "entry": 3500.0,
        "sl": 3490.0,
        "tp1": 3510.0,
        "tp2": 3520.0,
        "tp3": 3530.0,
        "rr": 1.0,
    }
    candles = [
        {"time": 1782864000, "high": 3501.0, "low": 3499.0, "close": 3500.0, "closed": True},
        {"time": 1782864900, "high": 3535.0, "low": 3488.0, "close": 3525.0, "closed": True},
    ]
    status, pips, closed_at, reason = _simulate_single_trade(flip, None, candles)
    assert status == "SL"
    assert pips < 0
    assert closed_at == 1782864900
    assert "SL" in reason
