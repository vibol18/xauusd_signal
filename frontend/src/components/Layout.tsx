import type { ReactNode } from 'react';
import { BarChart3, LayoutDashboard, Settings2, Waves } from 'lucide-react';
import type { PageKey } from '@/types';
import { TopBar } from '@/components/TopBar';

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
  return (
    <div className="min-h-screen bg-bg text-fg">
      <TopBar page={page} onNavigate={onNavigate} onToggleTheme={onToggleTheme} onLogin={onLogin} onLogout={onLogout} />
      <main className="mx-auto max-w-[1600px] px-3 pb-24 pt-4 sm:px-5 sm:pt-5 md:pb-10 lg:px-8">{children}</main>
      <nav className="fixed bottom-0 left-0 right-0 z-30 border-t border-line bg-bg/95 pb-[env(safe-area-inset-bottom)] backdrop-blur-xl md:hidden" aria-label="Mobile navigation">
        <div className="grid grid-cols-4">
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
