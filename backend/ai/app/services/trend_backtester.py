"""Real-data stepped ATR Trail trend-flip backtester across all timeframes."""
from __future__ import annotations

from datetime import datetime, timezone
import json
import logging
import time
from typing import Any

import httpx

from app.models.schemas import TrendBacktestRequest, TrendBacktestResponse

logger = logging.getLogger(__name__)

PIP_SIZE = 0.01  # XAUUSD: 1.00 = 100 pips; 1.00 lot (100 oz) => $1.00 per pip
BITFINEX_URL = "https://api-pub.bitfinex.com/v2/candles/trade:{tf}:tXAUT:USD/hist"

TF_MINUTES: dict[str, int] = {
    "M1": 1,
    "M5": 5,
    "M15": 15,
    "M30": 30,
    "H1": 60,
    "H4": 240,
    "D1": 1440,
}

BITFINEX_TF: dict[str, str] = {
    "M1": "1m",
    "M5": "5m",
    "M15": "15m",
    "M30": "30m",
    "H1": "1h",
    "H4": "1h",
    "D1": "1D",
}


def compute_trail_flips(
    candles: list[dict[str, Any]],
    period: int = 10,
    multiplier: float = 3.0,
) -> list[dict[str, Any]]:
    """Mirror frontend computeSteppedAtrTrail strictly on closed candles (no lookahead)."""
    if len(candles) < period + 1:
        return []

    atr = 0.0
    prev_close = float(candles[0]["close"])
    final_upper = 0.0
    final_lower = 0.0
    trend = 1
    flips: list[dict[str, Any]] = []

    for i, c in enumerate(candles):
        if c.get("closed") is False:
            continue
        high = float(c["high"])
        low = float(c["low"])
        close = float(c["close"])
        tr = max(high - low, abs(high - prev_close), abs(low - prev_close))
        atr = tr if i == 0 else (atr * (period - 1) + tr) / period
        mid = (high + low) / 2.0
        upper = mid + multiplier * atr
        lower = mid - multiplier * atr

        prev_trend = trend
        if final_upper and close > final_upper:
            trend = 1
        elif final_lower and close < final_lower:
            trend = -1
        if trend == 1 and lower < final_lower:
            lower = final_lower
        if trend == -1 and upper > final_upper:
            upper = final_upper
        final_upper = upper
        final_lower = lower
        stop = lower if trend == 1 else upper

        if i >= period and trend != prev_trend:
            direction = "BUY" if trend == 1 else "SELL"
            sign = 1 if direction == "BUY" else -1
            risk = max(abs(close - stop), 0.10)
            flips.append({
                "index": i,
                "time": int(c["time"]),
                "direction": direction,
                "entry": round(close, 2),
                "sl": round(close - sign * risk, 2),
                "tp1": round(close + sign * risk, 2),
                "tp2": round(close + sign * 2 * risk, 2),
                "tp3": round(close + sign * 3 * risk, 2),
                "rr": 1.0,
            })
        prev_close = close

    return flips


def _simulate_single_trade(
    cur: dict[str, Any],
    next_flip_index: int | None,
    closed_candles: list[dict[str, Any]],
) -> tuple[str, float, int, str]:
    """Track SL / TP1 / TP2 / TP3 / opposite-flip exit on subsequent bars (SL checked first!)."""
    sign = 1 if cur["direction"] == "BUY" else -1
    entry = cur["entry"]
    sl = cur["sl"]
    tp1 = cur["tp1"]
    tp2 = cur["tp2"]
    tp3 = cur["tp3"]
    status = "OPEN"
    exit_price = entry
    exit_reason = "Active"
    end_idx = next_flip_index if next_flip_index is not None else len(closed_candles)

    for j in range(cur["index"] + 1, end_idx):
        bar = closed_candles[j]
        high = float(bar["high"])
        low = float(bar["low"])
        bar_time = int(bar["time"])

        # Rule 3: if one candle touches both SL and TP, count SL first.
        sl_hit = (low <= sl) if sign > 0 else (high >= sl)
        if sl_hit:
            pips = -abs(entry - sl) / PIP_SIZE
            return "SL", round(pips, 2), bar_time, "SL hit"

        tp3_hit = (high >= tp3) if sign > 0 else (low <= tp3)
        tp2_hit = (high >= tp2) if sign > 0 else (low <= tp2)
        tp1_hit = (high >= tp1) if sign > 0 else (low <= tp1)
        if tp3_hit:
            pips = abs(tp3 - entry) / PIP_SIZE
            return "CLOSED", round(pips, 2), bar_time, "TP3 hit"
        if tp2_hit:
            status = "TP2"
            exit_price = tp2
            exit_reason = "TP2 reached (active)"
        elif tp1_hit and status in ("OPEN", "PENDING"):
            status = "TP1"
            exit_price = tp1
            exit_reason = "TP1 reached (active)"

    if next_flip_index is not None:
        opp_bar = closed_candles[next_flip_index]
        exit_price = float(opp_bar["close"])
        closed_at = int(opp_bar["time"])
        pips = (exit_price - entry) * sign / PIP_SIZE
        # If SL did not trigger before opposite signal, close by opposite signal.
        return "CLOSED", round(pips, 2), closed_at, "Closed by opposite signal"

    pips = (exit_price - entry) * sign / PIP_SIZE if status in ("TP1", "TP2") else 0.0
    return status, round(pips, 2), 0, exit_reason


def simulate_trend_candles(
    candles: list[dict[str, Any]],
    timeframe: str,
    spread_pips: float = 25.0,
    slippage_pips: float = 5.0,
    period: int = 10,
    multiplier: float = 3.0,
    initial_balance: float = 10_000.0,
    source: str = "real-market",
    include_trades: bool = False,
) -> dict[str, Any]:
    """Simulate closed-candle Trail trend trades (SL-first, opposite close, spread cost)."""
    closed_candles = [c for c in candles if c.get("closed") is not False]
    flips = compute_trail_flips(closed_candles, period=period, multiplier=multiplier)
    cost_pips = max(0.0, float(spread_pips) + float(slippage_pips))

    def _empty_dir() -> dict[str, float]:
        return {
            "trades": 0.0,
            "wins": 0.0,
            "losses": 0.0,
            "winRate": 0.0,
            "profitPips": 0.0,
            "profitUsd": 0.0,
            "profitFactor": 0.0,
            "maxDrawdownPips": 0.0,
        }

    dir_acc: dict[str, dict[str, float]] = {
        "BUY": {"grossProfit": 0.0, "grossLoss": 0.0, "eq": 0.0, "peak": 0.0, **_empty_dir()},
        "SELL": {"grossProfit": 0.0, "grossLoss": 0.0, "eq": 0.0, "peak": 0.0, **_empty_dir()},
    }

    equity_pips = 0.0
    peak_pips = 0.0
    max_dd_pips = 0.0
    gross_profit = 0.0
    gross_loss = 0.0
    wins = 0
    losses = 0
    total_trades = 0
    recorded_trades: list[dict[str, Any]] = []

    for k, cur in enumerate(flips):
        nxt_idx = flips[k + 1]["index"] if k + 1 < len(flips) else None
        status, raw_pips, closed_at, exit_reason = _simulate_single_trade(cur, nxt_idx, closed_candles)
        if include_trades:
            recorded_trades.append({
                "id": f"bt-trend-XAUUSD-{timeframe}-{cur['time']}-{cur['direction']}",
                "symbol": "XAUUSD",
                "direction": cur["direction"],
                "timeframe": timeframe,
                "time": cur["time"],
                "entry": cur["entry"],
                "sl": cur["sl"],
                "tp1": cur["tp1"],
                "tp2": cur["tp2"],
                "tp3": cur["tp3"],
                "rr": cur["rr"],
                "status": status,
                "outcomePips": raw_pips,
                "closedAt": closed_at,
                "exitReason": exit_reason,
                "source": source,
            })

        if status not in ("SL", "CLOSED"):
            continue
        net_pips = raw_pips - cost_pips
        total_trades += 1
        equity_pips += net_pips
        if equity_pips > peak_pips:
            peak_pips = equity_pips
        dd = peak_pips - equity_pips
        if dd > max_dd_pips:
            max_dd_pips = dd

        d = dir_acc[cur["direction"]]
        d["trades"] += 1
        d["profitPips"] += net_pips
        d["eq"] += net_pips
        if d["eq"] > d["peak"]:
            d["peak"] = d["eq"]
        d_dd = d["peak"] - d["eq"]
        if d_dd > d["maxDrawdownPips"]:
            d["maxDrawdownPips"] = d_dd

        if net_pips > 0:
            wins += 1
            gross_profit += net_pips
            d["wins"] += 1
            d["grossProfit"] += net_pips
        else:
            losses += 1
            gross_loss += abs(net_pips)
            d["losses"] += 1
            d["grossLoss"] += abs(net_pips)

    start_time = int(closed_candles[0]["time"]) if closed_candles else 0
    end_time = int(closed_candles[-1]["time"]) if closed_candles else 0
    days_covered = round(max(0.0, (end_time - start_time) / 86400.0), 1) if start_time and end_time else 0.0
    win_rate = round((wins / total_trades) * 100.0, 2) if total_trades > 0 else 0.0
    pf = round(gross_profit / gross_loss, 3) if gross_loss > 0 else (99.0 if gross_profit > 0 else 0.0)
    profit_usd = round(equity_pips * 1.0, 2)
    max_dd_pct = round(min(100.0, (max_dd_pips * 1.0 / max(1.0, initial_balance)) * 100.0), 2)

    by_direction: dict[str, dict[str, float]] = {}
    for side in ("BUY", "SELL"):
        d = dir_acc[side]
        tr = int(d["trades"])
        gp, gl = d["grossProfit"], d["grossLoss"]
        by_direction[side] = {
            "trades": float(tr),
            "wins": float(int(d["wins"])),
            "losses": float(int(d["losses"])),
            "winRate": round((d["wins"] / tr) * 100.0, 2) if tr > 0 else 0.0,
            "profitPips": round(d["profitPips"], 2),
            "profitUsd": round(d["profitPips"] * 1.0, 2),
            "profitFactor": round(gp / gl, 3) if gl > 0 else (99.0 if gp > 0 else 0.0),
            "maxDrawdownPips": round(d["maxDrawdownPips"], 2),
        }

    out: dict[str, Any] = {
        "timeframe": timeframe,
        "source": source,
        "bars": len(closed_candles),
        "daysCovered": days_covered,
        "startTime": start_time,
        "endTime": end_time,
        "startUtc": datetime.fromtimestamp(start_time, tz=timezone.utc).strftime("%Y-%m-%d %H:%M UTC") if start_time else "",
        "endUtc": datetime.fromtimestamp(end_time, tz=timezone.utc).strftime("%Y-%m-%d %H:%M UTC") if end_time else "",
        "spreadPips": float(spread_pips),
        "slippagePips": float(slippage_pips),
        "trades": total_trades,
        "wins": wins,
        "losses": losses,
        "winRate": win_rate,
        "profitPips": round(equity_pips, 2),
        "profitUsd": profit_usd,
        "profitFactor": pf,
        "maxDrawdownPips": round(max_dd_pips, 2),
        "maxDrawdownPct": max_dd_pct,
        "byDirection": by_direction,
    }
    if include_trades:
        out["signals"] = recorded_trades
    return out


def _aggregate_h4(h1_candles: list[dict[str, Any]]) -> list[dict[str, Any]]:
    buckets: dict[int, dict[str, Any]] = {}
    for c in h1_candles:
        t = int(c["time"])
        b = (t // 14400) * 14400
        existing = buckets.get(b)
        if existing is None:
            buckets[b] = {
                "time": b,
                "open": c["open"],
                "high": c["high"],
                "low": c["low"],
                "close": c["close"],
                "volume": c["volume"],
                "closed": True,
            }
        else:
            existing["high"] = max(existing["high"], c["high"])
            existing["low"] = min(existing["low"], c["low"])
            existing["close"] = c["close"]
            existing["volume"] += c["volume"]
    return [buckets[k] for k in sorted(buckets)]


def fetch_real_candles_bitfinex(
    timeframe: str,
    days: int = 183,
    max_pages: int = 18,
) -> list[dict[str, Any]]:
    """Fetch real spot-gold (XAUT/USD) OHLCV candles from Bitfinex public API.

    Anchors server_now from Bitfinex itself so host PC clock skew never
    truncates the most recent closed candles.
    """
    tf = timeframe.upper()
    bfx_tf = BITFINEX_TF.get(tf)
    if not bfx_tf:
        return []
    step_ms = (60 if tf == "H4" else TF_MINUTES[tf]) * 60 * 1000
    lookback_ms = max(30, int(days)) * 86400 * 1000
    rows_by_ts: dict[int, dict[str, Any]] = {}

    with httpx.Client(timeout=15.0, headers={"User-Agent": "GoldSignal/1.0"}) as client:
        url = BITFINEX_URL.format(tf=bfx_tf)
        latest_resp = client.get(url, params={"limit": 1, "sort": -1})
        latest_resp.raise_for_status()
        latest_batch = latest_resp.json()
        if isinstance(latest_batch, list) and latest_batch and isinstance(latest_batch[0], list):
            server_now_ms = int(latest_batch[0][0])
        else:
            server_now_ms = int(time.time() * 1000)

        cursor_ms = max(0, server_now_ms - lookback_ms)
        for _ in range(max_pages):
            if cursor_ms >= server_now_ms:
                break
            resp = client.get(
                url,
                params={"start": cursor_ms, "sort": 1, "limit": 10000},
            )
            if resp.status_code != 200:
                logger.warning("bitfinex fetch HTTP %s for %s", resp.status_code, tf)
                break
            batch = resp.json()
            if not isinstance(batch, list) or not batch:
                break
            last_ms = cursor_ms
            for entry in batch:
                if not isinstance(entry, list) or len(entry) < 6:
                    continue
                ts_ms = int(entry[0])
                last_ms = max(last_ms, ts_ms)
                if ts_ms + step_ms > server_now_ms:
                    continue
                rows_by_ts[ts_ms // 1000] = {
                    "time": ts_ms // 1000,
                    "open": float(entry[1]),
                    "close": float(entry[2]),
                    "high": float(entry[3]),
                    "low": float(entry[4]),
                    "volume": float(entry[5]),
                    "closed": True,
                }
            if len(batch) < 9500 or last_ms <= cursor_ms:
                break
            cursor_ms = last_ms + step_ms

    out = [rows_by_ts[k] for k in sorted(rows_by_ts)]
    if tf == "H4":
        return _aggregate_h4(out)
    return out


def _session_name(unix_sec: int) -> str:
    hour = datetime.fromtimestamp(int(unix_sec), tz=timezone.utc).hour
    if 12 <= hour < 16:
        return "LONDON_NY_OVERLAP"
    if 7 <= hour < 12:
        return "LONDON"
    if 16 <= hour < 21:
        return "NEW_YORK"
    return "ASIA"


def _persist_backtest_signals(all_trades: list[dict[str, Any]]) -> int:
    """Persist closed/open TREND backtest signals into MariaDB signals (is_backtest=1)."""
    if not all_trades:
        return 0
    from app.services.trainer import Trainer

    conn = Trainer()._mysql_connection()
    saved = 0
    sql = (
        "INSERT INTO signals (id, symbol, direction, timeframe, entry, sl, tp1, tp2, tp3, "
        "rr, confidence, confluence, signal_level, session, reasons, why_not, breakdown, ml, "
        "status, outcome_pips, is_backtest, closed_at, created_at) "
        "VALUES (%s,%s,%s,%s,%s,%s,%s,%s,%s,%s,%s,%s,%s,%s,%s,%s,%s,%s,%s,%s,1,%s,%s) "
        "ON DUPLICATE KEY UPDATE status=VALUES(status), outcome_pips=VALUES(outcome_pips), "
        "closed_at=VALUES(closed_at), reasons=VALUES(reasons), session=VALUES(session), "
        "confidence=VALUES(confidence), confluence=VALUES(confluence)"
    )
    ml_json = json.dumps({"buy": 0, "sell": 0, "noTrade": 0, "modelVersion": "trail-10-3"})
    params: list[tuple[Any, ...]] = []
    for t in all_trades:
        created_dt = datetime.fromtimestamp(int(t["time"]), tz=timezone.utc).strftime("%Y-%m-%d %H:%M:%S")
        closed_dt = (
            datetime.fromtimestamp(int(t["closedAt"]), tz=timezone.utc).strftime("%Y-%m-%d %H:%M:%S")
            if t.get("closedAt")
            else None
        )
        reason_text = f"Stepped ATR Trail (10, 3.0) backtest {t['direction']} ({t.get('source', '')})"
        if t.get("exitReason"):
            reason_text += f" · {t['exitReason']}"
        reason_json = json.dumps([reason_text])
        params.append((
            t["id"], t["symbol"], t["direction"], t["timeframe"],
            t["entry"], t["sl"], t["tp1"], t["tp2"], t["tp3"], t["rr"],
            0.0, 0.0, "TREND", _session_name(int(t["time"])), reason_json, "[]", "[]", ml_json,
            t["status"], t["outcomePips"], closed_dt, created_dt,
        ))
    try:
        with conn.cursor() as cur:
            for i in range(0, len(params), 500):
                batch = params[i : i + 500]
                cur.executemany(sql, batch)
                saved += len(batch)
    finally:
        conn.close()
    return saved


async def run_trend_backtest(request: TrendBacktestRequest) -> TrendBacktestResponse:
    timeframes = [tf.upper() for tf in (request.timeframes or ["M5", "M15", "M30", "H1", "H4", "D1"])]
    days = max(180, int(request.days))
    results: list[dict[str, Any]] = []
    all_trades: list[dict[str, Any]] = []
    for tf in timeframes:
        if tf not in TF_MINUTES:
            continue
        candles = fetch_real_candles_bitfinex(tf, days=days)
        res = simulate_trend_candles(
            candles=candles,
            timeframe=tf,
            spread_pips=request.spread_pips,
            slippage_pips=request.slippage_pips,
            initial_balance=request.initial_balance,
            source="bitfinex:XAUTUSD",
            include_trades=bool(request.persist),
        )
        if request.persist:
            all_trades.extend(res.pop("signals", []))
        results.append(res)
    saved_count = 0
    if request.persist and all_trades:
        saved_count = _persist_backtest_signals(all_trades)
    return TrendBacktestResponse(
        days=days,
        spread_pips=request.spread_pips,
        slippage_pips=request.slippage_pips,
        persisted_signals=saved_count,
        results=results,
    )


__all__ = ["compute_trail_flips", "fetch_real_candles_bitfinex", "run_trend_backtest", "simulate_trend_candles"]
