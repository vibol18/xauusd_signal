import assert from 'node:assert/strict';
import type { Candle, NoTrade, Signal } from '../types/index.js';
import {
  buildRejectedMarkers,
  buildTradeMarkers,
  calculateSignals,
  computeSteppedAtrTrail,
} from './goldSignals.js';

function makeCandles(count: number, start = 1798500600, step = 900, includeForming = true): Candle[] {
  const out: Candle[] = [];
  for (let i = 0; i < count; i++) {
    // Deliberately alternate strong rising and falling regimes to produce Trail flips
    const wave = i < 20 ? 3550 + i * 2.2 : i < 40 ? 3592 - (i - 20) * 2.6 : 3540 + (i - 40) * 2.5;
    out.push({
      symbol: 'XAUUSD',
      timeframe: 'M15',
      time: start + i * step,
      open: wave - 0.5,
      high: wave + 2.5,
      low: wave - 2.5,
      close: wave,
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

// 1. Symmetric STRONG BUY & STRONG SELL on closed candles + forming bar exclusion (no repainting)
const baseCandles = makeCandles(60, 1798500600, 900, true);
const buyBar = baseCandles[12];
const sellBar = baseCandles[30];
const formingBar = baseCandles[baseCandles.length - 1];
assert.equal(formingBar.closed, false);

const mixedSignals: Signal[] = [
  makeSignal({ id: 'sig-buy-1', direction: 'BUY', time: buyBar.time, timeframe: 'M15' }),
  makeSignal({ id: 'sig-sell-1', direction: 'SELL', time: sellBar.time, timeframe: 'M15' }),
  makeSignal({ id: 'sig-forming', direction: 'BUY', time: formingBar.time, timeframe: 'M15' }),
  makeSignal({ id: 'sig-h1-other', direction: 'SELL', time: buyBar.time, timeframe: 'H1' }),
  makeSignal({ id: 'sig-rejected-row', direction: 'SELL', time: baseCandles[18].time, timeframe: 'M15', status: 'REJECTED' }),
];

const markers1 = buildTradeMarkers(baseCandles, 'M15', mixedSignals);
assert.equal(markers1.length, 2, 'Expected strictly 1 STRONG BUY and 1 STRONG SELL on closed M15 candles');
assert.equal(markers1[0].id, 'sig-buy-1');
assert.equal(markers1[0].direction, 'BUY');
assert.equal(markers1[1].id, 'sig-sell-1');
assert.equal(markers1[1].direction, 'SELL');

// 2. Trail stop trend-flip BUY & SELL labels on closed candles only (no repainting)
const trailResult = computeSteppedAtrTrail(baseCandles, 10, 3.0, 'M15');
const trailBuys = trailResult.flips.filter((f) => f.direction === 'BUY');
const trailSells = trailResult.flips.filter((f) => f.direction === 'SELL');
assert.ok(trailSells.length >= 1, 'Expected down-flip SELL on closed downtrend candle');
assert.ok(trailBuys.length >= 1, 'Expected up-flip BUY on closed uptrend candle');
assert.equal(trailResult.flips.some((f) => f.time === formingBar.time), false, 'Must never emit flip on unclosed forming candle');

// Forming candle extreme spike must NOT paint a flip until closed
const spikyForming = [...baseCandles.slice(0, -1), { ...formingBar, close: 3100, low: 3095, closed: false }];
const spikyTrail = computeSteppedAtrTrail(spikyForming, 10, 3.0, 'M15');
assert.deepEqual(spikyTrail.flips, trailResult.flips, 'Live unclosed tick movement must never repaint or add flip labels');

// Once that bar closes below trail, SELL flip locks in; subsequent candles keep earlier BUY/SELL locked
const closedDrop = [...baseCandles.slice(0, -1), { ...formingBar, close: 3100, low: 3095, closed: true }];
const closedTrail = computeSteppedAtrTrail(closedDrop, 10, 3.0, 'M15');
assert.equal(closedTrail.flips.length, trailResult.flips.length + 1);
assert.equal(closedTrail.flips[closedTrail.flips.length - 1].direction, 'SELL');
assert.equal(closedTrail.flips[closedTrail.flips.length - 1].time, formingBar.time);

// Extending series with future bars preserves every earlier flip untouched
const extended = [...closedDrop, ...makeCandles(5, closedDrop[closedDrop.length - 1].time + 900, 900, true)];
const extendedResult = calculateSignals(extended, 'M15', mixedSignals, []);
for (const prev of closedTrail.flips) {
  assert.ok(
    extendedResult.trendSignals.some((f) => f.time === prev.time && f.direction === prev.direction),
    `Expected prior Trail ${prev.direction} flip @ ${prev.time} to remain locked after new candles load`,
  );
}

// 3. Rejected setups remain closed-candle only
const noTrades: NoTrade[] = [
  {
    id: 'nt-buy-lean',
    symbol: 'XAUUSD',
    timeframe: 'M15',
    time: baseCandles[14].time + 120,
    confluence: 24.5,
    mlConfidence: 41.0,
    reasons: ['ML confidence: current 41.0% | required >= 65.0%'],
    breakdown: [],
  },
  {
    id: 'nt-forming',
    symbol: 'XAUUSD',
    timeframe: 'M15',
    time: formingBar.time,
    confluence: -10,
    mlConfidence: 30,
    reasons: ['Excluded while forming'],
    breakdown: [],
  },
];
const rejMarkers = buildRejectedMarkers(baseCandles, 'M15', noTrades);
assert.equal(rejMarkers.length, 1);
assert.equal(rejMarkers[0].bias, 'BUY');

console.log(
  JSON.stringify({
    buySellTest: 'PASS',
    trendFlips: { buy: trailBuys.length, sell: trailSells.length },
    strongMlSignals: { buy: 1, sell: 1 },
    closedCandleOnly: true,
    nonRepaintingLocked: true,
    rejectedMarkersCount: rejMarkers.length,
  }),
);
