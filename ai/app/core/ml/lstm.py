"""Compact PyTorch LSTM with lazy import and graceful fallback."""
from __future__ import annotations

import importlib.util
from pathlib import Path
from typing import Any

import numpy as np

from .classifier import version_string
from .features import FEATURE_COUNT

CLASSES: tuple[int, int, int] = (-1, 0, 1)


def available() -> bool:
    """True only when torch can actually be imported (not just installed)."""
    try:
        if importlib.util.find_spec("torch") is None:
            return False
        import torch  # noqa: F401

        return True
    except Exception:
        return False


def _encode(labels: np.ndarray) -> np.ndarray:
    return np.searchsorted(np.asarray(CLASSES), np.asarray(labels, dtype="int64"))


class LSTMDirectionModel:
    """One-layer LSTM over sliding windows of causal features."""

    def __init__(
        self,
        window: int = 16,
        hidden: int = 16,
        version: str = "cold-start",
        metrics: dict[str, Any] | None = None,
    ) -> None:
        self.window = max(2, int(window))
        self.hidden = max(4, int(hidden))
        self.version = version
        self.metrics = dict(metrics or {})
        self.mean = np.zeros(FEATURE_COUNT, dtype="float64")
        self.std = np.ones(FEATURE_COUNT, dtype="float64")
        self._model: Any = None
        self._torch: Any = None

    @property
    def ready(self) -> bool:
        return self._model is not None and available()

    def _build_model(self, torch: Any) -> Any:
        nn = torch.nn

        class _Net(nn.Module):
            def __init__(self, input_size: int, hidden: int) -> None:
                super().__init__()
                self.lstm = nn.LSTM(input_size, hidden, batch_first=True)
                self.head = nn.Sequential(nn.Linear(hidden, hidden), nn.ReLU(), nn.Linear(hidden, 3))

            def forward(self, x: Any) -> Any:  # type: ignore[no-untyped-def]
                output, _ = self.lstm(x)
                return self.head(output[:, -1, :])

        return _Net(FEATURE_COUNT, self.hidden)

    def _sequences(self, X: np.ndarray) -> np.ndarray:
        features = np.nan_to_num(np.asarray(X, dtype="float64"), nan=0.0, posinf=0.0, neginf=0.0)
        if features.shape[1] > FEATURE_COUNT:
            features = features[:, :FEATURE_COUNT]
        if features.shape[1] < FEATURE_COUNT:
            features = np.pad(features, ((0, 0), (0, FEATURE_COUNT - features.shape[1])))
        n = len(features)
        if n < self.window:
            padding = np.tile(features[:1], (self.window - n, 1)) if n else np.zeros((self.window, FEATURE_COUNT))
            return (padding - self.mean)[None, :, :] / self.std
        windows = np.lib.stride_tricks.sliding_window_view(features, self.window, axis=0)
        # windows: (samples, features, window) -> (samples, window, features)
        windows = np.swapaxes(windows, 1, 2)
        return (np.asarray(windows, dtype="float64") - self.mean) / self.std

    def train(self, X: Any, y: Any, epochs: int = 4, max_samples: int = 6000) -> dict[str, Any]:
        """Train on sliding windows; returns metrics or raises when unavailable."""
        if not available():
            raise RuntimeError("torch unavailable")
        import torch

        torch.manual_seed(42)
        try:
            torch.set_num_threads(1)
        except Exception:  # pragma: no cover - defensive
            pass
        features = np.nan_to_num(np.asarray(X, dtype="float64"), nan=0.0, posinf=0.0, neginf=0.0)
        labels = _encode(np.asarray(y, dtype="int64").ravel())
        if len(labels) <= self.window or len(features) != len(labels):
            raise ValueError("insufficient sequential samples for LSTM")
        keep = np.arange(self.window - 1, len(labels))
        keep = keep[labels[keep] >= 0][-max_samples:]
        labels = labels[keep]
        if len(np.unique(labels)) < 2 or len(labels) < 40:
            raise ValueError("LSTM needs at least two classes and 40 samples")
        self.mean = features.mean(axis=0)
        self.std = np.where(features.std(axis=0) > 1e-8, features.std(axis=0), 1.0)
        sequences = self._sequences(features)[keep]
        model = self._build_model(torch)
        optimizer = torch.optim.Adam(model.parameters(), lr=0.004)
        loss_fn = torch.nn.CrossEntropyLoss()
        x_tensor = torch.from_numpy(np.ascontiguousarray(sequences)).float()
        y_tensor = torch.from_numpy(labels.astype("int64")).long()
        model.train()
        rng = np.random.default_rng(42)
        last_loss = 0.0
        for _ in range(max(1, min(8, int(epochs)))):
            order = rng.permutation(len(y_tensor))
            for start in range(0, len(order), 64):
                batch = torch.from_numpy(order[start : start + 64].astype("int64")).long()
                optimizer.zero_grad()
                loss = loss_fn(model(x_tensor[batch]), y_tensor[batch])
                loss.backward()
                optimizer.step()
                last_loss = float(loss.item())
        self._model, self._torch = model, torch
        self.version = version_string() + "-lstm"
        self.metrics = {
            "backend": "lstm",
            "samples": int(len(labels)),
            "epochs": int(epochs),
            "finalLoss": round(last_loss, 6),
            "window": self.window,
        }
        return dict(self.metrics)

    def predict_proba(self, X: Any) -> np.ndarray | None:
        """[sell, noTrade, buy] for each row; None when unavailable."""
        if not self.ready:
            return None
        sequences = self._sequences(np.asarray(X, dtype="float64"))
        if sequences.shape[0] == 0:
            return None
        torch = self._torch
        self._model.eval()
        with torch.no_grad():
            output = self._model(torch.from_numpy(np.ascontiguousarray(sequences)).float())
            proba = torch.nn.functional.softmax(output, dim=1).numpy().astype("float64")
        padded = np.zeros((len(proba), 3), dtype="float64")
        padded[:, : proba.shape[1]] = proba[:, :3]
        return padded

    def save(self, directory: Path) -> Path | None:
        if not self.ready:
            return None
        torch = self._torch
        directory = Path(directory)
        directory.mkdir(parents=True, exist_ok=True)
        path = directory / f"lstm-{self.version}.pt"
        torch.save(
            {
                "state_dict": self._model.state_dict(),
                "mean": self.mean,
                "std": self.std,
                "window": self.window,
                "hidden": self.hidden,
                "version": self.version,
                "metrics": self.metrics,
            },
            path,
        )
        return path

    @classmethod
    def load(cls, path: Path) -> "LSTMDirectionModel":
        if not available():
            return LSTMDirectionModel()
        import torch

        payload = torch.load(Path(path), map_location="cpu", weights_only=True)
        instance = cls(
            window=int(payload["window"]),
            hidden=int(payload["hidden"]),
            version=str(payload.get("version", "unknown")),
            metrics=payload.get("metrics", {}),
        )
        instance.mean = np.asarray(payload["mean"], dtype="float64")
        instance.std = np.asarray(payload["std"], dtype="float64")
        instance._model = instance._build_model(torch)
        instance._model.load_state_dict(payload["state_dict"])
        instance._model.eval()
        instance._torch = torch
        return instance


def load_latest(directory: Path) -> LSTMDirectionModel:
    directory = Path(directory)
    pointer = directory / "latest.json"
    if available() and pointer.exists():
        try:
            import json

            data = json.loads(pointer.read_text(encoding="utf-8"))
            path = directory / str(data["lstm"]) if data.get("lstm") else None
            if path and path.exists():
                return LSTMDirectionModel.load(path)
        except Exception:
            pass
    return LSTMDirectionModel()


__all__ = ["CLASSES", "LSTMDirectionModel", "available", "load_latest"]
