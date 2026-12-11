import { useEffect, useReducer, useRef, useState, type CSSProperties, type PointerEvent as ReactPointerEvent, type RefObject } from 'react';
import type { IChartApi, ISeriesApi, UTCTimestamp } from 'lightweight-charts';

import {
  fibLevels,
  isDrag,
  normalizeRect,
  pixelToPoint,
  pointToPixel,
  type ChartProjection,
  type PixelPoint,
} from '@/lib/drawingCoords';
import { useDrawingsStore } from '@/store/useDrawingsStore';
import {
  DEFAULT_STYLE,
  FIB_RATIOS,
  isCreateTool,
  type Drawing,
  type DrawingPoint,
  type DrawingTool,
} from '@/types/drawing';
import type { Candle } from '@/types';

interface DrawingSeries {
  candle: ISeriesApi<'Candlestick'>;
}

interface DrawingLayerProps {
  chart: RefObject<IChartApi | null>;
  series: RefObject<DrawingSeries | null>;
  container: RefObject<HTMLDivElement | null>;
  candles: Candle[];
}

interface DraftState {
  tool: Exclude<DrawingTool, 'cursor'>;
  start: DrawingPoint;
  startPx: PixelPoint;
  current: DrawingPoint;
  currentPx: PixelPoint;
}

interface MoveState {
  id: string;
  originPoints: DrawingPoint[];
  originChart: DrawingPoint;
  points: DrawingPoint[];
}

function buildProjection(chart: IChartApi, candle: ISeriesApi<'Candlestick'>): ChartProjection {
  return {
    timeToX: (time) => {
      const c = chart.timeScale().timeToCoordinate(time as UTCTimestamp);
      return c === null || c === undefined ? null : Number(c);
    },
    xToTime: (x) => {
      const t = chart.timeScale().coordinateToTime(x);
      return typeof t === 'number' && Number.isFinite(t) ? t : null;
    },
    priceToY: (price) => {
      const c = candle.priceToCoordinate(price);
      return c === null || c === undefined ? null : Number(c);
    },
    yToPrice: (y) => {
      const p = candle.coordinateToPrice(y);
      return p === null || p === undefined ? null : Number(p);
    },
  };
}

function drawingColor(drawing: Drawing, selected: boolean): string {
  const base = typeof drawing.style.color === 'string' ? drawing.style.color : DEFAULT_STYLE.color;
  return selected ? '#f5d488' : base;
}

export function DrawingLayer({ chart, series, container, candles }: DrawingLayerProps) {
  const drawings = useDrawingsStore((s) => s.drawings);
  const tool = useDrawingsStore((s) => s.tool);
  const selectedId = useDrawingsStore((s) => s.selectedId);
  const editLocked = useDrawingsStore((s) => s.editLocked);
  const hiddenAll = useDrawingsStore((s) => s.hiddenAll);
  const setTool = useDrawingsStore((s) => s.setTool);
  const select = useDrawingsStore((s) => s.select);
  const add = useDrawingsStore((s) => s.add);
  const update = useDrawingsStore((s) => s.update);
  const remove = useDrawingsStore((s) => s.remove);

  const [, forceRender] = useReducer((x: number) => x + 1, 0);
  const projRef = useRef<ChartProjection | null>(null);
  const sigRef = useRef('');
  const candlesRef = useRef(candles);
  candlesRef.current = candles;
  const [draft, setDraft] = useState<DraftState | null>(null);
  const [move, setMove] = useState<MoveState | null>(null);
  const draftRef = useRef<DraftState | null>(null);
  draftRef.current = draft;
  const moveRef = useRef<MoveState | null>(null);
  moveRef.current = move;
  const toolRef = useRef(tool);
  toolRef.current = tool;
  const editLockedRef = useRef(editLocked);
  editLockedRef.current = editLocked;

  // Recompute the projection on every animation frame and re-render only when
  // it actually changes (scroll, zoom, resize, price auto-scale).
  useEffect(() => {
    let alive = true;
    let raf = 0;
    const loop = () => {
      if (!alive) return;
      const c = chart.current;
      const s = series.current;
      const el = container.current;
      if (c && s && el) {
        projRef.current = buildProjection(c, s.candle);
        const data = candlesRef.current;
        const x0 = data.length ? projRef.current.timeToX(data[0].time) : null;
        const y0 = data.length ? projRef.current.priceToY(data[data.length - 1].close) : null;
        const sig = `${x0}|${y0}|${el.clientWidth}x${el.clientHeight}`;
        if (sig !== sigRef.current) {
          sigRef.current = sig;
          forceRender();
        }
      }
      raf = requestAnimationFrame(loop);
    };
    raf = requestAnimationFrame(loop);
    return () => {
      alive = false;
      cancelAnimationFrame(raf);
    };
  }, [chart, series, container]);

  // Keyboard: Delete removes the selection, Escape cancels drafts.
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      const target = e.target as HTMLElement | null;
      if (target && (target.tagName === 'INPUT' || target.tagName === 'TEXTAREA' || target.isContentEditable)) {
        return;
      }
      if (e.key === 'Escape') {
        setDraft(null);
        setMove(null);
        setTool('cursor');
        return;
      }
      const sel = useDrawingsStore.getState().selectedId;
      if ((e.key === 'Delete' || e.key === 'Backspace') && sel && !editLockedRef.current) {
        e.preventDefault();
        remove(sel);
      }
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [remove, setTool]);

  const localPx = (e: ReactPointerEvent): PixelPoint | null => {
    const el = container.current;
    if (!el) return null;
    const rect = el.getBoundingClientRect();
    return { x: e.clientX - rect.left, y: e.clientY - rect.top };
  };

  const startCreate = (toolType: Exclude<DrawingTool, 'cursor'>, pt: DrawingPoint, px: PixelPoint) => {
    if (toolType === 'horizontalLine') {
      add({
        id: '', symbol: useDrawingsStore.getState().symbol, toolType, points: [pt],
        style: { ...DEFAULT_STYLE }, text: '', timeframeScope: 'all', locked: false,
        visible: true, zIndex: 0,
      });
      return;
    }
    if (toolType === 'text') {
      const text = window.prompt('Annotation text', '');
      if (!text || !text.trim()) {
        setTool('cursor');
        return;
      }
      add({
        id: '', symbol: useDrawingsStore.getState().symbol, toolType, points: [pt],
        style: { ...DEFAULT_STYLE, color: '#e0e6f2' }, text: text.trim(),
        timeframeScope: 'all', locked: false, visible: true, zIndex: 0,
      });
      return;
    }
    setDraft({ tool: toolType, start: pt, startPx: px, current: pt, currentPx: px });
  };

  const handleRootPointerDown = (e: ReactPointerEvent<SVGSVGElement>) => {
    const proj = projRef.current;
    if (!proj || editLocked) return;
    const px = localPx(e);
    if (!px) return;
    const pt = pixelToPoint(px.x, px.y, proj);
    if (!pt) return;
    if (isCreateTool(tool)) {
      e.preventDefault();
      e.currentTarget.setPointerCapture(e.pointerId);
      startCreate(tool, pt, px);
      return;
    }
    // Cursor mode on empty space: clear selection.
    select(null);
  };

  const handlePointerMove = (e: ReactPointerEvent<SVGSVGElement>) => {
    const proj = projRef.current;
    if (!proj) return;
    const px = localPx(e);
    if (!px) return;
    if (draftRef.current) {
      const pt = pixelToPoint(px.x, px.y, proj);
      if (pt) setDraft({ ...draftRef.current, current: pt, currentPx: px });
      return;
    }
    const mv = moveRef.current;
    if (mv) {
      const pt = pixelToPoint(px.x, px.y, proj);
      if (pt) {
        const dTime = pt.time - mv.originChart.time;
        const dPrice = pt.price - mv.originChart.price;
        const points = mv.originPoints.map((p) => ({ time: p.time + dTime, price: p.price + dPrice }));
        setMove({ ...mv, points });
      }
    }
  };

  const commitDraft = () => {
    const d = draftRef.current;
    if (!d) return;
    if (!isDrag(d.startPx, d.currentPx)) {
      // Treat a click without drag as a cancel for 2-point tools.
      setDraft(null);
      setTool('cursor');
      return;
    }
    add({
      id: '', symbol: useDrawingsStore.getState().symbol, toolType: d.tool,
      points: [d.start, d.current], style: { ...DEFAULT_STYLE }, text: '',
      timeframeScope: 'all', locked: false, visible: true, zIndex: 0,
    });
    setDraft(null);
  };

  const handlePointerUp = () => {
    if (draftRef.current) {
      commitDraft();
      return;
    }
    const mv = moveRef.current;
    if (mv) {
      update(mv.id, { points: mv.points });
      setMove(null);
    }
  };

  const beginMove = (e: ReactPointerEvent, drawing: Drawing) => {
    if (editLocked || toolRef.current !== 'cursor' || drawing.locked) return;
    const proj = projRef.current;
    const px = localPx(e);
    if (!proj || !px) return;
    const pt = pixelToPoint(px.x, px.y, proj);
    if (!pt) return;
    e.stopPropagation();
    select(drawing.id);
    e.currentTarget.setPointerCapture(e.pointerId);
    setMove({ id: drawing.id, originPoints: drawing.points, originChart: pt, points: drawing.points });
  };

  const proj = projRef.current;
  const pxOf = (p: DrawingPoint): PixelPoint | null => (proj ? pointToPixel(p, proj) : null);
  const width = container.current?.clientWidth ?? 0;

  const renderDrawing = (drawing: Drawing) => {
    if (hiddenAll || !drawing.visible || !proj) return null;
    const selected = drawing.id === selectedId;
    const points = move && move.id === drawing.id ? move.points : drawing.points;
    const color = drawingColor(drawing, selected);
    const strokeWidth = drawing.style.lineWidth ?? DEFAULT_STYLE.lineWidth;
    const dash = drawing.style.dashed ? '6 4' : undefined;
    const hit = (onDown: (e: ReactPointerEvent) => void) => ({
      onPointerDown: onDown,
      style: { pointerEvents: 'auto', cursor: editLocked ? 'default' : 'move' } as CSSProperties,
    });

    if (drawing.toolType === 'horizontalLine' && points[0]) {
      const y = proj.priceToY(points[0].price);
      if (y === null) return null;
      return (
        <g key={drawing.id} {...hit((e) => beginMove(e, drawing))}>
          <line x1={0} y1={y} x2={width} y2={y} stroke="transparent" strokeWidth={12} />
          <line x1={0} y1={y} x2={width} y2={y} stroke={color} strokeWidth={strokeWidth} strokeDasharray={dash} />
          <text x={6} y={y - 4} fill={color} fontSize={10} fontFamily="JetBrains Mono, monospace">
            {points[0].price.toFixed(2)}
          </text>
        </g>
      );
    }

    if (drawing.toolType === 'text' && points[0]) {
      const p = pxOf(points[0]);
      if (!p) return null;
      return (
        <g key={drawing.id} {...hit((e) => beginMove(e, drawing))}>
          <rect x={p.x - 3} y={p.y - 13} width={Math.max(24, drawing.text.length * 7)} height={16} fill="transparent" />
          <text x={p.x} y={p.y} fill={color} fontSize={12} fontFamily="JetBrains Mono, monospace">
            {drawing.text}
          </text>
        </g>
      );
    }

    if (drawing.toolType === 'trendLine' && points.length >= 2) {
      const a = pxOf(points[0]);
      const b = pxOf(points[1]);
      if (!a || !b) return null;
      return (
        <g key={drawing.id} {...hit((e) => beginMove(e, drawing))}>
          <line x1={a.x} y1={a.y} x2={b.x} y2={b.y} stroke="transparent" strokeWidth={12} />
          <line x1={a.x} y1={a.y} x2={b.x} y2={b.y} stroke={color} strokeWidth={strokeWidth} strokeDasharray={dash} />
          <circle cx={a.x} cy={a.y} r={3} fill={color} />
          <circle cx={b.x} cy={b.y} r={3} fill={color} />
        </g>
      );
    }

    if (drawing.toolType === 'rectangle' && points.length >= 2) {
      const a = pxOf(points[0]);
      const b = pxOf(points[1]);
      if (!a || !b) return null;
      const r = normalizeRect(a, b);
      return (
        <g key={drawing.id} {...hit((e) => beginMove(e, drawing))}>
          <rect x={r.left} y={r.top} width={r.width} height={r.height} fill={drawing.style.fill ?? 'rgba(212,166,74,0.10)'} stroke={color} strokeWidth={strokeWidth} strokeDasharray={dash} />
        </g>
      );
    }

    if (drawing.toolType === 'fibRetracement' && points.length >= 2) {
      const levels = fibLevels(points[0], points[1], FIB_RATIOS, proj);
      const a = pxOf(points[0]);
      const b = pxOf(points[1]);
      const left = Math.min(a?.x ?? 0, b?.x ?? 0);
      const right = Math.max(a?.x ?? width, b?.x ?? width);
      return (
        <g key={drawing.id} {...hit((e) => beginMove(e, drawing))}>
          {levels.map((lvl) => (
            <g key={lvl.ratio}>
              <line x1={left} y1={lvl.y} x2={right} y2={lvl.y} stroke="transparent" strokeWidth={10} />
              <line x1={left} y1={lvl.y} x2={right} y2={lvl.y} stroke={color} strokeWidth={1} strokeDasharray={lvl.ratio === 0 || lvl.ratio === 1 ? undefined : '4 3'} opacity={0.85} />
              <text x={left + 4} y={lvl.y - 3} fill={color} fontSize={9} fontFamily="JetBrains Mono, monospace">
                {(lvl.ratio * 100).toFixed(1)}% · {lvl.price.toFixed(2)}
              </text>
            </g>
          ))}
        </g>
      );
    }

    return null;
  };

  const draftRender = (() => {
    if (!draft || !proj) return null;
    const a = pointToPixel(draft.start, proj);
    const b = pointToPixel(draft.current, proj);
    if (!a || !b) return null;
    const color = '#f5d488';
    if (draft.tool === 'rectangle') {
      const r = normalizeRect(a, b);
      return <rect x={r.left} y={r.top} width={r.width} height={r.height} fill="rgba(245,212,136,0.10)" stroke={color} strokeWidth={1.5} strokeDasharray="5 4" />;
    }
    if (draft.tool === 'fibRetracement') {
      const levels = fibLevels(draft.start, draft.current, FIB_RATIOS, proj);
      const left = Math.min(a.x, b.x);
      const right = Math.max(a.x, b.x);
      return (
        <g>
          {levels.map((lvl) => (
            <line key={lvl.ratio} x1={left} y1={lvl.y} x2={right} y2={lvl.y} stroke={color} strokeWidth={1} strokeDasharray="4 3" opacity={0.85} />
          ))}
        </g>
      );
    }
    return <line x1={a.x} y1={a.y} x2={b.x} y2={b.y} stroke={color} strokeWidth={1.5} strokeDasharray="5 4" />;
  })();

  const capturing = isCreateTool(tool) && !editLocked;
  const interactive = capturing || draft !== null || move !== null;

  return (
    <svg
      className="absolute inset-0 z-20 h-full w-full"
      style={{ pointerEvents: interactive ? 'auto' : 'none', cursor: capturing ? 'crosshair' : 'default' }}
      onPointerDown={handleRootPointerDown}
      onPointerMove={handlePointerMove}
      onPointerUp={handlePointerUp}
      onPointerCancel={handlePointerUp}
      aria-hidden="true"
    >
      {drawings.map(renderDrawing)}
      {draftRender}
    </svg>
  );
}
