# Architecture & Shared Contracts

All three services communicate through the types below. Field names and casing are
**canonical JSON** (`camelCase` on the wire) and must be implemented identically in
Go, Python and TypeScript.

```
Market feed ──▶ Go backend ──(POST /analyze)──▶ Python AI
                    │  ▲                            │
                    │  └──────── JSON result ───────┘
                    ├──▶ TimescaleDB (candles, ticks, signals, stats)
                    ├──▶ Redis Streams / PubSub ──▶ Go WS hub ──▶ Browser
                    └──▶ Alerts (Telegram / Discord / SMTP / Web Push)
```

## Timeframes

`M1, M5, M15, M30, H1, H4, D1` — candle `time` is the **open time** in **Unix seconds**.

## Candle

```json
{
  "symbol": "XAUUSD",
  "timeframe": "M15",
  "time": 1730000000,
  "open": 2650.12,
  "high": 2652.40,
  "low": 2649.80,
  "close": 2651.90,
  "volume": 1234.0,
  "closed": true
}
```

## ConceptScore

One entry per analysis concept. `score` is -100..+100, `reason` is human readable.

```json
{ "concept": "ict.orderBlock", "score": 72, "reason": "Bullish OB at 2641.20 Unbroken" }
```

Concept keys (stable identifiers used for the per-concept performance table):

`trend.ema`, `trend.macd`, `momentum.rsi`, `momentum.stochRsi`,
`volatility.bollinger`, `volatility.atr`, `trend.adx`, `trend.ichimoku`,
`volume.vwap`, `trend.supertrend`, `structure.supportResistance`,
`structure.marketStructure`, `structure.breakOfStructure`, `structure.changeOfCharacter`,
`priceAction.candlestick`, `priceAction.chartPattern`, `smc.orderBlock`,
`smc.fvg`, `smc.liquiditySweep`, `smc.premiumDiscount`, `smc.killZone`,
`fibonacci`, `pivots`, `volumeProfile`, `multiTimeframe`, `fundamental.news`,
`correlation.dxy`, `correlation.us10y`, `sentiment.news`, `ml.ensemble`

## Signal

Emitted only when `|confluence| >= SIGNAL_MIN_CONFLUENCE` (the gate uses the
magnitude so SELL setups are not discarded) and
`ml.buy/sell >= SIGNAL_MIN_ML_CONFIDENCE` and `R:R >= SIGNAL_MIN_RR`, with no
hard news block. A strong opposing higher-timeframe trend raises the
confluence floor by `SIGNAL_MTF_CONFLICT_PENALTY`. Repeated same-direction
signals are suppressed for `SIGNAL_COOLDOWN_MINUTES`; signals that never hit a
target expire after `SIGNAL_MAX_AGE_MINUTES` and are booked at zero pips.

```json
{
  "id": "uuid-v4",
  "symbol": "XAUUSD",
  "direction": "BUY",
  "timeframe": "M15",
  "time": 1730000000,
  "entry": 2651.90,
  "sl": 2645.00,
  "tp1": 2658.00,
  "tp2": 2664.00,
  "tp3": 2672.00,
  "rr": 2.4,
  "confidence": 78.0,
  "confluence": 82.0,
  "session": "LONDON",
  "reasons": ["Bullish order block at 2641.20", "DXY weakening"],
  "whyNot": [],
  "breakdown": [{ "concept": "smc.orderBlock", "score": 72, "reason": "..." }],
  "ml": { "buy": 78, "sell": 12, "noTrade": 10, "modelVersion": "v2026.11.29-1" },
  "status": "OPEN",
  "outcomePips": 0
}
```

`confidence` = weighted blend of confluence and ML agreement (0..100).
`rr` = `(tp1 - entry) / (entry - sl)` absolute ratio, rounded to 2 decimals.
SL is ATR-based (1.5x ATR) or structure-based, whichever is tighter; TP levels are
at 1R / 2R / 3R, adjusted to nearby structure.

## NoTrade

Emitted when a candle closes but no signal qualifies — powers the "WHY NOT" panel.

```json
{
  "id": "uuid-v4",
  "symbol": "XAUUSD",
  "timeframe": "M15",
  "time": 1730000000,
  "confluence": 42.0,
  "mlConfidence": 51.0,
  "reasons": ["H4 trend bearish vs M15 buy setup", "High-impact news in 30 min", "ADX 14 < 20: ranging"],
  "breakdown": [ ... ConceptScore[] ... ]
}
```

## HTTP APIs

### Go backend — `:8080`

| Method | Path | Purpose |
|---|---|---|
| GET | `/health` | liveness + dependency status |
| GET | `/metrics` | Prometheus metrics |
| GET | `/api/v1/candles?symbol=XAUUSD&timeframe=M15&limit=200` | OHLCV history |
| GET | `/api/v1/signals?limit=50&status=OPEN` | signal history |
| GET | `/api/v1/no-trade?limit=20` | recent no-trade decisions |
| GET | `/api/v1/stats` | win rate, profit factor, drawdown, per-concept stats |
| GET | `/api/v1/calendar` | economic events |
| GET | `/api/v1/settings` | current public thresholds |
| POST | `/api/v1/auth/login` | `{email,password}` → `{token,expiresAt}` (JWT) |
| POST | `/api/v1/auth/register` | `{email,password}` → `{token,expiresAt,user}` (viewer account; `ENABLE_SIGNUP`) |
| POST | `/api/v1/auth/hash` | dev helper `{password}` → `{hash}` (auth required) |
| GET | `/ws` | WebSocket stream |

WebSocket frames: `{"type":"tick|candle|signal|noTrade|heartbeat","data":<object>,"ts":<unixMs>}`.
Client sends `{"type":"subscribe","timeframes":["M15","H1"]}`. Auto-reconnect with
exponential backoff on the client.

### Python AI — `:8000`

| Method | Path | Purpose |
|---|---|---|
| GET | `/health` | liveness |
| GET | `/metrics` | Prometheus metrics |
| POST | `/analyze` | request below → `{signal?, noTrade?, breakdown, ml, latencyMs}` |
| POST | `/backtest` | `{days,timeframe,initialBalance}` → report |
| POST | `/train` | force retrain → `{modelVersion,metrics}` |
| GET | `/models` | list model versions |

`POST /analyze` request:

```json
{
  "symbol": "XAUUSD",
  "timeframe": "M15",
  "candles": {
    "M1":  [Candle...], "M5": [Candle...], "M15": [Candle...], "M30": [Candle...],
    "H1":  [Candle...], "H4": [Candle...], "D1": [Candle...]
  },
  "context": {
    "news": [{"time":1730000000,"currency":"USD","impact":"high","title":"Nonfarm Payrolls"}],
    "dxy": 103.42, "dxyChangePct": -0.24,
    "us10y": 4.21, "us10yChangePct": -0.03,
    "sentiment": 0.35,
    "thresholds": { "minConfluence": 70, "minMlConfidence": 65, "newsBlockMinutes": 30 }
  }
}
```

Response:

```json
{
  "signal": Signal | null,
  "noTrade": NoTrade | null,
  "breakdown": [ConceptScore...],
  "ml": { "buy": 0, "sell": 0, "noTrade": 100, "modelVersion": "cold-start" },
  "latencyMs": 12.3
}
```

## Redis channels

- `xau:ticks` — raw ticks
- `xau:candles` — closed candles (JSON)
- `xau:signals` — new signals (JSON)
- `xau:no-trade` — no-trade decisions (JSON)
- Stream `xau:signal-stream` — durable signal log (consumer group `go-backend`)

## Ownership boundaries

- **Go**: feed connection, tick aggregation, candle persistence, WS fan-out, signal
  lifecycle tracking (SL/TP hits), alert delivery, JWT, stats aggregation, metrics.
- **Python**: all analysis concepts, indicators, ML inference/training, backtest,
  WHY/WHY-NOT text generation. Stateless HTTP service (plus optional scheduler).
- **Frontend**: rendering only. No business logic beyond display filters.

## Additional response shapes (added for frontend integration)

`GET /api/v1/stats`:

```json
{
  "totalSignals": 214,
  "wins": 141,
  "losses": 73,
  "winRate": 65.9,
  "profitFactor": 2.1,
  "avgRR": 2.3,
  "maxDrawdownPct": 12.4,
  "totalPips": 3821.5,
  "equityCurve": [{ "time": 1730000000, "equity": 10120.5 }],
  "winLossHistory": [{ "time": 1730000000, "outcomePips": 180, "won": true }],
  "byTimeframe": [{ "key": "M15", "winRate": 68.1, "count": 80 }],
  "bySession": [{ "key": "LONDON", "winRate": 70.2, "count": 90 }],
  "byConcept": [{ "key": "smc.orderBlock", "winRate": 74.0, "count": 60 }]
}
```

`GET /api/v1/calendar` returns `[EconomicEvent]` sorted by time:

```json
{ "time": 1730000000, "currency": "USD", "impact": "high", "title": "Nonfarm Payrolls", "country": "United States" }
```

`GET /api/v1/settings`:

```json
{
  "symbol": "XAUUSD",
  "timeframes": ["M1","M5","M15","M30","H1","H4","D1"],
  "minConfluence": 70,
  "minMlConfidence": 65,
  "newsBlockMinutes": 30,
  "alertChannels": ["browserSound","webPush","telegram","discord","email"]
}
```

`POST /api/v1/backtest` is proxied by Go to the Python AI service and returns the
`/backtest` report. `POST /api/v1/push-subscribe` accepts a Web Push subscription
object `{endpoint, keys:{p256dh,auth}}` and persists it for delivery.
