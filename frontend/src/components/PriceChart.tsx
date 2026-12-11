import { memo, useCallback, useEffect, useMemo, useRef, useState } from 'react';
import {
  ColorType,
  CrosshairMode,
  LineStyle,
  createChart,
  type CandlestickData,
  type IChartApi,
  type IPriceLine,
  type ISeriesApi,
  type LineData,
  type MouseEventParams,
  type SeriesMarker,
  type UTCTimestamp,
} from 'lightweight-charts';
import { Activity, CandlestickChart, Layers3, TrendingUp } from 'lucide-react';
import { TIMEFRAME_SECONDS, TIMEFRAMES, type Candle, type Signal, type Timeframe } from '@/types';
import { formatPrice } from '@/lib/format';
import { selectActiveCandles, selectSelectedSignal, useStore, type OverlayKey } from '@/store/useStore';
import { useDrawingsStore } from '@/store/useDrawingsStore';
import { DrawingLayer } from '@/components/chart/DrawingLayer';
import { DrawingToolbar } from '@/components/chart/DrawingToolbar';
import { RecommendationBadge } from '@/components/chart/RecommendationBadge';

interface ChartSeries {
  candle: ISeriesApi<'Candlestick'>;
  ema9: ISeriesApi<'Line'>;
  ema21: ISeriesApi<'Line'>;
  ema50: ISeriesApi<'Line'>;
  ema200: ISeriesApi<'Line'>;
  supertrend: ISeriesApi<'Line'>;
}

interface Shape {
  x: number;
  y: number;
  width: number;
  height: number;
  fill: string;
  stroke: string;
  dashed?: boolean;
}

interface OverlayOption {
  key: OverlayKey;
  label: string;
  icon: typeof Activity;
}

const OVERLAY_OPTIONS: OverlayOption[] = [
  { key: 'emas', label: 'EMA', icon: Activity },
  { key: 'srZones', label: 'S/R', icon: Layers3 },
  { key: 'orderBlocks', label: 'OB', icon: CandlestickChart },
  { key: 'fvgs', label: 'FVG', icon: Layers3 },
  { key: 'fibonacci', label: 'Fib', icon: TrendingUp },
  { key: 'supertrend', label: 'SuperT', icon: Activity },
];

const EMA_COLORS: Record<'9' | '21' | '50' | '200', string> = {
  '9': '#f5a524',
  '21': '#5b9cf8',
  '50': '#b47cf0',
  '200': '#e0e6f2',
};

function ema(candles: Candle[], period: number): LineData[] {
  if (candles.length < period) return [];
  const multiplier = 2 / (period + 1);
  let value = candles.slice(0, period).reduce((sum, c) => sum + c.close, 0) / period;
  const result: LineData[] = [{ time: candles[period - 1].time as UTCTimestamp, value }];
  for (let i = period; i < candles.length; i++) {
    value = (candles[i].close - value) * multiplier + value;
    result.push({ time: candles[i].time as UTCTimestamp, value });
  }
  return result;
}

function supertrend(candles: Candle[], period = 10, multiplier = 3): LineData[] {
  if (candles.length < period + 1) return [];
  let atr = 0;
  let previousClose = candles[0].close;
  let finalUpper = 0;
  let finalLower = 0;
  let trend = 1;
  const output: LineData[] = [];
  for (let i = 0; i < candles.length; i++) {
    const candle = candles[i];
    const trueRange = Math.max(
      candle.high - candle.low,
      Math.abs(candle.high - previousClose),
      Math.abs(candle.low - previousClose),
    );
    atr = i === 0 ? trueRange : (atr * (period - 1) + trueRange) / period;
    const basic = (candle.high + candle.low) / 2;
    let upper = basic + multiplier * atr;
    let lower = basic - multiplier * atr;
    if (finalUpper && candle.close > finalUpper) trend = 1;
    else if (finalLower && candle.close < finalLower) trend = -1;
    if (trend === 1 && lower < finalLower) lower = finalLower;
    if (trend === -1 && upper > finalUpper) upper = finalUpper;
    finalUpper = upper;
    finalLower = lower;
    output.push({ time: candle.time as UTCTimestamp, value: trend === 1 ? lower : upper });
    previousClose = candle.close;
  }
  return output;
}

function pivotLevels(candles: Candle[], currentPrice: number): number[] {
  const window = candles.slice(-100);
  const levels: number[] = [];
  for (let i = 2; i < window.length - 2; i++) {
    const prev = window[i - 1];
    const next = window[i + 1];
    const item = window[i];
    if (item.high > prev.high && item.high > next.high) levels.push(item.high);
    if (item.low < prev.low && item.low < next.low) levels.push(item.low);
  }
  const clustered: { level: number; touches: number }[] = [];
  levels.forEach((level) => {
    const match = clustered.find((c) => Math.abs(c.level - level) / level < 0.0015);
    if (match) { match.level = (match.level * match.touches + level) / (match.touches + 1); match.touches += 1; }
    else clustered.push({ level, touches: 1 });
  });
  const above = clustered.filter((c) => c.level > currentPrice).sort((a, b) => a.level - b.level).slice(0, 2);
  const below = clustered.filter((c) => c.level < currentPrice).sort((a, b) => b.level - a.level).slice(0, 2);
  return [...above, ...below].map((c) => c.level);
}

function removePriceLines(series: ISeriesApi<'Candlestick'> | undefined, lines: IPriceLine[]): void {
  if (!series) return;
  lines.forEach((line) => {
    try { series.removePriceLine(line); } catch { /* chart already disposed (StrictMode remount) */ }
  });
}

function fibLevels(candles: Candle[]): { level: number; price: number }[] {
  const window = candles.slice(-90);
  if (!window.length) return [];
  const high = Math.max(...window.map((c) => c.high));
  const low = Math.min(...window.map((c) => c.low));
  if (high === low) return [];
  return [0, 0.236, 0.382, 0.5, 0.618, 0.786, 1].map((level) => ({
    level,
    price: high - (high - low) * level,
  }));
}

interface RenderState {
  length: number;
  firstTime: number;
  lastTime: number;
  lastClosed: boolean;
  activeTimeframe: Timeframe;
  emas: boolean;
  supertrend: boolean;
  signals: Signal[];
}

export const PriceChart = memo(function PriceChart({ onSelectSignal }: { onSelectSignal: (id: string) => void }) {
  const containerRef = useRef<HTMLDivElement | null>(null);
  const chartRef = useRef<IChartApi | null>(null);
  const seriesRef = useRef<ChartSeries | null>(null);
  const priceLinesRef = useRef<IPriceLine[]>([]);
  const fibLinesRef = useRef<IPriceLine[]>([]);
  const fittedTimeframeRef = useRef<Timeframe | null>(null);
  const renderStateRef = useRef<RenderState | null>(null);
  const [shapes, setShapes] = useState<Shape[]>([]);

  const candles = useStore(selectActiveCandles);
  const marketStatus = useStore((state) => state.marketStatus);
  const wsStatus = useStore((state) => state.wsStatus);
  const dailyCandles = useStore((state) => state.candlesByTimeframe.D1 ?? []);
  const chartCandles = candles;
  const signals = useStore((state) => state.signals);
  const overlays = useStore((state) => state.overlays);
  const activeTimeframe = useStore((state) => state.activeTimeframe);
  const setActiveTimeframe = useStore((state) => state.setActiveTimeframe);
  const toggleOverlay = useStore((state) => state.toggleOverlay);
  const selectedSignal = useStore(selectSelectedSignal);

  // Load persisted drawings for the symbol once on mount.
  const loadDrawings = useDrawingsStore((s) => s.load);
  useEffect(() => {
    void loadDrawings('XAUUSD');
  }, [loadDrawings]);

  const dataRef = useRef({ candles: chartCandles, signals, overlays, activeTimeframe, onSelectSignal });
  dataRef.current = { candles: chartCandles, signals, overlays, activeTimeframe, onSelectSignal };

  const drawShapes = useCallback(() => {
    const chart = chartRef.current;
    const series = seriesRef.current;
    const container = containerRef.current;
    if (!chart || !series || !container) return;
    const { candles: data, overlays: toggles } = dataRef.current;
    if (!data.length) { setShapes([]); return; }

    const scale = chart.timeScale();
    const width = container.clientWidth;
    const xOf = (time: number): number | null => {
      const coordinate = scale.timeToCoordinate(time as UTCTimestamp);
      if (coordinate === null || coordinate === undefined) return null;
      return Number(coordinate);
    };
    const yOf = (price: number): number | null => {
      const coordinate = series.candle.priceToCoordinate(price);
      return coordinate === null || coordinate === undefined ? null : Number(coordinate);
    };
    const next: Shape[] = [];
    const step = TIMEFRAME_SECONDS[dataRef.current.activeTimeframe];
    const currentPrice = data[data.length - 1].close;

    if (toggles.srZones) {
      pivotLevels(data, currentPrice).forEach((level) => {
        const y = yOf(level);
        if (y === null || y < 0 || y > container.clientHeight) return;
        next.push({
          x: 0, y: y - 1, width, height: 2,
          fill: 'rgba(212, 166, 74, 0.45)', stroke: 'rgba(212, 166, 74, 0.6)', dashed: true,
        });
      });
    }

    if (toggles.orderBlocks || toggles.fvgs) {
      const recent = data.slice(-90);
      const averageBody = recent.reduce((sum, c) => sum + Math.abs(c.close - c.open), 0) / Math.max(1, recent.length);
      for (let i = 0; i < recent.length - 1; i++) {
        const candle = recent[i];
        if (toggles.orderBlocks && Math.abs(candle.close - candle.open) > averageBody * 1.7) {
          const x1 = xOf(candle.time);
          const x2 = xOf(candle.time + step * 3) ?? (x1 !== null ? x1 + step * 3 * (width / 90) : null);
          const yTop = yOf(Math.max(candle.open, candle.close));
          const yBottom = yOf(Math.min(candle.open, candle.close));
          if (x1 !== null && x2 !== null && yTop !== null && yBottom !== null) {
            const bullish = candle.close > candle.open;
            next.push({
              x: Math.min(x1, x2), y: yTop, width: Math.max(6, Math.abs(x2 - x1)), height: Math.max(3, yBottom - yTop),
              fill: bullish ? 'rgba(22, 199, 132, 0.13)' : 'rgba(234, 57, 67, 0.13)',
              stroke: bullish ? 'rgba(22, 199, 132, 0.5)' : 'rgba(234, 57, 67, 0.5)',
            });
          }
        }
        if (toggles.fvgs && i >= 1 && i + 1 < recent.length) {
          const first = recent[i - 1];
          const third = recent[i + 1];
          const bullishGap = third.low > first.high;
          const bearishGap = third.high < first.low;
          if (bullishGap || bearishGap) {
            const x1 = xOf(first.time);
            const x2 = xOf(third.time);
            const yTop = yOf(Math.max(first.high, third.high));
            const yBottom = yOf(Math.min(first.low, third.low));
            if (x1 !== null && x2 !== null && yTop !== null && yBottom !== null) {
              next.push({
                x: x1, y: yTop, width: Math.max(6, x2 - x1), height: Math.max(3, yBottom - yTop),
                fill: bullishGap ? 'rgba(91, 156, 248, 0.13)' : 'rgba(180, 124, 240, 0.13)',
                stroke: bullishGap ? 'rgba(91, 156, 248, 0.55)' : 'rgba(180, 124, 240, 0.55)',
              });
            }
          }
        }
      }
    }
    setShapes(next.filter((shape) => shape.x + shape.width > -20 && shape.x < width + 20));
  }, []);

  const drawShapesRef = useRef(drawShapes);
  drawShapesRef.current = drawShapes;

  useEffect(() => {
    const container = containerRef.current;
    if (!container) return;

    const chart = createChart(container, {
      width: container.clientWidth || 800,
      height: container.clientHeight || 420,
      layout: {
        attributionLogo: false,
        background: { type: ColorType.Solid, color: 'transparent' },
        textColor: '#8f9bb3',
        fontSize: 11,
        fontFamily: 'JetBrains Mono, ui-monospace, monospace',
      },
      grid: {
        vertLines: { color: 'rgba(148, 163, 184, 0.07)' },
        horzLines: { color: 'rgba(148, 163, 184, 0.07)' },
      },
      crosshair: {
        mode: CrosshairMode.Normal,
        vertLine: { color: 'rgba(212, 166, 74, 0.5)', labelBackgroundColor: '#3a2f1b' },
        horzLine: { color: 'rgba(212, 166, 74, 0.5)', labelBackgroundColor: '#3a2f1b' },
      },
      rightPriceScale: { borderColor: 'rgba(148, 163, 184, 0.14)', scaleMargins: { top: 0.08, bottom: 0.12 } },
      timeScale: { borderColor: 'rgba(148, 163, 184, 0.14)', timeVisible: true, secondsVisible: false, rightOffset: 6 },
      localization: { priceFormatter: (price: number) => price.toFixed(2) },
    });

    const candle = chart.addCandlestickSeries({
      upColor: '#16c784', downColor: '#ea3943', borderVisible: false,
      wickUpColor: '#16c784', wickDownColor: '#ea3943', priceLineVisible: false,
    });
    const line = (color: string) => chart.addLineSeries({
      color, lineWidth: 1, priceLineVisible: false, lastValueVisible: false, crosshairMarkerVisible: false,
    });
    seriesRef.current = {
      candle,
      ema9: line(EMA_COLORS['9']),
      ema21: line(EMA_COLORS['21']),
      ema50: line(EMA_COLORS['50']),
      ema200: line(EMA_COLORS['200']),
      supertrend: line('#26c6da'),
    };
    chartRef.current = chart;

    const handleClick = (param: MouseEventParams) => {
      if (typeof param.time !== 'number') return;
      const clickedTime = Number(param.time);
      const current = dataRef.current;
      const step = TIMEFRAME_SECONDS[current.activeTimeframe];
      const matches = current.signals
        .filter((signal) => signal.timeframe === current.activeTimeframe)
        .map((signal) => ({ signal, distance: Math.abs(signal.time - clickedTime) }))
        .filter((match) => match.distance <= step * 3)
        .sort((a, b) => a.distance - b.distance);
      if (matches[0]) current.onSelectSignal(matches[0].signal.id);
    };
    const handleRange = () => drawShapesRef.current();
    chart.subscribeClick(handleClick);
    chart.timeScale().subscribeVisibleLogicalRangeChange(handleRange);

    const observer = new ResizeObserver(() => {
      if (!containerRef.current) return;
      chart.resize(containerRef.current.clientWidth, containerRef.current.clientHeight);
      drawShapesRef.current();
    });
    observer.observe(container);
    drawShapesRef.current();

    return () => {
      observer.disconnect();
      chart.unsubscribeClick(handleClick);
      chart.timeScale().unsubscribeVisibleLogicalRangeChange(handleRange);
      chart.remove();
      chartRef.current = null;
      seriesRef.current = null;
      priceLinesRef.current = [];
      fibLinesRef.current = [];
      fittedTimeframeRef.current = null;
      renderStateRef.current = null;
    };
  }, []);

  const candleData = useMemo<CandlestickData[]>(
    () => chartCandles.map((c) => ({
      time: c.time as UTCTimestamp, open: c.open, high: c.high, low: c.low, close: c.close,
    })),
    [chartCandles],
  );

  useEffect(() => {
    const series = seriesRef.current;
    const chart = chartRef.current;
    if (!series || !chart) return;
    const lastCandle = chartCandles[chartCandles.length - 1];
    const previous = renderStateRef.current;
    const incremental = !!previous && !!lastCandle && candleData.length > 0
      && previous.length === chartCandles.length
      && previous.firstTime === chartCandles[0].time
      && previous.lastTime === lastCandle.time
      && previous.lastClosed === lastCandle.closed
      && previous.activeTimeframe === activeTimeframe
      && previous.emas === overlays.emas
      && previous.supertrend === overlays.supertrend
      && previous.signals === signals;

    if (incremental) {
      // Only the in-progress bar changed: update series in place instead of
      // replacing six full datasets on every tick.
      series.candle.update(candleData[candleData.length - 1]);
      if (overlays.emas) {
        const points: Array<[ISeriesApi<'Line'>, number]> = [
          [series.ema9, 9], [series.ema21, 21], [series.ema50, 50], [series.ema200, 200],
        ];
        for (const [api, period] of points) {
          const point = ema(chartCandles, period).slice(-1)[0];
          if (point) api.update(point);
        }
      }
      if (overlays.supertrend) {
        const point = supertrend(chartCandles).slice(-1)[0];
        if (point) series.supertrend.update(point);
      }
      return;
    }

    series.candle.setData(candleData);
    series.ema9.setData(overlays.emas ? ema(chartCandles, 9) : []);
    series.ema21.setData(overlays.emas ? ema(chartCandles, 21) : []);
    series.ema50.setData(overlays.emas ? ema(chartCandles, 50) : []);
    series.ema200.setData(overlays.emas ? ema(chartCandles, 200) : []);
    series.supertrend.setData(overlays.supertrend ? supertrend(chartCandles) : []);

    const step = TIMEFRAME_SECONDS[activeTimeframe];
    const lastClosedTime = chartCandles.length
      ? chartCandles[chartCandles.length - 1].closed
        ? chartCandles[chartCandles.length - 1].time
        : chartCandles[chartCandles.length - 2]?.time ?? 0
      : 0;
    const lastClosedBoundary = lastClosedTime + step;
    const candleTimes = new Set(chartCandles.map((candle) => candle.time));
    const markers: SeriesMarker<UTCTimestamp>[] = chartCandles.length ? signals
      .filter((signal) => signal.time < lastClosedBoundary)
      .flatMap((signal): SeriesMarker<UTCTimestamp>[] => {
        const snapped = Math.floor(signal.time / step) * step;
        if (snapped > lastClosedTime || !candleTimes.has(snapped)) return [];
        return [signal.direction === 'SELL'
          ? {
              id: signal.id,
              time: snapped as UTCTimestamp,
              position: 'aboveBar',
              color: '#F23645',
              shape: 'arrowDown',
              text: 'SELL',
              size: 1.5,
            }
          : {
              id: signal.id,
              time: snapped as UTCTimestamp,
              position: 'belowBar',
              color: '#089981',
              shape: 'arrowUp',
              text: 'BUY',
              size: 1.5,
            }];
      })
      .sort((a, b) => (a.time as number) - (b.time as number)) : [];
    series.candle.setMarkers(markers);

    if (!candleData.length) {
      fittedTimeframeRef.current = null;
    } else if (fittedTimeframeRef.current !== activeTimeframe) {
      chart.timeScale().fitContent();
      fittedTimeframeRef.current = activeTimeframe;
    }
    renderStateRef.current = lastCandle ? {
      length: chartCandles.length,
      firstTime: chartCandles[0].time,
      lastTime: lastCandle.time,
      lastClosed: lastCandle.closed,
      activeTimeframe,
      emas: overlays.emas,
      supertrend: overlays.supertrend,
      signals,
    } : null;
    drawShapes();
  }, [candleData, chartCandles, signals, overlays.emas, overlays.supertrend, activeTimeframe, drawShapes]);

  // Fibonacci retracement levels are price lines anchored on the recent swing.
  const fibKey = `${chartCandles[0]?.time ?? 0}-${chartCandles[chartCandles.length - 1]?.time ?? 0}`;
  useEffect(() => {
    const series = seriesRef.current?.candle;
    removePriceLines(series, fibLinesRef.current);
    fibLinesRef.current = [];
    if (!series || !overlays.fibonacci || !chartCandles.length) return;
    const snapshot = useStore.getState().candlesByTimeframe[activeTimeframe] ?? [];
    fibLinesRef.current = fibLevels(snapshot).map(({ level, price }) => series.createPriceLine({
      price,
      color: 'rgba(180, 124, 240, 0.55)',
      lineWidth: 1,
      lineStyle: LineStyle.Dotted,
      axisLabelVisible: true,
      title: `Fib ${Math.round(level * 1000) / 10}%`,
    }));
    return () => {
      removePriceLines(series, fibLinesRef.current);
      fibLinesRef.current = [];
    };
  }, [fibKey, overlays.fibonacci, activeTimeframe, chartCandles.length]);

  // Selected signal SL / TP levels.
  useEffect(() => {
    const series = seriesRef.current?.candle;
    removePriceLines(series, priceLinesRef.current);
    priceLinesRef.current = [];
    if (!series || !selectedSignal) return;
    const levels: Array<{ price: number; title: string; color: string }> = [
      { price: selectedSignal.sl, title: 'SL', color: '#ea3943' },
      { price: selectedSignal.tp1, title: 'TP1', color: '#16c784' },
      { price: selectedSignal.tp2, title: 'TP2', color: '#16c784' },
      { price: selectedSignal.tp3, title: 'TP3', color: '#16c784' },
    ];
    priceLinesRef.current = levels.map((level) => series.createPriceLine({
      price: level.price,
      color: level.color,
      lineWidth: 1,
      lineStyle: LineStyle.Dashed,
      axisLabelVisible: true,
      title: level.title,
    }));
    return () => {
      removePriceLines(series, priceLinesRef.current);
      priceLinesRef.current = [];
    };
  }, [selectedSignal?.id, selectedSignal?.sl, selectedSignal?.tp1, selectedSignal?.tp2, selectedSignal?.tp3, selectedSignal?.timeframe]);

  const lastPrice = marketStatus?.price && marketStatus.price > 0
    ? marketStatus.price
    : chartCandles[chartCandles.length - 1]?.close ?? 0;
  const reference = dailyCandles.length
    ? dailyCandles[dailyCandles.length - 1].open
    : chartCandles.length ? chartCandles[0].close : 0;
  const change = lastPrice > 0 && reference > 0 ? lastPrice - reference : 0;
  const changePct = reference > 0 ? (change / reference) * 100 : 0;
  const updatedAt = marketStatus?.updatedAt
    ? new Date(marketStatus.updatedAt * 1000).toLocaleTimeString()
    : null;
  const noDataReason = wsStatus === 'closed'
    ? 'No data: backend offline'
    : marketStatus?.reason ?? 'No data: waiting for a live tick';

  return (
    <section className="panel overflow-hidden">
      <header className="flex flex-wrap items-center justify-between gap-3 border-b border-line px-3 py-2.5 sm:px-4">
        <div className="flex items-center gap-3">
          <span className="text-sm font-semibold tracking-wide text-fg">XAUUSD</span>
          <span className="font-mono text-sm text-muted">{lastPrice > 0 ? formatPrice(lastPrice) : '—'}</span>
          <span className={`font-mono text-xs ${change >= 0 ? 'text-bull' : 'text-bear'}`}>
            {change > 0 ? '+' : ''}{change.toFixed(2)} ({changePct > 0 ? '+' : ''}{changePct.toFixed(2)}%)
          </span>
          <span className="font-mono text-[9px] text-muted">{updatedAt ? `updated ${updatedAt}` : 'no tick'}</span>
          <RecommendationBadge timeframe={activeTimeframe} />
        </div>
        <div className="flex items-center gap-1 rounded-lg border border-line bg-elevated/70 p-0.5">
          {TIMEFRAMES.map((tf) => (
            <button
              key={tf}
              type="button"
              onClick={() => setActiveTimeframe(tf)}
              className={`rounded-md px-2 py-1 font-mono text-[11px] font-semibold transition-colors ${
                tf === activeTimeframe ? 'bg-gold/20 text-gold' : 'text-muted hover:bg-white/5 hover:text-fg'
              }`}
              aria-pressed={tf === activeTimeframe}
            >
              {tf}
            </button>
          ))}
        </div>
      </header>

      <div className="relative h-[360px] w-full sm:h-[440px] xl:h-[520px]">
        <div ref={containerRef} className="absolute inset-0" />
        <DrawingToolbar symbol="XAUUSD" />
        <DrawingLayer chart={chartRef} series={seriesRef} container={containerRef} candles={chartCandles} />
        <svg className="pointer-events-none absolute inset-0 z-10 h-full w-full" aria-hidden="true">
          {shapes.map((shape, index) => (
            <rect
              key={`${shape.x.toFixed(1)}-${shape.y.toFixed(1)}-${index}`}
              x={shape.x}
              y={shape.y}
              width={shape.width}
              height={shape.height}
              fill={shape.fill}
              stroke={shape.stroke}
              strokeWidth={1}
              strokeDasharray={shape.dashed ? '5 4' : undefined}
              rx={1}
            />
          ))}
        </svg>
        {!chartCandles.length && (
          <div className="pointer-events-none absolute inset-0 z-20 flex items-center justify-center text-sm text-muted">
            <span className="rounded-lg border border-line bg-panel/90 px-3 py-2 text-center font-mono text-xs">
              {noDataReason}
            </span>
          </div>
        )}
      </div>

      <footer className="flex flex-wrap items-center gap-1.5 border-t border-line px-3 py-2 sm:px-4">
        <span className="mr-1 text-[10px] font-semibold uppercase tracking-widest text-muted">Overlays</span>
        {OVERLAY_OPTIONS.map(({ key, label, icon: Icon }) => (
          <button
            key={key}
            type="button"
            onClick={() => toggleOverlay(key)}
            aria-pressed={overlays[key]}
            className={`inline-flex items-center gap-1 rounded-md border px-2 py-1 text-[11px] font-medium transition-colors ${
              overlays[key] ? 'border-gold/35 bg-gold/10 text-gold' : 'border-line bg-elevated/60 text-muted hover:text-fg'
            }`}
          >
            <Icon size={12} /> {label}
          </button>
        ))}
        <span className="ml-auto hidden font-mono text-[10px] text-muted sm:block">
          {chartCandles.length} bars · click a marker to inspect
        </span>
      </footer>
    </section>
  );
});
