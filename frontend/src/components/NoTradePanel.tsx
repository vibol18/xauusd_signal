import { Ban, ChevronDown, ShieldAlert } from 'lucide-react';
import { useState } from 'react';
import { formatDateTime, formatTime } from '@/lib/format';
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
  const settings = useStore((state) => state.settings);
  const [expanded, setExpanded] = useState(false);
  const latest = noTrades[0];
  const gatePassed = latest ? latest.confluence >= settings.minConfluence && latest.mlConfidence >= settings.minMlConfidence : false;

  return (
    <section className="panel">
      <header className="flex items-center justify-between border-b border-line px-3 py-2.5 sm:px-4">
        <div className="flex items-center gap-2">
          <ShieldAlert size={15} className="text-warn" />
          <h2 className="text-sm font-semibold text-fg">Why no trade?</h2>
        </div>
          {latest && (
            <span className="font-mono text-[10px] text-muted">
              {latest.timeframe} · {formatDateTime(latest.time)}
            </span>
          )}
      </header>

      {!latest ? (
        <div className="flex h-40 flex-col items-center justify-center gap-2 text-muted">
          <Ban size={26} className="opacity-50" />
          <p className="text-sm">No no-trade decisions yet.</p>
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

          <div className="grid grid-cols-2 gap-4">
            <Meter label="Confluence" value={latest.confluence} />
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
