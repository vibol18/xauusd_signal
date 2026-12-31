import { useEffect, useRef } from 'react';
import { ArrowDownRight, ArrowUpRight, GitCompareArrows, ShieldX, Sparkles, X } from 'lucide-react';
import { STATUS_LABEL, type Signal } from '@/types';
import {
  confidenceColor,
  formatConfidence,
  formatDateTime,
  formatPips,
  formatPrice,
  formatRRPair,
  pipsBetween,
  scoreColor,
  signalTone,
} from '@/lib/format';
import { conceptLabel } from '@/types';
import { selectSelectedSignal, useStore } from '@/store/useStore';

function DetailContent({ signal, onClose }: { signal: Signal; onClose: () => void }) {
  const dialogRef = useRef<HTMLDivElement | null>(null);
  const closeRef = useRef<HTMLButtonElement | null>(null);
  const tone = signalTone(signal.direction);
  const Arrow = signal.direction === 'BUY' ? ArrowUpRight : ArrowDownRight;
  const sortedBreakdown = [...signal.breakdown].sort((a, b) => b.score - a.score);

  useEffect(() => {
    const previous = document.activeElement instanceof HTMLElement ? document.activeElement : null;
    closeRef.current?.focus();
    const handleKey = (event: KeyboardEvent) => {
      if (event.key === 'Escape') { event.preventDefault(); onClose(); return; }
      if (event.key !== 'Tab' || !dialogRef.current) return;
      const focusable = Array.from(dialogRef.current.querySelectorAll<HTMLElement>(
        'button:not([disabled]), [href], input, select, textarea, [tabindex]:not([tabindex="-1"])',
      ));
      if (!focusable.length) return;
      const first = focusable[0];
      const last = focusable[focusable.length - 1];
      if (event.shiftKey && document.activeElement === first) { event.preventDefault(); last.focus(); }
      else if (!event.shiftKey && document.activeElement === last) { event.preventDefault(); first.focus(); }
    };
    document.addEventListener('keydown', handleKey);
    const previousOverflow = document.body.style.overflow;
    document.body.style.overflow = 'hidden';
    return () => {
      document.removeEventListener('keydown', handleKey);
      document.body.style.overflow = previousOverflow;
      previous?.focus();
    };
  }, [onClose]);

  const riskPips1 = Math.max(1, Math.abs(signal.tp1 - signal.entry) * 100);
  const riskPips2 = Math.max(riskPips1, Math.abs(signal.tp2 - signal.entry) * 100);
  const riskPips3 = Math.max(riskPips2, Math.abs(signal.tp3 - signal.entry) * 100);
  const closedWin = signal.status === 'CLOSED' && signal.outcomePips > 0;
  const timeline = [
    { label: 'Signal created', done: true, dot: 'bg-info' },
    { label: 'Entry observed', done: true, dot: 'bg-info' },
    { label: 'TP1 reached', done: ['TP1', 'TP2', 'TP3'].includes(signal.status) || closedWin, dot: 'bg-bull' },
    { label: 'TP2 reached', done: ['TP2', 'TP3'].includes(signal.status) || (closedWin && signal.outcomePips >= riskPips2 - 1), dot: 'bg-bull' },
    { label: 'TP3 reached', done: signal.status === 'TP3' || (closedWin && signal.outcomePips >= riskPips3 - 1), dot: 'bg-bull' },
    { label: 'Stop loss hit', done: signal.status === 'SL' || (signal.status === 'CLOSED' && signal.outcomePips < 0), dot: 'bg-bear' },
  ];

  return (
    <div
      className="fixed inset-0 z-50 flex items-center justify-center bg-black/70 p-3 backdrop-blur-sm sm:p-6"
      onMouseDown={(event) => { if (event.target === event.currentTarget) onClose(); }}
    >
      <div
        ref={dialogRef}
        role="dialog"
        aria-modal="true"
        aria-labelledby="signal-detail-title"
        className="thin-scrollbar max-h-[92vh] w-full max-w-3xl overflow-y-auto rounded-2xl border border-line bg-panel shadow-2xl animate-slide-up"
      >
        <header className="sticky top-0 z-10 flex items-start justify-between gap-3 border-b border-line bg-panel/95 px-4 py-3.5 backdrop-blur sm:px-6">
          <div>
            <div className="flex flex-wrap items-center gap-2">
              <span className={`inline-flex items-center gap-1 rounded-lg border px-2.5 py-1 text-sm font-bold ${tone.text} ${tone.bg} ${tone.border}`}>
                <Arrow size={15} /> {tone.label}
              </span>
              <span className="font-mono text-xs text-muted">{signal.symbol} · {signal.timeframe} · {formatDateTime(signal.time)}</span>
              <span className="rounded-full border border-line bg-elevated px-2 py-0.5 text-[10px] font-semibold text-fg">{STATUS_LABEL[signal.status]}</span>
            </div>
            <h2 id="signal-detail-title" className="mt-2 text-base font-semibold text-fg sm:text-lg">
              Signal anatomy · {signal.session.replace(/_/g, ' ')}
            </h2>
            <p className="font-mono text-[11px] text-muted">ID {signal.id} · model {signal.ml.modelVersion}</p>
          </div>
          <button
            ref={closeRef}
            type="button"
            onClick={onClose}
            aria-label="Close signal detail"
            className="rounded-lg border border-line bg-elevated p-2 text-muted transition-colors hover:text-fg focus:outline-none focus:ring-2 focus:ring-gold/60"
          >
            <X size={17} />
          </button>
        </header>

        <div className="space-y-5 p-4 sm:p-6">
          {(() => {
            const rrPair = formatRRPair(signal.entry, signal.sl, signal.tp1, signal.tp2);
            return (
              <section className="grid grid-cols-2 gap-2 sm:grid-cols-5">
                {[
                  { label: 'Entry', value: formatPrice(signal.entry), color: 'text-fg' },
                  { label: 'Stop loss', value: formatPrice(signal.sl), color: 'text-bear' },
                  { label: 'TP1 R:R', value: rrPair.tp1, color: 'text-bull' },
                  { label: 'TP2 R:R', value: rrPair.tp2, color: 'text-gold' },
                  { label: 'Outcome', value: formatPips(signal.outcomePips) + ' pips', color: signal.outcomePips >= 0 ? 'text-bull' : 'text-bear' },
                ].map((item) => (
                  <div key={item.label} className="rounded-xl border border-line bg-elevated/50 p-3">
                    <p className="text-[10px] uppercase tracking-widest text-muted">{item.label}</p>
                    <p className={`mt-1 font-mono text-sm font-semibold sm:text-base ${item.color}`}>{item.value}</p>
                  </div>
                ))}
              </section>
            );
          })()}

          <section className="grid gap-2 font-mono text-xs sm:grid-cols-3">
            {[1, 2, 3].map((index) => {
              const tp = signal[`tp${index}` as 'tp1' | 'tp2' | 'tp3'];
              return (
                <div key={tp} className="flex items-center justify-between rounded-lg border border-bull/25 bg-bull/5 px-3 py-2">
                  <span className="text-bull">TP{index}</span>
                  <span className="text-fg">{formatPrice(tp)}</span>
                  <span className="text-muted">{formatPips(pipsBetween(signal.entry, tp, signal.direction))} pips</span>
                </div>
              );
            })}
          </section>

          <section className="grid gap-4 lg:grid-cols-2">
            <div>
              <h3 className="mb-2 flex items-center gap-2 text-xs font-semibold uppercase tracking-widest text-muted">
                <Sparkles size={13} className="text-gold" /> Why this signal
              </h3>
              <ul className="space-y-1.5">
                {signal.reasons.length ? signal.reasons.map((reason, index) => (
                  <li key={`${reason}-${index}`} className="rounded-lg border border-line bg-elevated/50 px-3 py-2 text-xs leading-snug text-fg">
                    <span className="mr-2 font-mono text-[10px] text-gold">{String(index + 1).padStart(2, '0')}</span>{reason}
                  </li>
                )) : <li className="text-xs text-muted">No reasons supplied.</li>}
              </ul>
              {signal.signalLevel !== 'TREND' && signal.confidence > 0 ? (
                <div className="mt-3 grid grid-cols-2 gap-3">
                  <div>
                    <p className="text-[10px] uppercase tracking-widest text-muted">Confidence</p>
                    <p className="font-mono text-lg font-bold" style={{ color: confidenceColor(signal.confidence) }}>{formatConfidence(signal.confidence)}</p>
                  </div>
                  <div>
                    <p className="text-[10px] uppercase tracking-widest text-muted">Confluence</p>
                    <p className="font-mono text-lg font-bold" style={{ color: confidenceColor(signal.confluence) }}>{formatConfidence(signal.confluence)}</p>
                  </div>
                </div>
              ) : (
                <p className="mt-3 font-mono text-[11px] text-muted">
                  Rule-based signal (Trail 10, 3.0) · no ML confidence score.
                </p>
              )}
            </div>

            <div>
              <h3 className="mb-2 flex items-center gap-2 text-xs font-semibold uppercase tracking-widest text-muted">
                <GitCompareArrows size={13} className="text-info" /> ML ensemble · {signal.ml.modelVersion}
              </h3>
              <div className="space-y-2">
                {([
                  ['BUY', signal.ml.buy, '#16c784'],
                  ['SELL', signal.ml.sell, '#ea3943'],
                  ['NO TRADE', signal.ml.noTrade, '#f5a524'],
                ] as const).map(([label, value, color]) => (
                  <div key={label}>
                    <div className="mb-1 flex justify-between font-mono text-[11px]">
                      <span className="text-muted">{label}</span>
                      <span className="text-fg">{formatConfidence(value)}</span>
                    </div>
                    <div className="h-2 overflow-hidden rounded-full bg-elevated">
                      <div className="h-full rounded-full transition-all" style={{ width: `${Math.max(0, Math.min(100, value))}%`, backgroundColor: color }} />
                    </div>
                  </div>
                ))}
              </div>
              {signal.whyNot.length > 0 && (
                <div className="mt-3">
                  <h3 className="mb-2 flex items-center gap-2 text-xs font-semibold uppercase tracking-widest text-muted">
                    <ShieldX size={13} className="text-warn" /> Conflicts / residual risk
                  </h3>
                  <ul className="space-y-1">
                    {signal.whyNot.map((reason, index) => (
                      <li key={`${reason}-${index}`} className="text-xs text-warn">• {reason}</li>
                    ))}
                  </ul>
                </div>
              )}
            </div>
          </section>

          <section>
            <h3 className="mb-2 text-xs font-semibold uppercase tracking-widest text-muted">Concept breakdown · sorted by score</h3>
            <div className="overflow-hidden rounded-xl border border-line">
              <table className="w-full text-left text-xs">
                <thead className="bg-elevated/70 text-[10px] uppercase tracking-wider text-muted">
                  <tr>
                    <th className="px-3 py-2">Concept</th>
                    <th className="px-3 py-2 text-right">Score</th>
                    <th className="hidden px-3 py-2 sm:table-cell">Reason</th>
                  </tr>
                </thead>
                <tbody>
                  {sortedBreakdown.map((item) => (
                    <tr key={item.concept} className="border-t border-line/70">
                      <td className="px-3 py-2 font-mono text-[11px] text-fg">{conceptLabel(item.concept)}</td>
                      <td className={`px-3 py-2 text-right font-mono font-bold ${scoreColor(item.score)}`}>
                        {item.score > 0 ? '+' : ''}{item.score}
                      </td>
                      <td className="hidden px-3 py-2 text-[11px] text-muted sm:table-cell">{item.reason}</td>
                    </tr>
                  ))}
                  {!sortedBreakdown.length && (
                    <tr><td colSpan={3} className="px-3 py-4 text-center text-muted">No concept scores in this signal.</td></tr>
                  )}
                </tbody>
              </table>
            </div>
          </section>

          <section>
            <h3 className="mb-3 text-xs font-semibold uppercase tracking-widest text-muted">Lifecycle</h3>
            <div className="grid grid-cols-2 gap-2 sm:grid-cols-3">
              {timeline.map((step) => (
                <div key={step.label} className={`flex items-center gap-2 rounded-lg border px-2.5 py-2 ${step.done ? 'border-bull/25 bg-bull/5' : 'border-line bg-elevated/40'}`}>
                  <span className={`h-2 w-2 shrink-0 rounded-full ${step.done ? step.dot : 'bg-line'}`} />
                  <span className={`text-[11px] ${step.done ? 'text-fg' : 'text-muted'}`}>{step.label}</span>
                </div>
              ))}
            </div>
          </section>
        </div>
      </div>
    </div>
  );
}

export function SignalDetailModal() {
  const signal = useStore(selectSelectedSignal);
  const selectSignal = useStore((state) => state.selectSignal);
  if (!signal) return null;
  return <DetailContent key={signal.id} signal={signal} onClose={() => selectSignal(null)} />;
}
