"""FastAPI entry point for the XAUUSD Python AI service."""
from __future__ import annotations

import logging
from contextlib import asynccontextmanager
from typing import Any

from apscheduler.schedulers.asyncio import AsyncIOScheduler
from apscheduler.triggers.cron import CronTrigger
from fastapi import FastAPI
from fastapi.middleware.cors import CORSMiddleware

from app import __version__
from app.api.routes import router
from app.config import get_settings
from app.core.logging import configure_logging
from app.core.metrics import ACTIVE_MODEL
from app.services.analyzer import Analyzer
from app.services.backtester import Backtester
from app.services.trainer import Trainer

logger = logging.getLogger(__name__)


@asynccontextmanager
async def lifespan(app: FastAPI) -> Any:
    settings = get_settings()
    configure_logging(settings.log_level)
    logger.info(
        "starting ai service",
        extra={"version": __version__, "autoRetrain": settings.ai_auto_retrain},
    )
    app.state.settings = settings
    analyzer = Analyzer(settings=settings)
    trainer = Trainer(settings=settings, analyzer=analyzer)
    app.state.analyzer = analyzer
    app.state.trainer = trainer
    app.state.backtester = Backtester(analyzer=analyzer, settings=settings, trainer=trainer)
    ACTIVE_MODEL.labels(version=trainer.classifier.version).set(1)

    scheduler: AsyncIOScheduler | None = None
    if settings.ai_auto_retrain:
        scheduler = AsyncIOScheduler(timezone="UTC")

        async def retrain_job() -> None:
            try:
                response = await trainer.retrain()
                ACTIVE_MODEL.labels(version=response.model_version).set(1)
                logger.info("scheduled retrain complete", extra={"modelVersion": response.model_version})
            except Exception as exc:  # pragma: no cover - scheduler background path
                logger.error("scheduled retrain failed: %s", type(exc).__name__)

        try:
            scheduler.add_job(
                retrain_job,
                CronTrigger.from_crontab(settings.retrain_cron),
                id="weekly-retrain",
                replace_existing=True,
                max_instances=1,
            )
            scheduler.start()
            logger.info("retrain scheduler started", extra={"cron": settings.retrain_cron})
        except Exception as exc:  # pragma: no cover - invalid cron env
            logger.error("could not start retrain scheduler: %s", type(exc).__name__)
            scheduler = None
    app.state.scheduler = scheduler
    try:
        yield
    finally:
        if scheduler is not None and scheduler.running:
            scheduler.shutdown(wait=False)


app = FastAPI(
    title="XAUUSD AI Signal Service",
    version=__version__,
    description="Concept confluence, ML inference and walk-forward backtesting.",
    lifespan=lifespan,
)
app.add_middleware(
    CORSMiddleware,
    allow_origins=["*"],
    allow_credentials=False,
    allow_methods=["*"],
    allow_headers=["*"],
)
app.include_router(router)


__all__ = ["app"]
