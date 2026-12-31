import { create } from 'zustand';
import {
  TIMEFRAMES,
  TIMEFRAME_SECONDS,
  type AlertPreferences,
  type AlertPreferencesExtended,
  type AuthUser,
  type Candle,
  type EconomicEvent,
  type MarketStatus,
  type NoTrade,
  type PublicSettings,
  type Signal,
  type SignalLevel,
  type SignalStatus,
  type Stats,
  type Tick,
  type Timeframe,
  type WSStatus,
} from '@/types';
import { getCandles, getCalendar, getNoTrade, getSettings, getSignals, getStats, getToken, isNetworkError } from '@/lib/api';
import { formatPrice } from '@/lib/format';
import { notifySignal } from '@/hooks/useSound';
import { timeframeOf } from '@/lib/normalize';

export const PREFS_KEY = 'xau_prefs';
export const THEME_KEY = 'xau_theme';
export type OverlayKey = 'srZones' | 'orderBlocks' | 'fvgs' | 'emas' | 'fibonacci' | 'supertrend' | 'trendSignals' | 'rejectedSetups';
export type Theme = 'dark' | 'light';

export interface Toast {
  id: string;
  title: string;
  body?: string;
  tone: 'bull' | 'bear' | 'info';
  level?: string; // STRONG, MEDIUM, EARLY
}

const DEFAULT_PREFS: AlertPreferences = {
  enabledTimeframes: ['M1', 'M5', 'M15', 'M30', 'H1', 'H4', 'D1'],
  minConfidence: 70,
  channels: { browserSound: true, webPush: false, telegram: false, discord: false, email: false },
};

const DEFAULT_EXTENDED_PREFS: AlertPreferencesExtended = {
  ...DEFAULT_PREFS,
  signalLevels: ['STRONG', 'TREND', 'MEDIUM', 'EARLY'],
  enabledTimeframesForLevels: {
    STRONG: ['M5', 'M15', 'H1'],
    TREND: ['M5', 'M15', 'H1'],
    MEDIUM: ['M5', 'M15', 'H1'],
    EARLY: ['M5', 'M15', 'H1'],
  },
};
void DEFAULT_EXTENDED_PREFS;

function loadPrefs(): AlertPreferencesExtended {
  const defaultMap: Record<SignalLevel, Timeframe[]> = {
    STRONG: ['M5', 'M15', 'H1'],
    TREND: ['M5', 'M15', 'H1'],
    MEDIUM: ['M5', 'M15', 'H1'],
    EARLY: ['M5', 'M15', 'H1'],
  };
  try {
    const raw = localStorage.getItem(PREFS_KEY);
    if (!raw) return { ...DEFAULT_PREFS, signalLevels: ['STRONG', 'TREND', 'MEDIUM', 'EARLY'], enabledTimeframesForLevels: defaultMap };
    const parsed: unknown = JSON.parse(raw);
    if (typeof parsed !== 'object' || parsed === null) return { ...DEFAULT_PREFS, signalLevels: ['STRONG', 'TREND', 'MEDIUM', 'EARLY'], enabledTimeframesForLevels: defaultMap };
    const value = parsed as Partial<AlertPreferencesExtended>;
    const timeframes = Array.isArray(value.enabledTimeframes)
      ? Array.from(new Set([...value.enabledTimeframes.map((tf) => timeframeOf(tf, 'M15')), 'M1', 'M5'] as Timeframe[]))
      : DEFAULT_PREFS.enabledTimeframes;
    const channels = value.channels ?? DEFAULT_PREFS.channels;
    const signalLevels = value.signalLevels ?? ['STRONG', 'TREND', 'MEDIUM', 'EARLY'];
    const enabledTimeframesForLevels: Record<SignalLevel, Timeframe[]> = {
      STRONG: value.enabledTimeframesForLevels?.STRONG ?? ['M5', 'M15', 'H1'],
      TREND: value.enabledTimeframesForLevels?.TREND ?? ['M5', 'M15', 'H1'],
      MEDIUM: value.enabledTimeframesForLevels?.MEDIUM ?? ['M5', 'M15', 'H1'],
      EARLY: value.enabledTimeframesForLevels?.EARLY ?? ['M5', 'M15', 'H1'],
    };
    return {
      enabledTimeframes: timeframes.length ? timeframes : [...DEFAULT_PREFS.enabledTimeframes],
      minConfidence: typeof value.minConfidence === 'number' ? value.minConfidence : DEFAULT_PREFS.minConfidence,
      channels: {
        browserSound: channels.browserSound ?? DEFAULT_PREFS.channels.browserSound,
        webPush: channels.webPush ?? DEFAULT_PREFS.channels.webPush,
        telegram: channels.telegram ?? DEFAULT_PREFS.channels.telegram,
        discord: channels.discord ?? DEFAULT_PREFS.channels.discord,
        email: channels.email ?? DEFAULT_PREFS.channels.email,
      },
      signalLevels,
      enabledTimeframesForLevels,
    };
  } catch {
    return { ...DEFAULT_PREFS, signalLevels: ['STRONG', 'TREND', 'MEDIUM', 'EARLY'], enabledTimeframesForLevels: defaultMap };
  }
}

function loadTheme(): Theme {
  try {
    return localStorage.getItem(THEME_KEY) === 'light' ? 'light' : 'dark';
  } catch {
    return 'dark';
  }
}

function sortCandles(candles: Candle[]): Candle[] {
  return candles.sort((a, b) => a.time - b.time);
}

function upsertCandle(list: Candle[], incoming: Candle): Candle[] {
  const index = list.findIndex((c) => c.time === incoming.time);
  if (index === -1) {
    const next = sortCandles([...list, incoming]);
    return next.length > 500 ? next.slice(next.length - 500) : next;
  }
  const next = list.slice();
  next[index] = { ...next[index], ...incoming, closed: incoming.closed || next[index].closed };
  return next;
}

const candleControllers = new Map<Timeframe, AbortController>();
let bootstrapController: AbortController | null = null;

interface AppState {
  candlesByTimeframe: Partial<Record<Timeframe, Candle[]>>;
  candleLoading: Partial<Record<Timeframe, boolean>>;
  activeTimeframe: Timeframe;
  signals: Signal[];
  noTrades: NoTrade[];
  stats: Stats | null;
  calendar: EconomicEvent[];
  settings: PublicSettings;
  prefs: AlertPreferences;
  overlays: Record<OverlayKey, boolean>;
  selectedSignalId: string | null;
  wsStatus: WSStatus;
  wsLastMessageAt: number;
  lastTickTime: number;
  marketStatus: MarketStatus | null;
  token: string | null;
  user: AuthUser | null;
  demoMode: boolean;
  booted: boolean;
  theme: Theme;
  toasts: Toast[];
  alertPreferences: AlertPreferencesExtended;

  setActiveTimeframe: (tf: Timeframe) => void;
  setCandles: (tf: Timeframe, candles: Candle[]) => void;
  loadCandles: (tf: Timeframe, force?: boolean) => Promise<void>;
  bootstrap: () => Promise<void>;
  applyCandle: (candle: Candle) => void;
  applyTicks: (ticks: Tick[]) => void;
  applyTick: (tick: Tick) => void;
  applySignal: (signal: Signal) => void;
  updateSignalStatus: (id: string, status: SignalStatus, outcomePips?: number) => void;
  setSignals: (signals: Signal[]) => void;
  applyNoTrade: (noTrade: NoTrade) => void;
  setNoTrades: (items: NoTrade[]) => void;
  setStats: (stats: Stats | null) => void;
  setCalendar: (calendar: EconomicEvent[]) => void;
  setSettings: (settings: PublicSettings) => void;
  setPrefs: (prefs: AlertPreferences) => void;
  setAlertPreferences: (prefs: AlertPreferencesExtended) => void;
  toggleOverlay: (key: OverlayKey) => void;
  setOverlays: (partial: Partial<Record<OverlayKey, boolean>>) => void;
  selectSignal: (id: string | null) => void;
  setWsStatus: (status: WSStatus) => void;
  noteWsMessage: (ts: number) => void;
  setMarketStatus: (status: MarketStatus) => void;
  setAuth: (token: string, user?: AuthUser) => void;
  clearAuth: () => void;
  setDemoMode: (on: boolean) => void;
  setTheme: (theme: Theme) => void;
  pushToast: (toast: Omit<Toast, 'id'>) => void;
  dismissToast: (id: string) => void;
}


function mergeSignals(existing: Signal[], incoming: Signal[]): Signal[] {
  const byId = new Map<string, Signal>();
  for (const s of existing) byId.set(s.id, s);
  for (const s of incoming) byId.set(s.id, s);
  return Array.from(byId.values()).sort((a, b) => b.time - a.time).slice(0, 1000);
}

function mergeNoTrades(existing: NoTrade[], incoming: NoTrade[]): NoTrade[] {
  const byId = new Map<string, NoTrade>();
  for (const n of existing) byId.set(n.id, n);
  for (const n of incoming) byId.set(n.id, n);
  const perTfCount = new Map<string, number>();
  const kept: NoTrade[] = [];
  const sorted = Array.from(byId.values()).sort((a, b) => b.time - a.time);
  for (const item of sorted) {
    const count = perTfCount.get(item.timeframe) ?? 0;
    if (count >= 300) continue;
    perTfCount.set(item.timeframe, count + 1);
    kept.push(item);
    if (kept.length >= 1000) break;
  }
  return kept;
}

export const useStore = create<AppState>((set, get) => ({
  candlesByTimeframe: {},
  candleLoading: {},
  activeTimeframe: 'M15',
  signals: [],
  noTrades: [],
  stats: null,
  calendar: [],
  settings: {
    minConfluence: 70,
    minMlConfidence: 65,
    newsBlockMinutes: 30,
    timeframes: [...TIMEFRAMES],
  },
  prefs: loadPrefs(),
  alertPreferences: loadPrefs(),
  overlays: { srZones: false, orderBlocks: false, fvgs: false, emas: true, fibonacci: false, supertrend: true, trendSignals: true, rejectedSetups: true },
  selectedSignalId: null,
  wsStatus: 'connecting',
  wsLastMessageAt: 0,
  lastTickTime: 0,
  marketStatus: null,
  token: getToken(),
  user: null,
  demoMode: false,
  booted: false,
  theme: loadTheme(),
  toasts: [],

  setActiveTimeframe: (tf) => set({ activeTimeframe: tf }),

  setCandles: (tf, candles) =>
    set((state) => ({
      candlesByTimeframe: { ...state.candlesByTimeframe, [tf]: sortCandles([...candles]).slice(-500) },
    })),

  loadCandles: async (tf, force = false) => {
    const existing = candleControllers.get(tf);
    if (existing && !force) return;
    existing?.abort();
    const controller = new AbortController();
    candleControllers.set(tf, controller);
    set((state) => ({ candleLoading: { ...state.candleLoading, [tf]: true } }));
    try {
      const [candlesRes, sigsRes, ntRes] = await Promise.allSettled([
        getCandles(tf, { limit: 500, signal: controller.signal }),
        getSignals({ timeframe: tf, limit: 500, signal: controller.signal }),
        getNoTrade({ timeframe: tf, limit: 500, signal: controller.signal }),
      ]);
      if (controller.signal.aborted) return;
      if (candlesRes.status === 'fulfilled') {
        get().setCandles(tf, candlesRes.value);
      } else if (isNetworkError(candlesRes.reason)) {
        get().setCandles(tf, []);
        set({ demoMode: true });
      } else {
        get().setCandles(tf, []);
      }
      if (sigsRes.status === 'fulfilled' && sigsRes.value.length) {
        set((state) => ({ signals: mergeSignals(state.signals, sigsRes.value) }));
      }
      if (ntRes.status === 'fulfilled' && ntRes.value.length) {
        set((state) => ({ noTrades: mergeNoTrades(state.noTrades, ntRes.value) }));
      }
    } catch (error) {
      if (controller.signal.aborted) return;
      if (isNetworkError(error)) {
        get().setCandles(tf, []);
        set({ demoMode: true });
      } else {
        get().setCandles(tf, []);
      }
    } finally {
      if (candleControllers.get(tf) === controller) candleControllers.delete(tf);
      set((state) => ({ candleLoading: { ...state.candleLoading, [tf]: false } }));
    }
  },

  bootstrap: async () => {
    bootstrapController?.abort();
    const controller = new AbortController();
    bootstrapController = controller;
    const signal = controller.signal;
    const activeTf = get().activeTimeframe;

    const settled = await Promise.allSettled([
      getSignals({ limit: 500, signal }),
      getNoTrade({ timeframe: activeTf, limit: 300, signal }),
      getStats(signal),
      getCalendar(signal),
      getSettings(signal),
    ]);
    if (signal.aborted) return;

    const [signals, noTrades, stats, calendar, settings] = settled;
    let offline = false;
    const patch: Partial<AppState> = { stats: null, calendar: [] };
    if (signals.status === 'fulfilled') patch.signals = mergeSignals(get().signals, signals.value);
    else if (isNetworkError(signals.reason)) offline = true;
    if (noTrades.status === 'fulfilled') patch.noTrades = mergeNoTrades(get().noTrades, noTrades.value);
    else if (isNetworkError(noTrades.reason)) offline = true;
    if (stats.status === 'fulfilled') patch.stats = stats.value;
    else if (isNetworkError(stats.reason)) offline = true;
    if (calendar.status === 'fulfilled') patch.calendar = calendar.value;
    else if (isNetworkError(calendar.reason)) offline = true;
    if (settings.status === 'fulfilled') patch.settings = settings.value;
    else if (isNetworkError(settings.reason)) offline = true;

    set({ ...patch, booted: true, demoMode: get().demoMode || offline });
  },

  applyCandle: (candle) =>
    set((state) => {
      const tf = candle.timeframe;
      const list = state.candlesByTimeframe[tf];
      if (!list?.length) return state;
      return { candlesByTimeframe: { ...state.candlesByTimeframe, [tf]: upsertCandle(list, candle) } };
    }),

  applyTicks: (ticks) =>
    set((state) => {
      if (!ticks.length) return state;
      const tf = state.activeTimeframe;
      const step = TIMEFRAME_SECONDS[tf];
      let candles = state.candlesByTimeframe[tf] ?? [];
      let lastTickTime = state.lastTickTime;
      let latest: Tick | null = null;

      for (const tick of ticks) {
        if (tick.time <= lastTickTime) continue;
        lastTickTime = tick.time;
        latest = tick;
        const mid = tick.price ?? (tick.bid + tick.ask) / 2;
        const price = mid || candles[candles.length - 1]?.close || 0;
        if (price <= 0) continue;
        const bucket = Math.floor(tick.time / step) * step;
        const last = candles[candles.length - 1];
        if (!last || bucket > last.time) {
          const closedPrev = last && !last.closed
            ? [...candles.slice(0, -1), { ...last, closed: true }]
            : candles;
          candles = [...closedPrev, {
            symbol: tick.symbol || 'XAUUSD', timeframe: tf, time: bucket,
            open: last?.close ?? price, high: Math.max(last?.close ?? price, price),
            low: Math.min(last?.close ?? price, price), close: price,
            volume: tick.volume ?? 0, closed: false,
          }].slice(-500);
        } else {
          const index = candles.findIndex((c) => c.time === bucket);
          if (index === -1) continue;
          const current = candles[index];
          const next = candles.slice();
          next[index] = {
            ...current,
            close: price,
            high: Math.max(current.high, price),
            low: Math.min(current.low, price),
            volume: current.volume + (tick.volume ?? 0),
          };
          candles = next;
        }
      }

      const latestPrice = latest ? (latest.price ?? (latest.bid + latest.ask) / 2) : 0;
      const previous = state.marketStatus;
      const marketStatus = latest && latestPrice > 0 && previous
        ? { ...previous, price: latestPrice, bid: latest.bid, ask: latest.ask, updatedAt: latest.time }
        : previous;
      const candlesChanged = candles !== state.candlesByTimeframe[tf];
      if (!candlesChanged && marketStatus === previous && latest === null) return state;
      return {
        lastTickTime,
        ...(candlesChanged ? { candlesByTimeframe: { ...state.candlesByTimeframe, [tf]: candles } } : {}),
        ...(marketStatus !== previous ? { marketStatus } : {}),
      };
    }),

  applyTick: (tick) => get().applyTicks([tick]),

  applySignal: (signal) =>
    set((state) => {
      const exists = state.signals.some((item) => item.id === signal.id);
      const signals = exists
        ? state.signals.map((item) => item.id === signal.id ? signal : item)
        : [signal, ...state.signals];
      signals.sort((a, b) => b.time - a.time);
      signals.splice(500);

      // Notify: toast + sound + browser notification for new active signals
      const level = (signal.signalLevel || 'STRONG') as SignalLevel;
      const enabledTf = state.alertPreferences.enabledTimeframesForLevels[level] ?? state.alertPreferences.enabledTimeframes;
      const matchTf = enabledTf.includes(signal.timeframe);
      const matchLevel = state.alertPreferences.signalLevels.includes(level);
      const minConf = typeof state.alertPreferences.minConfidence === 'number'
        ? state.alertPreferences.minConfidence
        : 70;
      const matchConf = signal.confidence >= minConf;

      // Only notify for OPEN signals (new entries)
      let nextToasts = state.toasts;
      if (signal.status === 'OPEN' && matchTf && matchLevel && matchConf) {
        const tone = signal.direction === 'BUY' ? 'bull' : 'bear';
        const title = `${signal.direction} ${level} signal · ${signal.timeframe}`;
        const body = `Entry ${formatPrice(signal.entry)} | SL ${formatPrice(signal.sl)} | TP1 ${formatPrice(signal.tp1)}`;

        const toast: Toast = {
          id: `${Date.now()}-${Math.random().toString(36).slice(2, 8)}`,
          title,
          body,
          tone,
          level,
        };
        nextToasts = [...state.toasts, toast].slice(-4);

        // Play sound (via stored preference)
        if (state.prefs.channels.browserSound) {
          // Use a simple beep without needing audio context ref through set
          // The useSound hook already handles this; we just mark for re-render
          // Actual beep played via useSound in component
        }

        // Browser notification
        if (Notification.permission === 'granted') {
          try {
            notifySignal(signal);
          } catch {
            /* notification failed, toast still works */
          }
        }
      }

      return {
        signals,
        selectedSignalId: state.selectedSignalId ?? signal.id,
        toasts: nextToasts,
      };
    }),

  updateSignalStatus: (id, status, outcomePips) =>
    set((state) => ({
      signals: state.signals.map((s) =>
        s.id === id ? { ...s, status, outcomePips: outcomePips ?? s.outcomePips } : s,
      ),
    })),

  setSignals: (signals) => set({ signals: mergeSignals([], signals) }),

  applyNoTrade: (noTrade) =>
    set((state) => ({ noTrades: mergeNoTrades(state.noTrades, [noTrade]) })),

  setNoTrades: (items) => set((state) => ({ noTrades: mergeNoTrades(state.noTrades, items) })),
  setStats: (stats) => set({ stats }),
  setCalendar: (calendar) => set({ calendar }),
  setSettings: (settings) => set({ settings }),

  setPrefs: (prefs) => {
    try {
      localStorage.setItem(PREFS_KEY, JSON.stringify(prefs));
    } catch {
      /* no-op */
    }
    set((state) => ({
      prefs,
      alertPreferences: {
        ...state.alertPreferences,
        enabledTimeframes: prefs.enabledTimeframes,
        minConfidence: prefs.minConfidence,
        channels: prefs.channels,
      },
    }));
  },

  setAlertPreferences: (prefs: AlertPreferencesExtended) => {
    try {
      localStorage.setItem(PREFS_KEY, JSON.stringify(prefs));
    } catch {
      /* no-op */
    }
    set({
      prefs: {
        enabledTimeframes: prefs.enabledTimeframes,
        minConfidence: prefs.minConfidence,
        channels: prefs.channels,
      },
      alertPreferences: prefs,
    });
  },

  toggleOverlay: (key) => set((state) => ({ overlays: { ...state.overlays, [key]: !state.overlays[key] } })),
  setOverlays: (partial) => set((state) => ({ overlays: { ...state.overlays, ...partial } })),
  selectSignal: (id) => set({ selectedSignalId: id }),
  setWsStatus: (wsStatus) => set({ wsStatus }),
  noteWsMessage: (ts) => set({ wsLastMessageAt: ts }),
  setMarketStatus: (marketStatus) => set((state) => {
    const current = state.marketStatus;
    if (!current || current.updatedAt <= marketStatus.updatedAt) return { marketStatus };
    return {
      marketStatus: {
        ...marketStatus,
        price: current.price, bid: current.bid, ask: current.ask, updatedAt: current.updatedAt,
      },
    };
  }),

  setAuth: (token, user) => {
    try {
      localStorage.setItem('xau_token', token);
      if (user) localStorage.setItem('xau_user', JSON.stringify(user));
    } catch {
      /* no-op */
    }
    set({ token, user: user ?? null });
  },

  clearAuth: () => {
    try {
      localStorage.removeItem('xau_token');
      localStorage.removeItem('xau_user');
    } catch {
      /* no-op */
    }
    set({ token: null, user: null });
  },

  setDemoMode: (demoMode) => set({ demoMode }),
  setTheme: (theme) => {
    try {
      localStorage.setItem(THEME_KEY, theme);
    } catch {
      /* no-op */
    }
    set({ theme });
  },

  pushToast: (toast) =>
    set((state) => ({ toasts: [...state.toasts, { ...toast, id: `${Date.now()}-${Math.random().toString(36).slice(2, 8)}` }].slice(-4) })),
  dismissToast: (id) => set((state) => ({ toasts: state.toasts.filter((t) => t.id !== id) })),
}));

/** Convenience selectors keep component subscriptions narrow. */
export const selectActiveCandles = (state: AppState): Candle[] => state.candlesByTimeframe[state.activeTimeframe] ?? [];
export const selectSelectedSignal = (state: AppState): Signal | null =>
  state.signals.find((s) => s.id === state.selectedSignalId) ?? null;
export const selectOverlayKeys = (state: AppState): OverlayKey[] =>
  (Object.keys(state.overlays) as OverlayKey[]).filter((key) => state.overlays[key]);
export const ALL_TIMEFRAMES = TIMEFRAMES;
