import type {
  BacktestReport,
  BacktestRequest,
  Candle,
  EconomicEvent,
  LoginResponse,
  NoTrade,
  PublicSettings,
  RuleRejectionCount,
  Signal,
  SignalStatus,
  Stats,
  Timeframe,
  TrendBacktestResponse,
} from '@/types';
import type { ChartLayout, Drawing } from '@/types/drawing';
import type { Recommendation, RecommendationAction } from '@/types/recommendation';
import {
  isObj,
  normalizeBacktest,
  normalizeCandle,
  normalizeEvent,
  normalizeNoTrade,
  normalizeSettings,
  normalizeSignal,
  normalizeStats,
  str,
} from '@/lib/normalize';

/** Empty means same-origin (nginx proxies /api and /ws to the Go backend). */
export const API_BASE_URL = String(import.meta.env.VITE_API_BASE_URL ?? '').replace(/\/$/, '');
export const WS_URL = String(import.meta.env.VITE_WS_URL ?? '').trim();

export function apiUrl(path: string): string {
  return `${API_BASE_URL}${path}`;
}

export const TOKEN_KEY = 'xau_token';
export const USER_KEY = 'xau_user';
export const UNAUTHORIZED_EVENT = 'xau:unauthorized';

export class ApiError extends Error {
  constructor(
    message: string,
    readonly status: number,
    readonly path: string,
  ) {
    super(message);
    this.name = 'ApiError';
  }
}

export class NetworkError extends Error {
  constructor(message = 'Backend unreachable') {
    super(message);
    this.name = 'NetworkError';
  }
}

export function isNetworkError(error: unknown): boolean {
  return error instanceof NetworkError || (error instanceof TypeError && /fetch|network/i.test(error.message));
}

export function getToken(): string | null {
  try {
    return localStorage.getItem(TOKEN_KEY);
  } catch {
    return null;
  }
}

export function setToken(token: string): void {
  try {
    localStorage.setItem(TOKEN_KEY, token);
  } catch {
    /* private mode: session-only auth is acceptable */
  }
}

export function clearToken(): void {
  try {
    localStorage.removeItem(TOKEN_KEY);
    localStorage.removeItem(USER_KEY);
  } catch {
    /* no-op */
  }
}

interface RequestOptions {
  method?: 'GET' | 'POST' | 'PUT' | 'DELETE';
  body?: unknown;
  signal?: AbortSignal;
  auth?: boolean;
}

/** Paths are same-origin by default; VITE_API_BASE_URL points to a separate backend. */
async function request<T>(path: string, options: RequestOptions = {}): Promise<T> {
  const headers: Record<string, string> = { Accept: 'application/json' };
  if (options.body !== undefined) headers['Content-Type'] = 'application/json';
  const token = getToken();
  if (options.auth !== false && token) headers.Authorization = `Bearer ${token}`;

  let response: Response;
  try {
    response = await fetch(apiUrl(path), {
      method: options.method ?? 'GET',
      headers,
      body: options.body !== undefined ? JSON.stringify(options.body) : undefined,
      signal: options.signal,
      credentials: 'same-origin',
    });
  } catch (error) {
    if (error instanceof DOMException && error.name === 'AbortError') throw error;
    throw new NetworkError();
  }

  if (response.status === 401) {
    // A failed login (auth: false) must not log out an existing session.
    if (options.auth !== false) {
      clearToken();
      window.dispatchEvent(new Event(UNAUTHORIZED_EVENT));
      throw new ApiError('Session expired — please sign in again', 401, path);
    }
    throw new ApiError('Invalid email or password', 401, path);
  }
  if (response.status === 502 || response.status === 503 || response.status === 504) {
    throw new NetworkError();
  }
  if (!response.ok) {
    let message = `Request failed (${response.status})`;
    try {
      const body: unknown = await response.json();
      if (isObj(body) && typeof body.error === 'string' && body.error.trim()) {
        message = body.error;
      }
    } catch {
      /* keep the generic status message */
    }
    throw new ApiError(message, response.status, path);
  }
  if (response.status === 204) return undefined as T;

  let payload: unknown;
  try {
    payload = await response.json();
  } catch {
    throw new ApiError('Malformed JSON response', response.status, path);
  }
  return payload as T;
}

function unwrapArray(payload: unknown, key: string): unknown[] {
  if (Array.isArray(payload)) return payload;
  if (isObj(payload) && Array.isArray(payload[key])) return payload[key];
  return [];
}

function parseAuthResponse(payload: unknown, path: string, email: string): LoginResponse {
  if (!isObj(payload) || typeof payload.token !== 'string') {
    throw new ApiError('Login response missing token', 200, path);
  }
  const user = isObj(payload.user)
    ? { email: str(payload.user.email, email), role: str(payload.user.role) || undefined }
    : { email };
  return { token: payload.token, expiresAt: str(payload.expiresAt) || undefined, user };
}

export async function login(
  email: string,
  password: string,
  signal?: AbortSignal,
): Promise<LoginResponse> {
  const path = '/api/v1/auth/login';
  const payload = await request<unknown>(path, {
    method: 'POST',
    body: { email, password },
    auth: false,
    signal,
  });
  return parseAuthResponse(payload, path, email);
}

export async function register(
  email: string,
  password: string,
  signal?: AbortSignal,
): Promise<LoginResponse> {
  const path = '/api/v1/auth/register';
  const payload = await request<unknown>(path, {
    method: 'POST',
    body: { email, password },
    auth: false,
    signal,
  });
  return parseAuthResponse(payload, path, email);
}

export async function getCandles(
  timeframe: Timeframe,
  options: { limit?: number; symbol?: string; signal?: AbortSignal } = {},
): Promise<Candle[]> {
  const params = new URLSearchParams({
    symbol: options.symbol ?? 'XAUUSD',
    timeframe,
    limit: String(options.limit ?? 250),
  });
  const payload = await request<unknown>(`/api/v1/candles?${params.toString()}`, { signal: options.signal });
  return unwrapArray(payload, 'candles')
    .map(normalizeCandle)
    .filter((c): c is Candle => c !== null)
    .sort((a, b) => a.time - b.time);
}

export async function getSignals(
  options: { limit?: number; status?: SignalStatus; timeframe?: Timeframe; direction?: string; level?: string; mode?: string; signal?: AbortSignal } = {},
): Promise<Signal[]> {
  const params = new URLSearchParams({ limit: String(options.limit ?? 500) });
  if (options.status) params.set('status', options.status);
  if (options.timeframe) params.set('timeframe', options.timeframe);
  if (options.direction) params.set('direction', options.direction);
  if (options.level) params.set('level', options.level);
  if (options.mode) params.set('mode', options.mode);
  const payload = await request<unknown>(`/api/v1/signals?${params.toString()}`, { signal: options.signal });
  return unwrapArray(payload, 'signals')
    .map(normalizeSignal)
    .filter((s): s is Signal => s !== null)
    .sort((a, b) => b.time - a.time);
}

export async function getNoTrade(
  options: { limit?: number; timeframe?: Timeframe; signal?: AbortSignal } = {},
): Promise<NoTrade[]> {
  const params = new URLSearchParams({ limit: String(options.limit ?? 50) });
  if (options.timeframe) params.set('timeframe', options.timeframe);
  const payload = await request<unknown>(`/api/v1/no-trade?${params.toString()}`, { signal: options.signal });
  return unwrapArray(payload, 'decisions')
    .map(normalizeNoTrade)
    .filter((n): n is NoTrade => n !== null)
    .sort((a, b) => b.time - a.time);
}

export async function getStats(
  optionsOrSignal?: AbortSignal | { signal?: AbortSignal; level?: string; mode?: string; timeframe?: string; costPips?: number },
): Promise<Stats> {
  const opts = optionsOrSignal instanceof AbortSignal ? { signal: optionsOrSignal } : (optionsOrSignal ?? {});
  const params = new URLSearchParams();
  if (opts.level) params.set('level', opts.level);
  if (opts.mode) params.set('mode', opts.mode);
  if (opts.timeframe) params.set('timeframe', opts.timeframe);
  if (opts.costPips !== undefined && Number.isFinite(opts.costPips)) params.set('costPips', String(opts.costPips));
  const query = params.toString();
  return normalizeStats(await request<unknown>(`/api/v1/stats${query ? `?${query}` : ''}`, { signal: opts.signal }));
}

export async function getRejectionsSummary(
  days = 30,
  signal?: AbortSignal,
): Promise<{ days: number; rules: RuleRejectionCount[] }> {
  const payload = await request<unknown>(`/api/v1/rejections-summary?days=${days}`, { signal });
  if (!isObj(payload) || !Array.isArray(payload.rules)) return { days, rules: [] };
  const rules = payload.rules
    .filter(isObj)
    .map((r) => ({ rule: str(r.rule), count: Number(r.count) || 0 }))
    .filter((r) => r.rule);
  return { days: Number(payload.days) || days, rules };
}

export async function getCalendar(signal?: AbortSignal): Promise<EconomicEvent[]> {
  const payload = await request<unknown>('/api/v1/calendar', { signal });
  return unwrapArray(payload, 'events')
    .map(normalizeEvent)
    .filter((e): e is EconomicEvent => e !== null)
    .sort((a, b) => a.time - b.time);
}

export async function getSettings(signal?: AbortSignal): Promise<PublicSettings> {
  return normalizeSettings(await request<unknown>('/api/v1/settings', { signal }));
}

function toRecommendation(payload: unknown): Recommendation {
  const rec = isObj(payload) ? payload : {};
  const raw = str(rec.action).toUpperCase();
  const action: RecommendationAction = raw === 'BUY' || raw === 'SELL' ? raw : 'HOLD';
  const num = (value: unknown, fallback = 0): number => {
    const parsed = typeof value === 'number' ? value : Number(value);
    return Number.isFinite(parsed) ? parsed : fallback;
  };
  return {
    symbol: str(rec.symbol, 'XAUUSD'),
    timeframe: str(rec.timeframe).toUpperCase(),
    action,
    confidence: num(rec.confidence),
    confluence: num(rec.confluence),
    mlConfidence: num(rec.mlConfidence),
    minConfluence: num(rec.minConfluence, 70),
    minMlConfidence: num(rec.minMlConfidence, 65),
    meetsThresholds: Boolean(rec.meetsThresholds),
    buy: num(rec.buy),
    sell: num(rec.sell),
    hold: num(rec.hold, 100),
    reason: str(rec.reason),
    lastScanTime: num(rec.lastScanTime),
    latestCandleTime: num(rec.latestCandleTime),
    scanLagCandles: num(rec.scanLagCandles),
    scanStale: Boolean(rec.scanStale),
    updatedAt: str(rec.updatedAt),
  };
}

/** Current BUY/SELL/HOLD stance for a timeframe (advisory, no auth required). */
export async function getRecommendation(
  timeframe: string,
  signal?: AbortSignal,
): Promise<Recommendation> {
  const query = `?timeframe=${encodeURIComponent(timeframe)}`;
  return toRecommendation(await request<unknown>(`/api/v1/recommendation${query}`, { signal }));
}

/**
 * Go exposes the AI backtest through /api/v1/backtest (nginx only proxies /api/
 * and /ws, so the Python :8000 host must never be referenced from the browser).
 */
export async function postBacktest(body: BacktestRequest, signal?: AbortSignal): Promise<BacktestReport> {
  const payload = await request<unknown>('/api/v1/backtest', {
    method: 'POST',
    body,
    signal,
  });
  return normalizeBacktest(payload, body);
}

export async function postTrendBacktest(
  body: { days?: number; spreadPips?: number; slippagePips?: number; timeframes?: string[]; persist?: boolean } = {},
  signal?: AbortSignal,
): Promise<TrendBacktestResponse> {
  return request<TrendBacktestResponse>('/api/v1/backtest-trend', {
    method: 'POST',
    body,
    signal,
  });
}

// ---- Chart drawings ------------------------------------------------------

function toDrawing(raw: unknown, symbol: string): Drawing | null {
  if (!isObj(raw) || typeof raw.id !== 'string') return null;
  const points = Array.isArray(raw.points)
    ? raw.points
        .filter((p): p is Record<string, unknown> => isObj(p))
        .map((p) => ({ time: Number(p.time), price: Number(p.price) }))
        .filter((p) => Number.isFinite(p.time) && Number.isFinite(p.price))
    : [];
  return {
    id: raw.id,
    userId: typeof raw.userId === 'string' ? raw.userId : undefined,
    symbol: str(raw.symbol, symbol),
    toolType: String(raw.toolType ?? 'trendLine') as Drawing['toolType'],
    points,
    style: isObj(raw.style) ? (raw.style as Drawing['style']) : {},
    text: str(raw.text),
    timeframeScope: str(raw.timeframeScope) || 'all',
    locked: Boolean(raw.locked),
    visible: raw.visible === undefined ? true : Boolean(raw.visible),
    zIndex: Number.isFinite(raw.zIndex) ? Number(raw.zIndex) : 0,
    createdAt: Number.isFinite(raw.createdAt) ? Number(raw.createdAt) : undefined,
    updatedAt: Number.isFinite(raw.updatedAt) ? Number(raw.updatedAt) : undefined,
  };
}

export async function getDrawings(symbol: string, signal?: AbortSignal): Promise<Drawing[]> {
  const params = new URLSearchParams({ symbol });
  const payload = await request<unknown>(`/api/v1/drawings?${params.toString()}`, { signal });
  return unwrapArray(payload, 'drawings')
    .map((d) => toDrawing(d, symbol))
    .filter((d): d is Drawing => d !== null);
}

export async function saveDrawingRequest(drawing: Drawing, signal?: AbortSignal): Promise<Drawing> {
  const path = `/api/v1/drawings`;
  const payload = await request<unknown>(path, { method: 'POST', body: drawing, signal });
  return toDrawing(payload, drawing.symbol) ?? drawing;
}

export async function updateDrawingRequest(drawing: Drawing, signal?: AbortSignal): Promise<Drawing> {
  const path = `/api/v1/drawings/${encodeURIComponent(drawing.id)}`;
  const payload = await request<unknown>(path, { method: 'PUT', body: drawing, signal });
  return toDrawing(payload, drawing.symbol) ?? drawing;
}

export async function bulkSaveDrawings(
  symbol: string,
  drawings: Drawing[],
  signal?: AbortSignal,
): Promise<Drawing[]> {
  const payload = await request<unknown>('/api/v1/drawings/bulk', {
    method: 'POST',
    body: { symbol, drawings },
    signal,
  });
  return unwrapArray(payload, 'drawings')
    .map((d) => toDrawing(d, symbol))
    .filter((d): d is Drawing => d !== null);
}

export async function deleteDrawingRequest(id: string, signal?: AbortSignal): Promise<void> {
  await request<unknown>(`/api/v1/drawings/${encodeURIComponent(id)}`, { method: 'DELETE', signal });
}

export async function exportDrawings(symbol: string): Promise<{ symbol: string; drawings: Drawing[] }> {
  const params = new URLSearchParams({ symbol });
  const payload = await request<unknown>(`/api/v1/drawings/export?${params.toString()}`);
  return {
    symbol,
    drawings: unwrapArray(payload, 'drawings')
      .map((d) => toDrawing(d, symbol))
      .filter((d): d is Drawing => d !== null),
  };
}

export async function importDrawings(
  symbol: string,
  drawings: Drawing[],
): Promise<Drawing[]> {
  const payload = await request<unknown>('/api/v1/drawings/import', {
    method: 'POST',
    body: { symbol, drawings },
  });
  return unwrapArray(payload, 'drawings')
    .map((d) => toDrawing(d, symbol))
    .filter((d): d is Drawing => d !== null);
}

// ---- Chart layouts -------------------------------------------------------

function toLayout(raw: unknown, symbol: string): ChartLayout | null {
  if (!isObj(raw) || typeof raw.id !== 'string') return null;
  return {
    id: raw.id,
    userId: typeof raw.userId === 'string' ? raw.userId : undefined,
    symbol: str(raw.symbol, symbol),
    name: str(raw.name),
    config: isObj(raw.config) ? (raw.config as Record<string, unknown>) : {},
    createdAt: Number.isFinite(raw.createdAt) ? Number(raw.createdAt) : undefined,
    updatedAt: Number.isFinite(raw.updatedAt) ? Number(raw.updatedAt) : undefined,
  };
}

export async function getLayouts(symbol: string, signal?: AbortSignal): Promise<ChartLayout[]> {
  const params = new URLSearchParams({ symbol });
  const payload = await request<unknown>(`/api/v1/layouts?${params.toString()}`, { signal });
  return unwrapArray(payload, 'layouts')
    .map((l) => toLayout(l, symbol))
    .filter((l): l is ChartLayout => l !== null);
}

export async function saveLayoutRequest(layout: ChartLayout): Promise<ChartLayout> {
  const path = layout.id ? `/api/v1/layouts/${encodeURIComponent(layout.id)}` : '/api/v1/layouts';
  const payload = await request<unknown>(path, {
    method: layout.id ? 'PUT' : 'POST',
    body: layout,
  });
  return toLayout(payload, layout.symbol) ?? layout;
}

export async function deleteLayoutRequest(id: string): Promise<void> {
  await request<unknown>(`/api/v1/layouts/${encodeURIComponent(id)}`, { method: 'DELETE' });
}
