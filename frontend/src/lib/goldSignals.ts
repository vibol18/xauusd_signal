import type { LineData, UTCTimestamp, WhitespaceData } from 'lightweight-charts';
import type { Candle, Direction, Signal, Timeframe } from '@/types';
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

export interface GoldSignalsResult {
  trendMa: LineData[];
  trailBands: TrailBands;
  signals: GoldChartSignal[];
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
): { bands: TrailBands } {
  if (candles.length < period + 1) {
    return { bands: { bull: [], bear: [], latest: null } };
  }
  let atr = 0;
  let prevClose = candles[0].close;
  let finalUpper = 0;
  let finalLower = 0;
  let trend: 1 | -1 = 1;
  const bull: TrailPoint[] = [];
  const bear: TrailPoint[] = [];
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
    latest = { price: stop, trend };
    prevClose = c.close;
  }

  return { bands: { bull, bear, latest } };
}

function toChartSignal(s: Signal, timeOverride?: number): GoldChartSignal {
  const tp1Val = s.rr > 0 ? s.rr : computeRR(s.entry, s.sl, s.tp1);
  const tp2Val = computeRR(s.entry, s.sl, s.tp2);
  return {
    id: s.id,
    timeframe: s.timeframe,
    time: timeOverride ?? s.time,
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

/**
 * Single source of truth for chart signal overlays: uses ONLY verified backend
 * signals from DB/WebSocket (never generates client-side BUY/SELL triggers).
 */
export function calculateSignals(
  candles: Candle[],
  timeframe: Timeframe,
  backendSignals: Signal[] = [],
  selectedSignalId: string | null = null,
): GoldSignalsResult {
  const trendMa = computeEma(candles, 21);
  const { bands: trailBands } = computeSteppedAtrTrail(candles, 10, 3.0);

  const closedCount = candles.length > 0 && candles[candles.length - 1].closed === false
    ? candles.length - 1
    : candles.length;
  const step = TIMEFRAME_SECONDS[timeframe];
  const lastClosedTime = closedCount > 0 ? candles[closedCount - 1].time : 0;
  const candleTimes = new Set(candles.slice(0, closedCount).map((c) => c.time));

  const chartSignals: GoldChartSignal[] = backendSignals
    .filter((s) => s.timeframe === timeframe && s.time <= lastClosedTime)
    .map((s) => {
      const snapped = Math.floor(s.time / step) * step;
      return toChartSignal(s, candleTimes.has(snapped) ? snapped : s.time);
    })
    .sort((a, b) => a.time - b.time);

  const selectedBackend = selectedSignalId
    ? backendSignals.find((s) => s.id === selectedSignalId)
    : null;
  const latestBackendForTf = backendSignals
    .filter((s) => s.timeframe === timeframe)
    .sort((a, b) => b.time - a.time)[0] ?? null;

  const chosen = selectedBackend ?? latestBackendForTf ?? null;
  const latestSignal = chosen ? toChartSignal(chosen) : null;

  return {
    trendMa,
    trailBands,
    signals: chartSignals,
    latestSignal,
  };
}
