import { useCallback, useEffect, useRef, useState } from 'react';
import { CheckCircle2, Info, X, XCircle } from 'lucide-react';
import type { PageKey, Tick, WSMessage } from '@/types';
import { getSettings, isNetworkError, UNAUTHORIZED_EVENT } from '@/lib/api';
import { alertMessage, formatConfidence, formatPrice } from '@/lib/format';
import { notifySignal, useSound } from '@/hooks/useSound';
import { useWebSocket } from '@/hooks/useWebSocket';
import { Layout } from '@/components/Layout';
import { Login } from '@/components/Login';
import { PriceChart } from '@/components/PriceChart';
import { SignalFeed } from '@/components/SignalFeed';
import { NoTradePanel } from '@/components/NoTradePanel';
import { SignalDetailModal } from '@/components/SignalDetailModal';
import { StatsDashboard } from '@/components/StatsDashboard';
import { EconomicCalendar } from '@/components/EconomicCalendar';
import { SettingsPanel } from '@/components/SettingsPanel';
import { ConceptsDrawer } from '@/components/ConceptsDrawer';
import { useStore } from '@/store/useStore';

export default function App() {
  const [page, setPage] = useState<PageKey>('dashboard');
  const [allowed, setAllowed] = useState(false);
  const [checkingAuth, setCheckingAuth] = useState(true);
  const [demoAccess, setDemoAccess] = useState(false);

  const token = useStore((state) => state.token);
  const activeTimeframe = useStore((state) => state.activeTimeframe);
  const demoMode = useStore((state) => state.demoMode);
  const theme = useStore((state) => state.theme);
  const toasts = useStore((state) => state.toasts);
  const stats = useStore((state) => state.stats);
  const selectSignal = useStore((state) => state.selectSignal);
  const toggleTheme = useStore((state) => state.setTheme);
  const clearAuth = useStore((state) => state.clearAuth);
  const { playSignalBeep } = useSound();

  const toastTimers = useRef(new Map<string, number>());
  const pendingTicks = useRef<Tick[]>([]);
  const tickFrame = useRef<number | null>(null);

  const flushTicks = useCallback(() => {
    tickFrame.current = null;
    const ticks = pendingTicks.current;
    pendingTicks.current = [];
    if (!ticks.length) return;
    const state = useStore.getState();
    state.applyTicks(ticks);
    state.noteWsMessage(Date.now());
  }, []);

  useEffect(() => () => {
    if (tickFrame.current !== null) window.cancelAnimationFrame(tickFrame.current);
  }, []);

  // Decide whether to show the login gate. If the backend is unreachable,
  // fall back to read-only demo mode so the dashboard remains viewable.
  useEffect(() => {
    if (token) { setAllowed(true); setCheckingAuth(false); return; }
    const controller = new AbortController();
    let cancelled = false;
    getSettings(controller.signal)
      .catch((error: unknown) => {
        if (cancelled || controller.signal.aborted) return;
        if (isNetworkError(error)) {
          useStore.getState().setDemoMode(true);
          setDemoAccess(true);
          setAllowed(true);
        }
      })
      .finally(() => { if (!cancelled) setCheckingAuth(false); });
    return () => { cancelled = true; controller.abort(); };
  }, [token]);

  useEffect(() => {
    const onUnauthorized = () => {
      clearAuth();
      setDemoAccess(false);
      setAllowed(false);
    };
    window.addEventListener(UNAUTHORIZED_EVENT, onUnauthorized);
    return () => window.removeEventListener(UNAUTHORIZED_EVENT, onUnauthorized);
  }, [clearAuth]);

  useEffect(() => {
    document.documentElement.classList.toggle('dark', theme === 'dark');
    document.documentElement.classList.toggle('light', theme === 'light');
    document.querySelector('meta[name="theme-color"]')?.setAttribute('content', theme === 'dark' ? '#0b0e14' : '#f5f6f8');
  }, [theme]);

  const loadAll = useCallback(async () => {
    await useStore.getState().bootstrap();
  }, []);

  useEffect(() => {
    if (!allowed) return;
    void loadAll();
  }, [allowed, token, loadAll]);

  useEffect(() => {
    if (!allowed) return;
    const state = useStore.getState();
    void state.loadCandles(activeTimeframe);
    const retry = window.setInterval(() => {
      if (!useStore.getState().candlesByTimeframe[activeTimeframe]?.length) {
        void useStore.getState().loadCandles(activeTimeframe, true);
      }
    }, 10_000);
    return () => window.clearInterval(retry);
  }, [allowed, activeTimeframe]);

  const handleMessage = useCallback((message: WSMessage) => {
    if (message.type === 'tick') {
      pendingTicks.current.push(message.data);
      if (tickFrame.current === null) tickFrame.current = window.requestAnimationFrame(flushTicks);
      return;
    }
    const state = useStore.getState();
    state.noteWsMessage(message.ts);
    switch (message.type) {
      case 'price':
        state.setMarketStatus(message.data);
        break;
      case 'candle':
        state.applyCandle(message.data);
        break;
      case 'signal': {
        const sig = message.data;
        const isNew = !state.signals.some((item) => item.id === sig.id);
        state.applySignal(sig);
        const isLive = !sig.isBacktest && sig.status !== 'REJECTED';
        const isTrend = sig.signalLevel === 'TREND';
        const passesConfidence = isTrend || sig.confidence >= state.prefs.minConfidence;
        if (isNew && isLive && passesConfidence && state.prefs.enabledTimeframes.includes(sig.timeframe)) {
          playSignalBeep(sig.direction);
          notifySignal(sig);
          const badge = isTrend ? 'TREND' : (sig.signalLevel || 'STRONG');
          const confPart = !isTrend && sig.confidence > 0 ? ` · ${formatConfidence(sig.confidence)}` : '';
          state.pushToast({
            title: `NEW ${sig.direction} · ${sig.timeframe} (${badge})${confPart}`,
            body: alertMessage(sig),
            tone: sig.direction === 'BUY' ? 'bull' : 'bear',
          });
        }
        break;
      }
      case 'noTrade':
        state.applyNoTrade(message.data);
        break;
      case 'heartbeat':
        break;
    }
  }, [flushTicks, playSignalBeep]);

  const { status: socketStatus } = useWebSocket({
    timeframes: allowed ? [activeTimeframe] : [],
    onMessage: handleMessage,
    enabled: allowed,
  });

  useEffect(() => {
    useStore.getState().setWsStatus(allowed ? socketStatus : 'connecting');
  }, [allowed, socketStatus]);

  useEffect(() => {
    toasts.forEach((toast) => {
      if (toastTimers.current.has(toast.id)) return;
      const timer = window.setTimeout(() => {
        useStore.getState().dismissToast(toast.id);
        toastTimers.current.delete(toast.id);
      }, 7000);
      toastTimers.current.set(toast.id, timer);
    });
  }, [toasts]);

  useEffect(() => {
    const timers = toastTimers.current;
    return () => { timers.forEach((timer) => window.clearTimeout(timer)); timers.clear(); };
  }, []);

  const onLoginSuccess = () => { setDemoAccess(false); setAllowed(true); };
  const onDemo = () => {
    useStore.getState().setDemoMode(true);
    setDemoAccess(true);
    setAllowed(true);
  };

  if (checkingAuth) {
    return (
      <div className="flex min-h-screen items-center justify-center bg-bg text-sm text-muted">
        <span className="animate-pulse">Loading dashboard…</span>
      </div>
    );
  }

  if (!allowed) {
    return (
      <div className="min-h-screen bg-bg">
        <Layout page="dashboard" onNavigate={() => undefined} onToggleTheme={() => toggleTheme(theme === 'dark' ? 'light' : 'dark')} onLogin={() => undefined} onLogout={() => undefined}>
          <Login onSuccess={onLoginSuccess} onDemo={onDemo} />
        </Layout>
      </div>
    );
  }

  return (
    <>
      <Layout
        page={page}
        onNavigate={setPage}
        onToggleTheme={() => toggleTheme(theme === 'dark' ? 'light' : 'dark')}
        onLogin={() => setAllowed(false)}
        onLogout={() => { clearAuth(); setDemoAccess(false); setAllowed(false); }}
      >
        {(demoMode || demoAccess) && (
          <div className="mb-4 flex items-start gap-2 rounded-xl border border-warn/35 bg-warn/10 px-3 py-2 text-[11px] leading-snug text-warn">
            <Info size={14} className="mt-0.5 shrink-0" />
            <span>
              Backend unavailable. No sample prices, candles, or signals are shown; the dashboard will reconnect automatically.
              {!token && ' Sign in to access account features.'}
            </span>
          </div>
        )}

        {page === 'dashboard' && (
          <div className="grid grid-cols-1 gap-4 xl:grid-cols-[minmax(0,1fr)_380px]">
            <div className="min-w-0 space-y-4">
              <PriceChart onSelectSignal={selectSignal} />
              <div className="grid grid-cols-2 gap-3 sm:grid-cols-4">
                {[
                  { label: 'Win rate', value: stats ? `${stats.winRate.toFixed(1)}%` : '—', tone: 'text-bull' },
                  { label: 'Profit factor', value: stats ? stats.profitFactor.toFixed(2) : '—', tone: 'text-gold' },
                  { label: 'Total pips', value: stats ? formatPrice(stats.totalPips) : '—', tone: 'text-info' },
                  { label: 'Signals', value: stats ? String(stats.totalSignals) : '—', tone: 'text-fg' },
                ].map((item) => (
                  <div key={item.label} className="rounded-xl border border-line bg-panel/70 p-3">
                    <p className="text-[10px] uppercase tracking-widest text-muted">{item.label}</p>
                    <p className={`mt-1 font-mono text-lg font-bold ${item.tone}`}>{item.value}</p>
                  </div>
                ))}
              </div>
            </div>
            <aside className="min-w-0 space-y-4">
              <SignalFeed />
              <NoTradePanel />
              <EconomicCalendar />
            </aside>
          </div>
        )}

        {page === 'signals' && (
          <div className="grid grid-cols-1 gap-4 xl:grid-cols-[minmax(0,1fr)_380px]">
            <SignalFeed />
            <div className="space-y-4">
              <NoTradePanel />
              <EconomicCalendar />
            </div>
          </div>
        )}

        {page === 'performance' && <StatsDashboard />}
        {page === 'settings' && <SettingsPanel />}
        {page === 'concepts' && <ConceptsDrawer />}
      </Layout>

      <SignalDetailModal />

      <div className="pointer-events-none fixed right-3 top-16 z-40 w-[min(22rem,calc(100vw-1.5rem))] space-y-2 sm:right-5">
        {toasts.map((toast) => {
          const icon = toast.tone === 'bull' ? <CheckCircle2 size={16} className="text-bull" />
            : toast.tone === 'bear' ? <XCircle size={16} className="text-bear" />
              : <Info size={16} className="text-info" />;
          return (
            <div key={toast.id} className="pointer-events-auto animate-slide-up rounded-xl border border-line bg-panel/95 p-3 shadow-panel backdrop-blur">
              <div className="flex items-start gap-2">
                <span className="mt-0.5 shrink-0">{icon}</span>
                <div className="min-w-0 flex-1">
                  <p className="text-xs font-bold text-fg">{toast.title}</p>
                  {toast.body && <pre className="thin-scrollbar mt-1 max-h-28 overflow-y-auto whitespace-pre-wrap font-mono text-[10px] leading-snug text-muted">{toast.body}</pre>}
                </div>
                <button type="button" onClick={() => useStore.getState().dismissToast(toast.id)} aria-label="Dismiss notification" className="text-muted hover:text-fg">
                  <X size={14} />
                </button>
              </div>
            </div>
          );
        })}
      </div>
    </>
  );
}
