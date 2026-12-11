# Market data feeds and automatic failover

The Go backend consumes raw XAUUSD ticks from a chain of real providers. The
candle builder subscribes to one **stable** tick stream; provider switches
happen behind it, so it never observes a channel close during a failover.

## Provider chain

`MARKET_DATA_PROVIDER=auto` (the default) builds this ordered chain:

| Priority | Provider | Role | Credentials |
|---|---|---|---|
| 1 | `oanda` | Live ticks (primary) — v20/practice pricing stream, `XAU_USD` | `OANDA_API_TOKEN` and `OANDA_ACCOUNT_ID` |
| 2 | `pyth` | Free backup ticks — Polymarket RTDS, topic `equity_prices`, symbol `XAUUSD` | none (public WebSocket) |
| 3 | `twelvedata` | WS quotes + REST `/quote` fallback, and **the history/backfill provider** | `TWELVEDATA_API_KEY` |

Providers without credentials are skipped with a warning. The keyless Pyth source
is always available; `MARKET_DATA_PROVIDER=public` is the keyless real-market
alternative (Swissquote XAU/USD quotes, Kraken PAXG/USD history) and uses no
synthetic prices. There is no simulated feed. `APP_ENV=production` requires real
feed credentials.

Explicit modes `MARKET_DATA_PROVIDER=public|keyless|oanda|pyth|twelvedata|finnhub|polygon|mt5`
still work and use exactly one provider (no cross-provider failover).

## Endpoints

* OANDA practice REST: `https://api-practice.oanda.com/v3`, live (with
  `OANDA_ENV=live`): `https://api.oanda.com/v3`. Pricing stream:
  `wss://stream-trading.oanda.com/v3/accounts/{accountID}/pricing/stream`.
  `OANDA_API_KEY` is accepted as a legacy alias of `OANDA_API_TOKEN`.
* Pyth/RTDS: `wss://ws-live-data.polymarket.com` (override with `PYTH_WS_URL`).
  Subscription frame (a `PING` text frame is sent every 5 seconds):
  ```json
  {"action":"subscribe","subscriptions":[{"topic":"equity_prices","type":"update","filters":"{\"symbol\":\"XAUUSD\"}"}]}
  ```
  Incoming frames are parsed defensively: both `{"payload":{"symbol","value"}}`
  and flat `{"symbol","price"}` shapes are accepted, timestamps may be seconds
  or milliseconds, and a two-sided quote is derived when only one price is
  present. Reconnects use exponential backoff and resubscribe automatically.
* Twelve Data history: `https://api.twelvedata.com/time_series?symbol=XAU/USD&interval=1min&apikey=...`
  (docs: https://twelvedata.com/docs). Quotes:
  `wss://ws.twelvedata.com/v1/quotes/price?apikey=...`. REST `/price` polling
  starts while the WebSocket is awaiting its first valid tick (including plans
  that allow the connection but not streaming) and stops after a valid stream
  tick arrives. Polling is spaced at 8 seconds and also obeys the shared REST
  limiter, so an exhausted quota is reported rather than bypassed.

## Twelve Data rate limits

The free tier allows **8 requests/minute and 800 requests/day**. A sliding
60-second window plus a UTC daily counter is enforced *inside* the provider for every REST call, including paginated
backfill. Requests block until a bucket token is available (`Wait`) or are
skipped (`Allow`) for opportunistic REST polling; once the daily budget is
exhausted, requests fail fast until the next UTC day. No code path can issue a
9th request in a 60-second window. Backfill batches pages through this limiter,
so a 30-day 1-minute history is fetched slowly but safely.

## Failover behaviour

* The active provider is watched continuously. A switch is triggered when the
  connection drops, the tick channel closes, or no tick has arrived for more
  than `FEED_STALE_SECONDS` (default 10).
* The next healthy provider in priority order is connected, subscribed and the
  pump is moved to it. The output channel is never closed on a switch, so the
  candle builder sees a continuous tick stream.
* Higher-priority providers are retried periodically with exponential backoff,
  but only after `FEED_MIN_ACTIVE_SECONDS` (default 30) on the current provider
  unless it is dead. This prevents flapping.
* OANDA failures, Pyth silence and Twelve Data WS failures all use the same
  path; Twelve Data remains available as a last live-tick fallback as well as
  the dedicated history provider.

## Environment variables

| Variable | Default | Meaning |
|---|---|---|
| `MARKET_DATA_PROVIDER` | `auto` | `auto` or an explicit provider name |
| `FEED_STALE_SECONDS` | `10` | No-tick timeout before failover (2–300) |
| `FEED_MIN_ACTIVE_SECONDS` | `30` | Minimum dwell time before probing a higher-priority source |
| `FEED_FAILOVER_ORDER` | `OANDA,PYTH,TWELVEDATA` | Priority order inside `auto` |
| `OANDA_API_TOKEN` / `OANDA_API_KEY` | empty | OANDA token (new / legacy alias) |
| `OANDA_ACCOUNT_ID` | empty | OANDA account for the pricing stream |
| `OANDA_ENV` | `practice` | `practice` or `live` REST host |
| `TWELVEDATA_API_KEY` / `TWELVE_DATA_API_KEY` | empty | Twelve Data key (new / legacy alias) |
| `PYTH_WS_URL` | public RTDS URL | Override the Pyth WebSocket endpoint |

## Verifying from logs and metrics

Every failover emits a warning with `from`, `to`, `reason` and `stale_after`:

```json
{"level":"WARN","msg":"feed failover: switched source","from":"oanda","to":"pyth","reason":"stale","stale_after":"10s"}
```

Startup also logs which sources were skipped and whether it degraded to
simulated. Prometheus exposes:

* `xau_feed_failovers_total{from,to,reason}` — cumulative switch counter;
* `xau_feed_last_tick_age_seconds` — age of the newest tick from the active
  source (consistently near `FEED_STALE_SECONDS` means all sources are stale);
* `feed_reconnects_total{provider}` — per-provider reconnect attempts;
* `ticks_total` — ticks forwarded from the active feed.

`GET /api/v1/settings` reports `marketDataProvider` as the **active** provider
name, so a dashboard shows reality during a failover. Check with:

```bash
curl -s http://localhost:8080/metrics | grep 'xau_feed'
curl -s http://localhost:8080/api/v1/settings | jq .marketDataProvider
```

`GET /health` also reports the active provider and status, last tick time,
last price, market-data reason, and loaded in-memory candle counts per
timeframe. At startup the backend logs whether `TWELVEDATA_API_KEY` is loaded;
it never logs the key value.
