export type RecommendationAction = 'BUY' | 'SELL' | 'HOLD';

export interface Recommendation {
  symbol: string;
  timeframe: string;
  action: RecommendationAction;
  confidence: number;
  buy: number;
  sell: number;
  hold: number;
  reason: string;
  updatedAt: string;
}

export const HOLD_PLACEHOLDER: Recommendation = {
  symbol: 'XAUUSD',
  timeframe: '',
  action: 'HOLD',
  confidence: 0,
  buy: 0,
  sell: 0,
  hold: 100,
  reason: 'Waiting for the AI engine',
  updatedAt: '',
};
