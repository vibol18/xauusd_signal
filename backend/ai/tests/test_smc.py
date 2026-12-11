"""FVG and order-block detection tests."""
from __future__ import annotations

import numpy as np

from app.core.concepts.smc import detect_fvg, detect_order_blocks, session_name


def test_bullish_and_bearish_fvg_detection():
    high = np.array([10.0, 10.2, 11.0, 11.2, 11.4])
    low = np.array([9.0, 9.2, 10.5, 10.7, 10.9])
    gaps = detect_fvg(high, low)
    assert gaps, "expected a bullish fair value gap"
    bull = gaps[0]
    assert bull["direction"] == 1
    assert np.isclose(bull["bottom"], 10.0)
    assert np.isclose(bull["top"], 10.5)
    assert not bull["mitigated"]

    high2 = np.array([10.0, 10.1, 10.2, 9.0, 9.1])
    low2 = np.array([9.0, 9.1, 9.2, 8.4, 8.5])
    bear_gaps = detect_fvg(high2, low2)
    assert any(g["direction"] == -1 for g in bear_gaps)


def test_fvg_mitigation_marks_gap_filled():
    high = np.array([10.0, 10.2, 11.0, 11.2, 11.4])
    low = np.array([9.0, 9.2, 10.5, 10.0, 10.1])  # price returns into the gap
    gaps = detect_fvg(high, low)
    assert gaps[0]["mitigated"]
    assert detect_fvg(high[:2], low[:2]) == []


def test_order_block_before_impulse():
    opens = np.array([100.0, 100.2, 100.0, 100.0, 100.0])
    closes = np.array([100.0, 99.8, 102.0, 100.3, 100.2])
    highs = np.maximum(opens, closes) + 0.2
    lows = np.minimum(opens, closes) - 0.2
    atr = np.full(5, 0.5)
    blocks = detect_order_blocks(opens, highs, lows, closes, atr)
    assert blocks
    assert blocks[0]["direction"] == 1
    assert blocks[0]["bottom"] <= 100.2 <= blocks[0]["top"]


def test_kill_zone_boundaries():
    assert session_name(1730448000) in {"LONDON", "NEW_YORK", "OVERLAP", "ASIA"}
    # 2024-11-01 08:00 UTC -> London kill zone
    from datetime import datetime, timezone

    ts = int(datetime(2024, 11, 1, 8, 0, tzinfo=timezone.utc).timestamp())
    assert session_name(ts) == "LONDON"
