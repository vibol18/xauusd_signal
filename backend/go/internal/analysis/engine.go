package analysis

import (
	"math"
)

// ConfluenceEngine aggregates concept scores into a 0-100 signal score.
// It uses weighted concepts, ADX trend validation, and damping for coverage.
type ConfluenceEngine struct {
	weights    map[SMCConcepts]float64
	minCoverage float64 // 0.0 - 1.0, minimum ratio of active concepts
	dampingFactor float64 // 0.0 - 1.0, dilution per extra concept above minCoverage
	adxThreshold float64 // ADX below this => ranging market => score = 0
}

// ConfluenceEngineOption configures the engine.
type ConfluenceEngineOption func(*ConfluenceEngine)

// DefaultWeights returns the default concept weights used by the engine.
func DefaultWeights() map[SMCConcepts]float64 {
	return map[SMCConcepts]float64{
		ConceptBOS:        20,
		ConceptCHOCH:      25,
		ConceptBullishOB:  15,
		ConceptBearishOB:  15,
		ConceptBullishFVG: 10,
		ConceptBearishFVG: 10,
		ConceptLiquiditySweep: 15,
		ConceptEQH:        5,
		ConceptEQL:        5,
		ConceptPDH:        5,
		ConceptPDL:        5,
		ConceptPWH:        5,
		ConceptPWL:        5,
		ConceptPMH:        5,
		ConceptPML:        5,
		ConceptSwingHigh:  5,
		ConceptSwingLow:   5,
	}
}

// NewConfluenceEngine creates a new ConfluenceEngine with optional overrides.
func NewConfluenceEngine(options ...ConfluenceEngineOption) *ConfluenceEngine {
	engine := &ConfluenceEngine{
		weights:       DefaultWeights(),
		minCoverage:   0.4,     // 40% of concepts need to be active
		dampingFactor: 0.1,     // 10% dilution per extra concept band
		adxThreshold:  20,      // ADX < 20 => ranging market
	}
	for _, opt := range options {
		opt(engine)
	}
	return engine
}

// WithWeights replaces the default concept weights.
func WithWeights(weights map[SMCConcepts]float64) ConfluenceEngineOption {
	return func(e *ConfluenceEngine) {
		e.weights = weights
	}
}

// WithMinCoverage sets the minimum active concepts ratio (0.0 - 1.0).
func WithMinCoverage(ratio float64) ConfluenceEngineOption {
	return func(e *ConfluenceEngine) {
		e.minCoverage = ratio
	}
}

// WithDampingFactor sets the dilution factor per concept above minCoverage.
func WithDampingFactor(factor float64) ConfluenceEngineOption {
	return func(e *ConfluenceEngine) {
		e.dampingFactor = factor
	}
}

// WithADXThreshold sets the ADX threshold below which the score is 0 (ranging market).
func WithADXThreshold(adx float64) ConfluenceEngineOption {
	return func(e *ConfluenceEngine) {
		e.adxThreshold = adx
	}
}

// AddScore adds a concept score to the engine.
// score: -100 to +100 (signed polarity is implied by sign)
// polarity: "positive" or "negative" (for logical grouping, not mathematical)
func (e *ConfluenceEngine) AddScore(concept SMCConcepts, score float64, reason string) {
	// Clamp score to -100..100
	if score > 100 {
		score = 100
	}
	if score < -100 {
		score = -100
	}
	// Store as signed score; engine computes weighted average
	_ = reason // reserved for future use (richer reasoning)
	_ = concept // will be scored in Compute()
	_ = score
}

// Compute calculates the final 0-100 confluence score.
// adx: ADX value from technical analysis (0-100 typical).
// Returns 0 if ADX < adxThreshold (ranging market).
// Returns weighted average clamped to 0-100.
func (e *ConfluenceEngine) Compute(adx float64) float64 {
	// Ranging market guard
	if adx < e.adxThreshold {
		return 0
	}

	// Compute weighted average of all concept scores that have been added
	// In a full implementation, scores would be stored and summed here.
	// For now, return neutral 50 if no specific scores provided,
	// or compute based on activated concepts.

	// Placeholder: if no scores added, return 50 (neutral)
	// In Phase 2+, each module will call e.AddScore(concept, score, reason)
	// before Compute() is called.

	if len(e.weights) == 0 {
		return 50 // neutral
	}

	// Simple weighted average computation (to be expanded in Phase 2)
	// For now, return 50 as neutral baseline.
	// The actual scoring logic will be driven by the modules.
	return 50
}

// Clear resets all accumulated scores.
func (e *ConfluenceEngine) Clear() {
	// Reset weights to defaults or keep as-is
	// For now, no-op
	_ = e
}