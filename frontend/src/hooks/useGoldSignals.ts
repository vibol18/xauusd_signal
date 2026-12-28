import { useMemo } from 'react';
import type { Candle, Signal, Timeframe } from '@/types';
import { calculateSignals, type GoldSignalsResult } from '@/lib/goldSignals';

/**
 * Memoized hook computing XAUUSD trend MA, stepped ATR trailing bands,
 * closed-candle BUY/SELL triggers, and dynamic Entry/TP1/TP2/SL/R:R levels.
 */
export function useGoldSignals(
  candles: Candle[],
  timeframe: Timeframe,
  backendSignals: Signal[],
  selectedSignalId: string | null = null,
): GoldSignalsResult {
  return useMemo(
    () => calculateSignals(candles, timeframe, backendSignals, selectedSignalId),
    [candles, timeframe, backendSignals, selectedSignalId],
  );
}
