package metrics

import (
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
)

const namespace = "weaver"

// Registry is the custom Prometheus registry used by the application.
// All application metrics are registered here instead of the global default.
var Registry *prometheus.Registry

// HTTP metrics
var (
	HTTPRequestsTotal   *prometheus.CounterVec
	HTTPRequestDuration *prometheus.HistogramVec
)

// Server activity log metrics
var (
	// ServerLogDroppedTotal counts log entries dropped before they were stored,
	// by reason (a fixed set: buffer_full, publish_failed, write_failed).
	ServerLogDroppedTotal *prometheus.CounterVec
)

func init() {
	Registry = prometheus.NewRegistry()

	// Register Go runtime and process collectors (standard go_*/process_* names)
	Registry.MustRegister(collectors.NewGoCollector())
	Registry.MustRegister(collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}))

	// HTTP request metrics
	HTTPRequestsTotal = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Namespace: namespace,
			Name:      "http_requests_total",
			Help:      "Total number of HTTP requests.",
		},
		[]string{"method", "path", "status"},
	)

	HTTPRequestDuration = prometheus.NewHistogramVec(
		prometheus.HistogramOpts{
			Namespace: namespace,
			Name:      "http_request_duration_seconds",
			Help:      "Duration of HTTP requests in seconds.",
			Buckets:   prometheus.DefBuckets,
		},
		[]string{"method", "path"},
	)

	Registry.MustRegister(HTTPRequestsTotal)
	Registry.MustRegister(HTTPRequestDuration)

	// Server activity log metrics
	ServerLogDroppedTotal = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Namespace: namespace,
			Name:      "server_log_dropped_total",
			Help:      "Total number of server activity log entries dropped before they were stored.",
		},
		[]string{"reason"},
	)
	Registry.MustRegister(ServerLogDroppedTotal)
}

// RegisterCollector registers an additional collector with the application registry.
func RegisterCollector(c prometheus.Collector) {
	Registry.MustRegister(c)
}
