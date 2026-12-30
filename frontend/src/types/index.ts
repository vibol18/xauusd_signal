/**
 * Canonical wire types — mirrors docs/ARCHITECTURE.md exactly (camelCase JSON).
 * The backend is the source of truth; these are display-side mirrors only.
 */

export const TIMEFRAMES = ['M1', 'M5', 'M15', 'M30', 'H1', 'H4', 'D1'] as const;
export type Timeframe = (typeof TIMEFRAMES)[number];

export const TIMEFRAME_SECONDS: Record<Timeframe, number> = {
  M1: 60,
  M5: 300,
  M15: 900,
  M30: 1800,
  H1: 3600,
  H4: 14400,
  D1: 86400,
};

export type Direction = 'BUY' | 'SELL';
export type SignalLevel = 'STRONG' | 'MEDIUM' | 'EARLY' | 'TREND';
export type SignalStatus = 'PENDING' | 'OPEN' | 'TP1' | 'TP2' | 'TP3' | 'SL' | 'CLOSED' | 'EXPIRED' | 'REJECTED';
export type SessionName = 'ASIA' | 'LONDON' | 'NEW_YORK' | 'LONDON_NY_OVERLAP' | 'UNKNOWN';
export type Impact = 'high' | 'medium' | 'low';

/** Candle.time is the OPEN time in Unix seconds. */
export interface Candle {
  symbol: string;
  timeframe: Timeframe;
  time: number;
  open: number;
  high: number;
  low: number;
  close: number;
  volume: number;
  closed: boolean;
}

export interface ConceptScore {
  concept: string;
  score: number;
  reason: string;
}

export interface MLResult {
  buy: number;
  sell: number;
  noTrade: number;
  modelVersion: string;
}

export interface Signal {
  id: string;
  symbol: string;
  direction: Direction;
  timeframe: Timeframe;
  time: number;
  entry: number;
  sl: number;
  tp1: number;
  tp2: number;
  tp3: number;
  rr: number;
  confidence: number;
  confluence: number;
  signalLevel: string; // STRONG, MEDIUM, EARLY, TREND
  session: SessionName;
  reasons: string[];
  whyNot: string[];
  breakdown: ConceptScore[];
  ml: MLResult;
  status: SignalStatus;
  outcomePips: number;
  isBacktest?: boolean;
  closedAt?: number;
}

export interface RuleRejectionCount {
  rule: string;
  count: number;
}

export interface NoTrade {
  id: string;
  symbol: string;
  timeframe: Timeframe;
  time: number;
  confluence: number;
  mlConfidence: number;
  reasons: string[];
  breakdown: ConceptScore[];
}

export interface Tick {
  symbol: string;
  time: number;
  bid: number;
  ask: number;
  volume?: number;
  /** Mid price, used by demo feeds that publish a single price. */
  price?: number;
}

export interface MarketStatus {
  symbol: string;
  price: number;
  bid: number;
  ask: number;
  source: string;
  crossCheckPrice: number;
  crossCheckSource: string;
  driftPct: number;
  verified: boolean;
  updatedAt: number;
  state: 'connecting' | 'live' | 'stale';
  healthy: boolean;
  reason?: string;
}

export interface EconomicEvent {
  id?: string;
  time: number;
  currency: string;
  impact: Impact;
  title: string;
  country?: string;
}

export interface EquityPoint {
  time: number;
  equity: number;
}

export interface WinLossPoint {
  time: number;
  pips: number;
  result: 'WIN' | 'LOSS' | 'BREAKEVEN';
}

export interface StatBucket {
  label: string;
  total: number;
  wins: number;
  losses: number;
  pips: number;
  winRate: number;
}

export interface ConceptPerformance {
  concept: string;
  total: number;
  wins: number;
  losses: number;
  winRate: number;
  avgPips: number;
}

export interface DirectionStats {
  trades: number;
  wins: number;
  losses: number;
  winRate: number;
  profitFactor: number;
  maxDrawdownPips: number;
  totalPips: number;
  avgRR: number;
}

export interface Stats {
  totalSignals: number;
  wins: number;
  losses: number;
  winRate: number;
  profitFactor: number;
  avgRR: number;
  maxDrawdownPct: number;
  maxDrawdownPips: number;
  totalPips: number;
  spreadSlippagePips: number;
  equityCurve: EquityPoint[];
  winLossHistory: WinLossPoint[];
  byDirection: Record<Direction, DirectionStats>;
  timeframeStats: StatBucket[];
  sessionStats: StatBucket[];
  conceptStats: ConceptPerformance[];
}

/** Public thresholds published by GET /api/v1/settings. */
export interface PublicSettings {
  version?: string;
  minConfluence: number;
  minMlConfidence: number;
  newsBlockMinutes: number;
  timeframes: Timeframe[];
  vapidPublicKey?: string;
}

export type AlertChannel = 'browserSound' | 'webPush' | 'telegram' | 'discord' | 'email';

/** Alert preferences are a browser-local concern (persisted in localStorage). */
export interface AlertPreferences {
  enabledTimeframes: Timeframe[];
  minConfidence: number;
  channels: Record<AlertChannel, boolean>;
}

/** Extended alert preferences including signal level and timeframe filters for notifications. */
export interface AlertPreferencesExtended extends AlertPreferences {
  signalLevels: SignalLevel[];
  enabledTimeframesForLevels: Record<SignalLevel, Timeframe[]>;
}

export interface AuthUser {
  email: string;
  role?: string;
}

export interface LoginResponse {
  token: string;
  expiresAt?: string;
  user?: AuthUser;
}

export interface BacktestRequest {
  days: number;
  timeframe: Timeframe;
  initialBalance: number;
  spreadPips?: number;
  slippagePips?: number;
  outOfSampleOnly?: boolean;
}

export interface BacktestDirectionSummary {
  trades: number;
  wins: number;
  losses: number;
  winRate: number;
  profitFactor: number;
  maxDrawdownPips: number;
  totalPips: number;
  netR: number;
}

export interface BacktestReport {
  days: number;
  timeframe: Timeframe;
  initialBalance: number;
  finalBalance: number;
  totalTrades: number;
  winRate: number;
  profitFactor: number;
  maxDrawdownPct: number;
  totalPips: number;
  spreadPips: number;
  slippagePips: number;
  outOfSample: boolean;
  trainEndTime: number;
  oosNote: string;
  byDirection: Record<Direction, BacktestDirectionSummary>;
  equityCurve: EquityPoint[];
}

export interface TrendBacktestRow {
  timeframe: string;
  source: string;
  bars: number;
  daysCovered: number;
  startUtc: string;
  endUtc: string;
  spreadPips: number;
  slippagePips: number;
  trades: number;
  wins: number;
  losses: number;
  winRate: number;
  profitPips: number;
  profitUsd: number;
  profitFactor: number;
  maxDrawdownPips: number;
  maxDrawdownPct: number;
}

export interface TrendBacktestResponse {
  days: number;
  spreadPips: number;
  slippagePips: number;
  persistedSignals?: number;
  results: TrendBacktestRow[];
}

export type WSMessage =
  | { type: 'tick'; data: Tick; ts: number }
  | { type: 'price'; data: MarketStatus; ts: number }
  | { type: 'candle'; data: Candle; ts: number }
  | { type: 'signal'; data: Signal; ts: number }
  | { type: 'noTrade'; data: NoTrade; ts: number }
  | { type: 'heartbeat'; data?: unknown; ts: number };

export interface SubscribeMessage {
  type: 'subscribe';
  timeframes: Timeframe[];
}

export type WSStatus = 'connecting' | 'open' | 'closed';
export type PageKey = 'dashboard' | 'signals' | 'performance' | 'settings' | 'concepts';

export const STATUS_LABEL: Record<SignalStatus, string> = {
  PENDING: 'Pending',
  OPEN: 'Active',
  TP1: 'TP1 hit',
  TP2: 'TP2 hit',
  TP3: 'TP3 hit',
  SL: 'SL hit',
  CLOSED: 'Closed',
  EXPIRED: 'Expired',
  REJECTED: 'Rejected',
};

export function statusLabel(status: SignalStatus): string {
  return STATUS_LABEL[status] ?? status;
}

/** Static Tailwind classes so the JIT compiler keeps them. */
export const STATUS_TONE: Record<SignalStatus, { text: string; chip: string; dot: string }> = {
  PENDING: {
    text: 'text-gold',
    chip: 'border-gold/40 bg-gold/10 text-gold',
    dot: 'bg-gold',
  },
  OPEN: {
    text: 'text-info',
    chip: 'border-info/40 bg-info/10 text-info',
    dot: 'bg-info',
  },
  TP1: {
    text: 'text-bull',
    chip: 'border-bull/40 bg-bull/10 text-bull',
    dot: 'bg-bull',
  },
  TP2: {
    text: 'text-bull',
    chip: 'border-bull/40 bg-bull/15 text-bull',
    dot: 'bg-bull',
  },
  TP3: {
    text: 'text-bull',
    chip: 'border-bull/50 bg-bull/20 text-bull',
    dot: 'bg-bull',
  },
  SL: {
    text: 'text-bear',
    chip: 'border-bear/40 bg-bear/10 text-bear',
    dot: 'bg-bear',
  },
  CLOSED: {
    text: 'text-muted',
    chip: 'border-line bg-elevated text-muted',
    dot: 'bg-muted',
  },
  EXPIRED: {
    text: 'text-muted',
    chip: 'border-line bg-elevated text-muted',
    dot: 'bg-muted',
  },
  REJECTED: {
    text: 'text-muted',
    chip: 'border-slate-600/70 bg-slate-700/40 text-slate-300',
    dot: 'bg-slate-400',
  },
};

export function directionTone(direction: Direction): { text: string; bg: string; border: string } {
  return direction === 'BUY'
    ? { text: 'text-bull', bg: 'bg-bull/10', border: 'border-bull/40' }
    : { text: 'text-bear', bg: 'bg-bear/10', border: 'border-bear/40' };
}

export function conceptLabel(concept: string): string {
  const parts = concept.split('.');
  const last = parts[parts.length - 1] ?? concept;
  return last.replace(/([a-z])([A-Z])/g, '$1 $2').replace(/^./, (c) => c.toUpperCase());
}
