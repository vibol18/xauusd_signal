import { formatDistanceStrict } from 'date-fns';
import type { Direction, Signal } from '@/types';

const PRICE_DIGITS = 2;

/** XAUUSD: 1 pip = 0.01 (a $1 move = 100 pips). */
export const PIPS_PER_DOLLAR = 100;

export function formatPrice(value: number): string {
  return Number.isFinite(value) ? value.toFixed(PRICE_DIGITS) : '—';
}

export function formatPips(value: number): string {
  if (!Number.isFinite(value)) return '—';
  const rounded = Math.round(value * 10) / 10;
  return `${rounded > 0 ? '+' : ''}${rounded.toFixed(1)}`;
}

export function pipsBetween(entry: number, target: number, direction: Direction): number {
  return (target - entry) * PIPS_PER_DOLLAR * (direction === 'BUY' ? 1 : -1);
}

export const DISPLAY_TIMEZONE = 'UTC';

export function formatTime(seconds: number, withSeconds = false): string {
  if (!seconds) return '—';
  const text = new Intl.DateTimeFormat('en-GB', {
    hour: '2-digit',
    minute: '2-digit',
    ...(withSeconds ? { second: '2-digit' } : {}),
    hour12: false,
    timeZone: DISPLAY_TIMEZONE,
  }).format(new Date(seconds * 1000));
  return `${text} ${DISPLAY_TIMEZONE}`;
}

export function formatDateTime(seconds: number): string {
  if (!seconds) return '—';
  const text = new Intl.DateTimeFormat('en-GB', {
    day: '2-digit',
    month: 'short',
    hour: '2-digit',
    minute: '2-digit',
    hour12: false,
    timeZone: DISPLAY_TIMEZONE,
  }).format(new Date(seconds * 1000));
  return `${text} ${DISPLAY_TIMEZONE}`;
}

export function computeRR(entry: number, sl: number, target: number): number {
  const risk = Math.abs(entry - sl);
  if (risk <= 1e-6 || !Number.isFinite(target) || target <= 0) return 0;
  return Math.round((Math.abs(target - entry) / risk) * 10) / 10;
}

export function formatRRPair(entry: number, sl: number, tp1: number, tp2: number): {
  tp1: string;
  tp2: string;
  tp1Value: number;
  tp2Value: number;
} {
  const tp1Value = computeRR(entry, sl, tp1);
  const tp2Value = computeRR(entry, sl, tp2);
  return {
    tp1: `1:${tp1Value.toFixed(1)}`,
    tp2: `1:${tp2Value.toFixed(1)}`,
    tp1Value,
    tp2Value,
  };
}

export function formatRelative(seconds: number, nowSeconds?: number): string {
  if (!seconds) return '—';
  const ref = nowSeconds && nowSeconds > 0 ? nowSeconds : Math.floor(Date.now() / 1000);
  const delta = ref - seconds;
  if (delta >= -60 && delta < 5) return 'just now';
  if (delta < -60) return formatDistanceStrict(new Date(seconds * 1000), new Date(ref * 1000), { addSuffix: true });
  return formatDistanceStrict(new Date(seconds * 1000), new Date(ref * 1000), { addSuffix: true });
}

export function formatConfidence(value: number): string {
  return `${Math.round(Number.isFinite(value) ? value : 0)}%`;
}

export function formatRr(value: number): string {
  return Number.isFinite(value) ? `${value.toFixed(2)}R` : '—';
}

export function confidenceColor(value: number): string {
  if (value >= 80) return '#16c784';
  if (value >= 65) return '#d4a64a';
  if (value >= 50) return '#f5a524';
  return '#ea3943';
}

export interface SignalTone {
  label: string;
  text: string;
  bg: string;
  border: string;
  hex: string;
  arrow: string;
}

export function signalTone(direction: Direction): SignalTone {
  return direction === 'BUY'
    ? { label: 'BUY', text: 'text-bull', bg: 'bg-bull/10', border: 'border-bull/35', hex: '#16c784', arrow: '▲' }
    : { label: 'SELL', text: 'text-bear', bg: 'bg-bear/10', border: 'border-bear/35', hex: '#ea3943', arrow: '▼' };
}

export function scoreColor(score: number): string {
  if (score > 15) return 'text-bull';
  if (score < -15) return 'text-bear';
  return 'text-muted';
}

/** Canonical alert body: every field comes straight from the Signal contract. */
export function alertMessage(signal: Signal): string {
  const tone = signalTone(signal.direction);
  const typeLabel = signal.signalLevel === 'TREND' ? 'TREND · Trail (10, 3.0)' : (signal.signalLevel || 'STRONG');
  const lines = [
    `${tone.arrow} XAUUSD ${tone.label} · ${signal.timeframe} · ${typeLabel} · ${formatTime(signal.time)}`,
    `Entry ${formatPrice(signal.entry)}  |  SL ${formatPrice(signal.sl)}`,
    `TP1 ${formatPrice(signal.tp1)}  ·  TP2 ${formatPrice(signal.tp2)}  ·  TP3 ${formatPrice(signal.tp3)}`,
  ];
  if (signal.signalLevel !== 'TREND' && signal.confidence > 0) {
    lines.push(`Confidence ${formatConfidence(signal.confidence)}  ·  Confluence ${formatConfidence(signal.confluence)}  ·  R:R ${formatRr(signal.rr)}`);
  } else {
    lines.push(`R:R ${formatRr(signal.rr)}  ·  Session ${signal.session.replace(/_/g, ' ')}`);
  }
  return lines.join('\n');
}

export function countdown(targetSeconds: number, nowSeconds = Math.floor(Date.now() / 1000)): string {
  const delta = targetSeconds - nowSeconds;
  if (delta <= 0) return 'now';
  const days = Math.floor(delta / 86400);
  const hours = Math.floor((delta % 86400) / 3600);
  const minutes = Math.floor((delta % 3600) / 60);
  const seconds = delta % 60;
  if (days > 0) return `${days}d ${hours}h`;
  if (hours > 0) return `${hours}h ${String(minutes).padStart(2, '0')}m`;
  return `${minutes}m ${String(seconds).padStart(2, '0')}s`;
}
