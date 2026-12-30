import { useMemo } from 'react';
import type { Candle, NoTrade, Signal, Timeframe } from '@/types';
import { calculateSignals, type GoldSignalsResult } from '@/lib/goldSignals';

/**
 * Memoized hook computing XAUUSD trend MA, stepped ATR trailing bands,
 * closed-candle BUY/SELL markers, rejected setup markers, and live Signal levels.
 */
export function useGoldSignals(
  candles: Candle[],
  timeframe: Timeframe,
  backendSignals: Signal[],
  noTrades: NoTrade[] = [],
  selectedSignalId: string | null = null,
): GoldSignalsResult {
  return useMemo(
    () => calculateSignals(candles, timeframe, backendSignals, noTrades, selectedSignalId),
    [candles, timeframe, backendSignals, noTrades, selectedSignalId],
  );
}
