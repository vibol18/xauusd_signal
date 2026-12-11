/**
 * Coordinate-math tests for chart drawings.
 *
 * Run with: node --test frontend/src/lib/drawingCoords.test.ts
 * Node 24 strips TypeScript types natively, so no build step is required.
 */
import { test } from 'node:test';
import assert from 'node:assert/strict';

import {
  fibLevels,
  fibPriceLevels,
  isDrag,
  normalizeRect,
  pixelToPoint,
  pointToPixel,
  projectPoints,
  type ChartProjection,
} from '../src/lib/drawingCoords.ts';

// Linear fake projection: time 1000..2000 -> x 0..1000; price 2000..2100 -> y 100..0.
const proj: ChartProjection = {
  timeToX: (t) => (Number.isFinite(t) ? (t - 1000) / (2000 - 1000) * 1000 : null),
  xToTime: (x) => 1000 + (x / 1000) * (2000 - 1000),
  priceToY: (p) => 100 - ((p - 2000) / (2100 - 2000)) * 100,
  yToPrice: (y) => 2000 + ((100 - y) / 100) * (2100 - 2000),
};

test('pointToPixel maps chart coordinates to pixels', () => {
  assert.deepEqual(pointToPixel({ time: 1000, price: 2000 }, proj), { x: 0, y: 100 });
  assert.deepEqual(pointToPixel({ time: 2000, price: 2100 }, proj), { x: 1000, y: 0 });
  assert.deepEqual(pointToPixel({ time: 1500, price: 2050 }, proj), { x: 500, y: 50 });
});

test('pixelToPoint is the inverse of pointToPixel', () => {
  const original = { time: 1750, price: 2025 };
  const px = pointToPixel(original, proj);
  assert.ok(px);
  const round = pixelToPoint(px!.x, px!.y, proj);
  assert.ok(round);
  assert.equal(round!.time, original.time);
  assert.ok(Math.abs(round!.price - original.price) < 1e-9);
});

test('pixelToPoint rejects non-positive prices', () => {
  const negative = {
    ...proj,
    yToPrice: () => -5,
  };
  assert.equal(pixelToPoint(10, 10, negative), null);
});

test('projectPoints keeps order and drops invisible points', () => {
  const flaky: ChartProjection = {
    ...proj,
    timeToX: (t) => (t === 1500 ? null : proj.timeToX(t)),
  };
  const out = projectPoints(
    [{ time: 1000, price: 2000 }, { time: 1500, price: 2050 }, { time: 2000, price: 2100 }],
    flaky,
  );
  assert.equal(out.length, 3);
  assert.deepEqual(out[0], { x: 0, y: 100 });
  assert.equal(out[1], null);
  assert.deepEqual(out[2], { x: 1000, y: 0 });
});

test('normalizeRect handles reverse drags', () => {
  const rect = normalizeRect({ x: 100, y: 40 }, { x: 20, y: 90 });
  assert.equal(rect.left, 20);
  assert.equal(rect.top, 40);
  assert.equal(rect.width, 80);
  assert.equal(rect.height, 50);
});

test('fibPriceLevels interpolates between anchors', () => {
  const levels = fibPriceLevels(
    { time: 0, price: 2000 },
    { time: 0, price: 2100 },
    [0, 0.5, 1],
  );
  assert.deepEqual(
    levels.map((l) => l.price),
    [2000, 2050, 2100],
  );
});

test('fibLevels projects each ratio to a y coordinate', () => {
  const out = fibLevels(
    { time: 1000, price: 2000 },
    { time: 2000, price: 2100 },
    [0, 1],
    proj,
  );
  assert.deepEqual(out.map((l) => l.ratio), [0, 1]);
  assert.equal(out[0]!.y, 100);
  assert.equal(out[1]!.y, 0);
});

test('isDrag distinguishes clicks from drags', () => {
  assert.equal(isDrag({ x: 10, y: 10 }, { x: 11, y: 11 }), false);
  assert.equal(isDrag({ x: 10, y: 10 }, { x: 40, y: 10 }), true);
});
