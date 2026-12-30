import { memo, useCallback, useEffect, useMemo, useRef, useState } from 'react';
import {
  ColorType,
  CrosshairMode,
  LineStyle,
  LineType,
  TickMarkType,
  createChart,
  type CandlestickData,
  type IChartApi,
  type IPriceLine,
  type ISeriesApi,
  type MouseEventParams,
  type Time,
  type UTCTimestamp,
} from 'lightweight-charts';
import { Activity, Bot, CandlestickChart, Copy, Eye, EyeOff, Layers3, Sparkles, TrendingUp, X } from 'lucide-react';
import { STATUS_LABEL, STATUS_TONE, TIMEFRAME_SECONDS, TIMEFRAMES, type Candle, type Timeframe } from '@/types';
import { formatDateTime, formatPrice, formatTime } from '@/lib/format';
import { computeEma, type GoldChartSignal, type GoldRejectedMarker } from '@/lib/goldSignals';
import { useGoldSignals } from '@/hooks/useGoldSignals';
import { useSound } from '@/hooks/useSound';
import { selectActiveCandles, useStore, type OverlayKey } from '@/store/useStore';
import { useDrawingsStore } from '@/store/useDrawingsStore';
import { DrawingLayer } from '@/components/chart/DrawingLayer';
import { DrawingToolbar } from '@/components/chart/DrawingToolbar';
import { MarkerOverlay } from '@/components/chart/MarkerOverlay';
import { RecommendationBadge } from '@/components/chart/RecommendationBadge';

const TF_SHORT_LABELS: Record<Timeframe, string> = {
  M1: '1m',
  M5: '5m',
  M15: '15m',
  M30: '30m',
  H1: '1h',
  H4: '4h',
  D1: '1d',
};

interface ChartSeries {
  candle: ISeriesApi<'Candlestick'>;
  ema9: ISeriesApi<'Line'>;
  ema21: ISeriesApi<'Line'>;
  ema50: ISeriesApi<'Line'>;
  ema200: ISeriesApi<'Line'>;
  bullTrail: ISeriesApi<'Line'>;
  bearTrail: ISeriesApi<'Line'>;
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
  { key: 'orderBlocks', label: 'Order Blocks', icon: CandlestickChart },
  { key: 'fvgs', label: 'FVG', icon: Layers3 },
  { key: 'fibonacci', label: 'Fib', icon: TrendingUp },
  { key: 'supertrend', label: 'Trail', icon: Activity },
];

const EMA_COLORS: Record<'9' | '21' | '50' | '200', string> = {
  '9': '#f5a524',
  '21': '#f5c542',
  '50': '#b47cf0',
  '200': '#e0e6f2',
};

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
  chartSignals: GoldChartSignal[];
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
  const [panelMode, setPanelMode] = useState<'none' | 'ai' | 'trade'>('none');
  const [copiedTrade, setCopiedTrade] = useState(false);
  const [selectedRejected, setSelectedRejected] = useState<GoldRejectedMarker | null>(null);

  const candles = useStore(selectActiveCandles);
  const marketStatus = useStore((state) => state.marketStatus);
  const wsStatus = useStore((state) => state.wsStatus);
  const dailyCandles = useStore((state) => state.candlesByTimeframe.D1 ?? []);
  const chartCandles = candles;
  const signals = useStore((state) => state.signals);
  const noTrades = useStore((state) => state.noTrades);
  const overlays = useStore((state) => state.overlays);
  const activeTimeframe = useStore((state) => state.activeTimeframe);
  const setActiveTimeframe = useStore((state) => state.setActiveTimeframe);
  const toggleOverlay = useStore((state) => state.toggleOverlay);
  const pushToast = useStore((state) => state.pushToast);
  const selectedSignalId = useStore((state) => state.selectedSignalId);
  const { playSignalBeep } = useSound();

  const goldSignals = useGoldSignals(chartCandles, activeTimeframe, signals, noTrades, selectedSignalId);
  const activeSignal = goldSignals.latestSignal;
  const latestTrend = goldSignals.trendSignals[goldSignals.trendSignals.length - 1] ?? null;
  const latestTrail = goldSignals.trailBands.latest;
  const trendBaselineRef = useRef<Partial<Record<Timeframe, number>>>({});

  // Sound + toast alert ONLY when a live closed candle creates a brand-new BUY/SELL trend flip
  useEffect(() => {
    if (chartCandles.length < 12) return;
    const prevKnown = trendBaselineRef.current[activeTimeframe];
    const newestTime = latestTrend?.time ?? 0;
    if (prevKnown === undefined) {
      trendBaselineRef.current[activeTimeframe] = newestTime;
      return;
    }
    if (latestTrend && latestTrend.time > prevKnown) {
      trendBaselineRef.current[activeTimeframe] = latestTrend.time;
      playSignalBeep(latestTrend.direction);
      pushToast({
        title: `Trend ${latestTrend.direction} · ${latestTrend.timeframe}`,
        body: `Closed ${formatDateTime(latestTrend.time)} | Entry ${formatPrice(latestTrend.close)} | SL ${formatPrice(latestTrend.trailPrice)}`,
        tone: latestTrend.direction === 'BUY' ? 'bull' : 'bear',
      });
    }
  }, [activeTimeframe, chartCandles.length, latestTrend, playSignalBeep, pushToast]);

  useEffect(() => {
    setSelectedRejected(null);
  }, [activeTimeframe]);

  useEffect(() => {
    if (!selectedRejected) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') setSelectedRejected(null);
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [selectedRejected]);

  // Load persisted drawings for the symbol once on mount.
  const loadDrawings = useDrawingsStore((s) => s.load);
  useEffect(() => {
    void loadDrawings('XAUUSD');
  }, [loadDrawings]);

  const dataRef = useRef({
    candles: chartCandles,
    signals: goldSignals.signals,
    overlays,
    activeTimeframe,
    onSelectSignal,
  });
  dataRef.current = {
    candles: chartCandles,
    signals: goldSignals.signals,
    overlays,
    activeTimeframe,
    onSelectSignal,
  };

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
      timeScale: {
        borderColor: 'rgba(148, 163, 184, 0.14)',
        timeVisible: true,
        secondsVisible: false,
        rightOffset: 6,
        tickMarkFormatter: (time: Time, tickMarkType: TickMarkType) => {
          if (typeof time !== 'number') return '';
          const d = new Date(time * 1000);
          if (tickMarkType === TickMarkType.Year) {
            return new Intl.DateTimeFormat('en-GB', { year: 'numeric', timeZone: 'UTC' }).format(d);
          }
          if (tickMarkType === TickMarkType.Month) {
            return new Intl.DateTimeFormat('en-GB', { month: 'short', timeZone: 'UTC' }).format(d);
          }
          if (tickMarkType === TickMarkType.DayOfMonth) {
            return new Intl.DateTimeFormat('en-GB', { day: '2-digit', month: 'short', timeZone: 'UTC' }).format(d);
          }
          return new Intl.DateTimeFormat('en-GB', { hour: '2-digit', minute: '2-digit', hour12: false, timeZone: 'UTC' }).format(d);
        },
      },
      localization: {
        priceFormatter: (price: number) => price.toFixed(2),
        timeFormatter: (time: Time) => (typeof time === 'number' ? formatDateTime(time) : ''),
      },
    });

    const candle = chart.addCandlestickSeries({
      upColor: '#16c784', downColor: '#ea3943', borderVisible: false,
      wickUpColor: '#16c784', wickDownColor: '#ea3943', priceLineVisible: false,
    });
    const line = (color: string, width: 1 | 2 = 1, stepped = false) => chart.addLineSeries({
      color,
      lineWidth: width,
      lineType: stepped ? LineType.WithSteps : LineType.Simple,
      priceLineVisible: false,
      lastValueVisible: false,
      crosshairMarkerVisible: false,
    });
    seriesRef.current = {
      candle,
      ema9: line(EMA_COLORS['9'], 1),
      ema21: line(EMA_COLORS['21'], 2),
      ema50: line(EMA_COLORS['50'], 1),
      ema200: line(EMA_COLORS['200'], 1),
      bullTrail: line('#089981', 2, true),
      bearTrail: line('#F23645', 2, true),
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
      && previous.chartSignals === goldSignals.signals;

    if (incremental) {
      // Only the in-progress bar changed: update series in place instead of
      // replacing six full datasets on every tick.
      series.candle.update(candleData[candleData.length - 1]);
      if (overlays.emas) {
        const points: Array<[ISeriesApi<'Line'>, number]> = [
          [series.ema9, 9], [series.ema21, 21], [series.ema50, 50], [series.ema200, 200],
        ];
        for (const [api, period] of points) {
          const point = computeEma(chartCandles, period).slice(-1)[0];
          if (point) api.update(point);
        }
      }
      if (overlays.supertrend) {
        const lastBull = goldSignals.trailBands.bull[goldSignals.trailBands.bull.length - 1];
        const lastBear = goldSignals.trailBands.bear[goldSignals.trailBands.bear.length - 1];
        if (lastBull) series.bullTrail.update(lastBull);
        if (lastBear) series.bearTrail.update(lastBear);
      }
      return;
    }

    series.candle.setData(candleData);
    series.ema9.setData(overlays.emas ? computeEma(chartCandles, 9) : []);
    series.ema21.setData(overlays.emas ? goldSignals.trendMa : []);
    series.ema50.setData(overlays.emas ? computeEma(chartCandles, 50) : []);
    series.ema200.setData(overlays.emas ? computeEma(chartCandles, 200) : []);
    series.bullTrail.setData(overlays.supertrend ? goldSignals.trailBands.bull : []);
    series.bearTrail.setData(overlays.supertrend ? goldSignals.trailBands.bear : []);

    // Clear native canvas markers; MarkerOverlay renders big BUY/SELL arrows and
    // rejected setup dots at z-30 strictly above zones, lines, and drawings.
    series.candle.setMarkers([]);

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
      chartSignals: goldSignals.signals,
    } : null;
    drawShapes();
  }, [candleData, chartCandles, goldSignals, overlays.emas, overlays.supertrend, activeTimeframe, drawShapes]);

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

  // Active signal TP2 / TP1 / Entry / SL + Trail stop dotted lines & Y-axis tags.
  useEffect(() => {
    const series = seriesRef.current?.candle;
    removePriceLines(series, priceLinesRef.current);
    priceLinesRef.current = [];
    if (!series) return;
    const levels: Array<{ price: number; title: string; color: string }> = [];
    const trailCoincidesWithSl = !!(
      activeSignal &&
      latestTrail &&
      Math.abs(activeSignal.sl - latestTrail.price) <= 0.15
    );
    if (activeSignal) {
      levels.push(
        { price: activeSignal.tp2, title: 'TP2', color: '#089981' },
        { price: activeSignal.tp1, title: 'TP1', color: '#089981' },
        { price: activeSignal.entry, title: 'Entry', color: '#0EA5E9' },
        {
          price: activeSignal.sl,
          title: trailCoincidesWithSl ? 'Trail stop ▼' : 'SL',
          color: '#F23645',
        },
      );
    }
    if (latestTrail && latestTrail.price > 0 && !trailCoincidesWithSl) {
      levels.push({
        price: latestTrail.price,
        title: latestTrail.trend === 1 ? 'Trail stop ▲' : 'Trail stop ▼',
        color: latestTrail.trend === 1 ? '#089981' : '#F23645',
      });
    }
    priceLinesRef.current = levels.map((level) => series.createPriceLine({
      price: level.price,
      color: level.color,
      lineWidth: 1,
      lineStyle: LineStyle.Dotted,
      axisLabelVisible: true,
      title: level.title,
    }));
    return () => {
      removePriceLines(series, priceLinesRef.current);
      priceLinesRef.current = [];
    };
  }, [
    activeSignal?.id,
    activeSignal?.entry,
    activeSignal?.sl,
    activeSignal?.tp1,
    activeSignal?.tp2,
    latestTrail?.price,
    latestTrail?.trend,
  ]);

  const lastPrice = marketStatus?.price && marketStatus.price > 0
    ? marketStatus.price
    : chartCandles[chartCandles.length - 1]?.close ?? 0;
  const reference = dailyCandles.length
    ? dailyCandles[dailyCandles.length - 1].open
    : chartCandles.length ? chartCandles[0].close : 0;
  const change = lastPrice > 0 && reference > 0 ? lastPrice - reference : 0;
  const changePct = reference > 0 ? (change / reference) * 100 : 0;
  const updatedAt = marketStatus?.updatedAt
    ? formatTime(marketStatus.updatedAt, true)
    : null;
  const noDataReason = wsStatus === 'closed'
    ? 'No data: backend offline'
    : marketStatus?.reason ?? 'No data: waiting for a live tick';
  const latestNoTrade = noTrades.find((n) => n.timeframe === activeTimeframe) ?? noTrades[0] ?? null;
  const setOverlays = useStore((state) => state.setOverlays);
  const zonesVisible = overlays.srZones || overlays.orderBlocks || overlays.fvgs;
  const indicatorsVisible = overlays.emas || overlays.supertrend || overlays.fibonacci;

  const handleCopyTrade = () => {
    if (!activeSignal) return;
    const text = `XAUUSD ${activeSignal.direction} (${activeSignal.timeframe}) | Entry: ${formatPrice(activeSignal.entry)} | SL: ${formatPrice(activeSignal.sl)} | TP1: ${formatPrice(activeSignal.tp1)} | TP2: ${formatPrice(activeSignal.tp2)} | TP3: ${formatPrice(activeSignal.tp3)} | TP1 R:R ${activeSignal.tp1RR} | TP2 R:R ${activeSignal.tp2RR}`;
    navigator.clipboard?.writeText(text).then(() => {
      setCopiedTrade(true);
      window.setTimeout(() => setCopiedTrade(false), 2000);
    }).catch(() => {});
  };

  return (
    <section className="panel overflow-hidden">
      <header className="flex flex-wrap items-center justify-between gap-2 border-b border-line px-3 py-2.5 sm:px-4">
        <div className="flex flex-wrap items-center gap-2.5">
          <span className="inline-flex items-center rounded-md border border-gold/30 bg-gold/10 px-2 py-0.5 text-[11px] font-bold tracking-wide text-gold">
            XAUUSD • GOLD • {TF_SHORT_LABELS[activeTimeframe]}
          </span>
          <span className="font-mono text-sm font-semibold text-fg">{lastPrice > 0 ? formatPrice(lastPrice) : '—'}</span>
          <span className={`font-mono text-xs ${change >= 0 ? 'text-bull' : 'text-bear'}`}>
            {change > 0 ? '+' : ''}{change.toFixed(2)} ({changePct > 0 ? '+' : ''}{changePct.toFixed(2)}%)
          </span>
          <span className="hidden font-mono text-[10px] text-muted xl:inline">{updatedAt ? `updated ${updatedAt}` : 'no tick'}</span>
          <RecommendationBadge timeframe={activeTimeframe} />
        </div>

        <div className="flex flex-wrap items-center gap-2">
          <span className="hidden rounded-full border border-line bg-elevated/80 px-2.5 py-1 text-[10px] font-medium text-muted md:inline-flex">
            Manual scan • Your Target Range • Desk sizes from structure
          </span>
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
                {TF_SHORT_LABELS[tf]}
              </button>
            ))}
          </div>
          <button
            type="button"
            onClick={() => setPanelMode((m) => (m === 'ai' ? 'none' : 'ai'))}
            className={`inline-flex items-center gap-1 rounded-md border px-2.5 py-1 text-[11px] font-semibold transition-colors ${
              panelMode === 'ai' ? 'border-gold bg-gold/20 text-gold' : 'border-line bg-elevated text-fg hover:border-gold/50'
            }`}
          >
            <Sparkles size={12} /> Ask AI
          </button>
          <button
            type="button"
            onClick={() => setPanelMode((m) => (m === 'trade' ? 'none' : 'trade'))}
            className={`inline-flex items-center gap-1 rounded-md border px-2.5 py-1 text-[11px] font-semibold transition-colors ${
              panelMode === 'trade' ? 'border-bull bg-bull/20 text-bull' : 'border-bull/40 bg-bull/10 text-bull hover:bg-bull/20'
            }`}
          >
            Trade
          </button>
        </div>
      </header>

      <div className="flex flex-col lg:flex-row">
        <div className="flex min-w-0 flex-1">
          <DrawingToolbar symbol="XAUUSD" />
          <div className="relative h-[380px] min-w-0 flex-1 sm:h-[460px] xl:h-[540px]">
            <div ref={containerRef} className="absolute inset-0" />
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
            <MarkerOverlay
              chart={chartRef}
              series={seriesRef}
              container={containerRef}
              candles={chartCandles}
              signals={goldSignals.signals}
              trendSignals={goldSignals.trendSignals}
              rejectedMarkers={goldSignals.rejectedMarkers}
              showTrendSignals={overlays.trendSignals}
              showRejected={overlays.rejectedSetups}
              onSelectSignal={onSelectSignal}
              onSelectRejected={setSelectedRejected}
            />

            {/* Ask AI / Trade Overlay Drawer */}
            {panelMode !== 'none' && (
              <div className="absolute left-3 top-3 z-30 w-72 rounded-lg border border-line bg-panel/95 p-3 shadow-xl backdrop-blur-md">
                <div className="flex items-center justify-between border-b border-line pb-1.5">
                  <span className="inline-flex items-center gap-1.5 text-xs font-bold text-fg">
                    <Bot size={13} className="text-gold" />
                    {panelMode === 'ai' ? 'AI Market Rationale' : 'MT5 Trade Ticket (Read-Only)'}
                  </span>
                  <button
                    type="button"
                    onClick={() => setPanelMode('none')}
                    className="text-muted hover:text-fg"
                    aria-label="Close panel"
                  >
                    <X size={13} />
                  </button>
                </div>
                {panelMode === 'ai' ? (
                  <div className="mt-2 space-y-1.5 text-[11px] text-muted">
                    {activeSignal ? (
                      <>
                        <div className="font-semibold text-fg">
                          Latest {activeSignal.direction} ({activeSignal.timeframe}) · {activeSignal.signalLevel || 'AI'} · {activeSignal.confluence.toFixed(0)}% conf
                        </div>
                        <ul className="list-disc space-y-0.5 pl-4 text-fg/90">
                          {(activeSignal.reasons ?? []).slice(0, 4).map((r, idx) => (
                            <li key={idx}>{r}</li>
                          ))}
                        </ul>
                      </>
                    ) : latestNoTrade ? (
                      <>
                        <div className="font-semibold text-warn">
                          Current stance: WAIT ({latestNoTrade.confluence.toFixed(1)}% conf, {latestNoTrade.mlConfidence.toFixed(0)}% ML)
                        </div>
                        <ul className="list-disc space-y-0.5 pl-4 text-fg/90">
                          {latestNoTrade.reasons.slice(0, 4).map((r, idx) => (
                            <li key={idx}>{r}</li>
                          ))}
                        </ul>
                      </>
                    ) : (
                      <p>Waiting for next closed-candle evaluation.</p>
                    )}
                  </div>
                ) : (
                  <div className="mt-2 space-y-2 text-[11px]">
                    {activeSignal ? (
                      <>
                        <div className="rounded border border-line bg-elevated p-2 font-mono text-[11px] text-fg">
                          <div>Action: {activeSignal.direction} XAUUSD ({activeSignal.timeframe})</div>
                          <div>Entry: {formatPrice(activeSignal.entry)}</div>
                          <div>SL: {formatPrice(activeSignal.sl)}</div>
                          <div>TP1: {formatPrice(activeSignal.tp1)} · TP2: {formatPrice(activeSignal.tp2)}</div>
                          <div>TP1 R:R: {activeSignal.tp1RR} · TP2 R:R: {activeSignal.tp2RR}</div>
                        </div>
                        <button
                          type="button"
                          onClick={handleCopyTrade}
                          className="inline-flex w-full items-center justify-center gap-1.5 rounded border border-gold/40 bg-gold/15 px-2 py-1.5 font-semibold text-gold hover:bg-gold/25"
                        >
                          <Copy size={12} /> {copiedTrade ? 'Copied MT5 levels!' : 'Copy for MT5'}
                        </button>
                      </>
                    ) : (
                      <p className="text-muted">No active signal levels available yet.</p>
                    )}
                    <p className="text-[10px] text-muted">
                      Educational analysis only. No automatic order execution.
                    </p>
                  </div>
                )}
              </div>
            )}

            {!chartCandles.length && (
              <div className="pointer-events-none absolute inset-0 z-20 flex items-center justify-center text-sm text-muted">
                <span className="rounded-lg border border-line bg-panel/90 px-3 py-2 text-center font-mono text-xs">
                  {noDataReason}
                </span>
              </div>
            )}
          </div>
        </div>

        {/* Docked Live Signal Info Card (outside canvas so candles & Y-axis labels are never obscured) */}
        <aside
          aria-label="Live Signal Info Card"
          className="w-full shrink-0 border-t border-line bg-[#0b1019]/95 p-3 lg:w-64 lg:border-l lg:border-t-0"
        >
          {activeSignal ? (
            <>
              <div className="flex items-center justify-between gap-2 border-b border-line pb-1.5">
                <span className={`text-xs font-extrabold tracking-wide ${activeSignal.direction === 'BUY' ? 'text-[#089981]' : 'text-[#F23645]'}`}>
                  SIGNAL: {activeSignal.direction}
                </span>
                <span className={`rounded border px-1.5 py-0.5 font-mono text-[10px] font-semibold ${STATUS_TONE[activeSignal.status].chip}`}>
                  {STATUS_LABEL[activeSignal.status]}
                </span>
              </div>
              <dl className="mt-2.5 space-y-1.5 font-mono text-[11px]">
                <div className="flex justify-between">
                  <dt className="text-muted">Entry:</dt>
                  <dd className="font-semibold text-[#0EA5E9]">{formatPrice(activeSignal.entry)}</dd>
                </div>
                <div className="flex justify-between">
                  <dt className="text-muted">TP1:</dt>
                  <dd className="font-semibold text-[#089981]">{formatPrice(activeSignal.tp1)}</dd>
                </div>
                <div className="flex justify-between">
                  <dt className="text-muted">TP2:</dt>
                  <dd className="font-semibold text-[#089981]">{formatPrice(activeSignal.tp2)}</dd>
                </div>
                <div className="flex justify-between">
                  <dt className="text-muted">SL:</dt>
                  <dd className="font-semibold text-[#F23645]">{formatPrice(activeSignal.sl)}</dd>
                </div>
                <div className="flex justify-between border-t border-line pt-1.5">
                  <dt className="text-muted">TP1 R:R:</dt>
                  <dd className="font-bold text-gold">{activeSignal.tp1RR}</dd>
                </div>
                <div className="flex justify-between">
                  <dt className="text-muted">TP2 R:R:</dt>
                  <dd className="font-bold text-gold">{activeSignal.tp2RR}</dd>
                </div>
              </dl>
              <div className="mt-2.5 space-y-1 border-t border-line pt-2 font-mono text-[10px] text-muted">
                <div className="flex justify-between">
                  <span>{activeSignal.timeframe} · {activeSignal.signalLevel || 'AI'}</span>
                  {latestTrail && (
                    <span className={latestTrail.trend === 1 ? 'text-[#089981]' : 'text-[#F23645]'}>
                      Trail {formatPrice(latestTrail.price)}
                    </span>
                  )}
                </div>
                <div>{formatDateTime(activeSignal.time)}</div>
              </div>
            </>
          ) : (
            <>
              <div className="flex items-center justify-between gap-2 border-b border-line pb-1.5">
                <span className="text-xs font-extrabold tracking-wide text-slate-300">
                  SIGNAL: WAIT (XAU/USD)
                </span>
                <span className="rounded border border-slate-600/70 bg-slate-700/40 px-1.5 py-0.5 font-mono text-[10px] text-slate-300">
                  Hold
                </span>
              </div>
              <p className="mt-2 text-[11px] leading-relaxed text-muted">
                Waiting for closed-candle backend setup on {TF_SHORT_LABELS[activeTimeframe]}. Rejected setups never issue active trades.
              </p>
              {latestNoTrade && (
                <div className="mt-2 rounded border border-line bg-elevated/60 p-2 font-mono text-[10px] text-muted">
                  <div className="text-fg">Score: {latestNoTrade.confluence.toFixed(0)}% · ML: {latestNoTrade.mlConfidence.toFixed(0)}%</div>
                  {latestNoTrade.reasons[0] && (
                    <div className="mt-1 line-clamp-3 text-warn">{latestNoTrade.reasons[0]}</div>
                  )}
                </div>
              )}
              {latestTrail && (
                <div className="mt-2.5 flex justify-between border-t border-line pt-2 font-mono text-[11px]">
                  <span className="text-muted">Trail stop:</span>
                  <span className={latestTrail.trend === 1 ? 'text-[#089981]' : 'text-[#F23645]'}>
                    {formatPrice(latestTrail.price)}
                  </span>
                </div>
              )}
            </>
          )}

          {/* Separate Latest Trend Label (Trail Stop Flip) section */}
          <div className="mt-3 border-t border-line pt-2.5">
            <div className="flex items-center justify-between gap-2">
              <span className="text-[10px] font-bold uppercase tracking-wider text-muted">
                Trend Label
              </span>
              {latestTrend ? (
                <span className={`rounded border px-1.5 py-0.5 font-mono text-[10px] font-extrabold ${
                  latestTrend.direction === 'BUY'
                    ? 'border-bull/45 bg-bull/15 text-[#22c55e]'
                    : 'border-bear/45 bg-bear/15 text-[#ef4444]'
                }`}>
                  Trend: {latestTrend.direction}
                </span>
              ) : (
                <span className="font-mono text-[10px] text-muted">None</span>
              )}
            </div>
            {latestTrend ? (
              <dl className="mt-2 space-y-1 font-mono text-[11px]">
                <div className="flex justify-between">
                  <dt className="text-muted">Time:</dt>
                  <dd className="text-fg">{formatDateTime(latestTrend.time)}</dd>
                </div>
                <div className="flex justify-between">
                  <dt className="text-muted">Entry:</dt>
                  <dd className="font-semibold text-[#0EA5E9]">{formatPrice(latestTrend.close)}</dd>
                </div>
                <div className="flex justify-between">
                  <dt className="text-muted">Stop loss:</dt>
                  <dd className="font-semibold text-[#F23645]">{formatPrice(latestTrend.trailPrice)}</dd>
                </div>
              </dl>
            ) : (
              <p className="mt-1.5 text-[10px] text-muted">No closed Trail flip in view.</p>
            )}
          </div>
        </aside>
      </div>

      <footer className="flex flex-wrap items-center gap-1.5 border-t border-line px-3 py-2 sm:px-4">
        <button
          type="button"
          onClick={() => setOverlays({ srZones: !zonesVisible, orderBlocks: !zonesVisible, fvgs: !zonesVisible })}
          aria-pressed={zonesVisible}
          className={`inline-flex items-center gap-1 rounded-md border px-2 py-1 text-[11px] font-semibold transition-colors ${
            zonesVisible ? 'border-gold/50 bg-gold/15 text-gold' : 'border-line bg-elevated/60 text-muted hover:text-fg'
          }`}
        >
          {zonesVisible ? <Eye size={12} /> : <EyeOff size={12} />} {zonesVisible ? 'Hide Zones' : 'Show Zones'}
        </button>
        <button
          type="button"
          onClick={() => setOverlays({ emas: !indicatorsVisible, supertrend: !indicatorsVisible, fibonacci: !indicatorsVisible })}
          aria-pressed={indicatorsVisible}
          className={`inline-flex items-center gap-1 rounded-md border px-2 py-1 text-[11px] font-semibold transition-colors ${
            indicatorsVisible ? 'border-gold/50 bg-gold/15 text-gold' : 'border-line bg-elevated/60 text-muted hover:text-fg'
          }`}
        >
          {indicatorsVisible ? <Eye size={12} /> : <EyeOff size={12} />} {indicatorsVisible ? 'Hide Indicators' : 'Show Indicators'}
        </button>
        <button
          type="button"
          onClick={() => toggleOverlay('trendSignals')}
          aria-pressed={overlays.trendSignals}
          className={`inline-flex items-center gap-1 rounded-md border px-2 py-1 text-[11px] font-semibold transition-colors ${
            overlays.trendSignals ? 'border-bull/50 bg-bull/15 text-bull' : 'border-line bg-elevated/60 text-muted hover:text-fg'
          }`}
        >
          <TrendingUp size={12} /> Trend Signals ({goldSignals.trendSignals.length})
        </button>
        <button
          type="button"
          onClick={() => toggleOverlay('rejectedSetups')}
          aria-pressed={overlays.rejectedSetups}
          className={`inline-flex items-center gap-1 rounded-md border px-2 py-1 text-[11px] font-semibold transition-colors ${
            overlays.rejectedSetups ? 'border-slate-500/70 bg-slate-700/40 text-fg' : 'border-line bg-elevated/60 text-muted hover:text-fg'
          }`}
        >
          {overlays.rejectedSetups ? <Eye size={12} /> : <EyeOff size={12} />}
          {overlays.rejectedSetups ? 'Hide Rejected' : 'Show Rejected'} ({goldSignals.rejectedMarkers.length})
        </button>
        <span className="mx-1 hidden h-4 w-px bg-line sm:inline-block" aria-hidden="true" />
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
          {chartCandles.length} bars · {goldSignals.trendSignals.length} trend · {goldSignals.signals.length} strong · UTC
        </span>
      </footer>

      {selectedRejected && (
        <div
          className="fixed inset-0 z-50 flex items-center justify-center bg-black/70 p-3 backdrop-blur-sm"
          onMouseDown={(e) => { if (e.target === e.currentTarget) setSelectedRejected(null); }}
        >
          <div
            role="dialog"
            aria-modal="true"
            aria-labelledby="rejected-marker-title"
            className="w-full max-w-lg rounded-xl border border-line bg-panel p-4 shadow-2xl"
          >
            <div className="flex items-start justify-between gap-3 border-b border-line pb-2.5">
              <div>
                <div className="flex items-center gap-2">
                  <span className="rounded border border-slate-500/50 bg-slate-700/50 px-2 py-0.5 font-mono text-[10px] font-bold text-slate-200">
                    REJECTED {selectedRejected.bias}
                  </span>
                  <span className="font-mono text-xs text-muted">
                    {selectedRejected.timeframe} · {formatDateTime(selectedRejected.time)}
                  </span>
                </div>
                <h3 id="rejected-marker-title" className="mt-1.5 text-sm font-semibold text-fg">
                  Setup blocked on closed candle
                </h3>
              </div>
              <button
                type="button"
                onClick={() => setSelectedRejected(null)}
                aria-label="Close rejected setup details"
                className="rounded border border-line bg-elevated p-1.5 text-muted hover:text-fg"
              >
                <X size={14} />
              </button>
            </div>

            <div className="mt-3 grid grid-cols-2 gap-2 font-mono text-xs">
              <div className="rounded border border-line bg-elevated/60 px-2.5 py-1.5">
                <span className="text-[10px] text-muted">Confluence: </span>
                <span className="font-semibold text-fg">{selectedRejected.confluence.toFixed(1)}%</span>
              </div>
              <div className="rounded border border-line bg-elevated/60 px-2.5 py-1.5">
                <span className="text-[10px] text-muted">ML Confidence: </span>
                <span className="font-semibold text-fg">{selectedRejected.mlConfidence.toFixed(1)}%</span>
              </div>
            </div>

            <h4 className="mt-3 text-[10px] font-bold uppercase tracking-widest text-muted">Rejection Reasons</h4>
            <ul className="mt-1.5 max-h-60 space-y-1.5 overflow-y-auto pr-1 text-xs">
              {selectedRejected.reasons.length ? selectedRejected.reasons.map((reason, idx) => {
                const pipeMatch = reason.match(/^(.+?):\s*current\s+([^|]+?)\s*\|\s*required\s+(.+)$/i);
                return (
                  <li key={`${reason}-${idx}`} className="rounded border border-line bg-elevated/50 px-2.5 py-1.5 text-fg">
                    <div className="font-medium">{pipeMatch ? pipeMatch[1] : reason}</div>
                    {pipeMatch && (
                      <div className="mt-0.5 flex flex-wrap gap-3 font-mono text-[10px]">
                        <span className="text-bear">Current: {pipeMatch[2].trim()}</span>
                        <span className="text-muted">Required: {pipeMatch[3].trim()}</span>
                      </div>
                    )}
                  </li>
                );
              }) : <li className="text-muted">No rejection reason recorded.</li>}
            </ul>

            <div className="mt-3 flex justify-end">
              <button
                type="button"
                onClick={() => setSelectedRejected(null)}
                className="rounded border border-line bg-elevated px-3 py-1.5 text-xs font-semibold text-fg hover:border-gold/50"
              >
                Close
              </button>
            </div>
          </div>
        </div>
      )}
    </section>
  );
});
