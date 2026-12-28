"""Indicator tests on analytic synthetic series."""
from __future__ import annotations

import numpy as np

from app.core.indicators import momentum, trend, utils, volatility, volume


def test_ema_and_sma_alignment_and_constants():
    constant = np.full(60, 2650.0)
    ema = trend.ema_stack(constant)
    assert all(len(v) == len(constant) for v in ema.values())
    assert np.allclose(ema["ema9"][-1], 2650.0)
    ramp = np.arange(100, dtype=float)
    assert len(utils.sma(ramp, 10)) == 100
    assert np.isnan(utils.sma(ramp, 10)[0])
    assert utils.sma(ramp, 10)[-1] == 94.5
    assert trend.ema_stack(np.array([]))["ema9"].size == 0


def test_rsi_bounds_on_monotonic_and_constant_series():
    up = np.arange(1, 61, dtype=float)
    down = up[::-1]
    assert momentum.rsi(up)[-1] == 100.0
    assert momentum.rsi(down)[-1] == 0.0
    assert momentum.rsi(np.full(40, 100.0))[-1] == 50.0
    assert momentum.rsi(np.array([1.0, 2.0])).size == 2


def test_crossover_and_crossunder():
    a = np.array([0.0, 1.0, 1.0, 0.0])
    b = np.array([0.5, 0.5, 0.5, 0.5])
    assert utils.crossover(a, b).tolist() == [False, True, False, False]
    assert utils.crossunder(a, b).tolist() == [False, False, False, True]


def test_ridge_and_slope():
    values = np.array([1, 2, 3, 9, 3, 2, 1], dtype=float)
    highs = utils.ridge_detection(values, window=1, mode="high")
    lows = utils.ridge_detection(values, window=1, mode="low")
    assert 3 in highs.tolist()
    assert 0 not in lows.tolist()
    slope = utils.linear_regression_slope(np.arange(10, dtype=float), 5)
    assert len(slope) == 10 and np.isclose(slope[-1], 1.0)
    assert utils.ridge_detection(np.array([1.0, 1.0, 1.0]), 2).size == 0


def test_atr_bollinger_and_vwap_handle_short_and_constant_data():
    high = np.full(40, 2651.0)
    low = np.full(40, 2649.0)
    close = np.full(40, 2650.0)
    atr_line = volatility.atr(high, low, close, 14)
    assert len(atr_line) == 40 and atr_line[-1] > 0
    bb = volatility.bollinger(close)
    assert np.isclose(bb["percentB"][-1], 0.5)
    assert len(bb["squeeze"]) == 40
    vwap = trend.vwap(high, low, close, np.full(40, 100.0))
    assert len(vwap) == 40 and np.isclose(vwap[-1], 2650.0)
    assert volatility.historical_volatility(close).shape == close.shape
    assert trend.adx(high, low, close)["adx"].shape == close.shape
    assert trend.supertrend(high, low, close)["direction"].shape == close.shape
    assert volatility.atr(high[:2], low[:2], close[:2]).shape == (2,)


def test_volume_profile_poc_and_obv():
    high = np.array([10.0, 12.0, 14.0])
    low = np.array([9.0, 11.0, 13.0])
    vol = np.array([100.0, 10.0, 10.0])
    profile = volume.volume_profile(high, low, volume=vol, bins=10)
    assert 9.0 <= profile["val"] <= profile["poc"] <= profile["vah"] <= 14.0
    assert 9.5 <= profile["poc"] <= 10.5
    assert volume.obv(np.array([1.0, 2.0, 1.0]), np.array([10.0, 20.0, 30.0])).tolist() == [0.0, 20.0, -10.0]
    flat = volume.volume_profile(np.full(3, 10.0), np.full(3, 10.0), volume=np.ones(3))
    assert flat["poc"] == 10.0


def test_ichimoku_is_causal():
    high = np.linspace(100, 140, 60)
    low = high - 2.0
    close = high - 1.0
    first = trend.ichimoku(high, low, close)
    high_modified = high.copy()
    high_modified[-1] = 999.0
    second = trend.ichimoku(high_modified, low, close)
    assert np.allclose(first["senkou_a"], second["senkou_a"], equal_nan=True)
    assert np.allclose(first["senkou_b"], second["senkou_b"], equal_nan=True)


def test_wilder_smooth_atr_and_adx_analytic_bounds():
    n = 120
    close = np.full(n, 2600.0)
    high = close + 1.0
    low = close - 1.0
    atr_line = volatility.atr(high, low, close, 14)
    assert np.isclose(atr_line[-1], 2.0, atol=1e-6), f"ATR(14) inflated: {atr_line[-1]}"

    # Monotonic uptrend with uniform TR should yield ADX bounded strictly in [0, 100]
    trend_close = 2600.0 + np.arange(n) * 0.5
    adx_out = trend.adx(trend_close + 1.5, trend_close - 0.5, trend_close, 14)
    finite_adx = adx_out["adx"][np.isfinite(adx_out["adx"])]
    assert finite_adx.size > 0
    assert np.all((finite_adx >= 0.0) & (finite_adx <= 100.0)), f"ADX out of bounds: {finite_adx.max()}"
