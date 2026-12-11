"""Feature determinism and causality tests."""
from __future__ import annotations

import numpy as np

from app.core.ml.features import FEATURE_COUNT, FEATURE_NAMES, build_feature_matrix, labels_from_prices
from app.models.schemas import Candle

from conftest import make_candles, make_ctx


def test_feature_names_fixed_and_matrix_deterministic():
    candles = make_candles(120, "trend_up")
    first = build_feature_matrix(make_ctx(candles))
    second = build_feature_matrix(make_ctx(candles))
    assert first.shape == (120, FEATURE_COUNT)
    assert len(set(FEATURE_NAMES)) == FEATURE_COUNT
    assert np.allclose(first, second)
    assert np.isfinite(first).all()


def test_features_have_no_lookahead():
    candles = make_candles(120, "trend_up")
    before = build_feature_matrix(make_ctx(candles))
    altered = list(candles)
    last = altered[-1]
    altered[-1] = Candle(
        **{**last.model_dump(), "close": last.close + 500, "high": last.high + 500}
    )
    after = build_feature_matrix(make_ctx(altered))
    assert np.allclose(before[:-1], after[:-1])
    assert not np.allclose(before[-1], after[-1])


def test_labels_are_bounded_and_causal_by_construction():
    candles = make_candles(80, "choppy")
    high = np.array([c.high for c in candles])
    low = np.array([c.low for c in candles])
    close = np.array([c.close for c in candles])
    labels = labels_from_prices(high, low, close, lookahead=5)
    assert labels.shape == close.shape
    assert set(np.unique(labels).tolist()).issubset({-1, 0, 1})
    assert labels[-1] == 0  # no forward bars available
