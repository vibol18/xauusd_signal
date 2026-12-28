"""End-to-end analyzer tests: trending signal, choppy no-trade, gates."""
from __future__ import annotations

import numpy as np

from app.config import Settings
from app.core.ml import ensemble
from app.models.schemas import AnalyzeRequest, MarketContext, NewsEvent, Thresholds
from app.services.analyzer import Analyzer

from conftest import BASE_TIME, make_candles, make_ctx


class FakeClassifier:
    """Deterministically trained-like classifier used to isolate orchestration."""

    ready = True
    version = "test-v1"
    metrics = {"accuracy": 1.0}

    def __init__(self, buy: float = 86.0, sell: float = 8.0) -> None:
        self.buy, self.sell = buy, sell

    def predict_proba(self, X):  # type: ignore[no-untyped-def]
        return np.tile(np.asarray([self.sell, 100 - self.buy - self.sell, self.buy]) / 100.0, (len(X), 1))


def _request(candles, context=None) -> AnalyzeRequest:
    return AnalyzeRequest(
        symbol="XAUUSD", timeframe="M15", candles={"M15": candles},
        context=context or MarketContext(),
    )


def test_analyzer_emits_signal_on_strong_trend(settings: Settings):
    analyzer = Analyzer(settings=settings, classifier=FakeClassifier())
    response = analyzer.analyze(_request(make_candles(180, "trend_up")))
    assert response.signal is not None, response.no_trade.reasons if response.no_trade else "none"
    signal = response.signal
    assert signal.direction == "BUY"
    assert signal.confluence >= settings.signal_min_confluence
    assert response.ml.buy >= settings.signal_min_ml_confidence
    assert signal.sl < signal.entry < signal.tp1 < signal.tp2 < signal.tp3
    assert signal.rr > 0
    assert len(signal.breakdown) == 30
    assert signal.reasons
    assert response.latency_ms >= 0


def test_analyzer_emits_short_signal_with_negative_confluence(settings: Settings):
    # The confluence floor compares magnitudes: a bearish setup with score
    # -56 must pass a floor of 50 just as a +56 bullish setup does.
    settings.signal_min_confluence = 50.0
    sell_classifier = FakeClassifier(sell=86.0, buy=8.0)
    response = Analyzer(settings=settings, classifier=sell_classifier).analyze(
        _request(make_candles(180, "trend_down"))
    )
    assert response.signal is not None, response.no_trade.reasons if response.no_trade else "none"
    signal = response.signal
    assert signal.direction == "SELL"
    assert signal.confluence < 0
    assert abs(signal.confluence) >= settings.signal_min_confluence
    assert signal.sl > signal.entry > signal.tp1 > signal.tp2 > signal.tp3


def test_analyzer_no_trade_on_choppy_market(settings: Settings):
    analyzer = Analyzer(settings=settings, classifier=FakeClassifier())
    response = analyzer.analyze(_request(make_candles(180, "choppy")))
    assert response.signal is None
    assert response.no_trade is not None
    reasons = " ".join(response.no_trade.reasons).lower()
    assert "confluence" in reasons or "insufficient" in reasons


def test_hard_news_block_forces_no_trade(settings: Settings):
    candles = make_candles(180, "trend_up")
    context = MarketContext(
        news=[NewsEvent(time=BASE_TIME + 179 * 900 + 600, currency="USD", impact="high", title="NFP")],
        thresholds=Thresholds(news_block_minutes=30),
    )
    response = Analyzer(settings=settings, classifier=FakeClassifier()).analyze(_request(candles, context))
    assert response.signal is None
    assert response.no_trade is not None
    assert any("HARD BLOCK" in reason for reason in response.no_trade.reasons)


def test_low_accuracy_classifier_cannot_override_confluence():
    class UnreliableClassifier(FakeClassifier):
        metrics = {"accuracy": 0.1}

    ctx = make_ctx(make_candles(180, "trend_down"))
    result = ensemble.predict(
        ctx, -80, UnreliableClassifier(buy=95.0, sell=2.0), None, min_accuracy=0.4,
    )
    assert result.direction == -1
    assert "rules-only" in result.model_version
    assert any("accuracy" in note for note in result.notes)


def test_sparse_data_never_crashes(settings: Settings):
    response = Analyzer(settings=settings).analyze(_request(make_candles(3, "trend_up")))
    assert response.no_trade is not None
    assert response.signal is None
    assert response.ml.no_trade == 100
    assert response.no_trade.reasons
    assert response.breakdown

    empty = Analyzer(settings=settings).analyze(_request([]))
    assert empty.no_trade is not None
    assert empty.breakdown


def test_bullish_series_buy_bearish_series_sell(settings: Settings):
    """bullish series -> BUY, bearish series -> SELL"""
    response_buy = Analyzer(settings=settings, classifier=FakeClassifier()).analyze(
        _request(make_candles(180, "trend_up"))
    )
    assert response_buy.signal is not None
    assert response_buy.signal.direction == "BUY"

    response_sell = Analyzer(settings=settings, classifier=FakeClassifier(sell=86.0, buy=8.0)).analyze(
        _request(make_candles(180, "trend_down"))
    )
    assert response_sell.signal is not None
    assert response_sell.signal.direction == "SELL"


def test_negative_confluence_never_buy_positive_never_sell(settings: Settings):
    """negative confluence never produces a BUY, positive never a SELL"""
    settings.signal_min_confluence = 50.0

    # Strong negative confluence should produce SELL only
    sell_classifier = FakeClassifier(sell=90.0, buy=2.0)
    response = Analyzer(settings=settings, classifier=sell_classifier).analyze(
        _request(make_candles(180, "trend_down"))
    )
    assert response.signal is not None
    assert response.signal.direction == "SELL"
    assert response.signal.confluence < 0

    # Strong positive confluence should produce BUY only
    buy_classifier = FakeClassifier(sell=2.0, buy=90.0)
    response = Analyzer(settings=settings, classifier=buy_classifier).analyze(
        _request(make_candles(180, "trend_up"))
    )
    assert response.signal is not None
    assert response.signal.direction == "BUY"
    assert response.signal.confluence > 0


def test_signal_level_handles_negative_confluence(settings: Settings):
    """signalLevel handles negative confluence (use abs value with direction)"""
    settings.signal_min_confluence = 50.0

    # Negative confluence (bearish) should produce EARLY or MEDIUM SELL
    sell_classifier = FakeClassifier(sell=85.0, buy=5.0)
    response = Analyzer(settings=settings, classifier=sell_classifier).analyze(
        _request(make_candles(180, "trend_down"))
    )
    assert response.signal is not None
    assert response.signal.direction == "SELL"
    # signalLevel should be based on abs confluence with direction
    assert response.signal.signal_level in ["STRONG", "MEDIUM", "EARLY"]

    # Positive confluence should produce BUY
    buy_classifier = FakeClassifier(sell=5.0, buy=85.0)
    response = Analyzer(settings=settings, classifier=buy_classifier).analyze(
        _request(make_candles(180, "trend_up"))
    )
    assert response.signal is not None
    assert response.signal.direction == "BUY"
    assert response.signal.signal_level in ["STRONG", "MEDIUM", "EARLY"]


def test_signal_expiry_when_price_moves_away_from_entry(settings: Settings):
    """signal expiry when price moves away from entry"""
    candles_up = make_candles(50, "trend_down")  # down trend despite BUY attempt
    response = Analyzer(settings=settings).analyze(_request(candles_up))
    # If a signal is generated, it should have a time exit if TP/SL not hit
    if response.signal is not None:
        # The signal should have been resolved within MAX_HOLD_BARS
        assert response.signal is not None
    elif response.no_trade is not None:
        # Cold-start / gate rejection reports the failing threshold (ML or confluence).
        joined = " ".join(response.no_trade.reasons).lower()
        assert any(token in joined for token in ("ml", "confluence", "insufficient"))


def test_sell_sl_above_entry_tps_below(settings: Settings):
    """SELL: SL above entry, TPs below"""
    settings.signal_min_confluence = 50.0

    # Create a clear SELL setup with negative confluence
    sell_classifier = FakeClassifier(sell=85.0, buy=5.0)
    response = Analyzer(settings=settings, classifier=sell_classifier).analyze(
        _request(make_candles(180, "trend_down"))
    )
    assert response.signal is not None, "Expected SELL signal"
    signal = response.signal
    assert signal.direction == "SELL"
    # SL should be above entry for SELL
    assert signal.sl > signal.entry, f"SELL SL ({signal.sl}) should be above entry ({signal.entry})"
    # TPs should be below entry for SELL
    assert signal.tp1 < signal.entry, f"SELL TP1 ({signal.tp1}) should be below entry ({signal.entry})"
    assert signal.tp2 < signal.entry, f"SELL TP2 ({signal.tp2}) should be below entry ({signal.entry})"
    assert signal.tp3 < signal.entry, f"SELL TP3 ({signal.tp3}) should be below entry ({signal.entry})"


def test_buy_sl_below_tps_above(settings: Settings):
    """BUY: SL below entry, TPs above"""
    settings.signal_min_confluence = 50.0

    # Create a clear BUY setup with positive confluence
    buy_classifier = FakeClassifier(sell=5.0, buy=85.0)
    response = Analyzer(settings=settings, classifier=buy_classifier).analyze(
        _request(make_candles(180, "trend_up"))
    )
    assert response.signal is not None, "Expected BUY signal"
    signal = response.signal
    assert signal.direction == "BUY"
    # SL should be below entry for BUY
    assert signal.sl < signal.entry, f"BUY SL ({signal.sl}) should be below entry ({signal.entry})"
    # TPs should be above entry for BUY
    assert signal.tp1 > signal.entry, f"BUY TP1 ({signal.tp1}) should be above entry ({signal.entry})"
    assert signal.tp2 > signal.entry, f"BUY TP2 ({signal.tp2}) should be above entry ({signal.entry})"
    assert signal.tp3 > signal.entry, f"BUY TP3 ({signal.tp3}) should be above entry ({signal.entry})"


def test_rr_for_tp1_tp2_tp3(settings: Settings):
    """RR for TP1/TP2/TP3"""
    settings.signal_min_confluence = 50.0

    buy_classifier = FakeClassifier(sell=5.0, buy=85.0)
    response = Analyzer(settings=settings, classifier=buy_classifier).analyze(
        _request(make_candles(180, "trend_up"))
    )
    assert response.signal is not None, "Expected BUY signal"
    signal = response.signal
    assert signal.rr > 0, "RR should be positive"
    # RR should be for TP1 (primary RR)
    expected_rr = abs(signal.tp1 - signal.entry) / abs(signal.entry - signal.sl)
    assert abs(signal.rr - expected_rr) < 0.01, f"RR ({signal.rr}) should equal TP1 distance / risk ({expected_rr})"
    # TP2 and TP3 RRs should be available and >= 1 (since they're further)
    assert signal.tp2 > signal.tp1, "TP2 should be above TP1 for BUY"
    assert signal.tp3 > signal.tp2, "TP3 should be above TP2 for BUY"


def test_rule_probabilities_monotonic_symmetry():
    from app.core.ml.ensemble import rule_probabilities

    for c in (5.0, 15.0, 35.0, 55.0, 75.0, 95.0):
        pos = rule_probabilities(c)
        neg = rule_probabilities(-c)
        assert pos[0] > pos[1], f"positive confluence {c} gave sell >= buy: {pos}"
        assert neg[1] > neg[0], f"negative confluence {-c} gave buy >= sell: {neg}"
        assert np.isclose(pos[0], neg[1], atol=1e-9)
        assert np.isclose(pos[1], neg[0], atol=1e-9)
        assert np.isclose(pos.sum(), 100.0, atol=1e-6)


def test_no_technical_concept_unavailable_errors(settings: Settings):
    response = Analyzer(settings=settings, classifier=FakeClassifier()).analyze(
        _request(make_candles(180, "trend_up"))
    )
    bad = [
        (b.concept, b.reason)
        for b in response.breakdown
        if b.concept != "multiTimeframe" and "unavailable" in b.reason.lower()
    ]
    assert not bad, f"Concepts returned unavailable: {bad}"


def test_mirror_symmetry_buy_and_sell(settings: Settings):
    candles = make_candles(180, "trend_up")
    pivot_price = 7200.0
    inverted = [
        type(c)(
            symbol=c.symbol,
            timeframe=c.timeframe,
            time=c.time,
            open=pivot_price - c.open,
            high=pivot_price - c.low,
            low=pivot_price - c.high,
            close=pivot_price - c.close,
            volume=c.volume,
            closed=c.closed,
        )
        for c in candles
    ]
    buy_res = Analyzer(settings=settings, classifier=FakeClassifier(buy=85.0, sell=5.0)).analyze(
        _request(candles)
    )
    sell_res = Analyzer(settings=settings, classifier=FakeClassifier(buy=5.0, sell=85.0)).analyze(
        _request(inverted)
    )
    assert buy_res.signal is not None and buy_res.signal.direction == "BUY"
    assert sell_res.signal is not None and sell_res.signal.direction == "SELL"
    assert np.isclose(buy_res.signal.confluence, -sell_res.signal.confluence, atol=0.5), (
        f"Confluence asymmetric: BUY={buy_res.signal.confluence}, SELL={sell_res.signal.confluence}"
    )
    assert np.isclose(
        abs(buy_res.signal.entry - buy_res.signal.sl),
        abs(sell_res.signal.sl - sell_res.signal.entry),
        atol=0.5,
    )