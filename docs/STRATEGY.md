# Strategy: concepts, scoring and confluence

This document is the human-readable specification implemented by
`backend/ai/app/core/`. Every concept returns `ConceptScore(concept, score, reason)`.

## Scoring convention

- `+100` = maximally bullish, `-100` = maximally bearish, `0` = neutral / no edge.
- A concept only contributes strongly when its conditions are unambiguous. Weak or
  conflicting readings should return near zero with a reason explaining the ambiguity.
- Reasons are short strings suitable for direct display in the dashboard's WHY list.

## Concept catalogue

### Technical indicators
| Key | Inputs | Bullish when | Bearish when |
|---|---|---|---|
| `trend.ema` | EMA 9/21/50/200 | stacked 9>21>50>200, price above | reverse stack, price below |
| `trend.macd` | 12/26/9 | bullish crossover, histogram expanding above 0 | bearish cross below 0 |
| `momentum.rsi` | RSI 14 | 40→60 rising, bullish divergence from price lower low | >70 exhaustion or bearish divergence |
| `momentum.stochRsi` | Stoch RSI 14,3,3 | %K crossing %D from <20 | cross from >80 |
| `volatility.bollinger` | 20, 2σ | close reclaims lower band, squeeze break up | rejection at upper band |
| `volatility.atr` | ATR 14 | expansion in trend direction | compression / ranging |
| `trend.adx` | ADX 14, DI +/- | ADX>25 and +DI>-DI | ADX>25 and -DI>+DI; ADX<20 = ranging |
| `trend.ichimoku` | 9/26/52 | price above cloud, Tenkan>Kijun | below cloud, Tenkan<Kijun |
| `volume.vwap` | session VWAP | price above VWAP | below VWAP |
| `trend.supertrend` | 10, 3.0 | flip to green | flip to red |

### Price action & structure
- `structure.supportResistance` — clustered swing levels; bullish when price holds
  support, bearish when rejected at resistance.
- `structure.marketStructure` — sequence of HH/HL (bullish) or LH/LL (bearish).
- `structure.breakOfStructure` — close beyond the last opposing swing high/low.
- `structure.changeOfCharacter` — first break of the minor structure after a trend;
  high-value early reversal signal.
- `priceAction.candlestick` — bullish/bearish engulfing, pin bar (hammer / shooting
  star), doji, morning/evening star, inside bar. Score is amplified when the pattern
  forms at a level (order block / S/R / FVG).
- `priceAction.chartPattern` — double top/bottom, head & shoulders, symmetric/ascending/
  descending triangles, flags. Confirmed on breakout/neckline break.

### Smart Money Concepts / ICT
- `smc.orderBlock` — last opposite-colour candle before an impulsive move; unmitigated
  blocks score more. Reason includes the price zone.
- `smc.fvg` — 3-candle imbalance (high[i+2] < low[i] for bearish, inverse for bullish);
  unfilled gaps act as magnets; mitigated gaps lose score.
- `smc.liquiditySweep` — wick takes out a swing high/low then closes back inside; classic
  stop hunt / reversal cue.
- `smc.premiumDiscount` — Fibonacci range: below 0.5 = discount (buy bias), above =
  premium (sell bias).
- `smc.killZone` — London 07:00–11:00 UTC, New York 12:00–16:00 UTC, and the overlap.
  Scores highest during the overlap; low outside sessions.

### Other context
- `fibonacci` — confluence when price reacts at 0.382/0.5/0.618 retracement or 1.272/
  1.618 extension.
- `pivots` — classic daily pivot / R1-R3 / S1-S3 confluences.
- `volumeProfile` — POC / VAH / VAL acceptance and rejection.
- `multiTimeframe` — H4 trend + H1 structure + M15 entry. Misalignment produces a
  strong negative score and an explicit WHY-NOT reason.
- `fundamental.news` — hard block within `NEWS_BLOCK_MINUTES` of a high-impact event
  (NFP, CPI, FOMC, Fed speakers). Warning (not block) inside `NEWS_WARN_MINUTES`.
- `correlation.dxy` / `correlation.us10y` — gold typically moves inversely to the DXY
  and US 10Y yield; a weakening dollar/yield supports longs.
- `sentiment.news` — headline summarisation via LLM API when enabled, deterministic
  keyword fallback otherwise. Score in -100..+100.

### Machine learning
- `ml.ensemble` — weighted vote of a LightGBM classifier trained on lagged indicator
  features, an optional PyTorch LSTM for short-term direction, and the rule-based
  confluence itself. Outputs `buy/sell/noTrade` percentages.

## Confluence & gating

```
weighted = Σ(score_i × weight_i) / Σ(weight_i)      # scores signed, weights positive
confluence = clamp(weighted, -100, +100)             # sign = direction bias
```

Hard gates (any one forces NoTrade):
1. high-impact news inside the block window;
2. `|confluence| < SIGNAL_MIN_CONFLUENCE`;
3. matching ML probability `< SIGNAL_MIN_ML_CONFIDENCE`;
4. hard multi-timeframe conflict (e.g. H4 bearish vs M15 buy with no CHoCH confirmation).

Soft warnings (reduces confidence, listed in WHY NOT):
- ADX < 20 (range);
- outside kill zones;
- conflicting correlation (DXY and US10Y both moving against the setup);
- weak volume profile acceptance.

## Stop loss / take profit

- Candidate SL A: `entry ± 1.5 × ATR(14)`.
- Candidate SL B: beyond the nearest structure level (swing low for buys, swing high
  for sells).
- Use the **tighter** of A and B, with a minimum distance to avoid noise stops.
- TP1 = 1R, TP2 = 2R, TP3 = 3R, each nudged to the nearest structure/Fib level when
  one is within 0.3R. `rr = |TP1 - entry| / |entry - SL|`.

## Auto weight adjustment

Per-concept win rates are recomputed from stored signal outcomes. Concepts that
consistently appear in winning signals get a small weight uplift; concepts that appear
mostly in losses are damped, within bounds (0.5×–1.5×) to prevent runaway feedback.
Overrides can be pinned via `CONCEPT_WEIGHTS_JSON`.
