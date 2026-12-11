"""Shared test fixtures and deterministic synthetic candle builders."""
from __future__ import annotations

from datetime import datetime, timezone
from typing import Literal

import pytest

from app.config import Settings
from app.core.concepts.base import ConceptContext
from app.core.indicators import compute_indicators
from app.core.market import BarData
from app.models.schemas import Candle, MarketContext

# 11:00 UTC keeps the final 180-bar M15 fixture candle inside London hours.
BASE_TIME = int(datetime(2024, 11, 1, 11, 0, tzinfo=timezone.utc).timestamp())


def make_candles(
    count: int,
    mode: Literal["trend_up", "trend_down", "choppy"],
    timeframe: str = "M15",
) -> list[Candle]:
    candles: list[Candle] = []
    previous = 2650.0
    for i in range(count):
        if mode == "trend_up":
            close = 2650.0 + i * 0.9 + 0.2 * ((i % 5) - 2)
        elif mode == "trend_down":
            close = 2720.0 - i * 0.9 + 0.2 * ((i % 5) - 2)
        else:
            close = 2650.0 + 1.2 * ((i % 7) - 3) + 0.25 * ((i % 3) - 1)
        high = max(previous, close) + 0.35
        low = min(previous, close) - 0.35
        candles.append(
            Candle(
                symbol="XAUUSD", timeframe=timeframe, time=BASE_TIME + i * 900,
                open=previous, high=high, low=low, close=close,
                volume=1000.0 + (i % 11) * 25.0, closed=True,
            )
        )
        previous = close
    return candles


def make_ctx(
    candles: list[Candle], settings: Settings | None = None, market: MarketContext | None = None,
    timeframe: str = "M15",
) -> ConceptContext:
    settings = settings or Settings()
    bars = BarData.from_candles(candles, "XAUUSD", timeframe)
    indicators = compute_indicators(bars)
    return ConceptContext(
        primary=bars, indicators=indicators,
        timeframes={timeframe: bars}, mtf_indicators={timeframe: indicators},
        market_context=market or MarketContext(), settings=settings,
    )


@pytest.fixture
def settings(tmp_path) -> Settings:
    return Settings(model_dir=str(tmp_path / "models"), signal_min_confluence=70.0)
