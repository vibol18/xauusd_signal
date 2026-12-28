import type { LineData, UTCTimestamp, WhitespaceData } from 'lightweight-charts';
import type { Candle, Direction, Signal, Timeframe } from '@/types';
import { TIMEFRAME_SECONDS } from '@/types';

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
  riskReward: string;
  rrValue: number;
  source: 'engine' | 'structure';
  status?: string;
  signalLevel?: string;
  confluence?: number;
  reasons?: string[];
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
): { bands: TrailBands; trendSeries: Array<{ time: number; trend: 1 | -1; stop: number; atr: number }> } {
  if (candles.length < period + 1) {
    return { bands: { bull: [], bear: [], latest: null }, trendSeries: [] };
  }
  let atr = 0;
  let prevClose = candles[0].close;
  let finalUpper = 0;
  let finalLower = 0;
  let trend: 1 | -1 = 1;
  const bull: TrailPoint[] = [];
  const bear: TrailPoint[] = [];
  const trendSeries: Array<{ time: number; trend: 1 | -1; stop: number; atr: number }> = [];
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
    trendSeries.push({ time: c.time, trend, stop, atr });
    prevClose = c.close;
  }

  return { bands: { bull, bear, latest }, trendSeries };
}

function roundPrice(v: number): number {
  return Math.round(v * 100) / 100;
}

function formatRiskReward(entry: number, sl: number, target: number): { label: string; value: number } {
  const risk = Math.abs(entry - sl);
  if (risk <= 1e-6) return { label: '1:0.0', value: 0 };
  const ratio = Math.abs(target - entry) / risk;
  const rounded = Math.round(ratio * 10) / 10;
  return { label: `1:${rounded.toFixed(1)}`, value: rounded };
}

function swingStopPrice(candles: Candle[], endIdx: number, direction: Direction, atr: number, fallbackStop: number): number {
  const start = Math.max(0, endIdx - 12);
  let swing = candles[endIdx][direction === 'BUY' ? 'low' : 'high'];
  for (let k = start; k <= endIdx; k++) {
    swing = direction === 'BUY'
      ? Math.min(swing, candles[k].low)
      : Math.max(swing, candles[k].high);
  }
  const buffer = 0.25 * atr;
  const structSl = direction === 'BUY' ? swing - buffer : swing + buffer;
  // Blend structure swing and ATR trail while enforcing minimum 0.8*ATR and maximum 3.0*ATR risk.
  const entry = candles[endIdx].close;
  const candidate = direction === 'BUY' ? Math.max(structSl, fallbackStop) : Math.min(structSl, fallbackStop);
  const rawRisk = Math.abs(entry - candidate);
  const risk = Math.max(0.8 * atr, Math.min(rawRisk, 3.0 * atr));
  return direction === 'BUY' ? entry - risk : entry + risk;
}

/**
 * Derive closed-candle BUY/SELL triggers and dynamic ATR/structure TP1, TP2, SL, R:R
 * from real candle data, merged with persisted backend AI signals when present.
 */
export function calculateSignals(
  candles: Candle[],
  timeframe: Timeframe,
  backendSignals: Signal[] = [],
  selectedSignalId: string | null = null,
): GoldSignalsResult {
  const trendMa = computeEma(candles, 21);
  const { bands: trailBands, trendSeries } = computeSteppedAtrTrail(candles, 10, 3.0);

  const emaByTime = new Map<number, number>();
  for (const pt of trendMa) {
    emaByTime.set(Number(pt.time), pt.value);
  }

  // Only scan closed candles (strictly no repainting on the live forming bar).
  const closedCount = candles.length > 0 && candles[candles.length - 1].closed === false
    ? candles.length - 1
    : candles.length;

  const indicatorSignals: GoldChartSignal[] = [];
  for (let i = 21; i < closedCount; i++) {
    const prev = trendSeries[i - 1];
    const curr = trendSeries[i];
    if (!prev || !curr || prev.trend === curr.trend) continue;

    const candle = candles[i];
    const ma = emaByTime.get(candle.time);
    const direction: Direction = curr.trend === 1 ? 'BUY' : 'SELL';
    // Symmetric trend alignment check against EMA21.
    if (ma !== undefined) {
      if (direction === 'BUY' && candle.close < ma - 0.5 * curr.atr) continue;
      if (direction === 'SELL' && candle.close > ma + 0.5 * curr.atr) continue;
    }

    const entry = roundPrice(candle.close);
    const sl = roundPrice(swingStopPrice(candles, i, direction, Math.max(curr.atr, 0.5), curr.stop));
    const risk = Math.max(0.5, Math.abs(entry - sl));
    const sign = direction === 'BUY' ? 1 : -1;
    const tp1 = roundPrice(entry + sign * risk * 1.2);
    const tp2 = roundPrice(entry + sign * risk * 2.4);
    const tp3 = roundPrice(entry + sign * risk * 3.6);
    const rr = formatRiskReward(entry, sl, tp2);

    indicatorSignals.push({
      id: `struct-${timeframe}-${candle.time}-${direction}`,
      timeframe,
      time: candle.time,
      direction,
      entry,
      tp1,
      tp2,
      tp3,
      sl,
      riskReward: rr.label,
      rrValue: rr.value,
      source: 'structure',
      status: i === closedCount - 1 ? 'OPEN' : 'HISTORICAL',
      reasons: [
        `${direction} ATR trail flip on closed ${timeframe} candle (${roundPrice(curr.stop).toFixed(2)})`,
        ma !== undefined ? `Close ${entry.toFixed(2)} ${direction === 'BUY' ? 'above' : 'below'} EMA21 ${ma.toFixed(2)}` : 'ATR structure alignment',
      ],
    });
  }

  const step = TIMEFRAME_SECONDS[timeframe];
  const lastClosedTime = closedCount > 0 ? candles[closedCount - 1].time : 0;
  const candleTimes = new Set(candles.slice(0, closedCount).map((c) => c.time));

  const engineChartSignals: GoldChartSignal[] = backendSignals
    .filter((s) => s.timeframe === timeframe && s.time <= lastClosedTime)
    .map((s) => {
      const snapped = Math.floor(s.time / step) * step;
      const rrTarget = s.tp2 && s.tp2 !== s.tp1 ? s.tp2 : s.tp1;
      const rr = formatRiskReward(s.entry, s.sl, rrTarget);
      const rrVal = s.rr > 0 && rrTarget === s.tp1 ? s.rr : rr.value;
      return {
        id: s.id,
        timeframe: s.timeframe,
        time: candleTimes.has(snapped) ? snapped : s.time,
        direction: s.direction,
        entry: roundPrice(s.entry),
        tp1: roundPrice(s.tp1),
        tp2: roundPrice(s.tp2),
        tp3: roundPrice(s.tp3),
        sl: roundPrice(s.sl),
        riskReward: `1:${rrVal.toFixed(1)}`,
        rrValue: rrVal,
        source: 'engine' as const,
        status: s.status,
        signalLevel: s.signalLevel,
        confluence: s.confluence,
        reasons: s.reasons,
      };
    });

  // Prefer engine signals when available; include structure scan signals when none exist for that bar.
  const engineTimes = new Set(engineChartSignals.map((s) => s.time));
  const combined = [
    ...engineChartSignals,
    ...indicatorSignals.filter((s) => !engineTimes.has(s.time)),
  ].sort((a, b) => a.time - b.time);

  const selectedBackend = selectedSignalId
    ? backendSignals.find((s) => s.id === selectedSignalId)
    : null;
  let latestSignal: GoldChartSignal | null = null;
  if (selectedBackend) {
    const rrTarget = selectedBackend.tp2 && selectedBackend.tp2 !== selectedBackend.tp1
      ? selectedBackend.tp2
      : selectedBackend.tp1;
    const rr = formatRiskReward(selectedBackend.entry, selectedBackend.sl, rrTarget);
    latestSignal = {
      id: selectedBackend.id,
      timeframe: selectedBackend.timeframe,
      time: selectedBackend.time,
      direction: selectedBackend.direction,
      entry: roundPrice(selectedBackend.entry),
      tp1: roundPrice(selectedBackend.tp1),
      tp2: roundPrice(selectedBackend.tp2),
      tp3: roundPrice(selectedBackend.tp3),
      sl: roundPrice(selectedBackend.sl),
      riskReward: rr.label,
      rrValue: rr.value,
      source: 'engine',
      status: selectedBackend.status,
      signalLevel: selectedBackend.signalLevel,
      confluence: selectedBackend.confluence,
      reasons: selectedBackend.reasons,
    };
  } else if (engineChartSignals.length > 0) {
    latestSignal = engineChartSignals[engineChartSignals.length - 1];
  } else if (combined.length > 0) {
    latestSignal = combined[combined.length - 1];
  }

  return {
    trendMa,
    trailBands,
    signals: combined,
    latestSignal,
  };
}
