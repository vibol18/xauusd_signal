export type RecommendationAction = 'BUY' | 'SELL' | 'HOLD';

export interface Recommendation {
  symbol: string;
  timeframe: string;
  action: RecommendationAction;
  confidence: number;
  confluence?: number;
  mlConfidence?: number;
  minConfluence?: number;
  minMlConfidence?: number;
  meetsThresholds?: boolean;
  buy: number;
  sell: number;
  hold: number;
  reason: string;
  lastScanTime?: number;
  latestCandleTime?: number;
  scanLagCandles?: number;
  scanStale?: boolean;
  updatedAt: string;
}

export const HOLD_PLACEHOLDER: Recommendation = {
  symbol: 'XAUUSD',
  timeframe: '',
  action: 'HOLD',
  confidence: 0,
  confluence: 0,
  mlConfidence: 0,
  minConfluence: 70,
  minMlConfidence: 65,
  meetsThresholds: false,
  buy: 0,
  sell: 0,
  hold: 100,
  reason: 'Waiting for the AI engine',
  updatedAt: '',
};
