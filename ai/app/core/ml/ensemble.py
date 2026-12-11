"""Weighted vote of rule confluence, classifier and optional LSTM."""
from __future__ import annotations

from dataclasses import dataclass, field
from typing import Any

import numpy as np

from app.models.schemas import ConceptScore

from .classifier import DirectionClassifier
from .features import build_feature_matrix
from .lstm import LSTMDirectionModel
from app.core.concepts.base import ConceptContext


@dataclass(slots=True)
class EnsembleResult:
    buy: float = 0.0
    sell: float = 0.0
    no_trade: float = 100.0
    model_version: str = "cold-start"
    notes: list[str] = field(default_factory=list)

    @property
    def confidence(self) -> float:
        return max(self.buy, self.sell)

    @property
    def direction(self) -> int:
        if self.buy == self.sell:
            return 0
        return 1 if self.buy > self.sell else -1


def rule_probabilities(confluence: float) -> np.ndarray:
    """Map signed confluence to [buy, sell, noTrade] percentages."""
    strength = min(1.0, abs(float(confluence)) / 100.0)
    directional = min(94.0, 96.0 * (strength ** 1.15))
    leftover = 100.0 - directional
    if confluence > 0:
        return np.asarray([directional, leftover * 0.2, leftover * 0.8])
    if confluence < 0:
        return np.asarray([leftover * 0.2, directional, leftover * 0.8])
    return np.asarray([0.0, 0.0, 100.0])


def _reorder_classifier(proba: np.ndarray) -> np.ndarray:
    """[sell, noTrade, buy] -> [buy, sell, noTrade]."""
    return np.asarray([proba[2], proba[0], proba[1]], dtype="float64")


def predict(
    ctx: ConceptContext,
    confluence: float,
    classifier: DirectionClassifier | None = None,
    lstm: LSTMDirectionModel | None = None,
) -> EnsembleResult:
    """Blend available models; cold start always yields noTrade=100."""
    rule = rule_probabilities(confluence)
    notes: list[str] = []
    weights: list[tuple[float, np.ndarray]] = [(0.35, rule)]
    version = "cold-start"
    if classifier is not None and classifier.ready:
        matrix = build_feature_matrix(ctx)
        if len(matrix):
            probabilities = classifier.predict_proba(matrix[-1:])[0]
            weights.append((0.45, _reorder_classifier(probabilities)))
            version = classifier.version
    else:
        notes.append("classifier not trained")
    if lstm is not None and lstm.ready:
        matrix = build_feature_matrix(ctx)
        probabilities = lstm.predict_proba(matrix)
        if probabilities is not None and len(probabilities):
            weights.append((0.20, _reorder_classifier(probabilities[-1])))
            version = f"{version}+lstm"
    else:
        notes.append("LSTM unavailable")
    if len(weights) == 1:  # cold start: never emit a model-backed direction
        return EnsembleResult(no_trade=100.0, model_version="cold-start", notes=notes)
    total = sum(weight for weight, _ in weights)
    blended = sum(weight * vector for weight, vector in weights) / total
    blended = np.clip(blended, 0.0, 100.0)
    blended = blended / max(blended.sum(), 1e-9) * 100.0
    return EnsembleResult(
        buy=round(float(blended[0]), 2),
        sell=round(float(blended[1]), 2),
        no_trade=round(float(blended[2]), 2),
        model_version=version,
        notes=notes,
    )


def concept_score(result: EnsembleResult) -> ConceptScore:
    """The ML vote as a normalised, signed ConceptScore."""
    score = (result.buy - result.sell) * 0.85
    reason = (
        f"ML ensemble buy {result.buy:.0f} / sell {result.sell:.0f} / noTrade "
        f"{result.no_trade:.0f} ({result.model_version})"
    )
    return ConceptScore(concept="ml.ensemble", score=float(round(score, 2)), reason=reason)


__all__ = ["EnsembleResult", "concept_score", "predict", "rule_probabilities"]
