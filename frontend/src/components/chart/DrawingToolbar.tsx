import { useRef } from 'react';
import {
  AlertCircle,
  CheckCircle2,
  Copy,
  Download,
  Eye,
  EyeOff,
  Loader2,
  Lock,
  Minus,
  MousePointer2,
  Ruler,
  Square,
  Trash2,
  TrendingUp,
  Type,
  Unlock,
  Upload,
  XCircle,
} from 'lucide-react';

import { exportDrawings, importDrawings } from '@/lib/api';
import { useDrawingsStore } from '@/store/useDrawingsStore';
import type { DrawingTool } from '@/types/drawing';

interface ToolButton {
  tool: DrawingTool;
  label: string;
  icon: typeof MousePointer2;
}

const TOOLS: ToolButton[] = [
  { tool: 'cursor', label: 'Cursor / select', icon: MousePointer2 },
  { tool: 'trendLine', label: 'Trend line', icon: TrendingUp },
  { tool: 'horizontalLine', label: 'Horizontal line', icon: Minus },
  { tool: 'rectangle', label: 'Rectangle', icon: Square },
  { tool: 'fibRetracement', label: 'Fibonacci retracement', icon: Ruler },
  { tool: 'text', label: 'Text', icon: Type },
];

function SaveIndicator() {
  const saveState = useDrawingsStore((s) => s.saveState);
  const saveError = useDrawingsStore((s) => s.saveError);
  if (saveState === 'loading') {
    return <span title="Loading drawings"><Loader2 size={13} className="animate-spin text-muted" /></span>;
  }
  if (saveState === 'saving') {
    return <span title="Saving…"><Loader2 size={13} className="animate-spin text-gold" /></span>;
  }
  if (saveState === 'saved') {
    return <span title="All changes saved"><CheckCircle2 size={13} className="text-bull" /></span>;
  }
  if (saveState === 'error') {
    return <span title={saveError ?? 'Save failed'}><AlertCircle size={13} className="text-bear" /></span>;
  }
  return null;
}

export function DrawingToolbar({ symbol }: { symbol: string }) {
  const tool = useDrawingsStore((s) => s.tool);
  const setTool = useDrawingsStore((s) => s.setTool);
  const editLocked = useDrawingsStore((s) => s.editLocked);
  const toggleEditLock = useDrawingsStore((s) => s.toggleEditLock);
  const hiddenAll = useDrawingsStore((s) => s.hiddenAll);
  const toggleHiddenAll = useDrawingsStore((s) => s.toggleHiddenAll);
  const selectedId = useDrawingsStore((s) => s.selectedId);
  const duplicate = useDrawingsStore((s) => s.duplicate);
  const remove = useDrawingsStore((s) => s.remove);
  const clearAll = useDrawingsStore((s) => s.clearAll);
  const load = useDrawingsStore((s) => s.load);
  const fileRef = useRef<HTMLInputElement | null>(null);

  const onExport = async () => {
    try {
      const data = await exportDrawings(symbol);
      const blob = new Blob([JSON.stringify(data, null, 2)], { type: 'application/json' });
      const url = URL.createObjectURL(blob);
      const a = document.createElement('a');
      a.href = url;
      a.download = `drawings-${symbol}.json`;
      a.click();
      URL.revokeObjectURL(url);
    } catch {
      /* surfaced by the save indicator on the next request */
    }
  };

  const onImportFile = async (file: File) => {
    try {
      const text = await file.text();
      const parsed = JSON.parse(text) as { drawings?: unknown[] };
      if (!Array.isArray(parsed.drawings)) return;
      await importDrawings(symbol, parsed.drawings as never[]);
      await load(symbol);
    } catch {
      /* ignore malformed imports */
    }
  };

  const btn = (active: boolean) =>
    `flex h-8 w-8 items-center justify-center rounded-md transition-colors ${
      active ? 'bg-gold/20 text-gold' : 'text-muted hover:bg-white/5 hover:text-fg'
    }`;

  return (
    <aside
      aria-label="Drawing toolbar"
      className="flex shrink-0 flex-row items-center gap-0.5 overflow-x-auto border-b border-line bg-panel/95 p-1 sm:flex-col sm:overflow-x-visible sm:border-b-0 sm:border-r"
    >
      {TOOLS.map(({ tool: t, label, icon: Icon }) => (
        <button
          key={t}
          type="button"
          title={label}
          aria-label={label}
          aria-pressed={tool === t}
          onClick={() => setTool(t)}
          className={btn(tool === t)}
        >
          <Icon size={15} />
        </button>
      ))}

      <div className="my-0.5 h-px w-6 bg-line" />

      <button type="button" title={editLocked ? 'Unlock editing' : 'Lock all drawings'} aria-pressed={editLocked} onClick={toggleEditLock} className={btn(editLocked)}>
        {editLocked ? <Lock size={15} /> : <Unlock size={15} />}
      </button>
      <button type="button" title={hiddenAll ? 'Show all drawings' : 'Hide all drawings'} aria-pressed={hiddenAll} onClick={toggleHiddenAll} className={btn(hiddenAll)}>
        {hiddenAll ? <EyeOff size={15} /> : <Eye size={15} />}
      </button>
      <button type="button" title="Duplicate selected" disabled={!selectedId} onClick={() => selectedId && duplicate(selectedId)} className={`${btn(false)} disabled:cursor-not-allowed disabled:opacity-30`}>
        <Copy size={15} />
      </button>
      <button type="button" title="Delete selected" disabled={!selectedId} onClick={() => selectedId && remove(selectedId)} className={`${btn(false)} disabled:cursor-not-allowed disabled:opacity-30 hover:text-bear`}>
        <Trash2 size={15} />
      </button>

      <div className="my-0.5 h-px w-6 bg-line" />

      <button type="button" title="Export drawings" onClick={onExport} className={btn(false)}>
        <Download size={15} />
      </button>
      <button type="button" title="Import drawings" onClick={() => fileRef.current?.click()} className={btn(false)}>
        <Upload size={15} />
      </button>
      <button
        type="button"
        title="Clear all drawings"
        onClick={() => {
          if (window.confirm('Delete every drawing for this symbol?')) void clearAll();
        }}
        className={`${btn(false)} hover:text-bear`}
      >
        <XCircle size={15} />
      </button>

      <input
        ref={fileRef}
        type="file"
        accept="application/json"
        className="hidden"
        onChange={(e) => {
          const file = e.target.files?.[0];
          if (file) void onImportFile(file);
          e.target.value = '';
        }}
      />

      <div className="mt-1 flex h-5 w-8 items-center justify-center">
        <SaveIndicator />
      </div>
    </aside>
  );
}
