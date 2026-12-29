import { useMemo, useState } from 'react';
import { ArrowDownRight, ArrowUpRight, Clock3, Inbox, SlidersHorizontal } from 'lucide-react';
import {
  STATUS_TONE,
  STATUS_LABEL,
  TIMEFRAMES,
  type Direction,
  type SignalStatus,
  type Timeframe,
  type SignalLevel,
} from '@/types';
import { confidenceColor, formatConfidence, formatPrice, formatRelative, formatRRPair, formatTime, signalTone } from '@/lib/format';
import { useStore } from '@/store/useStore';

type DirectionFilter = Direction | 'ALL';
type TFFilter = Timeframe | 'ALL';
type StatusFilter = SignalStatus | 'ALL';
type LevelFilter = SignalLevel | 'ALL';

const STATUS_OPTIONS: SignalStatus[] = ['PENDING', 'OPEN', 'TP1', 'TP2', 'TP3', 'SL', 'CLOSED', 'EXPIRED'];
const LEVEL_TONE: Record<SignalLevel, { text: string; bg: string; border: string }> = {
  STRONG: { text: 'text-gold', bg: 'bg-gold/10', border: 'border-gold/35' },
  MEDIUM: { text: 'text-slate', bg: 'bg-slate/10', border: 'border-slate/35' },
  EARLY: { text: 'text-slate', bg: 'bg-slate/10', border: 'border-slate/35' },
};
const SIGNAL_LEVELS: SignalLevel[] = ['STRONG', 'MEDIUM', 'EARLY'];
const LEVEL_LABELS: Record<SignalLevel, string> = { STRONG: 'STRONG', MEDIUM: 'MEDIUM', EARLY: 'WATCH' };
const LEVEL_RISK_NOTES: Record<SignalLevel, string> = { STRONG: '', MEDIUM: 'Increasing risk management needed', EARLY: 'Early entry - use smaller position size' };

export function SignalFeed() {
  const signals = useStore((state) => state.signals);
  const selectSignal = useStore((state) => state.selectSignal);
  const selectedSignalId = useStore((state) => state.selectedSignalId);
  const [direction, setDirection] = useState<DirectionFilter>('ALL');
  const [timeframe, setTimeframe] = useState<TFFilter>('ALL');
  const [status, setStatus] = useState<StatusFilter>('ALL');
  const [level, setLevel] = useState<LevelFilter>('ALL');

  const filtered = useMemo(
    () => signals.filter((s) =>
      (direction === 'ALL' || s.direction === direction) &&
      (timeframe === 'ALL' || s.timeframe === timeframe) &&
      (status === 'ALL' || s.status === status) &&
      (level === 'ALL' || s.signalLevel === level)),
    [signals, direction, timeframe, status, level],
  );

  const selectClass = 'rounded-md border border-line bg-elevated px-2 py-1 text-[11px] text-fg outline-none focus:border-gold/60';

  return (
    <section className="panel flex min-h-[420px] flex-col">
      <header className="flex items-center justify-between gap-2 border-b border-line px-3 py-2.5 sm:px-4">
        <div className="flex items-center gap-2">
          <h2 className="text-sm font-semibold text-fg">Signal feed</h2>
          <span className="rounded-full bg-elevated px-2 py-0.5 font-mono text-[10px] text-muted">{filtered.length}</span>
        </div>
        <SlidersHorizontal size={15} className="text-muted" />
      </header>

      <div className="grid grid-cols-3 gap-1.5 border-b border-line px-3 py-2 sm:px-4">
        <select value={direction} onChange={(e) => setDirection(e.target.value as DirectionFilter)} className={selectClass} aria-label="Filter by direction">
          <option value="ALL">All directions</option>
          <option value="BUY">BUY</option>
          <option value="SELL">SELL</option>
        </select>
        <select value={timeframe} onChange={(e) => setTimeframe(e.target.value as TFFilter)} className={selectClass} aria-label="Filter by timeframe">
          <option value="ALL">All TFs</option>
          {TIMEFRAMES.map((tf) => <option key={tf} value={tf}>{tf}</option>)}
        </select>
        <select value={status} onChange={(e) => setStatus(e.target.value as StatusFilter)} className={selectClass} aria-label="Filter by status">
          <option value="ALL">All statuses</option>
          {STATUS_OPTIONS.map((option) => <option key={option} value={option}>{STATUS_LABEL[option]}</option>)}
        </select>
        <select value={level} onChange={(e) => setLevel(e.target.value as LevelFilter)} className={selectClass} aria-label="Filter by signal level">
          <option value="ALL">All levels</option>
          {SIGNAL_LEVELS.map((lvl) => <option key={lvl} value={lvl}>{LEVEL_LABELS[lvl as SignalLevel]}</option>)}
        </select>
      </div>

      <div className="thin-scrollbar flex-1 space-y-2 overflow-y-auto p-2.5 sm:p-3" style={{ maxHeight: 'min(68vh, 760px)' }}>
        {!filtered.length && (
          <div className="flex h-48 flex-col items-center justify-center gap-2 text-center text-muted">
            <Inbox size={28} className="opacity-50" />
            <p className="text-sm">No signals match these filters.</p>
            <p className="text-xs opacity-70">Signals appear here when confluence, ML and news gates all pass.</p>
          </div>
        )}
        {filtered.map((signal) => {
          const tone = signalTone(signal.direction);
          const levelTone = LEVEL_TONE[signal.signalLevel as SignalLevel];
          const statusTone = STATUS_TONE[signal.status];
          const Arrow = signal.direction === 'BUY' ? ArrowUpRight : ArrowDownRight;
          const riskNote = LEVEL_RISK_NOTES[signal.signalLevel as SignalLevel] || '';
          return (
            <button
              key={signal.id}
              type="button"
              onClick={() => selectSignal(signal.id)}
              className={`w-full rounded-xl border bg-panel/60 p-3 text-left transition-all hover:-translate-y-0.5 hover:border-gold/40 hover:bg-elevated/60 ${
                selectedSignalId === signal.id ? 'border-gold/60 ring-1 ring-gold/25' : 'border-line'
              }`}
            >
              <div className="flex items-start justify-between gap-2">
                <div className="flex items-center gap-2">
                  <span className={`inline-flex items-center gap-1 rounded-lg border px-2 py-1 text-xs font-bold ${tone.text} ${tone.bg} ${tone.border}`}>
                    <Arrow size={13} /> {tone.label}
                  </span>
                  <span className="font-mono text-[11px] text-muted">{signal.timeframe}</span>
                </div>
                <span className={`rounded-full border px-2 py-0.5 text-[10px] font-semibold ${statusTone.chip}`}>
                  {STATUS_LABEL[signal.status]}
                </span>
              </div>

              <div className="mt-2.5 flex items-center justify-between gap-2">
                <span className="font-mono text-xs text-fg">Entry <span className="font-semibold">{formatPrice(signal.entry)}</span></span>
                <span className="font-mono text-[11px] text-bear">SL {formatPrice(signal.sl)}</span>
              </div>
              <div className="mt-1 flex flex-wrap gap-x-3 font-mono text-[11px] text-muted">
                <span>TP1 <span className="text-bull">{formatPrice(signal.tp1)}</span></span>
                <span>TP2 <span className="text-bull">{formatPrice(signal.tp2)}</span></span>
                <span>TP3 <span className="text-bull">{formatPrice(signal.tp3)}</span></span>
              </div>

              <div className="mt-2.5 flex items-center gap-2">
                <div className="h-1.5 flex-1 overflow-hidden rounded-full bg-elevated">
                  <div
                    className="h-full rounded-full transition-all"
                    style={{ width: `${Math.max(0, Math.min(100, signal.confidence))}%`, backgroundColor: confidenceColor(signal.confidence) }}
                  />
                </div>
                <span className="font-mono text-[11px] font-semibold" style={{ color: confidenceColor(signal.confidence) }}>
                  {formatConfidence(signal.confidence)}
                </span>
              </div>

              <div className="mt-2 flex items-center justify-between font-mono text-[10px] text-muted">
                <span>
                  {(() => {
                    const pair = formatRRPair(signal.entry, signal.sl, signal.tp1, signal.tp2);
                    return `TP1 ${pair.tp1} · TP2 ${pair.tp2} · ${signal.session}`;
                  })()}
                </span>
                <span className="inline-flex items-center gap-1"><Clock3 size={11} /> {formatTime(signal.time)} · {formatRelative(signal.time)}</span>
              </div>
              {riskNote && (
                <div className="mt-1 text-[10px] text-info">{riskNote}</div>
              )}
              {signal.signalLevel && (
                <div className="mt-1 text-[10px]">
                  <span className={levelTone.text}>
                    {LEVEL_LABELS[signal.signalLevel as SignalLevel] ?? signal.signalLevel}
                  </span>
                </div>
              )}
            </button>
          );
        })}
      </div>
    </section>
  );
}
