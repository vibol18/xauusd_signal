import { useEffect, useMemo, useState } from 'react';
import { ArrowDownRight, ArrowUpRight, BellRing, Clock3, Inbox, SlidersHorizontal } from 'lucide-react';
import {
  STATUS_TONE,
  STATUS_LABEL,
  TIMEFRAMES,
  type Direction,
  type Signal,
  type SignalStatus,
  type Timeframe,
  type SignalLevel,
} from '@/types';
import { getSignals } from '@/lib/api';
import {
  confidenceColor,
  formatConfidence,
  formatPips,
  formatPrice,
  formatRelative,
  formatRRPair,
  formatTime,
  signalTone,
} from '@/lib/format';
import { requestNotificationPermission, useSound } from '@/hooks/useSound';
import { useStore } from '@/store/useStore';

type DirectionFilter = Direction | 'ALL';
type TFFilter = Timeframe | 'ALL';
type StatusFilter = SignalStatus | 'ALL';
type LevelFilter = SignalLevel | 'ALL';
type SourceFilter = 'ALL' | 'LIVE' | 'BACKTEST';

const STATUS_OPTIONS: SignalStatus[] = ['PENDING', 'OPEN', 'TP1', 'TP2', 'TP3', 'SL', 'CLOSED', 'EXPIRED'];
const LEVEL_TONE: Record<SignalLevel, { text: string; bg: string; border: string }> = {
  STRONG: { text: 'text-gold', bg: 'bg-gold/10', border: 'border-gold/35' },
  TREND: { text: 'text-bull', bg: 'bg-bull/10', border: 'border-bull/35' },
  MEDIUM: { text: 'text-slate', bg: 'bg-slate/10', border: 'border-slate/35' },
  EARLY: { text: 'text-slate', bg: 'bg-slate/10', border: 'border-slate/35' },
};
const SIGNAL_LEVELS: SignalLevel[] = ['TREND', 'STRONG', 'MEDIUM', 'EARLY'];
const LEVEL_LABELS: Record<SignalLevel, string> = { STRONG: 'STRONG', TREND: 'TREND', MEDIUM: 'MEDIUM', EARLY: 'WATCH' };
const LEVEL_RISK_NOTES: Record<SignalLevel, string> = { STRONG: '', TREND: '', MEDIUM: 'Increasing risk management needed', EARLY: 'Early entry - use smaller position size' };

function readSavedCostPips(): number {
  try {
    const raw = localStorage.getItem('aurum:brokerCost');
    if (!raw) return 35;
    const parsed = JSON.parse(raw) as Partial<{ spreadPips: number; slippagePips: number }>;
    const spread = Number.isFinite(parsed.spreadPips) ? Number(parsed.spreadPips) : 30;
    const slip = Number.isFinite(parsed.slippagePips) ? Number(parsed.slippagePips) : 5;
    return Math.max(0, spread + slip);
  } catch {
    return 35;
  }
}

function isTooLate(signal: Signal, livePrice: number): boolean {
  if (signal.isBacktest) return false;
  if (signal.status === 'TP1' || signal.status === 'TP2' || signal.status === 'TP3') return true;
  if (signal.status !== 'OPEN' && signal.status !== 'PENDING') return false;
  if (!Number.isFinite(livePrice) || livePrice <= 0 || signal.tp1 <= 0) return false;
  return signal.direction === 'BUY' ? livePrice >= signal.tp1 : livePrice <= signal.tp1;
}

export function SignalFeed() {
  const signals = useStore((state) => state.signals);
  const marketStatus = useStore((state) => state.marketStatus);
  const pushToast = useStore((state) => state.pushToast);
  const selectSignal = useStore((state) => state.selectSignal);
  const selectedSignalId = useStore((state) => state.selectedSignalId);
  const { playSignalBeep } = useSound();

  const [direction, setDirection] = useState<DirectionFilter>('ALL');
  const [timeframe, setTimeframe] = useState<TFFilter>('ALL');
  const [status, setStatus] = useState<StatusFilter>('ALL');
  const [level, setLevel] = useState<LevelFilter>('ALL');
  const [source, setSource] = useState<SourceFilter>('ALL');
  const [remoteSignals, setRemoteSignals] = useState<Signal[] | null>(null);
  const [loading, setLoading] = useState(false);
  const [, setTick] = useState(0);

  // Refresh relative age labels smoothly every 5s.
  useEffect(() => {
    const timer = window.setInterval(() => setTick((t) => t + 1), 5000);
    return () => window.clearInterval(timer);
  }, []);

  useEffect(() => {
    const controller = new AbortController();
    setLoading(true);
    getSignals({
      limit: 1000,
      direction: direction === 'ALL' ? undefined : direction,
      timeframe: timeframe === 'ALL' ? undefined : timeframe,
      status: status === 'ALL' ? undefined : status,
      level: level === 'ALL' ? undefined : level,
      mode: source === 'ALL' ? 'all' : source.toLowerCase(),
      signal: controller.signal,
    })
      .then((rows) => {
        if (!controller.signal.aborted) setRemoteSignals(rows);
      })
      .catch(() => {
        if (!controller.signal.aborted) setRemoteSignals(null);
      })
      .finally(() => {
        if (!controller.signal.aborted) setLoading(false);
      });
    return () => controller.abort();
  }, [direction, timeframe, status, level, source]);

  // Anchor "now" to real market UTC timestamp so host PC clock skew never creates "in 6 hours".
  const nowSec = marketStatus?.updatedAt && marketStatus.updatedAt > 0
    ? marketStatus.updatedAt
    : Math.floor(Date.now() / 1000);
  const livePrice = marketStatus?.price ?? 0;
  const costPips = readSavedCostPips();

  const filtered = useMemo(() => {
    const byId = new Map<string, Signal>();
    if (remoteSignals) {
      for (const s of remoteSignals) byId.set(s.id, s);
    }
    for (const s of signals) {
      const ok =
        (direction === 'ALL' || s.direction === direction) &&
        (timeframe === 'ALL' || s.timeframe === timeframe) &&
        (status === 'ALL' || s.status === status) &&
        (level === 'ALL' || s.signalLevel === level) &&
        (source === 'ALL' || (source === 'BACKTEST' ? Boolean(s.isBacktest) : !s.isBacktest));
      if (ok) byId.set(s.id, s);
    }
    // Always pin newest live signals at the top above backtest entries.
    return Array.from(byId.values()).sort((a, b) => {
      const aLive = a.isBacktest ? 0 : 1;
      const bLive = b.isBacktest ? 0 : 1;
      if (aLive !== bLive) return bLive - aLive;
      return b.time - a.time;
    });
  }, [remoteSignals, signals, direction, timeframe, status, level, source]);

  const handleTestAlert = async () => {
    playSignalBeep('BUY');
    const perm = await requestNotificationPermission();
    pushToast({
      title: 'Alert test · Sound & popup active',
      body: perm === 'granted'
        ? 'Browser notifications enabled. New live M1/M5/M15/H1/H4 signals will alert immediately.'
        : 'In-app popup & sound active (allow browser notifications if you want desktop popups).',
      tone: 'info',
    });
  };

  const selectClass = 'rounded-md border border-line bg-elevated px-2 py-1 text-[11px] text-fg outline-none focus:border-gold/60';

  return (
    <section className="panel flex min-h-[420px] flex-col">
      <header className="flex items-center justify-between gap-2 border-b border-line px-3 py-2.5 sm:px-4">
        <div className="flex items-center gap-2">
          <h2 className="text-sm font-semibold text-fg">Signal feed</h2>
          <span className="rounded-full bg-elevated px-2 py-0.5 font-mono text-[10px] text-muted">
            {loading ? '…' : filtered.length}
          </span>
        </div>
        <div className="flex items-center gap-1.5">
          <button
            type="button"
            onClick={() => void handleTestAlert()}
            title="Enable and test sound & popup alerts for new live signals"
            className="inline-flex items-center gap-1 rounded-md border border-line bg-elevated px-2 py-1 text-[10px] font-semibold text-muted transition-colors hover:border-gold/40 hover:text-gold"
          >
            <BellRing size={12} /> Alerts
          </button>
          <SlidersHorizontal size={15} className="text-muted" />
        </div>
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
        <select value={level} onChange={(e) => setLevel(e.target.value as LevelFilter)} className={selectClass} aria-label="Filter by signal type">
          <option value="ALL">All types</option>
          {SIGNAL_LEVELS.map((lvl) => <option key={lvl} value={lvl}>{LEVEL_LABELS[lvl as SignalLevel]}</option>)}
        </select>
        <select value={source} onChange={(e) => setSource(e.target.value as SourceFilter)} className={selectClass} aria-label="Filter by source">
          <option value="ALL">Live &amp; Backtest</option>
          <option value="LIVE">Live only</option>
          <option value="BACKTEST">Backtest only</option>
        </select>
      </div>

      <div className="thin-scrollbar flex-1 space-y-2 overflow-y-auto p-2.5 sm:p-3" style={{ maxHeight: 'min(68vh, 760px)' }}>
        {!filtered.length && (
          <div className="flex h-48 flex-col items-center justify-center gap-2 text-center text-muted">
            <Inbox size={28} className="opacity-50" />
            <p className="text-sm">No signals match these filters.</p>
            <p className="text-xs opacity-70">Closed-candle M1/M5/M15/H1/H4 signals appear automatically here.</p>
          </div>
        )}
        {filtered.map((signal) => {
          const tone = signalTone(signal.direction);
          const levelTone = LEVEL_TONE[signal.signalLevel as SignalLevel];
          const statusTone = STATUS_TONE[signal.status];
          const Arrow = signal.direction === 'BUY' ? ArrowUpRight : ArrowDownRight;
          const riskNote = LEVEL_RISK_NOTES[signal.signalLevel as SignalLevel] || '';
          const isTrend = signal.signalLevel === 'TREND';
          const showConfidenceBar = !isTrend && signal.confidence > 0;
          const tooLate = isTooLate(signal, livePrice);
          const isClosed = signal.status === 'SL' || signal.status === 'CLOSED' || signal.status === 'EXPIRED';
          const isPartialTp = signal.status === 'TP1' || signal.status === 'TP2' || signal.status === 'TP3';
          const netPips = isClosed && signal.status !== 'EXPIRED'
            ? signal.outcomePips - costPips
            : signal.outcomePips;
          const outcomeLabel = signal.status === 'EXPIRED'
            ? 'EXPIRED'
            : netPips > 0
              ? 'WIN'
              : netPips < 0
                ? 'LOSS'
                : 'BE';
          const outcomeTone = outcomeLabel === 'WIN'
            ? 'border-bull/40 bg-bull/15 text-bull'
            : outcomeLabel === 'LOSS'
              ? 'border-bear/40 bg-bear/15 text-bear'
              : 'border-line bg-elevated text-muted';
          const sessionText = signal.session && signal.session !== 'UNKNOWN'
            ? signal.session.replace(/_/g, ' ')
            : 'ASIA';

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
                <div className="flex flex-wrap items-center gap-1.5">
                  <span className={`inline-flex items-center gap-1 rounded-lg border px-2 py-1 text-xs font-bold ${tone.text} ${tone.bg} ${tone.border}`}>
                    <Arrow size={13} /> {tone.label}
                  </span>
                  <span className="font-mono text-[11px] font-semibold text-fg">{signal.timeframe}</span>
                  {tooLate && (
                    <span className="rounded border border-warn/45 bg-warn/15 px-1.5 py-0.5 font-mono text-[9px] font-bold uppercase text-warn" title="Live price has already reached TP1">
                      Too late
                    </span>
                  )}
                </div>
                <div className="flex items-center gap-1">
                  {isClosed && (
                    <span className={`rounded border px-1.5 py-0.5 font-mono text-[9px] font-bold ${outcomeTone}`}>
                      {outcomeLabel} {formatPips(netPips)}p
                    </span>
                  )}
                  {isPartialTp && signal.outcomePips !== 0 && (
                    <span className="rounded border border-bull/35 bg-bull/10 px-1.5 py-0.5 font-mono text-[9px] font-bold text-bull">
                      {formatPips(signal.outcomePips)}p
                    </span>
                  )}
                  <span className={`rounded-full border px-2 py-0.5 text-[10px] font-semibold ${statusTone.chip}`}>
                    {STATUS_LABEL[signal.status]}
                  </span>
                </div>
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

              {showConfidenceBar ? (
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
              ) : (
                <div className="mt-2 font-mono text-[10px] text-muted">
                  Rule-based Trail (10, 3.0) · closed candle
                </div>
              )}

              <div className="mt-2 flex items-center justify-between gap-2 font-mono text-[10px] text-muted">
                <span className="truncate">
                  {(() => {
                    const pair = formatRRPair(signal.entry, signal.sl, signal.tp1, signal.tp2);
                    return `TP1 ${pair.tp1} · TP2 ${pair.tp2} · ${sessionText}`;
                  })()}
                </span>
                <span className="inline-flex shrink-0 items-center gap-1">
                  <Clock3 size={11} /> {formatTime(signal.time)} · {formatRelative(signal.time, nowSec)}
                </span>
              </div>
              {riskNote && (
                <div className="mt-1 text-[10px] text-info">{riskNote}</div>
              )}
              {signal.signalLevel && (
                <div className="mt-1 flex items-center gap-1.5 text-[10px]">
                  <span className={`rounded border px-1.5 py-0.5 font-mono font-bold ${levelTone?.border ?? 'border-line'} ${levelTone?.bg ?? 'bg-elevated'} ${levelTone?.text ?? 'text-fg'}`}>
                    {LEVEL_LABELS[signal.signalLevel as SignalLevel] ?? signal.signalLevel}
                  </span>
                  {signal.isBacktest ? (
                    <span className="rounded border border-info/35 bg-info/10 px-1.5 py-0.5 font-mono text-[9px] text-info">
                      backtest
                    </span>
                  ) : (
                    <span className="rounded border border-bull/35 bg-bull/10 px-1.5 py-0.5 font-mono text-[9px] text-bull">
                      live
                    </span>
                  )}
                </div>
              )}
            </button>
          );
        })}
      </div>
    </section>
  );
}
