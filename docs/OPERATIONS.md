# Operations guide

## Startup sequence

1. TimescaleDB becomes healthy (`pg_isready`), then migrations run from the Go binary.
2. Redis becomes healthy (AOF persistence enabled).
3. Python AI loads the latest active model (or cold-starts with rule-only scoring).
4. Go backend connects, selects the configured feed provider and backfills history.
5. The candle engine starts emitting closed candles → `POST /analyze` → signals.
6. Nginx serves the SPA and proxies `/api/` + `/ws` to the Go backend.

`docker compose up -d` enforces this order with health conditions.

## Verifying the stack

```bash
bash scripts/smoke.sh
make status
```

Expected: all services `healthy`, candles accumulating, WS clients ≥ 1 when a browser
dashboard is open.

## Configuration changes

Most values are read at process start. After editing `.env`:

```bash
make restart
```

Exceptions that take effect immediately: alert channel credentials (read per send) and
dashboard settings stored in the browser.

## Market data / credentials

Switch providers with `MARKET_DATA_PROVIDER`. Never put keys in source code — use `.env`.
For a live OANDA account, set `OANDA_ENV=live` **only** after validating the strategy on
`practice`. `BACKFILL_DAYS` controls how much history is loaded on startup; larger values
make first boot slower but give the ML models more training data.

## ML lifecycle

- `POST /api/v1/...` (Go) triggers nothing on the AI directly; the Go engine calls AI
  on every closed candle. Model inference is therefore stateless and cheap.
- Retraining runs on `RETRAIN_CRON` (default weekly) or via `make train`.
- Artifacts live in the `ai_models` Docker volume at `/app/models`, and version rows in
  `model_versions`. Only one row has `is_active = true`.
- If training data is insufficient, the service keeps the previous active model and
  logs a warning — it never promotes an unvalidated model automatically.

## Signal lifecycle / stats

Open signals are evaluated on every closed M1 candle. SL is checked before TP when both
occur in one candle (conservative). Transitions are persisted and published over Redis
so the dashboard updates without a refresh. `GET /api/v1/stats` aggregates win rate,
profit factor, average R:R, max drawdown and total pips, plus per-timeframe/session/
concept breakdowns used for automatic concept weight adjustment.

## Alerts

Channel credentials are optional; unconfigured channels are skipped silently and logged
once. Delivery attempts are recorded in `alert_deliveries`. Web Push uses
`WEB_PUSH_VAPID_PUBLIC/PRIVATE`; browser subscription is opt-in from Settings. In-browser
sound uses the Web Audio API and needs no external service.

## Troubleshooting

| Symptom | Check |
|---|---|
| No candles | `make logs-go`; verify provider key and `MARKET_DATA_PROVIDER` |
| No signals | Inspect `/api/v1/no-trade` — it lists the exact blockers; lower thresholds only after understanding them |
| AI 503 on analyze | `make logs-ai`; model cold start or DB down; service still returns a valid noTrade |
| WS keeps reconnecting | Check Nginx `proxy_read_timeout`, browser console, and `xau_ws_clients` metric |
| High disk usage | Ticks/candles are compressed after 7/30 days; reduce `BACKFILL_DAYS` or add a retention policy |
| Grafana empty | Start the monitoring profile: `docker compose --profile monitoring up -d` |

Useful SQL:

```sql
SELECT timeframe, count(*) FROM candles GROUP BY 1;
SELECT direction, status, count(*) FROM signals GROUP BY 1,2;
SELECT * FROM model_versions WHERE is_active;
```
