import { create } from 'zustand';

import {
  bulkSaveDrawings,
  deleteDrawingRequest,
  getDrawings,
} from '@/lib/api';
import type { Drawing, DrawingTool } from '@/types/drawing';

export type SaveState = 'idle' | 'loading' | 'saving' | 'saved' | 'error';

interface DrawingsState {
  symbol: string;
  drawings: Drawing[];
  selectedId: string | null;
  tool: DrawingTool;
  /** When true every drawing is read-only (no create / move / delete). */
  editLocked: boolean;
  /** When true all drawings are hidden on the chart (not persisted). */
  hiddenAll: boolean;
  saveState: SaveState;
  saveError: string | null;
  loaded: boolean;

  setSymbol: (symbol: string) => void;
  setTool: (tool: DrawingTool) => void;
  select: (id: string | null) => void;
  toggleEditLock: () => void;
  toggleHiddenAll: () => void;
  load: (symbol: string) => Promise<void>;
  add: (drawing: Drawing) => void;
  update: (id: string, patch: Partial<Drawing>) => void;
  remove: (id: string) => void;
  duplicate: (id: string) => void;
  clearAll: () => Promise<void>;
  flush: () => Promise<void>;
}

function newId(): string {
  try {
    if (typeof crypto !== 'undefined' && 'randomUUID' in crypto) return crypto.randomUUID();
  } catch {
    /* fall through */
  }
  return `d-${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 10)}`;
}

// Autosave bookkeeping lives outside React state so re-renders are not coupled
// to debounce timers. Only ids in `dirty` are sent, and writes are batched.
const dirty = new Set<string>();
let saveTimer: ReturnType<typeof setTimeout> | null = null;
let inFlight = false;

const SAVE_DEBOUNCE_MS = 600;

export const useDrawingsStore = create<DrawingsState>((set, get) => {
  const scheduleSave = () => {
    if (saveTimer) clearTimeout(saveTimer);
    saveTimer = setTimeout(() => {
      saveTimer = null;
      void get().flush();
    }, SAVE_DEBOUNCE_MS);
  };

  return {
    symbol: 'XAUUSD',
    drawings: [],
    selectedId: null,
    tool: 'cursor',
    editLocked: false,
    hiddenAll: false,
    saveState: 'idle',
    saveError: null,
    loaded: false,

    setSymbol: (symbol) => set({ symbol }),
    setTool: (tool) => set({ tool }),
    select: (id) => set({ selectedId: id }),
    toggleEditLock: () => set((s) => ({ editLocked: !s.editLocked })),
    toggleHiddenAll: () => set((s) => ({ hiddenAll: !s.hiddenAll })),

    load: async (symbol) => {
      set({ symbol, saveState: 'loading', saveError: null, loaded: false });
      try {
        const drawings = await getDrawings(symbol);
        dirty.clear();
        set({ drawings, loaded: true, saveState: 'idle', selectedId: null });
      } catch (error) {
        set({
          loaded: true,
          saveState: 'error',
          saveError: error instanceof Error ? error.message : 'Failed to load drawings',
        });
      }
    },

    add: (drawing) => {
      const symbol = drawing.symbol || get().symbol;
      const next: Drawing = {
        ...drawing,
        id: drawing.id || newId(),
        symbol,
        zIndex: drawing.zIndex ?? get().drawings.length,
      };
      dirty.add(next.id);
      set((s) => ({
        drawings: [...s.drawings, next],
        selectedId: next.id,
        tool: 'cursor',
        saveState: 'saving',
      }));
      scheduleSave();
    },

    update: (id, patch) => {
      dirty.add(id);
      set((s) => ({
        drawings: s.drawings.map((d) => (d.id === id ? { ...d, ...patch } : d)),
        saveState: 'saving',
      }));
      scheduleSave();
    },

    remove: (id) => {
      dirty.delete(id);
      set((s) => ({
        drawings: s.drawings.filter((d) => d.id !== id),
        selectedId: s.selectedId === id ? null : s.selectedId,
        saveState: 'saving',
      }));
      void deleteDrawingRequest(id)
        .then(() => set({ saveState: 'saved' }))
        .catch((error: unknown) => {
          set({
            saveState: 'error',
            saveError: error instanceof Error ? error.message : 'Failed to delete drawing',
          });
        });
    },

    duplicate: (id) => {
      const source = get().drawings.find((d) => d.id === id);
      if (!source) return;
      const copy: Drawing = {
        ...source,
        id: newId(),
        points: source.points.map((p) => ({ ...p })),
        style: { ...source.style },
        zIndex: get().drawings.length,
      };
      dirty.add(copy.id);
      set((s) => ({ drawings: [...s.drawings, copy], selectedId: copy.id, saveState: 'saving' }));
      scheduleSave();
    },

    clearAll: async () => {
      const ids = get().drawings.map((d) => d.id);
      dirty.clear();
      set({ drawings: [], selectedId: null, saveState: 'saving' });
      try {
        await Promise.all(ids.map((id) => deleteDrawingRequest(id)));
        set({ saveState: 'saved' });
      } catch (error) {
        set({
          saveState: 'error',
          saveError: error instanceof Error ? error.message : 'Failed to clear drawings',
        });
      }
    },

    flush: async () => {
      if (inFlight || dirty.size === 0) return;
      const symbol = get().symbol;
      const batch = get().drawings.filter((d) => dirty.has(d.id));
      if (batch.length === 0) {
        dirty.clear();
        return;
      }
      inFlight = true;
      set({ saveState: 'saving' });
      try {
        await bulkSaveDrawings(symbol, batch);
        batch.forEach((d) => dirty.delete(d.id));
        set({ saveState: 'saved', saveError: null });
      } catch (error) {
        set({
          saveState: 'error',
          saveError: error instanceof Error ? error.message : 'Failed to save drawings',
        });
      } finally {
        inFlight = false;
        if (dirty.size > 0) scheduleSave();
      }
    },
  };
});
