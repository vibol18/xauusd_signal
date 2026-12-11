import { useEffect, useState } from 'react';
import { ArrowDownRight, ArrowUpRight, Minus } from 'lucide-react';
import type { Timeframe } from '@/types';
import { getRecommendation } from '@/lib/api';
import type { Recommendation, RecommendationAction } from '@/types/recommendation';

const POLL_MS = 15000;

const TONES: Record<RecommendationAction, { tone: string; Icon: typeof Minus }> = {
  BUY: { tone: 'border-bull/45 bg-bull/15 text-bull', Icon: ArrowUpRight },
  SELL: { tone: 'border-bear/45 bg-bear/15 text-bear', Icon: ArrowDownRight },
  HOLD: { tone: 'border-gold/40 bg-gold/10 text-gold', Icon: Minus },
};

const DISTRIBUTION: Array<{ key: 'BUY' | 'SELL' | 'HOLD'; className: string }> = [
  { key: 'BUY', className: 'bg-bull' },
  { key: 'HOLD', className: 'bg-gold' },
  { key: 'SELL', className: 'bg-bear' },
];

function whenLabel(iso: string): string {
  if (!iso) return '';
  const date = new Date(iso);
  return Number.isNaN(date.getTime()) ? '' : date.toLocaleTimeString();
}

/** Live BUY / SELL / HOLD stance for the active chart timeframe. */
export function RecommendationBadge({ timeframe }: { timeframe: Timeframe }) {
  const [rec, setRec] = useState<Recommendation | null>(null);
  const [stale, setStale] = useState(false);

  useEffect(() => {
    const controller = new AbortController();
    setStale(false);
    const load = async () => {
      try {
        const next = await getRecommendation(timeframe, controller.signal);
        if (controller.signal.aborted) return;
        setRec(next);
        setStale(false);
      } catch {
        if (!controller.signal.aborted) setStale(true);
      }
    };
    void load();
    const timer = window.setInterval(() => void load(), POLL_MS);
    return () => {
      controller.abort();
      window.clearInterval(timer);
    };
  }, [timeframe]);

  const action: RecommendationAction = rec?.action ?? 'HOLD';
  const { tone, Icon } = TONES[action];
  const confidence = rec?.confidence ?? 0;
  const values: Record<'BUY' | 'SELL' | 'HOLD', number> = {
    BUY: rec?.buy ?? 0,
    SELL: rec?.sell ?? 0,
    HOLD: rec?.hold ?? 100,
  };
  const total = Math.max(values.BUY + values.SELL + values.HOLD, 1);
  const when = rec ? whenLabel(rec.updatedAt) : '';
  const title = rec
    ? `${rec.reason || action}${when ? ` · ${when}` : ''}`
    : 'Waiting for the AI engine to analyse this timeframe';

  return (
    <div
      className="flex items-center gap-2"
      title={title}
      aria-label={`Recommendation ${action}${rec ? ` ${confidence.toFixed(0)} percent` : ''}${stale ? ' (stale)' : ''}`}
    >
      <span
        className={`inline-flex items-center gap-0.5 rounded-md border px-1.5 py-0.5 text-[10px] font-bold tracking-wide ${tone}`}
      >
        <Icon size={11} /> {action}
      </span>
      <span className="font-mono text-[10px] text-muted">{rec ? `${confidence.toFixed(0)}%` : '—'}</span>
      <span className="hidden h-1.5 w-16 overflow-hidden rounded-full bg-elevated sm:flex">
        {DISTRIBUTION.map(({ key, className }) => (
          <span
            key={key}
            className={`h-full ${className}`}
            style={{ width: `${(values[key] / total) * 100}%` }}
          />
        ))}
      </span>
    </div>
  );
}
