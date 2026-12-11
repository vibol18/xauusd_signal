"""Scheduled/forced retraining with TimescaleDB -> local file fallbacks."""
from __future__ import annotations

import asyncio
import json
import logging
from datetime import datetime, timedelta, timezone
from pathlib import Path
from typing import Any

import numpy as np
import pandas as pd

from app.config import Settings, get_settings
from app.core.indicators import compute_indicators
from app.core.market import BarData
from app.core.ml.classifier import DirectionClassifier, load_latest as load_latest_classifier
from app.core.ml.features import build_feature_matrix, labels_from_prices
from app.core.ml.lstm import LSTMDirectionModel, available as torch_available
from app.core.ml.lstm import load_latest as load_latest_lstm
from app.models.schemas import Candle, MarketContext, TrainResponse

logger = logging.getLogger(__name__)


def synthetic_candles(count: int = 420, seed: int = 7, timeframe: str = "M15") -> list[Candle]:
    """Deterministic cold-start series with trends and reversals (no network)."""
    rng = np.random.default_rng(seed)
    step = {"M1": 60, "M5": 300, "M15": 900, "M30": 1800, "H1": 3600, "H4": 14400, "D1": 86400}.get(
        timeframe, 900
    )
    start = 1_730_000_000 - count * step
    closes = 2650.0 + 18.0 * np.sin(np.arange(count) / 38.0) + np.cumsum(rng.normal(0, 0.8, count))
    candles: list[Candle] = []
    for i, close in enumerate(closes):
        open_price = closes[i - 1] if i else close - 1.0
        high = max(open_price, close) + abs(rng.normal(1.2, 0.4))
        low = min(open_price, close) - abs(rng.normal(1.2, 0.4))
        candles.append(
            Candle(
                symbol="XAUUSD",
                timeframe=timeframe,
                time=start + i * step,
                open=float(open_price),
                high=float(high),
                low=float(low),
                close=float(close),
                volume=float(500 + abs(rng.normal(0, 120))),
                closed=True,
            )
        )
    return candles


class Trainer:
    """Trains and persists versioned classifier/LSTM artifacts."""

    def __init__(
        self,
        settings: Settings | None = None,
        analyzer: Any = None,
    ) -> None:
        self.settings = settings or get_settings()
        self.directory = self.settings.model_directory
        self.directory.mkdir(parents=True, exist_ok=True)
        self.analyzer = analyzer
        self.classifier = load_latest_classifier(self.directory)
        self.lstm = load_latest_lstm(self.directory)
        if analyzer is not None:
            analyzer.classifier = self.classifier
            analyzer.lstm = self.lstm

    async def _load_database(self, days: int, timeframe: str) -> list[Candle] | None:
        """Fetch candles from TimescaleDB with a short, bounded timeout."""
        query = (
            "SELECT time, open, high, low, close, volume FROM candles "
            "WHERE symbol = $1 AND timeframe = $2 AND time >= $3 ORDER BY time ASC LIMIT 20000"
        )
        cutoff = datetime.now(timezone.utc) - timedelta(days=max(1, int(days)))
        try:
            import asyncpg

            async def run() -> list[Candle]:
                connection = await asyncpg.connect(self.settings.database_url, timeout=2.0)
                try:
                    rows = await connection.fetch(query, "XAUUSD", timeframe, cutoff)
                finally:
                    await connection.close()
                return [
                    Candle(
                        symbol="XAUUSD",
                        timeframe=timeframe,
                        time=int(row["time"].timestamp()),
                        open=float(row["open"]),
                        high=float(row["high"]),
                        low=float(row["low"]),
                        close=float(row["close"]),
                        volume=float(row["volume"] or 0.0),
                        closed=True,
                    )
                    for row in rows
                ]

            return await asyncio.wait_for(run(), timeout=4.0)
        except Exception as exc:
            logger.info("database candles unavailable (%s); using local fallback", type(exc).__name__)
            return None

    def _load_local(self, timeframe: str) -> list[Candle] | None:
        """Read local Parquet/CSV snapshots written by operators or the Go service."""
        candidates = sorted(self.directory.glob(f"candles*{timeframe}*.parquet"))
        candidates += sorted(self.directory.glob(f"candles*{timeframe}*.csv"))
        candidates += sorted(self.directory.glob("candles*.parquet"))
        candidates += sorted(self.directory.glob("candles*.csv"))
        for path in candidates:
            try:
                frame = pd.read_parquet(path) if path.suffix == ".parquet" else pd.read_csv(path)
                required = {"time", "open", "high", "low", "close"}
                if not required.issubset(frame.columns):
                    continue
                if "timeframe" in frame.columns:
                    frame = frame[frame["timeframe"].astype(str).str.upper() == timeframe.upper()]
                candles = [
                    Candle(
                        symbol=str(row.get("symbol", "XAUUSD")),
                        timeframe=timeframe,
                        time=int(row["time"]),
                        open=float(row["open"]),
                        high=float(row["high"]),
                        low=float(row["low"]),
                        close=float(row["close"]),
                        volume=float(row.get("volume", 0.0) or 0.0),
                        closed=bool(row.get("closed", True)),
                    )
                    for _, row in frame.iterrows()
                ]
                if candles:
                    logger.info("loaded %d local candles from %s", len(candles), path.name)
                    return candles
            except Exception as exc:
                logger.info("could not read %s: %s", path.name, type(exc).__name__)
        return None

    async def _write_version_row(self, version: str, metrics: dict[str, Any]) -> None:
        try:
            import asyncpg

            async def run() -> None:
                connection = await asyncpg.connect(self.settings.database_url, timeout=2.0)
                try:
                    await connection.execute(
                        "CREATE TABLE IF NOT EXISTS model_versions ("
                        "version TEXT PRIMARY KEY, created_at TIMESTAMPTZ NOT NULL DEFAULT now(), "
                        "kind TEXT NOT NULL, metrics JSONB NOT NULL, active BOOLEAN NOT NULL DEFAULT false)"
                    )
                    await connection.execute(
                        "INSERT INTO model_versions (version, kind, metrics, active) "
                        "VALUES ($1, $2, $3::jsonb, true) "
                        "ON CONFLICT (version) DO UPDATE SET metrics = EXCLUDED.metrics, active = true",
                        version,
                        "classifier",
                        json.dumps(metrics, default=str),
                    )
                finally:
                    await connection.close()

            await asyncio.wait_for(run(), timeout=4.0)
        except Exception as exc:
            logger.info("model_versions update skipped (%s)", type(exc).__name__)

    async def retrain(self, days: int = 365, timeframe: str = "M15", force: bool = True) -> TrainResponse:
        """End-to-end retrain; always yields a usable model artifact."""
        candles = await self._load_database(days, timeframe)
        source = "database"
        if not candles:
            candles = self._load_local(timeframe)
            source = "local"
        if not candles or len(candles) < 60:
            candles = synthetic_candles(timeframe=timeframe)
            source = "synthetic-cold-start"
        bars = BarData.from_candles(candles, "XAUUSD", timeframe)
        indicators = compute_indicators(bars)
        from app.core.concepts.base import ConceptContext

        ctx = ConceptContext(
            primary=bars,
            indicators=indicators,
            timeframes={timeframe: bars},
            mtf_indicators={timeframe: indicators},
            market_context=MarketContext(),
            settings=self.settings,
        )
        matrix = build_feature_matrix(ctx)
        labels = labels_from_prices(bars.high, bars.low, bars.close, atr=indicators.atr.get("atr"))
        metrics: dict[str, Any] = {
            "source": source,
            "timeframe": timeframe,
            "bars": int(len(bars)),
            "trainedAt": datetime.now(timezone.utc).isoformat(),
        }
        classifier = DirectionClassifier()
        try:
            metrics["classifier"] = classifier.train(matrix, labels)
        except Exception as exc:
            logger.warning("classifier training failed: %s", exc)
            classifier = self.classifier if self.classifier.ready else DirectionClassifier()
            metrics["classifier"] = {"error": type(exc).__name__, "fallback": classifier.version}
        self.classifier = classifier

        lstm_metrics: dict[str, Any] = {"status": "skipped"}
        if torch_available() and len(labels) >= 80:
            try:
                candidate = LSTMDirectionModel()
                lstm_metrics = candidate.train(matrix, labels)
                self.lstm = candidate
            except Exception as exc:
                lstm_metrics = {"status": "unavailable", "error": type(exc).__name__}
        metrics["lstm"] = lstm_metrics

        classifier_path = classifier.save(self.directory) if classifier.ready else None
        lstm_path = self.lstm.save(self.directory) if self.lstm.ready else None
        version = classifier.version if classifier.ready else "cold-start"
        metrics["modelVersion"] = version
        metrics_path = self.directory / f"metrics-{version}.json"
        metrics_path.write_text(json.dumps(metrics, indent=2, default=str), encoding="utf-8")
        pointer = {
            "classifier": classifier_path.name if classifier_path else None,
            "lstm": lstm_path.name if lstm_path else None,
            "version": version,
            "updatedAt": metrics["trainedAt"],
        }
        (self.directory / "latest.json").write_text(
            json.dumps(pointer, indent=2), encoding="utf-8"
        )
        await self._write_version_row(version, metrics)
        if self.analyzer is not None:
            self.analyzer.classifier = self.classifier
            self.analyzer.lstm = self.lstm
        logger.info("retrained %s from %d %s candles (%s)", version, len(bars), timeframe, source)
        return TrainResponse(model_version=version, metrics=metrics, status="ok")


__all__ = ["Trainer", "synthetic_candles"]
