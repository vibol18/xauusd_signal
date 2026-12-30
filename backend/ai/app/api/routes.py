"""FastAPI routes: health, analyze, backtest, train, models, and metrics."""
from __future__ import annotations

import json
import logging
import os
import time
from datetime import datetime, timezone
from typing import Any

from fastapi import APIRouter, Body, Request
from fastapi.responses import Response
from prometheus_client import CONTENT_TYPE_LATEST, generate_latest

from app import __version__
from app.core import metrics as app_metrics
from app.models.schemas import (
    AnalyzeRequest, AnalyzeResponse, BacktestRequest, BacktestResponse, HealthResponse,
    MLResult, ModelInfo, ModelsResponse, NoTrade, TrainRequest, TrainResponse,
    TrendBacktestRequest, TrendBacktestResponse,
)

logger = logging.getLogger(__name__)
router = APIRouter()
STARTED_AT = datetime.now(timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ")
GIT_SHA = os.getenv("GIT_SHA", "dev").strip() or "dev"
AI_VERSION_STAMP = f"{__version__}+{GIT_SHA}@{STARTED_AT}"


@router.get("/health", response_model=HealthResponse)
def health(request: Request) -> HealthResponse:
    try:
        from app.core.ml.lstm import available as torch_available

        torch_ok = torch_available()
    except Exception:
        torch_ok = False
    trainer = getattr(request.app.state, "trainer", None)
    version = getattr(getattr(trainer, "classifier", None), "version", "cold-start")
    return HealthResponse(
        status="ok", version=AI_VERSION_STAMP, started_at=STARTED_AT,
        model_version=version, torch_available=torch_ok,
    )


@router.post("/analyze", response_model=AnalyzeResponse)
def analyze(payload: AnalyzeRequest, request: Request) -> AnalyzeResponse:
    app_metrics.ANALYZE_REQUESTS.inc()
    started = time.perf_counter()
    try:
        response = request.app.state.analyzer.analyze(payload)
    except Exception as exc:  # defensive: /analyze never returns 500
        app_metrics.ANALYZE_FAILURES.inc()
        logger.exception("unexpected /analyze error: %s", exc)
        response = AnalyzeResponse(
            no_trade=NoTrade(
                symbol=payload.symbol, timeframe=payload.timeframe, time=0,
                reasons=[f"Analysis unavailable: {type(exc).__name__}"],
            ),
            ml=MLResult(), latency_ms=round((time.perf_counter() - started) * 1000, 3),
        )
    app_metrics.ANALYZE_LATENCY.observe(time.perf_counter() - started)
    app_metrics.record_analysis(response)
    return response


@router.post("/backtest", response_model=BacktestResponse)
async def backtest(payload: BacktestRequest, request: Request) -> BacktestResponse:
    app_metrics.BACKTESTS.inc()
    return await request.app.state.backtester.run(payload)


@router.post("/backtest-trend", response_model=TrendBacktestResponse)
async def backtest_trend(payload: TrendBacktestRequest | None = Body(default=None)) -> TrendBacktestResponse:
    from app.services.trend_backtester import run_trend_backtest

    return await run_trend_backtest(payload or TrendBacktestRequest())


@router.post("/train", response_model=TrainResponse)
async def train(request: Request, payload: TrainRequest | None = Body(default=None)) -> TrainResponse:
    app_metrics.TRAININGS.inc()
    body = payload or TrainRequest()
    response = await request.app.state.trainer.retrain(
        days=365, timeframe=body.timeframe, force=body.force
    )
    app_metrics.ACTIVE_MODEL.labels(version=response.model_version).set(1)
    return response


@router.get("/models", response_model=ModelsResponse)
def models(request: Request) -> ModelsResponse:
    directory = request.app.state.settings.model_directory
    active = "cold-start"
    pointer = directory / "latest.json"
    if pointer.exists():
        try:
            active = str(json.loads(pointer.read_text(encoding="utf-8")).get("version", active))
        except Exception:
            pass
    entries: list[ModelInfo] = []
    for path in sorted(directory.glob("metrics-*.json")):
        try:
            data: dict[str, Any] = json.loads(path.read_text(encoding="utf-8"))
            entries.append(
                ModelInfo(
                    version=str(data.get("modelVersion", path.stem.replace("metrics-", ""))),
                    kind="classifier", created_at=str(data.get("trainedAt", "")), metrics=data,
                )
            )
        except Exception:
            continue
    return ModelsResponse(models=entries, active_version=active)


@router.get("/metrics", include_in_schema=False)
def prometheus_metrics() -> Response:
    return Response(content=generate_latest(), media_type=CONTENT_TYPE_LATEST)


__all__ = ["router"]
