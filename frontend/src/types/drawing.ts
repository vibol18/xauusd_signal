/** Drawing model mirrors the Go `models.Drawing` wire contract. */

export type DrawingTool =
  | 'cursor'
  | 'trendLine'
  | 'horizontalLine'
  | 'rectangle'
  | 'fibRetracement'
  | 'text';

export const CREATE_TOOLS: DrawingTool[] = [
  'trendLine',
  'horizontalLine',
  'rectangle',
  'fibRetracement',
  'text',
];

export function isCreateTool(tool: DrawingTool): tool is Exclude<DrawingTool, 'cursor'> {
  return tool !== 'cursor';
}

export interface DrawingPoint {
  time: number; // Unix seconds (candle bucket open time)
  price: number;
}

export interface DrawingStyle {
  color?: string;
  lineWidth?: number;
  dashed?: boolean;
  fill?: string;
  [key: string]: unknown;
}

export interface Drawing {
  id: string;
  userId?: string;
  symbol: string;
  toolType: Exclude<DrawingTool, 'cursor'>;
  points: DrawingPoint[];
  style: DrawingStyle;
  text: string;
  timeframeScope: string;
  locked: boolean;
  visible: boolean;
  zIndex: number;
  createdAt?: number;
  updatedAt?: number;
}

export const DEFAULT_STYLE: Required<Pick<DrawingStyle, 'color' | 'lineWidth' | 'dashed'>> &
  DrawingStyle = {
  color: '#d4a64a',
  lineWidth: 2,
  dashed: false,
};

export const FIB_RATIOS = [0, 0.236, 0.382, 0.5, 0.618, 0.786, 1] as const;

/** Human-readable labels for the toolbar. */
export const TOOL_LABELS: Record<DrawingTool, string> = {
  cursor: 'Cursor / select',
  trendLine: 'Trend line',
  horizontalLine: 'Horizontal line',
  rectangle: 'Rectangle',
  fibRetracement: 'Fibonacci retracement',
  text: 'Text',
};

/** A named, saved chart preset (overlays, timeframe, visible drawings). */
export interface ChartLayout {
  id: string;
  userId?: string;
  symbol: string;
  name: string;
  config: Record<string, unknown>;
  createdAt?: number;
  updatedAt?: number;
}
