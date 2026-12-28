"""Direction classifier: LightGBM with sklearn fallbacks and calibrated probs."""
from __future__ import annotations

import json
import pickle
from datetime import datetime, timezone
from pathlib import Path
from typing import Any

import numpy as np

from .features import FEATURE_NAMES

# Class order: SELL, HOLD(noTrade), BUY.
CLASSES: tuple[int, int, int] = (-1, 0, 1)


def version_string() -> str:
    """UTC-derived, sortable model version, e.g. v2026.11.29-142305."""
    return "v" + datetime.now(timezone.utc).strftime("%Y.%m.%d-%H%M%S")


def softmax_calibrate(probabilities: np.ndarray, temperature: float = 0.85) -> np.ndarray:
    """Simple temperature softmax calibration; rows always sum to one."""
    proba = np.asarray(probabilities, dtype="float64")
    if proba.ndim == 1:
        proba = proba.reshape(1, -1)
    if proba.size == 0:
        return np.empty((0, len(CLASSES)), dtype="float64")
    logits = np.log(np.clip(proba, 1e-6, 1.0)) / max(0.1, float(temperature))
    logits -= logits.max(axis=1, keepdims=True)
    exponent = np.exp(logits)
    return exponent / np.clip(exponent.sum(axis=1, keepdims=True), 1e-12, None)


def _clean_matrix(X: Any, n_features: int) -> np.ndarray:
    matrix = np.asarray(X, dtype="float64")
    if matrix.ndim == 1:
        matrix = matrix.reshape(1, -1)
    matrix = matrix[:, :n_features]
    if matrix.shape[1] < n_features:
        matrix = np.pad(matrix, ((0, 0), (0, n_features - matrix.shape[1])), constant_values=0.0)
    return np.nan_to_num(matrix, nan=0.0, posinf=0.0, neginf=0.0)


class DirectionClassifier:
    """Wraps a multiclass estimator with deterministic train/predict/serialise."""

    def __init__(
        self, model: Any = None, version: str = "cold-start",
        feature_names: tuple[str, ...] = FEATURE_NAMES, metrics: dict[str, Any] | None = None,
    ) -> None:
        self.model = model
        self.version = version
        self.feature_names = tuple(feature_names)
        self.metrics = dict(metrics or {})

    @property
    def ready(self) -> bool:
        return self.model is not None

    def train(self, X: Any, y: Any, min_samples: int = 30) -> dict[str, Any]:
        features = _clean_matrix(X, len(self.feature_names))
        labels = np.asarray(y, dtype="int64").ravel()
        valid = np.isin(labels, CLASSES)
        features, labels = features[valid], labels[valid]
        if len(labels) < max(10, int(min_samples)) or len(np.unique(labels)) < 2:
            raise ValueError("insufficient labelled samples for classifier training")
        y_encoded = np.searchsorted(np.asarray(CLASSES), labels)
        split = max(5, len(y_encoded) // 5)
        if split >= len(y_encoded) // 2:
            split = max(1, len(y_encoded) // 4)
        X_train, X_test = features[:-split], features[-split:]
        y_train, y_test = y_encoded[:-split], y_encoded[-split:]
        if len(np.unique(y_train)) < 2:
            X_train, X_test, y_train, y_test = features, features, y_encoded, y_encoded
        backend = self._fit(X_train, y_train)
        predictions = np.argmax(self.predict_proba(X_test), axis=1)
        accuracy = float(np.mean(predictions == y_test))
        label_names = {-1: "SELL", 0: "HOLD", 1: "BUY"}
        class_dist = {
            label_names[cls]: int(np.sum(labels == cls))
            for cls in CLASSES
        }
        per_class: dict[str, dict[str, float]] = {}
        for idx, cls in enumerate(CLASSES):
            tp = int(np.sum((predictions == idx) & (y_test == idx)))
            fp = int(np.sum((predictions == idx) & (y_test != idx)))
            fn = int(np.sum((predictions != idx) & (y_test == idx)))
            prec = tp / (tp + fp) if (tp + fp) > 0 else 0.0
            rec = tp / (tp + fn) if (tp + fn) > 0 else 0.0
            per_class[label_names[cls]] = {
                "precision": round(prec, 4),
                "recall": round(rec, 4),
                "support": int(np.sum(y_test == idx)),
            }
        self.metrics = {
            "backend": backend, "accuracy": round(accuracy, 4),
            "samples": int(len(labels)), "trainSamples": int(len(y_train)),
            "testSamples": int(len(y_test)), "classes": list(CLASSES),
            "classDistribution": class_dist,
            "perClass": per_class,
        }
        self.version = version_string()
        return dict(self.metrics)

    def _fit(self, X: np.ndarray, y: np.ndarray) -> str:
        """LightGBM first, then sklearn HistGB / RandomForest."""
        errors: list[str] = []
        try:
            from lightgbm import LGBMClassifier

            model = LGBMClassifier(
                n_estimators=80, num_leaves=15, learning_rate=0.05, min_child_samples=8,
                reg_lambda=1.0, objective="multiclass", num_class=len(CLASSES),
                random_state=42, n_jobs=1, verbosity=-1, deterministic=True,
            )
            model.fit(X, y)
            self.model = model
            return "lightgbm"
        except Exception as exc:
            errors.append(f"lightgbm: {type(exc).__name__}")
        try:
            from sklearn.ensemble import HistGradientBoostingClassifier

            model = HistGradientBoostingClassifier(
                max_iter=80, max_leaf_nodes=15, learning_rate=0.05, random_state=42
            )
            model.fit(X, y)
            self.model = model
            return "hist_gradient_boosting"
        except Exception as exc:
            errors.append(f"hist_gb: {type(exc).__name__}")
        try:
            # Classical linear direction model: the dependency-free fallback
            # when neither LightGBM nor tree boosting is importable/usable.
            from sklearn.linear_model import LogisticRegression
            from sklearn.pipeline import make_pipeline
            from sklearn.preprocessing import StandardScaler

            model = make_pipeline(
                StandardScaler(),
                LogisticRegression(max_iter=300, random_state=42, n_jobs=1),
            )
            model.fit(X, y)
            self.model = model
            return "logistic_regression"
        except Exception as exc:
            errors.append(f"logistic: {type(exc).__name__}")
        from sklearn.ensemble import RandomForestClassifier

        model = RandomForestClassifier(
            n_estimators=80, max_depth=8, random_state=42, n_jobs=1, min_samples_leaf=2
        )
        model.fit(X, y)
        self.model = model
        return "random_forest (" + ", ".join(errors) + ")"

    def predict_proba(self, X: Any) -> np.ndarray:
        """Return [sell, noTrade, buy] probabilities (sum 1)."""
        features = _clean_matrix(X, len(self.feature_names))
        if not self.ready or features.shape[0] == 0:
            return np.tile(np.asarray([0.0, 1.0, 0.0]), (features.shape[0], 1))
        raw = np.asarray(self.model.predict_proba(features), dtype="float64")
        observed = getattr(self.model, "classes_", None)
        if raw.shape[1] < len(CLASSES) or (
            observed is not None and not np.array_equal(np.asarray(observed), np.arange(len(CLASSES)))
        ):
            padded = np.zeros((raw.shape[0], len(CLASSES)), dtype="float64")
            obs = np.arange(raw.shape[1]) if observed is None else np.asarray(observed, dtype="int64")
            uses_raw_classes = bool(np.any(obs < 0))
            classes_arr = np.asarray(CLASSES)
            for column, class_value in enumerate(obs):
                if column >= raw.shape[1]:
                    break
                val = int(class_value)
                if uses_raw_classes and val in CLASSES:
                    target = int(np.searchsorted(classes_arr, val))
                elif 0 <= val < len(CLASSES):
                    target = val
                else:
                    target = 1
                padded[:, target] = raw[:, column]
            raw = padded
        return softmax_calibrate(raw[:, : len(CLASSES)])

    def save(self, directory: Path) -> Path:
        directory = Path(directory)
        directory.mkdir(parents=True, exist_ok=True)
        path = directory / f"classifier-{self.version}.pkl"
        with path.open("wb") as handle:
            pickle.dump(
                {
                    "model": self.model, "version": self.version,
                    "feature_names": self.feature_names, "metrics": self.metrics,
                },
                handle, protocol=pickle.HIGHEST_PROTOCOL,
            )
        return path

    @classmethod
    def load(cls, path: Path) -> "DirectionClassifier":
        with Path(path).open("rb") as handle:
            payload = pickle.load(handle)
        return cls(
            model=payload.get("model"), version=payload.get("version", "unknown"),
            feature_names=tuple(payload.get("feature_names", FEATURE_NAMES)),
            metrics=payload.get("metrics", {}),
        )


def load_latest(directory: Path) -> DirectionClassifier:
    directory = Path(directory)
    pointer = directory / "latest.json"
    if not pointer.exists():
        return DirectionClassifier()
    try:
        data = json.loads(pointer.read_text(encoding="utf-8"))
        path = directory / str(data["classifier"])
        if path.exists():
            return DirectionClassifier.load(path)
    except Exception:
        pass
    return DirectionClassifier()


__all__ = ["CLASSES", "DirectionClassifier", "load_latest", "softmax_calibrate", "version_string"]
