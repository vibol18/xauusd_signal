import { Ban, ChevronDown, ShieldAlert } from 'lucide-react';
import { useEffect, useState } from 'react';
import { formatDateTime, formatTime } from '@/lib/format';
import { getRecommendation } from '@/lib/api';
import type { Recommendation } from '@/types/recommendation';
import { useStore } from '@/store/useStore';

function Meter({ label, value }: { label: string; value: number }) {
  const bounded = Math.max(0, Math.min(100, value));
  return (
    <div>
      <div className="mb-1 flex items-center justify-between text-[11px]">
        <span className="text-muted">{label}</span>
        <span className="font-mono font-semibold text-fg">{bounded.toFixed(0)}%</span>
      </div>
      <div className="h-1.5 overflow-hidden rounded-full bg-elevated">
        <div className="h-full rounded-full bg-gradient-to-r from-warn to-gold transition-all" style={{ width: `${bounded}%` }} />
      </div>
    </div>
  );
}

export function NoTradePanel() {
  const noTrades = useStore((state) => state.noTrades);
  const signals = useStore((state) => state.signals);
  const activeTimeframe = useStore((state) => state.activeTimeframe);
  const settings = useStore((state) => state.settings);
  const [expanded, setExpanded] = useState(false);
  const [rec, setRec] = useState<Recommendation | null>(null);

  useEffect(() => {
    const controller = new AbortController();
    const load = async () => {
      try {
        const next = await getRecommendation(activeTimeframe, controller.signal);
        if (!controller.signal.aborted) setRec(next);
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

  const latest = noTrades[0];
  const nowSec = Math.floor(Date.now() / 1000);
  const todaySignals = signals.filter((s) => s.time >= nowSec - 86400);
  const gatePassed = latest ? Math.abs(latest.confluence) >= settings.minConfluence && latest.mlConfidence >= settings.minMlConfidence : false;

  const buyReasons = latest
    ? latest.reasons.filter((r) => /\bBUY\b/i.test(r) || (!/\bSELL\b/i.test(r) && !r.includes('opposes')))
    : [];
  const sellReasons = latest
    ? latest.reasons.filter((r) => /\bSELL\b/i.test(r) || (!/\bBUY\b/i.test(r) && !r.includes('opposes')))
    : [];
  const buyPct = rec?.buy ?? (latest && latest.confluence > 0 ? latest.mlConfidence : 0);
  const sellPct = rec?.sell ?? (latest && latest.confluence < 0 ? latest.mlConfidence : 0);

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
              Setup rejected on {latest.timeframe} at {formatDateTime(latest.time)} UTC.
              {gatePassed ? ' Thresholds passed — veto came from a hard gate.' : ' Score or ML agreement stayed below the published thresholds.'}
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

          <div className="mt-3 grid grid-cols-2 gap-4">
            <Meter label="Confluence (mag)" value={Math.abs(latest.confluence)} />
            <Meter label="ML confidence" value={latest.mlConfidence} />
          </div>
          <div className="mt-2 flex justify-between font-mono text-[10px] text-muted">
            <span>Gate: {settings.minConfluence}% confluence / {settings.minMlConfidence}% ML</span>
          </div>

          <h3 className="mt-4 text-[10px] font-bold uppercase tracking-widest text-muted">Reasons</h3>
          <ul className="mt-2 space-y-1.5">
            {latest.reasons.length ? latest.reasons.map((reason, index) => (
              <li key={`${reason}-${index}`} className="flex gap-2 rounded-lg border border-line bg-elevated/50 px-2.5 py-2 text-xs leading-snug text-fg">
                <span className="mt-0.5 font-mono text-[10px] font-bold text-warn">{String(index + 1).padStart(2, '0')}</span>
                <span>{reason}</span>
              </li>
            )) : <li className="text-xs text-muted">No reasons supplied by the analyzer.</li>}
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
