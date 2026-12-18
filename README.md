# XAUUSD Signal Platform

A real-time, multi-service gold (XAUUSD) trading signal platform: live market data,
a rule-based + ML confluence engine, live WebSocket alerts, signal lifecycle tracking,
and a React dashboard — deployable with one command.

> **Risk disclaimer:** This software is for research and decision support. It is not
> financial advice. Gold CFDs are leveraged instruments and can result in losses beyond
> your deposit. Always validate with a demo account before risking capital.

---

## 1. Quick start (Windows + XAMPP)

1. Install XAMPP and start **MySQL** (MariaDB) in the XAMPP control panel.
2. Double-click **GoldSignal** on your desktop (created by
   `launcher/Install-DesktopShortcut.ps1`, or run `launcher\GoldSignal.cmd`).
3. Click **Start All** in the launcher. It creates the `xau_signals` database and
   `xau` user in XAMPP MariaDB, then builds and starts the Docker services.

> **Database note:** The current stack uses XAMPP MariaDB on the Windows host
> (`127.0.0.1:3306`, DB `xau_signals`). Running a containerized MariaDB service
> inside `docker-compose.yml` is available via `--profile localdb` if you later
> want the database managed inside Docker instead of XAMPP.

### Development (hot reload) vs Production-like mode

**Windows Command Prompt:**

```cmd
dev.bat        # Start hot-reload dev stack (Vite HMR + Air + Uvicorn --reload), wait until healthy
logs.bat       # Follow all container logs
stop.bat       # Stop containers (keeps volumes and DB data)
reset-db.bat   # Delete Docker volumes after explicit YES confirmation
prod.bat       # Production-like build (Nginx static frontend + compiled Go + Uvicorn)
```

**Git Bash / Linux / macOS:**

```bash
./dev.sh       # Hot-reload dev stack
./logs.sh      # Follow logs
./stop.sh      # Stop containers (keeps volumes)
./reset-db.sh  # Delete Docker volumes after confirmation
./prod.sh      # Production-like build
```

**Compose watch (optional, Docker Compose >= 2.22):**

```cmd
docker compose -f docker-compose.yml -f docker-compose.dev.yml watch
```

**Optional containerized MariaDB (`localdb` profile):**

```cmd
docker compose --profile localdb -f docker-compose.yml -f docker-compose.dev.yml up -d --build
```

### Troubleshooting

- **Docker Desktop not running:** Start Docker Desktop and wait until the whale icon shows running, then re-run `dev.bat` or `prod.bat`.
- **XAMPP MySQL / MariaDB not started:** Open the XAMPP Control Panel and start **MySQL**. In dev/prod mode `go-backend` logs `"MariaDB unreachable — check that XAMPP MySQL..."` and retries every 5s until MySQL comes up.
- **Port already in use (`3000`, `8088`, `8000`, `6379`, `3306`):** Stop any local dev server (`npm run dev`, `uvicorn`, previous container) or set `FRONTEND_PORT` / `BACKEND_PORT` / `AI_PORT` in `.env`.
- **Polling not detecting file changes on Windows:** `docker-compose.dev.yml` enables `CHOKIDAR_USEPOLLING=true` + Vite `usePolling` (300 ms), `WATCHFILES_FORCE_POLLING=true` for Uvicorn, and `poll = true` in `backend/go/.air.toml`. Ensure the file is saved on disk.
- **Browser shows stale UI:** Press **Ctrl+F5** in the browser and verify the footer status bar shows the updated `UI` and `API` version/timestamp stamps.

Open **http://localhost:3000** (or click **Open Dashboard**). With no provider keys, the development stack uses the
keyless `public` feed (Swissquote live quotes, Kraken PAXG history) and produces candles, analysis and signals.
Add `TWELVE_DATA_API_KEY` and `OANDA_API_TOKEN`/`OANDA_ACCOUNT_ID` to `.env` for additional
real-market feeds; Pyth/Polymarket is another keyless source. Serve the dashboard from this URL (or the Vite dev
server on :5173) — a plain static server such as VS Code Live Server on :5500 has no `/api` or `/ws` proxy.

Useful commands:

```bash
make status          # container health
make logs            # tail everything
make logs-ai         # just the analysis engine
make test            # Go + Python unit tests
make train           # force an ML retrain
make backtest        # run a historical backtest  (ARGS="--days 90")
make shell-db        # mysql shell into XAMPP MariaDB
make down            # stop (keeps data)
make clean           # stop and DELETE volumes
```

Optional Prometheus + Grafana: `docker compose --profile monitoring up -d`, then
Grafana at http://localhost:3001 (defaults `admin`/`admin`). Prometheus at :9090.

Generate a dashboard password hash:

```bash
docker compose exec go-backend xau-server hash "my-new-password"
# paste the result into .env as DASHBOARD_PASSWORD_HASH, then: make restart
```

---

## 2. Architecture

```
                ┌────────────────────┐
   OANDA/TTD/   │   Go backend (:8080)│─── WebSocket ──▶ Browser dashboard
   Polygon/     │  feed • candles •   │                  (React/Vite :3000 via Nginx)
   Finnhub/MT5  │  signals • alerts   │◀── REST ─────────┘
   /simulated ─▶│  JWT • metrics      │
                └─────────┬──────────┘
                          │ POST /analyze (JSON)
                          ▼
                ┌────────────────────┐
                │ Python AI (:8000)  │  indicators • SMC/ICT • structure
                │ FastAPI            │  LightGBM • LSTM • ensemble
                └─────────┬──────────┘
                          │
          ┌───────────────┴────────────────┐
          ▼                                ▼
                 ┌─────────────────┐              ┌─────────────────┐
  │ XAMPP MariaDB   │              │ Redis           │
  │ ticks/candles   │              │ PubSub + Streams│
  │ signals/stats   │              │ fan-out         │
  └─────────────────┘              └─────────────────┘
```

The full wire contract (JSON shapes, concept keys, endpoints, Redis channels) lives in
[`docs/ARCHITECTURE.md`](docs/ARCHITECTURE.md). Read it before changing any service.

### Why these technologies

- **Go** owns anything latency-sensitive: tick ingestion, candle bucketing, WebSocket
  fan-out and alert delivery. Goroutines make fan-out cheap; a candle close reaches the
  browser in well under 200 ms.
- **Python** owns analysis: the numpy/pandas indicator stack and ML libraries are
  first-class there. It is stateless behind HTTP so it can scale independently.
- **XAMPP MariaDB** holds ticks, candles, signals, users and model versions on the
  Windows host; the Go backend and Python service reach it via `host.docker.internal`.
- **Redis** decouples analysis from delivery: Go publishes once, every WS client and
  alert channel consumes independently; the stream gives a durable signal log.

---

## 3. Project layout

```
.
├── docker-compose.yml          # 4 core services (DB lives in XAMPP) + monitoring profile
├── Makefile                    # up / down / logs / train / backtest / test
├── .env.example                # every configuration knob
├── docs/
│   ├── ARCHITECTURE.md         # authoritative API + data contract
│   └── STRATEGY.md             # concepts, scoring and signal logic
├── backend/
│   ├── go/                     # real-time engine, API, WS, alerts, migrations
│   └── ai/                     # FastAPI analysis, ML, backtester, tests
├── frontend/                   # React + TS dashboard, Nginx
├── launcher/                   # Windows one-click desktop launcher
└── monitoring/                 # Prometheus + Grafana provisioning
```

---

## 4. Market data providers

Set `MARKET_DATA_PROVIDER` in `.env`:

| Value | Notes |
|---|---|
| `auto` | Default. OANDA live ticks → Pyth/Polymarket backup → Twelve Data REST/WS fallback; Twelve Data handles history. |
| `oanda` | v20 practice `XAU_USD` stream. Requires `OANDA_API_TOKEN` (legacy `OANDA_API_KEY` accepted) and `OANDA_ACCOUNT_ID`. |
| `twelvedata` | Requires `TWELVE_DATA_API_KEY`. Quotes WebSocket + `XAU/USD` time_series backfill, with REST polling fallback and a 8 req/min / 800 per day limiter. |
| `public` / `keyless` | Keyless real-market feed: Swissquote XAU/USD quotes and Kraken PAXG/USD history. Used when no keys are configured. |
| `pyth` | Free Pyth ticks from Polymarket RTDS WebSocket (`equity_prices`, `XAUUSD`). No key needed. |
| `finnhub` / `polygon` / `mt5` | Additional pluggable providers. See `docs/DATA_FEEDS.md`. |

If the active feed disconnects or goes **10 seconds without a tick**, the manager
automatically switches to the next provider and logs the transition. See
[`docs/DATA_FEEDS.md`](docs/DATA_FEEDS.md) for the exact chain, rate limits and metrics.

On startup the backend backfills `BACKFILL_DAYS` of history so the AI has warm indicator
state and the backtester has data. All timeframes (`M1…D1`) are built from the same tick
stream using aligned UTC bucket boundaries.

---

## 5. Analysis & signal logic

Every concept emits a score from **-100 to +100** plus a human-readable reason. Scores
are weighted and combined into a single confluence score. The ML ensemble (LightGBM
classifier + optional PyTorch LSTM + rule-based confluence) independently estimates
BUY / SELL / NO TRADE probabilities.

A signal is emitted only when:

1. `confluence >= SIGNAL_MIN_CONFLUENCE` (default 70), **and**
2. matching ML probability `>= SIGNAL_MIN_ML_CONFIDENCE` (default 65), **and**
3. no high-impact news event is within `NEWS_BLOCK_MINUTES` (default 30), **and**
4. multi-timeframe alignment is not in hard conflict.

Each signal carries entry, ATR/structure-based SL, TP1/TP2/TP3, R:R, confidence and
the complete **WHY** list. When no signal qualifies, a **NoTrade** record is stored with
the specific blockers — this powers the "WHY NOT" panel.

Signal lifecycle is tracked automatically: `OPEN → TP1 → TP2 → TP3 → CLOSED` or `SL`.
If SL and TP occur in the same candle, SL is assumed first (conservative).

See [`docs/STRATEGY.md`](docs/STRATEGY.md) for the full concept catalogue and weighting.

---

## 6. Alerts

Instant delivery via Web Push + in-browser sound (Web Audio API), plus optional
Telegram bot, Discord webhook, SMTP email and LINE. Configure channels in `.env` and
tune per-user preferences in the dashboard's Settings panel.

Default format:

```
🟢 BUY XAUUSD @ 2650.50 | SL 2645.00 | TP1 2656.00 | TP2 2662.00 | Confidence 78% | Reasons: Bullish order block at 2641.20, DXY weakening
```

---

## 7. Testing & quality

```bash
make test             # go test ./... -race  +  pytest
make test-frontend    # tsc --noEmit + vite build
```

Go tests cover candle bucketing, signal lifecycle and the simulated feed. Python tests
cover indicators, SMC detection, candlestick patterns, confluence gating and the
analyzer's signal/no-trade decisions on synthetic fixtures.

Structured JSON logs are emitted by both services (`LOG_LEVEL`). Prometheus metrics are
exposed at `:8080/metrics` and `:8000/metrics`; dashboards are provisioned in Grafana.

---

## 8. Implementation status

See [`docs/STATUS.md`](docs/STATUS.md) for an honest, file-level view of what is fully
implemented, what is partially implemented, and what is intentionally deferred.

---

## 9. License & disclaimer

Provided as-is for educational and research purposes. No warranty. Trading leveraged
products carries substantial risk; you are responsible for your own decisions.
# xauusd_signal
