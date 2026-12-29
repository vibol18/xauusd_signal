"""Scheduled/forced retraining with XAMPP MariaDB -> local file fallbacks."""
from __future__ import annotations

import asyncio
import json
import logging
from datetime import datetime, timedelta, timezone
from pathlib import Path
from typing import Any
from urllib.parse import unquote, urlparse

import pandas as pd

from app.config import Settings, get_settings
from app.core.concepts.base import ConceptContext
from app.core.indicators import compute_indicators
from app.core.market import BarData
from app.core.ml.classifier import DirectionClassifier, load_latest as load_latest_classifier
from app.core.ml.features import build_feature_matrix, labels_from_prices
from app.core.ml.lstm import LSTMDirectionModel, available as torch_available
from app.core.ml.lstm import load_latest as load_latest_lstm
from app.models.schemas import Candle, MarketContext, TrainResponse

logger = logging.getLogger(__name__)


class Trainer:
    """Trains and persists versioned classifier/LSTM artifacts."""

    def __init__(self, settings: Settings | None = None, analyzer: Any = None) -> None:
        self.settings = settings or get_settings()
        self.directory = self.settings.model_directory
        self.directory.mkdir(parents=True, exist_ok=True)
        self.analyzer = analyzer
        self.classifier = load_latest_classifier(self.directory)
        self.lstm = load_latest_lstm(self.directory)
        if analyzer is not None:
            analyzer.classifier = self.classifier
            analyzer.lstm = self.lstm

    def _mysql_connection(self) -> Any:
        import pymysql

        parsed = urlparse(self.settings.database_url)
        if parsed.scheme not in ("mysql", "mariadb", "mysql+pymysql"):
            raise ValueError("DATABASE_URL must be a mysql:// URL")
        return pymysql.connect(
            host=parsed.hostname or "127.0.0.1",
            port=int(parsed.port or 3306),
            user=unquote(parsed.username or ""),
            password=unquote(parsed.password or ""),
            database=parsed.path.lstrip("/") or "xau_signals",
            charset="utf8mb4",
            autocommit=True,
            cursorclass=pymysql.cursors.DictCursor,
            connect_timeout=2,
            read_timeout=3,
            write_timeout=3,
            init_command="SET time_zone = '+00:00'",
        )

    def _read_candles(self, days: int, timeframe: str) -> list[Candle]:
        query = (
            "SELECT UNIX_TIMESTAMP(time) AS time, open, high, low, close, volume "
            "FROM candles WHERE symbol = %s AND timeframe = %s AND time >= %s "
            "ORDER BY time ASC LIMIT 20000"
        )
        cutoff = (datetime.now(timezone.utc) - timedelta(days=max(1, int(days)))).replace(tzinfo=None)
        connection = self._mysql_connection()
        try:
            with connection.cursor() as cursor:
                cursor.execute(query, ("XAUUSD", timeframe, cutoff))
                rows = cursor.fetchall()
        finally:
            connection.close()
        return [
            Candle(
                symbol="XAUUSD", timeframe=timeframe, time=int(row["time"]),
                open=float(row["open"]), high=float(row["high"]),
                low=float(row["low"]), close=float(row["close"]),
                volume=float(row["volume"] or 0.0), closed=True,
            )
            for row in rows
        ]

    async def _load_database(self, days: int, timeframe: str) -> list[Candle] | None:
        try:
            return await asyncio.wait_for(
                asyncio.to_thread(self._read_candles, days, timeframe), timeout=4.0
            )
        except Exception as exc:
            logger.info("database candles unavailable (%s); using local fallback", type(exc).__name__)
            return None

    def _load_local(self, timeframe: str) -> list[Candle] | None:
        # TODO(data): local snapshots must be named candles*<TF>*.parquet/.csv
        # with time/open/high/low/close columns; MariaDB remains primary.
        candidates = sorted(self.directory.glob(f"candles*{timeframe}*.parquet"))
        candidates += sorted(self.directory.glob(f"candles*{timeframe}*.csv"))
        candidates += sorted(self.directory.glob("candles*.parquet"))
        candidates += sorted(self.directory.glob("candles*.csv"))
        for path in candidates:
            try:
                frame = pd.read_parquet(path) if path.suffix == ".parquet" else pd.read_csv(path)
                if not {"time", "open", "high", "low", "close"}.issubset(frame.columns):
                    continue
                if "timeframe" in frame.columns:
                    frame = frame[frame["timeframe"].astype(str).str.upper() == timeframe.upper()]
                candles = [
                    Candle(
                        symbol=str(row.get("symbol", "XAUUSD")), timeframe=timeframe,
                        time=int(row["time"]), open=float(row["open"]), high=float(row["high"]),
                        low=float(row["low"]), close=float(row["close"]),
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

    def _write_version_sync(self, version: str, metrics: dict[str, Any]) -> None:
        connection = self._mysql_connection()
        try:
            with connection.cursor() as cursor:
                cursor.execute("UPDATE model_versions SET is_active = 0 WHERE is_active = 1")
                cursor.execute(
                    "INSERT INTO model_versions "
                    "(version, model_type, path, metrics, features, trained_at, is_active) "
                    "VALUES (%s, %s, %s, %s, %s, NOW(), 1) "
                    "ON DUPLICATE KEY UPDATE metrics = VALUES(metrics), is_active = 1",
                    (version, "classifier", "", json.dumps(metrics, default=str), "[]"),
                )
        finally:
            connection.close()

    async def _write_version_row(self, version: str, metrics: dict[str, Any]) -> None:
        try:
            await asyncio.wait_for(
                asyncio.to_thread(self._write_version_sync, version, metrics), timeout=4.0
            )
        except Exception as exc:
            logger.info("model_versions update skipped (%s)", type(exc).__name__)

    async def retrain(self, days: int = 365, timeframe: str = "M15", force: bool = True) -> TrainResponse:
        """Train a model only from available historical candles."""
        candles = await self._load_database(days, timeframe)
        source = "database"
        if not candles:
            candles = self._load_local(timeframe)
            source = "local"
        if not candles or len(candles) < 60:
            raise ValueError("at least 60 real historical candles are required to train")
        bars = BarData.from_candles(candles, "XAUUSD", timeframe)
        indicators = compute_indicators(bars)
        ctx = ConceptContext(
            primary=bars, indicators=indicators, timeframes={timeframe: bars},
            mtf_indicators={timeframe: indicators}, market_context=MarketContext(),
            settings=self.settings,
        )
        matrix = build_feature_matrix(ctx)
        labels = labels_from_prices(bars.high, bars.low, bars.close, atr=indicators.atr.get("atr"))
        metrics: dict[str, Any] = {
            "source": source, "timeframe": timeframe, "bars": int(len(bars)),
            "trainedAt": datetime.now(timezone.utc).isoformat(),
        }
        classifier = DirectionClassifier()
        try:
            clf_metrics = classifier.train(matrix, labels)
            train_samples = int(clf_metrics.get("trainSamples", len(bars)))
            if 0 < train_samples <= len(bars):
                train_end_time = int(bars.time[train_samples - 1])
                clf_metrics["trainEndTime"] = train_end_time
                classifier.metrics["trainEndTime"] = train_end_time
            metrics["classifier"] = clf_metrics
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
        (self.directory / f"metrics-{version}.json").write_text(
            json.dumps(metrics, indent=2, default=str), encoding="utf-8"
        )
        pointer = {
            "classifier": classifier_path.name if classifier_path else None,
            "lstm": lstm_path.name if lstm_path else None,
            "version": version, "updatedAt": metrics["trainedAt"],
        }
        (self.directory / "latest.json").write_text(json.dumps(pointer, indent=2), encoding="utf-8")
        await self._write_version_row(version, metrics)
        if self.analyzer is not None:
            self.analyzer.classifier = self.classifier
            self.analyzer.lstm = self.lstm
        logger.info("retrained %s from %d %s candles (%s)", version, len(bars), timeframe, source)
        return TrainResponse(model_version=version, metrics=metrics, status="ok")


__all__ = ["Trainer"]
