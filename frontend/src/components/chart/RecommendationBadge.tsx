import { useEffect, useState } from 'react';
import { ArrowDownRight, ArrowUpRight, Pause } from 'lucide-react';
import type { Timeframe } from '@/types';
import { getRecommendation } from '@/lib/api';
import { formatTime } from '@/lib/format';
import { useStore } from '@/store/useStore';
import type { Recommendation, RecommendationAction } from '@/types/recommendation';

const POLL_MS = 15000;

type DisplayBadge = 'BUY' | 'SELL' | 'WAIT';

const TONES: Record<DisplayBadge, { tone: string; Icon: typeof Pause }> = {
  BUY: { tone: 'border-bull/45 bg-bull/15 text-bull', Icon: ArrowUpRight },
  SELL: { tone: 'border-bear/45 bg-bear/15 text-bear', Icon: ArrowDownRight },
  WAIT: { tone: 'border-line bg-elevated text-muted', Icon: Pause },
};

const DISTRIBUTION: Array<{ key: 'BUY' | 'SELL' | 'HOLD'; className: string }> = [
  { key: 'BUY', className: 'bg-bull' },
  { key: 'HOLD', className: 'bg-gold' },
  { key: 'SELL', className: 'bg-bear' },
];

function whenLabel(iso: string): string {
  if (!iso) return '';
  const ms = Date.parse(iso);
  return Number.isNaN(ms) ? '' : formatTime(Math.floor(ms / 1000), true);
}

/** Live header stance synced strictly with backend gates & thresholds. */
export function RecommendationBadge({ timeframe }: { timeframe: Timeframe }) {
  const settings = useStore((s) => s.settings);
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

  const rawAction: RecommendationAction = rec?.action ?? 'HOLD';
  const minConf = rec?.minConfluence ?? settings.minConfluence;
  const minMl = rec?.minMlConfidence ?? settings.minMlConfidence;
  const confScore = rec?.confluence ?? 0;
  const mlConf = rec?.mlConfidence ?? (rawAction === 'SELL' ? (rec?.sell ?? 0) : (rec?.buy ?? 0));
  const passedThresholds = Boolean(
    rec &&
    rawAction !== 'HOLD' &&
    (rec.meetsThresholds ?? (Math.abs(confScore) >= minConf && mlConf >= minMl)),
  );
  const badge: DisplayBadge = passedThresholds ? (rawAction as 'BUY' | 'SELL') : 'WAIT';
  const { tone, Icon } = TONES[badge];

  const values: Record<'BUY' | 'SELL' | 'HOLD', number> = {
    BUY: rec?.buy ?? 0,
    SELL: rec?.sell ?? 0,
    HOLD: rec?.hold ?? 100,
  };
  const total = Math.max(values.BUY + values.SELL + values.HOLD, 1);
  const when = rec ? whenLabel(rec.updatedAt) : '';
  const title = rec
    ? `${rec.reason || badge}${when ? ` · ${when}` : ''}`
    : 'Waiting for the AI engine to analyse this timeframe';

  return (
    <div
      className="flex flex-wrap items-center gap-2"
      title={title}
      aria-label={`Signal stance ${badge}${rec ? ` ML ${mlConf.toFixed(0)} percent, Confluence ${confScore.toFixed(0)} percent` : ''}${stale ? ' (stale)' : ''}`}
    >
      <span
        className={`inline-flex items-center gap-1 rounded-md border px-2 py-0.5 text-[10px] font-bold tracking-wide ${tone}`}
      >
        <Icon size={11} /> {badge}
      </span>
      {rec?.scanStale && (
        <span
          className="rounded border border-bear/50 bg-bear/15 px-1.5 py-0.5 font-mono text-[10px] font-bold text-bear"
          title={`Last scan ${rec.scanLagCandles ?? 0} candles behind latest closed bar`}
        >
          SCAN STALE ({rec.scanLagCandles ?? '>2'} bars)
        </span>
      )}
      <span className="font-mono text-[10px] text-muted">
        {rec
          ? `ML Prob: ${mlConf.toFixed(0)}% (req ${minMl}%) · Score: ${confScore > 0 ? '+' : ''}${confScore.toFixed(0)}% (req ${minConf}%)`
          : 'Waiting for evaluation'}
      </span>
      <span className="hidden h-1.5 w-16 overflow-hidden rounded-full bg-elevated sm:flex" title={`ML Buy ${values.BUY.toFixed(0)}% / Wait ${values.HOLD.toFixed(0)}% / Sell ${values.SELL.toFixed(0)}%`}>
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
