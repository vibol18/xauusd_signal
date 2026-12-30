import assert from 'node:assert/strict';
import type { Candle, NoTrade, Signal } from '../types/index.js';
import { buildRejectedMarkers, buildTradeMarkers, calculateSignals } from './goldSignals.js';

function makeCandles(count: number, start = 1798500000, step = 900, includeForming = true): Candle[] {
  const out: Candle[] = [];
  for (let i = 0; i < count; i++) {
    const base = 3550 + Math.sin(i / 4) * 10;
    out.push({
      symbol: 'XAUUSD',
      timeframe: 'M15',
      time: start + i * step,
      open: base,
      high: base + 3.2,
      low: base - 2.8,
      close: base + (i % 2 === 0 ? 1.5 : -1.5),
      volume: 100 + i,
      closed: includeForming && i === count - 1 ? false : true,
    });
  }
  return out;
}

function makeSignal(partial: Partial<Signal> & { id: string; direction: 'BUY' | 'SELL'; time: number }): Signal {
  const isBuy = partial.direction === 'BUY';
  const entry = partial.entry ?? 3555;
  return {
    id: partial.id,
    symbol: 'XAUUSD',
    direction: partial.direction,
    timeframe: partial.timeframe ?? 'M15',
    time: partial.time,
    entry,
    sl: partial.sl ?? (isBuy ? entry - 5 : entry + 5),
    tp1: partial.tp1 ?? (isBuy ? entry + 5 : entry - 5),
    tp2: partial.tp2 ?? (isBuy ? entry + 10 : entry - 10),
    tp3: partial.tp3 ?? (isBuy ? entry + 15 : entry - 15),
    rr: partial.rr ?? 1.0,
    confidence: partial.confidence ?? 78,
    confluence: partial.confluence ?? (isBuy ? 74 : -74),
    signalLevel: partial.signalLevel ?? 'STRONG',
    session: 'LONDON',
    reasons: partial.reasons ?? [`${partial.direction} aligned setup`],
    whyNot: [],
    breakdown: [],
    ml: { buy: isBuy ? 78 : 10, sell: isBuy ? 10 : 78, noTrade: 12, modelVersion: 'v2026.12.29-215636' },
    status: partial.status ?? 'OPEN',
    outcomePips: 0,
  };
}

// 1. Symmetric BUY & SELL on closed candles + forming bar exclusion (no repainting)
const baseCandles = makeCandles(40, 1798500000, 900, true);
const buyBar = baseCandles[10];
const sellBar = baseCandles[20];
const formingBar = baseCandles[baseCandles.length - 1];
assert.equal(formingBar.closed, false);

const mixedSignals: Signal[] = [
  makeSignal({ id: 'sig-buy-1', direction: 'BUY', time: buyBar.time, timeframe: 'M15' }),
  makeSignal({ id: 'sig-sell-1', direction: 'SELL', time: sellBar.time, timeframe: 'M15' }),
  makeSignal({ id: 'sig-forming', direction: 'BUY', time: formingBar.time, timeframe: 'M15' }),
  makeSignal({ id: 'sig-h1-other', direction: 'SELL', time: buyBar.time, timeframe: 'H1' }),
  makeSignal({ id: 'sig-rejected-row', direction: 'SELL', time: baseCandles[15].time, timeframe: 'M15', status: 'REJECTED' }),
];

const markers1 = buildTradeMarkers(baseCandles, 'M15', mixedSignals);
assert.equal(markers1.length, 2, 'Expected strictly 1 BUY and 1 SELL on closed M15 candles');
assert.equal(markers1[0].id, 'sig-buy-1');
assert.equal(markers1[0].direction, 'BUY');
assert.equal(markers1[0].candleLow, buyBar.low);
assert.equal(markers1[1].id, 'sig-sell-1');
assert.equal(markers1[1].direction, 'SELL');
assert.equal(markers1[1].candleHigh, sellBar.high);

// 2. Non-repainting retention when forming bar closes and new candles arrive
const extendedCandles = makeCandles(45, 1798500000, 900, true);
const markers2 = buildTradeMarkers(extendedCandles, 'M15', mixedSignals);
assert.equal(markers2[0].time, markers1[0].time, 'BUY marker timestamp must stay locked when new candles load');
assert.equal(markers2[1].time, markers1[1].time, 'SELL marker timestamp must stay locked when new candles load');
assert.equal(markers2.some((m) => m.id === 'sig-forming'), true, 'Once forming bar closes, its marker appears and stays locked');

// 3. Rejected setups appear as small grey markers on closed candles only with full reason
const noTrades: NoTrade[] = [
  {
    id: 'nt-buy-lean',
    symbol: 'XAUUSD',
    timeframe: 'M15',
    time: baseCandles[12].time + 120,
    confluence: 24.5,
    mlConfidence: 41.0,
    reasons: ['ML confidence: current 41.0% | required >= 65.0%'],
    breakdown: [],
  },
  {
    id: 'nt-sell-lean',
    symbol: 'XAUUSD',
    timeframe: 'M15',
    time: baseCandles[18].time + 60,
    confluence: -31.2,
    mlConfidence: 52.0,
    reasons: ['Confluence score: current 31.2% | required >= 70.0%'],
    breakdown: [],
  },
  {
    id: 'nt-forming',
    symbol: 'XAUUSD',
    timeframe: 'M15',
    time: formingBar.time,
    confluence: -10,
    mlConfidence: 30,
    reasons: ['Should be excluded until closed'],
    breakdown: [],
  },
];

const rejMarkers = buildRejectedMarkers(baseCandles, 'M15', noTrades);
assert.equal(rejMarkers.length, 2, 'Closed rejected setups only; forming bar excluded');
assert.equal(rejMarkers[0].bias, 'BUY');
assert.equal(rejMarkers[0].reasons[0], 'ML confidence: current 41.0% | required >= 65.0%');
assert.equal(rejMarkers[1].bias, 'SELL');

// 4. calculateSignals keeps >25 historical signals without dropping old bars across refreshes
const manySignals: Signal[] = [];
for (let i = 2; i < 36; i++) {
  manySignals.push(
    makeSignal({
      id: `sig-${i}`,
      direction: i % 2 === 0 ? 'BUY' : 'SELL',
      time: baseCandles[i].time,
      timeframe: 'M15',
    }),
  );
}
const fullResult = calculateSignals(baseCandles, 'M15', manySignals, noTrades);
assert.equal(fullResult.signals.length, manySignals.length, 'Must retain all closed-candle markers without capping at 25');
assert.equal(fullResult.signals.filter((s) => s.direction === 'BUY').length, 17);
assert.equal(fullResult.signals.filter((s) => s.direction === 'SELL').length, 17);

console.log(
  JSON.stringify({
    buySellTest: 'PASS',
    symmetricMarkers: { buy: fullResult.signals.filter((s) => s.direction === 'BUY').length, sell: fullResult.signals.filter((s) => s.direction === 'SELL').length },
    closedCandleOnly: true,
    nonRepaintingRetention: true,
    rejectedMarkersCount: rejMarkers.length,
  }),
);
