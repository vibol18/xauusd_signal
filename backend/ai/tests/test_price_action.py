"""Candlestick pattern recognition tests."""
from __future__ import annotations

from app.models.schemas import Candle
from app.core.concepts.price_action import detect_candlestick, engulfing, pin_bar, doji

from conftest import make_ctx


def _candle(open_: float, close: float, high: float, low: float, i: int) -> Candle:
    return Candle(
        time=1730000000 + i * 900, open=open_, high=high, low=low, close=close,
        volume=1000, closed=True,
    )


def test_bullish_engulfing_detection():
    candles = [
        _candle(2650.0, 2648.0, 2651.0, 2647.0, 0),  # bearish
        _candle(2647.5, 2653.0, 2654.0, 2647.0, 1),  # engulfing bullish
    ]
    ctx = make_ctx(candles)
    assert engulfing(ctx, 1) == "bullish"
    pattern = detect_candlestick(ctx)
    assert pattern["name"] == "bullish_engulfing"
    assert pattern["direction"] == 1


def test_bearish_engulfing_detection():
    candles = [
        _candle(2648.0, 2650.0, 2651.0, 2647.0, 0),  # bullish
        _candle(2650.5, 2645.0, 2651.0, 2644.5, 1),  # engulfing bearish
    ]
    ctx = make_ctx(candles)
    assert engulfing(ctx, 1) == "bearish"
    assert detect_candlestick(ctx)["direction"] == -1


def test_pin_bar_and_doji():
    hammer = [_candle(100.0, 100.2, 100.4, 98.0, 0)]
    assert pin_bar(make_ctx(hammer), 0) == "hammer"
    shooting = [_candle(100.0, 99.8, 102.0, 99.6, 0)]
    assert pin_bar(make_ctx(shooting), 0) == "shooting_star"
    doji_candle = [_candle(100.0, 100.02, 100.2, 99.9, 0)]
    assert doji(make_ctx(doji_candle), 0)
