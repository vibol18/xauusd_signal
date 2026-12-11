"""CLI used by the Makefile: ``python -m app.cli train|backtest``.

Prefers the running HTTP service; falls back to in-process execution when the
API is not reachable (useful for local development and cold containers).
"""
from __future__ import annotations

import argparse
import asyncio
import json
import os
import sys
from typing import Any

import httpx

from app.config import get_settings
from app.models.schemas import BacktestRequest, TrainRequest

API_URL = os.getenv("AI_API_URL", "http://127.0.0.1:8000")


async def _remote(command: str, payload: dict[str, Any]) -> dict[str, Any]:
    async with httpx.AsyncClient(base_url=API_URL, timeout=180.0) as client:
        response = await client.post(f"/{command}", json=payload)
        response.raise_for_status()
        result: dict[str, Any] = response.json()
        return result


async def _local(command: str, args: argparse.Namespace) -> dict[str, Any]:
    settings = get_settings()
    if command == "train":
        from app.services.trainer import Trainer

        response = await Trainer(settings=settings).retrain(
            days=365, timeframe=args.timeframe, force=True
        )
        return response.model_dump(by_alias=True)
    from app.services.backtester import Backtester

    request = BacktestRequest(days=args.days, timeframe=args.timeframe)
    response = await Backtester(settings=settings).run(request)
    return response.model_dump(by_alias=True)


def _summarise(command: str, result: dict[str, Any]) -> dict[str, Any]:
    if command == "train":
        return {
            "modelVersion": result.get("modelVersion"),
            "status": result.get("status"),
            "metrics": result.get("metrics"),
        }
    return {
        "days": result.get("days"),
        "timeframe": result.get("timeframe"),
        "totalTrades": result.get("totalTrades"),
        "winRate": result.get("winRate"),
        "profitFactor": result.get("profitFactor"),
        "expectancy": result.get("expectancy"),
        "maxDrawdown": result.get("maxDrawdown"),
        "finalBalance": result.get("finalBalance"),
        "barsProcessed": result.get("barsProcessed"),
    }


async def _main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(prog="python -m app.cli")
    subparsers = parser.add_subparsers(dest="command", required=True)
    train_parser = subparsers.add_parser("train", help="force a model retrain")
    train_parser.add_argument("--timeframe", default="M15")
    backtest_parser = subparsers.add_parser("backtest", help="walk-forward backtest")
    backtest_parser.add_argument("--days", type=int, default=90)
    backtest_parser.add_argument("--timeframe", default="M15")
    args = parser.parse_args(argv)

    payload = (
        TrainRequest(timeframe=args.timeframe).model_dump(by_alias=True)
        if args.command == "train"
        else BacktestRequest(days=args.days, timeframe=args.timeframe).model_dump(by_alias=True)
    )
    try:
        result = await _remote(args.command, payload)
        mode = "api"
    except Exception as exc:
        print(f"API unavailable ({type(exc).__name__}); running locally", file=sys.stderr)
        result = await _local(args.command, args)
        mode = "local"
    summary = _summarise(args.command, result)
    summary["mode"] = mode
    print(json.dumps(summary, indent=2, default=str))
    return 0


def main() -> None:
    raise SystemExit(asyncio.run(_main()))


if __name__ == "__main__":
    main()
