"""DirectionClassifier training and predict_proba alignment tests."""
from __future__ import annotations

import numpy as np

from app.core.ml.classifier import CLASSES, DirectionClassifier
from app.core.ml.features import FEATURE_COUNT


def _make_mock_dataset(per_class: int = 30) -> tuple[np.ndarray, np.ndarray]:
    """Deterministic 3-class mock feature array for SELL (-1), HOLD (0), BUY (1)."""
    rng = np.random.default_rng(42)
    sell_x = rng.normal(loc=-2.0, scale=0.35, size=(per_class, FEATURE_COUNT))
    hold_x = rng.normal(loc=0.0, scale=0.35, size=(per_class, FEATURE_COUNT))
    buy_x = rng.normal(loc=2.0, scale=0.35, size=(per_class, FEATURE_COUNT))

    # Interleave classes so train/test split preserves all three classes in both halves.
    X = np.empty((per_class * 3, FEATURE_COUNT), dtype="float64")
    y = np.empty(per_class * 3, dtype="int64")
    X[0::3], y[0::3] = sell_x, -1
    X[1::3], y[1::3] = hold_x, 0
    X[2::3], y[2::3] = buy_x, 1
    return X, y


def test_classifier_learns_and_predicts_sell_hold_buy() -> None:
    X, y = _make_mock_dataset(per_class=30)
    clf = DirectionClassifier()
    metrics = clf.train(X, y)

    # All -1 (SELL), 0 (HOLD), and +1 (BUY) samples must be retained during training.
    assert metrics["samples"] == len(y)
    assert metrics["classes"] == [-1, 0, 1]

    probe_sell = np.full((1, FEATURE_COUNT), -2.2, dtype="float64")
    probe_hold = np.zeros((1, FEATURE_COUNT), dtype="float64")
    probe_buy = np.full((1, FEATURE_COUNT), 2.2, dtype="float64")

    probs = clf.predict_proba(np.vstack([probe_sell, probe_hold, probe_buy]))
    assert probs.shape == (3, 3)
    assert np.allclose(probs.sum(axis=1), 1.0, atol=1e-6)

    predicted_classes = [CLASSES[int(idx)] for idx in np.argmax(probs, axis=1)]
    assert predicted_classes == [-1, 0, 1]
    assert probs[0, 0] > probs[0, 2]  # SELL probability exceeds BUY for bearish probe


def test_predict_proba_maps_partial_encoded_classes_to_classes_tuple() -> None:
    """When only -1 and +1 appear (encoded [0, 2]), column 1 (HOLD) must stay 0 before calibration."""
    rng = np.random.default_rng(7)
    n = 40
    sell_x = rng.normal(loc=-2.0, scale=0.3, size=(n, FEATURE_COUNT))
    buy_x = rng.normal(loc=2.0, scale=0.3, size=(n, FEATURE_COUNT))
    X = np.empty((2 * n, FEATURE_COUNT), dtype="float64")
    y = np.empty(2 * n, dtype="int64")
    X[0::2], y[0::2] = sell_x, -1
    X[1::2], y[1::2] = buy_x, 1

    clf = DirectionClassifier()
    clf.train(X, y)

    probs = clf.predict_proba(
        np.vstack(
            [
                np.full((1, FEATURE_COUNT), -2.5, dtype="float64"),
                np.full((1, FEATURE_COUNT), 2.5, dtype="float64"),
            ]
        )
    )
    assert CLASSES[int(np.argmax(probs[0]))] == -1
    assert CLASSES[int(np.argmax(probs[1]))] == 1


def test_predict_proba_maps_raw_negative_class_labels() -> None:
    """Stub estimator with raw classes_ = [-1, 1] maps -1 -> col 0 (SELL) and 1 -> col 2 (BUY)."""

    class _RawStub:
        classes_ = np.array([-1, 1])

        def predict_proba(self, features: np.ndarray) -> np.ndarray:
            return np.tile(np.array([[0.9, 0.1]]), (len(features), 1))

    clf = DirectionClassifier(model=_RawStub(), version="stub")
    probs = clf.predict_proba(np.zeros((2, FEATURE_COUNT), dtype="float64"))
    assert probs.shape == (2, 3)
    assert CLASSES[int(np.argmax(probs[0]))] == -1
    assert probs[0, 0] > probs[0, 2] > probs[0, 1]
    assert probs[0, 1] < 1e-5
