"""Weighted vote of rule confluence, classifier and optional LSTM."""
from __future__ import annotations

from dataclasses import dataclass, field

import numpy as np

from app.core.concepts.base import ConceptContext
from app.models.schemas import ConceptScore

from .classifier import DirectionClassifier
from .features import build_feature_matrix
from .lstm import LSTMDirectionModel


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
    """Map signed confluence symmetrically to [buy, sell, noTrade] percentages."""
    c = float(confluence)
    if abs(c) < 1e-6:
        return np.asarray([0.0, 0.0, 100.0])
    strength = min(1.0, abs(c) / 100.0)
    directional = min(94.0, 96.0 * (strength ** 1.15))
    opposing = min(directional * 0.35, (100.0 - directional) * 0.25)
    no_trade = max(0.0, 100.0 - directional - opposing)
    if c > 0:
        return np.asarray([directional, opposing, no_trade])
    return np.asarray([opposing, directional, no_trade])


def _reorder_classifier(proba: np.ndarray) -> np.ndarray:
    """[sell, noTrade, buy] fractions -> [buy, sell, noTrade] percentages."""
    return np.asarray([proba[2], proba[0], proba[1]], dtype="float64") * 100.0


def predict(
    ctx: ConceptContext, confluence: float,
    classifier: DirectionClassifier | None = None,
    lstm: LSTMDirectionModel | None = None,
    min_accuracy: float = 0.0,
) -> EnsembleResult:
    """Blend available models; cold start always yields noTrade=100.

    torch is lazy-imported by ``lstm.available``: if the wheel is missing the
    LSTM vote is skipped and the classifier (LightGBM, sklearn tree, or the
    logistic-regression fallback) supplies the model-backed vote.
    """
    rule = rule_probabilities(confluence)
    notes: list[str] = []
    weights: list[tuple[float, np.ndarray]] = [(0.35, rule)]
    version = "cold-start"
    if classifier is None or not classifier.ready:
        notes.append("classifier not trained")
    else:
        accuracy = float(getattr(classifier, "metrics", {}).get("accuracy", 0.0) or 0.0)
        if accuracy + 1e-9 < min_accuracy:
            notes.append(
                f"classifier accuracy {accuracy:.2f} below {min_accuracy:.2f}; rules-only vote"
            )
            version = "rules-only"
        else:
            matrix = build_feature_matrix(ctx)
            if len(matrix):
                probabilities = classifier.predict_proba(matrix[-1:])[0]
                weights.append((0.45, _reorder_classifier(probabilities)))
                version = classifier.version
    if lstm is not None and lstm.ready:
        matrix = build_feature_matrix(ctx)
        probabilities = lstm.predict_proba(matrix)
        if probabilities is not None and len(probabilities):
            weights.append((0.20, _reorder_classifier(probabilities[-1])))
            version = f"{version}+lstm"
    else:
        notes.append("LSTM unavailable")
    if classifier is None or not classifier.ready:
        # No trained model at all: never emit a model-backed direction.
        return EnsembleResult(no_trade=100.0, model_version="cold-start", notes=notes)
    total = sum(weight for weight, _ in weights)
    blended = sum(weight * vector for weight, vector in weights) / total
    blended = np.clip(blended, 0.0, 100.0)
    blended = blended / max(blended.sum(), 1e-9) * 100.0
    return EnsembleResult(
        buy=round(float(blended[0]), 2), sell=round(float(blended[1]), 2),
        no_trade=round(float(blended[2]), 2), model_version=version, notes=notes,
    )


def concept_score(result: EnsembleResult) -> ConceptScore:
    """The ML vote as a normalised, signed ConceptScore."""
    return ConceptScore(
        concept="ml.ensemble",
        score=round((result.buy - result.sell) * 0.85, 2),
        reason=(
            f"ML ensemble buy {result.buy:.0f} / sell {result.sell:.0f} / noTrade "
            f"{result.no_trade:.0f} ({result.model_version})"
        ),
    )


__all__ = ["EnsembleResult", "concept_score", "predict", "rule_probabilities"]
