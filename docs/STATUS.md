# Implementation status

Honest, file-level view of what is working. Updated during final integration.

## Implemented and verified

| Area | Status | Evidence |
|---|---|---|
| Windows desktop launcher (XAMPP MariaDB + Redis, AI, Go, Nginx/React) | Working | `launcher/GoldSignal.ps1`, desktop shortcut, `Start All` reaches all health endpoints |
| XAMPP MariaDB persistence (ticks, candles, signals, model versions, calendar, users, push subscriptions) | Working | `001_init.sql`, applied on startup and by `make migrate`; rows verified in XAMPP |
| Go config, auth (JWT + bcrypt), rate limiting, CORS, structured logs, Prometheus metrics | Working | `go build ./...`, `go vet ./...`, `go test ./... -race` pass |
| Feed providers (public/keyless, Pyth, OANDA, Twelve Data, Finnhub, Polygon, MT5) | Working | Unit tests for builder/failover/engine |
| Continuous price ticker (per-tick coalesced WS `price` frames, rAF-batched UI, incremental chart updates) | Working | `cmd/server/main.go`, `hooks/useWebSocket.ts`, `components/PriceChart.tsx` |
| Candle bucketing for M1–D1, tick persistence, backfill | Working | `internal/candle`, `internal/feed` |
| Signal lifecycle (OPEN→TP1→TP2→TP3→CLOSED or SL), Redis fan-out, WS hub | Working | `internal/engine`, `internal/ws`, tests pass |
| Alerts (Telegram, Discord, SMTP, LINE best-effort, Web Push dispatch) | Working when credentials supplied | `internal/alerts` |
| Stats, calendar and backtest proxy endpoints | Working | `internal/api` |
| Python indicators (EMA/MACD/RSI/StochRSI/BB/ATR/ADX/Ichimoku/VWAP/Supertrend), structure, price action, SMC/ICT, Fibonacci, pivots, volume profile, MTF, news/correlation/sentiment | Working | 29 pytest tests in `backend/ai/tests` |
| Confluence gating (magnitude-aware for SELL), WHY/WHY NOT, ATR/structure SL/TP, R:R floor, counter-trend penalty, cooldown, expiry | Working | `app/core/confluence.py`, `app/services/analyzer.py`, `internal/engine` |
| LightGBM classifier with sklearn fallback, lazy PyTorch LSTM, ensemble (low-accuracy models excluded via `ML_MIN_ACCURACY`), model versioning, weekly retrain | Working with fallbacks | `app/core/ml`, `app/cli.py` |
| Backtester | Working with simplified partial-TP ladder | `app/services/backtester.py` |
| React dashboard (chart + overlays, signals, WHY modal, no-trade panel, stats, calendar, settings, login, dark mode, responsive, WS reconnect, demo fallback) | Working | `npx tsc --noEmit` clean; `npm run build` succeeds |
| Health/smoke/Make targets | Working | `make health`, `make smoke`; backend exposed on :8088 to avoid clashes with other local projects |

## Known limitations (not advertised as production-ready)

- There is no simulated feed; keyless development uses real-market quotes from the `public`/`Pyth` sources. The public feed's refresh rate is bounded by its upstream API (`FEED_POLL_INTERVAL_MS`, default 1000ms); sub-second quotes require a keyed streaming provider or an MT5 bridge. The dashboard never interpolates or fabricates prices between ticks. The keyless cross-check uses Kraken PAXG/USD, whose token basis needs `MARKET_MAX_DRIFT_PCT=1.5` (the default) to avoid false staleness blocks.
- Web Push delivery requires `WEB_PUSH_VAPID_PUBLIC/PRIVATE` and a provisioned endpoint; browser subscription is persisted by `POST /api/v1/push-subscribe`.
- MT5 needs a deployment-specific bridge exposing the documented tick JSON.
- Telegram/Discord/Email/LINE channels are skipped cleanly when credentials are absent.
- LLM news sentiment needs `LLM_API_KEY`; without it the service uses deterministic keyword scoring.
- LSTM requires building the AI image with `--build-arg INSTALL_TORCH=true`; the default image uses the classifier fallback.
- Macro context (DXY / US10Y / sentiment) is read from Redis `xau:context`; no vendor publisher is bundled, so those scores are neutral until supplied.
- The bundled economic calendar is a seed file (`backend/go/config/economic_events.json`) and must be refreshed or replaced with a vendor feed.
- Backtest exits at the first TP as a conservative approximation of partial laddering.
- Training without stored candles uses deterministic synthetic cold-start data; real accuracy requires historical data and a retrain.

## Verification commands

```bash
make test          # Go race tests + Python pytest in image + frontend typecheck/build
make up            # build and start
make health        # all core containers healthy
make smoke         # HTTP checks against the running stack
```
