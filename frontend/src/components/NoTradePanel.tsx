import { Ban, ChevronDown, ShieldAlert } from 'lucide-react';
import { useEffect, useState } from 'react';
import { TIMEFRAME_SECONDS, type ConceptScore, type NoTrade, type RuleRejectionCount } from '@/types';
import { formatDateTime, formatTime } from '@/lib/format';
import { getRecommendation, getRejectionsSummary } from '@/lib/api';
import type { Recommendation } from '@/types/recommendation';
import { selectActiveCandles, useStore } from '@/store/useStore';

const ML_ENSEMBLE_RE = /buy\s+([0-9]+(?:\.[0-9]+)?)\s*\/\s*sell\s+([0-9]+(?:\.[0-9]+)?)\s*\/\s*noTrade\s+([0-9]+(?:\.[0-9]+)?)/i;

function extractMlFromBreakdown(
  breakdown: ConceptScore[],
  fallbackConf: number,
  confluence: number,
): { buy: number; sell: number } {
  const item = breakdown.find((b) => b.concept === 'ml.ensemble');
  if (item) {
    const match = item.reason.match(ML_ENSEMBLE_RE);
    if (match) {
      return { buy: Number(match[1]) || 0, sell: Number(match[2]) || 0 };
    }
  }
  return {
    buy: confluence > 0 ? fallbackConf : 0,
    sell: confluence < 0 ? fallbackConf : 0,
  };
}

function latestClosedCandleTime(candles: { time: number; closed?: boolean }[]): number {
  for (let i = candles.length - 1; i >= 0; i--) {
    if (candles[i].closed !== false) return candles[i].time;
  }
  return 0;
}

export function NoTradePanel() {
  const noTrades = useStore((state) => state.noTrades);
  const signals = useStore((state) => state.signals);
  const activeTimeframe = useStore((state) => state.activeTimeframe);
  const settings = useStore((state) => state.settings);
  const candles = useStore(selectActiveCandles);
  const marketStatus = useStore((state) => state.marketStatus);
  const [expanded, setExpanded] = useState(false);
  const [rec, setRec] = useState<Recommendation | null>(null);
  const [ruleCounts, setRuleCounts] = useState<RuleRejectionCount[]>([]);

  useEffect(() => {
    const controller = new AbortController();
    const load = async () => {
      try {
        const [next, summary] = await Promise.all([
          getRecommendation(activeTimeframe, controller.signal),
          getRejectionsSummary(30, controller.signal).catch(() => ({ days: 30, rules: [] })),
        ]);
        if (!controller.signal.aborted) {
          setRec(next);
          if (summary.rules.length) setRuleCounts(summary.rules);
        }
      } catch {
        if (!controller.signal.aborted) setRec(null);
      }
    };
    void load();
    const timer = window.setInterval(() => void load(), 15000);
    return () => {
      controller.abort();
      window.clearInterval(timer);
    };
  }, [activeTimeframe]);

  const latest: NoTrade | undefined = noTrades.find((n) => n.timeframe === activeTimeframe) ?? noTrades[0];
  const nowSec = marketStatus?.updatedAt || Math.floor(Date.now() / 1000);
  const todaySignals = signals.filter((s) => s.time >= nowSec - 86400);
  const gatePassed = latest ? Math.abs(latest.confluence) >= settings.minConfluence && latest.mlConfidence >= settings.minMlConfidence : false;

  const buyReasons = latest
    ? latest.reasons.filter((r) => /\bBUY\b/i.test(r) || (!/\bSELL\b/i.test(r) && !r.includes('opposes')))
    : [];
  const sellReasons = latest
    ? latest.reasons.filter((r) => /\bSELL\b/i.test(r) || (!/\bBUY\b/i.test(r) && !r.includes('opposes')))
    : [];

  const parsedMl = latest ? extractMlFromBreakdown(latest.breakdown, latest.mlConfidence, latest.confluence) : { buy: 0, sell: 0 };
  const buyPct = rec && (rec.buy > 0 || rec.sell > 0) ? rec.buy : parsedMl.buy;
  const sellPct = rec && (rec.buy > 0 || rec.sell > 0) ? rec.sell : parsedMl.sell;

  const closedBarTime = latestClosedCandleTime(candles);
  const lastScanTime = rec?.lastScanTime || latest?.time || 0;
  const tfStep = TIMEFRAME_SECONDS[activeTimeframe] || 900;
  const computedLag = closedBarTime > 0 && lastScanTime > 0 && closedBarTime > lastScanTime
    ? Math.floor((closedBarTime - lastScanTime) / tfStep)
    : 0;
  const lagCandles = rec?.scanLagCandles && rec.scanLagCandles > computedLag ? rec.scanLagCandles : computedLag;
  const isScanStale = Boolean(rec?.scanStale || lagCandles > 2);

  return (
    <section className="panel">
      <header className="flex items-center justify-between border-b border-line px-3 py-2.5 sm:px-4">
        <div className="flex items-center gap-2">
          <ShieldAlert size={15} className="text-warn" />
          <h2 className="text-sm font-semibold text-fg">
            {todaySignals.length === 0 ? 'No signals today · Dual Funnel' : 'Why no trade?'}
          </h2>
        </div>
        <div className="flex items-center gap-2">
          <span className={`rounded border px-1.5 py-0.5 font-mono text-[10px] ${todaySignals.length === 0 ? 'border-warn/40 bg-warn/10 text-warn' : 'border-bull/40 bg-bull/10 text-bull'}`}>
            24h: {todaySignals.length} signal{todaySignals.length === 1 ? '' : 's'}
          </span>
          {latest && (
            <span className="font-mono text-[10px] text-muted">
              {latest.timeframe} · {formatDateTime(latest.time)}
            </span>
          )}
        </div>
      </header>

      {isScanStale && (
        <div className="mx-3 mt-3 flex items-start gap-2 rounded-lg border border-bear/50 bg-bear/10 px-3 py-2 text-xs text-fg sm:mx-4">
          <ShieldAlert size={14} className="mt-0.5 shrink-0 text-bear" />
          <div>
            <span className="font-bold text-bear">Scan stale warning:</span>{' '}
            last {activeTimeframe} scan ({lastScanTime ? formatDateTime(lastScanTime) : 'none'}) is{' '}
            <span className="font-mono font-semibold">{lagCandles} candles</span> behind latest closed bar (
            {closedBarTime ? formatDateTime(closedBarTime) : '—'}).
          </div>
        </div>
      )}

      {!latest ? (
        <div className="flex h-44 flex-col items-center justify-center gap-2 p-4 text-center text-muted">
          <Ban size={24} className="opacity-50" />
          <p className="text-sm text-fg">
            {todaySignals.length === 0 ? '0 signals in the last 24h.' : 'No hold evaluations logged yet.'}
          </p>
          <p className="text-xs">
            Engine evaluates BUY & SELL independently at every closed {activeTimeframe} candle (gate: {settings.minConfluence}% conf / {settings.minMlConfidence}% ML).
          </p>
        </div>
      ) : (
        <div className="p-3 sm:p-4">
          <div className="mb-3 flex items-start gap-2 rounded-lg border border-warn/30 bg-warn/10 px-3 py-2">
            <Ban size={14} className="mt-0.5 shrink-0 text-warn" />
            <p className="text-xs leading-relaxed text-fg">
              Setup rejected on {latest.timeframe} at {formatDateTime(latest.time)}.
              {gatePassed ? ' Thresholds passed — veto came from a hard gate.' : ' Score or ML agreement stayed below the required thresholds.'}
            </p>
          </div>

          <div className="grid grid-cols-1 gap-2.5 sm:grid-cols-2">
            <div className="rounded-lg border border-bull/25 bg-elevated/40 p-2.5">
              <div className="flex items-center justify-between text-xs font-bold text-bull">
                <span>BUY Candidate</span>
                <span className="font-mono">{latest.confluence > 0 ? `+${latest.confluence.toFixed(0)}%` : `${latest.confluence.toFixed(0)}%`} · ML {buyPct.toFixed(0)}%</span>
              </div>
              <p className="mt-1 text-[11px] text-muted">
                {buyReasons[0] ?? 'Waiting for bullish confluence & BUY trigger'}
              </p>
              <p className="mt-1 font-mono text-[10px] text-fg/80">
                Trigger: closed {latest.timeframe} candle with conf &ge; +{settings.minConfluence}% &amp; ML BUY &ge; {settings.minMlConfidence}%
              </p>
            </div>
            <div className="rounded-lg border border-bear/25 bg-elevated/40 p-2.5">
              <div className="flex items-center justify-between text-xs font-bold text-bear">
                <span>SELL Candidate</span>
                <span className="font-mono">{latest.confluence < 0 ? `${latest.confluence.toFixed(0)}%` : `+${latest.confluence.toFixed(0)}%`} · ML {sellPct.toFixed(0)}%</span>
              </div>
              <p className="mt-1 text-[11px] text-muted">
                {sellReasons[0] ?? 'Waiting for bearish confluence & SELL trigger'}
              </p>
              <p className="mt-1 font-mono text-[10px] text-fg/80">
                Trigger: closed {latest.timeframe} candle with conf &le; -{settings.minConfluence}% &amp; ML SELL &ge; {settings.minMlConfidence}%
              </p>
            </div>
          </div>

          <div className="mt-3 overflow-hidden rounded-lg border border-line bg-elevated/40">
            <div className="grid grid-cols-[minmax(0,1.4fr)_minmax(0,0.8fr)_minmax(0,0.8fr)] border-b border-line bg-panel/60 px-2.5 py-1.5 font-mono text-[10px] font-bold uppercase tracking-wider text-muted">
              <span>Gate / Rule</span>
              <span className="text-right">Current</span>
              <span className="text-right">Required</span>
            </div>
            <div className="divide-y divide-line/60 font-mono text-[11px]">
              <div className="grid grid-cols-[minmax(0,1.4fr)_minmax(0,0.8fr)_minmax(0,0.8fr)] items-center px-2.5 py-1.5">
                <span className="text-fg">Confluence (|score|)</span>
                <span className={`text-right font-semibold ${Math.abs(latest.confluence) >= settings.minConfluence ? 'text-bull' : 'text-bear'}`}>
                  {Math.abs(latest.confluence).toFixed(1)}%
                </span>
                <span className="text-right text-muted">&ge; {settings.minConfluence}%</span>
              </div>
              <div className="grid grid-cols-[minmax(0,1.4fr)_minmax(0,0.8fr)_minmax(0,0.8fr)] items-center px-2.5 py-1.5">
                <span className="text-fg">ML Confidence</span>
                <span className={`text-right font-semibold ${latest.mlConfidence >= settings.minMlConfidence ? 'text-bull' : 'text-bear'}`}>
                  {latest.mlConfidence.toFixed(1)}%
                </span>
                <span className="text-right text-muted">&ge; {settings.minMlConfidence}%</span>
              </div>
            </div>
          </div>

          <h3 className="mt-4 text-[10px] font-bold uppercase tracking-widest text-muted">Failed Rules &amp; Blockers</h3>
          <ul className="mt-2 space-y-1.5">
            {latest.reasons.length ? latest.reasons.map((reason, index) => {
              const pipeMatch = reason.match(/^(.+?):\s*current\s+([^|]+?)\s*\|\s*required\s+(.+)$/i);
              return (
                <li key={`${reason}-${index}`} className="flex flex-col gap-1 rounded-lg border border-line bg-elevated/50 px-2.5 py-2 text-xs leading-snug text-fg">
                  <div className="flex gap-2">
                    <span className="mt-0.5 font-mono text-[10px] font-bold text-warn">{String(index + 1).padStart(2, '0')}</span>
                    <span className="font-medium">{pipeMatch ? pipeMatch[1] : reason}</span>
                  </div>
                  {pipeMatch && (
                    <div className="ml-6 flex flex-wrap gap-3 font-mono text-[10px]">
                      <span className="text-bear">Current: {pipeMatch[2].trim()}</span>
                      <span className="text-muted">Required: {pipeMatch[3].trim()}</span>
                    </div>
                  )}
                </li>
              );
            }) : <li className="text-xs text-muted">No reasons supplied by the analyzer.</li>}
          </ul>

          {latest.breakdown.length > 0 && (
            <>
              <button
                type="button"
                onClick={() => setExpanded((value) => !value)}
                className="mt-3 inline-flex items-center gap-1 text-[11px] font-semibold text-muted transition-colors hover:text-fg"
                aria-expanded={expanded}
              >
                Concept breakdown
                <ChevronDown size={13} className={`transition-transform ${expanded ? 'rotate-180' : ''}`} />
              </button>
              {expanded && (
                <div className="mt-2 space-y-1.5">
                  {[...latest.breakdown].sort((a, b) => a.score - b.score).map((item) => (
                    <div key={item.concept} className="flex items-start justify-between gap-2 text-[11px]">
                      <span className="font-mono text-muted">{item.concept}</span>
                      <span className={`shrink-0 font-mono font-semibold ${item.score >= 0 ? 'text-bull' : 'text-bear'}`}>
                        {item.score > 0 ? '+' : ''}{item.score}
                      </span>
                    </div>
                  ))}
                </div>
              )}
            </>
          )}

          {ruleCounts.length > 0 && (
            <div className="mt-4 border-t border-line pt-3">
              <h3 className="text-[10px] font-bold uppercase tracking-widest text-muted">
                Rejections by rule (last 30d)
              </h3>
              <div className="mt-2 space-y-1 font-mono text-[11px]">
                {ruleCounts.slice(0, 6).map((item) => (
                  <div key={item.rule} className="flex items-center justify-between gap-2 rounded border border-line bg-elevated/40 px-2 py-1">
                    <span className="truncate text-fg">{item.rule}</span>
                    <span className="shrink-0 font-bold text-warn">{item.count}</span>
                  </div>
                ))}
              </div>
            </div>
          )}

          {noTrades.length > 1 && (
            <div className="mt-4 border-t border-line pt-3">
              <h3 className="text-[10px] font-bold uppercase tracking-widest text-muted">Recent decisions</h3>
              <div className="mt-2 flex flex-wrap gap-1.5">
                {noTrades.slice(1, 6).map((item) => (
                  <span key={item.id} className="rounded-md border border-line bg-elevated/60 px-2 py-1 font-mono text-[10px] text-muted">
                    {item.timeframe} · {item.confluence.toFixed(0)} · {formatTime(item.time)}
                  </span>
                ))}
              </div>
            </div>
          )}
        </div>
      )}
    </section>
  );
}
