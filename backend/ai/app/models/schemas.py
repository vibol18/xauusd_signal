"""Wire models mirroring docs/ARCHITECTURE.md exactly.

Python uses snake_case; every model accepts and emits canonical camelCase JSON.
"""
from __future__ import annotations

import uuid
from typing import Any

from pydantic import AliasChoices, BaseModel, ConfigDict, Field, field_validator


class WireModel(BaseModel):
    """Base model: aliases accepted on input and emitted on output."""

    model_config = ConfigDict(populate_by_name=True, serialize_by_alias=True, extra="ignore")


class Candle(WireModel):
    symbol: str = "XAUUSD"
    timeframe: str = "M15"
    time: int
    open: float
    high: float
    low: float
    close: float
    volume: float = 0.0
    closed: bool = True


class ConceptScore(WireModel):
    concept: str
    score: float
    reason: str = ""

    @field_validator("score")
    @classmethod
    def _clamp(cls, value: float) -> float:
        return max(-100.0, min(100.0, float(value)))


class MLResult(WireModel):
    buy: float = 0.0
    sell: float = 0.0
    no_trade: float = Field(default=100.0, alias="noTrade")
    model_version: str = Field(default="cold-start", alias="modelVersion")

    @field_validator("buy", "sell", "no_trade")
    @classmethod
    def _clamp(cls, value: float) -> float:
        return max(0.0, min(100.0, float(value)))


class Signal(WireModel):
    id: str = Field(default_factory=lambda: str(uuid.uuid4()))
    symbol: str = "XAUUSD"
    direction: str
    timeframe: str
    time: int
    entry: float
    sl: float
    tp1: float
    tp2: float
    tp3: float
    rr: float = 0.0
    confidence: float = 0.0
    confluence: float = 0.0
    session: str = "UNKNOWN"
    signal_level: str = Field(
        default="STRONG",
        validation_alias=AliasChoices("signalLevel", "signal_level", "level"),
        serialization_alias="signalLevel",
    )
    risk_note: str = Field(default="", alias="riskNote")
    reasons: list[str] = Field(default_factory=list)
    why_not: list[str] = Field(default_factory=list, alias="whyNot")
    breakdown: list[ConceptScore] = Field(default_factory=list)
    ml: MLResult = Field(default_factory=MLResult)
    status: str = "OPEN"
    outcome_pips: float = Field(default=0.0, alias="outcomePips")


class NoTrade(WireModel):
    id: str = Field(default_factory=lambda: str(uuid.uuid4()))
    symbol: str = "XAUUSD"
    timeframe: str
    time: int
    confluence: float = 0.0
    ml_confidence: float = Field(default=0.0, alias="mlConfidence")
    evaluated_at: int = Field(default=0, alias="evaluatedAt")
    reasons: list[str] = Field(default_factory=list)
    breakdown: list[ConceptScore] = Field(default_factory=list)


class NewsEvent(WireModel):
    time: int
    currency: str = "USD"
    impact: str = "medium"
    title: str = ""


class Thresholds(WireModel):
    min_confluence: float | None = Field(default=None, alias="minConfluence")
    min_ml_confidence: float | None = Field(default=None, alias="minMlConfidence")
    medium_confluence: float | None = Field(default=None, alias="mediumConfluence")
    medium_ml_confidence: float | None = Field(default=None, alias="mediumMlConfidence")
    early_confluence: float | None = Field(default=None, alias="earlyConfluence")
    early_ml_confidence: float | None = Field(default=None, alias="earlyMlConfidence")
    news_block_minutes: int | None = Field(default=None, alias="newsBlockMinutes")


class MarketContext(WireModel):
    news: list[NewsEvent] = Field(default_factory=list)
    dxy: float | None = None
    dxy_change_pct: float | None = Field(default=None, alias="dxyChangePct")
    us10y: float | None = None
    us10y_change_pct: float | None = Field(default=None, alias="us10yChangePct")
    sentiment: float | None = None
    thresholds: Thresholds = Field(default_factory=Thresholds)


class AnalyzeRequest(WireModel):
    symbol: str = "XAUUSD"
    timeframe: str = "M15"
    candles: dict[str, list[Candle]] = Field(default_factory=dict)
    context: MarketContext = Field(default_factory=MarketContext)


class AnalyzeResponse(WireModel):
    signal: Signal | None = None
    no_trade: NoTrade | None = Field(default=None, alias="noTrade")
    breakdown: list[ConceptScore] = Field(default_factory=list)
    ml: MLResult = Field(default_factory=MLResult)
    action: str = "HOLD"
    action_confidence: float = Field(default=0.0, alias="actionConfidence")

    @field_validator("action")
    @classmethod
    def _known_action(cls, value: str) -> str:
        normalized = (value or "HOLD").upper()
        return normalized if normalized in {"BUY", "SELL", "HOLD"} else "HOLD"
    latency_ms: float = Field(default=0.0, alias="latencyMs")


class BacktestRequest(WireModel):
    days: int = 90
    timeframe: str = "M15"
    symbol: str = "XAUUSD"
    initial_balance: float = Field(default=100_000.0, alias="initialBalance")
    spread_pips: float = Field(default=30.0, ge=0.0, le=500.0, alias="spreadPips")
    slippage_pips: float = Field(default=5.0, ge=0.0, le=200.0, alias="slippagePips")
    out_of_sample_only: bool = Field(default=True, alias="outOfSampleOnly")
    candles: dict[str, list[Candle]] = Field(default_factory=dict)
    context: MarketContext = Field(default_factory=MarketContext)


class BacktestResponse(WireModel):
    days: int = 90
    timeframe: str = "M15"
    symbol: str = "XAUUSD"
    initial_balance: float = Field(default=100_000.0, alias="initialBalance")
    final_balance: float = Field(default=100_000.0, alias="finalBalance")
    total_trades: int = Field(default=0, alias="totalTrades")
    win_rate: float = Field(default=0.0, alias="winRate")
    profit_factor: float = Field(default=0.0, alias="profitFactor")
    expectancy: float = 0.0
    max_drawdown: float = Field(default=0.0, alias="maxDrawdown")
    total_pips: float = Field(default=0.0, alias="totalPips")
    spread_pips: float = Field(default=30.0, alias="spreadPips")
    slippage_pips: float = Field(default=5.0, alias="slippagePips")
    out_of_sample: bool = Field(default=True, alias="outOfSample")
    train_end_time: int = Field(default=0, alias="trainEndTime")
    oos_note: str = Field(default="", alias="oosNote")
    equity_curve: list[float] = Field(default_factory=list, alias="equityCurve")
    per_timeframe: dict[str, dict[str, float]] = Field(default_factory=dict, alias="perTimeframe")
    per_session: dict[str, dict[str, float]] = Field(default_factory=dict, alias="perSession")
    per_concept: dict[str, dict[str, float]] = Field(default_factory=dict, alias="perConcept")
    by_direction: dict[str, dict[str, float]] = Field(default_factory=dict, alias="byDirection")
    by_level: dict[str, dict[str, float]] = Field(default_factory=dict, alias="byLevel")
    trades: list[dict[str, Any]] = Field(default_factory=list)
    bars_processed: int = Field(default=0, alias="barsProcessed")


class TrainRequest(WireModel):
    timeframe: str = "M15"
    force: bool = True


class TrainResponse(WireModel):
    model_version: str = Field(default="cold-start", alias="modelVersion")
    metrics: dict[str, Any] = Field(default_factory=dict)
    status: str = "ok"


class ModelInfo(WireModel):
    version: str
    kind: str
    created_at: str = Field(default="", alias="createdAt")
    metrics: dict[str, Any] = Field(default_factory=dict)


class ModelsResponse(WireModel):
    models: list[ModelInfo] = Field(default_factory=list)
    active_version: str = Field(default="cold-start", alias="activeVersion")


class HealthResponse(WireModel):
    status: str = "ok"
    service: str = "python-ai"
    version: str = "1.0.0"
    started_at: str = Field(default="", alias="startedAt")
    model_version: str = Field(default="cold-start", alias="modelVersion")
    torch_available: bool = Field(default=False, alias="torchAvailable")


class TrendBacktestRequest(WireModel):
    days: int = 183
    spread_pips: float = Field(default=25.0, ge=0.0, le=500.0, alias="spreadPips")
    slippage_pips: float = Field(default=5.0, ge=0.0, le=200.0, alias="slippagePips")
    initial_balance: float = Field(default=10_000.0, alias="initialBalance")
    persist: bool = True
    timeframes: list[str] = Field(default_factory=lambda: ["M5", "M15", "M30", "H1", "H4", "D1"])


class TrendBacktestResponse(WireModel):
    days: int = 183
    spread_pips: float = Field(default=25.0, alias="spreadPips")
    slippage_pips: float = Field(default=5.0, alias="slippagePips")
    persisted_signals: int = Field(default=0, alias="persistedSignals")
    results: list[dict[str, Any]] = Field(default_factory=list)


__all__ = [
    "AnalyzeRequest", "AnalyzeResponse", "BacktestRequest", "BacktestResponse", "Candle",
    "ConceptScore", "HealthResponse", "MLResult", "MarketContext", "ModelInfo",
    "ModelsResponse", "NewsEvent", "NoTrade", "Signal", "Thresholds", "TrainRequest",
    "TrainResponse", "TrendBacktestRequest", "TrendBacktestResponse", "WireModel",
]
