import { useCallback, useEffect, useMemo, useState } from 'react';
import {
  Area, AreaChart, Bar, BarChart, CartesianGrid, Cell, ResponsiveContainer, Tooltip, XAxis, YAxis,
} from 'recharts';
import { Activity, RefreshCw, Target, TrendingDown, TrendingUp } from 'lucide-react';
import { TIMEFRAMES, STATUS_LABEL, STATUS_TONE, type BacktestReport, type Signal, type Timeframe, type TrendBacktestRow } from '@/types';
import { getSignals, getStats, postBacktest, postTrendBacktest } from '@/lib/api';
import { conceptLabel } from '@/types';
import { formatDateTime, formatPips, formatPrice } from '@/lib/format';
import { useStore } from '@/store/useStore';

const SPREAD_STORAGE_KEY = 'aurum:brokerCost';

function loadSavedBrokerCost(): { spreadPips: number; slippagePips: number } {
  try {
    const raw = localStorage.getItem(SPREAD_STORAGE_KEY);
    if (!raw) return { spreadPips: 30, slippagePips: 5 };
    const parsed = JSON.parse(raw) as Partial<{ spreadPips: number; slippagePips: number }>;
    const spreadPips = Number.isFinite(parsed.spreadPips) ? Math.max(0, Math.min(200, Number(parsed.spreadPips))) : 30;
    const slippagePips = Number.isFinite(parsed.slippagePips) ? Math.max(0, Math.min(100, Number(parsed.slippagePips))) : 5;
    return { spreadPips, slippagePips };
  } catch {
    return { spreadPips: 30, slippagePips: 5 };
  }
}

function formatPF(value: number): string {
  if (!Number.isFinite(value) || value >= 99.9) return '∞';
  return value.toFixed(2);
}

const GRID = 'rgba(148,163,184,0.10)';
const AXIS = '#7c879d';
const GOLD = '#d4a64a';
const BULL = '#16c784';
const BEAR = '#ea3943';
const INFO = '#5b9cf8';

const tooltipStyle = {
  background: '#111722',
  border: '1px solid rgba(148,163,184,0.22)',
  borderRadius: 10,
  fontSize: 11,
  color: '#e8ecf5',
};

function Kpi({ label, value, hint, tone }: { label: string; value: string; hint?: string; tone: 'gold' | 'bull' | 'bear' | 'info' }) {
  const toneClass = { gold: 'text-gold', bull: 'text-bull', bear: 'text-bear', info: 'text-info' }[tone];
  return (
    <div className="rounded-xl border border-line bg-elevated/50 p-3 sm:p-4">
      <p className="text-[10px] font-semibold uppercase tracking-widest text-muted">{label}</p>
      <p className={`mt-1 font-mono text-xl font-bold sm:text-2xl ${toneClass}`}>{value}</p>
      {hint && <p className="mt-0.5 text-[10px] text-muted">{hint}</p>}
    </div>
  );
}

function BacktestPanel({
  spreadPips,
  slippagePips,
  onSpreadChange,
  onSlippageChange,
  onPersisted,
}: {
  spreadPips: number;
  slippagePips: number;
  onSpreadChange: (v: number) => void;
  onSlippageChange: (v: number) => void;
  onPersisted: () => void;
}) {
  const settings = useStore((state) => state.settings);
  const pushToast = useStore((state) => state.pushToast);
  const [days, setDays] = useState(30);
  const [timeframe, setTimeframe] = useState<Timeframe>(settings.timeframes.includes('M15') ? 'M15' : settings.timeframes[0] ?? 'M15');
  const [balance, setBalance] = useState(10000);
  const [report, setReport] = useState<BacktestReport | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');

  const run = async () => {
    setBusy(true);
    setError('');
    try {
      const result = await postBacktest({
        days, timeframe, initialBalance: balance,
        spreadPips, slippagePips, outOfSampleOnly: true,
      });
      setReport(result);
      pushToast({ title: 'Out-of-sample backtest complete', body: `${result.totalTrades} trades · ${result.winRate.toFixed(1)}% win rate`, tone: 'info' });
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Backtest unavailable');
    } finally {
      setBusy(false);
    }
  };

  return (
    <section className="panel">
      <header className="border-b border-line px-3 py-2.5 sm:px-4">
        <h2 className="text-sm font-semibold text-fg">Out-of-Sample Backtest</h2>
        <p className="text-[11px] text-muted">Replays unseen candles strictly outside model training with spread &amp; slippage.</p>
      </header>
      <div className="p-3 sm:p-4">
        <div className="grid grid-cols-3 gap-2">
          <label className="text-[10px] uppercase tracking-wider text-muted">
            Days
            <input type="number" min={1} max={365} value={days} onChange={(e) => setDays(Number(e.target.value))}
              className="mt-1 w-full rounded-md border border-line bg-elevated px-2 py-1.5 font-mono text-xs text-fg outline-none focus:border-gold/60" />
          </label>
          <label className="text-[10px] uppercase tracking-wider text-muted">
            Timeframe
            <select value={timeframe} onChange={(e) => setTimeframe(e.target.value as Timeframe)}
              className="mt-1 w-full rounded-md border border-line bg-elevated px-2 py-1.5 font-mono text-xs text-fg outline-none focus:border-gold/60">
              {TIMEFRAMES.map((tf) => <option key={tf} value={tf}>{tf}</option>)}
            </select>
          </label>
          <label className="text-[10px] uppercase tracking-wider text-muted">
            Balance
            <input type="number" min={100} step={100} value={balance} onChange={(e) => setBalance(Number(e.target.value))}
              className="mt-1 w-full rounded-md border border-line bg-elevated px-2 py-1.5 font-mono text-xs text-fg outline-none focus:border-gold/60" />
          </label>
        </div>
        <div className="mt-2 grid grid-cols-2 gap-2">
          <label className="text-[10px] uppercase tracking-wider text-muted">
            Spread (pips)
            <input type="number" min={0} max={200} step={1} value={spreadPips} onChange={(e) => onSpreadChange(Number(e.target.value))}
              className="mt-1 w-full rounded-md border border-line bg-elevated px-2 py-1.5 font-mono text-xs text-fg outline-none focus:border-gold/60" />
          </label>
          <label className="text-[10px] uppercase tracking-wider text-muted">
            Slippage (pips)
            <input type="number" min={0} max={100} step={1} value={slippagePips} onChange={(e) => onSlippageChange(Number(e.target.value))}
              className="mt-1 w-full rounded-md border border-line bg-elevated px-2 py-1.5 font-mono text-xs text-fg outline-none focus:border-gold/60" />
          </label>
        </div>
        <button type="button" onClick={() => void run()} disabled={busy}
          className="mt-3 w-full rounded-lg border border-gold/40 bg-gold/15 py-2 text-xs font-semibold text-gold transition-colors hover:bg-gold/25 disabled:opacity-50">
          {busy ? 'Running…' : 'Run out-of-sample backtest'}
        </button>
        {error && <p className="mt-2 text-[11px] text-bear">{error}</p>}
        {report && (
          <div className="mt-3 space-y-2">
            {report.oosNote && (
              <p className="rounded border border-info/30 bg-info/10 px-2 py-1 font-mono text-[10px] text-info">
                {report.oosNote}
              </p>
            )}
            <div className="grid grid-cols-2 gap-2 font-mono text-[11px]">
              <span className="text-muted">Final balance <span className="block text-fg">{report.finalBalance.toFixed(2)}</span></span>
              <span className="text-muted">Trades (spread {report.spreadPips}p + slip {report.slippagePips}p) <span className="block text-fg">{report.totalTrades}</span></span>
              <span className="text-muted">Win rate <span className="block text-fg">{report.winRate.toFixed(1)}%</span></span>
              <span className="text-muted">Profit factor <span className="block text-fg">{report.profitFactor.toFixed(2)}</span></span>
              <span className="text-muted">Max DD <span className="block text-fg">{report.maxDrawdownPct.toFixed(1)}%</span></span>
              <span className="text-muted">Total pips <span className="block text-fg">{formatPips(report.totalPips)}</span></span>
            </div>
            <div className="grid grid-cols-2 gap-2 border-t border-line pt-2 font-mono text-[10px]">
              {(['BUY', 'SELL'] as const).map((dir) => {
                const d = report.byDirection[dir];
                return (
                  <div key={dir} className="rounded border border-line bg-elevated/50 p-2">
                    <span className={`font-bold ${dir === 'BUY' ? 'text-bull' : 'text-bear'}`}>{dir} ({d?.trades ?? 0})</span>
                    <div className="mt-1 text-muted">WR {(d?.winRate ?? 0).toFixed(1)}% · PF {(d?.profitFactor ?? 0).toFixed(2)}</div>
                    <div className="text-muted">DD {(d?.maxDrawdownPips ?? 0).toFixed(0)}p · {formatPips(d?.totalPips ?? 0)}p</div>
                  </div>
                );
              })}
            </div>
          </div>
        )}
      </div>

      <TrendBacktestPanel
        spreadPips={spreadPips}
        slippagePips={slippagePips}
        onSpreadChange={onSpreadChange}
        onSlippageChange={onSlippageChange}
        onPersisted={onPersisted}
      />
    </section>
  );
}

function TrendBacktestPanel({
  spreadPips,
  slippagePips,
  onSpreadChange,
  onSlippageChange,
  onPersisted,
}: {
  spreadPips: number;
  slippagePips: number;
  onSpreadChange: (v: number) => void;
  onSlippageChange: (v: number) => void;
  onPersisted: () => void;
}) {
  const [rows, setRows] = useState<TrendBacktestRow[]>([]);
  const [persistedCount, setPersistedCount] = useState<number | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');

  const runTrend = async () => {
    setBusy(true);
    setError('');
    setPersistedCount(null);
    try {
      const res = await postTrendBacktest({
        days: 183,
        spreadPips,
        slippagePips,
        timeframes: ['M1', 'M5', 'M15', 'M30', 'H1', 'H4', 'D1'],
        persist: true,
      });
      setRows(res.results ?? []);
      setPersistedCount(res.persistedSignals ?? null);
      onPersisted();
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Trend backtest unavailable');
    } finally {
      setBusy(false);
    }
  };

  return (
    <div className="border-t border-line p-3 sm:p-4">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div>
          <h3 className="text-xs font-semibold uppercase tracking-wider text-fg">
            Trend Labels 6-Month Backtest (Trail Flip)
          </h3>
          <p className="text-[11px] text-muted">
            Replays 183 days of real spot-gold candles per timeframe incl. spread &amp; slippage.
          </p>
        </div>
        <button
          type="button"
          onClick={() => void runTrend()}
          disabled={busy}
          className="rounded-lg border border-bull/40 bg-bull/15 px-3 py-1.5 text-xs font-semibold text-bull hover:bg-bull/25 disabled:opacity-50"
        >
          {busy ? 'Running 6m…' : 'Run 6m Trend Backtest'}
        </button>
      </div>
      <div className="mt-2 grid grid-cols-2 gap-2">
        <label className="text-[10px] uppercase tracking-wider text-muted">
          Spread (pips)
          <input type="number" min={0} max={200} step={1} value={spreadPips} onChange={(e) => onSpreadChange(Number(e.target.value))}
            className="mt-1 w-full rounded-md border border-line bg-elevated px-2 py-1 font-mono text-xs text-fg outline-none focus:border-gold/60" />
        </label>
        <label className="text-[10px] uppercase tracking-wider text-muted">
          Slippage (pips)
          <input type="number" min={0} max={100} step={1} value={slippagePips} onChange={(e) => onSlippageChange(Number(e.target.value))}
            className="mt-1 w-full rounded-md border border-line bg-elevated px-2 py-1 font-mono text-xs text-fg outline-none focus:border-gold/60" />
        </label>
      </div>
      {persistedCount !== null && (
        <p className="mt-2 font-mono text-[10px] text-info">
          Saved {persistedCount} backtest signals separately (mode=backtest).
        </p>
      )}
      {error && <p className="mt-2 text-[11px] text-bear">{error}</p>}
      {rows.length > 0 && (
        <div className="mt-3 overflow-x-auto">
          <table className="w-full text-left font-mono text-[11px]">
            <thead className="border-b border-line text-[10px] uppercase text-muted">
              <tr>
                <th className="py-1.5 pr-2">TF</th>
                <th className="py-1.5 pr-2">Days / Bars</th>
                <th className="py-1.5 pr-2 text-right">Trades</th>
                <th className="py-1.5 pr-2 text-right">Win Rate</th>
                <th className="py-1.5 pr-2 text-right">Profit (p / $)</th>
                <th className="py-1.5 text-right">Max DD</th>
              </tr>
            </thead>
            <tbody className="divide-y divide-line/60">
              {rows.map((r) => (
                <tr key={r.timeframe}>
                  <td className="py-1.5 pr-2 font-bold text-fg">{r.timeframe}</td>
                  <td className="py-1.5 pr-2 text-muted">{r.daysCovered.toFixed(0)}d · {r.bars}</td>
                  <td className="py-1.5 pr-2 text-right text-fg">{r.trades}</td>
                  <td className="py-1.5 pr-2 text-right text-fg">{r.winRate.toFixed(1)}%</td>
                  <td className={`py-1.5 pr-2 text-right font-semibold ${r.profitPips >= 0 ? 'text-bull' : 'text-bear'}`}>
                    {formatPips(r.profitPips)}p (${r.profitUsd.toFixed(0)})
                  </td>
                  <td className="py-1.5 text-right text-bear">{r.maxDrawdownPips.toFixed(0)}p</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </div>
  );
}

export function StatsDashboard() {
  const stats = useStore((state) => state.stats);
  const setStats = useStore((state) => state.setStats);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState('');
  const [filterMode, setFilterMode] = useState<'live' | 'backtest' | 'all'>('live');
  const [filterLevel, setFilterLevel] = useState<string>('ALL');
  const [filterTf, setFilterTf] = useState<string>('ALL');
  const [brokerCost, setBrokerCost] = useState(() => loadSavedBrokerCost());
  const [historyRows, setHistoryRows] = useState<Signal[]>([]);
  const costPips = Math.max(0, brokerCost.spreadPips + brokerCost.slippagePips);

  const updateSpread = useCallback((v: number) => {
    const spreadPips = Number.isFinite(v) ? Math.max(0, Math.min(200, v)) : 0;
    setBrokerCost((prev) => {
      const next = { ...prev, spreadPips };
      try { localStorage.setItem(SPREAD_STORAGE_KEY, JSON.stringify(next)); } catch { /* ignore */ }
      return next;
    });
  }, []);

  const updateSlippage = useCallback((v: number) => {
    const slippagePips = Number.isFinite(v) ? Math.max(0, Math.min(100, v)) : 0;
    setBrokerCost((prev) => {
      const next = { ...prev, slippagePips };
      try { localStorage.setItem(SPREAD_STORAGE_KEY, JSON.stringify(next)); } catch { /* ignore */ }
      return next;
    });
  }, []);

  const load = useCallback(async (signal?: AbortSignal) => {
    setLoading(true);
    setError('');
    try {
      const [statsRes, sigsRes] = await Promise.all([
        getStats({
          signal,
          mode: filterMode,
          level: filterLevel === 'ALL' ? undefined : filterLevel,
          timeframe: filterTf === 'ALL' ? undefined : filterTf,
          costPips,
        }),
        getSignals({
          signal,
          limit: 200,
          mode: filterMode,
          level: filterLevel === 'ALL' ? undefined : filterLevel,
          timeframe: filterTf === 'ALL' ? undefined : (filterTf as Timeframe),
        }),
      ]);
      if (signal?.aborted) return;
      setStats(statsRes);
      setHistoryRows(sigsRes);
    } catch (err) {
      if (signal?.aborted) return;
      setError(err instanceof Error ? err.message : 'Unable to load performance statistics.');
    } finally {
      if (!signal?.aborted) setLoading(false);
    }
  }, [setStats, filterMode, filterLevel, filterTf, costPips]);

  useEffect(() => {
    const controller = new AbortController();
    void load(controller.signal);
    return () => controller.abort();
  }, [load]);

  const equity = useMemo(() => (stats?.equityCurve ?? []).map((point) => ({
    time: formatDateTime(point.time), equity: point.equity,
  })), [stats]);
  const history = useMemo(() => (stats?.winLossHistory ?? []).map((point) => ({
    time: formatDateTime(point.time), pips: point.pips, result: point.result,
  })), [stats]);

  if (!stats) {
    return (
      <div className="panel flex h-64 items-center justify-center text-sm text-muted">
        {loading ? 'Loading performance…' : error || 'No performance data available.'}
      </div>
    );
  }

  return (
    <div className="space-y-4">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div>
          <h1 className="text-lg font-semibold text-fg">Performance</h1>
          <p className="text-xs text-muted">
            1 pip = $0.01 XAUUSD · Current cost: {costPips.toFixed(0)}p (${(costPips * 0.01).toFixed(2)}/oz, ${costPips.toFixed(0)}/std lot)
          </p>
        </div>
        <div className="flex flex-wrap items-center gap-2">
          <select value={filterLevel} onChange={(e) => setFilterLevel(e.target.value)} aria-label="Filter metrics by type"
            className="rounded-md border border-line bg-elevated px-2 py-1.5 font-mono text-[11px] text-fg">
            <option value="ALL">TREND &amp; STRONG</option>
            <option value="TREND">TREND only</option>
            <option value="STRONG">STRONG only</option>
          </select>
          <select value={filterMode} onChange={(e) => setFilterMode(e.target.value as 'live' | 'backtest' | 'all')} aria-label="Filter metrics by source"
            className="rounded-md border border-line bg-elevated px-2 py-1.5 font-mono text-[11px] text-fg">
            <option value="all">Live + Backtest</option>
            <option value="live">Live only</option>
            <option value="backtest">Backtest only</option>
          </select>
          <select value={filterTf} onChange={(e) => setFilterTf(e.target.value)} aria-label="Filter metrics by timeframe"
            className="rounded-md border border-line bg-elevated px-2 py-1.5 font-mono text-[11px] text-fg">
            <option value="ALL">All TFs</option>
            {TIMEFRAMES.map((tf) => <option key={tf} value={tf}>{tf}</option>)}
          </select>
          <label className="inline-flex items-center gap-1 rounded-md border border-line bg-elevated px-2 py-1 font-mono text-[11px] text-muted" title="Your broker spread in pips ($0.01 each)">
            Spread (p)
            <input type="number" min={0} max={200} step={1} value={brokerCost.spreadPips} onChange={(e) => updateSpread(Number(e.target.value))}
              className="w-12 bg-transparent font-mono text-fg outline-none" aria-label="Broker spread pips" />
          </label>
          <label className="inline-flex items-center gap-1 rounded-md border border-line bg-elevated px-2 py-1 font-mono text-[11px] text-muted" title="Estimated slippage in pips ($0.01 each)">
            Slip (p)
            <input type="number" min={0} max={100} step={1} value={brokerCost.slippagePips} onChange={(e) => updateSlippage(Number(e.target.value))}
              className="w-10 bg-transparent font-mono text-fg outline-none" aria-label="Estimated slippage pips" />
          </label>
          <button type="button" onClick={() => void load()} disabled={loading}
            className="inline-flex items-center gap-2 rounded-lg border border-line bg-elevated px-3 py-1.5 text-xs font-semibold text-fg transition-colors hover:border-gold/40 disabled:opacity-50">
            <RefreshCw size={13} className={loading ? 'animate-spin' : ''} /> Refresh
          </button>
        </div>
      </div>
      {error && <p className="text-xs text-bear">{error}</p>}

      <div className="grid grid-cols-2 gap-2 sm:grid-cols-3 xl:grid-cols-5">
        <Kpi label="Win rate" value={`${stats.winRate.toFixed(1)}%`} hint={`${stats.wins}W / ${stats.losses}L`} tone="bull" />
        <Kpi label="Profit factor" value={formatPF(stats.profitFactor)} hint="Incl. spread & slippage" tone="gold" />
        <Kpi label="Avg R:R" value={`${stats.avgRR.toFixed(2)}R`} hint="Across closed signals" tone="info" />
        <Kpi label="Max drawdown" value={`${stats.maxDrawdownPips.toFixed(1)}p`} hint="Peak-to-trough (pips)" tone="bear" />
        <Kpi label="Net pips" value={formatPips(stats.totalPips)} hint={`${stats.totalSignals} signals (-${stats.spreadSlippagePips}p cost/trade)`} tone="gold" />
      </div>

      <section className="panel p-3 sm:p-4">
        <div className="mb-2 flex flex-wrap items-center justify-between gap-2">
          <h2 className="text-sm font-semibold text-fg">BUY vs SELL Performance</h2>
          <span className="font-mono text-[10px] text-muted">
            Net after {stats.spreadSlippagePips.toFixed(0)} pips/trade spread + slippage · TZ UTC
          </span>
        </div>
        <div className="grid gap-3 sm:grid-cols-2">
          {(['BUY', 'SELL'] as const).map((dir) => {
            const d = stats.byDirection[dir];
            return (
              <div key={dir} className="rounded-xl border border-line bg-elevated/40 p-3">
                <div className="flex items-center justify-between">
                  <span className={`text-xs font-extrabold ${dir === 'BUY' ? 'text-bull' : 'text-bear'}`}>{dir} TRADES</span>
                  <span className="font-mono text-xs text-fg">{d.trades} trades ({d.wins}W / {d.losses}L)</span>
                </div>
                <div className="mt-2 grid grid-cols-4 gap-2 font-mono text-[11px]">
                  <div>
                    <span className="block text-[9px] uppercase text-muted">Win rate</span>
                    <span className="font-bold text-fg">{d.winRate.toFixed(1)}%</span>
                  </div>
                  <div>
                    <span className="block text-[9px] uppercase text-muted">Profit factor</span>
                    <span className="font-bold text-gold">{formatPF(d.profitFactor)}</span>
                  </div>
                  <div>
                    <span className="block text-[9px] uppercase text-muted">Max DD</span>
                    <span className="font-bold text-bear">{d.maxDrawdownPips.toFixed(1)}p</span>
                  </div>
                  <div>
                    <span className="block text-[9px] uppercase text-muted">Net pips</span>
                    <span className={`font-bold ${d.totalPips >= 0 ? 'text-bull' : 'text-bear'}`}>{formatPips(d.totalPips)}p</span>
                  </div>
                </div>
              </div>
            );
          })}
        </div>
      </section>

      <div className="grid gap-4 xl:grid-cols-2">
        <section className="panel p-3 sm:p-4">
          <h2 className="mb-3 flex items-center gap-2 text-sm font-semibold text-fg">
            <TrendingUp size={15} className="text-gold" /> Equity curve
          </h2>
          <div className="h-64 w-full">
            <ResponsiveContainer width="100%" height="100%">
              <AreaChart data={equity} margin={{ top: 5, right: 6, bottom: 0, left: -12 }}>
                <defs>
                  <linearGradient id="equityFill" x1="0" y1="0" x2="0" y2="1">
                    <stop offset="0%" stopColor={GOLD} stopOpacity={0.35} />
                    <stop offset="100%" stopColor={GOLD} stopOpacity={0} />
                  </linearGradient>
                </defs>
                <CartesianGrid stroke={GRID} vertical={false} />
                <XAxis dataKey="time" tick={{ fill: AXIS, fontSize: 9 }} minTickGap={40} axisLine={false} tickLine={false} />
                <YAxis tick={{ fill: AXIS, fontSize: 10 }} axisLine={false} tickLine={false} domain={['auto', 'auto']} />
                <Tooltip contentStyle={tooltipStyle} />
                <Area type="monotone" dataKey="equity" stroke={GOLD} strokeWidth={2} fill="url(#equityFill)" dot={false} />
              </AreaChart>
            </ResponsiveContainer>
          </div>
        </section>

        <section className="panel p-3 sm:p-4">
          <h2 className="mb-3 flex items-center gap-2 text-sm font-semibold text-fg">
            <Activity size={15} className="text-info" /> Win / loss history
          </h2>
          <div className="h-64 w-full">
            <ResponsiveContainer width="100%" height="100%">
              <BarChart data={history} margin={{ top: 5, right: 6, bottom: 0, left: -12 }}>
                <CartesianGrid stroke={GRID} vertical={false} />
                <XAxis dataKey="time" tick={{ fill: AXIS, fontSize: 9 }} minTickGap={40} axisLine={false} tickLine={false} />
                <YAxis tick={{ fill: AXIS, fontSize: 10 }} axisLine={false} tickLine={false} unit="p" />
                <Tooltip contentStyle={tooltipStyle} formatter={(value) => [formatPips(Number(value)), 'Pips']} />
                <Bar dataKey="pips" radius={[3, 3, 0, 0]}>
                  {history.map((entry, index) => (
                    <Cell key={`cell-${index}`} fill={entry.result === 'LOSS' ? BEAR : entry.result === 'WIN' ? BULL : AXIS} />
                  ))}
                </Bar>
              </BarChart>
            </ResponsiveContainer>
          </div>
        </section>
      </div>

      <div className="grid gap-4 xl:grid-cols-2">
        {([
          { title: 'By timeframe', data: stats.timeframeStats },
          { title: 'By session', data: stats.sessionStats },
        ] as const).map((group) => (
          <section key={group.title} className="panel p-3 sm:p-4">
            <h2 className="mb-3 flex items-center gap-2 text-sm font-semibold text-fg">
              <Target size={15} className="text-bull" /> {group.title} · win rate
            </h2>
            <div className="h-52 w-full">
              <ResponsiveContainer width="100%" height="100%">
                <BarChart data={group.data.map((item) => ({ label: item.label.replace('LONDON_NY_OVERLAP', 'NY OVERLAP'), winRate: item.winRate }))} layout="vertical" margin={{ top: 4, right: 12, bottom: 0, left: 6 }}>
                  <CartesianGrid stroke={GRID} horizontal={false} />
                  <XAxis type="number" domain={[0, 100]} tick={{ fill: AXIS, fontSize: 10 }} axisLine={false} tickLine={false} unit="%" />
                  <YAxis type="category" dataKey="label" width={80} tick={{ fill: AXIS, fontSize: 10 }} axisLine={false} tickLine={false} />
                  <Tooltip contentStyle={tooltipStyle} formatter={(value) => [`${Number(value).toFixed(1)}%`, 'Win rate']} />
                  <Bar dataKey="winRate" fill={INFO} radius={[0, 4, 4, 0]} barSize={14} />
                </BarChart>
              </ResponsiveContainer>
            </div>
          </section>
        ))}
      </div>

      <div className="grid gap-4 xl:grid-cols-[2fr_1fr]">
        <section className="panel overflow-hidden">
          <header className="border-b border-line px-3 py-2.5 sm:px-4">
            <h2 className="flex items-center gap-2 text-sm font-semibold text-fg">
              <TrendingDown size={15} className="text-warn" /> Per-concept performance
            </h2>
          </header>
          <div className="overflow-x-auto">
            <table className="w-full min-w-[540px] text-left text-xs">
              <thead className="bg-elevated/60 text-[10px] uppercase tracking-wider text-muted">
                <tr>
                  <th className="px-3 py-2">Concept</th>
                  <th className="px-3 py-2 text-right">Trades</th>
                  <th className="px-3 py-2 text-right">Win rate</th>
                  <th className="px-3 py-2 text-right">Avg pips</th>
                </tr>
              </thead>
              <tbody>
                {[...stats.conceptStats].sort((a, b) => b.winRate - a.winRate).map((item) => (
                  <tr key={item.concept} className="border-t border-line/70">
                    <td className="px-3 py-2 font-mono text-[11px] text-fg">{conceptLabel(item.concept)}</td>
                    <td className="px-3 py-2 text-right font-mono text-muted">{item.total}</td>
                    <td className={`px-3 py-2 text-right font-mono font-semibold ${item.winRate >= 55 ? 'text-bull' : item.winRate >= 45 ? 'text-gold' : 'text-bear'}`}>
                      {item.winRate.toFixed(1)}%
                    </td>
                    <td className={`px-3 py-2 text-right font-mono ${item.avgPips >= 0 ? 'text-bull' : 'text-bear'}`}>{formatPips(item.avgPips)}</td>
                  </tr>
                ))}
                {!stats.conceptStats.length && (
                  <tr><td colSpan={4} className="px-3 py-6 text-center text-muted">No concept statistics yet.</td></tr>
                )}
              </tbody>
            </table>
          </div>
        </section>
        <BacktestPanel
          spreadPips={brokerCost.spreadPips}
          slippagePips={brokerCost.slippagePips}
          onSpreadChange={updateSpread}
          onSlippageChange={updateSlippage}
          onPersisted={() => {
            setFilterMode('backtest');
            void load();
          }}
        />
      </div>

      <section className="panel overflow-hidden">
        <header className="flex items-center justify-between border-b border-line px-3 py-2.5 sm:px-4">
          <h2 className="text-sm font-semibold text-fg">
            Trade history ({historyRows.length} shown · {filterMode})
          </h2>
          <span className="font-mono text-[10px] text-muted">Net pips after {costPips.toFixed(0)}p cost · UTC</span>
        </header>
        <div className="overflow-x-auto">
          <table className="w-full min-w-[780px] text-left font-mono text-[11px]">
            <thead className="bg-elevated/60 text-[10px] uppercase tracking-wider text-muted">
              <tr>
                <th className="px-3 py-2">Time (UTC)</th>
                <th className="px-2 py-2">TF</th>
                <th className="px-2 py-2">Dir</th>
                <th className="px-2 py-2">Type</th>
                <th className="px-2 py-2">Mode</th>
                <th className="px-2 py-2 text-right">Entry</th>
                <th className="px-2 py-2 text-right">SL</th>
                <th className="px-2 py-2 text-right">TP1</th>
                <th className="px-2 py-2 text-right">TP2</th>
                <th className="px-2 py-2">Status</th>
                <th className="px-3 py-2 text-right">Net pips</th>
              </tr>
            </thead>
            <tbody className="divide-y divide-line/60">
              {historyRows.slice(0, 100).map((s) => {
                const active = ['PENDING', 'OPEN', 'TP1', 'TP2', 'TP3'].includes(s.status);
                const netPips = !active && s.status !== 'EXPIRED' && s.status !== 'REJECTED'
                  ? s.outcomePips - costPips
                  : s.outcomePips;
                return (
                  <tr key={s.id}>
                    <td className="px-3 py-1.5 text-muted">{formatDateTime(s.time)}</td>
                    <td className="px-2 py-1.5 text-fg">{s.timeframe}</td>
                    <td className={`px-2 py-1.5 font-bold ${s.direction === 'BUY' ? 'text-bull' : 'text-bear'}`}>{s.direction}</td>
                    <td className="px-2 py-1.5 text-fg">{s.signalLevel || '—'}</td>
                    <td className="px-2 py-1.5 text-muted">{s.isBacktest ? 'backtest' : 'live'}</td>
                    <td className="px-2 py-1.5 text-right text-fg">{formatPrice(s.entry)}</td>
                    <td className="px-2 py-1.5 text-right text-bear">{formatPrice(s.sl)}</td>
                    <td className="px-2 py-1.5 text-right text-bull">{formatPrice(s.tp1)}</td>
                    <td className="px-2 py-1.5 text-right text-bull">{formatPrice(s.tp2)}</td>
                    <td className="px-2 py-1.5">
                      <span className={`rounded-full border px-1.5 py-0.5 text-[9px] font-semibold ${STATUS_TONE[s.status]?.chip ?? 'border-line text-muted'}`}>
                        {STATUS_LABEL[s.status]}
                      </span>
                    </td>
                    <td className={`px-3 py-1.5 text-right font-semibold ${active ? 'text-muted' : netPips >= 0 ? 'text-bull' : 'text-bear'}`}>
                      {active ? '—' : `${formatPips(netPips)}p`}
                    </td>
                  </tr>
                );
              })}
              {!historyRows.length && (
                <tr><td colSpan={11} className="px-3 py-6 text-center text-muted">No signals match the active filters.</td></tr>
              )}
            </tbody>
          </table>
        </div>
      </section>
    </div>
  );
}
