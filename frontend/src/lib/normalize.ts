import {
  TIMEFRAMES,
  type BacktestDirectionSummary,
  type BacktestReport,
  type Candle,
  type ConceptPerformance,
  type ConceptScore,
  type Direction,
  type DirectionStats,
  type EconomicEvent,
  type EquityPoint,
  type Impact,
  type MarketStatus,
  type MLResult,
  type NoTrade,
  type PublicSettings,
  type SessionName,
  type Signal,
  type SignalStatus,
  type StatBucket,
  type Stats,
  type Tick,
  type Timeframe,
  type WinLossPoint,
} from '@/types';

type Obj = Record<string, unknown>;

export function isObj(value: unknown): value is Obj {
  return typeof value === 'object' && value !== null && !Array.isArray(value);
}

export function num(value: unknown, fallback = 0): number {
  if (typeof value === 'number' && Number.isFinite(value)) return value;
  if (typeof value === 'string' && value.trim() !== '') {
    const parsed = Number(value);
    if (Number.isFinite(parsed)) return parsed;
  }
  return fallback;
}

export function str(value: unknown, fallback = ''): string {
  return typeof value === 'string' ? value : fallback;
}

function bool(value: unknown, fallback = false): boolean {
  return typeof value === 'boolean' ? value : fallback;
}

function objects(value: unknown): Obj[] {
  return Array.isArray(value) ? value.filter(isObj) : [];
}

function strings(value: unknown): string[] {
  return Array.isArray(value) ? value.filter((v): v is string => typeof v === 'string') : [];
}

/** Backend timestamps are Unix seconds; tolerate millisecond payloads too. */
export function unixSeconds(value: unknown): number {
  const raw = num(value);
  if (raw <= 0) return 0;
  return raw > 1e12 ? Math.floor(raw / 1000) : Math.floor(raw);
}

export function timeframeOf(value: unknown, fallback: Timeframe = 'M15'): Timeframe {
  const tf = str(value).toUpperCase();
  return (TIMEFRAMES as readonly string[]).includes(tf) ? (tf as Timeframe) : fallback;
}

function directionOf(value: unknown): Direction {
  return str(value).toUpperCase() === 'SELL' ? 'SELL' : 'BUY';
}

function statusOf(value: unknown): SignalStatus {
  const status = str(value).toUpperCase();
  const valid: SignalStatus[] = ['PENDING', 'OPEN', 'TP1', 'TP2', 'TP3', 'SL', 'CLOSED', 'EXPIRED', 'REJECTED'];
  return valid.includes(status as SignalStatus) ? (status as SignalStatus) : 'OPEN';
}

function sessionForUnix(unixSec: number): SessionName {
  if (!unixSec) return 'UNKNOWN';
  const hour = new Date(unixSec * 1000).getUTCHours();
  if (hour >= 12 && hour < 16) return 'LONDON_NY_OVERLAP';
  if (hour >= 7 && hour < 12) return 'LONDON';
  if (hour >= 16 && hour < 21) return 'NEW_YORK';
  return 'ASIA';
}

function sessionOf(value: unknown, unixSec = 0): SessionName {
  const session = str(value).toUpperCase().replace(/[-\s]+/g, '_');
  const valid: SessionName[] = ['ASIA', 'LONDON', 'NEW_YORK', 'LONDON_NY_OVERLAP'];
  if (valid.includes(session as SessionName)) return session as SessionName;
  return sessionForUnix(unixSec);
}

function impactOf(value: unknown): Impact {
  const impact = str(value).toLowerCase();
  return impact === 'high' || impact === 'medium' || impact === 'low' ? impact : 'low';
}

export function normalizeCandle(value: unknown): Candle | null {
  if (!isObj(value)) return null;
  const time = unixSeconds(value.time);
  if (!time) return null;
  const open = num(value.open);
  return {
    symbol: str(value.symbol, 'XAUUSD'),
    timeframe: timeframeOf(value.timeframe),
    time,
    open,
    high: Math.max(open, num(value.high, open), num(value.low, open)),
    low: Math.min(open, num(value.low, open), num(value.high, open)),
    close: num(value.close, open),
    volume: num(value.volume),
    closed: bool(value.closed, true),
  };
}

export function normalizeConcept(value: unknown): ConceptScore | null {
  if (!isObj(value)) return null;
  return {
    concept: str(value.concept ?? value.key ?? value.name),
    score: num(value.score),
    reason: str(value.reason ?? value.detail),
  };
}

function concepts(value: unknown): ConceptScore[] {
  return objects(value).map(normalizeConcept).filter((c): c is ConceptScore => c !== null);
}

function normalizeML(value: unknown): MLResult {
  const ml = isObj(value) ? value : {};
  return {
    buy: num(ml.buy),
    sell: num(ml.sell),
    noTrade: num(ml.noTrade ?? ml.no_trade),
    modelVersion: str(ml.modelVersion ?? ml.model_version, 'unknown'),
  };
}

export function normalizeSignal(value: unknown): Signal | null {
  if (!isObj(value)) return null;
  const time = unixSeconds(value.time ?? value.createdAt ?? value.created_at);
  if (!time) return null;
  const direction = directionOf(value.direction);
  const entry = num(value.entry);
  return {
    id: str(value.id) || `signal-${time}-${direction}`,
    symbol: str(value.symbol, 'XAUUSD'),
    direction,
    timeframe: timeframeOf(value.timeframe),
    time,
    entry,
    sl: num(value.sl, entry),
    tp1: num(value.tp1, entry),
    tp2: num(value.tp2, entry),
    tp3: num(value.tp3, entry),
    rr: num(value.rr),
    confidence: num(value.confidence),
    confluence: num(value.confluence),
    signalLevel: str(value.signalLevel ?? value.signal_level, ''),
    session: sessionOf(value.session, time),
    reasons: strings(value.reasons ?? value.why),
    whyNot: strings(value.whyNot ?? value.why_not),
    breakdown: concepts(value.breakdown),
    ml: normalizeML(value.ml),
    status: statusOf(value.status),
    outcomePips: num(value.outcomePips ?? value.outcome_pips),
    isBacktest: Boolean(value.isBacktest ?? value.is_backtest),
    closedAt: unixSeconds(value.closedAt ?? value.closed_at) || undefined,
  };
}

export function normalizeNoTrade(value: unknown): NoTrade | null {
  if (!isObj(value)) return null;
  const time = unixSeconds(value.time ?? value.createdAt ?? value.created_at);
  if (!time) return null;
  return {
    id: str(value.id) || `no-trade-${time}`,
    symbol: str(value.symbol, 'XAUUSD'),
    timeframe: timeframeOf(value.timeframe),
    time,
    confluence: num(value.confluence),
    mlConfidence: num(value.mlConfidence ?? value.ml_confidence),
    reasons: strings(value.reasons ?? value.whyNot ?? value.why_not),
    breakdown: concepts(value.breakdown),
  };
}

export function normalizeEvent(value: unknown): EconomicEvent | null {
  if (!isObj(value)) return null;
  const time = unixSeconds(value.time ?? value.timestamp);
  if (!time) return null;
  return {
    id: str(value.id) || undefined,
    time,
    currency: str(value.currency, 'USD'),
    impact: impactOf(value.impact),
    title: str(value.title, 'Economic event'),
    country: str(value.country) || undefined,
  };
}

export function normalizeTick(value: unknown): Tick | null {
  if (!isObj(value)) return null;
  const price = num(value.price ?? value.mid ?? value.last ?? value.close);
  const bid = num(value.bid, price);
  const ask = num(value.ask, price);
  const time = unixSeconds(value.time ?? value.timestamp);
  if (!time || (!price && !bid && !ask)) return null;
  const tick: Tick = {
    symbol: str(value.symbol, 'XAUUSD'),
    time,
    bid,
    ask,
  };
  if (price) tick.price = price;
  if (value.volume !== undefined) tick.volume = num(value.volume);
  return tick;
}

export function normalizeMarketStatus(value: unknown): MarketStatus | null {
  if (!isObj(value)) return null;
  const rawState = str(value.state).toLowerCase();
  const state: MarketStatus['state'] =
    rawState === 'live' || rawState === 'stale' ? rawState : 'connecting';
  return {
    symbol: str(value.symbol, 'XAUUSD'),
    price: num(value.price),
    bid: num(value.bid),
    ask: num(value.ask),
    source: str(value.source),
    crossCheckPrice: num(value.crossCheckPrice),
    crossCheckSource: str(value.crossCheckSource),
    driftPct: num(value.driftPct),
    verified: value.verified === true,
    updatedAt: unixSeconds(value.updatedAt),
    state,
    healthy: value.healthy === true && state === 'live',
    reason: str(value.reason) || undefined,
  };
}

function percent(value: unknown, fallback = 0): number {
  const n = num(value, fallback);
  return n > 0 && n <= 1 ? n * 100 : n;
}

function bucketFrom(value: unknown, fallbackLabel = ''): StatBucket | null {
  if (!isObj(value)) return null;
  const total = num(value.total ?? value.count ?? value.signals);
  const wins = num(value.wins ?? value.winCount ?? value.win_count);
  const losses = num(value.losses ?? value.lossCount ?? value.loss_count);
  return {
    label: str(value.label ?? value.timeframe ?? value.session ?? value.name, fallbackLabel),
    total,
    wins,
    losses,
    pips: num(value.pips ?? value.totalPips ?? value.total_pips),
    winRate: percent(value.winRate ?? value.win_rate, total ? (wins / total) * 100 : 0),
  };
}

function buckets(value: unknown): StatBucket[] {
  const list = objects(value).map((v) => bucketFrom(v)).filter((b): b is StatBucket => b !== null);
  if (list.length) return list;
  if (isObj(value)) {
    return Object.entries(value)
      .map(([key, item]) => bucketFrom(item, key))
      .filter((b): b is StatBucket => b !== null);
  }
  return [];
}

function conceptStats(value: unknown): ConceptPerformance[] {
  const list = objects(value)
    .map((item) => {
      if (!isObj(item)) return null;
      const concept = str(item.concept ?? item.name ?? item.key);
      if (!concept) return null;
      const total = num(item.total ?? item.count ?? item.signals);
      const wins = num(item.wins ?? item.winCount ?? item.win_count);
      return {
        concept,
        total,
        wins,
        losses: num(item.losses ?? item.lossCount ?? item.loss_count),
        winRate: percent(item.winRate ?? item.win_rate, total ? (wins / total) * 100 : 0),
        avgPips: num(item.avgPips ?? item.avg_pips ?? item.averagePips),
      } satisfies ConceptPerformance;
    })
    .filter((c): c is ConceptPerformance => c !== null);
  if (list.length) return list;
  if (isObj(value)) {
    return Object.entries(value)
      .map(([key, item]) => {
        const total = isObj(item) ? num(item.total ?? item.count ?? item.signals) : 0;
        const wins = isObj(item) ? num(item.wins ?? item.winCount ?? item.win_count) : 0;
        return {
          concept: key,
          total,
          wins,
          losses: isObj(item) ? num(item.losses ?? item.lossCount ?? item.loss_count) : 0,
          winRate: percent(isObj(item) ? item.winRate ?? item.win_rate : 0, total ? (wins / total) * 100 : 0),
          avgPips: isObj(item) ? num(item.avgPips ?? item.avg_pips ?? item.averagePips) : 0,
        } satisfies ConceptPerformance;
      })
      .filter((c) => c.concept !== '');
  }
  return [];
}

function equityCurve(value: unknown): EquityPoint[] {
  return objects(value)
    .map((item) => ({ time: unixSeconds(item.time ?? item.t ?? item.timestamp), equity: num(item.equity ?? item.balance ?? item.value) }))
    .filter((p) => p.time > 0);
}

function winLossHistory(value: unknown): WinLossPoint[] {
  return objects(value)
    .map((item) => {
      const pips = num(item.pips ?? item.outcomePips ?? item.outcome_pips);
      const rawResult = str(item.result ?? item.outcome).toUpperCase();
      const result: WinLossPoint['result'] = rawResult === 'LOSS' || pips < 0 ? 'LOSS' : rawResult === 'WIN' || pips > 0 ? 'WIN' : 'BREAKEVEN';
      return { time: unixSeconds(item.time ?? item.t ?? item.timestamp), pips, result };
    })
    .filter((p) => p.time > 0);
}

function directionStatsFrom(value: unknown): DirectionStats {
  const o = isObj(value) ? value : {};
  const trades = num(o.trades ?? o.total ?? o.signals);
  const wins = num(o.wins);
  return {
    trades,
    wins,
    losses: num(o.losses),
    winRate: percent(o.winRate ?? o.win_rate, trades ? (wins / trades) * 100 : 0),
    profitFactor: num(o.profitFactor ?? o.profit_factor),
    maxDrawdownPips: num(o.maxDrawdownPips ?? o.max_drawdown_pips),
    totalPips: num(o.totalPips ?? o.total_pips),
    avgRR: num(o.avgRR ?? o.avg_rr),
  };
}

export function normalizeStats(value: unknown): Stats {
  const root = isObj(value) ? value : {};
  const summary = isObj(root.summary) ? root.summary : root;
  const totalSignals = num(summary.totalSignals ?? summary.total_signals ?? summary.total ?? summary.trades);
  const wins = num(summary.wins ?? summary.winCount ?? summary.win_count);
  const losses = num(summary.losses ?? summary.lossCount ?? summary.loss_count);
  const rawByDir = isObj(root.byDirection) ? root.byDirection : isObj(summary.byDirection) ? summary.byDirection : {};
  const maxDdPips = num(summary.maxDrawdownPips ?? summary.max_drawdown_pips ?? summary.maxDrawdown);
  return {
    totalSignals,
    wins,
    losses,
    winRate: percent(summary.winRate ?? summary.win_rate, totalSignals ? (wins / totalSignals) * 100 : 0),
    profitFactor: num(summary.profitFactor ?? summary.profit_factor),
    avgRR: num(summary.avgRR ?? summary.avg_rr ?? summary.averageRR),
    maxDrawdownPct: percent(summary.maxDrawdownPct ?? summary.max_drawdown_pct),
    maxDrawdownPips: maxDdPips,
    totalPips: num(summary.totalPips ?? summary.total_pips),
    spreadSlippagePips: num(summary.spreadSlippagePips ?? summary.spread_slippage_pips, 35),
    equityCurve: equityCurve(root.equityCurve ?? root.equity ?? root.curve ?? summary.equityCurve),
    winLossHistory: winLossHistory(root.winLossHistory ?? root.history ?? root.results ?? summary.winLossHistory),
    byDirection: {
      BUY: directionStatsFrom(rawByDir.BUY),
      SELL: directionStatsFrom(rawByDir.SELL),
    },
    timeframeStats: buckets(root.timeframeStats ?? root.byTimeframe ?? root.timeframes ?? summary.timeframeStats),
    sessionStats: buckets(root.sessionStats ?? root.bySession ?? root.sessions ?? summary.sessionStats),
    conceptStats: conceptStats(root.conceptStats ?? root.byConcept ?? root.concepts ?? summary.conceptStats),
  };
}

export function normalizeSettings(value: unknown): PublicSettings {
  const root = isObj(value) ? value : {};
  const thresholds = isObj(root.thresholds) ? root.thresholds : root;
  const timeframes = strings(root.timeframes ?? root.enabledTimeframes).map((tf) => timeframeOf(tf, 'M15'));
  const vapid = str(root.vapidPublicKey ?? root.webPushVapidPublic ?? root.webPushVapidPublicKey ?? root.vapid);
  const settings: PublicSettings = {
    minConfluence: num(thresholds.minConfluence ?? thresholds.min_confluence, 70),
    minMlConfidence: num(thresholds.minMlConfidence ?? thresholds.min_ml_confidence, 65),
    newsBlockMinutes: num(thresholds.newsBlockMinutes ?? thresholds.news_block_minutes, 30),
    timeframes: timeframes.length ? Array.from(new Set(timeframes)) : [...TIMEFRAMES],
  };
  const version = str(root.version);
  if (version) settings.version = version;
  if (vapid) settings.vapidPublicKey = vapid;
  return settings;
}

function btDir(value: unknown): BacktestDirectionSummary {
  const o = isObj(value) ? value : {};
  return {
    trades: num(o.trades),
    wins: num(o.wins),
    losses: num(o.losses),
    winRate: percent(o.winRate ?? o.win_rate),
    profitFactor: num(o.profitFactor ?? o.profit_factor),
    maxDrawdownPips: num(o.maxDrawdownPips ?? o.max_drawdown_pips),
    totalPips: num(o.totalPips ?? o.total_pips),
    netR: num(o.netR ?? o.net_r),
  };
}

export function normalizeBacktest(value: unknown, request: { days: number; timeframe: Timeframe; initialBalance: number }): BacktestReport {
  const root = isObj(value) ? value : {};
  const summary = isObj(root.summary) ? root.summary : root;
  const rawByDir = isObj(root.byDirection) ? root.byDirection : {};
  return {
    days: request.days,
    timeframe: request.timeframe,
    initialBalance: request.initialBalance,
    finalBalance: num(summary.finalBalance ?? summary.final_balance ?? summary.equity ?? request.initialBalance),
    totalTrades: num(summary.totalTrades ?? summary.total_trades ?? summary.trades),
    winRate: percent(summary.winRate ?? summary.win_rate),
    profitFactor: num(summary.profitFactor ?? summary.profit_factor),
    maxDrawdownPct: percent(summary.maxDrawdownPct ?? summary.max_drawdown_pct ?? summary.maxDrawdown),
    totalPips: num(summary.totalPips ?? summary.total_pips),
    spreadPips: num(root.spreadPips ?? summary.spreadPips, 30),
    slippagePips: num(root.slippagePips ?? summary.slippagePips, 5),
    outOfSample: bool(root.outOfSample, true),
    trainEndTime: unixSeconds(root.trainEndTime),
    oosNote: str(root.oosNote),
    byDirection: {
      BUY: btDir(rawByDir.BUY),
      SELL: btDir(rawByDir.SELL),
    },
    equityCurve: equityCurve(root.equityCurve ?? root.equity ?? root.curve),
  };
}
