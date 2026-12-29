import type { ReactNode } from 'react';
import { BarChart3, LayoutDashboard, Settings2, Waves } from 'lucide-react';
import type { PageKey } from '@/types';
import { TopBar } from '@/components/TopBar';
import { useStore } from '@/store/useStore';

const UI_VERSION = import.meta.env.DEV
  ? `dev@${new Date().toISOString().slice(11, 19)} UTC`
  : (typeof __UI_BUILD_STAMP__ !== 'undefined' ? __UI_BUILD_STAMP__ : '1.0.0');

const TABS: Array<{ key: PageKey; label: string; icon: typeof LayoutDashboard }> = [
  { key: 'dashboard', label: 'Dashboard', icon: LayoutDashboard },
  { key: 'signals', label: 'Signals', icon: Waves },
  { key: 'performance', label: 'Performance', icon: BarChart3 },
  { key: 'concepts', label: 'Concepts', icon: LayoutDashboard },
  { key: 'settings', label: 'Settings', icon: Settings2 },
];

interface LayoutProps {
  page: PageKey;
  onNavigate: (page: PageKey) => void;
  onToggleTheme: () => void;
  onLogin: () => void;
  onLogout: () => void;
  children: ReactNode;
}

export function Layout({ page, onNavigate, onToggleTheme, onLogin, onLogout, children }: LayoutProps) {
  const settingsVersion = useStore((state) => state.settings.version);
  const marketStatus = useStore((state) => state.marketStatus);
  const wsStatus = useStore((state) => state.wsStatus);
  return (
    <div className="min-h-screen bg-bg text-fg">
      <TopBar page={page} onNavigate={onNavigate} onToggleTheme={onToggleTheme} onLogin={onLogin} onLogout={onLogout} />
      <main className="mx-auto max-w-[1600px] px-3 pb-8 pt-4 sm:px-5 sm:pt-5 lg:px-8">{children}</main>
      <footer className="mb-16 border-t border-line bg-panel/80 px-3 py-2 text-[11px] text-muted sm:px-5 md:mb-0 lg:px-8">
        <div className="mx-auto flex max-w-[1600px] flex-wrap items-center justify-between gap-2">
          <span>Educational analysis only. Not financial advice. Signals can be wrong. Never risk money you can&apos;t afford to lose.</span>
          <span className="font-mono text-[10px] text-fg">
            TZ UTC · WS {wsStatus} · {marketStatus?.source || 'feed'} · UI {UI_VERSION} · API {settingsVersion ?? 'offline'}
          </span>
        </div>
      </footer>
      <nav className="fixed bottom-0 left-0 right-0 z-30 border-t border-line bg-bg/95 pb-[env(safe-area-inset-bottom)] backdrop-blur-xl md:hidden" aria-label="Mobile navigation">
        <div className="grid grid-cols-5">
          {TABS.map(({ key, label, icon: Icon }) => (
            <button key={key} type="button" onClick={() => onNavigate(key)}
              aria-current={page === key ? 'page' : undefined}
              className={`flex flex-col items-center gap-1 py-2.5 text-[10px] font-semibold transition-colors ${
                page === key ? 'text-gold' : 'text-muted'
              }`}>
              <Icon size={18} />
              <span>{label}</span>
            </button>
          ))}
        </div>
      </nav>
    </div>
  );
}
