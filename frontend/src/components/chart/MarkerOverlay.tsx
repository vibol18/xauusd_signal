import { useEffect, useReducer, useRef, type RefObject } from 'react';
import type { IChartApi, ISeriesApi, UTCTimestamp } from 'lightweight-charts';
import type { Candle } from '@/types';
import type { GoldChartSignal, GoldRejectedMarker, TrailFlipSignal } from '@/lib/goldSignals';
import { formatDateTime } from '@/lib/format';
import { isCreateTool } from '@/types/drawing';
import { useDrawingsStore } from '@/store/useDrawingsStore';

interface MarkerOverlayProps {
  chart: RefObject<IChartApi | null>;
  series: RefObject<{ candle: ISeriesApi<'Candlestick'> } | null>;
  container: RefObject<HTMLDivElement | null>;
  candles: Candle[];
  signals: GoldChartSignal[];
  trendSignals: TrailFlipSignal[];
  rejectedMarkers: GoldRejectedMarker[];
  showTrendSignals: boolean;
  showRejected: boolean;
  onSelectSignal: (id: string) => void;
  onSelectRejected: (marker: GoldRejectedMarker) => void;
}

export function MarkerOverlay({
  chart,
  series,
  container,
  candles,
  signals,
  trendSignals,
  rejectedMarkers,
  showTrendSignals,
  showRejected,
  onSelectSignal,
  onSelectRejected,
}: MarkerOverlayProps) {
  const tool = useDrawingsStore((s) => s.tool);
  const editLocked = useDrawingsStore((s) => s.editLocked);
  const drawingCapture = isCreateTool(tool) && !editLocked;

  const [, forceRender] = useReducer((x: number) => x + 1, 0);
  const sigRef = useRef('');
  const candlesRef = useRef(candles);
  candlesRef.current = candles;
  const countsRef = useRef({ signals: 0, trends: 0, rejected: 0, showTrendSignals: true, showRejected: true });
  countsRef.current = {
    signals: signals.length,
    trends: trendSignals.length,
    rejected: rejectedMarkers.length,
    showTrendSignals,
    showRejected,
  };

  useEffect(() => {
    let alive = true;
    let raf = 0;
    const sync = () => {
      if (!alive) return;
      const c = chart.current;
      const s = series.current;
      const el = container.current;
      if (c && s && el) {
        const data = candlesRef.current;
        const firstX = data.length ? c.timeScale().timeToCoordinate(data[0].time as UTCTimestamp) : null;
        const lastX = data.length ? c.timeScale().timeToCoordinate(data[data.length - 1].time as UTCTimestamp) : null;
        const firstY = data.length ? s.candle.priceToCoordinate(data[data.length - 1].high) : null;
        const lastY = data.length ? s.candle.priceToCoordinate(data[data.length - 1].low) : null;
        const { signals: sc, trends: tc, rejected: rc, showTrendSignals: st, showRejected: sr } = countsRef.current;
        const sig = `${firstX}|${lastX}|${firstY}|${lastY}|${el.clientWidth}x${el.clientHeight}|${sc}:${tc}:${rc}:${st}:${sr}`;
        if (sig !== sigRef.current) {
          sigRef.current = sig;
          forceRender();
        }
      }
      raf = requestAnimationFrame(sync);
    };
    raf = requestAnimationFrame(sync);
    return () => {
      alive = false;
      cancelAnimationFrame(raf);
    };
  }, [chart, series, container]);

  const c = chart.current;
  const s = series.current;
  const el = container.current;
  if (!c || !s || !el || !candles.length) return null;

  const width = el.clientWidth;
  const height = el.clientHeight;
  const timeScale = c.timeScale();
  const xOf = (time: number): number | null => {
    const coord = timeScale.timeToCoordinate(time as UTCTimestamp);
    return coord === null || coord === undefined ? null : Number(coord);
  };
  const yOf = (price: number): number | null => {
    const coord = s.candle.priceToCoordinate(price);
    return coord === null || coord === undefined ? null : Number(coord);
  };

  const trendTimesBySide = new Set<string>();
  if (showTrendSignals) {
    for (const ts of trendSignals) {
      trendTimesBySide.add(`${ts.time}:${ts.direction}`);
    }
  }
  const mlTimesBySide = new Set<string>();
  for (const sig of signals) {
    mlTimesBySide.add(`${sig.time}:${sig.direction}`);
  }

  const hitStyle = drawingCapture ? 'pointer-events-none' : 'pointer-events-auto cursor-pointer';

  return (
    <svg
      className="pointer-events-none absolute inset-0 z-30 h-full w-full overflow-hidden"
      width={width}
      height={height}
      aria-label="Chart signal markers"
    >
      {/* Rejected setups as small grey clickable markers */}
      {showRejected && rejectedMarkers.map((rm) => {
        const x = xOf(rm.time);
        if (x === null || x < -16 || x > width + 16) return null;
        const isBearish = rm.bias === 'SELL';
        const anchorPrice = isBearish ? rm.candleHigh : rm.candleLow;
        const rawY = yOf(anchorPrice);
        if (rawY === null) return null;
        const sideKey = isBearish ? `${rm.time}:SELL` : `${rm.time}:BUY`;
        const hasTrend = trendTimesBySide.has(sideKey);
        const hasMl = mlTimesBySide.has(sideKey);
        const offset = hasMl ? (hasTrend ? 82 : 56) : (hasTrend ? 34 : 12);
        const cy = isBearish
          ? Math.max(10, rawY - offset)
          : Math.min(height - 10, rawY + offset);
        const label = `Rejected ${rm.bias} setup (${rm.timeframe} · ${formatDateTime(rm.time)}) · Conf ${rm.confluence.toFixed(0)}% · ML ${rm.mlConfidence.toFixed(0)}% — click for reason`;

        return (
          <g
            key={`rej-${rm.id}`}
            className={hitStyle}
            onClick={(e) => {
              e.stopPropagation();
              onSelectRejected(rm);
            }}
            role="button"
            tabIndex={0}
            aria-label={label}
            onKeyDown={(e) => {
              if (e.key === 'Enter' || e.key === ' ') {
                e.preventDefault();
                onSelectRejected(rm);
              }
            }}
          >
            <title>{label}</title>
            <circle cx={x} cy={cy} r={11} fill="transparent" />
            <polygon
              points={`${x},${cy - 5} ${x + 5},${cy} ${x},${cy + 5} ${x - 5},${cy}`}
              fill="#94a3b8"
              stroke="#0f172a"
              strokeWidth={1.25}
              opacity={0.92}
            />
          </g>
        );
      })}

      {/* Trail-stop trend-flip BUY / SELL bold labels (closed candles only, on top of zones & lines) */}
      {showTrendSignals && trendSignals.map((ts) => {
        const x = xOf(ts.time);
        if (x === null || x < -36 || x > width + 36) return null;
        const isBuy = ts.direction === 'BUY';
        const rawY = yOf(isBuy ? ts.candleLow : ts.candleHigh);
        if (rawY === null) return null;

        const textColor = isBuy ? '#22c55e' : '#ef4444';
        const yArrowTip = isBuy
          ? Math.min(height - 26, Math.max(10, rawY + 6))
          : Math.max(26, Math.min(height - 10, rawY - 6));
        const triangle = isBuy
          ? `${x},${yArrowTip} ${x + 6},${yArrowTip + 7} ${x - 6},${yArrowTip + 7}`
          : `${x},${yArrowTip} ${x + 6},${yArrowTip - 7} ${x - 6},${yArrowTip - 7}`;
        const labelY = isBuy ? yArrowTip + 21 : yArrowTip - 11;
        const tooltip = `Trend ${ts.direction} (${ts.timeframe} · ${formatDateTime(ts.time)}) · Close ${ts.close.toFixed(2)} · Trail ${ts.trailPrice.toFixed(2)}`;

        return (
          <g key={ts.id} aria-label={tooltip}>
            <title>{tooltip}</title>
            <polygon
              points={triangle}
              fill={textColor}
              stroke="#070b12"
              strokeWidth={1.5}
              strokeLinejoin="round"
            />
            <text
              x={x}
              y={labelY}
              textAnchor="middle"
              fill={textColor}
              stroke="#070b12"
              strokeWidth={4}
              paintOrder="stroke"
              strokeLinejoin="round"
              fontSize={13}
              fontWeight={900}
              letterSpacing={0.6}
              fontFamily="JetBrains Mono, ui-monospace, monospace"
            >
              {isBuy ? 'BUY' : 'SELL'}
            </text>
          </g>
        );
      })}

      {/* Strict ML STRONG BUY / STRONG SELL arrows drawn strictly above all zones and lines */}
      {signals.map((sig) => {
        const x = xOf(sig.time);
        if (x === null || x < -48 || x > width + 48) return null;
        const isBuy = sig.direction === 'BUY';
        const rawY = yOf(isBuy ? sig.candleLow : sig.candleHigh);
        if (rawY === null) return null;

        const hasTrendSameBar = trendTimesBySide.has(`${sig.time}:${sig.direction}`);
        const baseGap = hasTrendSameBar ? 32 : 8;
        const yTip = isBuy
          ? Math.min(height - 46, Math.max(14, rawY + baseGap))
          : Math.max(46, Math.min(height - 14, rawY - baseGap));
        const fill = isBuy ? '#089981' : '#F23645';
        const stroke = isBuy ? '#022c22' : '#450a0a';

        const arrowPath = isBuy
          ? `M ${x} ${yTip} L ${x + 10} ${yTip + 13} L ${x + 4} ${yTip + 13} L ${x + 4} ${yTip + 24} L ${x - 4} ${yTip + 24} L ${x - 4} ${yTip + 13} L ${x - 10} ${yTip + 13} Z`
          : `M ${x} ${yTip} L ${x + 10} ${yTip - 13} L ${x + 4} ${yTip - 13} L ${x + 4} ${yTip - 24} L ${x - 4} ${yTip - 24} L ${x - 4} ${yTip - 13} L ${x - 10} ${yTip - 13} Z`;

        const badgeY = isBuy ? yTip + 26 : yTip - 42;
        const textY = isBuy ? yTip + 37 : yTip - 31;
        const strongLabel = isBuy ? 'STRONG BUY' : 'STRONG SELL';
        const badgeWidth = isBuy ? 74 : 80;
        const title = `${strongLabel} ${sig.timeframe} @ ${sig.entry.toFixed(2)} (${formatDateTime(sig.time)}) — click for details`;

        return (
          <g
            key={`sig-${sig.id}`}
            className={hitStyle}
            onClick={(e) => {
              e.stopPropagation();
              onSelectSignal(sig.id);
            }}
            role="button"
            tabIndex={0}
            aria-label={title}
            onKeyDown={(e) => {
              if (e.key === 'Enter' || e.key === ' ') {
                e.preventDefault();
                onSelectSignal(sig.id);
              }
            }}
          >
            <title>{title}</title>
            <rect
              x={x - badgeWidth / 2}
              y={isBuy ? yTip - 2 : yTip - 44}
              width={badgeWidth}
              height={46}
              fill="transparent"
            />
            <path d={arrowPath} fill={fill} stroke={stroke} strokeWidth={1.5} strokeLinejoin="round" />
            <rect
              x={x - badgeWidth / 2}
              y={badgeY}
              width={badgeWidth}
              height={16}
              rx={3}
              fill={fill}
              stroke={stroke}
              strokeWidth={1.25}
            />
            <text
              x={x}
              y={textY}
              textAnchor="middle"
              fill="#ffffff"
              fontSize={9.5}
              fontWeight={800}
              fontFamily="JetBrains Mono, ui-monospace, monospace"
            >
              {strongLabel}
            </text>
          </g>
        );
      })}
    </svg>
  );
}
