/**
 * Pure coordinate math for chart drawings.
 *
 * Drawings are stored in (time, price) chart coordinates. These helpers project
 * them to pixels for rendering and convert pointer pixels back to chart
 * coordinates for editing. Keeping this file free of React / chart imports lets
 * it be unit-tested with `node --test` (Node 24 strips the types natively).
 */

import type { DrawingPoint } from '@/types/drawing';

export interface ChartProjection {
  timeToX: (time: number) => number | null;
  xToTime: (x: number) => number | null;
  priceToY: (price: number) => number | null;
  yToPrice: (y: number) => number | null;
}

export interface PixelPoint {
  x: number;
  y: number;
}

export interface Rect {
  x1: number;
  y1: number;
  x2: number;
  y2: number;
  left: number;
  top: number;
  width: number;
  height: number;
}

/** Project one chart point to pixels; null when outside the visible range. */
export function pointToPixel(point: DrawingPoint, proj: ChartProjection): PixelPoint | null {
  const x = proj.timeToX(point.time);
  const y = proj.priceToY(point.price);
  if (x === null || y === null || !Number.isFinite(x) || !Number.isFinite(y)) return null;
  return { x, y };
}

/** Convert a pointer position back to chart coordinates. */
export function pixelToPoint(x: number, y: number, proj: ChartProjection): DrawingPoint | null {
  const time = proj.xToTime(x);
  const price = proj.yToPrice(y);
  if (time === null || price === null || !Number.isFinite(time) || !Number.isFinite(price)) return null;
  if (price <= 0) return null;
  return { time: Math.round(time), price };
}

/** Project a whole point list, preserving order and dropping invisible points. */
export function projectPoints(
  points: DrawingPoint[],
  proj: ChartProjection,
): Array<PixelPoint | null> {
  return points.map((p) => pointToPixel(p, proj));
}

/** Build a normalized rectangle from two (possibly reversed) corners. */
export function normalizeRect(a: PixelPoint, b: PixelPoint): Rect {
  const left = Math.min(a.x, b.x);
  const top = Math.min(a.y, b.y);
  return {
    x1: a.x,
    y1: a.y,
    x2: b.x,
    y2: b.y,
    left,
    top,
    width: Math.abs(b.x - a.x),
    height: Math.abs(b.y - a.y),
  };
}

export interface FibLevel {
  ratio: number;
  price: number;
  y: number;
}

/**
 * Fibonacci retracement price levels between two prices. `ratio` is the
 * retracement fraction (0 at the first anchor's price, 1 at the second's).
 */
export function fibPriceLevels(
  a: DrawingPoint,
  b: DrawingPoint,
  ratios: readonly number[],
): Array<{ ratio: number; price: number }> {
  return ratios.map((ratio) => ({
    ratio,
    price: a.price + (b.price - a.price) * ratio,
  }));
}

/** Fib levels fully projected to pixels, in the same order as `ratios`. */
export function fibLevels(
  a: DrawingPoint,
  b: DrawingPoint,
  ratios: readonly number[],
  proj: ChartProjection,
): FibLevel[] {
  const out: FibLevel[] = [];
  for (const { ratio, price } of fibPriceLevels(a, b, ratios)) {
    const y = proj.priceToY(price);
    if (y === null || !Number.isFinite(y)) continue;
    out.push({ ratio, price, y });
  }
  return out;
}

/** Minimum pixel distance that counts as an intentional drag (not a click). */
export const MIN_DRAG_PX = 3;

export function isDrag(a: PixelPoint, b: PixelPoint): boolean {
  return Math.abs(a.x - b.x) >= MIN_DRAG_PX || Math.abs(a.y - b.y) >= MIN_DRAG_PX;
}
