import { useEffect, useState } from 'react';
import { BarChart3, Gem, LayoutDashboard, LogIn, LogOut, Moon, RadioTower, Sun, TestTube2, Waves } from 'lucide-react';
import type { PageKey } from '@/types';
import { formatPrice } from '@/lib/format';
import { selectActiveCandles, useStore } from '@/store/useStore';
import { DebugPanel } from '@/components/DebugPanel';

const NAV: Array<{ key: PageKey; label: string; icon: typeof LayoutDashboard }> = [
  { key: 'dashboard', label: 'Dashboard', icon: LayoutDashboard },
  { key: 'signals', label: 'Signals', icon: Waves },
  { key: 'performance', label: 'Performance', icon: BarChart3 },
];

interface TopBarProps {
  page: PageKey;
  onNavigate: (page: PageKey) => void;
  onToggleTheme: () => void;
  onLogin: () => void;
  onLogout: () => void;
}

export function TopBar({ page, onNavigate, onToggleTheme, onLogin, onLogout }: TopBarProps) {
  const lastMessageAt = useStore((state) => state.wsLastMessageAt);
  const marketStatus = useStore((state) => state.marketStatus);
  const wsStatus = useStore((state) => state.wsStatus);
  const dailyCandles = useStore((state) => state.candlesByTimeframe.D1 ?? []);
  const activeCandles = useStore(selectActiveCandles);
  const token = useStore((state) => state.token);
  const user = useStore((state) => state.user);
  const theme = useStore((state) => state.theme);
  const [now, setNow] = useState(() => Date.now());
  const [isDebugOpen, setIsDebugOpen] = useState(false);

  useEffect(() => {
    const timer = window.setInterval(() => setNow(Date.now()), 5000);
    return () => window.clearInterval(timer);
  }, []);

  const price = marketStatus?.price ?? 0;
  const offline = wsStatus === 'closed';
  const reason = offline
    ? 'No data: backend offline'
    : marketStatus?.reason ?? (price <= 0 ? 'No data: waiting for a live tick' : '');
  const lastSeen = lastMessageAt ? Math.max(0, Math.round((now - lastMessageAt) / 1000)) : null;
  const state = marketStatus?.state ?? 'connecting';
  const statusLabel = offline
    ? price > 0 ? 'STALE' : 'NO DATA'
    : reason && price <= 0 ? 'NO DATA'
      : state === 'stale' ? 'STALE' : state === 'live' ? 'LIVE' : 'CONNECTING';
  const statusDot = statusLabel === 'LIVE' ? 'bg-bull' : statusLabel === 'CONNECTING' ? 'bg-gold' : 'bg-bear';
  const updatedAt = marketStatus?.updatedAt
    ? new Date(marketStatus.updatedAt * 1000).toLocaleTimeString()
    : null;
  const reference = dailyCandles.length
    ? dailyCandles[dailyCandles.length - 1].open
    : activeCandles.length ? activeCandles[0].close : 0;
  const change = price > 0 && reference > 0 ? price - reference : 0;
  const changePct = reference > 0 ? (change / reference) * 100 : 0;

  return (
    <header className="sticky top-0 z-30 border-b border-line bg-bg/90 backdrop-blur-xl">
      <div className="mx-auto flex h-14 max-w-[1600px] items-center gap-3 px-3 sm:h-16 sm:px-5 lg:px-8">
        <button type="button" onClick={() => onNavigate('dashboard')} className="flex shrink-0 items-center gap-2" aria-label="Go to dashboard">
          <span className="flex h-8 w-8 items-center justify-center rounded-lg border border-gold/40 bg-gold/10 text-gold">
            <Gem size={18} />
          </span>
          <span className="text-left">
            <span className="block text-sm font-extrabold tracking-[0.18em] text-fg">AURUM</span>
            <span className="hidden font-mono text-[9px] tracking-widest text-muted sm:block">XAUUSD SIGNALS</span>
          </span>
        </button>

        <nav className="ml-4 hidden items-center gap-1 md:flex" aria-label="Main navigation">
          {NAV.map(({ key, label, icon: Icon }) => (
            <button key={key} type="button" onClick={() => onNavigate(key)}
              aria-current={page === key ? 'page' : undefined}
              className={`inline-flex items-center gap-1.5 rounded-lg px-3 py-2 text-xs font-semibold transition-colors ${
                page === key ? 'bg-gold/15 text-gold' : 'text-muted hover:bg-elevated hover:text-fg'
              }`}>
              <Icon size={14} /> {label}
            </button>
          ))}
        </nav>

        <div className="ml-auto flex items-center gap-2">
          {(
            <div className="hidden flex-col gap-0.5 rounded-lg border border-line bg-elevated/60 px-2.5 py-1.5 sm:flex">
              <div className="flex items-baseline gap-1.5">
                <span className="font-mono text-[10px] text-muted">XAUUSD</span>
                <span className="font-mono text-xs font-bold text-fg">{price > 0 ? formatPrice(price) : '—'}</span>
                {change !== 0 && (
                  <span className={`font-mono text-[9px] ${change > 0 ? 'text-bull' : 'text-bear'}`}>
                    {change > 0 ? '+' : ''}{formatPrice(change)} ({changePct > 0 ? '+' : ''}{changePct.toFixed(2)}%)
                  </span>
                )}
                <span className="font-mono text-[9px] text-muted">{updatedAt ? `updated ${updatedAt}` : 'no tick'}</span>
              </div>
              {reason && <span className="font-mono text-[9px] text-warn">{reason}</span>}
            </div>
          )}

          <div className="inline-flex items-center gap-1.5 rounded-full border px-2 py-1 text-[10px] font-bold uppercase tracking-wide"
            title={reason || (lastSeen !== null ? `Last message ${lastSeen}s ago` : undefined)}>
            <span className="relative flex h-2 w-2">
              {statusLabel === 'LIVE' && <span className="absolute inline-flex h-full w-full animate-pulse-ring rounded-full bg-bull" />}
              <span className={statusDot} />
            </span>
            <span className="sm:inline">{statusLabel}</span>
            {statusLabel !== 'LIVE' && <RadioTower size={11} className="animate-pulse" />}
            {lastSeen !== null && statusLabel !== 'LIVE' && <span className="hidden font-mono lg:inline">{lastSeen}s</span>}
          </div>

          <button type="button" onClick={onToggleTheme} aria-label={theme === 'dark' ? 'Switch to light theme' : 'Switch to dark theme'}
            className="rounded-lg border border-line bg-elevated/60 p-2 text-muted transition-colors hover:text-fg">
            {theme === 'dark' ? <Sun size={15} /> : <Moon size={15} />}
          </button>

          {token ? (
            <div className="flex items-center gap-1">
              <span className="hidden max-w-32 truncate rounded-lg border border-line bg-elevated/60 px-2 py-1.5 font-mono text-[10px] text-fg lg:inline">
                {user?.email ?? 'viewer'}
              </span>
              <button type="button" onClick={onLogout} aria-label="Sign out"
                className="rounded-lg border border-line bg-elevated/60 p-2 text-muted transition-colors hover:text-bear">
                <LogOut size={15} />
              </button>
              {user?.role === 'admin' && (
                <button
                  type="button"
                  onClick={() => setIsDebugOpen(true)}
                  className="rounded-md px-2 py-1 font-mono text-[10px] font-semibold text-gold transition-colors hover:bg-gold/20"
                  aria-label="Open analysis debug panel"
                >
                  <TestTube2 size={12} /> Debug
                </button>
              )}
            </div>
          ) : (
            <button type="button" onClick={onLogin}
              className="inline-flex items-center gap-1 rounded-lg border border-gold/40 bg-gold/10 px-2.5 py-1.5 text-[11px] font-semibold text-gold transition-colors hover:bg-gold/20">
              <LogIn size={13} /> <span className="hidden sm:inline">Sign in</span>
            </button>
          )}
        </div>
      </div>
      <DebugPanel isOpen={isDebugOpen} setIsOpen={setIsDebugOpen} />
    </header>
  );
}
