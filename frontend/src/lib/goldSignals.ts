import type { LineData, UTCTimestamp, WhitespaceData } from 'lightweight-charts';
import type { Candle, ConceptScore, Direction, NoTrade, Signal, Timeframe } from '@/types';
import { TIMEFRAME_SECONDS } from '@/types';
import { computeRR } from '@/lib/format';

export type TrailPoint = LineData | WhitespaceData;

export interface TrailStopState {
  price: number;
  trend: 1 | -1;
}

export interface TrailBands {
  bull: TrailPoint[];
  bear: TrailPoint[];
  latest: TrailStopState | null;
}

export interface GoldChartSignal {
  id: string;
  timeframe: Timeframe;
  time: number;
  candleHigh: number;
  candleLow: number;
  direction: Direction;
  entry: number;
  tp1: number;
  tp2: number;
  tp3: number;
  sl: number;
  tp1RR: string;
  tp2RR: string;
  status: Signal['status'];
  signalLevel: string;
  confluence: number;
  confidence: number;
  reasons: string[];
}

export interface GoldRejectedMarker {
  id: string;
  timeframe: Timeframe;
  time: number;
  candleHigh: number;
  candleLow: number;
  bias: 'BUY' | 'SELL' | 'HOLD';
  confluence: number;
  mlConfidence: number;
  reasons: string[];
  breakdown: ConceptScore[];
}

export interface TrailFlipSignal {
  id: string;
  timeframe: Timeframe;
  time: number;
  candleHigh: number;
  candleLow: number;
  close: number;
  trailPrice: number;
  direction: Direction;
}

export interface GoldSignalsResult {
  trendMa: LineData[];
  trailBands: TrailBands;
  signals: GoldChartSignal[];
  trendSignals: TrailFlipSignal[];
  rejectedMarkers: GoldRejectedMarker[];
  latestSignal: GoldChartSignal | null;
}

export function computeEma(candles: Candle[], period: number): LineData[] {
  if (candles.length < period) return [];
  const k = 2 / (period + 1);
  let value = candles.slice(0, period).reduce((sum, c) => sum + c.close, 0) / period;
  const result: LineData[] = [{ time: candles[period - 1].time as UTCTimestamp, value }];
  for (let i = period; i < candles.length; i++) {
    value = (candles[i].close - value) * k + value;
    result.push({ time: candles[i].time as UTCTimestamp, value });
  }
  return result;
}

export function computeSteppedAtrTrail(
  candles: Candle[],
  period = 10,
  multiplier = 3.0,
  timeframe: Timeframe = 'M15',
): { bands: TrailBands; flips: TrailFlipSignal[] } {
  if (candles.length < period + 1) {
    return { bands: { bull: [], bear: [], latest: null }, flips: [] };
  }
  const hasUnclosedTail = candles[candles.length - 1]?.closed === false;
  const closedBoundaryIndex = hasUnclosedTail ? candles.length - 2 : candles.length - 1;
  let atr = 0;
  let prevClose = candles[0].close;
  let finalUpper = 0;
  let finalLower = 0;
  let trend: 1 | -1 = 1;
  const bull: TrailPoint[] = [];
  const bear: TrailPoint[] = [];
  const flips: TrailFlipSignal[] = [];
  let latest: TrailStopState | null = null;

  for (let i = 0; i < candles.length; i++) {
    const c = candles[i];
    const tr = Math.max(
      c.high - c.low,
      Math.abs(c.high - prevClose),
      Math.abs(c.low - prevClose),
    );
    atr = i === 0 ? tr : (atr * (period - 1) + tr) / period;
    const mid = (c.high + c.low) / 2;
    let upper = mid + multiplier * atr;
    let lower = mid - multiplier * atr;
    const prevTrend: 1 | -1 = trend;
    if (finalUpper && c.close > finalUpper) trend = 1;
    else if (finalLower && c.close < finalLower) trend = -1;
    if (trend === 1 && lower < finalLower) lower = finalLower;
    if (trend === -1 && upper > finalUpper) upper = finalUpper;
    finalUpper = upper;
    finalLower = lower;

    const t = c.time as UTCTimestamp;
    const stop = trend === 1 ? lower : upper;
    if (trend === 1) {
      bull.push({ time: t, value: lower });
      bear.push({ time: t });
    } else {
      bull.push({ time: t });
      bear.push({ time: t, value: upper });
    }

    const isClosedCandle = i <= closedBoundaryIndex && c.closed !== false;
    if (isClosedCandle && i >= period && trend !== prevTrend) {
      const direction: Direction = trend === 1 ? 'BUY' : 'SELL';
      flips.push({
        id: `trail-${timeframe}-${c.time}-${direction}`,
        timeframe,
        time: c.time,
        candleHigh: c.high,
        candleLow: c.low,
        close: c.close,
        trailPrice: stop,
        direction,
      });
    }

    latest = { price: stop, trend };
    prevClose = c.close;
  }

  return { bands: { bull, bear, latest }, flips };
}

function toChartSignal(s: Signal, candle?: Candle): GoldChartSignal {
  const tp1Val = s.rr > 0 ? s.rr : computeRR(s.entry, s.sl, s.tp1);
  const tp2Val = computeRR(s.entry, s.sl, s.tp2);
  return {
    id: s.id,
    timeframe: s.timeframe,
    time: candle ? candle.time : s.time,
    candleHigh: candle ? candle.high : s.entry,
    candleLow: candle ? candle.low : s.entry,
    direction: s.direction,
    entry: s.entry,
    tp1: s.tp1,
    tp2: s.tp2,
    tp3: s.tp3,
    sl: s.sl,
    tp1RR: `1:${tp1Val.toFixed(1)}`,
    tp2RR: `1:${tp2Val.toFixed(1)}`,
    status: s.status,
    signalLevel: s.signalLevel,
    confluence: s.confluence,
    confidence: s.confidence,
    reasons: s.reasons,
  };
}

function closedCandleMap(candles: Candle[]): { closedMap: Map<number, Candle>; lastClosedTime: number } {
  const closedMap = new Map<number, Candle>();
  if (!candles.length) return { closedMap, lastClosedTime: 0 };
  const limit = candles[candles.length - 1].closed === false ? candles.length - 1 : candles.length;
  let lastClosedTime = 0;
  for (let i = 0; i < limit; i++) {
    const c = candles[i];
    if (c.closed === false) continue;
    closedMap.set(c.time, c);
    if (c.time > lastClosedTime) lastClosedTime = c.time;
  }
  return { closedMap, lastClosedTime };
}

function resolveClosedCandle(
  closedMap: Map<number, Candle>,
  lastClosedTime: number,
  rawTime: number,
  step: number,
): Candle | null {
  const exact = closedMap.get(rawTime);
  if (exact && exact.time <= lastClosedTime) return exact;
  const snapped = Math.floor(rawTime / step) * step;
  if (snapped <= lastClosedTime) {
    const snappedCandle = closedMap.get(snapped);
    if (snappedCandle) return snappedCandle;
  }
  for (const c of closedMap.values()) {
    if (rawTime >= c.time && rawTime < c.time + step && c.time <= lastClosedTime) {
      return c;
    }
  }
  return null;
}

/**
 * Closed-candle-only BUY/SELL markers mapped symmetrically from backend signals.
 * Never attaches a marker to an unclosed forming candle (zero repainting).
 */
export function buildTradeMarkers(
  candles: Candle[],
  timeframe: Timeframe,
  backendSignals: Signal[] = [],
): GoldChartSignal[] {
  const { closedMap, lastClosedTime } = closedCandleMap(candles);
  if (!closedMap.size) return [];
  const step = TIMEFRAME_SECONDS[timeframe];
  const seenIds = new Set<string>();
  const out: GoldChartSignal[] = [];

  for (const s of backendSignals) {
    if (s.timeframe !== timeframe || s.status === 'REJECTED' || s.signalLevel === 'TREND') continue;
    if (s.direction !== 'BUY' && s.direction !== 'SELL') continue;
    if (seenIds.has(s.id)) continue;
    const candle = resolveClosedCandle(closedMap, lastClosedTime, s.time, step);
    if (!candle) continue;
    seenIds.add(s.id);
    out.push(toChartSignal(s, candle));
  }

  return out.sort((a, b) => a.time - b.time);
}

/**
 * Closed-candle-only rejected setup markers derived from backend no-trade records.
 */
export function buildRejectedMarkers(
  candles: Candle[],
  timeframe: Timeframe,
  noTrades: NoTrade[] = [],
): GoldRejectedMarker[] {
  const { closedMap, lastClosedTime } = closedCandleMap(candles);
  if (!closedMap.size) return [];
  const step = TIMEFRAME_SECONDS[timeframe];
  const byCandleTime = new Map<number, GoldRejectedMarker>();

  for (const nt of noTrades) {
    if (nt.timeframe !== timeframe) continue;
    const candle = resolveClosedCandle(closedMap, lastClosedTime, nt.time, step);
    if (!candle || byCandleTime.has(candle.time)) continue;
    const bias: GoldRejectedMarker['bias'] = nt.confluence > 0 ? 'BUY' : nt.confluence < 0 ? 'SELL' : 'HOLD';
    byCandleTime.set(candle.time, {
      id: nt.id,
      timeframe: nt.timeframe,
      time: candle.time,
      candleHigh: candle.high,
      candleLow: candle.low,
      bias,
      confluence: nt.confluence,
      mlConfidence: nt.mlConfidence,
      reasons: nt.reasons,
      breakdown: nt.breakdown,
    });
  }

  return Array.from(byCandleTime.values()).sort((a, b) => a.time - b.time);
}

/**
 * Single source of truth for chart signal overlays: uses ONLY verified backend
 * signals and rejected setups from DB/WebSocket on closed candles.
 */
export function calculateSignals(
  candles: Candle[],
  timeframe: Timeframe,
  backendSignals: Signal[] = [],
  noTrades: NoTrade[] = [],
  selectedSignalId: string | null = null,
): GoldSignalsResult {
  const trendMa = computeEma(candles, 21);
  const { bands: trailBands, flips: trendSignals } = computeSteppedAtrTrail(candles, 10, 3.0, timeframe);
  const chartSignals = buildTradeMarkers(candles, timeframe, backendSignals);
  const rejectedMarkers = buildRejectedMarkers(candles, timeframe, noTrades);

  const selectedBackend = selectedSignalId
    ? backendSignals.find((s) => s.id === selectedSignalId && s.status !== 'REJECTED' && s.signalLevel !== 'TREND')
    : null;
  const latestBackendForTf = backendSignals
    .filter((s) => s.timeframe === timeframe && s.status !== 'REJECTED' && s.signalLevel !== 'TREND')
    .sort((a, b) => b.time - a.time)[0] ?? null;

  const chosen = selectedBackend ?? latestBackendForTf ?? null;
  const latestSignal = chosen ? toChartSignal(chosen) : null;

  return {
    trendMa,
    trailBands,
    signals: chartSignals,
    trendSignals,
    rejectedMarkers,
    latestSignal,
  };
}
