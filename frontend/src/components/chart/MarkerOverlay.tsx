import { useEffect, useReducer, useRef, type RefObject } from 'react';
import type { IChartApi, ISeriesApi, UTCTimestamp } from 'lightweight-charts';
import type { Candle } from '@/types';
import type { GoldChartSignal, GoldRejectedMarker } from '@/lib/goldSignals';
import { formatDateTime } from '@/lib/format';
import { isCreateTool } from '@/types/drawing';
import { useDrawingsStore } from '@/store/useDrawingsStore';

interface MarkerOverlayProps {
  chart: RefObject<IChartApi | null>;
  series: RefObject<{ candle: ISeriesApi<'Candlestick'> } | null>;
  container: RefObject<HTMLDivElement | null>;
  candles: Candle[];
  signals: GoldChartSignal[];
  rejectedMarkers: GoldRejectedMarker[];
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
  rejectedMarkers,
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
  const countsRef = useRef({ signals: 0, rejected: 0, showRejected: true });
  countsRef.current = {
    signals: signals.length,
    rejected: rejectedMarkers.length,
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
        const { signals: sc, rejected: rc, showRejected: sr } = countsRef.current;
        const sig = `${firstX}|${lastX}|${firstY}|${lastY}|${el.clientWidth}x${el.clientHeight}|${sc}:${rc}:${sr}`;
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

  const tradeTimesBySide = new Set<string>();
  for (const sig of signals) {
    tradeTimesBySide.add(`${sig.time}:${sig.direction}`);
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
        const sameBarTrade = isBearish
          ? tradeTimesBySide.has(`${rm.time}:SELL`)
          : tradeTimesBySide.has(`${rm.time}:BUY`);
        const offset = sameBarTrade ? 56 : 12;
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

      {/* Confirmed BUY / SELL big arrows drawn strictly above all zones and lines */}
      {signals.map((sig) => {
        const x = xOf(sig.time);
        if (x === null || x < -32 || x > width + 32) return null;
        const isBuy = sig.direction === 'BUY';
        const rawY = yOf(isBuy ? sig.candleLow : sig.candleHigh);
        if (rawY === null) return null;

        const yTip = isBuy
          ? Math.min(height - 46, Math.max(14, rawY + 8))
          : Math.max(46, Math.min(height - 14, rawY - 8));
        const fill = isBuy ? '#089981' : '#F23645';
        const stroke = isBuy ? '#022c22' : '#450a0a';

        const arrowPath = isBuy
          ? `M ${x} ${yTip} L ${x + 10} ${yTip + 13} L ${x + 4} ${yTip + 13} L ${x + 4} ${yTip + 24} L ${x - 4} ${yTip + 24} L ${x - 4} ${yTip + 13} L ${x - 10} ${yTip + 13} Z`
          : `M ${x} ${yTip} L ${x + 10} ${yTip - 13} L ${x + 4} ${yTip - 13} L ${x + 4} ${yTip - 24} L ${x - 4} ${yTip - 24} L ${x - 4} ${yTip - 13} L ${x - 10} ${yTip - 13} Z`;

        const badgeY = isBuy ? yTip + 26 : yTip - 42;
        const textY = isBuy ? yTip + 37.5 : yTip - 30.5;
        const title = `${sig.direction} ${sig.timeframe} @ ${sig.entry.toFixed(2)} (${formatDateTime(sig.time)}) — click for details`;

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
              x={x - 20}
              y={isBuy ? yTip - 2 : yTip - 44}
              width={40}
              height={46}
              fill="transparent"
            />
            <path d={arrowPath} fill={fill} stroke={stroke} strokeWidth={1.5} strokeLinejoin="round" />
            <rect
              x={x - 17}
              y={badgeY}
              width={34}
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
              fontSize={10}
              fontWeight={800}
              fontFamily="JetBrains Mono, ui-monospace, monospace"
            >
              {isBuy ? 'BUY' : 'SELL'}
            </text>
          </g>
        );
      })}
    </svg>
  );
}
