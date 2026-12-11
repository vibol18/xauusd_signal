import { formatDistanceToNowStrict } from 'date-fns';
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
  return Math.abs(target - entry) * PIPS_PER_DOLLAR * (direction === 'BUY' ? 1 : -1);
}

export function formatTime(seconds: number, withSeconds = false): string {
  if (!seconds) return '—';
  return new Intl.DateTimeFormat('en-GB', {
    hour: '2-digit',
    minute: '2-digit',
    ...(withSeconds ? { second: '2-digit' } : {}),
    hour12: false,
    timeZone: 'UTC',
  }).format(new Date(seconds * 1000));
}

export function formatDateTime(seconds: number): string {
  if (!seconds) return '—';
  return new Intl.DateTimeFormat('en-GB', {
    day: '2-digit',
    month: 'short',
    hour: '2-digit',
    minute: '2-digit',
    hour12: false,
    timeZone: 'UTC',
  }).format(new Date(seconds * 1000));
}

export function formatRelative(seconds: number): string {
  if (!seconds) return '—';
  return formatDistanceToNowStrict(new Date(seconds * 1000), { addSuffix: true });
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
  const lines = [
    `${tone.arrow} XAUUSD ${tone.label} · ${signal.timeframe} · ${formatTime(signal.time)} UTC`,
    `Entry ${formatPrice(signal.entry)}  |  SL ${formatPrice(signal.sl)}`,
    `TP1 ${formatPrice(signal.tp1)}  ·  TP2 ${formatPrice(signal.tp2)}  ·  TP3 ${formatPrice(signal.tp3)}`,
    `Confidence ${formatConfidence(signal.confidence)}  ·  Confluence ${formatConfidence(signal.confluence)}  ·  R:R ${formatRr(signal.rr)}`,
    `Session ${signal.session}  ·  Model ${signal.ml.modelVersion}`,
  ];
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
