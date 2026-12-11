// Package metrics owns the Prometheus collectors exposed by the backend.
package metrics

import (
	"errors"
	"sync"

	"github.com/prometheus/client_golang/prometheus"
)

var (
	TicksTotal = prometheus.NewCounter(prometheus.CounterOpts{
		Name: "ticks_total",
		Help: "Raw market ticks received from the feed provider.",
	})
	CandlesTotal = prometheus.NewCounter(prometheus.CounterOpts{
		Name: "candles_total",
		Help: "Closed candles emitted by the aggregation engine.",
	})
	SignalsTotal = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "signals_total",
		Help: "Signals accepted and persisted, by direction.",
	}, []string{"direction"})
	AnalysisLatencyMS = prometheus.NewHistogram(prometheus.HistogramOpts{
		Name:    "analysis_latency_ms",
		Help:    "End-to-end latency of POST /analyze calls in milliseconds.",
		Buckets: []float64{5, 10, 25, 50, 100, 250, 500, 1000, 2500, 5000},
	})
	WSClients = prometheus.NewGauge(prometheus.GaugeOpts{
		Name: "ws_clients",
		Help: "Number of currently connected WebSocket clients.",
	})
	AlertDeliveriesTotal = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "alert_deliveries_total",
		Help: "Alert delivery attempts, by channel and status.",
	}, []string{"channel", "status"})
	FeedReconnectsTotal = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "feed_reconnects_total",
		Help: "Market data feed reconnection attempts, by provider.",
	}, []string{"provider"})
	FeedFailoversTotal = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "xau_feed_failovers_total",
		Help: "Automatic market data feed failovers, by from/to provider and reason.",
	}, []string{"from", "to", "reason"})
	FeedLastTickAgeSeconds = prometheus.NewGauge(prometheus.GaugeOpts{
		Name: "xau_feed_last_tick_age_seconds",
		Help: "Age in seconds of the most recent tick from the active market data feed.",
	})
)

var registerOnce sync.Once

// Register installs all collectors on the supplied registry exactly once.
// AlreadyRegisteredError is treated as success so repeated calls are safe.
func Register(reg prometheus.Registerer) {
	if reg == nil {
		reg = prometheus.DefaultRegisterer
	}
	registerOnce.Do(func() {
		collectors := []prometheus.Collector{
			TicksTotal, CandlesTotal, SignalsTotal, AnalysisLatencyMS,
			WSClients, AlertDeliveriesTotal, FeedReconnectsTotal,
			FeedFailoversTotal, FeedLastTickAgeSeconds,
		}
		for _, c := range collectors {
			if err := reg.Register(c); err != nil {
				var already prometheus.AlreadyRegisteredError
				if !errors.As(err, &already) {
					// Registration problems must not prevent startup.
					continue
				}
			}
		}
	})
}
