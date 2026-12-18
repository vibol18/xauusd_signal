# AGENTS.md — GoldSignal

GoldSignal is a real-time XAUUSD signal platform. The repository is built in phases;
this file is the working contract for anyone (human or agent) changing the code.

## Current status

**Phases 1–6 are implemented.** TimescaleDB, Redis, migrations, the Go real-time
engine (feed providers, candle bucketing, signal lifecycle, alerts, JWT, WS), the
Python AI service (indicators, concepts, confluence, LightGBM/LSTM ensemble,
backtest, retraining) and the Nginx-served React dashboard start with one command.
`make health`, `make smoke` and `make test` are the acceptance checks.

Known limits are recorded in `docs/STATUS.md`: keyless development uses real-market
`public`/`Pyth` feeds and `APP_ENV=production` requires feed credentials; Web Push needs VAPID keys; MT5
needs a deployment-specific bridge; LLM sentiment needs an API key; and the LSTM
path needs a PyTorch-enabled AI image. Do not advertise these as production-ready.

Do not leave placeholder logic, TODO handlers, mocked market data or hard-coded
credentials in shipping code. If a feature is not implemented yet, it must not be
advertised as working.

## Repository layout

```
.
├── backend/
│   ├── go/                     # Go API, WebSocket hub, feed, candle engine, alerts
│   │   ├── cmd/server/         # process entry point (also `hash` CLI)
│   │   ├── internal/           # config, db, models, feed, candle, engine, ws, alerts
│   │   └── internal/migrations # embedded, idempotent TimescaleDB schema
│   └── ai/                     # FastAPI analysis service
│       ├── app/                # API routes, concepts, indicators, ML, services
│       ├── tests/              # pytest suites
│       └── models/             # persisted model artifacts (Docker volume)
├── frontend/                   # React + TypeScript + Vite + Tailwind + Zustand
│   └── src/                    # components, hooks, store, API client, types
├── monitoring/                 # optional Prometheus + Grafana profile
├── scripts/                    # healthcheck.sh and smoke.sh
├── docs/                       # architecture, strategy and operations notes
├── docker-compose.yml
├── Makefile
├── .env.example
└── AGENTS.md
```

## Commands

```bash
cp .env.example .env           # first run; fill in secrets
make up                        # docker compose up -d --build
make health                    # fail if a core container is unhealthy
make smoke                     # HTTP end-to-end checks
make logs                      # tail all core services
make test                      # Go + Python + frontend checks
make test-go
make test-ai                   # runs pytest inside the built AI image
make test-frontend
make train                     # force an ML retrain (Phase 3+)
make backtest ARGS="--days 90 --timeframe M15"
make migrate                   # apply migrations manually
make down                      # stop, keep volumes
make clean                     # stop and delete volumes (destructive)
```

## Configuration

- Every runtime knob lives in `.env`; `.env.example` is the committed template.
- Never commit `.env` or real API keys. `JWT_SECRET`, provider keys, Telegram/Discord
  credentials and VAPID keys are secrets.
- Compose injects `DATABASE_URL`, `REDIS_URL` and `AI_SERVICE_URL` for containers.
- `APP_ENV=production` enables stricter config validation (long JWT secret, non-default
  database password, dashboard password hash).

## Conventions

- **Go**: standard `internal/` layout, context-aware functions, typed models in
  `internal/models`, JSON fields camelCase. Run `go test ./... -race`.
- **Python**: Python 3.12, FastAPI, typed functions, numpy-native analysis. Pydantic
  wire models mirror the Go/TypeScript contracts. Run `python -m pytest tests -q`.
- **TypeScript**: strict mode, no `any` unless unavoidable, shared types in
  `src/types`, API calls in `src/lib/api.ts`, state in Zustand.
- **HTTP contracts**: `/api/v1/*` is proxied by Nginx to the Go backend; `/ws` is the
  WebSocket endpoint. The Python service is internal at `python-ai:8000`.
- **Time**: candles use UTC Unix seconds for bucket open time. Display timezone for
  the UI calendar is Asia/Phnom_Penh (UTC+7).
- **Money**: XAUUSD prices are 2-decimal; 1.00 price unit = 100 pips.
- **Database**: migrations are idempotent and run through `migrate` and on backend
  startup. `candles`, `ticks` and `economic_events` are Timescale hypertables.
- **Secrets**: read from environment only. Never log tokens or full connection URLs.

## Testing rules

- Every indicator, concept and signal gate gets a unit test as it is added.
- `make test` must pass before reporting a phase complete.
- `make up` must reach all-healthy before reporting a phase complete.
- Fix failures in the implementation, not by weakening assertions.

## Dev hot-reload rule

In dev mode rely on hot reload. After any change: confirm the service restarted or reloaded (version stamp changed), run the tests, check the browser, and tell the user the URL and to press Ctrl+F5. For dependency or Dockerfile changes, run the rebuild command. Never report a change as finished before you verified it in the running container.
