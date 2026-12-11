"""Internal, numpy-native market data containers (shared by concepts and ML)."""
from __future__ import annotations

from dataclasses import dataclass, field
from typing import Any

import numpy as np

from app.models.schemas import Candle


@dataclass(slots=True)
class BarData:
    """Causal OHLCV arrays for one timeframe."""

    symbol: str
    timeframe: str
    time: np.ndarray
    open: np.ndarray
    high: np.ndarray
    low: np.ndarray
    close: np.ndarray
    volume: np.ndarray
    closed: np.ndarray

    @classmethod
    def from_candles(cls, candles: list[Candle] | None, symbol: str, timeframe: str) -> "BarData":
        if not candles:
            empty = np.empty(0, dtype="float64")
            return cls(
                symbol,
                timeframe,
                np.empty(0, dtype="int64"),
                empty.copy(),
                empty.copy(),
                empty.copy(),
                empty.copy(),
                empty.copy(),
                np.empty(0, dtype=bool),
            )
        times = np.asarray([int(c.time) for c in candles], dtype="int64")
        o = np.asarray([float(c.open) for c in candles], dtype="float64")
        h = np.asarray([float(c.high) for c in candles], dtype="float64")
        l = np.asarray([float(c.low) for c in candles], dtype="float64")
        c = np.asarray([float(c.close) for c in candles], dtype="float64")
        v = np.asarray([float(c.volume) for c in candles], dtype="float64")
        # Normalise malformed bars without discarding the time alignment.
        h = np.maximum.reduce([h, o, c])
        l = np.minimum.reduce([l, o, c])
        v = np.where(np.isfinite(v) & (v >= 0), v, 0.0)
        closed = np.asarray([bool(candle.closed) for candle in candles], dtype=bool)
        return cls(symbol, timeframe, times, o, h, l, c, v, closed)

    def __len__(self) -> int:
        return len(self.close)

    def slice(self, stop: int | None = None) -> "BarData":
        """Prefix view used by walk-forward backtests (no future data)."""
        stop = len(self) if stop is None else max(0, min(int(stop), len(self)))
        return BarData(
            self.symbol,
            self.timeframe,
            self.time[:stop],
            self.open[:stop],
            self.high[:stop],
            self.low[:stop],
            self.close[:stop],
            self.volume[:stop],
            self.closed[:stop],
        )

    @property
    def last_time(self) -> int:
        return int(self.time[-1]) if len(self) else 0

    @property
    def last_close(self) -> float:
        return float(self.close[-1]) if len(self) else 0.0


@dataclass(slots=True)
class IndicatorSet:
    """Every indicator array aligned to the corresponding BarData length."""

    ema: dict[str, np.ndarray] = field(default_factory=dict)
    macd: dict[str, np.ndarray] = field(default_factory=dict)
    adx: dict[str, np.ndarray] = field(default_factory=dict)
    ichimoku: dict[str, np.ndarray] = field(default_factory=dict)
    supertrend: dict[str, np.ndarray] = field(default_factory=dict)
    vwap: dict[str, np.ndarray] = field(default_factory=dict)
    rsi: dict[str, np.ndarray] = field(default_factory=dict)
    stoch_rsi: dict[str, np.ndarray] = field(default_factory=dict)
    bollinger: dict[str, np.ndarray] = field(default_factory=dict)
    atr: dict[str, np.ndarray] = field(default_factory=dict)
    atr_trails: dict[str, np.ndarray] = field(default_factory=dict)
    hv: dict[str, np.ndarray] = field(default_factory=dict)
    obv: dict[str, np.ndarray] = field(default_factory=dict)
    volume_profile: dict[str, Any] = field(default_factory=dict)


__all__ = ["BarData", "IndicatorSet"]
